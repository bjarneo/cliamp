// Package ibroadcast plays the music library of an iBroadcast account
// (https://www.ibroadcast.com). Sign-in is an OAuth device-code flow with the
// client_id of an app that the user creates on media.ibroadcast.com. The
// library server sends the whole library in one response, so cliamp loads it
// once, and browsing and search work on that copy.
package ibroadcast

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// Compile-time interface checks.
var (
	_ playlist.Provider            = (*Provider)(nil)
	_ playlist.Authenticator       = (*Provider)(nil)
	_ playlist.RefreshablePlaylist = (*Provider)(nil)
	_ provider.Searcher            = (*Provider)(nil)
	_ provider.ArtistBrowser       = (*Provider)(nil)
	_ provider.TrackArtistResolver = (*Provider)(nil)
	_ provider.AlbumBrowser        = (*Provider)(nil)
	_ provider.AlbumTrackLoader    = (*Provider)(nil)
	_ provider.BrowseEntryProvider = (*Provider)(nil)
	_ provider.ArtworkProvider     = (*Provider)(nil)
	_ provider.Closer              = (*Provider)(nil)
)

// TrackURIPrefix starts the path of an iBroadcast track:
// "ibroadcast://track/<id>". The stream URL is signed with the access token,
// which expires, so the player resolves the URI when playback starts.
const TrackURIPrefix = "ibroadcast://track/"

// Playlist IDs. A user playlist is "playlist:<id>" and a tag is "tag:<id>".
const (
	recentID        = "recent"
	playlistPrefix  = "playlist:"
	tagPrefix       = "tag:"
	browseArtistsID = "browse/artists"
	browseAlbumsID  = "browse/albums"
)

// recentLimit caps the Recently Added list.
const recentLimit = 200

// artworkSize is the artwork size that ArtworkFor asks for: 150, 300 or 1000.
const artworkSize = 300

// Bitrates are the first segment of a stream path. 128 is the MP3 that
// iBroadcast makes at upload and the only one free accounts get. orig is the
// uploaded file. 96, 192, 256 and 320 are MP3s that the server transcodes
// from the upload on the first request. orig and the transcoded bitrates
// need Premium.
const (
	bitrate128  = "128"
	bitrateOrig = "orig"
)

// premiumBitrates are the transcoded MP3 bitrates.
var premiumBitrates = []string{"96", "192", "256", "320"}

var albumSortTypes = []provider.SortType{
	{ID: "alphabeticalByArtist", Label: "By Artist"},
	{ID: "alphabeticalByName", Label: "By Name"},
	{ID: "newest", Label: "Recently Added"},
	{ID: "byYear", Label: "By Year"},
}

// Provider is the iBroadcast provider.
type Provider struct {
	clientID     string
	clientSecret string
	bitrate      string
	ep           endpoints

	mu         sync.Mutex
	client     *client
	lib        *library
	authCancel context.CancelFunc
	authGen    uint64 // counts sign-ins, so a call clears only its own authCancel
	libGen     uint64 // counts Refresh calls, so a download that spans one is not cached

	libLoad    sync.Mutex // one library download at a time
	silentLoad sync.Mutex // one sign-in from stored credentials at a time
}

// NewFromConfig returns the provider, or nil when [ibroadcast] has no
// client_id.
func NewFromConfig(cfg config.IBroadcastConfig) *Provider {
	if !cfg.IsSet() {
		return nil
	}
	return newProvider(cfg, defaultEndpoints)
}

func newProvider(cfg config.IBroadcastConfig, ep endpoints) *Provider {
	bitrate, ok := normalizeBitrate(cfg.Bitrate)
	if !ok {
		applog.UserError("ibroadcast: unknown bitrate %q, using %q (valid: 96, 128, 192, 256, 320, orig, original)", cfg.Bitrate, bitrate128)
	}
	return &Provider{
		clientID:     strings.TrimSpace(cfg.ClientID),
		clientSecret: strings.TrimSpace(cfg.ClientSecret),
		bitrate:      bitrate,
		ep:           ep,
	}
}

// normalizeBitrate maps a bitrate setting to a stream path segment. An empty
// setting is 128. It reports false for a value it does not know.
func normalizeBitrate(v string) (string, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "", bitrate128:
		return bitrate128, true
	case bitrateOrig, "original":
		return bitrateOrig, true
	}
	if slices.Contains(premiumBitrates, v) {
		return v, true
	}
	return bitrate128, false
}

func (p *Provider) Name() string { return "iBroadcast" }

// ensureClient returns the signed-in client. Without one it signs in from
// the stored credentials, and it returns playlist.ErrNeedsAuth when that is
// not possible.
func (p *Provider) ensureClient() (*client, error) {
	p.mu.Lock()
	c := p.client
	p.mu.Unlock()
	if c != nil {
		return c, nil
	}

	// Two calls that both find no client would both sign in from the stored
	// credentials and could both spend the same refresh token. Let one sign
	// in, and let the others use its client.
	p.silentLoad.Lock()
	defer p.silentLoad.Unlock()
	p.mu.Lock()
	c = p.client
	p.mu.Unlock()
	if c != nil {
		return c, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := p.signInSilent(ctx)
	if err != nil {
		if errors.Is(err, playlist.ErrNeedsAuth) || errors.Is(err, errAuthRevoked) {
			applog.Debug("ibroadcast: stored sign-in unusable: %v", err)
			return nil, playlist.ErrNeedsAuth
		}
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.client == nil {
		p.client = c
	}
	return p.client, nil
}

// signInSilent builds a client from the stored credentials. It never starts
// a device-code sign-in.
func (p *Provider) signInSilent(ctx context.Context) (*client, error) {
	creds, err := credsFile.Load()
	if err != nil {
		return nil, fmt.Errorf("ibroadcast: no stored credentials: %w (%v)", playlist.ErrNeedsAuth, err)
	}
	if creds.ClientID != p.clientID {
		return nil, fmt.Errorf("ibroadcast: stored credentials do not match client_id: %w", playlist.ErrNeedsAuth)
	}
	if creds.RefreshToken == "" {
		return nil, fmt.Errorf("ibroadcast: stored credentials have no refresh token: %w", playlist.ErrNeedsAuth)
	}
	c := newClient(p.ep, p.clientID, p.clientSecret)
	c.accessToken = creds.AccessToken
	c.refreshToken = creds.RefreshToken
	c.expiresAt = creds.ExpiresAt
	c.userID = creds.UserID
	// The status call checks the token and reads the user ID and servers.
	if err := c.loadStatus(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

// signIn runs the interactive sign-in. Tests replace it to control when a
// sign-in ends.
var signIn = (*Provider).signInInteractive

// signInInteractive runs the device-code flow. It shows the approval URL,
// which carries the user code, and polls until the user approves it.
func (p *Provider) signInInteractive(ctx context.Context) (*client, error) {
	c := newClient(p.ep, p.clientID, p.clientSecret)
	dc, err := c.requestDeviceCode(ctx)
	if err != nil {
		return nil, err
	}
	raw := dc.VerificationURIComplete
	if raw == "" {
		raw = dc.VerificationURI
	}
	authURL, err := normalizeVerificationURL(raw)
	if err != nil {
		return nil, err
	}
	authURLObserver.Notify("ibroadcast", authURL)
	if dc.UserCode != "" {
		applog.Info("ibroadcast: sign-in code: %s", dc.UserCode)
	}
	_ = openBrowser(authURL) // best effort; the provider pane shows the URL

	tok, err := c.pollDeviceToken(ctx, dc)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.applyTokenLocked(tok)
	c.saveLocked()
	c.mu.Unlock()
	if err := c.loadStatus(ctx); err != nil {
		return nil, fmt.Errorf("ibroadcast: load account: %w", err)
	}
	return c, nil
}

// Authenticate runs the device-code sign-in. It implements
// playlist.Authenticator.
func (p *Provider) Authenticate() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	p.mu.Lock()
	if p.client != nil {
		p.mu.Unlock()
		return nil
	}
	if p.authCancel != nil {
		p.authCancel()
	}
	p.authGen++
	gen := p.authGen
	p.authCancel = cancel
	p.mu.Unlock()

	c, err := signIn(p, ctx)

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.authGen == gen {
		p.authCancel = nil
		if err == nil {
			p.client = c
		}
	}
	return err
}

// Close cancels a sign-in that runs. It implements provider.Closer.
func (p *Provider) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.authGen++
	if p.authCancel != nil {
		p.authCancel()
		p.authCancel = nil
	}
}

// Refresh drops the loaded library, so the next call downloads it again. It
// implements playlist.Refresher.
func (p *Provider) Refresh() {
	p.mu.Lock()
	p.lib = nil
	p.libGen++
	p.mu.Unlock()
}

// CanRefreshPlaylist reports whether id stays valid across Refresh. Every
// list ID is a library ID, so all of them do.
func (p *Provider) CanRefreshPlaylist(id string) bool {
	return id == recentID || strings.HasPrefix(id, playlistPrefix) || strings.HasPrefix(id, tagPrefix)
}

// mapErr turns a revoked sign-in into playlist.ErrNeedsAuth and drops the
// client c, so the next access signs in again.
func (p *Provider) mapErr(c *client, err error) error {
	if !errors.Is(err, errAuthRevoked) {
		return err
	}
	p.mu.Lock()
	if p.client == c {
		p.client = nil
		p.lib = nil
		applog.UserWarn("ibroadcast: sign-in expired, sign in again")
	}
	p.mu.Unlock()
	return playlist.ErrNeedsAuth
}

// library returns the loaded library, and downloads it when needed.
func (p *Provider) library() (*library, error) {
	p.mu.Lock()
	lib := p.lib
	p.mu.Unlock()
	if lib != nil {
		return lib, nil
	}

	c, err := p.ensureClient()
	if err != nil {
		return nil, err
	}
	p.libLoad.Lock()
	defer p.libLoad.Unlock()
	p.mu.Lock()
	lib, gen := p.lib, p.libGen
	p.mu.Unlock()
	if lib != nil {
		return lib, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	start := time.Now()
	lib, err = c.fetchLibrary(ctx)
	if err != nil {
		return nil, p.mapErr(c, err)
	}
	applog.Info("ibroadcast: loaded library: %d tracks in %s", len(lib.tracks), time.Since(start).Round(time.Millisecond))
	// A Refresh during the download asked for newer data than lib may hold.
	// Return lib, but do not cache it, so the next call downloads again.
	p.mu.Lock()
	if p.client == c && p.libGen == gen {
		p.lib = lib
	}
	p.mu.Unlock()
	return lib, nil
}

// loadedLibrary returns the library when it is loaded, without network
// access.
func (p *Provider) loadedLibrary() *library {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lib
}

// Playlists returns Recently Added, the user playlists and the tags. It
// implements playlist.Provider.
func (p *Provider) Playlists() ([]playlist.PlaylistInfo, error) {
	lib, err := p.library()
	if err != nil {
		return nil, err
	}
	lists := []playlist.PlaylistInfo{{
		ID:         recentID,
		Name:       "Recently Added",
		TrackCount: min(recentLimit, len(lib.liveTracks())),
		Section:    "Library",
	}}

	pls := make([]*libPlaylist, 0, len(lib.playlists))
	for _, pl := range lib.playlists {
		pls = append(pls, pl)
	}
	slices.SortFunc(pls, func(a, b *libPlaylist) int { return compareFold(a.Name, b.Name) })
	for _, pl := range pls {
		tracks := lib.resolve(pl.Tracks)
		lists = append(lists, playlist.PlaylistInfo{
			ID:           playlistPrefix + strconv.FormatInt(pl.ID, 10),
			Name:         pl.Name,
			TrackCount:   len(tracks),
			DurationSecs: totalLength(tracks),
			Section:      "Playlists",
		})
	}

	tags := make([]*libTag, 0, len(lib.tags))
	for _, t := range lib.tags {
		if !t.Archived {
			tags = append(tags, t)
		}
	}
	slices.SortFunc(tags, func(a, b *libTag) int { return compareFold(a.Name, b.Name) })
	for _, t := range tags {
		tracks := lib.resolve(t.Tracks)
		lists = append(lists, playlist.PlaylistInfo{
			ID:           tagPrefix + strconv.FormatInt(t.ID, 10),
			Name:         t.Name,
			TrackCount:   len(tracks),
			DurationSecs: totalLength(tracks),
			Section:      "Tags",
		})
	}
	return lists, nil
}

// BrowseEntries adds Artists and Albums to the Library section, after
// Recently Added. It implements provider.BrowseEntryProvider.
func (p *Provider) BrowseEntries() []provider.BrowseEntry {
	return []provider.BrowseEntry{
		{ID: browseArtistsID, Name: "Artists", Section: "Library", Mode: provider.BrowseArtists, AfterID: recentID},
		{ID: browseAlbumsID, Name: "Albums", Section: "Library", Mode: provider.BrowseAlbums, AfterID: recentID},
	}
}

// Tracks returns the tracks of a list from Playlists. It implements
// playlist.Provider.
func (p *Provider) Tracks(id string) ([]playlist.Track, error) {
	lib, err := p.library()
	if err != nil {
		return nil, err
	}
	var tracks []*libTrack
	switch {
	case id == recentID:
		tracks = lib.liveTracks()
		slices.SortStableFunc(tracks, func(a, b *libTrack) int {
			return cmp.Or(cmp.Compare(b.Uploaded, a.Uploaded), cmp.Compare(b.ID, a.ID))
		})
		tracks = tracks[:min(recentLimit, len(tracks))]
	case strings.HasPrefix(id, playlistPrefix):
		pl := lib.playlists[parseID(strings.TrimPrefix(id, playlistPrefix))]
		if pl == nil {
			return nil, fmt.Errorf("ibroadcast: no playlist %q", id)
		}
		tracks = lib.resolve(pl.Tracks)
	case strings.HasPrefix(id, tagPrefix):
		t := lib.tags[parseID(strings.TrimPrefix(id, tagPrefix))]
		if t == nil {
			return nil, fmt.Errorf("ibroadcast: no tag %q", id)
		}
		tracks = lib.resolve(t.Tracks)
	default:
		return nil, fmt.Errorf("ibroadcast: unknown list %q", id)
	}
	return lib.toTracks(tracks), nil
}

// SearchTracks finds tracks whose title, artist, album or genre contain
// every word of query. It implements provider.Searcher.
func (p *Provider) SearchTracks(ctx context.Context, query string, limit int) ([]playlist.Track, error) {
	lib, err := p.library()
	if err != nil {
		return nil, err
	}
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return nil, nil
	}
	var hits []*libTrack
	for _, t := range lib.liveTracks() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		hay := strings.ToLower(strings.Join([]string{t.Title, lib.artistName(t.ArtistID), lib.albumName(t.AlbumID), t.Genre}, "\n"))
		if containsAll(hay, words) {
			hits = append(hits, t)
		}
	}
	lib.sortTracks(hits)
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return lib.toTracks(hits), nil
}

// Artists returns the artists that have tracks. It implements
// provider.ArtistBrowser.
func (p *Provider) Artists() ([]provider.ArtistInfo, error) {
	lib, err := p.library()
	if err != nil {
		return nil, err
	}
	albums := lib.albumsByArtist()
	out := make([]provider.ArtistInfo, 0, len(albums))
	for id, list := range albums {
		a := lib.artists[id]
		if a == nil || a.Trashed {
			continue
		}
		out = append(out, provider.ArtistInfo{ID: strconv.FormatInt(id, 10), Name: displayName(a.Name, "Unknown Artist"), AlbumCount: len(list)})
	}
	slices.SortFunc(out, func(a, b provider.ArtistInfo) int { return compareFold(a.Name, b.Name) })
	return out, nil
}

// ArtistAlbums returns the albums of an artist: the albums credited to the
// artist and the albums that hold a track of the artist. It implements
// provider.ArtistBrowser.
func (p *Provider) ArtistAlbums(artistID string) ([]provider.AlbumInfo, error) {
	lib, err := p.library()
	if err != nil {
		return nil, err
	}
	albums := lib.albumsByArtist()[parseID(artistID)]
	slices.SortFunc(albums, func(a, b *libAlbum) int {
		return cmp.Or(cmp.Compare(a.Year, b.Year), compareFold(a.Name, b.Name), cmp.Compare(a.Disc, b.Disc))
	})
	out := make([]provider.AlbumInfo, 0, len(albums))
	for _, a := range albums {
		out = append(out, lib.albumInfo(a))
	}
	return out, nil
}

// ArtistForTrack returns the artist of an iBroadcast track. It answers from
// the loaded library only. It implements provider.TrackArtistResolver.
func (p *Provider) ArtistForTrack(track playlist.Track) (provider.ArtistInfo, bool) {
	lib := p.loadedLibrary()
	if lib == nil {
		return provider.ArtistInfo{}, false
	}
	t := lib.tracks[trackID(track)]
	if t == nil {
		return provider.ArtistInfo{}, false
	}
	a := lib.artists[t.ArtistID]
	if a == nil || a.Trashed {
		return provider.ArtistInfo{}, false
	}
	return provider.ArtistInfo{ID: strconv.FormatInt(a.ID, 10), Name: displayName(a.Name, "Unknown Artist")}, true
}

// AlbumList returns a page of albums in the sort order sortType. It
// implements provider.AlbumBrowser.
func (p *Provider) AlbumList(sortType string, offset, size int) ([]provider.AlbumInfo, error) {
	lib, err := p.library()
	if err != nil {
		return nil, err
	}
	albums := lib.liveAlbums()
	newest := map[int64]string{}
	if sortType == "newest" {
		for _, a := range albums {
			for _, t := range lib.resolve(a.Tracks) {
				newest[a.ID] = max(newest[a.ID], t.Uploaded)
			}
		}
	}
	slices.SortFunc(albums, func(a, b *libAlbum) int {
		byName := cmp.Or(compareFold(a.Name, b.Name), cmp.Compare(a.Disc, b.Disc), cmp.Compare(a.ID, b.ID))
		switch sortType {
		case "alphabeticalByName":
			return byName
		case "newest":
			return cmp.Or(cmp.Compare(newest[b.ID], newest[a.ID]), byName)
		case "byYear":
			return cmp.Or(cmp.Compare(b.Year, a.Year), byName)
		default:
			return cmp.Or(compareFold(lib.artistName(a.ArtistID), lib.artistName(b.ArtistID)), cmp.Compare(a.Year, b.Year), byName)
		}
	})
	if offset < 0 {
		offset = 0
	}
	if offset >= len(albums) {
		return nil, nil
	}
	end := len(albums)
	if size > 0 {
		end = min(end, offset+size)
	}
	out := make([]provider.AlbumInfo, 0, end-offset)
	for _, a := range albums[offset:end] {
		out = append(out, lib.albumInfo(a))
	}
	return out, nil
}

func (p *Provider) AlbumSortTypes() []provider.SortType { return albumSortTypes }

func (p *Provider) DefaultAlbumSort() string { return albumSortTypes[0].ID }

// AlbumTracks returns the tracks of an album in track order. It implements
// provider.AlbumTrackLoader.
func (p *Provider) AlbumTracks(albumID string) ([]playlist.Track, error) {
	lib, err := p.library()
	if err != nil {
		return nil, err
	}
	a := lib.albums[parseID(albumID)]
	if a == nil {
		return nil, fmt.Errorf("ibroadcast: no album %q", albumID)
	}
	tracks := lib.resolve(a.Tracks)
	slices.SortStableFunc(tracks, func(x, y *libTrack) int {
		return cmp.Or(cmp.Compare(x.Number, y.Number), compareFold(x.Title, y.Title))
	})
	return lib.toTracks(tracks), nil
}

// ArtworkFor returns the cover URL of an iBroadcast track. It answers from
// the loaded library only. It implements provider.ArtworkProvider.
func (p *Provider) ArtworkFor(track playlist.Track) (string, bool) {
	lib := p.loadedLibrary()
	p.mu.Lock()
	c := p.client
	p.mu.Unlock()
	if lib == nil || c == nil {
		return "", false
	}
	t := lib.tracks[trackID(track)]
	if t == nil || t.ArtworkID == 0 {
		return "", false
	}
	return c.artworkURL(t.ArtworkID, artworkSize), true
}

// ResolveSource turns an ibroadcast://track/<id> URI into a signed stream
// URL when playback starts. providers.go registers it with the player.
func (p *Provider) ResolveSource(uri string) (string, error) {
	id := parseID(strings.TrimPrefix(uri, TrackURIPrefix))
	if id == 0 || !strings.HasPrefix(uri, TrackURIPrefix) {
		return "", fmt.Errorf("ibroadcast: invalid track URI %q", uri)
	}
	lib, err := p.library()
	if err != nil {
		return "", err
	}
	t := lib.tracks[id]
	if t == nil || t.File == "" {
		return "", fmt.Errorf("ibroadcast: track %d is not in the library", id)
	}
	c, err := p.ensureClient()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	u, err := c.streamURL(ctx, t.ID, t.File, p.bitrate)
	if err != nil {
		return "", p.mapErr(c, err)
	}
	return u, nil
}

// liveTracks returns the tracks that are not in the trash.
func (lib *library) liveTracks() []*libTrack {
	out := make([]*libTrack, 0, len(lib.tracks))
	for _, t := range lib.tracks {
		if !t.Trashed && t.File != "" {
			out = append(out, t)
		}
	}
	return out
}

// resolve returns the live tracks of ids in order. Unknown and trashed IDs
// are skipped.
func (lib *library) resolve(ids []int64) []*libTrack {
	out := make([]*libTrack, 0, len(ids))
	for _, id := range ids {
		if t := lib.tracks[id]; t != nil && !t.Trashed && t.File != "" {
			out = append(out, t)
		}
	}
	return out
}

// liveAlbums returns the albums that hold at least one live track.
func (lib *library) liveAlbums() []*libAlbum {
	out := make([]*libAlbum, 0, len(lib.albums))
	for _, a := range lib.albums {
		if !a.Trashed && len(lib.resolve(a.Tracks)) > 0 {
			out = append(out, a)
		}
	}
	return out
}

// albumsByArtist maps each artist ID to its live albums: the albums
// credited to the artist and the albums that hold a track of the artist.
func (lib *library) albumsByArtist() map[int64][]*libAlbum {
	out := map[int64][]*libAlbum{}
	for _, a := range lib.liveAlbums() {
		seen := map[int64]bool{}
		add := func(artistID int64) {
			if artistID != 0 && !seen[artistID] {
				seen[artistID] = true
				out[artistID] = append(out[artistID], a)
			}
		}
		add(a.ArtistID)
		for _, t := range lib.resolve(a.Tracks) {
			add(t.ArtistID)
		}
	}
	return out
}

// sortTracks orders tracks by artist, album, track number and title.
func (lib *library) sortTracks(tracks []*libTrack) {
	slices.SortStableFunc(tracks, func(a, b *libTrack) int {
		return cmp.Or(
			compareFold(lib.artistName(a.ArtistID), lib.artistName(b.ArtistID)),
			compareFold(lib.albumName(a.AlbumID), lib.albumName(b.AlbumID)),
			cmp.Compare(a.Number, b.Number),
			compareFold(a.Title, b.Title),
		)
	})
}

func (lib *library) artistName(id int64) string {
	if a := lib.artists[id]; a != nil {
		return a.Name
	}
	return ""
}

func (lib *library) albumName(id int64) string {
	if a := lib.albums[id]; a != nil {
		return a.Name
	}
	return ""
}

func (lib *library) albumInfo(a *libAlbum) provider.AlbumInfo {
	name := displayName(a.Name, "Unknown Album")
	if a.Disc > 1 {
		name = fmt.Sprintf("%s (Disc %d)", name, a.Disc)
	}
	info := provider.AlbumInfo{
		ID:         strconv.FormatInt(a.ID, 10),
		Name:       name,
		Artist:     lib.artistName(a.ArtistID),
		Year:       a.Year,
		TrackCount: len(lib.resolve(a.Tracks)),
	}
	if a.ArtistID != 0 {
		info.ArtistID = strconv.FormatInt(a.ArtistID, 10)
	}
	return info
}

func (lib *library) toTracks(in []*libTrack) []playlist.Track {
	out := make([]playlist.Track, len(in))
	for i, t := range in {
		id := strconv.FormatInt(t.ID, 10)
		out[i] = playlist.Track{
			Path:         TrackURIPrefix + id,
			Title:        displayName(t.Title, "Untitled"),
			Artist:       lib.artistName(t.ArtistID),
			Album:        lib.albumName(t.AlbumID),
			Genre:        t.Genre,
			Year:         t.Year,
			TrackNumber:  t.Number,
			DurationSecs: t.Length,
			Stream:       true,
			ProviderMeta: map[string]string{provider.MetaIBroadcastID: id},
		}
	}
	return out
}

// trackID returns the iBroadcast ID of track, or 0 for another provider's
// track.
func trackID(track playlist.Track) int64 {
	if id := track.Meta(provider.MetaIBroadcastID); id != "" {
		return parseID(id)
	}
	if rest, ok := strings.CutPrefix(track.Path, TrackURIPrefix); ok {
		return parseID(rest)
	}
	return 0
}

func parseID(s string) int64 {
	id, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func totalLength(tracks []*libTrack) int {
	n := 0
	for _, t := range tracks {
		n += t.Length
	}
	return n
}

func displayName(name, fallback string) string {
	if strings.TrimSpace(name) == "" {
		return fallback
	}
	return name
}

func compareFold(a, b string) int {
	return cmp.Compare(strings.ToLower(a), strings.ToLower(b))
}

func containsAll(hay string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}
