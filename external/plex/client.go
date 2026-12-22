// Package plex implements a playlist.Provider for Plex Media Server.
package plex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/internal/netdiag"
)

// maxResponseBody limits API responses to 10 MB to prevent unbounded memory growth.
const maxResponseBody = 10 << 20

// apiClient is used for all Plex API calls with a finite timeout.
// It is distinct from httpclient.Streaming (which has no timeout) used for audio streams.
//
// It follows a redirect only on the same server, so the token in the
// X-Plex-Token header never reaches another host.
var apiClient = httpclient.SameServer(httpclient.NewAPI(30 * time.Second))

// Client speaks to a Plex Media Server over its HTTP API.
type Client struct {
	mu        sync.Mutex // guards baseURL, token and account.connected
	baseURL   string     // e.g. "http://192.168.1.10:32400"
	token     string     // X-Plex-Token used with the current server
	clientID  string     // device identity sent with Plex requests
	libraries []string   // if non-empty, MusicSections filters to these titles (case-insensitive)
	account   *accountBinding
	// refresh asks endpoint to find the server address again. It is set
	// without c.mu, which endpoint holds for a whole lookup, so the UI
	// goroutine never waits on plex.tv.
	refresh atomic.Bool

	machineMu sync.Mutex
	machineID string
}

// NewClient returns a Client for the given server URL and authentication token.
// libraries is an optional list of music library names to restrict MusicSections to.
// When not provided, all music libraries will be loaded
func NewClient(baseURL, token string, libraries ...string) *Client {
	return &Client{baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"), token: token, clientID: accountProduct, libraries: libraries}
}

// accountBinding holds what a browser sign-in saved: the account token and
// the selected server. The client finds the server's address through plex.tv.
type accountBinding struct {
	api       *AccountAPI
	token     string
	clientID  string
	serverID  string
	connected bool
}

// NewAccountClient returns a client for the server a browser sign-in
// selected. It finds the server's address through plex.tv before its first
// request, so the same config works at home and away.
func NewAccountClient(accountToken, clientID, serverID string, libraries ...string) *Client {
	return newAccountClient(accountToken, clientID, serverID, NewAccountAPI(), libraries...)
}

func newAccountClient(accountToken, clientID, serverID string, api *AccountAPI, libraries ...string) *Client {
	return &Client{
		clientID:  clientID,
		libraries: libraries,
		account: &accountBinding{
			api:      api,
			token:    accountToken,
			clientID: clientID,
			serverID: serverID,
		},
	}
}

// endpoint returns the server address and token for one request. An
// account-backed client finds them through plex.tv on the first call, and
// again after the address failed or RefreshConnection asked for it. When
// that later lookup gets no answer from plex.tv, endpoint keeps the last
// address if it still answers as the server without a token. An answer from
// plex.tv is final: a rejected token or a missing server is returned.
func (c *Client) endpoint(ctx context.Context) (baseURL, token string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.account != nil && c.refresh.Swap(false) {
		c.account.connected = false
	}
	if c.account != nil && !c.account.connected {
		if c.baseURL != "" {
			c.account.closeIdleConnections()
		}
		server, err := c.account.api.ConnectServer(ctx, c.account.token, c.account.clientID, c.account.serverID)
		switch {
		case err == nil:
			c.baseURL = server.URL
			c.token = server.AccessToken
		case c.baseURL == "" || !noAnswer(err) || c.account.verify(ctx, c.baseURL) != nil:
			return "", "", err
		default:
			applog.Info("plex: find server address: %v; keeping the last address", err)
		}
		c.account.connected = true
	}
	return c.baseURL, c.token, nil
}

// noAnswer reports whether a server lookup failed before plex.tv answered.
func noAnswer(err error) bool {
	_, ok := errors.AsType[lookupError](err)
	return ok
}

// responseHeaderTimeout bounds the wait for a server's response headers on
// one attempt of an account-backed client, when the address also fails a
// check. A dead address then fails in seconds, not after the full request
// timeout, and send can move to another address. Tests shorten it.
var responseHeaderTimeout = 10 * time.Second

// send runs one request against the current server address; build makes it
// for a base URL and token. When an account-backed client cannot reach the
// address, send drops it, finds one through plex.tv and retries once, so a
// dead local, remote or relay address does not end the session. The first
// attempt gives up on an address that sends no headers and fails a check, as
// doWithHeaderDeadline describes. The retry waits the full request timeout:
// its address has just answered the lookup, so a late answer there is a slow
// server, not a dead address. An HTTP error response is returned as it is.
// label names the call in errors.
//
// On a plain-HTTP address of an account-backed client, send first checks
// without the token that the address still answers as the server: after a
// network change another host can hold it. An HTTPS address needs no check,
// since its certificate belongs to the server. A failed check counts as an
// unreachable address.
//
// Without retry the request goes out once: a write that got no answer may
// have reached the server, so sending it again could apply it twice. Its
// address is dropped all the same, so the next request finds another one.
// A request that the address check stopped did not go out, so it goes to
// the next address also without retry.
func (c *Client) send(ctx context.Context, label string, retry bool, build func(baseURL, token string) (*http.Request, error)) (*http.Response, error) {
	for retried := false; ; retried = true {
		baseURL, token, err := c.endpoint(ctx)
		if err != nil {
			return nil, fmt.Errorf("plex: %s: %w", label, err)
		}
		req, err := build(baseURL, token)
		if err != nil {
			return nil, fmt.Errorf("plex: %s: %w", label, scrubURLError(err))
		}
		err = c.verifyPlainRoute(ctx, baseURL)
		sent := err == nil
		if sent {
			var resp *http.Response
			if resp, err = c.do(req, baseURL, !retried); err == nil {
				return resp, nil
			}
		}
		err = scrubURLError(err)
		// The address goes even when this was the retry, so the next
		// request does not wait on it again.
		if ctx.Err() != nil || !c.dropRoute(baseURL) || retried || (sent && !retry) {
			return nil, fmt.Errorf("plex: %s: server unreachable: %w", label, netdiag.Explain(err))
		}
		applog.Info("plex: %s: %v; finding another server address", label, netdiag.Explain(err))
	}
}

// dropRoute makes the next request find the server address again when
// baseURL is still the current one. It reports whether that is possible: a
// manual client has only its configured URL.
func (c *Client) dropRoute(baseURL string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.account == nil {
		return false
	}
	if c.baseURL == baseURL {
		c.account.connected = false
	}
	return true
}

// do sends one request to baseURL. With failFast an account-backed client
// gives up on a request with no headers when the address also fails a
// check, so it can move to another address. A manual client has no other
// address and keeps the client's own timeout.
func (c *Client) do(req *http.Request, baseURL string, failFast bool) (*http.Response, error) {
	if c.account == nil || !failFast {
		return apiClient.Do(req)
	}
	return doWithHeaderDeadline(apiClient, req, func(ctx context.Context) error {
		return c.account.verify(ctx, baseURL)
	})
}

// doWithHeaderDeadline sends req. When no response headers arrive within
// half of responseHeaderTimeout, it calls check, which reports whether the
// address of req still answers. The request is cancelled when the check
// fails or gives no answer by responseHeaderTimeout. When the check passes,
// the request keeps the timeout of client. A check that passes proves the
// address only: the server is slow, or the connection of req broke while the
// address still answers. The deadline does not limit the body read. A
// cancelled request fails even if headers arrived at the same moment: the
// cancel may already be on its way to the body.
func doWithHeaderDeadline(client *http.Client, req *http.Request, check func(context.Context) error) (*http.Response, error) {
	ctx, cancel := context.WithCancel(req.Context())
	timeout := responseHeaderTimeout
	checkCtx, stopCheck := context.WithTimeout(req.Context(), timeout)
	defer stopCheck()
	// The response and a failed check race. The first to set decided wins.
	var decided atomic.Bool
	var checkErr error
	timer := time.AfterFunc(timeout/2, func() {
		if checkErr = check(checkCtx); checkErr != nil && decided.CompareAndSwap(false, true) {
			cancel()
		}
	})
	resp, err := client.Do(req.WithContext(ctx))
	timer.Stop()
	if decided.CompareAndSwap(false, true) {
		if err != nil {
			cancel()
			return nil, err
		}
		resp.Body = cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
		return resp, nil
	}
	if err == nil {
		resp.Body.Close()
	}
	if err = req.Context().Err(); err == nil {
		err = fmt.Errorf("no response in %s, and the address check failed: %w", timeout/2, checkErr)
	}
	return nil, err
}

// cancelOnClose releases a request context when its response body closes.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelOnClose) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

// CheckRoute makes sure an account-backed client has an address that
// answers as its server. A stream goes to the player, not through send, so
// an address that died during playback is found here, before the next
// track's URL is built on it. The check sends no token: after a network
// change the cached local address can belong to another host. When the
// address fails, CheckRoute finds one again, once. A manual client has no
// other address and makes no request.
func (c *Client) CheckRoute() error {
	account := c.account
	if account == nil {
		return nil
	}
	ctx := context.Background()
	for retried := false; ; retried = true {
		baseURL, _, err := c.endpoint(ctx)
		if err != nil {
			return fmt.Errorf("plex: find server address: %w", err)
		}
		err = account.verify(ctx, baseURL)
		if err == nil {
			return nil
		}
		c.dropRoute(baseURL)
		if retried {
			return fmt.Errorf("plex: check server address: %w", netdiag.Explain(err))
		}
		applog.Info("plex: check server address: %v; finding another server address", netdiag.Explain(err))
	}
}

// closeIdleConnections drops the connections kept open for reuse. After a
// network change they are dead, and a request sent into one waits for its
// whole timeout, so a new lookup must not start on them.
func (a *accountBinding) closeIdleConnections() {
	apiClient.CloseIdleConnections()
	a.api.client.CloseIdleConnections()
	httpclient.Streaming.CloseIdleConnections()
}

// verify checks without a token that baseURL answers as the selected
// server. The error does not name the URL.
func (a *accountBinding) verify(ctx context.Context, baseURL string) error {
	ctx, cancel := context.WithTimeout(ctx, responseHeaderTimeout)
	defer cancel()
	err := a.api.probe(ctx, baseURL, a.serverID, a.clientID)
	if uerr, ok := errors.AsType[*url.Error](err); ok {
		return uerr.Err
	}
	return err
}

// verifyPlainRoute runs verify for an account-backed client on an address
// that is not HTTPS. Other addresses need no check and return nil.
func (c *Client) verifyPlainRoute(ctx context.Context, baseURL string) error {
	if c.account == nil || strings.HasPrefix(baseURL, "https://") {
		return nil
	}
	return c.account.verify(ctx, baseURL)
}

// RefreshConnection makes an account-backed client find its server address
// again on the next request. A manual client keeps its configured URL. It
// does not block: the UI goroutine calls it, also while a lookup runs.
func (c *Client) RefreshConnection() {
	c.refresh.Store(true)
}

// MachineIdentifier returns the server's Plex machine identifier, which names
// the server in token-free track paths. It is fetched once and cached.
func (c *Client) MachineIdentifier() (string, error) {
	return c.machineIdentifier(context.Background())
}

// machineIdentifier is MachineIdentifier with the caller's context for the
// one request that a manual URL setup needs.
func (c *Client) machineIdentifier(ctx context.Context) (string, error) {
	if c.account != nil {
		// plex.tv names a server by its machine identifier, and discovery
		// accepts only an address that answers with it.
		return c.account.serverID, nil
	}
	c.machineMu.Lock()
	id := c.machineID
	c.machineMu.Unlock()
	if id != "" {
		return id, nil
	}

	var result struct {
		MediaContainer struct {
			MachineIdentifier string `json:"machineIdentifier"`
		} `json:"MediaContainer"`
	}
	if err := c.get(ctx, "/identity", nil, &result); err != nil {
		return "", err
	}
	id = result.MediaContainer.MachineIdentifier
	if id == "" {
		return "", fmt.Errorf("plex: server returned no machine identifier")
	}

	c.machineMu.Lock()
	c.machineID = id
	c.machineMu.Unlock()
	return id, nil
}

// Section represents a Plex library section (e.g. a music library).
type Section struct {
	Key   string // numeric section ID, e.g. "3"
	Title string // display name
	Type  string // "artist" for music libraries
}

// Album represents a Plex album with its artist and track count.
type Album struct {
	RatingKey  string // unique album ID (Plex ratingKey)
	Title      string
	ArtistName string // parentTitle in the Plex API
	Year       int
	TrackCount int // leafCount
}

// Track represents a Plex track with metadata and its first streamable Part.
type Track struct {
	RatingKey   string
	Title       string
	ArtistName  string // grandparentTitle
	AlbumName   string // parentTitle
	Year        int
	TrackNumber int    // index field in Plex API
	Duration    int    // milliseconds
	PartKey     string // relative path, e.g. "/library/parts/67890/1234567890/file.flac"
}

// Station is a radio station of a Plex music library, such as Library Radio
// or Random Album Radio. Playing one asks the server for a play queue.
type Station struct {
	Key   string // e.g. "/library/sections/3/stations/1"
	Title string
}

// PlayQueuePage is one window of a server play queue. LastItemID is the
// playQueueItemID of its last track, where the next window starts.
type PlayQueuePage struct {
	QueueID    int
	LastItemID int
	Tracks     []Track
}

// Playlist represents a Plex playlist (smart or user-created) of audio tracks.
type Playlist struct {
	RatingKey    string
	Title        string
	TrackCount   int // leafCount
	DurationSecs int // duration, converted from milliseconds
	Smart        bool
}

// scrubURLError removes query parameters from a *url.Error before surfacing it.
func scrubURLError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if u, parseErr := url.Parse(urlErr.URL); parseErr == nil && u.RawQuery != "" {
			u.RawQuery = ""
			clone := *urlErr
			clone.URL = u.String()
			return &clone
		}
	}
	return err
}

// get issues an authenticated GET request and decodes the JSON response into result.
func (c *Client) get(ctx context.Context, path string, params url.Values, result any) error {
	return c.call(ctx, http.MethodGet, path, params, result)
}

// call issues one authenticated request and decodes the JSON response into
// result. Any 2xx status is a success. A nil result is for a request with
// no answer to read: the body is discarded. Only a GET is sent again on
// another address; any other request goes out once, as send explains.
func (c *Client) call(ctx context.Context, method, path string, params url.Values, result any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	resp, err := c.send(ctx, path, method == http.MethodGet, func(baseURL, token string) (*http.Request, error) {
		rawURL := baseURL + path
		if len(params) > 0 {
			rawURL += "?" + params.Encode()
		}
		req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-Plex-Token", token)
		req.Header.Set("X-Plex-Product", accountProduct)
		req.Header.Set("X-Plex-Client-Identifier", c.clientID)
		return req, nil
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		// ok
	case resp.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("plex: token invalid or expired")
	default:
		return fmt.Errorf("plex: %s: %w", path, &statusError{code: resp.StatusCode, status: resp.Status})
	}

	if result == nil {
		// A body read to its end lets the connection be used again.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBody))
		return nil
	}
	if err := httpclient.ReadJSON(resp.Body, maxResponseBody, result); err != nil {
		return fmt.Errorf("plex: %s: %w", path, err)
	}
	return nil
}

// Timeline states that ReportTimeline sends.
const (
	timelinePlaying = "playing"
	timelineStopped = "stopped"
)

// ReportTimeline tells the server where playback of a track is. The server
// shows a playing track on its dashboard and ends its session on stopped.
func (c *Client) ReportTimeline(ctx context.Context, ratingKey, state string, position, duration time.Duration) error {
	// Track durations are whole seconds while the position has milliseconds,
	// so in a track's last second the position can pass the duration. Plex
	// rejects such a timeline with 400 Bad Request.
	if duration > 0 {
		position = min(position, duration)
	}
	return c.call(ctx, http.MethodPost, "/:/timeline", url.Values{
		"key":       {"/library/metadata/" + ratingKey},
		"ratingKey": {ratingKey},
		"state":     {state},
		"time":      {strconv.FormatInt(max(position.Milliseconds(), 0), 10)},
		"duration":  {strconv.FormatInt(max(duration.Milliseconds(), 0), 10)},
	}, nil)
}

// PlayCount returns how many plays of a track the server has counted.
func (c *Client) PlayCount(ctx context.Context, ratingKey string) (int, error) {
	var result struct {
		MediaContainer struct {
			Metadata []struct {
				ViewCount int `json:"viewCount"`
			} `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	if err := c.get(ctx, "/library/metadata/"+url.PathEscape(ratingKey), nil, &result); err != nil {
		return 0, err
	}
	if len(result.MediaContainer.Metadata) == 0 {
		return 0, fmt.Errorf("plex: track %s not found", ratingKey)
	}
	return result.MediaContainer.Metadata[0].ViewCount, nil
}

// Scrobble adds one play of a track on the server.
func (c *Client) Scrobble(ctx context.Context, ratingKey string) error {
	return c.call(ctx, http.MethodPut, "/:/scrobble", url.Values{
		"identifier": {"com.plexapp.plugins.library"},
		"key":        {ratingKey},
	}, nil)
}

// Ping checks that the server is reachable and the token is valid.
// Returns a descriptive error on failure.
func (c *Client) Ping() error {
	var result struct {
		MediaContainer struct {
			FriendlyName string `json:"friendlyName"`
		} `json:"MediaContainer"`
	}
	return c.get(context.Background(), "/", nil, &result)
}

// MusicSections returns library sections of type "artist" (music libraries).
// When the client was constructed with a library filter, only sections whose
// title matches one of the allowed names (case-insensitive) are returned.
func (c *Client) MusicSections() ([]Section, error) {
	var result struct {
		MediaContainer struct {
			Directory []struct {
				Key   string `json:"key"`
				Type  string `json:"type"`
				Title string `json:"title"`
			} `json:"Directory"`
		} `json:"MediaContainer"`
	}
	if err := c.get(context.Background(), "/library/sections", nil, &result); err != nil {
		return nil, err
	}

	var sections []Section
	for _, d := range result.MediaContainer.Directory {
		if d.Type == "artist" && c.includeLibrary(d.Title) {
			sections = append(sections, Section{
				Key:   d.Key,
				Title: d.Title,
				Type:  d.Type,
			})
		}
	}
	return sections, nil
}

// includeLibrary reports whether the library with the given title should be
// included. When no filter is configured (libraries is empty) all libraries pass.
func (c *Client) includeLibrary(title string) bool {
	if len(c.libraries) == 0 {
		return true
	}
	for _, lib := range c.libraries {
		if strings.EqualFold(lib, title) {
			return true
		}
	}
	return false
}

// pageSize is the number of items requested per API call.
// Plex paginates /library/sections/{id}/all; without an explicit size the
// server may return as few as one item.
const pageSize = 300

// maxPages stops a paging loop if a server never sends an empty page and
// omits totalSize.
const maxPages = 1000

// Albums returns all albums in the given music section (identified by its key).
// It requests type=9 (album) directly rather than walking artists, and paginates
// through the full result set using X-Plex-Container-Start / Size.
func (c *Client) Albums(sectionKey string) ([]Album, error) {
	path := "/library/sections/" + url.PathEscape(sectionKey) + "/all"
	return c.albums(path, "section "+sectionKey+" albums", url.Values{"type": {"9"}})
}

// albumCollection is a Plex collection whose members are albums.
type albumCollection struct {
	RatingKey  string
	Title      string
	AlbumCount int
}

// albumCollections returns the album collections of the given music section.
// It leaves out the artist collections and the track collections.
func (c *Client) albumCollections(sectionKey string) ([]albumCollection, error) {
	path := "/library/sections/" + url.PathEscape(sectionKey) + "/collections"
	var collections []albumCollection
	err := c.catalog(path, "section "+sectionKey+" collections", url.Values{}, func(m catalogItem) {
		if m.Subtype != "album" || m.RatingKey == "" {
			return
		}
		count, _ := strconv.Atoi(m.ChildCount.String())
		collections = append(collections, albumCollection{
			RatingKey:  m.RatingKey,
			Title:      m.Title,
			AlbumCount: count,
		})
	})
	if err != nil {
		return nil, err
	}
	return collections, nil
}

// collectionAlbums returns the albums of the collection with the given
// ratingKey, in the order of the server.
func (c *Client) collectionAlbums(id string) ([]Album, error) {
	path := "/library/collections/" + url.PathEscape(id) + "/children"
	return c.albums(path, "collection "+id+" albums", url.Values{})
}

// albums reads every page of an album listing. It skips an item that names
// another type. An item with no type counts as an album.
func (c *Client) albums(path, label string, params url.Values) ([]Album, error) {
	var albums []Album
	err := c.catalog(path, label, params, func(m catalogItem) {
		if m.Type != "" && m.Type != "album" {
			return
		}
		albums = append(albums, Album{
			RatingKey:  m.RatingKey,
			Title:      m.Title,
			ArtistName: m.ParentTitle,
			Year:       m.Year,
			TrackCount: m.LeafCount,
		})
	})
	if err != nil {
		return nil, err
	}
	return albums, nil
}

// catalogItem is one entry of a paged library listing: an album or a
// collection.
type catalogItem struct {
	RatingKey   string      `json:"ratingKey"`
	Title       string      `json:"title"`
	ParentTitle string      `json:"parentTitle"` // artist name
	Year        int         `json:"year"`
	LeafCount   int         `json:"leafCount"` // track count
	Type        string      `json:"type"`
	Subtype     string      `json:"subtype"`
	ChildCount  json.Number `json:"childCount"` // album count for collections
}

// catalog reads every page of the listing at path and calls visit for each
// item. Plex paginates section albums, collections and collection members
// alike. label names the listing in an error.
func (c *Client) catalog(path, label string, params url.Values, visit func(catalogItem)) error {
	type catalogPage struct {
		MediaContainer struct {
			// TotalSize is a pointer so a server that omits it is
			// distinguishable from one that reports zero.
			TotalSize *int          `json:"totalSize"`
			Metadata  []catalogItem `json:"Metadata"`
		} `json:"MediaContainer"`
	}

	var prevFirstKey string
	for offset, n := 0, 0; n < maxPages; n++ {
		params.Set("X-Plex-Container-Start", strconv.Itoa(offset))
		params.Set("X-Plex-Container-Size", strconv.Itoa(pageSize))
		var page catalogPage
		if err := c.get(context.Background(), path, params, &page); err != nil {
			return err
		}
		// A page that starts with the item that started the page before
		// it means that the server ignored the start. Each further page
		// would repeat the first one.
		if md := page.MediaContainer.Metadata; len(md) > 0 {
			if md[0].RatingKey != "" && md[0].RatingKey == prevFirstKey {
				return fmt.Errorf("plex: %s: server ignored X-Plex-Container-Start %d", label, offset)
			}
			prevFirstKey = md[0].RatingKey
		}
		for _, m := range page.MediaContainer.Metadata {
			visit(m)
		}
		// Advance by what the server actually returned, not by what was
		// asked for: Plex may answer with fewer items than pageSize.
		count := len(page.MediaContainer.Metadata)
		if count == 0 {
			break
		}
		offset += count
		if page.MediaContainer.TotalSize != nil && offset >= *page.MediaContainer.TotalSize {
			break
		}
	}
	return nil
}

// Playlists returns all audio playlists on the server. Smart playlists and
// user-created playlists are both included; non-audio playlists (video, photo)
// are filtered out. The Plex JSON API returns playlist entries under
// MediaContainer.Metadata, each carrying a "type" of "playlist".
func (c *Client) Playlists() ([]Playlist, error) {
	var result struct {
		MediaContainer struct {
			Metadata []struct {
				RatingKey    string `json:"ratingKey"`
				Title        string `json:"title"`
				Smart        bool   `json:"smart"`
				PlaylistType string `json:"playlistType"`
				LeafCount    int    `json:"leafCount"`
				Duration     int    `json:"duration"`
			} `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	if err := c.get(context.Background(), "/playlists", nil, &result); err != nil {
		return nil, fmt.Errorf("plex: list playlists: %w", err)
	}

	var playlists []Playlist
	for _, m := range result.MediaContainer.Metadata {
		if m.PlaylistType != "audio" {
			continue
		}
		playlists = append(playlists, Playlist{
			RatingKey:    m.RatingKey,
			Title:        m.Title,
			TrackCount:   m.LeafCount,
			DurationSecs: m.Duration / 1000,
			Smart:        m.Smart,
		})
	}
	return playlists, nil
}

// playlistPageSize is the number of playlist items requested per API call.
// Playlists can contain tens of thousands of tracks, so a larger page keeps
// the request count low while staying well under the 10 MB response cap.
const playlistPageSize = 1000

// PlaylistTracks returns all tracks in the given playlist (identified by its
// ratingKey). Playlist items share the track JSON shape, so trackFromJSON is
// reused. Results are paginated with X-Plex-Container-Start / Size.
func (c *Client) PlaylistTracks(playlistRatingKey string) ([]Track, error) {
	type trackPage struct {
		MediaContainer struct {
			TotalSize *int `json:"totalSize"`
			Metadata  []struct {
				trackJSON
				// PlaylistItemID tells two entries of one track apart.
				PlaylistItemID int64 `json:"playlistItemID"`
			} `json:"Metadata"`
		} `json:"MediaContainer"`
	}

	var tracks []Track
	var prevFirstKey string
	for offset, n := 0, 0; n < maxPages; n++ {
		params := url.Values{
			"X-Plex-Container-Start": {fmt.Sprintf("%d", offset)},
			"X-Plex-Container-Size":  {fmt.Sprintf("%d", playlistPageSize)},
		}
		var page trackPage
		if err := c.get(context.Background(), "/playlists/"+url.PathEscape(playlistRatingKey)+"/items", params, &page); err != nil {
			return nil, fmt.Errorf("plex: playlist %s items: %w", playlistRatingKey, err)
		}
		// A playlist can hold one track twice, so the entry ID marks the
		// first item when the server sends it. A repeated first item means
		// that the server ignored the start.
		if md := page.MediaContainer.Metadata; len(md) > 0 {
			key := md[0].RatingKey
			if md[0].PlaylistItemID != 0 {
				key = strconv.FormatInt(md[0].PlaylistItemID, 10)
			}
			if key != "" && key == prevFirstKey {
				return nil, fmt.Errorf("plex: playlist %s items: server ignored X-Plex-Container-Start %d", playlistRatingKey, offset)
			}
			prevFirstKey = key
		}
		for _, m := range page.MediaContainer.Metadata {
			tracks = append(tracks, trackFromJSON(m.trackJSON))
		}
		count := len(page.MediaContainer.Metadata)
		if count == 0 {
			break
		}
		offset += count
		if page.MediaContainer.TotalSize != nil && offset >= *page.MediaContainer.TotalSize {
			break
		}
	}
	return tracks, nil
}

// Tracks returns all tracks in the given album (identified by its ratingKey).
func (c *Client) Tracks(albumRatingKey string) ([]Track, error) {
	var result struct {
		MediaContainer struct {
			Metadata []trackJSON `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	if err := c.get(context.Background(), "/library/metadata/"+url.PathEscape(albumRatingKey)+"/children", nil, &result); err != nil {
		return nil, err
	}

	tracks := make([]Track, 0, len(result.MediaContainer.Metadata))
	for _, m := range result.MediaContainer.Metadata {
		tracks = append(tracks, trackFromJSON(m))
	}
	return tracks, nil
}

// searchHubLimit is how many results Search requests from each hub. Plex
// applies the limit per hub, so this also caps the tracks Search can return.
// It is above the result count the UI shows so that dropping tracks from
// libraries outside the filter does not leave the list short.
const searchHubLimit = 100

// Search searches the server for tracks matching query. It uses the hub search,
// whose "track" hub holds full track items. /library/search is not used: current
// servers answer it with a SearchResult list that mixes albums, artists and
// episodes in with the tracks and carries no library section ID.
// Returns nil without making an HTTP call when query is empty.
// When the client has a library filter, tracks that belong to a library outside
// the filter are dropped, because the hub search covers every library.
func (c *Client) Search(query string) ([]Track, error) {
	return c.SearchContext(context.Background(), query)
}

// SearchContext searches the music library for tracks matching query under ctx.
func (c *Client) SearchContext(ctx context.Context, query string) ([]Track, error) {
	if query == "" {
		return nil, nil
	}
	var result struct {
		MediaContainer struct {
			Hub []struct {
				Type     string      `json:"type"`
				Metadata []trackJSON `json:"Metadata"`
			} `json:"Hub"`
		} `json:"MediaContainer"`
	}
	params := url.Values{
		"query": {query},
		"limit": {strconv.Itoa(searchHubLimit)},
	}
	if err := c.get(ctx, "/hubs/search", params, &result); err != nil {
		return nil, err
	}

	allowed, err := c.allowedSectionKeys()
	if err != nil {
		return nil, err
	}

	var tracks []Track
	for _, hub := range result.MediaContainer.Hub {
		if hub.Type != "track" {
			continue
		}
		for _, m := range hub.Metadata {
			if allowed != nil && m.LibrarySectionID != "" && !allowed[string(m.LibrarySectionID)] {
				continue
			}
			tracks = append(tracks, trackFromJSON(m))
		}
	}
	return tracks, nil
}

// allowedSectionKeys returns the section keys that pass the library filter, or
// nil when no filter is configured and every result should be kept.
func (c *Client) allowedSectionKeys() (map[string]bool, error) {
	if len(c.libraries) == 0 {
		return nil, nil
	}
	sections, err := c.MusicSections()
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]bool, len(sections))
	for _, s := range sections {
		allowed[s.Key] = true
	}
	return allowed, nil
}

// Track returns one track by its ratingKey.
func (c *Client) Track(ratingKey string) (Track, error) {
	var result struct {
		MediaContainer struct {
			Metadata []trackJSON `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	if err := c.get(context.Background(), "/library/metadata/"+url.PathEscape(ratingKey), nil, &result); err != nil {
		return Track{}, err
	}
	if len(result.MediaContainer.Metadata) == 0 {
		return Track{}, fmt.Errorf("plex: track %s not found", ratingKey)
	}
	return trackFromJSON(result.MediaContainer.Metadata[0]), nil
}

// StreamURL returns the authenticated HTTP URL for streaming a track part.
// partKey is the relative path from the Part element, e.g. "/library/parts/…/file.flac".
// The token is appended as a query parameter; Plex accepts it in either header or query form.
//
// download=1 asks for the original file, as Plexamp does. Without it Plex
// checks the part against the client's direct-play profile; cliamp has none,
// so Plex falls back to a generic profile without FLAC and answers 500 for
// every FLAC whose audio stream it has analyzed.
func (c *Client) StreamURL(partKey string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.baseURL + partKey + "?download=1&X-Plex-Token=" + url.QueryEscape(c.token)
}

// IsStreamURL reports whether the given URL looks like a Plex library part
// endpoint. Used by the player to route these URLs through the buffered
// navBuffer + ffmpeg pipeline instead of native HTTP streaming.
func IsStreamURL(urlStr string) bool {
	u, err := url.Parse(urlStr)
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(u.Path), "/library/parts/")
}

// trackJSON is the shared JSON structure for track responses (children and search).
type trackJSON struct {
	RatingKey        string `json:"ratingKey"`
	Title            string `json:"title"`
	GrandparentTitle string `json:"grandparentTitle"` // artist
	ParentTitle      string `json:"parentTitle"`      // album
	Year             int    `json:"year"`
	ParentYear       int    `json:"parentYear"` // album year; tracks rarely carry their own
	Index            int    `json:"index"`      // track number within album
	Duration         int    `json:"duration"`   // milliseconds
	// LibrarySectionID is the library the track belongs to. Search results carry
	// it; a json.Number accepts both 3 and "3".
	LibrarySectionID json.Number `json:"librarySectionID"`
	Media            []struct {
		Part []struct {
			Key string `json:"key"`
		} `json:"Part"`
	} `json:"Media"`
}

func trackFromJSON(m trackJSON) Track {
	var partKey string
	if len(m.Media) > 0 && len(m.Media[0].Part) > 0 {
		partKey = m.Media[0].Part[0].Key
	}
	year := m.Year
	if year == 0 {
		year = m.ParentYear
	}
	return Track{
		RatingKey:   m.RatingKey,
		Title:       m.Title,
		ArtistName:  m.GrandparentTitle,
		AlbumName:   m.ParentTitle,
		Year:        year,
		TrackNumber: m.Index,
		Duration:    m.Duration,
		PartKey:     partKey,
	}
}

// stationKeyPrefix starts the key of every library station. Stations keeps
// only such keys and StartStation refuses any other.
const stationKeyPrefix = "/library/sections/"

// Stations returns the radio stations of a music section from its hubs.
func (c *Client) Stations(sectionKey string) ([]Station, error) {
	var result struct {
		MediaContainer struct {
			Hub []struct {
				Type     string `json:"type"`
				Metadata []struct {
					Key   string `json:"key"`
					Title string `json:"title"`
				} `json:"Metadata"`
			} `json:"Hub"`
		} `json:"MediaContainer"`
	}
	params := url.Values{"count": {"20"}, "includeStations": {"1"}}
	if err := c.get(context.Background(), "/hubs/sections/"+url.PathEscape(sectionKey), params, &result); err != nil {
		return nil, fmt.Errorf("plex: section %s stations: %w", sectionKey, err)
	}
	var stations []Station
	for _, hub := range result.MediaContainer.Hub {
		if hub.Type != "station" {
			continue
		}
		for _, m := range hub.Metadata {
			if strings.HasPrefix(m.Key, stationKeyPrefix) && m.Title != "" {
				stations = append(stations, Station{Key: m.Key, Title: m.Title})
			}
		}
	}
	return stations, nil
}

// StartStation asks the server for a new play queue of the station at
// stationKey, as Plexamp does, and returns its first limit tracks. Each call
// starts a new queue with a fresh selection. PlayQueueAfter continues it.
func (c *Client) StartStation(stationKey string, limit int) (PlayQueuePage, error) {
	if !strings.HasPrefix(stationKey, stationKeyPrefix) {
		return PlayQueuePage{}, fmt.Errorf("plex: invalid station %q", stationKey)
	}
	machineID, err := c.MachineIdentifier()
	if err != nil {
		return PlayQueuePage{}, err
	}
	var created struct {
		MediaContainer struct {
			PlayQueueID int `json:"playQueueID"`
		} `json:"MediaContainer"`
	}
	params := url.Values{
		"type": {"audio"},
		"uri":  {"server://" + machineID + "/com.plexapp.plugins.library" + stationKey},
	}
	if err := c.call(context.Background(), http.MethodPost, "/playQueues", params, &created); err != nil {
		return PlayQueuePage{}, fmt.Errorf("plex: start station: %w", err)
	}
	if created.MediaContainer.PlayQueueID == 0 {
		return PlayQueuePage{}, fmt.Errorf("plex: start station: server returned no play queue")
	}
	// The window counts the selected first item as well.
	return c.playQueuePage(context.Background(), created.MediaContainer.PlayQueueID, 0, url.Values{"window": {strconv.Itoa(limit - 1)}})
}

// PlayQueueAfter returns up to limit tracks of a play queue after the item
// afterItemID. An empty page means that the queue has ended.
func (c *Client) PlayQueueAfter(ctx context.Context, queueID, afterItemID, limit int) (PlayQueuePage, error) {
	return c.playQueuePage(ctx, queueID, afterItemID, url.Values{
		"window":        {strconv.Itoa(limit)},
		"center":        {strconv.Itoa(afterItemID)},
		"includeBefore": {"0"},
		"includeAfter":  {"1"},
	})
}

// playQueuePage reads one window of a play queue. It leaves out the item
// skipItemID, so a server that sends the center item with the items after it
// does not repeat a track.
func (c *Client) playQueuePage(ctx context.Context, queueID, skipItemID int, params url.Values) (PlayQueuePage, error) {
	var queue struct {
		MediaContainer struct {
			Metadata []struct {
				trackJSON
				PlayQueueItemID int `json:"playQueueItemID"`
			} `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	if err := c.get(ctx, "/playQueues/"+strconv.Itoa(queueID), params, &queue); err != nil {
		return PlayQueuePage{}, fmt.Errorf("plex: play queue: %w", err)
	}
	page := PlayQueuePage{QueueID: queueID}
	for _, m := range queue.MediaContainer.Metadata {
		if skipItemID != 0 && m.PlayQueueItemID == skipItemID {
			continue
		}
		page.Tracks = append(page.Tracks, trackFromJSON(m.trackJSON))
		page.LastItemID = m.PlayQueueItemID
	}
	return page, nil
}
