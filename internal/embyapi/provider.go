package embyapi

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

var (
	_ playlist.Provider         = (*Provider)(nil)
	_ playlist.Refresher        = (*Provider)(nil)
	_ provider.ArtistBrowser    = (*Provider)(nil)
	_ provider.AlbumBrowser     = (*Provider)(nil)
	_ provider.AlbumTrackLoader = (*Provider)(nil)
	_ provider.PlaybackReporter = (*Provider)(nil)
	_ provider.ProgressReporter = (*Provider)(nil)
	_ provider.Searcher         = (*Provider)(nil)
)

// Provider exposes a Client as a cliamp provider. The jellyfin and emby
// packages embed it, so both servers share one provider body.
// Playlists returns the Favorites row, the playlists of the server and the
// albums across all music views.
// Tracks returns the tracks for one of these rows.
type Provider struct {
	client        *Client
	name          string
	mu            sync.Mutex
	playlistCache []playlist.PlaylistInfo
	trackCache    map[string][]playlist.Track
	cacheGen      uint64 // changes with each Refresh, so an older request stores nothing
}

// NewProvider returns a Provider for client. name is the display name in the
// provider selector.
func NewProvider(client *Client, name string) *Provider {
	return &Provider{client: client, name: name}
}

// Name returns the display name used in the provider selector.
func (p *Provider) Name() string { return p.name }

// Refresh clears cached playlist, track, and album data so the next call
// re-fetches from the server. Implements playlist.Refresher.
func (p *Provider) Refresh() {
	// The client goes first. A list that is built now from its old albums
	// still has the old cacheGen.
	p.client.ClearCache()
	p.mu.Lock()
	p.playlistCache = nil
	p.trackCache = nil
	p.cacheGen++
	p.mu.Unlock()
}

func (p *Provider) Artists() ([]provider.ArtistInfo, error) {
	artists, err := p.client.Artists()
	if err != nil {
		return nil, fmt.Errorf("artists: %w", err)
	}
	return artists, nil
}

func (p *Provider) ArtistAlbums(artistID string) ([]provider.AlbumInfo, error) {
	albums, err := p.client.ArtistAlbums(artistID)
	if err != nil {
		return nil, fmt.Errorf("artist albums: %w", err)
	}
	return albums, nil
}

func (p *Provider) AlbumList(sortType string, offset, size int) ([]provider.AlbumInfo, error) {
	albums, err := p.client.AlbumList(sortType, offset, size)
	if err != nil {
		return nil, fmt.Errorf("album list: %w", err)
	}
	return albums, nil
}

func (p *Provider) AlbumSortTypes() []provider.SortType {
	return p.client.AlbumSortTypes()
}

func (p *Provider) DefaultAlbumSort() string {
	return p.client.DefaultAlbumSort()
}

func (p *Provider) AlbumTracks(albumID string) ([]playlist.Track, error) {
	return p.Tracks(albumID)
}

func (p *Provider) CanReportPlayback(track playlist.Track) bool {
	return track.Meta(p.client.dialect.metaKey()) != ""
}

// RestoreTrack recognizes a previously played track from this server. The
// path of the returned track holds no login. RestoreTrack does no I/O.
func (p *Provider) RestoreTrack(track playlist.Track) (playlist.Track, bool) {
	itemID, ok := playlist.ServerTrackID(p.client.dialect.name(), track.Path)
	if !ok {
		itemID, ok = p.client.StreamItemID(track.Path)
	}
	if !ok {
		return playlist.Track{}, false
	}
	track.Path = playlist.ServerTrackURI(p.client.dialect.name(), itemID)
	track.ProviderMeta = map[string]string{p.client.dialect.metaKey(): itemID}
	track.Stream = true
	return track, true
}

// OwnsSource reports whether rawURL is a download URL of this server.
func (p *Provider) OwnsSource(rawURL string) bool {
	_, ok := p.client.StreamItemID(rawURL)
	return ok
}

// ResolveSource returns the download URL with the current login when the
// engine opens a track of this server.
func (p *Provider) ResolveSource(source string) (string, error) {
	return p.client.ResolveSource(source)
}

// SourceRefused returns the URL that replaces streamURL after the server
// refused its download with cause, or the error to report.
func (p *Provider) SourceRefused(streamURL string, cause error) (string, error) {
	return p.client.SourceRefused(streamURL, cause)
}

func (p *Provider) ReportNowPlaying(track playlist.Track, position time.Duration, canSeek bool) error {
	return p.client.ReportNowPlaying(track, position, canSeek)
}

func (p *Provider) ReportScrobble(track playlist.Track, elapsed, _ time.Duration, canSeek bool) error {
	return p.client.ReportScrobble(track, elapsed, canSeek)
}

// ReportProgress sends the position of the playing track to the server.
// The shared tick calls it every 15 seconds while the track plays.
// Implements provider.ProgressReporter.
func (p *Provider) ReportProgress(track playlist.Track, position time.Duration) error {
	return p.client.ReportProgress(track, position)
}

// Playlists returns the Favorites row and the playlists of the server (Section
// "Playlists"), then all albums across all music views (Section "Albums").
// Results are cached after the first successful call. Callers get a copy, so
// a change to the returned slice does not change the cache.
func (p *Provider) Playlists() ([]playlist.PlaylistInfo, error) {
	p.mu.Lock()
	if p.playlistCache != nil {
		cached := slices.Clone(p.playlistCache)
		p.mu.Unlock()
		return cached, nil
	}
	cacheGen := p.cacheGen
	p.mu.Unlock()

	var (
		albums          []Album
		albumsErr       error
		serverPlaylists []Playlist
		playlistsErr    error
		reqs            sync.WaitGroup
	)
	reqs.Add(1)
	go func() {
		defer reqs.Done()
		serverPlaylists, playlistsErr = p.client.Playlists()
	}()
	albums, albumsErr = p.client.Albums()
	reqs.Wait()
	if albumsErr != nil {
		return nil, fmt.Errorf("playlists: %w", albumsErr)
	}

	// The Favorites row loads its songs when the user opens it.
	out := make([]playlist.PlaylistInfo, 0, len(albums)+len(serverPlaylists)+1)
	out = append(out, playlist.PlaylistInfo{ID: FavoritesID, Name: "Favorites", Section: sectionPlaylists})
	for _, pl := range serverPlaylists {
		out = append(out, playlist.PlaylistInfo{
			ID:         prefixPlaylist + pl.ID,
			Name:       pl.Name,
			TrackCount: pl.TrackCount,
			Section:    sectionPlaylists,
		})
	}
	for _, a := range albums {
		name := a.Name
		if a.Artist != "" {
			name = a.Artist + " — " + a.Name
		}
		if a.Year > 0 {
			name = fmt.Sprintf("%s (%d)", name, a.Year)
		}
		out = append(out, playlist.PlaylistInfo{
			ID:         a.ID,
			Name:       name,
			TrackCount: a.TrackCount,
			Section:    sectionAlbums,
		})
	}
	if playlistsErr != nil {
		// Show the other rows and report the error. The list is not cached,
		// so the next load asks for the playlists again.
		return out, fmt.Errorf("playlists: %w", playlistsErr)
	}

	p.mu.Lock()
	if p.cacheGen == cacheGen {
		p.playlistCache = out
	}
	p.mu.Unlock()

	return slices.Clone(out), nil
}

const maxTrackCacheEntries = 1000

// FavoritesID is the playlist ID of the Favorites row.
const FavoritesID = "favorites"

const (
	// prefixPlaylist starts the ID of each playlist row of the server. Album
	// rows have the plain item ID.
	prefixPlaylist   = "pl:"
	sectionPlaylists = "Playlists"
	sectionAlbums    = "Albums"
)

// SearchTracks searches the music library for tracks matching query.
// Implements provider.Searcher.
func (p *Provider) SearchTracks(ctx context.Context, query string, limit int) ([]playlist.Track, error) {
	tracks, err := p.client.SearchContext(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	return p.toPlaylistTracks(tracks), nil
}

// Tracks returns the tracks for one album item, playlist or the Favorites row.
// Albums are cached per album id. Callers get a copy of the cached slice.
// Playlists and the Favorites row always ask the server and skip the cache.
func (p *Provider) Tracks(albumID string) ([]playlist.Track, error) {
	if albumID == FavoritesID {
		tracks, err := p.client.Favorites()
		if err != nil {
			return nil, fmt.Errorf("favorites: %w", err)
		}
		return p.toPlaylistTracks(tracks), nil
	}
	if id, ok := strings.CutPrefix(albumID, prefixPlaylist); ok {
		tracks, err := p.client.PlaylistTracks(id)
		if err != nil {
			return nil, fmt.Errorf("playlist tracks: %w", err)
		}
		return p.toPlaylistTracks(tracks), nil
	}
	p.mu.Lock()
	if p.trackCache != nil {
		if cached, ok := p.trackCache[albumID]; ok {
			p.mu.Unlock()
			return slices.Clone(cached), nil
		}
	}
	cacheGen := p.cacheGen
	p.mu.Unlock()

	tracks, err := p.client.Tracks(albumID)
	if err != nil {
		return nil, fmt.Errorf("tracks: %w", err)
	}

	out := p.toPlaylistTracks(tracks)

	p.mu.Lock()
	if p.cacheGen == cacheGen {
		if p.trackCache == nil {
			p.trackCache = make(map[string][]playlist.Track)
		} else if _, exists := p.trackCache[albumID]; !exists && len(p.trackCache) >= maxTrackCacheEntries {
			clear(p.trackCache)
		}
		p.trackCache[albumID] = out
	}
	p.mu.Unlock()

	return slices.Clone(out), nil
}

// toPlaylistTracks converts server Tracks to playlist.Tracks with the item ID
// in the path and under the dialect's metadata key. The path holds no login,
// because the track goes to files, plugins and IPC clients.
func (p *Provider) toPlaylistTracks(tracks []Track) []playlist.Track {
	metaKey := p.client.dialect.metaKey()
	out := make([]playlist.Track, 0, len(tracks))
	for _, t := range tracks {
		out = append(out, playlist.Track{
			Path:         playlist.ServerTrackURI(p.client.dialect.name(), t.ID),
			Title:        t.Name,
			Artist:       t.Artist,
			Album:        t.Album,
			Year:         t.Year,
			TrackNumber:  t.TrackNumber,
			DurationSecs: t.DurationSecs,
			Stream:       true,
			ProviderMeta: map[string]string{metaKey: t.ID},
		})
	}
	return out
}
