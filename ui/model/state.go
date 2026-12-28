// state.go defines sub-structs that group related fields in the Model,
// making the overall model scannable and maintainable.

package model

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/lyrics"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// cancelSlot holds one active cancel function behind a pointer.
// Value copies of Model share the slot and cancel the same request.
type cancelSlot struct {
	mu     sync.Mutex
	cancel context.CancelFunc
}

func (s *cancelSlot) replace(cancel context.CancelFunc) {
	if s == nil {
		return
	}
	s.mu.Lock()
	prev := s.cancel
	s.cancel = cancel
	s.mu.Unlock()
	if prev != nil {
		prev()
	}
}

func (s *cancelSlot) cancelActive() {
	s.replace(nil)
}

// newContext returns the context of a new request. It ends the request before
// it.
func (s *cancelSlot) newContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	s.replace(cancel)
	return ctx
}

// searchState holds state for the playlist search overlay.
type searchState struct {
	active   bool
	query    string
	results  []int  // indices into playlist tracks
	revision uint64 // the playlist revision of results
	cursor   int
	scroll   int
}

// playlistUndo is the Ctrl+Z undo of the last queue edit. snapshot holds the
// queue before the edit, and removed the index of the row that the edit took
// out. current is true when that was the current row. The other values hold
// the state right after the edit. When listRevision or loaded changes, the
// undo is stale and refused. When only revision changes, playback moved on,
// and the undo keeps the current track. restore checks the saved file too.
// replaced is set when another list replaced the queue.
type playlistUndo struct {
	active       bool
	snapshot     playlist.Snapshot
	removed      int
	current      bool
	queue        playlist.Snapshot
	revision     uint64
	listRevision uint64
	loaded       string
	restore      func(string) error
	replaced     *replacedQueue
	favorite     *favoriteUndo // Model.favoriteUndo at the edit. A newer one goes first.
}

// favoriteUndo is the Ctrl+Z undo of a favorite that f removed from the list of
// its source.
type favoriteUndo struct {
	prov     playlist.Provider
	id       string
	name     string
	restore  func() error
	previous *favoriteUndo // the removal before this one
}

// replacedQueue holds what belongs to a replaced queue besides its tracks.
type replacedQueue struct {
	cursor   int
	origin   queueOrigin
	detached bool // playbackDetached
	loading  bool // the rest of its list did not arrive
}

// netSearchScreenType identifies which screen of the net search overlay is active.
type netSearchScreenType int

const (
	netSearchInput   netSearchScreenType = iota // typing search query
	netSearchResults                            // browsing search results
)

// netSearchState holds state for the internet search overlay.
type netSearchState struct {
	active  bool
	screen  netSearchScreenType
	query   string
	from    string // provider without a Ctrl+F search that fell back here
	loading bool
	results []playlist.Track
	cursor  int
	scroll  int
	err     string
	request string
}

// provSearchState holds state for filtering the provider playlist list.
type provSearchState struct {
	active  bool
	loading bool // catalog search in flight, before IsSearching reports results
	query   string
	results []int // indices into provPane.lists
	cursor  int
	scroll  int
}

// seekState holds debounce state for yt-dlp seek-by-restart.
type seekState struct {
	ipcJobs      []ipcJob      // jobs of the IPC seeks that wait for the seek in flight
	revision     uint64        // Each successful seek updates the IPC playback clock.
	active       bool          // true from first keypress until seek completes
	inFlight     bool          // a decoder-restarting seek command is running
	gen          uint64        // bumped per track; completions from older tracks are ignored
	reconnectGen uint64        // bumped per yt-dlp unpause reconnect or seek override
	pending      bool          // targetPos still needs a commit once inFlight clears
	unpause      bool          // the pause ends when the reconnect or the seek lands
	targetPos    time.Duration // absolute target position
	timer        int           // tick countdown for debounce (0 = idle)
	grace        int           // ticks to suppress reconnect after seek completes
	rewind       bool          // a rewind with previous waits to land and start a replay
	rewindAt     time.Duration // position of the play that a landed rewind reports
	rewindDur    time.Duration // duration of the play that a landed rewind reports
	timerFor     time.Duration
	graceFor     time.Duration
}

// providerPane holds the playlist list of the active provider on the left
// of the main screen.
type providerPane struct {
	places         map[string]string
	returnID       string
	lists          []playlist.PlaylistInfo
	listErr        error
	hasSections    bool
	sectionsCached bool
	sectionsLen    int
	sectionsFirst  *playlist.PlaylistInfo
	cursor         int
	scroll         int
	loading        bool
	opening        string // ID of the list whose tracks load
	signIn         bool   // true when provider needs interactive sign-in
	askLoc         bool   // true while the location question is on screen
	authURL        string // OAuth URL to display while interactive auth is in flight

	// Chat picker: the pane swaps its rows for every dialog of the provider
	// and marks the current filter.
	picking  bool
	pickLoad bool
	picked   map[string]bool
	pickPrev []playlist.PlaylistInfo
	pickCur  int
	pickScr  int
}

func (p *providerPane) setLists(lists []playlist.PlaylistInfo) {
	p.listErr = nil
	p.lists = lists
	p.hasSections = slices.ContainsFunc(lists, func(item playlist.PlaylistInfo) bool {
		return item.Section != ""
	})
	p.sectionsCached = true
	p.sectionsLen = len(lists)
	if len(lists) > 0 {
		p.sectionsFirst = &lists[0]
	} else {
		p.sectionsFirst = nil
	}
}

func (p providerPane) listHasSections() bool {
	if len(p.lists) == 0 {
		return false
	}
	if p.sectionsCached && p.sectionsLen == len(p.lists) && p.sectionsFirst == &p.lists[0] {
		return p.hasSections
	}
	return slices.ContainsFunc(p.lists, func(item playlist.PlaylistInfo) bool {
		return item.Section != ""
	})
}

// jumpState holds the jump-to-time input.
type jumpState struct {
	active bool
	input  string
	err    string
}

// urlInputState holds the input that loads a playlist or stream URL at
// runtime.
type urlInputState struct {
	active bool
	input  string
	err    string
}

// authCodeState collects the one-time code a provider asked for through
// provider.CodeAuthenticator, so the sign-in runs from the pane and never
// takes the terminal.
type authCodeState struct {
	active bool
	input  string
	err    string
	name   string // display name of the provider asking
	hint   string // the provider's Prompt()
}

// infoOverlay holds state for the track info overlay.
type infoOverlay struct {
	visible bool
	scroll  int
}

// themePickerState holds state for the theme picker overlay. The raw rows
// are [Default, themes...].
type themePickerState struct {
	filterList
	visible   bool
	savedName string // theme name before opening picker, for cancel/restore after reload
}

// visPickerState holds state for the visualizer picker overlay. The raw rows
// are the modes.
type visPickerState struct {
	filterList
	visible   bool
	savedMode int      // vis.Mode before opening, for cancel/restore
	modes     []string // mode names captured at open (stable while open)
}

// lyricsState holds state for the lyrics display overlay.
type lyricsState struct {
	visible bool
	lines   []lyrics.Line
	loading bool
	err     error
	query   string // "artist\ntitle" of the last fetch
	scroll  int
	offset  time.Duration // synced-lyrics timestamp adjustment (persisted as lyrics_offset_ms)
}

// keymapOverlay holds state for the keybindings overlay. The raw rows are the
// entries.
type keymapOverlay struct {
	returnFullVis bool
	filterList
	visible bool
	entries []keymapEntry // core keys + plugin keys, rebuilt on openKeymap
}

// queueOverlay holds state for the queue manager overlay.
type queueOverlay struct {
	visible bool
	cursor  int
	scroll  int
	// confirmClear arms the second c press that clears a non-trivial queue.
	confirmClear bool
}

// subsOverlay holds state for the subscribed-shows overlay. Subscriptions come
// from the provider's local store, so the list itself needs no network call;
// only the episode fetches triggered from it do.
type subsOverlay struct {
	visible bool
	cursor  int
	scroll  int
	shows   []provider.SubscriptionInfo
	// loader fetches episodes for shows in the list. It is the provider the
	// list came from, not the active one, which may be a different service.
	loader    provider.AlbumTrackLoader
	filtering bool
	filter    string
	filtered  []int // indices into shows; nil when filter is empty
	loading   bool
	status    string
	err       string
}

// plManagerState holds state for the playlist manager overlay.
type plManagerState struct {
	refreshCounts    bool
	countGen         uint64
	loadGen          uint64
	loading          string
	loadAppend       bool // the tracks of loading go to the queue
	reload           bool // the open tracks are older than their playlist
	reloading        bool // a command reads the open tracks again
	undone           bool // the reload shows an undo
	reloadGen        uint64
	visible          bool
	screen           plMgrScreenType
	cursor           int // view-index: offset into filtered when filter != "", else direct index
	scroll           int
	playlists        []playlist.PlaylistInfo
	selPlaylist      string               // playlist name open in screen 1
	tracks           []playlist.Track     // tracks in the selected playlist
	missingLocal     []bool               // cached missing-file state, indexed with tracks
	dirs             []playlist.DirSource // [[dir]] sources for the selected playlist (screen 2)
	newName          string
	confirmDel       bool
	renameOldName    string
	renameName       string
	inputErr         string
	marked           map[int]bool // real track indices marked on the tracks screen
	sortMode         int
	showAlbumHeaders bool
	undo             *plManagerUndo

	// Filter (`/`) state. Reset on screen change. `filtered` indexes into
	// `playlists` (list screen) or `tracks` (tracks screen).
	filtering   bool
	filter      string
	filtered    []int
	savedCursor int // cursor before `/` was pressed, restored on Esc
	savedScroll int
}

type plManagerUndoKind int

const (
	plUndoNone plManagerUndoKind = iota
	plUndoTracks
	plUndoPlaylist
	plUndoFavorite // tracks holds the track that f removed from Favorites
)

type plManagerUndo struct {
	restore      func(string) error
	kind         plManagerUndoKind
	name         string
	tracks       []playlist.Track
	missingLocal []bool
	doc          []byte         // raw TOML snapshot; when set, undo restores it verbatim
	sorted       bool           // the undo of one or more sorts in a row
	sortMode     int            // the sortMode before the edit
	previous     *plManagerUndo // the undo that follows this one
}

type playlistPickerScreen int

const (
	plPickerChoose playlistPickerScreen = iota
	plPickerNewName
)

// playlistPickerState holds the reusable local "write to playlist" picker.
type playlistPickerState struct {
	filterList
	visible   bool
	screen    playlistPickerScreen
	playlists []playlist.PlaylistInfo
	tracks    []playlist.Track
	title     string
	newName   string
	inputErr  string
}

// fileBrowserState holds state for the file browser overlay. The raw rows
// are the entries.
type fileBrowserState struct {
	filterList
	visible        bool
	dir            string
	loading        string // the folder that a command reads now, or ""
	entries        []fbEntry
	selected       map[string]bool // paths of the marked rows in every folder
	otherMarks     []fbEntry       // marked rows of the folders that are not open
	err            string
	targetPlaylist string
	confirmReplace bool
}

type navPlace struct {
	cursor, scroll int
	query          string
}

// navBrowserState holds state for the provider browser overlay.
type navBrowserState struct {
	parents          [2]navPlace
	menuPlace        navPlace
	prov             playlist.Provider
	genreBrowser     provider.GenreBrowser
	visible          bool
	mode             navBrowseModeType
	screen           navBrowseScreenType
	cursor           int
	scroll           int
	artists          []provider.ArtistInfo
	albums           []provider.AlbumInfo
	tracks           []playlist.Track
	genres           []provider.GenreInfo
	genreSorts       []provider.SortType
	selArtist        provider.ArtistInfo
	selAlbum         provider.AlbumInfo
	selGenre         provider.GenreInfo
	selGenreSort     provider.SortType
	genreQuery       string
	sortType         string
	albumLoading     bool
	albumDone        bool
	loading          bool
	searching        bool
	search           string
	searchIdx        []int
	confirmReplace   bool
	directTrackJump  bool
	fromProvList     bool // no mode menu came first, so back at the root closes the browser
	openInPlaylist   bool
	showAlbumHeaders bool
}

// requestState tracks the latest request in each independently asynchronous UI
// domain. Completion messages must match their generation before they can
// change the current screen.
type requestState struct {
	provider              uint64
	tracks                uint64 // the list that the source pane opens
	pages                 uint64 // the later pages of the list in the queue
	nav                   uint64
	lyrics                uint64
	ytdlArtist            uint64
	netSearch             uint64
	searchOverlay         uint64
	searchOverlayAlbum    uint64
	searchOverlayLists    uint64
	searchOverlayMutation uint64
	auth                  uint64
	catalog               uint64
	radioListeners        uint64
	stream                uint64
	preload               uint64
	queue                 uint64
	devices               uint64
	pick                  uint64
	folder                uint64
}

func nextRequest(gen *uint64) uint64 {
	*gen = *gen + 1
	return *gen
}

// searchOverlayScreenType identifies which screen of the provider search overlay is active.
type searchOverlayScreenType int

const (
	searchOverlayInput    searchOverlayScreenType = iota // typing search query
	searchOverlayResults                                 // browsing search results
	searchOverlayPlaylist                                // picking a playlist to add to
	searchOverlayNewName                                 // typing new playlist name
)

// searchParent restores the original search when leaving a show.
type searchParent struct {
	nextOffset     int
	pageErr        string
	cancelPage     func()
	results        []playlist.Track
	cursor, scroll int
}

// searchOverlayState holds state for the provider search + add-to-playlist overlay.
type searchOverlayState struct {
	prov    playlist.Provider // the provider being searched (may differ from active provider)
	parent  *searchParent
	screen  searchOverlayScreenType
	query   string
	request string
	results []playlist.Track
	cursor  int
	scroll  int
	loading bool
	visible bool
	// albumLoading is separate from loading so the results screen can say an
	// album is being expanded without claiming so during the playlist fetch.
	albumLoading bool
	// confirmReplace holds the "Replace playlist?" prompt that R opens
	// when the queue is non-empty.
	confirmReplace bool
	playlists      []playlist.PlaylistInfo // playlists of the searched provider for the picker
	selTrack       *playlist.Track         // track selected to add
	newName        string                  // new playlist name input
	err            string
	cancel         func()
}

// catalogBatchState holds state for lazy-loading catalog entries from a provider.CatalogLoader.
type catalogBatchState struct {
	offset  int  // next offset to fetch
	loading bool // true while a fetch is in flight
	done    bool // true when all stations have been loaded
}

// ytdlBatchState holds state for incremental yt-dlp playlist loading.
type ytdlBatchState struct {
	url     string
	gen     uint64
	offset  int
	done    bool
	loading bool
}

// ytdlLiveDrainRestarts bounds the backed-off restarts (1s, 2s, 4s) of a
// drained yt-dlp live stream before playback advances.
const ytdlLiveDrainRestarts = 3
const streamRestarts = 5

// streamRecovery is the audio that a restarted stream plays past the point of
// its last failure before its restarts count from 1 again. A start alone does
// not count, because a server can accept each start and send no audio.
const streamRecovery = 10 * time.Second

// reconnectState holds state for stream auto-reconnect with exponential backoff.
type reconnectState struct {
	attempts int
	at       time.Time
	position int
	// failedAt is the engine position of the last failure, or the stored position
	// where the stream started. It is 0 for a live stream, whose clock starts
	// again with each connection.
	failedAt time.Duration
	// live marks a stream with no end. Its last failed restart stops playback
	// instead of moving the queue on.
	live bool
	// ytdlLiveDrain marks restarts scheduled because a yt-dlp live stream
	// drained. Once ytdlLiveDrainRestarts of them have failed the stream is
	// taken to be over or unreachable, and playback advances instead of
	// stopping on it.
	ytdlLiveDrain bool
	// notice is the "reconnecting in" error shown while a restart waits.
	notice error
}

// limit returns how many restarts the stream gets.
func (r reconnectState) limit() int {
	if r.ytdlLiveDrain {
		return ytdlLiveDrainRestarts
	}
	return streamRestarts
}

// failedRun follows the tracks that the queue moved past since a track last
// played.
type failedRun struct {
	// auto is set when the queue moved on by itself. A track that does not
	// start is then skipped. A track that the user starts stops with its error.
	auto bool
	// count is the number of rows that failed. It ends the run when nothing
	// in the queue plays.
	count int
	// err is the error of the first track that failed, and before is the queue
	// at that point. An outage then leaves the queue where it was.
	err    error
	before *playlist.Snapshot
	// revision is the queue revision after the last skip. Another one means
	// that the queue was edited, so before no longer applies.
	revision uint64
}

// devicePickerState holds state for the audio device picker overlay.
type devicePickerState struct {
	visible bool
	devices []player.AudioDevice
	cursor  int
	scroll  int
	loading bool
}

type saveState struct {
	pendingDownloads int
}

func (s saveState) activityText() string {
	switch s.pendingDownloads {
	case 0:
		return ""
	case 1:
		return "Downloading..."
	default:
		return fmt.Sprintf("Downloading... (%d)", s.pendingDownloads)
	}
}

func (s *saveState) startDownload() {
	s.pendingDownloads++
}

func (s *saveState) finishDownload() {
	if s.pendingDownloads > 0 {
		s.pendingDownloads--
	}
}

// feedbackKind determines feedback styling and lifecycle.
type feedbackKind int

const (
	feedbackActivity feedbackKind = iota
	feedbackSuccess
	feedbackWarning
	feedbackError
)

// statusTTL is how long a status line stays visible.
type statusTTL time.Duration

func (t statusTTL) expiresAt(now time.Time) time.Time {
	return now.Add(time.Duration(t))
}

// statusMsg holds structured feedback shown at the bottom of the UI. A zero
// expiry is durable and remains until a later message replaces it or Clear is
// called. Inline form errors use their own state so they remain beside retry.
type statusMsg struct {
	kind      feedbackKind
	text      string
	expiresAt time.Time // zero = no active message
}

// clean returns the message without escape sequences and control characters. The
// field marks in it come from bidi.Sprintf, because every way to set the message
// removes the ones in its text.
func (s statusMsg) clean() string {
	var out strings.Builder
	rest := s.text
	for {
		i := strings.IndexFunc(rest, bidi.IsMark)
		if i < 0 {
			return out.String() + terminalText(rest)
		}
		_, size := utf8.DecodeRuneInString(rest[i:])
		out.WriteString(terminalText(rest[:i]) + rest[i:i+size])
		rest = rest[i+size:]
	}
}

func (s statusMsg) Expired(now time.Time) bool {
	return !s.expiresAt.IsZero() && !now.Before(s.expiresAt)
}

func (s *statusMsg) Show(text string, ttl statusTTL) {
	s.Success(text, ttl)
}

func (s *statusMsg) Showf(ttl statusTTL, format string, args ...any) {
	s.show(feedbackSuccess, bidi.Sprintf(format, args...), ttl)
}

func (s *statusMsg) Activityf(ttl statusTTL, format string, args ...any) {
	s.show(feedbackActivity, bidi.Sprintf(format, args...), ttl)
}

func (s *statusMsg) Successf(ttl statusTTL, format string, args ...any) {
	s.show(feedbackSuccess, bidi.Sprintf(format, args...), ttl)
}

func (s *statusMsg) Warningf(ttl statusTTL, format string, args ...any) {
	s.show(feedbackWarning, bidi.Sprintf(format, args...), ttl)
}

func (s *statusMsg) Errorf(ttl statusTTL, format string, args ...any) {
	s.show(feedbackError, bidi.Sprintf(format, args...), ttl)
}

func (s *statusMsg) Activity(text string, ttl statusTTL) {
	s.show(feedbackActivity, bidi.Strip(text), ttl)
}

func (s *statusMsg) Success(text string, ttl statusTTL) {
	s.show(feedbackSuccess, bidi.Strip(text), ttl)
}

func (s *statusMsg) Warning(text string, ttl statusTTL) {
	s.show(feedbackWarning, bidi.Strip(text), ttl)
}

func (s *statusMsg) Error(text string, ttl statusTTL) {
	s.show(feedbackError, bidi.Strip(text), ttl)
}

func (s *statusMsg) show(kind feedbackKind, text string, ttl statusTTL) {
	s.ShowAtKind(time.Now(), kind, text, ttl)
}

func (s *statusMsg) ShowAt(now time.Time, text string, ttl statusTTL) {
	s.ShowAtKind(now, feedbackSuccess, bidi.Strip(text), ttl)
}

func (s *statusMsg) ShowAtKind(now time.Time, kind feedbackKind, text string, ttl statusTTL) {
	s.kind = kind
	s.text = text
	if ttl > 0 {
		s.expiresAt = ttl.expiresAt(now)
	} else {
		s.expiresAt = time.Time{}
	}
}

func (s *statusMsg) Clear() {
	*s = statusMsg{}
}

// undoKeyHint offers the undo key in the status line after an edit.
const undoKeyHint = "Ctrl+Z to undo."

// dropUndoHint removes the undo hint and keeps the rest of the text.
func (s *statusMsg) dropUndoHint() {
	s.text = strings.TrimSpace(strings.Replace(s.text, undoKeyHint, "", 1))
}

// logLine is a timestamped log message shown in the footer.
type logLine struct {
	text      string
	expiresAt time.Time
}

const logLineTTL = 6 * time.Second

// tickLogLines drains the applog buffer and expires old entries.
func (m *Model) tickLogLines(now time.Time) {
	for _, e := range applog.Drain() {
		text := strings.TrimRight(e.Text, "\n")
		m.logLines = append(m.logLines, logLine{
			text:      text,
			expiresAt: e.At.Add(logLineTTL),
		})
	}
	// Expire old entries.
	n := 0
	for _, l := range m.logLines {
		if now.Before(l.expiresAt) {
			m.logLines[n] = l
			n++
		}
	}
	m.logLines = m.logLines[:n]
}

// networkStats tracks network throughput for the stream status bar.
type networkStats struct {
	speed     float64 // bytes per second (smoothed)
	lastBytes int64
	sampleFor time.Duration
}

type terminalTitleState struct {
	introActive bool
	introOffset int
	introTick   int
}

// exitResumeState holds the playback position and context captured at exit.
type exitResumeState struct {
	path         string
	secs         int
	context      []playlist.Track
	contextIndex int
}
