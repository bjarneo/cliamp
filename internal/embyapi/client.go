// Package embyapi implements the shared Emby/Jellyfin HTTP client. The two
// servers speak nearly the same API; the few differences (auth header scheme,
// ping check, user-id discovery, error prefix, metadata key) are isolated
// in a dialect so emby and jellyfin can be thin wrappers over one client.
package embyapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/internal/netdiag"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

var defaultHTTPClient = httpclient.SameServer(httpclient.NewAPI(30 * time.Second))

// maxResponseBody limits API responses to 10 MB to prevent unbounded memory growth.
const maxResponseBody = 10 << 20

const (
	// albumPageSize is the number of albums one /Items request asks for. An
	// album item is about 1.5 KB, so a page stays far below maxResponseBody.
	albumPageSize = 500
	// trackPageSize is the number of songs one favorites or playlist request
	// asks for.
	trackPageSize = 500
	// albumMaxPages stops the paging loop if a server never sends a short
	// page.
	albumMaxPages = 1000
)

// Client speaks to an Emby or Jellyfin server over its HTTP API.
type Client struct {
	baseURL    string
	user       string
	password   string
	deviceID   func() string // the first request creates the ID
	dialect    dialect
	httpClient *http.Client

	// authMu serializes password authentication. Startup may fetch playlists and
	// artists concurrently, and Jellyfin can reject overlapping login requests.
	authMu sync.Mutex

	// mu guards the lazily-populated fields below, which are read and written
	// from concurrent tea.Cmd goroutines. It is never held across network I/O.
	mu         sync.Mutex
	token      string
	userID     string
	albumCache []Album // cached after first Albums() call
	// sortedAlbums holds the album list of AlbumList for each sort type.
	sortedAlbums map[string][]provider.AlbumInfo
	// albumCacheGen changes with each ClearCache, so a request that started
	// before it does not store its older answer.
	albumCacheGen uint64
	// refusedAuth is the 401 that the server gave the configured password.
	// It stops every further sign-in until ClearCache, because Jellyfin can
	// disable an account after 3 wrong passwords.
	refusedAuth error
}

// NewEmbyClient returns a Client configured for an Emby server.
func NewEmbyClient(baseURL, token, userID, user, password string) *Client {
	return newClient(baseURL, token, userID, user, password, embyDialect{})
}

// NewJellyfinClient returns a Client configured for a Jellyfin server.
func NewJellyfinClient(baseURL, token, userID, user, password string) *Client {
	return newClient(baseURL, token, userID, user, password, jellyfinDialect{})
}

func newClient(baseURL, token, userID, user, password string, d dialect) *Client {
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		token:      token,
		userID:     userID,
		user:       user,
		password:   password,
		deviceID:   sync.OnceValue(deviceID),
		dialect:    d,
		httpClient: defaultHTTPClient,
	}
}

// deviceID returns the ID that names this installation to the server. Jellyfin
// 10.9 and later ends the older session when the same user signs in again with
// the same device ID. Therefore 2 computers must not share one ID.
func deviceID() string {
	id, err := appdir.DeviceID()
	if err != nil {
		applog.Warn("%v", err)
		return rand.Text()
	}
	return id
}

// SetHTTPClient overrides the HTTP client used for requests. Mainly for tests
// that inject a custom transport.
func (c *Client) SetHTTPClient(hc *http.Client) { c.httpClient = hc }

// authToken returns the current bearer token under the mutex.
func (c *Client) authToken() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.token
}

func (c *Client) setUserID(id string) {
	c.mu.Lock()
	c.userID = id
	c.mu.Unlock()
}

// ClearCache discards the cached album list and a refused password, so the
// next call asks the server again.
func (c *Client) ClearCache() {
	c.mu.Lock()
	c.albumCache = nil
	c.sortedAlbums = nil
	c.albumCacheGen++
	c.refusedAuth = nil
	c.mu.Unlock()
}

// Library represents a music library view.
type Library struct {
	ID   string
	Name string
}

const (
	SortAlbumsByName   = "name"
	SortAlbumsByArtist = "artist"
	SortAlbumsByYear   = "year"
)

var albumSortTypes = []provider.SortType{
	{ID: SortAlbumsByName, Label: "Alphabetical by Name"},
	{ID: SortAlbumsByArtist, Label: "Alphabetical by Artist"},
	{ID: SortAlbumsByYear, Label: "By Year"},
}

// Album represents an album entry.
type Album struct {
	ID         string
	Name       string
	Artist     string
	ArtistID   string
	Year       int
	TrackCount int
}

// Playlist represents a playlist of the server.
type Playlist struct {
	ID         string
	Name       string
	TrackCount int
}

// Track represents a track entry.
type Track struct {
	ID           string
	Name         string
	Artist       string
	Album        string
	Year         int
	TrackNumber  int
	DurationSecs int
}

type userDTO struct {
	ID   string `json:"Id"`
	Name string `json:"Name"`
}

type itemsResponseDTO struct {
	Items            []itemDTO `json:"Items"`
	TotalRecordCount int       `json:"TotalRecordCount"`
}

type itemDTO struct {
	ID             string      `json:"Id"`
	Name           string      `json:"Name"`
	Type           string      `json:"Type"`
	CollectionType string      `json:"CollectionType,omitempty"`
	MediaType      string      `json:"MediaType,omitempty"`
	Album          string      `json:"Album,omitempty"`
	AlbumArtist    string      `json:"AlbumArtist,omitempty"`
	AlbumArtists   []nameIDDTO `json:"AlbumArtists,omitempty"`
	Artists        []string    `json:"Artists,omitempty"`
	ArtistItems    []nameIDDTO `json:"ArtistItems,omitempty"`
	ProductionYear int         `json:"ProductionYear,omitempty"`
	ChildCount     int         `json:"ChildCount,omitempty"`
	IndexNumber    int         `json:"IndexNumber,omitempty"`
	RunTimeTicks   int64       `json:"RunTimeTicks,omitempty"`
}

type nameIDDTO struct {
	ID   string `json:"Id"`
	Name string `json:"Name"`
}

type authResponseDTO struct {
	User struct {
		ID string `json:"Id"`
	} `json:"User"`
	AccessToken string `json:"AccessToken"`
}

type playbackInfo struct {
	CanSeek       bool   `json:"CanSeek"`
	ItemID        string `json:"ItemId"`
	IsPaused      bool   `json:"IsPaused"`
	IsMuted       bool   `json:"IsMuted"`
	PositionTicks int64  `json:"PositionTicks,omitempty"`
	PlayMethod    string `json:"PlayMethod,omitempty"`
}

type playbackStopInfo struct {
	ItemID        string `json:"ItemId"`
	PositionTicks int64  `json:"PositionTicks,omitempty"`
	Failed        bool   `json:"Failed"`
}

// Ping checks that the server is reachable and the token is accepted.
func (c *Client) Ping() error {
	return c.dialect.ping(c)
}

// UserID returns the active user id, discovering it lazily when needed.
func (c *Client) UserID() (string, error) {
	return c.userIDContext(context.Background())
}

func (c *Client) userIDContext(ctx context.Context) (string, error) {
	c.mu.Lock()
	id := c.userID
	c.mu.Unlock()
	if id != "" {
		return id, nil
	}
	if err := c.ensureAuthContext(ctx); err != nil {
		return "", err
	}
	c.mu.Lock()
	id = c.userID
	c.mu.Unlock()
	if id != "" {
		return id, nil
	}
	return c.dialect.discoverUserID(ctx, c)
}

// MusicLibraries returns all user views whose collection type is music.
func (c *Client) MusicLibraries() ([]Library, error) {
	userID, err := c.UserID()
	if err != nil {
		return nil, err
	}

	var resp itemsResponseDTO
	if err := c.get("/Users/"+url.PathEscape(userID)+"/Views", nil, &resp); err != nil {
		return nil, err
	}

	var libs []Library
	for _, it := range resp.Items {
		if strings.EqualFold(it.CollectionType, "music") {
			libs = append(libs, Library{ID: it.ID, Name: it.Name})
		}
	}
	return libs, nil
}

// Albums returns all albums across every music library.
// Results are cached after the first successful call.
func (c *Client) Albums() ([]Album, error) {
	c.mu.Lock()
	cached, cacheGen := c.albumCache, c.albumCacheGen
	c.mu.Unlock()
	if cached != nil {
		return cached, nil
	}

	libs, err := c.MusicLibraries()
	if err != nil {
		return nil, err
	}

	var out []Album
	for _, lib := range libs {
		albums, err := c.AlbumsByLibrary(lib.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, albums...)
	}
	c.mu.Lock()
	if c.albumCacheGen == cacheGen {
		c.albumCache = out
	}
	c.mu.Unlock()
	return out, nil
}

// Artists returns a derived artist list built from the server's album catalog.
func (c *Client) Artists() ([]provider.ArtistInfo, error) {
	albums, err := c.Albums()
	if err != nil {
		return nil, err
	}

	type artistKey struct {
		id   string
		name string
	}
	seen := make(map[artistKey]*provider.ArtistInfo)
	for _, album := range albums {
		key := artistKey{id: canonicalArtistID(album.ArtistID, album.Artist), name: album.Artist}
		if key.id == "" && key.name == "" {
			continue
		}
		info, ok := seen[key]
		if !ok {
			info = &provider.ArtistInfo{
				ID:   key.id,
				Name: key.name,
			}
			seen[key] = info
		}
		info.AlbumCount++
	}

	artists := make([]provider.ArtistInfo, 0, len(seen))
	for _, artist := range seen {
		artists = append(artists, *artist)
	}
	sort.Slice(artists, func(i, j int) bool {
		return strings.ToLower(artists[i].Name) < strings.ToLower(artists[j].Name)
	})
	return artists, nil
}

// ArtistAlbums returns all albums for one artist, derived from the full album list.
func (c *Client) ArtistAlbums(artistID string) ([]provider.AlbumInfo, error) {
	albums, err := c.Albums()
	if err != nil {
		return nil, err
	}

	var out []provider.AlbumInfo
	for _, album := range albums {
		if artistID != "" && album.ArtistID != artistID {
			if canonicalArtistID(album.ArtistID, album.Artist) != artistID {
				continue
			}
		}
		out = append(out, provider.AlbumInfo{
			ID:         album.ID,
			Name:       album.Name,
			Artist:     album.Artist,
			ArtistID:   canonicalArtistID(album.ArtistID, album.Artist),
			Year:       album.Year,
			TrackCount: album.TrackCount,
		})
	}
	sortAlbums(out, SortAlbumsByName)
	return out, nil
}

// AlbumList returns one page from the full album catalog, sorted client-side.
// Callers get a copy, so a change to the page does not change the cache.
func (c *Client) AlbumList(sortType string, offset, size int) ([]provider.AlbumInfo, error) {
	albums, err := c.albumsBy(sortType)
	if err != nil {
		return nil, err
	}
	offset = max(offset, 0)
	if offset >= len(albums) {
		return nil, nil
	}
	end := len(albums)
	if size > 0 && offset+size < end {
		end = offset + size
	}
	return slices.Clone(albums[offset:end]), nil
}

// albumsBy returns all albums in the order of sortType. The sorted list stays
// in memory until ClearCache, because a browser reads it in many pages.
func (c *Client) albumsBy(sortType string) ([]provider.AlbumInfo, error) {
	if sortType != SortAlbumsByArtist && sortType != SortAlbumsByYear {
		sortType = SortAlbumsByName
	}
	c.mu.Lock()
	sorted, cacheGen := c.sortedAlbums[sortType], c.albumCacheGen
	c.mu.Unlock()
	if sorted != nil {
		return sorted, nil
	}

	albums, err := c.Albums()
	if err != nil {
		return nil, err
	}

	out := make([]provider.AlbumInfo, 0, len(albums))
	for _, album := range albums {
		out = append(out, provider.AlbumInfo{
			ID:         album.ID,
			Name:       album.Name,
			Artist:     album.Artist,
			ArtistID:   canonicalArtistID(album.ArtistID, album.Artist),
			Year:       album.Year,
			TrackCount: album.TrackCount,
		})
	}

	sortAlbums(out, sortType)

	c.mu.Lock()
	if c.albumCacheGen == cacheGen && len(out) > 0 {
		if c.sortedAlbums == nil {
			c.sortedAlbums = make(map[string][]provider.AlbumInfo)
		}
		c.sortedAlbums[sortType] = out
	}
	c.mu.Unlock()
	return out, nil
}

func (c *Client) AlbumSortTypes() []provider.SortType {
	return albumSortTypes
}

func (c *Client) DefaultAlbumSort() string {
	return SortAlbumsByName
}

// AlbumsByLibrary returns all albums under one music library view. It reads
// the library in pages of albumPageSize, so a large library does not need one
// response that is larger than maxResponseBody.
func (c *Client) AlbumsByLibrary(libraryID string) ([]Album, error) {
	userID, err := c.UserID()
	if err != nil {
		return nil, err
	}

	var out []Album
	var prevFirstID string
	for page := 0; page < albumMaxPages; page++ {
		params := url.Values{
			"userId":                 {userID},
			"parentId":               {libraryID},
			"recursive":              {"true"},
			"includeItemTypes":       {"MusicAlbum"},
			"sortBy":                 {"SortName"},
			"sortOrder":              {"Ascending"},
			"enableTotalRecordCount": {"false"},
			"startIndex":             {strconv.Itoa(page * albumPageSize)},
			"limit":                  {strconv.Itoa(albumPageSize)},
		}

		var resp itemsResponseDTO
		if err := c.get("/Items", params, &resp); err != nil {
			return nil, err
		}
		// A page that starts with the album that started the page before
		// it means that the server ignored startIndex. Each further page
		// would repeat the first one.
		if len(resp.Items) > 0 {
			firstID := resp.Items[0].ID
			if firstID != "" && firstID == prevFirstID {
				return nil, fmt.Errorf("%s: /Items: server ignored startIndex %d", c.dialect.name(), page*albumPageSize)
			}
			prevFirstID = firstID
		}
		for _, it := range resp.Items {
			out = append(out, albumFromItem(it))
		}
		// A short page is the last page. A page longer than the limit means
		// that the server ignored the limit and sent the whole library.
		if len(resp.Items) != albumPageSize {
			break
		}
	}
	return out, nil
}

// Tracks returns all audio tracks contained by an album item.
func (c *Client) Tracks(albumID string) ([]Track, error) {
	userID, err := c.UserID()
	if err != nil {
		return nil, err
	}

	params := url.Values{
		"userId":                 {userID},
		"parentId":               {albumID},
		"includeItemTypes":       {"Audio"},
		"sortBy":                 {"ParentIndexNumber,IndexNumber,SortName"},
		"sortOrder":              {"Ascending"},
		"fields":                 {"RunTimeTicks"},
		"enableTotalRecordCount": {"false"},
	}

	var resp itemsResponseDTO
	if err := c.get("/Items", params, &resp); err != nil {
		return nil, err
	}

	out := make([]Track, 0, len(resp.Items))
	for _, it := range resp.Items {
		out = append(out, trackFromItem(it))
	}
	return out, nil
}

// Favorites returns every song that the user marked as a favorite. It reads
// the list in pages of trackPageSize until a page is short, so a long list
// does not need one response that is larger than maxResponseBody. It never
// caches the result.
func (c *Client) Favorites() ([]Track, error) {
	userID, err := c.UserID()
	if err != nil {
		return nil, err
	}

	var out []Track
	var prevFirstID string
	for page := 0; page < albumMaxPages; page++ {
		params := url.Values{
			"userId":                 {userID},
			"includeItemTypes":       {"Audio"},
			"filters":                {"IsFavorite"},
			"recursive":              {"true"},
			"sortBy":                 {"SortName"},
			"sortOrder":              {"Ascending"},
			"fields":                 {"RunTimeTicks"},
			"enableTotalRecordCount": {"false"},
			"startIndex":             {strconv.Itoa(page * trackPageSize)},
			"limit":                  {strconv.Itoa(trackPageSize)},
		}

		var resp itemsResponseDTO
		if err := c.get("/Items", params, &resp); err != nil {
			return nil, err
		}
		// A page that starts with the song that started the page before it
		// means that the server ignored startIndex.
		if len(resp.Items) > 0 {
			firstID := resp.Items[0].ID
			if firstID != "" && firstID == prevFirstID {
				return nil, fmt.Errorf("%s: /Items: server ignored startIndex %d", c.dialect.name(), page*trackPageSize)
			}
			prevFirstID = firstID
		}
		for _, it := range resp.Items {
			out = append(out, trackFromItem(it))
		}
		if len(resp.Items) != trackPageSize {
			break
		}
	}
	return out, nil
}

// Playlists returns the playlists that the user can see, except those that the
// server marks as video, photo or book playlists. It never caches the result.
func (c *Client) Playlists() ([]Playlist, error) {
	userID, err := c.UserID()
	if err != nil {
		return nil, err
	}

	params := url.Values{
		"userId":                 {userID},
		"includeItemTypes":       {"Playlist"},
		"recursive":              {"true"},
		"sortBy":                 {"SortName"},
		"sortOrder":              {"Ascending"},
		"fields":                 {"ChildCount"},
		"enableTotalRecordCount": {"false"},
	}

	var resp itemsResponseDTO
	if err := c.get("/Items", params, &resp); err != nil {
		return nil, err
	}

	out := make([]Playlist, 0, len(resp.Items))
	for _, it := range resp.Items {
		// An empty playlist can have the media type Unknown.
		switch strings.ToLower(it.MediaType) {
		case "", "audio", "unknown":
			out = append(out, Playlist{ID: it.ID, Name: it.Name, TrackCount: it.ChildCount})
		}
	}
	return out, nil
}

// PlaylistTracks returns the songs of a playlist in the order of the server.
// It reads the list in pages of trackPageSize and leaves out items that are
// not songs. It never caches the result.
func (c *Client) PlaylistTracks(playlistID string) ([]Track, error) {
	if !validItemID(playlistID) {
		return nil, fmt.Errorf("%s: invalid playlist ID", c.dialect.name())
	}
	userID, err := c.UserID()
	if err != nil {
		return nil, err
	}

	var out []Track
	var prevIDs []string
	for page := 0; page < albumMaxPages; page++ {
		params := url.Values{
			"userId":     {userID},
			"fields":     {"RunTimeTicks"},
			"startIndex": {strconv.Itoa(page * trackPageSize)},
			"limit":      {strconv.Itoa(trackPageSize)},
		}

		var resp itemsResponseDTO
		if err := c.get("/Playlists/"+playlistID+"/Items", params, &resp); err != nil {
			return nil, err
		}
		ids := make([]string, len(resp.Items))
		for i, it := range resp.Items {
			ids[i] = it.ID
		}
		// Without a total, a repeated page means that the server ignored
		// startIndex. One repeated song proves nothing, because a playlist
		// can hold a song more than once.
		if resp.TotalRecordCount == 0 && len(ids) > 0 && slices.Equal(ids, prevIDs) {
			return nil, fmt.Errorf("%s: playlist items: server ignored startIndex %d", c.dialect.name(), page*trackPageSize)
		}
		prevIDs = ids
		for _, it := range resp.Items {
			if it.Type == "Audio" {
				out = append(out, trackFromItem(it))
			}
		}
		// A page longer than the limit is the whole playlist.
		if len(resp.Items) > trackPageSize {
			break
		}
		// Jellyfin before 10.10.2 cuts the page and then drops the items that
		// the user cannot see, so a short page can come before the last one.
		// The total counts the entries before the cut.
		if resp.TotalRecordCount > 0 {
			if (page+1)*trackPageSize >= resp.TotalRecordCount {
				break
			}
		} else if len(resp.Items) < trackPageSize {
			break
		}
	}
	return out, nil
}

// Search searches the user's audio library for tracks matching query and
// returns up to limit results.
func (c *Client) Search(query string, limit int) ([]Track, error) {
	return c.SearchContext(context.Background(), query, limit)
}

// SearchContext searches the user's audio library for tracks matching query under ctx.
func (c *Client) SearchContext(ctx context.Context, query string, limit int) ([]Track, error) {
	userID, err := c.userIDContext(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}

	params := url.Values{
		"userId":                 {userID},
		"searchTerm":             {query},
		"includeItemTypes":       {"Audio"},
		"recursive":              {"true"},
		"limit":                  {strconv.Itoa(limit)},
		"fields":                 {"RunTimeTicks"},
		"enableTotalRecordCount": {"false"},
	}

	var resp itemsResponseDTO
	if err := c.getContext(ctx, "/Items", params, &resp); err != nil {
		return nil, err
	}

	out := make([]Track, 0, len(resp.Items))
	for _, it := range resp.Items {
		out = append(out, trackFromItem(it))
	}
	return out, nil
}

// IsStreamURL reports whether the given URL looks like an item download
// endpoint. Used by the player to route these URLs through the buffered ffmpeg
// pipeline instead of native HTTP streaming.
func IsStreamURL(path string) bool {
	u, err := url.Parse(path)
	if err != nil {
		return false
	}
	p := strings.ToLower(u.Path)
	return strings.Contains(p, "/items/") && strings.HasSuffix(p, "/download")
}

// StreamItemID extracts an item ID from a download URL belonging to this
// server. It rejects lookalike URLs from other Jellyfin or Emby servers.
func (c *Client) StreamItemID(rawURL string) (string, bool) {
	return StreamItemID(c.baseURL, rawURL)
}

// StreamItemID extracts an item ID from a download URL belonging to the
// Jellyfin or Emby server at baseURL.
func StreamItemID(baseURL, rawURL string) (string, bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", false
	}
	base, err := url.Parse(baseURL)
	if err != nil || !strings.EqualFold(u.Scheme, base.Scheme) || !strings.EqualFold(u.Host, base.Host) {
		return "", false
	}

	prefix := strings.TrimRight(base.Path, "/") + "/Items/"
	if len(u.Path) < len(prefix) || !strings.EqualFold(u.Path[:len(prefix)], prefix) {
		return "", false
	}
	rest := u.Path[len(prefix):]
	itemID, suffix, ok := strings.Cut(rest, "/")
	if !ok || itemID == "" || !strings.EqualFold(suffix, "Download") {
		return "", false
	}
	return itemID, true
}

// ResolveSource returns the download URL of a track path of this server, with
// the current login, at play time. It also refreshes this server's download
// URLs. Other sources pass through unchanged without authentication.
func (c *Client) ResolveSource(source string) (string, error) {
	itemID, ok := playlist.ServerTrackID(c.dialect.name(), source)
	if !ok {
		itemID, ok = c.StreamItemID(source)
	}
	if !ok {
		return source, nil
	}
	if !validItemID(itemID) {
		return "", fmt.Errorf("%s: the track path has an invalid item ID", c.dialect.name())
	}
	if err := c.ensureAuth(); err != nil {
		return "", err
	}
	return c.streamURL(itemID, c.authToken()), nil
}

// SourceRefused handles a download of streamURL that the server refused with
// cause. When the server ended the session, it signs in again and returns the
// URL with the new token. When the server still accepts the token, the user has
// no permission for the download route, and the error names that permission.
func (c *Client) SourceRefused(streamURL string, cause error) (string, error) {
	itemID, ok := c.StreamItemID(streamURL)
	if !ok {
		return "", cause
	}
	// Ping proves that the server accepts the token, or replaces the token.
	if err := c.Ping(); err != nil {
		return "", err
	}
	if u := c.streamURL(itemID, c.authToken()); u != streamURL {
		return u, nil
	}
	return "", fmt.Errorf("%s: %w: %w", c.dialect.name(), playlist.ErrDownloadDenied, cause)
}

// validItemID reports whether id is safe in the path of a request. The path
// of a track can come from a file, a plugin or an IPC client.
func validItemID(id string) bool {
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return id != ""
}

// StreamURL returns an authenticated audio URL for a track item.
func (c *Client) StreamURL(itemID string) string {
	_ = c.ensureAuth()
	return c.streamURL(itemID, c.authToken())
}

// streamURL builds a direct-download stream URL for an item, carrying both the
// modern ApiKey and legacy api_key query parameters.
func (c *Client) streamURL(itemID, token string) string {
	// ApiKey is the auth query param Jellyfin reads on every version (including
	// 10.12+/12 which disable legacy auth); api_key is the legacy alias that
	// older servers still accept. Send both so buffered stream requests that
	// carry no headers work on any server.
	v := url.Values{
		"ApiKey":  {token},
		"api_key": {token},
	}

	// Use the direct item download route rather than the Audio controller.
	// On the live servers used for validation, the Audio endpoints returned
	// 200 with an empty body, while Download returned the original FLAC/MP3
	// bytes with byte-range support.
	u := c.baseURL + path.Join("/", "Items", itemID, "Download")
	if enc := v.Encode(); enc != "" {
		u += "?" + enc
	}
	return u
}

// ReportNowPlaying reports the currently playing track to the server.
func (c *Client) ReportNowPlaying(track playlist.Track, position time.Duration, canSeek bool) error {
	return c.postJSON("/Sessions/Playing", playbackInfo{
		CanSeek:       canSeek,
		ItemID:        track.Meta(c.dialect.metaKey()),
		IsPaused:      false,
		IsMuted:       false,
		PositionTicks: toTicks(position),
		PlayMethod:    "DirectPlay",
	})
}

// ReportProgress reports the position of the playing track to the server.
func (c *Client) ReportProgress(track playlist.Track, position time.Duration) error {
	return c.postJSON("/Sessions/Playing/Progress", playbackInfo{
		CanSeek:       true,
		ItemID:        track.Meta(c.dialect.metaKey()),
		IsPaused:      false,
		IsMuted:       false,
		PositionTicks: toTicks(position),
		PlayMethod:    "DirectPlay",
	})
}

// ReportScrobble reports playback progress and a stop event for the given
// track to the server.
func (c *Client) ReportScrobble(track playlist.Track, elapsed time.Duration, canSeek bool) error {
	progress := playbackInfo{
		CanSeek:       canSeek,
		ItemID:        track.Meta(c.dialect.metaKey()),
		IsPaused:      false,
		IsMuted:       false,
		PositionTicks: toTicks(elapsed),
		PlayMethod:    "DirectPlay",
	}
	if err := c.postJSON("/Sessions/Playing/Progress", progress); err != nil {
		return err
	}
	return c.postJSON("/Sessions/Playing/Stopped", playbackStopInfo{
		ItemID:        track.Meta(c.dialect.metaKey()),
		PositionTicks: toTicks(elapsed),
		Failed:        false,
	})
}

// httpError records an HTTP error response from an Emby or Jellyfin server.
type httpError struct {
	dialect    string
	path       string
	statusCode int
	status     string
	body       string
}

// Error returns the formatted error string without raw response bodies.
func (e *httpError) Error() string {
	return fmt.Sprintf("%s: %s: http status %s", e.dialect, e.path, e.status)
}

// get executes a GET request against the endpoint, unmarshaling JSON into out
// on success and returning a typed httpError for non-200 responses.
func (c *Client) get(p string, params url.Values, out any) error {
	return c.getContext(context.Background(), p, params, out)
}

func (c *Client) getContext(ctx context.Context, p string, params url.Values, out any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := c.ensureAuthContext(ctx); err != nil {
		return err
	}

	resp, err := c.send(ctx, http.MethodGet, p, params, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	default:
		var bodyStr string
		if resp.Body != nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			bodyStr = strings.TrimSpace(string(body))
		}
		return &httpError{
			dialect:    c.dialect.name(),
			path:       p,
			statusCode: resp.StatusCode,
			status:     httpclient.Status(resp),
			body:       bodyStr,
		}
	}

	if err := httpclient.ReadJSON(resp.Body, maxResponseBody, out); err != nil {
		return fmt.Errorf("%s: %s: %w", c.dialect.name(), p, err)
	}
	return nil
}

func (c *Client) postJSON(p string, payload any) error {
	if err := c.ensureAuth(); err != nil {
		return fmt.Errorf("%s: %s: %w", c.dialect.name(), p, err)
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("%s: %s: %w", c.dialect.name(), p, err)
	}

	resp, err := c.send(context.Background(), http.MethodPost, p, nil, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("%s: %s: http status %s", c.dialect.name(), p, httpclient.Status(resp))
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBody))
	return nil
}

// send sends an API request and returns the response, whatever its status.
// A 401 means that the server ended the session. With a configured password,
// send then signs in again and repeats the request 1 time.
func (c *Client) send(ctx context.Context, method, p string, params url.Values, body []byte) (*http.Response, error) {
	for repeated := false; ; repeated = true {
		token := c.authToken()
		req, err := c.newRequest(ctx, method, p, params, body, token)
		if err != nil {
			return nil, err
		}
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", c.dialect.name(), p, netdiag.Explain(err))
		}
		if resp.StatusCode != http.StatusUnauthorized || repeated || !c.hasPassword() {
			return resp, nil
		}
		resp.Body.Close()
		if err := c.replaceToken(ctx, token); err != nil {
			return nil, err
		}
	}
}

func (c *Client) hasPassword() bool { return c.user != "" && c.password != "" }

func (c *Client) ensureAuth() error {
	return c.ensureAuthContext(context.Background())
}

func (c *Client) ensureAuthContext(ctx context.Context) error {
	if c.authToken() != "" {
		return nil
	}
	return c.replaceToken(ctx, "")
}

// replaceToken signs in when old is still the current token. The first of the
// requests that the server refused at the same time signs in. The others wait
// for it and find a new token.
func (c *Client) replaceToken(ctx context.Context, old string) error {
	c.authMu.Lock()
	defer c.authMu.Unlock()
	c.mu.Lock()
	token, refused := c.token, c.refusedAuth
	c.mu.Unlock()
	if token != old {
		return nil
	}
	if refused != nil {
		return refused
	}
	return c.signIn(ctx)
}

// signIn gets a new token for the configured user and password. The caller
// holds authMu.
func (c *Client) signIn(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if !c.hasPassword() {
		return fmt.Errorf("%s: missing token or user/password", c.dialect.name())
	}

	body, err := json.Marshal(map[string]string{
		"Username": c.user,
		"Pw":       c.password,
	})
	if err != nil {
		return fmt.Errorf("%s: auth: %w", c.dialect.name(), err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/Users/AuthenticateByName", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s: auth: %w", c.dialect.name(), err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	c.dialect.applyAuth(req, "", "", c.deviceID())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%s: auth: %w", c.dialect.name(), netdiag.Explain(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("%s: auth: http status %s", c.dialect.name(), httpclient.Status(resp))
		if resp.StatusCode == http.StatusUnauthorized {
			c.mu.Lock()
			c.refusedAuth = err
			c.mu.Unlock()
		}
		return err
	}

	var out authResponseDTO
	if err := httpclient.ReadJSON(resp.Body, maxResponseBody, &out); err != nil {
		return fmt.Errorf("%s: auth: %w", c.dialect.name(), err)
	}
	if out.AccessToken == "" {
		return fmt.Errorf("%s: auth: missing access token", c.dialect.name())
	}
	c.mu.Lock()
	c.token = out.AccessToken
	if c.userID == "" {
		c.userID = out.User.ID
	}
	c.mu.Unlock()
	return nil
}

// newRequest builds an API request that carries token. A body is JSON.
func (c *Client) newRequest(ctx context.Context, method, p string, params url.Values, body []byte, token string) (*http.Request, error) {
	u := c.baseURL + p
	if len(params) > 0 {
		u += "?" + params.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", c.dialect.name(), p, err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.mu.Lock()
	userID := c.userID
	c.mu.Unlock()
	c.dialect.applyAuth(req, token, userID, c.deviceID())
	return req, nil
}

func albumFromItem(it itemDTO) Album {
	a := Album{
		ID:         it.ID,
		Name:       it.Name,
		Artist:     it.AlbumArtist,
		Year:       it.ProductionYear,
		TrackCount: it.ChildCount,
	}
	if len(it.AlbumArtists) > 0 {
		if a.Artist == "" {
			a.Artist = it.AlbumArtists[0].Name
		}
		a.ArtistID = it.AlbumArtists[0].ID
	}
	if a.Artist == "" && len(it.ArtistItems) > 0 {
		a.Artist = it.ArtistItems[0].Name
		a.ArtistID = it.ArtistItems[0].ID
	}
	return a
}

func trackFromItem(it itemDTO) Track {
	t := Track{
		ID:           it.ID,
		Name:         it.Name,
		Album:        it.Album,
		Year:         it.ProductionYear,
		TrackNumber:  it.IndexNumber,
		DurationSecs: int(it.RunTimeTicks / 10_000_000),
	}
	if len(it.Artists) > 0 {
		t.Artist = it.Artists[0]
	} else if len(it.ArtistItems) > 0 {
		t.Artist = it.ArtistItems[0].Name
	}
	return t
}

func sortAlbums(albums []provider.AlbumInfo, sortType string) {
	switch sortType {
	case "", SortAlbumsByName:
		sort.Slice(albums, func(i, j int) bool {
			if strings.EqualFold(albums[i].Name, albums[j].Name) {
				return strings.ToLower(albums[i].Artist) < strings.ToLower(albums[j].Artist)
			}
			return strings.ToLower(albums[i].Name) < strings.ToLower(albums[j].Name)
		})
	case SortAlbumsByArtist:
		sort.Slice(albums, func(i, j int) bool {
			if strings.EqualFold(albums[i].Artist, albums[j].Artist) {
				return strings.ToLower(albums[i].Name) < strings.ToLower(albums[j].Name)
			}
			return strings.ToLower(albums[i].Artist) < strings.ToLower(albums[j].Artist)
		})
	case SortAlbumsByYear:
		sort.Slice(albums, func(i, j int) bool {
			if albums[i].Year == albums[j].Year {
				return strings.ToLower(albums[i].Name) < strings.ToLower(albums[j].Name)
			}
			return albums[i].Year > albums[j].Year
		})
	default:
		sortAlbums(albums, SortAlbumsByName)
	}
}

func canonicalArtistID(id, name string) string {
	if id != "" {
		return id
	}
	if name == "" {
		return ""
	}
	return "name:" + strings.ToLower(name)
}

func toTicks(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	return d.Nanoseconds() / 100
}
