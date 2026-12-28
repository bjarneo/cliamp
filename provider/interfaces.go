package provider

import (
	"context"
	"time"

	"github.com/gopxl/beep/v2"

	"github.com/bjarneo/cliamp/playlist"
)

// Searcher is implemented by providers that support searching for tracks.
type Searcher interface {
	SearchTracks(ctx context.Context, query string, limit int) ([]playlist.Track, error)
}

// ShowBrowser is implemented by providers that support browsing podcast episodes by show.
type ShowBrowser interface {
	// ShowEpisodes returns one page and the next offset, or zero at the end.
	ShowEpisodes(ctx context.Context, show playlist.Track, offset int) ([]playlist.Track, int, error)
}

// Relater is implemented by providers that can suggest songs related to one of
// their own tracks, like Spotify's song radio.
type Relater interface {
	// CanRelate reports whether track is one this provider can find related
	// songs for. It must answer without network access.
	CanRelate(track playlist.Track) bool
	// RelatedTracks returns up to n songs related to seed, never seed itself,
	// and nothing when n is below 1 or CanRelate rejects seed. A lookup may
	// retry until ctx ends, so pass a deadline.
	RelatedTracks(ctx context.Context, seed playlist.Track, n int) ([]playlist.Track, error)
}

// ArtistBrowser is implemented by providers that support listing artists
// and their albums.
type ArtistBrowser interface {
	Artists() ([]ArtistInfo, error)
	ArtistAlbums(artistID string) ([]AlbumInfo, error)
}

// TrackArtistResolver lets the UI jump from a provider-originated track to
// that track's artist in the hierarchical browser. It should return false for
// tracks the provider does not recognize.
type TrackArtistResolver interface {
	ArtistForTrack(track playlist.Track) (ArtistInfo, bool)
}

// BrowseMode identifies a useful entry point into the hierarchical provider
// browser. Providers can expose these routes alongside their playlist pane
// through BrowseEntryProvider without representing them as playable lists.
type BrowseMode uint8

const (
	BrowseAlbums BrowseMode = iota + 1
	BrowseArtists
	BrowseArtistAlbums
	BrowseGenres
)

// BrowseEntry is a provider-pane shortcut into the hierarchical browser.
type BrowseEntry struct {
	ID      string
	Name    string
	Section string
	Mode    BrowseMode
	// AfterID places this entry group immediately after a provider list item.
	// AfterSection is used as a fallback when the item is absent.
	AfterID string
	// AfterSection places this entry group after the last provider list in the
	// named section. If that section is absent and Section == AfterSection, the
	// entry is omitted rather than creating a section with no provider content.
	// Other entries with a missing anchor remain at the top.
	AfterSection string
	// BeforeSection places this entry group before the first provider list in
	// the named section, so the group starts that section whatever comes
	// before it. It applies when AfterID and AfterSection find no anchor. If
	// that section is absent and Section == BeforeSection, the entry is
	// omitted, as for AfterSection.
	BeforeSection string
	// OpenInPlaylist makes the route's final track result replace the main
	// playlist and close the browser instead of opening its track screen.
	OpenInPlaylist bool
}

// BrowseEntryProvider is implemented by providers that want their principal
// hierarchical browse routes advertised in the provider playlist pane.
type BrowseEntryProvider interface {
	BrowseEntries() []BrowseEntry
}

// BrowseModeProvider limits the routes inferred from a provider's capabilities.
// For example, podcast categories use artist/album browsing but cannot sensibly
// load every track from every show in a category through BrowseArtists.
type BrowseModeProvider interface {
	BrowseModes() []BrowseMode
}

// DefaultBrowseModeProvider is implemented by providers that should open a
// hierarchical browse route immediately when selected instead of landing on
// their flat playlist pane.
type DefaultBrowseModeProvider interface {
	DefaultBrowseMode() BrowseMode
}

// GenreBrowser is implemented by providers that expose a category catalogue.
type GenreBrowser interface {
	Genres() ([]GenreInfo, error)
	GenreSortTypes() []SortType
	GenreTracks(genreID, sortType string) ([]playlist.Track, error)
}

// GenreBrowseRouter lets one provider-pane entry select a different category
// catalogue from the provider's default GenreBrowser. This is useful when a
// provider exposes more than one independent category axis, such as countries
// and tags for an internet-radio directory.
type GenreBrowseRouter interface {
	GenreBrowserFor(entryID string) GenreBrowser
}

// StationRefresher is implemented by providers that can re-resolve a live
// station's stream URL from its directory after the saved URL stops working.
type StationRefresher interface {
	// CanRefreshStation reports whether track carries the provider metadata
	// needed for a lookup. It must answer without network access.
	CanRefreshStation(track playlist.Track) bool
	// RefreshStation returns the track with its current stream URL, and true
	// only when the URL changed so a failed open can be retried once.
	// Lookup failures leave the saved station alone and return false.
	RefreshStation(track playlist.Track) (playlist.Track, bool)
}

// GenreFavoriteToggler is implemented by genre browsers that can persist
// favorite state in provider-specific configuration or on the remote service.
type GenreFavoriteToggler interface {
	ToggleGenreFavorite(genreID string) (favorite bool, err error)
}

// GenreSearcher extends GenreBrowser with provider-side catalogue search.
// It is useful when the browsable category list is only a curated subset of
// the provider's full tag or genre catalogue.
type GenreSearcher interface {
	GenreBrowser
	SearchGenres(ctx context.Context, query string, limit int) ([]GenreInfo, error)
}

// AlbumBrowser is implemented by providers that support paginated album
// listing with configurable sort order.
type AlbumBrowser interface {
	AlbumList(sortType string, offset, size int) ([]AlbumInfo, error)
	AlbumSortTypes() []SortType
	DefaultAlbumSort() string
}

// AlbumSortSaver is implemented by providers that persist album sort changes.
type AlbumSortSaver interface {
	SaveAlbumSort(sortType string) error
}

// AlbumTrackLoader is implemented by providers that can return the tracks
// of a specific album (as opposed to a playlist).
type AlbumTrackLoader interface {
	AlbumTracks(albumID string) ([]playlist.Track, error)
}

// PlaybackReporter is implemented by providers that accept now-playing and
// playback-completion reports for tracks they originated.
type PlaybackReporter interface {
	CanReportPlayback(track playlist.Track) bool
	// ReportNowPlaying and ReportScrobble return the failure so the caller can
	// record it; reporting is best-effort and never blocks playback.
	ReportNowPlaying(track playlist.Track, position time.Duration, canSeek bool) error
	// ReportScrobble gets the position elapsed where the track ended or the
	// listener left it, after half of the track played. A part that a seek
	// skipped did not play. For a provider that is also a TrackPosition, a
	// position past half of the track also counts.
	ReportScrobble(track playlist.Track, elapsed, duration time.Duration, canSeek bool) error
}

// ProgressReporter is implemented by providers that track listening position
// server-side and accept interim updates while a track plays, not only at its
// start and end.
type ProgressReporter interface {
	PlaybackReporter
	// ReportProgress sends an interim position update for a playing track. A
	// provider that is also a TrackPosition gets a last one when the listener
	// leaves the track and ReportScrobble does not run.
	ReportProgress(track playlist.Track, position time.Duration) error
}

// TrackPosition is implemented by providers that can report where a single
// track should resume from.
type TrackPosition interface {
	// CanTrackPosition reports whether track belongs to this provider.
	CanTrackPosition(track playlist.Track) bool
	// TrackPosition returns the saved position for track, or 0 to start over.
	TrackPosition(track playlist.Track) time.Duration
}

// SubscriptionInfo names one show a provider is subscribed to.
type SubscriptionInfo struct {
	// ID addresses the show in AlbumTracks and Tracks.
	ID string
	// Name is the show title.
	Name string
	// Author is the publisher, or empty when the provider has none.
	Author string
}

// SubscribedLabel starts the name of a subscribed show in the lists of a
// SubscriptionLister. A message about the show leaves it out.
const SubscribedLabel = "[subscribed] "

// SubscriptionLister is implemented by providers that keep a subscription list
// locally and can return it without a network call.
type SubscriptionLister interface {
	// Subscriptions returns the subscribed shows, in the provider's own order.
	Subscriptions() []SubscriptionInfo
}

// ShowLister is implemented by providers whose list rows are shows: the
// tracks AlbumTracks returns for such a row are episodes, dated by
// MetaPodcastPublished, so the newest of them is a meaningful thing to ask
// for. An album's first track is not, which is why AlbumTrackLoader alone
// does not qualify.
type ShowLister interface {
	AlbumTrackLoader
	// IsShowID reports whether id names a show in the provider's list, as
	// opposed to a section heading or a browse entry.
	IsShowID(id string) bool
}

// PlaybackState is a track's stored listening state.
type PlaybackState struct {
	// Played marks an episode listened to the end.
	Played bool
	// Position is where the listener stopped. It is zero for a played track.
	Position time.Duration
}

// PlaybackStateReporter is implemented by providers that keep listening state
// locally and can answer for it without I/O.
//
// The UI calls this while rendering every visible row, so an implementation
// must not reach the network or the disk. A provider whose state lives on a
// server implements TrackPosition instead.
//
// When it is also a PlaybackReporter, the UI calls its ReportScrobble each time
// the listener leaves a track, also before half of the track played.
type PlaybackStateReporter interface {
	// HasPlaybackState reports whether any state is stored at all, so the UI
	// can decide whether to reserve a marker column.
	HasPlaybackState() bool
	// PlaybackState returns the stored state for track. ok is false when the
	// track is not this provider's, or nothing is stored for it.
	PlaybackState(track playlist.Track) (state PlaybackState, ok bool)
}

// ResumeTarget is implemented by providers that track listening position
// server-side and can point the UI at where to continue.
type ResumeTarget interface {
	// ResumeTarget returns the index within tracks to continue from and the
	// offset into that track. It returns (0, 0) when there is no stored
	// position.
	ResumeTarget(playlistID string, tracks []playlist.Track) (index int, offset time.Duration)
}

// BrowseLabeler is implemented by providers whose catalog is not music, so the
// browse overlay can use the right vocabulary.
type BrowseLabeler interface {
	// BrowseLabels returns the singular nouns for the artist and album levels,
	// e.g. ("Author", "Book").
	BrowseLabels() (artist, album string)
}

// PlaylistWriter is implemented by providers that support adding tracks
// to existing playlists.
type PlaylistWriter interface {
	AddTrackToPlaylist(ctx context.Context, playlistID string, track playlist.Track) error
}

// PlaylistTargetFilter is implemented by PlaylistWriters whose playlist list
// includes entries that cannot take new tracks, such as saved albums or
// playlists that another user owns.
type PlaylistTargetFilter interface {
	CanAddToPlaylist(pl playlist.PlaylistInfo) bool
}

// PlaylistBatchWriter is implemented by providers that support adding multiple
// tracks to existing playlists in one operation.
type PlaylistBatchWriter interface {
	AddTracksToPlaylist(ctx context.Context, playlistID string, tracks []playlist.Track) (added, skipped int, err error)
}

// PlaylistPrepender is implemented by providers that can insert tracks at the
// front of a saved playlist.
type PlaylistPrepender interface {
	// PrependTracksToPlaylist puts tracks at the start of the playlist, in the
	// order given. A track already listed in the playlist moves to the front
	// rather than being duplicated, and is counted in moved. A track that the
	// playlist only holds through a directory source cannot be reordered, so
	// it is counted in skipped and left alone.
	PrependTracksToPlaylist(ctx context.Context, playlistID string, tracks []playlist.Track) (added, moved, skipped int, err error)
}

// PlaylistSaver is implemented by providers that can overwrite a playlist's
// complete ordered track list.
type PlaylistSaver interface {
	SavePlaylist(name string, tracks []playlist.Track) error
}

// PlaylistCreator is implemented by providers that support creating new
// playlists.
type PlaylistCreator interface {
	CreatePlaylist(ctx context.Context, name string) (string, error)
}

// PlaylistDeleter is implemented by providers that support removing
// playlists and individual tracks.
type PlaylistDeleter interface {
	DeletePlaylist(name string) error
	RemoveTrack(name string, index int) error
}

// PlaylistRenamer is implemented by providers that support renaming playlists.
type PlaylistRenamer interface {
	RenamePlaylist(oldName, newName string) error
}

// PlaylistDocumenter is implemented by providers that can hand back a
// playlist's raw TOML document and restore it verbatim. Callers use this to
// snapshot a playlist before a destructive operation so sections the plain
// track list cannot represent (e.g. [[dir]] directory sources) survive an
// undo.
type PlaylistDocumenter interface {
	PlaylistDocument(name string) ([]byte, error)
	RestorePlaylistDocument(name string, data []byte) error
}

// PlaylistDirSourceManager is implemented by providers whose playlists can
// reference directory sources that are re-scanned on each load. The local
// TOML provider implements this for its [[dir]] sections; other providers
// leave it unimplemented and the UI hides directory-source controls.
type PlaylistDirSourceManager interface {
	DirSources(name string) ([]playlist.DirSource, error)
	AddDirSource(name, dir string) (bool, error)
	// RemoveDirSource returns the undo of the removal, which takes the current
	// name of the playlist. It is nil when the playlist had no such source.
	RemoveDirSource(name, dir string) (undo func(string) error, err error)
	SetDirRecursive(name, dir string, recursive bool) error
}

// CustomStreamer is implemented by providers that need a custom audio
// decode path for non-standard URI schemes (e.g. spotify:track:xxx).
type CustomStreamer interface {
	// URISchemes returns the URI prefixes this provider handles.
	URISchemes() []string
	// NewStreamer creates a decoder for the given URI.
	NewStreamer(uri string) (beep.StreamSeekCloser, beep.Format, time.Duration, error)
}

// PlaybackFormatReporter reports the source format of the active stream without I/O.
// An empty codec means that the provider cannot confirm the format for this URI.
type PlaybackFormatReporter interface {
	PlaybackFormat(uri string) (codec string, sampleRate int)
}

// ArtworkProvider is implemented by providers whose album art is not known
// when the track list is built, for example when the cover lives inside the
// audio file and must be read while it downloads. The UI asks for it when it
// publishes the current track, so the art resolves on demand instead of
// blocking the list.
type ArtworkProvider interface {
	// ArtworkFor returns a URL for track's cover. It returns false when the
	// cover is not available and for a track of another provider.
	ArtworkFor(track playlist.Track) (url string, ok bool)
}

// TrackFavoriter is implemented by providers that keep a favorite state for
// tracks on their own service, such as liked or starred songs. The local
// favorites store stays the source of truth. The UI copies each change to the
// provider that owns the track.
type TrackFavoriter interface {
	// CanFavoriteTrack reports whether track belongs to this provider. It must
	// not do I/O because the UI calls it on the Update goroutine.
	CanFavoriteTrack(track playlist.Track) bool
	// SetTrackFavorite sets or clears the favorite state of track on the
	// provider's service.
	SetTrackFavorite(ctx context.Context, track playlist.Track, favorite bool) error
}

// TrackRater is implemented by providers that store a numeric rating for
// tracks on their own service. A rating of 0 removes the rating.
type TrackRater interface {
	// CanRateTrack reports whether track belongs to this provider. It must not
	// do I/O because callers may invoke it on the Update goroutine.
	CanRateTrack(track playlist.Track) bool
	// SetTrackRating sets track's rating on the provider's service. rating must
	// be between 0 and 5; 0 removes the rating.
	SetTrackRating(ctx context.Context, track playlist.Track, rating int) error
}

// FavoriteToggler is implemented by providers that support marking items
// as favorites (e.g. radio station favorites).
type FavoriteToggler interface {
	ToggleFavorite(id string) (added bool, name string, err error)
}

// FavoriteRestorer is implemented by providers whose favorites have an order,
// so a second ToggleFavorite does not undo a removal.
type FavoriteRestorer interface {
	// RestoreFavorite returns a function that undoes the removal of the
	// favorite id. Call it before ToggleFavorite. The function puts the item
	// back in its place. It is nil when id is not a favorite.
	RestoreFavorite(id string) (restore func() error)
}

// CatalogLoader is implemented by providers that support lazy-loading
// catalog pages from an external source (e.g. Radio Browser API).
type CatalogLoader interface {
	// LoadCatalogPage fetches the next page of catalog entries starting at
	// offset. Returns the number of items added and any error.
	LoadCatalogPage(offset, limit int) (added int, err error)
}

// CatalogSearcher is implemented by providers that support server-side
// catalog search (e.g. radio station search via an API).
type CatalogSearcher interface {
	// SearchCatalog performs a server-side search. Results are reflected
	// in the next Playlists() call.
	SearchCatalog(query string) (int, error)
	ClearSearch()
	IsSearching() bool
}

// LocationConsenter is implemented by providers that can make use of the
// listener's approximate location. Working out where someone is counts as
// using their location whether or not a network lookup is involved, so a
// provider must not do it until the listener has said yes.
type LocationConsenter interface {
	// NeedsLocationConsent reports whether the listener has yet to answer.
	// It is false once they have answered either way, and false when the
	// answer is already recorded in configuration.
	NeedsLocationConsent() bool
	// LocationConsentID is the provider-list row that raises the question, or
	// "" when the provider is offering no such row. Selecting that row must
	// ask rather than load anything.
	LocationConsentID() string
	// LocationPrompt returns the question to put to the listener. It should
	// say what the provider would do with the answer and where the location
	// would come from.
	LocationPrompt() string
	// SetLocationConsent records the answer and persists it, so the listener
	// is asked once rather than every launch. On true the provider may work
	// out and use the location, and returns what it found ("" when it could
	// not tell). On false it must not.
	SetLocationConsent(allowed bool) (place string, err error)
}

// SectionedList is implemented by providers whose playlist list has
// logical sections (e.g. local stations, favorites, catalog).
type SectionedList interface {
	// IDPrefix returns the section prefix for a playlist ID (e.g. "f", "c", "s").
	IDPrefix(id string) string
	// IsFavoritableID reports whether the given ID can be favorited.
	IsFavoritableID(id string) bool
}

// SectionTitler is implemented by SectionedList providers whose section
// headings change at runtime, such as a radio catalog narrowed to one country.
// Returning "" leaves the heading to the UI's built-in name for that prefix.
type SectionTitler interface {
	SectionTitle(prefix string) string
}

// GenreLabeler is implemented by GenreBrowser providers whose categories are
// not genres, so the browse overlay can name them correctly (for example
// "Countries" for a radio directory).
type GenreLabeler interface {
	// GenreLabel returns the plural noun for the category level, e.g. "Countries".
	GenreLabel() string
}

// Closer is implemented by providers that hold resources (sessions,
// connections) that should be released on shutdown.
type Closer interface {
	Close()
}

// TrackWindow returns one window of a playlist without loading the rest.
// more is true when entries remain after this window.
type TrackWindow interface {
	TracksWindow(ctx context.Context, playlistID string, offset, limit int) (tracks []playlist.Track, more bool, err error)
}

// TrackPager is implemented by providers that can return a playlist's tracks
// one page at a time so the UI can populate the queue progressively. Pages are
// requested sequentially: the caller feeds each returned next back in until it
// is 0. Unlike the Tracks path, paged results are not run through PLS/M3U
// wrapper resolution and skip the ResumeTarget probe, so only implement this
// for providers returning direct, already-resolved track URIs.
type TrackPager interface {
	TracksPage(playlistID string, offset int) (tracks []playlist.Track, next int, err error)
}

// QueueContinuer is implemented by providers whose lists never end, such as
// radio stations, and that load them in batches. When a track that ends a
// batch starts as the last track of the queue, the UI asks for the next batch
// and appends it.
//
// A provider marks the track that ends a batch with the ProviderMeta key
// playlist.MetaQueueContinue. The mark is valid only while cliamp runs and
// is not saved, so a favorite, a history entry or a saved playlist holds the
// track and does not continue the list.
type QueueContinuer interface {
	// CanContinueAfter reports whether track ends a batch that has a next
	// one. It must not do I/O because the UI calls it on the Update goroutine.
	CanContinueAfter(track playlist.Track) bool
	// ContinueAfter returns the batch after track. It returns no tracks when
	// the list has ended. The UI calls it in a tea.Cmd.
	ContinueAfter(ctx context.Context, track playlist.Track) ([]playlist.Track, error)
}

// CodeAuthenticator is implemented by providers whose sign-in asks for a
// one-time code instead of a browser flow. The provider pane collects the
// code the Prompt describes and hands it to Authenticate, so the terminal is
// never taken over mid-session.
type CodeAuthenticator interface {
	// Prompt returns the copy shown above the code input.
	Prompt() string
	// Authenticate completes the sign-in with the code the user typed.
	Authenticate(code string) error
}

// ChatFilter is implemented by a provider whose list can be narrowed to a set
// of sources, such as the chats of an account. Dialogs returns every source,
// Chats the current filter, and SetChats persists and applies a new one. An
// empty filter lists everything. Each call can wait for the provider, so the UI
// makes it off the event loop.
type ChatFilter interface {
	Dialogs() ([]playlist.PlaylistInfo, error)
	Chats() ([]string, error)
	SetChats(chats []string) error
}

// LocalPlaylistProjector is implemented by providers whose Playlists() call
// projects in-memory state synchronously and should run on the UI loop rather
// than asynchronously off-thread.
type LocalPlaylistProjector interface {
	ProjectPlaylistsLocally()
}

// ListenerCounter is implemented by providers that expose live audience counts
// keyed by playlist ID (for example cliamp radio channels).
type ListenerCounter interface {
	ListenerCounts(ctx context.Context) (map[string]int, error)
}

// ImmediateListOpener is implemented by providers whose lists should switch
// focus to the playlist view immediately while tracks load.
type ImmediateListOpener interface {
	OpenListImmediately() bool
}

// StationFavoriteStore manages local favorite state for directory radio
// stations identified by track metadata.
type StationFavoriteStore interface {
	// IsStationTrack reports whether track carries directory station identity.
	IsStationTrack(track playlist.Track) bool
	// ContainsTrack reports whether track's station is currently favorited.
	// Called on the render path; must not perform I/O.
	ContainsTrack(track playlist.Track) bool
	// ToggleTrack toggles the favorite status of track's station and returns
	// the new state along with the station's display name.
	ToggleTrack(track playlist.Track) (added bool, name string, err error)
	// Revision changes whenever the stored station favorites change.
	Revision() uint64
}
