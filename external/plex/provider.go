package plex

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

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
	// metaPlayQueue marks the last track of a station batch with the server
	// play queue and the item that the next batch follows, as
	// "<queueID>:<itemID>". The mark travels with the track, so the same
	// track in an album or a playlist continues nothing.
	metaPlayQueue = "plex.play_queue"
)

// Compile-time interface checks.
var (
	_ provider.Searcher         = (*Provider)(nil)
	_ provider.AlbumTrackLoader = (*Provider)(nil)
	_ provider.QueueContinuer   = (*Provider)(nil)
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
	partKeys      map[string]string // ratingKey to stream part
	stations      []string          // [plex] stations: nil shows all, empty hides all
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
	p.mu.Unlock()

	var lists []playlist.PlaylistInfo

	serverPlaylists, err := p.client.Playlists()
	if err != nil {
		return nil, fmt.Errorf("plex: list playlists: %w", err)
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

	sections, err := p.client.MusicSections()
	if err != nil {
		return nil, err
	}
	lists = append(lists, p.stationLists(sections)...)
	for _, sec := range sections {
		albums, err := p.client.Albums(sec.Key)
		if err != nil {
			return nil, err
		}
		for _, a := range albums {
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

	p.mu.Lock()
	p.playlistCache = lists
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

	if !isPlaylist {
		p.mu.Lock()
		if p.trackCache == nil {
			p.trackCache = make(map[string][]playlist.Track)
		} else if _, exists := p.trackCache[playlistID]; !exists && len(p.trackCache) >= maxTrackCacheEntries {
			clear(p.trackCache)
		}
		p.trackCache[playlistID] = tracks
		p.mu.Unlock()
	}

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
	rest, ok := strings.CutPrefix(uri, TrackURIPrefix)
	if !ok {
		return "", fmt.Errorf("plex: invalid track uri %q", uri)
	}
	serverID, id, ok := strings.Cut(rest, ":")
	if !ok || !validPlexID(serverID) || !validPlexID(id) {
		return "", fmt.Errorf("plex: invalid track uri %q", uri)
	}
	current, err := p.client.MachineIdentifier()
	if err != nil {
		return "", fmt.Errorf("plex: resolve server id: %w", err)
	}
	if serverID != current {
		return "", fmt.Errorf("plex: track %s belongs to server %s, not %s", id, serverID, current)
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

// stationLists returns the radio stations of the music sections as list
// entries, picked and ordered by the stations setting. A section whose
// stations cannot be read is skipped: stations are an extra, not the library.
func (p *Provider) stationLists(sections []Section) []playlist.PlaylistInfo {
	if p.stations != nil && len(p.stations) == 0 {
		return nil
	}
	var lists []playlist.PlaylistInfo
	var titles []string // station title without the library, by index of lists
	for _, sec := range sections {
		stations, err := p.client.Stations(sec.Key)
		if err != nil {
			applog.Warn("%v", err)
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
		return lists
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
		if !found {
			applog.Warn("plex: no radio station is named %q", want)
		}
	}
	return picked
}

// stationBatchTracks converts one station batch and marks its last track
// with the place where the server play queue continues.
func (p *Provider) stationBatchTracks(page PlayQueuePage) ([]playlist.Track, error) {
	serverID, err := p.client.MachineIdentifier()
	if err != nil {
		return nil, err
	}
	tracks := p.convertTracks(page.Tracks, serverID, 0)
	if len(tracks) == 0 || page.LastItemID == 0 {
		return tracks, nil
	}
	tracks[len(tracks)-1].ProviderMeta = map[string]string{
		metaPlayQueue: strconv.Itoa(page.QueueID) + ":" + strconv.Itoa(page.LastItemID),
	}
	return tracks, nil
}

// playQueueMark reads the play queue and the item that track's mark names.
func playQueueMark(track playlist.Track) (queueID, itemID int, ok bool) {
	if !strings.HasPrefix(track.Path, TrackURIPrefix) {
		return 0, 0, false
	}
	queue, item, ok := strings.Cut(track.Meta(metaPlayQueue), ":")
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
// batch before. No tracks means that the station's queue has ended.
// Implements provider.QueueContinuer.
func (p *Provider) ContinueAfter(ctx context.Context, track playlist.Track) ([]playlist.Track, error) {
	queueID, itemID, ok := playQueueMark(track)
	if !ok {
		return nil, nil
	}
	page, err := p.client.PlayQueueAfter(ctx, queueID, itemID, stationBatch)
	if err != nil {
		return nil, err
	}
	return p.stationBatchTracks(page)
}
