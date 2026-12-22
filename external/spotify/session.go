package spotify

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/authurl"
	"github.com/bjarneo/cliamp/internal/browser"
	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/playlist"

	librespot "github.com/devgianlu/go-librespot"
	"github.com/devgianlu/go-librespot/ap"
	librespotPlayer "github.com/devgianlu/go-librespot/player"
	devicespb "github.com/devgianlu/go-librespot/proto/spotify/connectstate/devices"
	"github.com/devgianlu/go-librespot/session"
	"golang.org/x/oauth2"
	spotifyoauth2 "golang.org/x/oauth2/spotify"
)

// storedCreds holds persisted Spotify credentials for re-authentication.
type storedCreds struct {
	Username     string `json:"username"`
	Data         []byte `json:"data"`
	DeviceID     string `json:"device_id"`
	RefreshToken string `json:"refresh_token,omitempty"` // OAuth2 refresh token for silent re-auth
}

const (
	callbackHost = "127.0.0.1"

	// CallbackPort is the port for the OAuth2 callback server.
	// Must match the redirect URI registered in the Spotify Developer app.
	CallbackPort = 19872
)

func callbackAddress() string {
	return net.JoinHostPort(callbackHost, fmt.Sprint(CallbackPort))
}

// webHTTPClient sends Web API, lyrics and OAuth token requests. The timeout
// stops a stalled connection from blocking its caller without limit.
var webHTTPClient = httpclient.NewAPI(30 * time.Second)

// oauthContext makes oauth2 send its token requests through webHTTPClient.
func oauthContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, webHTTPClient)
}

// authURLObserver receives the OAuth URL when interactive auth begins.
var authURLObserver authurl.Observer

// SetAuthURLObserver registers a callback invoked once with the OAuth URL at
// the start of an interactive sign-in. Pass nil to remove.
func SetAuthURLObserver(fn func(string)) { authURLObserver.Set(fn) }

// Session manages a go-librespot session and player (or Web-API-only session
// when using Spotify Soloist) for Spotify integration.
type Session struct {
	mu          sync.RWMutex
	closed      bool
	webOnly     bool // true when playback runs through Soloist instead of go-librespot
	sess        *session.Session
	player      *librespotPlayer.Player
	devID       string
	clientID    string             // Spotify Developer app client ID
	tokenSource oauth2.TokenSource // auto-refreshing OAuth2 token source
	web         *http.Client       // Web API and lyrics client, or nil for webHTTPClient
	rebuilding  sharedCall         // the silent reconnect that runs, see Reconnect
}

// sharedCall lets one call run at a time. A call that comes while another one
// runs waits and returns the result of that one. So the loads that need a
// session at the same time log in to Spotify once.
type sharedCall struct {
	mu      sync.Mutex
	running *callResult // nil when no call runs
}

// callResult is the result of a call. It is valid when done is closed.
type callResult struct {
	done chan struct{}
	err  error
}

func (c *sharedCall) do(call func() error) error {
	c.mu.Lock()
	if r := c.running; r != nil {
		c.mu.Unlock()
		<-r.done
		return r.err
	}
	r := &callResult{done: make(chan struct{})}
	c.running = r
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		c.running = nil
		c.mu.Unlock()
		close(r.done)
	}()
	r.err = call()
	return r.err
}

// webClient returns the client for Web API and lyrics requests.
func (s *Session) webClient() *http.Client {
	if s.web != nil {
		return s.web
	}
	return webHTTPClient
}

// chunkStallTimeout bounds how long a chunk request waits for its response
// headers or for the next bytes of its body. A network path change, such as
// a VPN that goes up or down, can leave the connection half-open. A read on
// it then blocks for minutes, and the track plays silence after its buffered
// audio. The timeout cancels the request. librespot retries a request that got
// no response. A failed body read fails the decoder read, and spotifyStreamer
// then reopens the stream at the same position.
const chunkStallTimeout = 10 * time.Second

// errChunkStalled reports a chunk request that got no data for the stall
// timeout.
var errChunkStalled = errors.New("spotify: chunk download stalled")

// errChunkURLExpired reports that the server no longer accepts the audio URL
// of a stream. An audio URL is valid for a limited time.
var errChunkURLExpired = errors.New("spotify: audio URL has expired")

// chunkTransport sends the chunk requests of all streams. It is a clone of
// http.DefaultTransport, so the proxy settings do not change. A cancelled
// request does not close its HTTP/2 connection, so a retry can use the same
// dead connection. The ping health check closes a dead HTTP/2 connection
// within the stall timeout.
var chunkTransport = newChunkTransport(chunkStallTimeout)

func newChunkTransport(stall time.Duration) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.HTTP2 = &http.HTTP2Config{SendPingTimeout: stall / 2, PingTimeout: stall / 2}
	return tr
}

type streamContextTransport struct {
	ctx     context.Context
	expire  context.CancelCauseFunc // ends ctx
	started *atomic.Bool            // whether the server sent a chunk
	base    http.RoundTripper
	stall   time.Duration
}

// RoundTrip attaches the stream lifetime to librespot's chunk requests. It
// cancels a request that gets no response headers within the stall timeout.
// The response body applies the same timeout to each read.
//
// When the server refuses a URL that worked before, the URL has expired. A
// retry cannot help then, but each goroutine of librespot that waits for the
// chunk retries for 3 seconds, and hundreds can wait. So RoundTrip ends the
// stream. The decoder plays the loaded chunks and then fails at once, and
// spotifyStreamer opens a new stream with a new URL.
func (t streamContextTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(t.ctx)
	timer := time.AfterFunc(t.stall, func() { cancel(errChunkStalled) })
	resp, err := t.base.RoundTrip(req.Clone(ctx))
	timer.Stop()
	if err != nil {
		err = t.requestErr(ctx, err)
		cancel(nil)
		return nil, err
	}
	resp.Body = &stallBody{ReadCloser: resp.Body, t: t, ctx: ctx, cancel: cancel, timer: timer}
	switch resp.StatusCode {
	case http.StatusPartialContent:
		t.started.Store(true)
	case http.StatusForbidden, http.StatusNotFound, http.StatusGone:
		if t.started.Load() {
			t.expire(errChunkURLExpired)
		}
	}
	return resp, nil
}

// requestErr explains why a chunk request failed. After the stream closes,
// the error wraps net.ErrClosed, so librespot does not retry the request and
// a blocked decoder read returns at once.
func (t streamContextTransport) requestErr(ctx context.Context, err error) error {
	if t.ctx.Err() != nil {
		return fmt.Errorf("spotify: stream closed: %w: %w", net.ErrClosed, context.Cause(t.ctx))
	}
	if errors.Is(context.Cause(ctx), errChunkStalled) {
		return fmt.Errorf("%w: no data for %v: %w", errChunkStalled, t.stall, err)
	}
	return err
}

// stallBody cancels its chunk request when a read gets no data for the stall
// timeout.
type stallBody struct {
	io.ReadCloser
	t      streamContextTransport
	ctx    context.Context
	cancel context.CancelCauseFunc
	timer  *time.Timer
}

func (b *stallBody) Read(p []byte) (int, error) {
	b.timer.Reset(b.t.stall)
	n, err := b.ReadCloser.Read(p)
	b.timer.Stop()
	if err != nil && !errors.Is(err, io.EOF) {
		err = b.t.requestErr(b.ctx, err)
	}
	return n, err
}

func (b *stallBody) Close() error {
	b.timer.Stop()
	err := b.ReadCloser.Close()
	b.cancel(nil)
	return err
}

func newSpotifyStreamHTTPClient(ctx context.Context, transport http.RoundTripper, stall time.Duration) *http.Client {
	ctx, expire := context.WithCancelCause(ctx)
	return &http.Client{Transport: streamContextTransport{ctx: ctx, expire: expire, started: new(atomic.Bool), base: transport, stall: stall}}
}

func awaitSpotifyStream(ctx context.Context, cancel context.CancelFunc, open func() (*librespotPlayer.Stream, error)) (*librespotPlayer.Stream, context.CancelFunc, error) {
	type result struct {
		stream *librespotPlayer.Stream
		err    error
	}

	// The worker must be able to release Session's read lock after a timeout.
	results := make(chan result, 1)
	go func() {
		// A panic in librespot's stream setup would otherwise take down the
		// whole process and leave the terminal in raw mode; fail the track instead.
		defer func() {
			if r := recover(); r != nil {
				applog.Error("spotify: stream setup panicked: %v\n%s", r, debug.Stack())
				results <- result{err: fmt.Errorf("spotify: stream setup failed: %v", r)}
			}
		}()
		stream, err := open()
		results <- result{stream: stream, err: err}
	}()

	select {
	case res := <-results:
		if res.err != nil {
			cancel()
			return nil, nil, res.err
		}
		return res.stream, cancel, nil
	case <-ctx.Done():
		cancel()
		return nil, nil, ctx.Err()
	}
}

// NewSession creates a go-librespot session, using stored credentials if
// available, otherwise starting an interactive OAuth2 flow.
// clientID is the Spotify Developer app client ID for Web API access.
func NewSession(ctx context.Context, clientID string) (*Session, error) {
	creds, err := credsFile.Load()
	if err == nil && creds.Username != "" && len(creds.Data) > 0 {
		s, err := newSessionFromStored(ctx, clientID, creds, false)
		if err == nil {
			return s, nil
		}
		// Stored credentials failed (expired/revoked), fall through to interactive.
	}
	return newInteractiveSession(ctx, clientID)
}

// NewSessionSilent is like NewSession but only uses stored credentials.
// Returns an error if interactive auth is required.
func NewSessionSilent(ctx context.Context, clientID string) (*Session, error) {
	creds, err := credsFile.Load()
	if err != nil || creds.Username == "" || len(creds.Data) == 0 {
		return nil, fmt.Errorf("spotify: no stored credentials: %w", playlist.ErrNeedsAuth)
	}
	return newSessionFromStored(ctx, clientID, creds, true)
}

// NewWebAPISessionSilent creates a Web-API-only session using a stored OAuth2
// refresh token without opening a go-librespot playback connection. Used when
// Spotify Soloist handles audio playback.
func NewWebAPISessionSilent(ctx context.Context, clientID string) (*Session, error) {
	creds, err := credsFile.Load()
	if err != nil || creds.RefreshToken == "" {
		return nil, fmt.Errorf("spotify: no stored web api token: %w", playlist.ErrNeedsAuth)
	}
	token, err := refreshStoredToken(ctx, clientID, *creds)
	if err != nil {
		if isInvalidGrant(err) {
			applog.UserError("spotify: stored refresh token is invalid; clearing credentials, please sign in again")
			// The librespot backend can still use the playback login.
			if err := updateCreds(creds.RefreshToken, func(c *storedCreds) { c.RefreshToken = "" }); err != nil {
				applog.Warn("spotify: failed to clear stored credentials: %v", err)
			}
			return nil, fmt.Errorf("spotify: %w", playlist.ErrNeedsAuth)
		}
		return nil, fmt.Errorf("spotify: refresh web api token: %w", err)
	}

	creds.RefreshToken = token.RefreshToken
	return &Session{
		webOnly:     true,
		clientID:    clientID,
		tokenSource: webAPITokenSource(clientID, token, *creds),
	}, nil
}

// NewWebAPISessionInteractive runs a single browser OAuth2 PKCE flow for Web API
// access without creating a go-librespot playback session. Existing librespot
// fields in spotify_credentials.json are preserved.
func NewWebAPISessionInteractive(ctx context.Context, clientID string) (*Session, error) {
	token, err := doWebAPIAuth(ctx, clientID)
	if err != nil {
		return nil, fmt.Errorf("spotify: %w", err)
	}
	var stored storedCreds
	if existing, loadErr := credsFile.Load(); loadErr == nil && existing != nil {
		stored = *existing
	}
	stored.RefreshToken = token.RefreshToken
	if err := credsFile.Save(&stored); err != nil {
		applog.UserError("spotify: failed to save credentials: %v", err)
	}
	return &Session{
		webOnly:     true,
		clientID:    clientID,
		tokenSource: webAPITokenSource(clientID, token, stored),
	}, nil
}

// newSessionFromStored creates a session from stored credentials.
// When silentOnly is true, it will not fall back to browser-based auth
// if the silent token refresh fails.
func newSessionFromStored(ctx context.Context, clientID string, creds *storedCreds, silentOnly bool) (*Session, error) {
	devID := creds.DeviceID
	if devID == "" {
		devID = generateDeviceID()
	}

	sess, err := session.NewSessionFromOptions(ctx, &session.Options{
		Log:        &librespot.NullLogger{},
		DeviceType: devicespb.DeviceType_COMPUTER,
		DeviceId:   devID,
		Credentials: session.StoredCredentials{
			Username: creds.Username,
			Data:     creds.Data,
		},
	})
	if err != nil {
		var loginErr *ap.AccesspointLoginError
		if errors.As(err, &loginErr) {
			return nil, fmt.Errorf("spotify: stored auth rejected: %w (%v)", playlist.ErrNeedsAuth, err)
		}
		return nil, fmt.Errorf("spotify: stored auth: %w", err)
	}

	stored := storedCreds{
		Username:     sess.Username(),
		Data:         sess.StoredCredentials(),
		DeviceID:     devID,
		RefreshToken: creds.RefreshToken,
	}
	if err := updateCreds(creds.RefreshToken, func(c *storedCreds) { *c = stored }); err != nil {
		applog.UserError("spotify: failed to save credentials: %v", err)
	}
	source, err := storedTokenSource(ctx, clientID, stored, silentOnly)
	if err != nil {
		sess.Close()
		return nil, err
	}

	s := &Session{
		sess:        sess,
		devID:       devID,
		clientID:    clientID,
		tokenSource: source,
	}
	if err := s.initPlayer(); err != nil {
		sess.Close()
		return nil, err
	}
	return s, nil
}

// storedTokenSource gets a Web API token for the stored sign-in creds. The
// spclient's login5 token is NOT suitable for Web API calls. It tries a silent
// refresh first (no browser) and falls back to interactive, unless silentOnly.
//
// The source is nil when silentOnly is set and creds has no refresh token.
// Tracks still stream via spclient then, and Web API calls return
// playlist.ErrNeedsAuth.
func storedTokenSource(ctx context.Context, clientID string, creds storedCreds, silentOnly bool) (oauth2.TokenSource, error) {
	var token *oauth2.Token
	if creds.RefreshToken != "" {
		var err error
		token, err = refreshStoredToken(ctx, clientID, creds)
		switch {
		case err == nil:
			creds.RefreshToken = token.RefreshToken
		case isInvalidGrant(err):
			// Dead refresh tokens never recover — clear so we don't repeat the
			// same failure on every launch.
			applog.UserError("spotify: stored refresh token is invalid; clearing credentials, please sign in again")
			if err := updateCreds(creds.RefreshToken, func(c *storedCreds) { *c = storedCreds{} }); err != nil {
				applog.Warn("spotify: failed to clear stored credentials: %v", err)
			}
			return nil, fmt.Errorf("spotify: %w", playlist.ErrNeedsAuth)
		case silentOnly:
			// Spotify did not reject the refresh token, so the next Web API
			// request tries it again.
			applog.Warn("spotify: web api token refresh failed, the next request tries again: %v", err)
			token = &oauth2.Token{RefreshToken: creds.RefreshToken}
		}
	}
	if token == nil {
		if silentOnly {
			applog.UserError("spotify: no stored web api token; sign in again to load the library")
			return nil, nil
		}
		var err error
		token, err = doWebAPIAuth(ctx, clientID)
		if err != nil {
			return nil, fmt.Errorf("stored session needs fresh Web API token: %w", err)
		}
		creds.RefreshToken = token.RefreshToken
		if err := credsFile.Save(&creds); err != nil {
			applog.UserError("spotify: failed to save credentials: %v", err)
		}
	}
	return webAPITokenSource(clientID, token, creds), nil
}

// oauthScopes are the Spotify Web API scopes needed for cliamp.
// See: https://developer.spotify.com/documentation/web-api/concepts/scopes
var oauthScopes = []string{
	// Playlist browsing
	"playlist-read-collaborative",
	"playlist-read-private",
	// Playlist modification (save queue, create playlists)
	"playlist-modify-public",
	"playlist-modify-private",
	// Streaming audio
	"streaming",
	// Library (liked songs, saved albums)
	"user-library-read",
	"user-library-modify",
	// User profile
	"user-read-private",
	// Playback state (current track, queue)
	"user-read-playback-state",
	"user-modify-playback-state",
	"user-read-currently-playing",
	// Recently played / top tracks
	"user-read-recently-played",
	"user-top-read",
	// Following (artists, users)
	"user-follow-read",
	"user-follow-modify",
}

// playbackOAuthScopes are requested through Spotify's keymaster client. Since
// August 2026, login5 rejects playback credentials minted by any other client.
var playbackOAuthScopes = []string{"streaming"}

// spotifyOAuthConfig returns the OAuth2 config for the given client ID.
func spotifyOAuthConfig(clientID string, scopes []string) *oauth2.Config {
	return &oauth2.Config{
		ClientID: clientID,
		Scopes:   scopes,
		Endpoint: spotifyoauth2.Endpoint,
	}
}

// silentTokenRefresh uses a stored refresh token to get a new access token
// without opening a browser.
func silentTokenRefresh(ctx context.Context, clientID, refreshToken string) (*oauth2.Token, error) {
	conf := spotifyOAuthConfig(clientID, oauthScopes)
	src := conf.TokenSource(oauthContext(ctx), &oauth2.Token{RefreshToken: refreshToken})
	return src.Token()
}

// refreshStoredToken gets a new access token for the stored sign-in creds and
// saves the refresh token that Spotify sends with it.
//
// Spotify can replace a refresh token at its first use and then rejects the old
// one. So refreshStoredToken holds the lock of the stored sign-in until the new
// refresh token is in the file. It starts with the refresh token that the file
// has for the same user, because another cliamp process can have replaced the
// one in creds.
func refreshStoredToken(ctx context.Context, clientID string, creds storedCreds) (*oauth2.Token, error) {
	defer lockCreds()()

	used := creds.RefreshToken
	if stored, err := credsFile.Load(); err == nil && stored.Username == creds.Username && stored.RefreshToken != "" {
		used = stored.RefreshToken
	}
	token, err := silentTokenRefresh(ctx, clientID, used)
	if isInvalidGrant(err) && used != creds.RefreshToken {
		// The stored sign-in can be for a different client ID.
		used = creds.RefreshToken
		token, err = silentTokenRefresh(ctx, clientID, used)
	}
	if err != nil {
		return nil, err
	}
	if token.RefreshToken != used {
		if err := updateCredsLocked(used, func(c *storedCreds) { c.RefreshToken = token.RefreshToken }); err != nil {
			applog.UserError("spotify: failed to persist rotated refresh token: %v", err)
		}
	}
	return token, nil
}

// storedTokenRefresher is the token source of refreshStoredToken.
type storedTokenRefresher struct {
	clientID string
	creds    storedCreds
}

func (r *storedTokenRefresher) Token() (*oauth2.Token, error) {
	token, err := refreshStoredToken(context.Background(), r.clientID, r.creds)
	if err != nil {
		return nil, err
	}
	r.creds.RefreshToken = token.RefreshToken
	return token, nil
}

// persistingTokenSource saves refresh-token rotations without making a usable
// access token fail when credential persistence itself fails.
type persistingTokenSource struct {
	source       oauth2.TokenSource
	persist      func(string) error
	mu           sync.Mutex
	refreshToken string
}

func (s *persistingTokenSource) Token() (*oauth2.Token, error) {
	token, err := s.source.Token()
	if err != nil {
		return nil, err
	}
	if token.RefreshToken == "" {
		return token, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if token.RefreshToken == s.refreshToken {
		return token, nil
	}
	s.refreshToken = token.RefreshToken
	if err := s.persist(token.RefreshToken); err != nil {
		applog.UserError("spotify: failed to persist rotated refresh token: %v", err)
	}
	return token, nil
}

// webAPITokenSource returns a source that refreshes token when it expires and
// keeps the refresh token of the stored sign-in creds up to date.
func webAPITokenSource(clientID string, token *oauth2.Token, creds storedCreds) oauth2.TokenSource {
	refresher := &storedTokenRefresher{clientID: clientID, creds: creds}
	refresher.creds.RefreshToken = token.RefreshToken
	return &persistingTokenSource{
		source:       oauth2.ReuseTokenSource(token, refresher),
		refreshToken: creds.RefreshToken,
		// The refresher saved the refresh token already. This saves it when that
		// failed, or when the caller did not save token.
		persist: func(refreshToken string) error {
			if err := updateCreds(creds.RefreshToken, func(c *storedCreds) { c.RefreshToken = refreshToken }); err != nil {
				return err
			}
			creds.RefreshToken = refreshToken
			return nil
		},
	}
}

// isInvalidGrant reports whether err is an OAuth2 invalid_grant response
// from the token endpoint, indicating the refresh token is dead and
// retrying with the same token will not succeed.
func isInvalidGrant(err error) bool {
	var rerr *oauth2.RetrieveError
	if !errors.As(err, &rerr) {
		return false
	}
	return rerr.ErrorCode == "invalid_grant"
}

// oauthCallbackHTML is the page after the last callback. The browser gets it
// before the token exchange and the login, which can still fail. The page
// therefore says that cliamp has the result.
const oauthCallbackHTML = `<!DOCTYPE html>
<html><head><meta charset="utf-8"><title>cliamp</title></head>
<body style="font-family:system-ui;display:flex;justify-content:center;align-items:center;height:100vh;margin:0;background:#1a1a2e;color:#e0e0e0">
<div style="text-align:center">
<h2>Return to cliamp</h2>
<p>cliamp completes the sign-in and shows the result. You can close this tab.</p>
<script>setTimeout(function(){window.close()},1500)</script>
</div></body></html>`

type oauthFlow struct {
	name     string
	clientID string
	scopes   []string
}

type pendingOAuthFlow struct {
	oauthFlow
	config   *oauth2.Config
	verifier string
	state    string
	authURL  string
}

type oauthCallback struct {
	flow int
	code string
	err  error
}

func oauthCallbackHandler(pending []pendingOAuthFlow, callbackCh chan<- oauthCallback) http.Handler {
	byState := make(map[string]int, len(pending))
	for i, flow := range pending {
		byState[flow.state] = i
	}

	seen := make(map[string]bool, len(pending))
	var mu sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state := r.URL.Query().Get("state")
		flow, ok := byState[state]
		if !ok {
			http.Error(w, "invalid OAuth state", http.StatusBadRequest)
			return
		}

		code := r.URL.Query().Get("code")
		oauthErr := r.URL.Query().Get("error")
		if code == "" && oauthErr == "" {
			http.Error(w, "OAuth callback contains no code", http.StatusBadRequest)
			return
		}

		mu.Lock()
		first := !seen[state]
		seen[state] = true
		mu.Unlock()
		if first {
			result := oauthCallback{flow: flow, code: code}
			if oauthErr != "" {
				result.err = fmt.Errorf("spotify returned %s", oauthErr)
			}
			callbackCh <- result
		}

		if oauthErr != "" {
			http.Error(w, "Spotify authorization failed", http.StatusBadRequest)
			return
		}
		if flow+1 < len(pending) {
			http.Redirect(w, r, pending[flow+1].authURL, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(oauthCallbackHTML))
	})
}

// performOAuth2PKCE runs one OAuth2 PKCE flow and returns its token.
func performOAuth2PKCE(ctx context.Context, clientID string, scopes []string) (*oauth2.Token, error) {
	tokens, err := performOAuth2PKCEFlows(ctx, []oauthFlow{{name: "web api", clientID: clientID, scopes: scopes}})
	if err != nil {
		return nil, err
	}
	return tokens[0], nil
}

// callbackTurn lets one sign-in at a time use the callback port.
var callbackTurn = make(chan struct{}, 1)

// listenForCallback opens the port for the callbacks of a sign-in with
// clientID. Spotify accepts any loopback port for the built-in client, so that
// client uses a free port when another program has CallbackPort.
func listenForCallback(clientID string) (net.Listener, error) {
	lis, err := net.Listen("tcp", callbackAddress())
	if err == nil {
		return lis, nil
	}
	if clientID != DefaultClientID {
		return nil, fmt.Errorf("port %d is busy, close the program that uses it and try again: %w", CallbackPort, err)
	}
	lis, err = net.Listen("tcp", net.JoinHostPort(callbackHost, "0"))
	if err != nil {
		return nil, fmt.Errorf("listen on a free port: %w", err)
	}
	applog.UserWarn("spotify: port %d is busy, so the sign-in uses port %d", CallbackPort, lis.Addr().(*net.TCPAddr).Port)
	return lis, nil
}

// performOAuth2PKCEFlows opens one browser journey for one or more OAuth
// authorizations. Each callback redirects the same tab to the next flow, so a
// custom Web API client can be followed by keymaster playback authorization
// without relying on the browser to foreground a second tab.
func performOAuth2PKCEFlows(ctx context.Context, flows []oauthFlow) ([]*oauth2.Token, error) {
	if len(flows) == 0 {
		return nil, fmt.Errorf("no OAuth flows configured")
	}

	// A cancelled sign-in can still hold the port for a moment.
	select {
	case callbackTurn <- struct{}{}:
		defer func() { <-callbackTurn }()
	case <-ctx.Done():
		return nil, fmt.Errorf("authentication cancelled: %w", ctx.Err())
	}
	lis, err := listenForCallback(flows[0].clientID)
	if err != nil {
		return nil, err
	}
	defer lis.Close() // always release the port

	pending := make([]pendingOAuthFlow, len(flows))
	for i, flow := range flows {
		conf := spotifyOAuthConfig(flow.clientID, flow.scopes)
		conf.RedirectURL = fmt.Sprintf("http://%s/login", lis.Addr())
		verifier := oauth2.GenerateVerifier()
		state := oauth2.GenerateVerifier()
		pending[i] = pendingOAuthFlow{
			oauthFlow: flow,
			config:    conf,
			verifier:  verifier,
			state:     state,
			authURL:   conf.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)),
		}
	}

	callbackCh := make(chan oauthCallback, len(flows))
	// Close each connection after its response. The browser then cannot
	// send the callback of a later sign-in to this server after it stops.
	srv := &http.Server{Handler: oauthCallbackHandler(pending, callbackCh)}
	srv.SetKeepAlivesEnabled(false)
	go func() {
		if err := srv.Serve(lis); err != nil && !errors.Is(err, net.ErrClosed) {
			applog.UserError("spotify: auth callback server error: %v", err)
		}
	}()

	authURLObserver.Notify("spotify", pending[0].authURL)
	_ = browser.Open(pending[0].authURL) // best-effort — user can open the URL manually if this fails

	tokens := make([]*oauth2.Token, len(pending))
	for remaining := len(pending); remaining > 0; remaining-- {
		select {
		case result := <-callbackCh:
			flow := pending[result.flow]
			if result.err != nil {
				return nil, fmt.Errorf("%s authorization: %w", flow.name, result.err)
			}
			token, err := flow.config.Exchange(oauthContext(ctx), result.code, oauth2.VerifierOption(flow.verifier))
			if err != nil {
				return nil, fmt.Errorf("%s token exchange: %w", flow.name, err)
			}
			tokens[result.flow] = token
		case <-ctx.Done():
			return nil, fmt.Errorf("authentication cancelled: %w", ctx.Err())
		}
	}
	return tokens, nil
}

// doWebAPIAuth performs an OAuth2 PKCE flow to get a fresh Web API access token.
// Opens a browser for user consent, returns the full token (including refresh token).
func doWebAPIAuth(ctx context.Context, clientID string) (*oauth2.Token, error) {
	token, err := performOAuth2PKCE(ctx, clientID, oauthScopes)
	if err != nil {
		return nil, err
	}
	applog.Info("spotify: web api token refreshed")
	return token, nil
}

// interactiveOAuthFlows returns the authorization sequence for a new session.
// The built-in client already is keymaster, so it needs only one flow.
func interactiveOAuthFlows(clientID string) []oauthFlow {
	if clientID == DefaultClientID {
		return []oauthFlow{{name: "web api and playback", clientID: clientID, scopes: oauthScopes}}
	}
	return []oauthFlow{
		{name: "web api", clientID: clientID, scopes: oauthScopes},
		{name: "playback", clientID: DefaultClientID, scopes: playbackOAuthScopes},
	}
}

func newInteractiveSession(ctx context.Context, clientID string) (*Session, error) {
	devID := generateDeviceID()

	tokens, err := performOAuth2PKCEFlows(ctx, interactiveOAuthFlows(clientID))
	if err != nil {
		return nil, fmt.Errorf("spotify: %w", err)
	}
	webToken := tokens[0]
	playbackToken := tokens[len(tokens)-1]

	username, _ := playbackToken.Extra("username").(string)
	accessToken := playbackToken.AccessToken

	// Create go-librespot session using the keymaster-issued playback token.
	sess, err := session.NewSessionFromOptions(ctx, &session.Options{
		Log:        &librespot.NullLogger{},
		DeviceType: devicespb.DeviceType_COMPUTER,
		DeviceId:   devID,
		Credentials: session.SpotifyTokenCredentials{
			Username: username,
			Token:    accessToken,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("spotify: session from token: %w", err)
	}

	// Persist stored credentials + refresh token for future sessions.
	stored := storedCreds{
		Username:     sess.Username(),
		Data:         sess.StoredCredentials(),
		DeviceID:     devID,
		RefreshToken: webToken.RefreshToken,
	}
	if err := credsFile.Save(&stored); err != nil {
		applog.UserError("spotify: failed to save credentials: %v", err)
	}

	s := &Session{
		sess:        sess,
		devID:       devID,
		clientID:    clientID,
		tokenSource: webAPITokenSource(clientID, webToken, stored),
	}
	if err := s.initPlayer(); err != nil {
		sess.Close()
		return nil, err
	}
	return s, nil
}

// countryWait is the time limit for the country of the account. Spotify sends
// it right after the login.
const countryWait = 2 * time.Second

// accountCountry returns the first country code in packets, for example "NO".
// It returns "" when the connection closes or no country arrives in time.
//
// Spotify sends the country again after each reconnect, and the access point
// stops until a receiver takes the packet. So accountCountry reads packets in
// the background until the access point closes the channel.
func accountCountry(packets <-chan ap.Packet) string {
	country := make(chan string, 1)
	go func() {
		defer close(country)
		for packet := range packets {
			select {
			case country <- string(packet.Payload):
			default:
			}
		}
	}()
	select {
	case code := <-country:
		return code
	case <-time.After(countryWait):
		applog.Warn("spotify: the access point sent no country, so cliamp does not check the license of a track")
		return ""
	}
}

// initPlayer creates the go-librespot player. We only use NewStream() for
// decoded AudioSources — audio output is routed through cliamp's Beep pipeline,
// not go-librespot's output backend.
func (s *Session) initPlayer() error {
	// go-librespot plays a track only when it is licensed for this country, or
	// else looks for a version that is. An empty country turns the check off.
	countryCode := accountCountry(s.sess.Accesspoint().Receive(ap.PacketTypeCountryCode))
	p, err := librespotPlayer.NewPlayer(&librespotPlayer.Options{
		Spclient:             s.sess.Spclient(),
		AudioKey:             s.sess.AudioKey(),
		Events:               s.sess.Events(),
		Log:                  &librespot.NullLogger{},
		CountryCode:          &countryCode,
		NormalisationEnabled: true,
		AudioBackend:         "pipe",
		AudioOutputPipe:      os.DevNull,
	})
	if err != nil {
		return fmt.Errorf("spotify: player init: %w", err)
	}
	s.player = p
	return nil
}

// NewStream creates a decoded audio stream for the given Spotify track ID,
// starting at positionMs. The caller must retain and invoke the returned
// cancel function for the lifetime of a successful stream. ctx bounds setup
// independently of that lifetime.
//
// Holds s.mu.RLock() across the librespot network call. Multiple concurrent
// NewStream callers can run in parallel (RLock is shared), so rapid track
// skipping does not serialize. reconnect() and Close() take the full Lock and
// will wait for in-flight callers to finish before tearing down the player —
// without this, the swap could call oldPlayer.Close() while we are still
// reading from it. webAPIOnce holds the RLock only to read the token source,
// not during its HTTP call.
func (s *Session) NewStream(ctx context.Context, spotID librespot.SpotifyId, bitrate int, positionMs int64) (*librespotPlayer.Stream, context.CancelFunc, error) {
	streamCtx, cancel := context.WithCancel(context.Background())
	client := newSpotifyStreamHTTPClient(streamCtx, chunkTransport, chunkStallTimeout)

	return awaitSpotifyStream(ctx, cancel, func() (*librespotPlayer.Stream, error) {
		s.mu.RLock()
		defer s.mu.RUnlock()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if s.player == nil {
			return nil, fmt.Errorf("spotify: session closed")
		}
		return s.player.NewStream(ctx, client, spotID, bitrate, positionMs)
	})
}

// sessionCloseWait is the time limit of Close. Tests shorten it.
var sessionCloseWait = 2 * time.Second

// Close releases all session and player resources.
//
// go-librespot connects again after a network loss for up to 15 minutes. Its
// close and a stream setup that holds s.mu wait for the end of that. So Close
// returns after sessionCloseWait, and the release goes on in the background.
func (s *Session) Close() {
	released := make(chan struct{})
	go func() {
		defer close(released)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.closed = true
		if s.player != nil {
			s.player.Close()
			s.player = nil
		}
		if s.sess != nil {
			s.sess.Close()
			s.sess = nil
		}
	}()
	select {
	case <-released:
	case <-time.After(sessionCloseWait):
		applog.Warn("spotify: the session did not close in %v, cliamp does not wait for it", sessionCloseWait)
	}
}

// Reconnect rebuilds the session from stored credentials (no browser).
// Returns an error if stored credentials are missing or the refresh fails.
// Calls at the same time share one build, see sharedCall.
func (s *Session) Reconnect(ctx context.Context) error {
	return s.rebuilding.do(func() error { return s.reconnect(ctx, newSessionSilent) })
}

// ReconnectInteractive forces a fresh browser-based OAuth2 flow.
// Stored credentials are preserved until the new session succeeds —
// newInteractiveSession overwrites them via credsFile.Save on success.
func (s *Session) ReconnectInteractive(ctx context.Context) error {
	s.mu.RLock()
	webOnly := s.webOnly
	s.mu.RUnlock()
	if webOnly {
		return s.reconnect(ctx, NewWebAPISessionInteractive)
	}
	return s.reconnect(ctx, newInteractiveSession)
}

// reconnect replaces the live session using the provided builder function.
// The new session is established before tearing down the old one to avoid a
// window where s.sess/s.player are nil (which would crash concurrent callers).
//
// The swap-and-teardown phase is done under s.mu (full Lock), which waits for
// any in-flight NewStream RLockers to drain. This guarantees that
// oldPlayer.Close() is never called while a NewStream is still using the
// old player pointer.
func (s *Session) reconnect(ctx context.Context, build func(context.Context, string) (*Session, error)) error {
	s.mu.RLock()
	closed := s.closed
	clientID := s.clientID
	s.mu.RUnlock()
	if closed {
		return errors.New("spotify: session closed")
	}

	newSess, err := build(ctx, clientID)
	if err != nil {
		return fmt.Errorf("spotify: reconnect: %w", err)
	}

	// Swap and tear down the old session under a single write lock so
	// in-flight NewStream calls finish before oldPlayer.Close() runs. The
	// expensive build() above happened lock-free. The old session closes
	// without the lock, because that can take minutes. See Close.
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		newSess.Close()
		return errors.New("spotify: session closed")
	}
	oldPlayer := s.player
	oldSess := s.sess
	s.sess = newSess.sess
	s.player = newSess.player
	s.devID = newSess.devID
	s.tokenSource = newSess.tokenSource
	if oldPlayer != nil {
		oldPlayer.Close()
	}
	if oldSess != nil {
		go oldSess.Close()
	}
	s.mu.Unlock()

	// Prevent newSess.Close() from tearing down the resources we just adopted.
	newSess.mu.Lock()
	newSess.sess = nil
	newSess.player = nil
	newSess.mu.Unlock()

	const reauthMsg = "spotify: re-authenticated successfully"
	applog.Info(reauthMsg)
	applog.Status(reauthMsg)
	return nil
}

func generateDeviceID() string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
