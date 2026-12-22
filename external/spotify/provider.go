package spotify

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// Compile-time interface checks.
var (
	_ provider.Searcher             = (*SpotifyProvider)(nil)
	_ provider.PlaylistWriter       = (*SpotifyProvider)(nil)
	_ provider.PlaylistCreator      = (*SpotifyProvider)(nil)
	_ provider.CustomStreamer       = (*SpotifyProvider)(nil)
	_ provider.Closer               = (*SpotifyProvider)(nil)
	_ provider.TrackPager           = (*SpotifyProvider)(nil)
	_ playlist.Refresher            = (*SpotifyProvider)(nil)
	_ provider.PlaylistTargetFilter = (*SpotifyProvider)(nil)
	_ playlist.Authenticator        = (*SpotifyProvider)(nil)
	_ provider.Relater              = (*SpotifyProvider)(nil)
)

// Options configures a SpotifyProvider.
type Options struct {
	Session  *Session
	ClientID string
	Bitrate  int
	Backend  string // "" or "librespot" (default), or "soloist"
	Soloist  SoloistOptions
}

// SpotifyProvider implements playlist.Provider using the Spotify Web API
// for playlist/track metadata and either go-librespot or Spotify Soloist
// for audio streaming.
type SpotifyProvider struct {
	session    *Session
	building   sharedCall // the session build that runs, see ensureSession
	clientID   string
	bitrate    int
	soloist    *soloistController // non-nil when backend == "soloist"
	userID     string             // Spotify user ID, fetched lazily on first Playlists() call
	meFetched  bool               // /v1/me has been attempted this session; suppresses retry on failure
	mu         sync.Mutex
	trackCache map[string]*playlistCache // playlist ID → cache entry
	pending    map[string]*pendingTracks
	authCancel context.CancelFunc // cancels any in-progress OAuth flow
	authGen    uint64             // counts sign-ins, so a call clears only its own authCancel

	// Playlist list cache to avoid redundant API calls on provider switch.
	listCache   []playlist.PlaylistInfo
	listCacheAt time.Time
	writable    map[string]bool // playlist IDs the user owns or collaborates on
}

// New creates a SpotifyProvider. If session is nil, authentication is
// deferred until the user first selects the Spotify provider.
// bitrate sets the preferred Spotify stream quality in kbps (96, 160, or 320).
func New(session *Session, clientID string, bitrate int) *SpotifyProvider {
	return NewWithOptions(Options{
		Session:  session,
		ClientID: clientID,
		Bitrate:  bitrate,
	})
}

// NewWithOptions creates a SpotifyProvider with full backend configuration.
func NewWithOptions(opts Options) *SpotifyProvider {
	var soloistCtrl *soloistController
	if strings.EqualFold(strings.TrimSpace(opts.Backend), "soloist") {
		soloistCtrl = newSoloistController(opts.Soloist)
	}
	return &SpotifyProvider{
		session:    opts.Session,
		clientID:   opts.ClientID,
		bitrate:    opts.Bitrate,
		soloist:    soloistCtrl,
		trackCache: make(map[string]*playlistCache),
		pending:    make(map[string]*pendingTracks),
		writable:   make(map[string]bool),
	}
}

// UsesSoloist reports whether this provider plays audio through Spotify Soloist.
func (p *SpotifyProvider) UsesSoloist() bool {
	return p != nil && p.soloist != nil
}

// UsesPCMCapture reports whether Soloist routes audio through cliamp's
// Beep pipeline via PipeWire PCM capture on Linux or a Core Audio tap on macOS.
func (p *SpotifyProvider) UsesPCMCapture() bool {
	return p != nil && p.soloist != nil && p.soloist.UsesPCMCapture()
}

// ExternalPlayer returns the direct Soloist ExternalPlayer when the provider
// uses Soloist, or nil otherwise.
func (p *SpotifyProvider) ExternalPlayer() player.ExternalPlayer {
	if p == nil || p.soloist == nil {
		return nil
	}
	return p.soloist.DirectPlayer()
}

// newSessionSilent creates a session from stored credentials. Tests replace it.
var newSessionSilent = NewSessionSilent

// newWebAPISessionSilent creates a Web-API-only session for Soloist mode. Tests replace it.
var newWebAPISessionSilent = NewWebAPISessionSilent

// ensureSession tries to create a session using stored credentials only
// (no browser). Returns playlist.ErrNeedsAuth if interactive sign-in is needed.
// Calls at the same time share one build, see sharedCall.
func (p *SpotifyProvider) ensureSession() error {
	p.mu.Lock()
	ready := p.session != nil
	p.mu.Unlock()
	if ready {
		return nil
	}
	return p.building.do(p.buildSession)
}

// buildSession creates the session for ensureSession, unless an earlier build
// or a sign-in already did.
func (p *SpotifyProvider) buildSession() error {
	p.mu.Lock()
	if p.session != nil {
		p.mu.Unlock()
		return nil
	}
	clientID := p.clientID
	useSoloist := p.soloist != nil
	p.mu.Unlock()

	if clientID == "" {
		return fmt.Errorf("spotify: no client ID available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var (
		sess *Session
		err  error
	)
	if useSoloist {
		sess, err = newWebAPISessionSilent(ctx, clientID)
	} else {
		sess, err = newSessionSilent(ctx, clientID)
	}
	if err != nil {
		if errors.Is(err, playlist.ErrNeedsAuth) {
			return playlist.ErrNeedsAuth
		}
		return err
	}
	p.mu.Lock()
	if p.session != nil {
		p.mu.Unlock()
		sess.Close()
		return nil
	}
	p.session = sess
	p.resetSessionScopedStateLocked()
	p.mu.Unlock()
	return nil
}

// signIn runs the interactive sign-in. It reconnects existing when it is not
// nil and then returns no new session. Tests replace it.
var signIn = func(ctx context.Context, clientID string, existing *Session) (*Session, error) {
	if existing != nil {
		return nil, existing.ReconnectInteractive(ctx)
	}
	return NewSession(ctx, clientID)
}

// signInWebAPI runs interactive Web-API-only sign-in for Soloist mode. Tests replace it.
var signInWebAPI = func(ctx context.Context, clientID string, existing *Session) (*Session, error) {
	if existing != nil {
		return nil, existing.ReconnectInteractive(ctx)
	}
	return NewWebAPISessionInteractive(ctx, clientID)
}

// Authenticate runs the interactive sign-in flow (opens browser, waits for callback).
// Any previous in-progress OAuth flow is cancelled first to free the callback port.
//
// The UI asks for sign-in only after a call returned ErrNeedsAuth. When a
// session already exists at that point, its Web API token is missing or its
// stream keys were rejected, so the session is rebuilt through the browser.
func (p *SpotifyProvider) Authenticate() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// Cancel the old flow and register this one in one lock hold, so a
	// newer call or Close always finds the flow that runs.
	p.mu.Lock()
	clientID := p.clientID
	if clientID == "" {
		p.mu.Unlock()
		return fmt.Errorf("spotify: no client ID available")
	}
	if p.authCancel != nil {
		p.authCancel()
	}
	p.authGen++
	gen := p.authGen
	p.authCancel = cancel
	existing := p.session
	useSoloist := p.soloist != nil
	p.mu.Unlock()

	var (
		sess *Session
		err  error
	)
	if useSoloist {
		sess, err = signInWebAPI(ctx, clientID, existing)
	} else {
		sess, err = signIn(ctx, clientID, existing)
	}

	var toClose *Session
	p.mu.Lock()
	if p.authGen == gen {
		p.authCancel = nil
	}
	if err == nil {
		if sess != nil {
			if p.authGen != gen {
				toClose = sess
			} else {
				if p.session != nil && p.session != sess {
					toClose = p.session
				}
				p.session = sess
				p.resetSessionScopedStateLocked()
			}
		} else {
			p.resetSessionScopedStateLocked()
		}
	}
	p.mu.Unlock()
	if toClose != nil {
		toClose.Close()
	}
	if err != nil {
		return err
	}
	return nil
}

// Close releases the session if one was created.
func (p *SpotifyProvider) Close() {
	p.mu.Lock()
	p.authGen++
	if p.authCancel != nil {
		p.authCancel()
		p.authCancel = nil
	}
	sess := p.session
	p.session = nil
	if sess != nil {
		p.resetSessionScopedStateLocked()
	}
	soloistCtrl := p.soloist
	p.mu.Unlock()
	if soloistCtrl != nil {
		soloistCtrl.Close()
	}
	if sess != nil {
		sess.Close()
	}
}

// Refresh drops the cached playlist list and track lists, so the next load
// reads them from Spotify. Implements playlist.Refresher.
func (p *SpotifyProvider) Refresh() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.listCache = nil
	p.trackCache = make(map[string]*playlistCache)
	clear(p.pending)
	clear(p.writable)
}

// resetSessionScopedStateLocked clears /v1/me-derived caches when the session
// changes. The playlist list goes too, because playlist ownership decides
// which playlists are writable. The track lists go, because Liked Songs belongs
// to the account. p.mu must be held.
func (p *SpotifyProvider) resetSessionScopedStateLocked() {
	p.userID = ""
	p.meFetched = false
	p.listCache = nil
	clear(p.trackCache)
	clear(p.pending)
	clear(p.writable)
}

func (p *SpotifyProvider) Name() string { return "Spotify" }
