package model

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/lyrics"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/resolve"
)

// — Message types used by tea.Cmd constructors —

// devicesListedMsg carries the result of listing audio output devices.
type devicesListedMsg struct {
	devices []player.AudioDevice
	gen     uint64
	err     error
}

type deviceSwitch struct {
	name string
	job  *ipcJob
}

// deviceSwitchedMsg signals that an audio device switch attempt completed.
type deviceSwitchedMsg struct {
	name    string
	err     error
	skipped bool
}

// deviceSwitched records the end of an audio device switch: the status, the
// device and its config entry. It returns the error of the config write.
func (m *Model) deviceSwitched(name string, err error) error {
	if err != nil {
		m.status.Errorf(statusTTLDefault, "Switch failed: %s", err)
		return nil
	}
	if player.IsDefaultAudioDevice(name) {
		m.status.Show("Audio output: System default", statusTTLDefault)
		name = ""
	} else {
		m.status.Showf(statusTTLDefault, "Audio output: %s", name)
	}
	m.audioDevice = name
	return m.saveConfigString("audio_device", name)
}

// SetEQPresetMsg is sent by Wasm plugins to change the EQ preset by name.
// If Bands is non-nil, the bands are applied and the name becomes a custom label.
type SetEQPresetMsg struct {
	Name  string
	Bands *[10]float64 // nil = use built-in preset bands or keep current for a custom label
}

// SetEQBandMsg is sent by Wasm plugins to adjust one band of the Custom curve.
type SetEQBandMsg struct {
	Band int
	Gain float64
}

// ShowStatusMsg is sent by Wasm plugins to display a message in the status bar.
// Duration <= 0 falls back to the default status TTL.
type ShowStatusMsg struct {
	Text     string
	Duration time.Duration
}

type tracksLoadedMsg struct {
	tracks        []playlist.Track
	playlistID    string
	providerName  string
	playlistExact bool
	gen           uint64
	resumeIdx     int
	resumeOffset  time.Duration
	offset        int // TrackPager: offset this page was fetched at
	next          int // TrackPager: next offset to fetch, 0 when fully loaded
	pager         provider.TrackPager
	err           error
}

type playlistsLoadedMsg struct {
	playlists    []playlist.PlaylistInfo
	providerName string
	gen          uint64
	err          error
}

// feedsLoadedMsg carries tracks resolved from remote feed/M3U URLs,
// along with the original source URLs so downstream handlers can identify
// the source (e.g. YouTube Radio) without re-scanning external state.
type feedsLoadedMsg struct {
	tracks   []playlist.Track
	urls     []string // original source URLs that produced these tracks
	autoPlay bool     // whether to start playback automatically
	gen      uint64
	err      error
	load     func() ([]playlist.Track, error) // runs the same load again
}

// feedTrackResolvedMsg carries episodes resolved from a feed track in the
// playlist. gen and queue hold the stream and queue generations at the start.
type feedTrackResolvedMsg struct {
	url    string
	tracks []playlist.Track
	err    error
	gen    uint64
	queue  uint64
}

// lyricsLoadedMsg carries parsed LRC output.
type lyricsLoadedMsg struct {
	lines []lyrics.Line
	err   error
	query string
	gen   uint64
}

// embeddedMetaRefreshedMsg carries local file tags read off the Update goroutine.
type embeddedMetaRefreshedMsg struct {
	gen   uint64
	path  string
	track playlist.Track
}

// netSearchResultsMsg carries the result set of a yt-dlp/sc-dlp search query
// so the UI can present a picker rather than auto-queuing.
type netSearchResultsMsg struct {
	tracks []playlist.Track
	err    error
	query  string
	gen    uint64
}

// streamPlayedMsg signals that an async PlayAtForGeneration completed.
type streamPlayedMsg struct {
	path  string
	gen   uint64
	start time.Duration // the position that the player was asked to start at
	err   error
}

// stationRefreshedMsg carries a directory lookup for a radio favorite whose
// saved stream URL failed. err is the original playback error, kept for the
// final report when the lookup found no moved station.
type stationRefreshedMsg struct {
	path  string
	gen   uint64
	track playlist.Track
	ok    bool
	err   error
}

// streamPreloadedMsg signals that an async PreloadForGeneration completed.
type streamPreloadedMsg struct {
	path   string
	gen    uint64
	err    error
	stored bool // the track has a stored position, so nothing is armed
}

type attachNotifierMsg struct{ notifier playback.Notifier }

// ytdlBatchMsg carries an incrementally loaded batch of yt-dlp tracks.
// The gen field ties the response to a specific batch session so stale
// responses from a previous or reloaded playlist are discarded.
type ytdlBatchMsg struct {
	gen    uint64 // batch session generation
	tracks []playlist.Track
	err    error
}

// trackSavedMsg reports the result of an async track save.
type trackSavedMsg struct {
	path     string
	err      error
	download bool // the save ran yt-dlp and counts as a pending download
}

// — Navidrome browser message types —

// navArtistsLoadedMsg carries the full artist list from a provider browser.
type navArtistsLoadedMsg struct {
	artists []provider.ArtistInfo
	gen     uint64
	err     error
}

// navAlbumsLoadedMsg carries one page of albums and the fetch offset.
type navAlbumsLoadedMsg struct {
	albums []provider.AlbumInfo
	offset int  // the offset this page was requested at
	isLast bool // true when the server returned fewer than the requested page size
	gen    uint64
	err    error
}

// navTracksLoadedMsg carries the track list from a provider.AlbumTrackLoader.
type navTracksLoadedMsg struct {
	tracks []playlist.Track
	gen    uint64
	err    error
}

// navGenresLoadedMsg carries the category list from a provider genre browser.
type navGenresLoadedMsg struct {
	genres []provider.GenreInfo
	gen    uint64
	err    error
}

// genreFavoriteMsg carries the result of a genre favorite toggle. The browser
// can change before the result, so prov, labels and genre are those of the key.
type genreFavoriteMsg struct {
	prov     playlist.Provider
	labels   navLabels
	genre    provider.GenreInfo
	favorite bool
	err      error
}

// provAuthDoneMsg signals that interactive provider authentication completed.
type provAuthDoneMsg struct {
	providerName string
	gen          uint64
	err          error
}

// ProvAuthURLMsg carries the OAuth URL produced by a provider's interactive
// auth flow so the TUI can display it. Used as a fallback when the launched
// browser doesn't reach the user (e.g. inside containers or headless envs).
type ProvAuthURLMsg struct {
	ProviderName string
	URL          string
}

// — Command constructors —

func AttachNotifier(notifier playback.Notifier) tea.Msg {
	return attachNotifierMsg{notifier: notifier}
}

func listDevicesCmd(selected string, gen uint64) tea.Cmd {
	return func() tea.Msg {
		devices, err := player.ListAudioDevices(selected)
		return devicesListedMsg{devices: devices, gen: gen, err: err}
	}
}

// Both the picker and IPC wait for the Model to record the previous
// switch before they start another one.
func (m *Model) switchDevice(name string, job *ipcJob) tea.Cmd {
	m.deviceSwitches = append(m.deviceSwitches, deviceSwitch{name: name, job: job})
	if len(m.deviceSwitches) > 1 {
		return nil
	}
	return m.deviceSwitches[0].run
}

func (s deviceSwitch) run() tea.Msg {
	if s.job != nil && !s.job.active() {
		return deviceSwitchedMsg{skipped: true}
	}
	return deviceSwitchedMsg{name: s.name, err: player.SwitchAudioDevice(s.name)}
}

func (m *Model) finishDeviceSwitch(msg deviceSwitchedMsg) tea.Cmd {
	var job *ipcJob
	if len(m.deviceSwitches) > 0 {
		job = m.deviceSwitches[0].job
		m.deviceSwitches[0] = deviceSwitch{}
		m.deviceSwitches = m.deviceSwitches[1:]
	}
	if !msg.skipped {
		// The device can change even if the caller disconnected meanwhile.
		saveErr := m.deviceSwitched(msg.name, msg.err)
		if job != nil {
			switch {
			case errors.Is(msg.err, player.ErrDeviceNotFound):
				job.fail(ipc.Errorf(ipc.CodeNotFound, "switch the audio device: %v", msg.err))
			case msg.err != nil:
				job.fail(ipc.Errorf(ipc.CodeFailed, "switch the audio device: %v", msg.err))
			case saveErr != nil:
				job.fail(ipc.Errorf(ipc.CodeFailed, "save the audio device: %v", saveErr))
			default:
				m.succeedWithState(*job)
			}
		}
	}
	if len(m.deviceSwitches) == 0 {
		return nil
	}
	return m.deviceSwitches[0].run
}

// authenticateProviderCmd runs the interactive auth flow for a provider.
func authenticateProviderCmd(auth playlist.Authenticator, providerName string, gen uint64) tea.Cmd {
	return func() tea.Msg {
		return provAuthDoneMsg{providerName: providerName, gen: gen, err: auth.Authenticate()}
	}
}

// authenticateCodeCmd completes a provider.CodeAuthenticator sign-in with the
// code the user typed in the pane.
func authenticateCodeCmd(ca provider.CodeAuthenticator, code, providerName string, gen uint64) tea.Cmd {
	return func() tea.Msg {
		return provAuthDoneMsg{providerName: providerName, gen: gen, err: ca.Authenticate(code)}
	}
}

// radioListsRefreshMsg requests a projection of current in-memory Radio state.
// Unlike remote provider results it never carries a potentially stale row snapshot.
type radioListsRefreshMsg struct{ gen uint64 }

func fetchPlaylistsCmd(ctx context.Context, prov playlist.Provider, gen uint64) tea.Cmd {
	if _, ok := provider.As[provider.LocalPlaylistProjector](prov); ok {
		return func() tea.Msg { return radioListsRefreshMsg{gen: gen} }
	}
	return func() tea.Msg {
		pls, err := loadPlaylists(ctx, prov)
		return playlistsLoadedMsg{playlists: pls, providerName: prov.Name(), gen: gen, err: err}
	}
}

// radioListenersLoadedMsg carries live listener counts per cliamp channel
// slug. A nil map means the fetch failed: rows show no counts, never zero.
type radioListenersLoadedMsg struct {
	counts map[string]int
	gen    uint64
}

// radioListenersTimeout bounds both statistics documents behind one fetch.
// A failure stays silent: the provider rows simply show no listener counts.
const radioListenersTimeout = 30 * time.Second

func fetchRadioListenersCmd(lc provider.ListenerCounter, gen uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), radioListenersTimeout)
		defer cancel()
		counts, err := lc.ListenerCounts(ctx)
		if err != nil {
			return radioListenersLoadedMsg{gen: gen}
		}
		return radioListenersLoadedMsg{counts: counts, gen: gen}
	}
}

func fetchYTDLBatchCmd(gen uint64, pageURL string, start, count int) tea.Cmd {
	return func() tea.Msg {
		tracks, err := resolve.ResolveYTDLBatch(pageURL, start, count, "")
		return ytdlBatchMsg{gen: gen, tracks: tracks, err: err}
	}
}

func resolveFeedTrackCmd(feedURL string, gen, queue uint64) tea.Cmd {
	return func() tea.Msg {
		tracks, err := resolve.Remote([]string{feedURL})
		return feedTrackResolvedMsg{url: feedURL, tracks: tracks, err: err, gen: gen, queue: queue}
	}
}

func loadFeedsCmd(urls []string, autoPlay bool, gen uint64, load func() ([]playlist.Track, error)) tea.Cmd {
	return func() tea.Msg {
		tracks, err := load()
		return feedsLoadedMsg{tracks: tracks, urls: urls, autoPlay: autoPlay, gen: gen, err: err, load: load}
	}
}

func resolveRemoteCmd(urls []string, autoPlay bool) tea.Cmd {
	return loadFeedsCmd(urls, autoPlay, 0, func() ([]playlist.Track, error) { return resolve.Remote(urls) })
}

// resolveURLCmdGen resolves a single URL typed by the user. It classifies the
// input the same way command-line arguments are classified, so raw stream and
// audio-file addresses load as tracks instead of being parsed as feeds.
func resolveURLCmdGen(rawURL string, autoPlay bool, gen uint64) tea.Cmd {
	return loadFeedsCmd([]string{rawURL}, autoPlay, gen, func() ([]playlist.Track, error) {
		tracks, err := resolve.URL(rawURL)
		if err != nil {
			return nil, fmt.Errorf("resolving URL: %w", err)
		}
		return tracks, nil
	})
}

func refreshEmbeddedMetaCmd(track playlist.Track, gen uint64) tea.Cmd {
	path := track.Path
	return func() tea.Msg {
		refreshed := playlist.RefreshEmbeddedMetadata(track)
		return embeddedMetaRefreshedMsg{gen: gen, path: path, track: refreshed}
	}
}

func fetchTrackLyricsCmd(ctx context.Context, track playlist.Track, q lyrics.Query, query string, gen uint64, sources []trackLyricsSource) tea.Cmd {
	lookups := lyricsLookups(track, sources)
	return func() tea.Msg {
		lines, err := lyrics.Lookup(requestContext(ctx), track.EmbeddedLyrics, q, lookups...)
		return lyricsLoadedMsg{lines: lines, err: err, query: query, gen: gen}
	}
}

func fetchNetSearchCmd(query string, gen uint64) tea.Cmd {
	return func() tea.Msg {
		tracks, err := resolve.Remote([]string{query})
		return netSearchResultsMsg{tracks: tracks, err: err, query: query, gen: gen}
	}
}

func playStreamCmd(p player.Engine, path string, knownDuration time.Duration, startAt func() time.Duration, gen uint64) tea.Cmd {
	return func() tea.Msg {
		source, start := playbackSource(path), startAt()
		return streamPlayedMsg{path: path, gen: gen, start: start, err: p.PlayAtForGeneration(source, knownDuration, start, gen)}
	}
}

// preloadStreamCmd arms path for a gapless switch. A gapless switch starts a
// track at 0:00, so a track with a stored position is not armed. storedAt is
// nil when no provider stores a position for the track.
func preloadStreamCmd(p player.Engine, path string, knownDuration time.Duration, storedAt func() time.Duration, gen, preloadGen uint64) tea.Cmd {
	return func() tea.Msg {
		if storedAt != nil && storedAt() > 0 {
			return streamPreloadedMsg{path: path, gen: gen, stored: true}
		}
		err := p.PreloadForGeneration(playbackSource(path), knownDuration, preloadGen)
		return streamPreloadedMsg{path: path, gen: gen, err: err}
	}
}

// stationListTimeout bounds the read of the M3U or PLS file of a station. The
// file has a few lines, so a server that needs longer does not serve a list.
const stationListTimeout = 10 * time.Second

// playbackSource returns what the player opens for path. A station often has
// the URL of an M3U or PLS file, and its stream is the first URL in that file.
// When the file names no stream, the player gets path and reports the error.
func playbackSource(path string) string {
	if !isStationList(path) {
		return path
	}
	ctx, cancel := context.WithTimeout(context.Background(), stationListTimeout)
	defer cancel()
	tracks, err := resolve.RemoteContext(ctx, []string{path})
	if err != nil {
		applog.Warn("read the station list: %v", err)
	}
	for _, track := range tracks {
		if playlist.IsURL(track.Path) {
			return track.Path
		}
	}
	return path
}

// isStationList reports whether path is the URL of an M3U or PLS file.
func isStationList(path string) bool {
	return playlist.IsURL(path) && (playlist.IsPLS(path) || playlist.IsM3U(path))
}

// fetchTracksPageCmd fetches one page of a paged provider's tracks. The chain is
// driven from the message loop rather than from a goroutine: the handler for the
// resulting message issues the command for the next offset, so pages stay
// strictly sequential and a superseded load stops as soon as one of its messages
// is dropped by the generation guard. The end of ctx ends the page of a plugin.
func fetchTracksPageCmd(ctx context.Context, pager provider.TrackPager, name, playlistID string, offset int, gen uint64) tea.Cmd {
	return func() tea.Msg {
		tracks, next, err := bound(ctx, pager).TracksPage(playlistID, offset)
		return tracksLoadedMsg{tracks: tracks, playlistID: playlistID, providerName: name, offset: offset, next: next, pager: pager, gen: gen, err: err}
	}
}

// loadPlaylists loads the lists of a source. A plugin ends the load with ctx.
func loadPlaylists(ctx context.Context, prov playlist.Provider) ([]playlist.PlaylistInfo, error) {
	if p, ok := prov.(interface {
		PlaylistsContext(context.Context) ([]playlist.PlaylistInfo, error)
	}); ok {
		return p.PlaylistsContext(ctx)
	}
	return prov.Playlists()
}

// loadTracks loads the tracks of a list. A plugin ends the load with ctx.
func loadTracks(ctx context.Context, prov playlist.Provider, playlistID string) ([]playlist.Track, error) {
	if p, ok := prov.(interface {
		TracksContext(context.Context, string) ([]playlist.Track, error)
	}); ok {
		return p.TracksContext(ctx, playlistID)
	}
	return prov.Tracks(playlistID)
}

// loadAlbumTracks does the same for an album.
func loadAlbumTracks(ctx context.Context, loader provider.AlbumTrackLoader, albumID string) ([]playlist.Track, error) {
	if l, ok := loader.(interface {
		AlbumTracksContext(context.Context, string) ([]playlist.Track, error)
	}); ok {
		return l.AlbumTracksContext(ctx, albumID)
	}
	return loader.AlbumTracks(albumID)
}

// bound returns b with its lists bound to ctx, when b belongs to a plugin.
func bound[T any](ctx context.Context, b T) T {
	if p, ok := any(b).(interface{ WithContext(context.Context) any }); ok {
		if c, ok := p.WithContext(ctx).(T); ok {
			return c
		}
	}
	return b
}

// saveContext returns the context of a call of p that saves a favorite or a
// rating. The host of a plugin limits each call. Its limit starts after the
// calls before it, so a save can wait for a long list to load.
func saveContext(ctx context.Context, p any, limit time.Duration) (context.Context, context.CancelFunc) {
	if _, ok := p.(interface{ WithContext(context.Context) any }); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, limit)
}

func fetchTracksCmd(ctx context.Context, prov playlist.Provider, playlistID string, gen uint64) tea.Cmd {
	return func() tea.Msg {
		tracks, err := loadTracks(ctx, prov, playlistID)
		if err != nil {
			return tracksLoadedMsg{playlistID: playlistID, providerName: prov.Name(), gen: gen, err: err}
		}
		// Resolve PLS/M3U wrapper URLs to actual stream URLs so the
		// player receives a direct audio stream instead of a playlist file.
		tracks, expanded := resolveWrapperURLs(tracks)
		msg := tracksLoadedMsg{tracks: tracks, playlistID: playlistID, providerName: prov.Name(), playlistExact: !expanded, gen: gen}
		msg.resumeIdx, msg.resumeOffset = resumeTarget(prov, playlistID, tracks)
		return msg
	}
}

// resumeTarget returns the track and the position where prov continues a list.
// Both are 0 when it stored none.
func resumeTarget(prov playlist.Provider, playlistID string, tracks []playlist.Track) (int, time.Duration) {
	if rt, ok := provider.As[provider.ResumeTarget](prov); ok {
		if idx, offset := rt.ResumeTarget(playlistID, tracks); offset > 0 && idx >= 0 && idx < len(tracks) {
			return idx, offset
		}
	}
	return 0, 0
}

// resolveWrapperURLs expands any PLS/M3U track paths into the actual stream
// URLs they contain. Non-wrapper tracks are passed through unchanged.
func resolveWrapperURLs(tracks []playlist.Track) ([]playlist.Track, bool) {
	var out []playlist.Track
	expanded := false
	for _, t := range tracks {
		if isStationList(t.Path) {
			resolved, err := resolve.Remote([]string{t.Path})
			if err == nil && len(resolved) > 0 {
				expanded = true
				// Preserve station identity separately from the resolved playback
				// URL. Do not turn arbitrary provider wrappers into radio stations.
				radioStation := provider.IsRadioStationTrack(t)
				for i := range resolved {
					if radioStation {
						resolved[i].ProviderMeta = maps.Clone(t.ProviderMeta)
						resolved[i].Genre = t.Genre
					}
					if resolved[i].Title == "" || resolved[i].Title == resolved[i].Path {
						resolved[i].Title = t.Title
					}
					if resolved[i].Artist == "" {
						resolved[i].Artist = t.Artist
					}
					if t.Realtime {
						resolved[i].Realtime = true
					}
				}
				out = append(out, resolved...)
				continue
			}
		}
		out = append(out, t)
	}
	return out, expanded
}

const (
	navAlbumPageSize = 100
	// navAlbumMaxPages stops the load of all albums when a provider never
	// sends a short page.
	navAlbumMaxPages = 1000
)

func fetchNavArtistsCmd(b provider.ArtistBrowser, gen uint64) tea.Cmd {
	return func() tea.Msg {
		artists, err := b.Artists()
		return navArtistsLoadedMsg{artists: artists, gen: gen, err: err}
	}
}

func fetchNavArtistAlbumsCmd(b provider.ArtistBrowser, artistID string, gen uint64) tea.Cmd {
	return func() tea.Msg {
		albums, err := b.ArtistAlbums(artistID)
		// Artist album lists are complete in one call — treat as last page.
		return navAlbumsLoadedMsg{albums: albums, offset: 0, isLast: true, gen: gen, err: err}
	}
}

func fetchNavAlbumListCmd(b provider.AlbumBrowser, sortType string, offset int, gen uint64) tea.Cmd {
	return func() tea.Msg {
		albums, err := b.AlbumList(sortType, offset, navAlbumPageSize)
		return navAlbumsLoadedMsg{
			albums: albums,
			offset: offset,
			isLast: len(albums) < navAlbumPageSize,
			gen:    gen,
			err:    err,
		}
	}
}

// fetchNavRemainingAlbumsCmd loads the albums after the loaded ones, page by
// page.
func fetchNavRemainingAlbumsCmd(ctx context.Context, cancel context.CancelFunc, b provider.AlbumBrowser, sortType string, loaded []provider.AlbumInfo, gen uint64) tea.Cmd {
	ctx = requestContext(ctx)
	b = bound(ctx, b)
	return func() tea.Msg {
		if cancel != nil {
			defer cancel()
		}
		start := len(loaded)
		albums := slices.Clip(loaded) // The Model owns the space after it.
		for range navAlbumMaxPages {
			if err := ctx.Err(); err != nil {
				return navAlbumsLoadedMsg{offset: start, gen: gen, err: err}
			}
			page, err := b.AlbumList(sortType, len(albums), navAlbumPageSize)
			if err != nil {
				return navAlbumsLoadedMsg{offset: start, gen: gen, err: err}
			}
			if repeatsAlbums(albums, page) {
				// The provider ignored the offset, so each further page
				// is the same.
				return navAlbumsLoadedMsg{albums: albums[start:], offset: start, isLast: true, gen: gen}
			}
			albums = append(albums, page...)
			if len(page) < navAlbumPageSize {
				return navAlbumsLoadedMsg{albums: albums[start:], offset: start, isLast: true, gen: gen}
			}
		}
		return navAlbumsLoadedMsg{albums: albums[start:], offset: start, gen: gen}
	}
}

// repeatsAlbums reports whether page holds the albums that albums ends with.
func repeatsAlbums(albums, page []provider.AlbumInfo) bool {
	n := len(page)
	return n > 0 && n <= len(albums) && slices.Equal(page, albums[len(albums)-n:])
}

func fetchNavAlbumTracksCmd(l provider.AlbumTrackLoader, albumID string, gen uint64) tea.Cmd {
	return func() tea.Msg {
		tracks, err := l.AlbumTracks(albumID)
		return navTracksLoadedMsg{tracks: tracks, gen: gen, err: err}
	}
}

func fetchNavGenresCmd(b provider.GenreBrowser, gen uint64) tea.Cmd {
	return func() tea.Msg {
		genres, err := b.Genres()
		return navGenresLoadedMsg{genres: genres, gen: gen, err: err}
	}
}

// toggleGenreFavoriteCmd toggles msg.genre and completes msg with the result. A
// plugin can wait for a list that still loads, so Update must not do this.
func toggleGenreFavoriteCmd(t provider.GenreFavoriteToggler, msg genreFavoriteMsg) tea.Cmd {
	return func() tea.Msg {
		msg.favorite, msg.err = t.ToggleGenreFavorite(msg.genre.ID)
		return msg
	}
}

func fetchNavGenreTracksCmd(b provider.GenreBrowser, genreID, sortType string, gen uint64) tea.Cmd {
	return func() tea.Msg {
		tracks, err := b.GenreTracks(genreID, sortType)
		return navTracksLoadedMsg{tracks: tracks, gen: gen, err: err}
	}
}

func fetchNavGenreSearchCmd(parent context.Context, cancelParent context.CancelFunc, s provider.GenreSearcher, query string, gen uint64) tea.Cmd {
	return func() tea.Msg {
		if cancelParent != nil {
			defer cancelParent()
		}
		ctx, cancel := context.WithTimeout(requestContext(parent), 30*time.Second)
		defer cancel()
		genres, err := s.SearchGenres(ctx, query, 100)
		return navGenresLoadedMsg{genres: genres, gen: gen, err: err}
	}
}

// catalogSearchMsg carries the result of a provider.CatalogSearcher.SearchCatalog call.
type catalogSearchMsg struct {
	count        int
	providerName string
	gen          uint64
	err          error
}

func fetchCatalogSearchCmd(s provider.CatalogSearcher, providerName, query string, gen uint64) tea.Cmd {
	return func() tea.Msg {
		count, err := s.SearchCatalog(query)
		return catalogSearchMsg{count: count, providerName: providerName, gen: gen, err: err}
	}
}

// — Catalog batch loading for providers with lazy catalogs —

// catalogBatchSize is the number of catalog entries to fetch per page.
const catalogBatchSize = 100

// catalogBatchMsg carries the result of a provider.CatalogLoader.LoadCatalogPage call.
type catalogBatchMsg struct {
	added        int
	providerName string
	gen          uint64
	err          error
}

func fetchCatalogBatchCmd(loader provider.CatalogLoader, offset, limit int, providerName string, gen uint64) tea.Cmd {
	return func() tea.Msg {
		added, err := loader.LoadCatalogPage(offset, limit)
		return catalogBatchMsg{added: added, providerName: providerName, gen: gen, err: err}
	}
}

// — provider search overlay + add-to-playlist messages —

type searchOverlayResultsMsg struct {
	tracks       []playlist.Track
	err          error
	providerName string
	query        string
	gen          uint64
}

// searchOverlayAlbumAction is what to do with an album's tracks once they arrive.
type searchOverlayAlbumAction int

const (
	searchOverlayAlbumPlay      searchOverlayAlbumAction = iota // start the album now
	searchOverlayAlbumAppend                                    // add to the end of the queue
	searchOverlayAlbumQueueNext                                 // play right after the current track
	searchOverlayAlbumReplace                                   // replace the queue with the album
)

type searchOverlayAlbumTracksMsg struct {
	parent *searchParent
	next   int
	tracks []playlist.Track
	album  playlist.Track
	action searchOverlayAlbumAction
	err    error
	gen    uint64
}

// fetchSearchOverlayAlbumTracksCmd expands an album placeholder from the search results
// into its tracks. Album entries carry no streamable path of their own, so this
// runs before the album can reach the player.
func fetchSearchOverlayAlbumTracksCmd(ctx context.Context, loader provider.AlbumTrackLoader, album playlist.Track, action searchOverlayAlbumAction, gen uint64) tea.Cmd {
	return func() tea.Msg {
		tracks, err := loadAlbumTracks(ctx, loader, album.AlbumID())
		return searchOverlayAlbumTracksMsg{tracks: tracks, album: album, action: action, err: err, gen: gen}
	}
}

type searchOverlayPlaylistsMsg struct {
	playlists    []playlist.PlaylistInfo
	err          error
	providerName string
	gen          uint64
}

type searchOverlayAddedMsg struct {
	name         string
	err          error
	providerName string
	gen          uint64
}

type searchOverlayCreatedMsg struct {
	id           string // the new playlist, also when only the add failed
	name         string
	err          error
	providerName string
	gen          uint64
}

func fetchSearchOverlayCmd(ctx context.Context, s provider.Searcher, providerName, query string, gen uint64) tea.Cmd {
	return func() tea.Msg {
		tracks, err := s.SearchTracks(ctx, query, 20)
		return searchOverlayResultsMsg{tracks: tracks, err: err, providerName: providerName, query: query, gen: gen}
	}
}

func fetchSearchOverlayPlaylistsCmd(ctx context.Context, prov playlist.Provider, gen uint64) tea.Cmd {
	return func() tea.Msg {
		playlists, err := loadPlaylists(ctx, prov)
		if err != nil && len(playlists) > 0 {
			// A partial list, such as playlists without saved albums, still
			// holds every target the picker needs.
			err = nil
		}
		if err == nil {
			playlists = playlistTargets(prov, playlists)
		}
		return searchOverlayPlaylistsMsg{playlists: playlists, err: err, providerName: prov.Name(), gen: gen}
	}
}

func addToSearchOverlayPlaylistCmd(ctx context.Context, w provider.PlaylistWriter, playlistID string, track playlist.Track, providerName, name string, gen uint64) tea.Cmd {
	return func() tea.Msg {
		err := w.AddTrackToPlaylist(ctx, playlistID, track)
		return searchOverlayAddedMsg{name: name, err: err, providerName: providerName, gen: gen}
	}
}

func createSearchOverlayPlaylistCmd(ctx context.Context, c provider.PlaylistCreator, w provider.PlaylistWriter, providerName, name string, track playlist.Track, gen uint64) tea.Cmd {
	return func() tea.Msg {
		id, err := c.CreatePlaylist(ctx, name)
		if err != nil {
			return searchOverlayCreatedMsg{name: name, err: err, providerName: providerName, gen: gen}
		}
		err = w.AddTrackToPlaylist(ctx, id, track)
		return searchOverlayCreatedMsg{id: id, name: name, err: err, providerName: providerName, gen: gen}
	}
}

// requestContext returns ctx, or the background context when ctx is nil.
func requestContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
