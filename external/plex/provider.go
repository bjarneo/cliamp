package plex

import (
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

// ID prefixes and section labels used to group Plex playlists and albums in
// the browse view. Playlist IDs are prefixed so they can be told apart from
// album ratingKeys (both live in the same server-side metadata key space).
const (
	// TrackURIPrefix starts the token-free path that queues, history,
	// favorites, playlists, resume state and IPC keep for a Plex track. The
	// path is plex:track:<serverID>:<ratingKey>; the server ID keeps a saved
	// path from resolving against a different server.
	TrackURIPrefix       = "plex:track:"
	prefixPlaylist       = "pl:"
	prefixStation        = "st:"
	sectionAlbums        = "Albums"
	sectionPlaylists     = "Playlists"
	sectionRadio         = "Radio"
	maxTrackCacheEntries = 1000

	// stationBatch is how many tracks a station loads at a time. When the
	// last one starts, the next batch is appended.
	stationBatch = 30
)

// Compile-time interface checks.
var (
	_ provider.ArtistBrowser       = (*Provider)(nil)
	_ provider.BrowseLabeler       = (*Provider)(nil)
	_ provider.BrowseEntryProvider = (*Provider)(nil)
	_ provider.BrowseModeProvider  = (*Provider)(nil)
	_ provider.Searcher            = (*Provider)(nil)
	_ provider.AlbumTrackLoader    = (*Provider)(nil)
	_ provider.ProgressReporter    = (*Provider)(nil)
	_ provider.QueueContinuer      = (*Provider)(nil)
)

// Provider implements playlist.Provider for a Plex Media Server.
// Playlists() returns server audio playlists (Section "Playlists"), then the
// library radio stations (Section "Radio"), then albums from all music library
// sections (Section "Albums").
// Tracks() returns the tracks for a playlist, station or album; playlist IDs
// are distinguished by the "pl:" prefix and station IDs by "st:".
type Provider struct {
	client        *Client
	mu            sync.Mutex
	playlistCache []playlist.PlaylistInfo
	trackCache    map[string][]playlist.Track
	cacheGen      uint64            // changes with each Refresh, so an older request stores nothing
	partKeys      map[string]string // ratingKey to stream part
	stations      []string          // [plex] stations: nil shows all, empty hides all
	// startedKey and startedPlays hold the track whose play started last and
	// the plays that the server had counted for it by then.
	startedKey   string
	startedPlays int
}

// newProvider returns a Provider backed by the given Client.
func newProvider(client *Client) *Provider {
	return &Provider{client: client}
}

// NewFromConfig returns a Provider from a PlexConfig, or nil when it holds no
// credentials. A browser sign-in, with client_id and server_id, finds the
// server's address through plex.tv; a manual setup uses its URL.
func NewFromConfig(cfg config.PlexConfig) *Provider {
	if !cfg.IsSet() {
		return nil
	}
	var p *Provider
	if cfg.ClientID != "" && cfg.ServerID != "" {
		p = newProvider(NewAccountClient(cfg.Token, cfg.ClientID, cfg.ServerID, cfg.Libraries...))
	} else {
		p = newProvider(NewClient(cfg.URL, cfg.Token, cfg.Libraries...))
	}
	p.stations = cfg.Stations
	return p
}

// Name returns the display name used in the provider selector.
func (p *Provider) Name() string { return "Plex" }

// Playlists returns the server's audio playlists first, then the library
// radio stations, then all albums
// across all Plex music library sections, each tagged with its section so the
// browse view renders them under headers. Results are cached after the first
// successful call.
func (p *Provider) Playlists() ([]playlist.PlaylistInfo, error) {
	p.mu.Lock()
	if p.playlistCache != nil {
		cached := slices.Clone(p.playlistCache)
		p.mu.Unlock()
		return cached, nil
	}
	cacheGen := p.cacheGen
	p.mu.Unlock()

	var lists []playlist.PlaylistInfo

	var (
		serverPlaylists []Playlist
		playlistsErr    error
		sections        []Section
		sectionsErr     error
		reqs            sync.WaitGroup
	)
	reqs.Add(2)
	go func() {
		defer reqs.Done()
		serverPlaylists, playlistsErr = p.client.Playlists()
	}()
	go func() {
		defer reqs.Done()
		sections, sectionsErr = p.client.MusicSections()
	}()
	reqs.Wait()
	if playlistsErr != nil {
		return nil, fmt.Errorf("plex: list playlists: %w", playlistsErr)
	}
	for _, pl := range serverPlaylists {
		lists = append(lists, playlist.PlaylistInfo{
			ID:           prefixPlaylist + pl.RatingKey,
			Name:         pl.Title,
			TrackCount:   pl.TrackCount,
			DurationSecs: pl.DurationSecs,
			Section:      sectionPlaylists,
		})
	}

	if sectionsErr != nil {
		return nil, sectionsErr
	}
	var stations []playlist.PlaylistInfo
	var stationsErr error
	albumsBySection := make([][]Album, len(sections))
	albumErrs := make([]error, len(sections))
	reqs.Add(1 + len(sections))
	go func() {
		defer reqs.Done()
		stations, stationsErr = p.stationLists(sections)
	}()
	for i, sec := range sections {
		go func() {
			defer reqs.Done()
			albumsBySection[i], albumErrs[i] = p.client.Albums(sec.Key)
		}()
	}
	reqs.Wait()
	lists = append(lists, stations...)
	for i := range sections {
		if albumErrs[i] != nil {
			return nil, albumErrs[i]
		}
		for _, a := range albumsBySection[i] {
			name := a.ArtistName + " — " + a.Title
			if a.Year > 0 {
				name = fmt.Sprintf("%s — %s (%d)", a.ArtistName, a.Title, a.Year)
			}
			lists = append(lists, playlist.PlaylistInfo{
				ID:         a.RatingKey,
				Name:       name,
				TrackCount: a.TrackCount,
				Section:    sectionAlbums,
			})
		}
	}

	if len(lists) == 0 {
		return nil, fmt.Errorf("plex: no matching music libraries or audio playlists found on this server")
	}
	if stationsErr != nil {
		// Stations are extra. When they fail, show the other lists and
		// report the error. The list is not cached, so the next load asks
		// for the stations again.
		return lists, stationsErr
	}

	p.mu.Lock()
	if p.cacheGen == cacheGen {
		p.playlistCache = lists
	}
	p.mu.Unlock()

	return slices.Clone(lists), nil
}

// Refresh clears cached playlist and track data so the next call re-fetches
// from the server. Implements playlist.Refresher.
func (p *Provider) Refresh() {
	p.mu.Lock()
	p.playlistCache = nil
	p.trackCache = nil
	p.partKeys = nil
	p.cacheGen++
	p.mu.Unlock()
	p.client.RefreshConnection()
}

// Tracks returns the tracks for the playlist or album identified by
// playlistID. Playlist IDs (prefixed "pl:") load via the server playlists
// endpoint; album IDs load via the album children endpoint. Each track's Path
// is a token-free plex:track:<serverID>:<ratingKey> URI that ResolveSource
// turns into a stream URL at play time. Tracks with no streamable part (missing Media/Part
// data) are silently skipped. Album tracks are cached per album ID; playlist
// tracks are intentionally not cached so smart playlists always reflect their
// current server contents. A station ID (prefixed "st:") starts a new server
// play queue on every call and returns its first batch.
func (p *Provider) Tracks(playlistID string) ([]playlist.Track, error) {
	if key, ok := strings.CutPrefix(playlistID, prefixStation); ok {
		page, err := p.client.StartStation(key, stationBatch)
		if err != nil {
			return nil, err
		}
		return p.stationBatchTracks(page)
	}
	isPlaylist := strings.HasPrefix(playlistID, prefixPlaylist)

	p.mu.Lock()
	if !isPlaylist && p.trackCache != nil {
		if cached, ok := p.trackCache[playlistID]; ok {
			p.mu.Unlock()
			return slices.Clone(cached), nil
		}
	}
	cacheGen := p.cacheGen
	p.mu.Unlock()

	var (
		plexTracks []Track
		err        error
	)
	if isPlaylist {
		plexTracks, err = p.client.PlaylistTracks(strings.TrimPrefix(playlistID, prefixPlaylist))
	} else {
		plexTracks, err = p.client.Tracks(playlistID)
	}
	if err != nil {
		return nil, err
	}

	serverID, err := p.client.MachineIdentifier()
	if err != nil {
		return nil, err
	}
	tracks := p.convertTracks(plexTracks, serverID, 0)

	p.mu.Lock()
	if !isPlaylist && p.cacheGen == cacheGen {
		if p.trackCache == nil {
			p.trackCache = make(map[string][]playlist.Track)
		} else if _, exists := p.trackCache[playlistID]; !exists && len(p.trackCache) >= maxTrackCacheEntries {
			clear(p.trackCache)
		}
		p.trackCache[playlistID] = tracks
	}
	p.mu.Unlock()

	return slices.Clone(tracks), nil
}

// SearchTracks searches the Plex music library for tracks matching query.
// Implements provider.Searcher.
func (p *Provider) SearchTracks(ctx context.Context, query string, limit int) ([]playlist.Track, error) {
	plexTracks, err := p.client.SearchContext(ctx, query)
	if err != nil {
		return nil, err
	}
	serverID, err := p.client.MachineIdentifier()
	if err != nil {
		return nil, err
	}
	return p.convertTracks(plexTracks, serverID, limit), nil
}

// convertTracks converts Plex tracks to playlist tracks, skipping entries
// without a valid ratingKey or a streamable part. If limit > 0, at most limit
// tracks are returned. Each Path is a token-free plex:track:<serverID>:<ratingKey>
// URI; ResolveSource adds the token when playback starts.
func (p *Provider) convertTracks(plexTracks []Track, serverID string, limit int) []playlist.Track {
	tracks := make([]playlist.Track, 0, len(plexTracks))
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, t := range plexTracks {
		if !validPlexID(t.RatingKey) || t.PartKey == "" {
			continue
		}
		if p.partKeys == nil {
			p.partKeys = make(map[string]string)
		}
		p.partKeys[t.RatingKey] = t.PartKey
		tracks = append(tracks, playlist.Track{
			Path:         TrackURIPrefix + serverID + ":" + t.RatingKey,
			Title:        t.Title,
			Artist:       t.ArtistName,
			Album:        t.AlbumName,
			Year:         t.Year,
			TrackNumber:  t.TrackNumber,
			DurationSecs: t.Duration / 1000,
			Stream:       true,
		})
		if limit > 0 && len(tracks) >= limit {
			break
		}
	}
	return tracks
}

// ResolveSource turns a plex:track:<serverID>:<ratingKey> URI into an
// authenticated stream URL when playback starts. A path saved from another
// server is refused, and after a restart the part is read from the track's
// metadata once.
func (p *Provider) ResolveSource(uri string) (string, error) {
	id, err := p.trackRatingKey(context.Background(), uri)
	if err != nil {
		return "", err
	}
	// The address may have died while the last track played. The check
	// comes before any request that carries the token.
	if err := p.client.CheckRoute(); err != nil {
		return "", fmt.Errorf("plex: resolve track %s: %w", id, err)
	}
	p.mu.Lock()
	partKey := p.partKeys[id]
	p.mu.Unlock()
	if partKey == "" {
		track, err := p.client.Track(id)
		if err != nil {
			return "", fmt.Errorf("plex: resolve track %s: %w", id, err)
		}
		if track.PartKey == "" {
			return "", fmt.Errorf("plex: track %s has no streamable part", id)
		}
		partKey = track.PartKey
		p.mu.Lock()
		if p.partKeys == nil {
			p.partKeys = make(map[string]string)
		}
		p.partKeys[id] = partKey
		p.mu.Unlock()
	}
	return p.client.StreamURL(partKey), nil
}

// SourceMissing returns the URL that replaces streamURL after the server
// answered its download with a 404, or the error to report. Plex gives a
// replaced file a new part under the ratingKey of the track, so the part is
// read from the metadata again.
func (p *Provider) SourceMissing(uri, streamURL string, cause error) (string, error) {
	if _, id, ok := parseTrackURI(uri); ok {
		p.mu.Lock()
		delete(p.partKeys, id)
		p.mu.Unlock()
	}
	next, err := p.ResolveSource(uri)
	if err != nil {
		return "", err
	}
	if next == streamURL {
		return "", cause
	}
	return next, nil
}

// parseTrackURI splits a plex:track:<serverID>:<ratingKey> URI. It does no I/O.
func parseTrackURI(uri string) (serverID, ratingKey string, ok bool) {
	rest, ok := strings.CutPrefix(uri, TrackURIPrefix)
	if !ok {
		return "", "", false
	}
	serverID, ratingKey, ok = strings.Cut(rest, ":")
	if !ok || !validPlexID(serverID) || !validPlexID(ratingKey) {
		return "", "", false
	}
	return serverID, ratingKey, true
}

// trackRatingKey returns the ratingKey of a track URI. A path saved from
// another server is refused, so its ratingKey never names a different track
// on this server.
func (p *Provider) trackRatingKey(ctx context.Context, uri string) (string, error) {
	serverID, id, ok := parseTrackURI(uri)
	if !ok {
		// The path is not quoted: an entry saved by an early cliamp version
		// is a stream URL with the token in it.
		return "", errors.New("plex: invalid track uri")
	}
	current, err := p.client.machineIdentifier(ctx)
	if err != nil {
		return "", fmt.Errorf("plex: resolve server id: %w", err)
	}
	if serverID != current {
		return "", fmt.Errorf("plex: track %s belongs to server %s, not %s", id, serverID, current)
	}
	return id, nil
}

// validPlexID reports whether id is safe to put in a token-free track path.
// Plex ratingKeys and machine identifiers use letters, digits, '-' and '_'.
func validPlexID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') &&
			(r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

// AlbumTracks returns the tracks for the given album (ratingKey).
// Implements provider.AlbumTrackLoader.
func (p *Provider) AlbumTracks(albumID string) ([]playlist.Track, error) {
	return p.Tracks(albumID)
}

// BrowseLabels names the two levels of the hierarchical browser. Plex uses
// the artist level for album collections. Implements provider.BrowseLabeler.
func (*Provider) BrowseLabels() (string, string) { return "Collection", "Album" }

// BrowseModes offers only the route from a collection to its albums. The
// route that loads every track of an artist does not fit a collection.
// Implements provider.BrowseModeProvider.
func (*Provider) BrowseModes() []provider.BrowseMode {
	return []provider.BrowseMode{provider.BrowseArtistAlbums}
}

// BrowseEntries adds the row that opens the collection browser. The row
// starts the Albums section, and a server with no albums gets no row.
// Implements provider.BrowseEntryProvider.
func (*Provider) BrowseEntries() []provider.BrowseEntry {
	return []provider.BrowseEntry{{
		ID:             "browse:collections",
		Name:           "Browse collections",
		Section:        sectionAlbums,
		BeforeSection:  sectionAlbums,
		Mode:           provider.BrowseArtistAlbums,
		OpenInPlaylist: true,
	}}
}

// Artists returns the album collections of the music libraries, in the
// artist level of the browser. Nothing is cached, so a new collection shows
// the next time the browser opens. Implements provider.ArtistBrowser.
func (p *Provider) Artists() ([]provider.ArtistInfo, error) {
	sections, err := p.client.MusicSections()
	if err != nil {
		return nil, err
	}
	var collections []provider.ArtistInfo
	for _, sec := range sections {
		items, err := p.client.albumCollections(sec.Key)
		if err != nil {
			return nil, err
		}
		for _, c := range items {
			collections = append(collections, provider.ArtistInfo{
				ID:         c.RatingKey,
				Name:       c.Title,
				AlbumCount: c.AlbumCount,
			})
		}
	}
	return collections, nil
}

// ArtistAlbums returns the albums of the collection with the given
// ratingKey, in the order of the server. Implements provider.ArtistBrowser.
func (p *Provider) ArtistAlbums(id string) ([]provider.AlbumInfo, error) {
	albums, err := p.client.collectionAlbums(id)
	if err != nil {
		return nil, err
	}
	out := make([]provider.AlbumInfo, 0, len(albums))
	for _, a := range albums {
		out = append(out, provider.AlbumInfo{
			ID:         a.RatingKey,
			Name:       a.Title,
			Artist:     a.ArtistName,
			Year:       a.Year,
			TrackCount: a.TrackCount,
		})
	}
	return out, nil
}

// CanReportPlayback reports whether track has a Plex track path. It does no
// I/O; the reports check that the path names this server.
func (p *Provider) CanReportPlayback(track playlist.Track) bool {
	_, _, ok := parseTrackURI(track.Path)
	return ok
}

// ReportNowPlaying tells the server that track started, so its dashboard
// shows it. It also notes how many plays the server has counted so far, for
// ReportScrobble. Implements provider.PlaybackReporter.
func (p *Provider) ReportNowPlaying(track playlist.Track, position time.Duration, _ bool) error {
	id, err := p.reportKey(track)
	if err != nil {
		return err
	}
	err = p.reportPlaying(id, track, position)
	p.noteStart(id)
	return err
}

// noteStart reads how many plays the server has counted for the track at
// ratingKey and keeps the number as the start count of its play. A failed
// read leaves no start count.
func (p *Provider) noteStart(ratingKey string) {
	ctx, cancel := context.WithTimeout(context.Background(), reportTimeout)
	defer cancel()
	plays, err := p.client.PlayCount(ctx, ratingKey)
	if err != nil {
		ratingKey = ""
	}
	p.mu.Lock()
	p.startedKey, p.startedPlays = ratingKey, plays
	p.mu.Unlock()
}

// ReportProgress tells the server the position of the playing track.
// Implements provider.ProgressReporter.
func (p *Provider) ReportProgress(track playlist.Track, position time.Duration) error {
	id, err := p.reportKey(track)
	if err != nil {
		return err
	}
	return p.reportPlaying(id, track, position)
}

// reportPlaying sends the playing state of track. A track of unknown length
// sends none: the server needs the length to place the position.
func (p *Provider) reportPlaying(id string, track playlist.Track, position time.Duration) error {
	duration := track.Duration()
	if duration <= 0 {
		return nil
	}
	return p.timeline(id, timelinePlaying, position, duration)
}

// ReportScrobble ends the server's session for track and makes sure that the
// play is counted once. The server counts some plays by itself from the
// playing reports and others not, so the scrobble is sent only when the play
// count has not grown since the track started. Without that count, as after
// a failed start report, the scrobble is sent.
//
// The same track can play again with no new start report, as after a rewind
// with previous. So the count after this play becomes the start count of the
// next one, unless another track started in the meantime.
// Implements provider.PlaybackReporter.
func (p *Provider) ReportScrobble(track playlist.Track, elapsed, duration time.Duration, _ bool) error {
	id, err := p.reportKey(track)
	if err != nil {
		return err
	}
	stopErr := p.timeline(id, timelineStopped, elapsed, duration)

	p.mu.Lock()
	known, before := p.startedKey == id, p.startedPlays
	// The start count of another track stays: that track is playing.
	replay := known || p.startedKey == ""
	p.startedKey = ""
	p.mu.Unlock()

	if known {
		// The read has its own time limit: one that used up a shared limit
		// would leave none for the scrobble, and the play would be lost.
		ctx, cancel := context.WithTimeout(context.Background(), reportTimeout)
		plays, err := p.client.PlayCount(ctx, id)
		cancel()
		if err == nil && plays > before {
			p.mu.Lock()
			p.startedKey, p.startedPlays = id, plays
			p.mu.Unlock()
			return stopErr
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), reportTimeout)
	err = p.client.Scrobble(ctx, id)
	cancel()
	if replay && err == nil {
		p.noteStart(id)
	}
	if stopErr != nil && err != nil {
		return fmt.Errorf("%w; %w", stopErr, err)
	}
	return errors.Join(stopErr, err)
}

// reportTimeout bounds one request of a playback report. Reports run one at
// a time, so a server that does not answer must not hold back the reports
// behind it.
const reportTimeout = 10 * time.Second

// reportKey returns the ratingKey to report track under.
func (p *Provider) reportKey(track playlist.Track) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), reportTimeout)
	defer cancel()
	return p.trackRatingKey(ctx, track.Path)
}

// timeline sends one timeline state of the track at ratingKey.
func (p *Provider) timeline(ratingKey, state string, position, duration time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), reportTimeout)
	defer cancel()
	return p.client.ReportTimeline(ctx, ratingKey, state, position, duration)
}

// stationLists returns the radio stations of the music sections as list
// entries, picked and ordered by the stations setting. A section whose
// stations cannot be read is skipped. The stations of the other sections
// then come with the error of the first such section.
func (p *Provider) stationLists(sections []Section) ([]playlist.PlaylistInfo, error) {
	if p.stations != nil && len(p.stations) == 0 {
		return nil, nil
	}
	var lists []playlist.PlaylistInfo
	var titles []string // station title without the library, by index of lists
	var firstErr error
	for _, sec := range sections {
		stations, err := p.client.Stations(sec.Key)
		if err != nil {
			applog.Warn("%v", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, st := range stations {
			name := st.Title
			if len(sections) > 1 {
				name += " · " + sec.Title
			}
			lists = append(lists, playlist.PlaylistInfo{ID: prefixStation + st.Key, Name: name, Section: sectionRadio})
			titles = append(titles, st.Title)
		}
	}
	if p.stations == nil {
		return lists, firstErr
	}
	var picked []playlist.PlaylistInfo
	for _, want := range p.stations {
		found := false
		for i, l := range lists {
			if strings.EqualFold(titles[i], want) {
				picked = append(picked, l)
				found = true
			}
		}
		// A station of a section that failed is not missing from the server.
		if !found && firstErr == nil {
			applog.Warn("plex: no radio station is named %q", want)
		}
	}
	return picked, firstErr
}

// stationBatchTracks converts one station batch and marks its last track
// with the place where the server play queue continues. The mark is the
// ProviderMeta key playlist.MetaQueueContinue with the server play queue and
// the item that the next batch follows, as "<queueID>:<itemID>". It stays
// with the queue entry, so the same track in an album or a playlist continues
// nothing. cliamp does not save the mark, so a favorite, a history entry or
// a saved playlist holds the track and not the station.
func (p *Provider) stationBatchTracks(page PlayQueuePage) ([]playlist.Track, error) {
	serverID, err := p.client.MachineIdentifier()
	if err != nil {
		return nil, err
	}
	tracks := p.convertTracks(page.Tracks, serverID, 0)
	if len(tracks) == 0 || page.LastItemID == 0 {
		return tracks, nil
	}
	last := &tracks[len(tracks)-1]
	if last.ProviderMeta == nil {
		last.ProviderMeta = make(map[string]string, 1)
	}
	last.ProviderMeta[playlist.MetaQueueContinue] = strconv.Itoa(page.QueueID) + ":" + strconv.Itoa(page.LastItemID)
	return tracks, nil
}

// playQueueMark reads the play queue and the item that track's mark names.
func playQueueMark(track playlist.Track) (queueID, itemID int, ok bool) {
	if !strings.HasPrefix(track.Path, TrackURIPrefix) {
		return 0, 0, false
	}
	queue, item, ok := strings.Cut(track.Meta(playlist.MetaQueueContinue), ":")
	if !ok {
		return 0, 0, false
	}
	queueID, err := strconv.Atoi(queue)
	if err != nil || queueID <= 0 {
		return 0, 0, false
	}
	itemID, err = strconv.Atoi(item)
	if err != nil || itemID <= 0 {
		return 0, 0, false
	}
	return queueID, itemID, true
}

// CanContinueAfter reports whether track ends a station batch. It does no
// I/O. Implements provider.QueueContinuer.
func (p *Provider) CanContinueAfter(track playlist.Track) bool {
	_, _, ok := playQueueMark(track)
	return ok
}

// ContinueAfter returns the station batch after track, the last track of the
// batch before. No tracks means that the station's queue has ended. A track
// of another server is refused: its mark names a different play queue on
// this server. Implements provider.QueueContinuer.
func (p *Provider) ContinueAfter(ctx context.Context, track playlist.Track) ([]playlist.Track, error) {
	queueID, itemID, ok := playQueueMark(track)
	if !ok {
		return nil, nil
	}
	if _, err := p.trackRatingKey(ctx, track.Path); err != nil {
		return nil, err
	}
	page, err := p.client.PlayQueueAfter(ctx, queueID, itemID, stationBatch)
	if err != nil {
		return nil, err
	}
	return p.stationBatchTracks(page)
}
