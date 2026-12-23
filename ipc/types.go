package ipc

// This file holds the data shapes of the protocol. The Model fills them and
// the clients read them.

// Track describes one track. Index is the position of the track in the list
// that it came from. Index is 0 for a track that a client sends. PlayNext is
// the position of the track in the play-next order, from 1. It is 0 when the
// track is not in that order. DiscNumber is set from the second disc of an
// album on.
type Track struct {
	Path         string            `json:"path"`
	Title        string            `json:"title,omitempty"`
	Artist       string            `json:"artist,omitempty"`
	Album        string            `json:"album,omitempty"`
	Genre        string            `json:"genre,omitempty"`
	Year         int               `json:"year,omitempty"`
	TrackNumber  int               `json:"track_number,omitempty"`
	DiscNumber   int               `json:"disc_number,omitempty"`
	Duration     int               `json:"duration,omitempty"`
	AlbumArtURL  string            `json:"album_art_url,omitempty"`
	Index        int               `json:"index"`
	PlayNext     int               `json:"play_next,omitempty"`
	Stream       bool              `json:"stream,omitempty"`
	Live         bool              `json:"live,omitempty"`
	Feed         bool              `json:"feed,omitempty"`
	Favorite     bool              `json:"favorite,omitempty"`
	Restricted   bool              `json:"restricted,omitempty"`
	Unplayable   bool              `json:"unplayable,omitempty"`
	DirSourced   bool              `json:"dir_sourced,omitempty"`
	StreamTitle  string            `json:"stream_title,omitempty"`
	Station      string            `json:"station,omitempty"`
	ProviderMeta map[string]string `json:"provider_meta,omitempty"`
}

// State is the runtime state. state.get returns it, each runtime event
// carries it, and each method that changes the runtime returns it in the
// state field of its result. Revision increases each time the server
// publishes a changed state.
type State struct {
	Revision uint64        `json:"revision"`
	Player   PlayerState   `json:"player"`
	Track    *Track        `json:"track"`
	Queue    QueueState    `json:"queue"`
	Settings SettingsState `json:"settings"`
	// Screen is the screen or overlay that owns the keyboard. Headless mode
	// has no screen and leaves it out.
	Screen *Screen `json:"screen,omitempty"`
}

// Screen names the screen or overlay that owns the keyboard. ID is stable
// and meant for programs, for example "playlist" or "file_browser". Label is
// the text that the interface shows, for example "Playlist" or "Files".
type Screen struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// KeymapRow is one command of the keymap. Keys holds the key names that a
// client can send, such as "space" or "ctrl+k". Label is the text of the keys
// as the interface shows them. Section is current, main or plugins.
type KeymapRow struct {
	Keys    []string `json:"keys"`
	Label   string   `json:"label"`
	Action  string   `json:"action"`
	Section string   `json:"section"`
}

// Keymap is the result of keymap.get: the screen and the rows that the
// keymap overlay lists for it.
type Keymap struct {
	Screen Screen      `json:"screen"`
	Items  []KeymapRow `json:"items"`
}

// PlayerState describes the playback. State is playing, paused or stopped.
// Position and Duration are in seconds. Duration is 0 for a live stream.
// Speed is the speed of the track that plays. It stays 1 for a track that
// plays only in real time, whatever the speed setting is.
// Detached is true when the track that plays is not the current track of
// the queue, for example after a queue.load while the old track plays.
type PlayerState struct {
	State       string  `json:"state"`
	Position    float64 `json:"position"`
	Duration    float64 `json:"duration"`
	Speed       float64 `json:"speed"`
	Seekable    bool    `json:"seekable"`
	Buffering   bool    `json:"buffering"`
	Detached    bool    `json:"detached"`
	StreamError string  `json:"stream_error,omitempty"`
}

// QueueState describes the queue. Index is -1 when the queue has no current
// track. Revision changes with each change to the queue, to the details of its
// tracks or to the play-next order. Give it as if_revision to refuse an edit on
// a queue whose tracks or order changed.
// Current is the current track of the queue, which differs from the track
// that plays while the player is detached.
type QueueState struct {
	Revision uint64 `json:"revision"`
	Index    int    `json:"index"`
	Length   int    `json:"length"`
	PlayNext int    `json:"play_next"`
	Shuffle  bool   `json:"shuffle"`
	Repeat   string `json:"repeat"`
	Source   string `json:"source,omitempty"`
	Current  *Track `json:"current,omitempty"`
}

// SettingsState holds the output settings. Volume is in dB. SleepUntil is
// the RFC 3339 time at which the sleep timer stops playback. It is empty
// when the timer is off.
type SettingsState struct {
	Volume     float64 `json:"volume"`
	Muted      bool    `json:"muted"`
	Speed      float64 `json:"speed"`
	Mono       bool    `json:"mono"`
	EQ         EQState `json:"eq"`
	Device     string  `json:"device,omitempty"`
	Visualizer string  `json:"visualizer,omitempty"`
	Theme      *Theme  `json:"theme,omitempty"`
	SleepUntil string  `json:"sleep_until,omitempty"`
}

// EQState is the active equalizer preset and the gain of each band in dB.
type EQState struct {
	Preset string    `json:"preset"`
	Bands  []float64 `json:"bands"`
}

// Theme is the active theme and its colors. The colors are empty for the
// default theme, which uses the colors of the terminal.
type Theme struct {
	Name     string `json:"name"`
	BG       string `json:"bg,omitempty"`
	Accent   string `json:"accent,omitempty"`
	FG       string `json:"fg,omitempty"`
	BrightFG string `json:"bright_fg,omitempty"`
	Green    string `json:"green,omitempty"`
	Yellow   string `json:"yellow,omitempty"`
	Red      string `json:"red,omitempty"`
}

// Page is one page of a list. Total is nil when the source does not know
// the length of the list. NextOffset is the offset of the next page. It is
// nil on the last page.
type Page[T any] struct {
	Items      []T  `json:"items"`
	Offset     int  `json:"offset"`
	Total      *int `json:"total,omitempty"`
	NextOffset *int `json:"next_offset,omitempty"`
}

// QueuePage is a page of queue.list. Index and Revision are those of the
// queue.
type QueuePage struct {
	Page[Track]
	Index    int    `json:"index"`
	Revision uint64 `json:"revision"`
}

// AlbumPage is a page of provider.albums with the sort orders of the
// provider and the sort order of the page.
type AlbumPage struct {
	Page[Album]
	Sort  string `json:"sort,omitempty"`
	Sorts []Sort `json:"sorts,omitempty"`
}

// PlaylistPage is a page of provider.playlists. Warning is set when the
// provider returned part of its playlists and an error.
type PlaylistPage struct {
	Page[Playlist]
	Warning string `json:"warning,omitempty"`
}

// StateResult is the result of a method that changes the runtime and has
// no other result.
type StateResult struct {
	State State `json:"state"`
}

// AddResult is the result of queue.add and queue.load. Added counts the new
// tracks. Index is the queue index of the first new track. Items holds the
// first new tracks, at most 200.
type AddResult struct {
	Added int     `json:"added"`
	Index int     `json:"index"`
	Items []Track `json:"items"`
	State State   `json:"state"`
}

// FavoriteResult is the result of track.favorite and provider.favorite.
type FavoriteResult struct {
	Favorite bool   `json:"favorite"`
	State    *State `json:"state,omitempty"`
}

// Provider describes a configured provider and what it can do.
type Provider struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Search    bool   `json:"search"`
	Artists   bool   `json:"artists"`
	Albums    bool   `json:"albums"`
	Catalog   bool   `json:"catalog"`
	Favorites bool   `json:"favorites"`
	Writable  bool   `json:"writable"`
}

// Playlist is a playlist of a provider. Duration is in seconds.
type Playlist struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Provider    string `json:"provider"`
	Section     string `json:"section,omitempty"`
	TrackCount  int    `json:"track_count,omitempty"`
	Duration    int    `json:"duration,omitempty"`
	Favoritable bool   `json:"favoritable,omitempty"`
	Favorite    bool   `json:"favorite,omitempty"`
}

// Artist is an artist of a provider.
type Artist struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	AlbumCount int    `json:"album_count,omitempty"`
}

// Album is an album of a provider.
type Album struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Artist     string `json:"artist,omitempty"`
	ArtistID   string `json:"artist_id,omitempty"`
	Year       int    `json:"year,omitempty"`
	TrackCount int    `json:"track_count,omitempty"`
	Genre      string `json:"genre,omitempty"`
}

// Sort is a sort order of provider.albums.
type Sort struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// CatalogResult is the result of provider.catalog. Added counts the new
// playlists of the page. Total counts all playlists of the provider. List
// them with provider.playlists.
type CatalogResult struct {
	Added int `json:"added"`
	Total int `json:"total"`
}

// RefreshResult is the result of provider.refresh. Total counts the playlists
// that the provider has now. List them with provider.playlists.
type RefreshResult struct {
	Total int `json:"total"`
}

// PlaylistAddResult is the result of playlist.add. Skipped counts the
// tracks that the playlist already had.
type PlaylistAddResult struct {
	Added   int `json:"added"`
	Skipped int `json:"skipped"`
}

// Lyrics holds the lyrics of the current track. Synced is true when the
// lines have start times. Start is in seconds.
type Lyrics struct {
	Synced bool        `json:"synced"`
	Lines  []LyricLine `json:"lines"`
}

// LyricLine is one line of lyrics.
type LyricLine struct {
	Start float64 `json:"start"`
	Text  string  `json:"text"`
}

// HistoryEntry is one play of a track. PlayedAt is an RFC 3339 time.
type HistoryEntry struct {
	Track    Track  `json:"track"`
	PlayedAt string `json:"played_at"`
}

// Choice is one item of a list of names, such as a device, a theme or a
// visualizer. Active marks the item in use.
type Choice struct {
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// ChoiceList is the result of device.list, theme.list and visualizer.list.
type ChoiceList struct {
	Items []Choice `json:"items"`
}

// EQInfo is the result of eq.get. Frequencies holds the center frequency of
// each band in Hz. Presets lists the names that eq.set accepts.
type EQInfo struct {
	Preset      string    `json:"preset"`
	Bands       []float64 `json:"bands"`
	Frequencies []float64 `json:"frequencies"`
	Presets     []string  `json:"presets"`
}

// Spectrum is the result of spectrum.get: the visualizer bands, each from 0
// to 1.
type Spectrum struct {
	Visualizer string    `json:"visualizer,omitempty"`
	Bands      []float64 `json:"bands"`
}

// SaveResult is the result of track.save.
type SaveResult struct {
	Path string `json:"path"`
}

// PluginCommand is one command that plugin.call accepts.
type PluginCommand struct {
	Plugin  string `json:"plugin"`
	Command string `json:"command"`
}

// PluginOutput is the result of plugin.call.
type PluginOutput struct {
	Output string `json:"output"`
}

// Capabilities is the result of capabilities. Mode is tui or headless.
type Capabilities struct {
	Protocol int      `json:"protocol"`
	App      string   `json:"app"`
	Version  string   `json:"version,omitempty"`
	Mode     string   `json:"mode,omitempty"`
	Methods  []Method `json:"methods"`
	Topics   []string `json:"topics"`
}

// JobResult is the result of job.get, job.wait and job.cancel, and of a
// call with async set.
type JobResult struct {
	Job Job `json:"job"`
}

// JobList is the result of job.list.
type JobList struct {
	Jobs []Job `json:"jobs"`
}

// TopicList is the result of events.subscribe and events.unsubscribe: the
// topics of the connection after the call.
type TopicList struct {
	Topics []string `json:"topics"`
}

// Params holds every parameter of every method. The server checks the
// parameters of a call against the schema of its method before the runtime
// decodes them into Params, so each method reads only its own fields. A
// pointer field is nil when the call does not give the parameter.
type Params struct {
	DB         *float64  `json:"db,omitempty"`
	Delta      *float64  `json:"delta,omitempty"`
	Ratio      *float64  `json:"ratio,omitempty"`
	Position   *float64  `json:"position,omitempty"`
	Percent    *float64  `json:"percent,omitempty"`
	Enabled    *bool     `json:"enabled,omitempty"`
	Mode       string    `json:"mode,omitempty"`
	Preset     string    `json:"preset,omitempty"`
	Bands      []float64 `json:"bands,omitempty"`
	Band       *int      `json:"band,omitempty"`
	Gain       *float64  `json:"gain,omitempty"`
	Name       string    `json:"name,omitempty"`
	Minutes    *int      `json:"minutes,omitempty"`
	Rating     *int      `json:"rating,omitempty"`
	Index      *int      `json:"index,omitempty"`
	From       *int      `json:"from,omitempty"`
	To         *int      `json:"to,omitempty"`
	Offset     int       `json:"offset,omitempty"`
	Limit      int       `json:"limit,omitempty"`
	IfRevision *uint64   `json:"if_revision,omitempty"`

	Paths         []string `json:"paths,omitempty"`
	Tracks        []Track  `json:"tracks,omitempty"`
	Track         *Track   `json:"track,omitempty"`
	Next          bool     `json:"next,omitempty"`
	Play          bool     `json:"play,omitempty"`
	PlayIfStopped bool     `json:"play_if_stopped,omitempty"`

	Provider string   `json:"provider,omitempty"`
	Playlist string   `json:"playlist,omitempty"`
	Album    string   `json:"album,omitempty"`
	Artist   string   `json:"artist,omitempty"`
	Query    string   `json:"query,omitempty"`
	Sort     string   `json:"sort,omitempty"`
	Plugin   string   `json:"plugin,omitempty"`
	Command  string   `json:"command,omitempty"`
	Args     []string `json:"args,omitempty"`
	ID       string   `json:"id,omitempty"`
	Timeout  *float64 `json:"timeout,omitempty"`
	Topics   []string `json:"topics,omitempty"`
}
