package plugin

import (
	"context"
	"encoding/json"
	"github.com/bjarneo/cliamp/ui"
	"time"
)

// StateProvider supplies read-only access to player/playlist state.
// Functions are set by the caller after model construction so the Wasm API
// can query state without importing the ui package. pluginStateProvider in
// plugin_wiring.go reads the state that the Model publishes before each event
// and after each Update. Plugin goroutines call the functions, so each one
// must be safe for concurrent use.
type StateProvider struct {
	Theme         func() any
	PlayerState   func() string  // "playing", "paused", "stopped"
	Position      func() float64 // seconds
	Duration      func() float64 // seconds
	Volume        func() float64 // dB
	Speed         func() float64 // ratio (1.0 = normal)
	Mono          func() bool
	RepeatMode    func() string // "Off", "All", "One"
	Shuffle       func() bool
	EQBands       func() [10]float64
	StreamTitle   func() string // raw stream title of a live stream; "" when none
	CurrentTrack  func() Track  // the track of cliamp.track.*; the zero Track when there is none
	PlaylistCount func() int
	CurrentIndex  func() int          // 0-based
	HasNext       func() bool         // a track follows in play order (queue, repeat, shuffle)
	QueueList     func() []QueueEntry // full playlist in track order; Index is the track index
}

// Track is a track as plugins see it. cliamp.track.*, the rows of
// cliamp.queue.list and the track of cliamp.queue.add carry every field. The
// track tables of events carry the fields that trackFields names.
type Track struct {
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Album    string `json:"album"`
	Genre    string `json:"genre"`
	Path     string `json:"path"`
	Year     int    `json:"year"`
	Number   int    `json:"track_number"` // track number
	Disc     int    `json:"disc_number"`  // set from the second disc on, else 0
	Duration int    `json:"duration"`     // seconds
	Stream   bool   `json:"stream"`
	Live     bool   `json:"live"` // live stream with no track boundary
	// ArtURL is the cover of the track: a file:// URL, a data: URL, or empty
	// when the provider resolves it on demand and has not done so yet.
	ArtURL string `json:"album_art_url"`
}

// QueueEntry is one track in the playlist as exposed to plugins via
// cliamp.queue.list(). Index is 0-based and matches CurrentIndex; Queued is
// true when the track sits in the explicit play-next queue. A row can be passed
// back to cliamp.queue.add, which ignores Index and Queued.
type QueueEntry struct {
	Track
	Index  int  `json:"index"`
	Queued bool `json:"queued"`
}

// ControlProvider supplies write access to player controls.
// Only available to plugins that declare permissions = {"control"}.
// A plugin calls each func while it holds its lock, so a func must return
// at once. pluginControlProvider in plugin_wiring.go queues a message for the
// Update loop in each one, so the Model applies every change and keeps
// derived state consistent.
type ControlProvider struct {
	Operation      func(context.Context, string, string, json.RawMessage) (any, error)
	SetVolume      func(db float64)
	SetSpeed       func(ratio float64)
	SetEQBand      func(band int, db float64)
	ToggleMono     func()
	TogglePause    func()
	Stop           func()
	Seek           func(secs float64)
	SetEQPreset    func(name string, bands *[10]float64)
	Next           func()
	Prev           func()
	QueueAdd       func(path string, failed func(error)) // resolve path/URL and append; failed gets the reason when that gives no track
	QueueAddTrack  func(track Track)                     // append a track table as given, without resolving its path
	QueueAppend    func([]Track)
	QueueJump      func(index int)    // make index current and play it
	QueueRemove    func(index int)    // remove track at index
	QueueMove      func(from, to int) // reorder
	SetStreamTitle func(title string) // override the stream title; "" clears it
	// SetStreamFormat shows the format that the source really plays, for a
	// stream that cliamp does not decode itself. The zero value clears it.
	SetStreamFormat func(StreamFormat)
}

// StreamFormat is the audio format of the playing track as a plugin reports
// it. Zero fields are unknown.
type StreamFormat struct {
	Codec      string `json:"codec"`       // e.g. "FLAC"
	SampleRate int    `json:"sample_rate"` // Hz
	BitDepth   int    `json:"bit_depth"`   // bits per sample
	Bitrate    int    `json:"bitrate"`     // kbps
}

// UIProvider supplies callbacks that surface plugin output in the TUI.
// ShowMessage must return at once.
type UIProvider struct {
	ShowScreen  func(Screen)
	ShowMessage func(text string, duration time.Duration)
	// ShowSelect opens a selector with options and calls onDone with the chosen
	// index, or -1 when the user cancels. It must return at once; onDone runs on
	// the UI goroutine and the manager turns it into a plugin callback.
	ShowSelect func(title string, options []string, cursor int, onDone func(index int), onCancel func())
	// SetVis switches the active visualizer by name. It must return at once: the
	// UI applies the change on its own goroutine.
	SetVis func(name string)
}

// Screen describes an interactive view. The Model owns focus, text edits and geometry.
type Screen struct {
	Owner    string                               `json:"-"`
	Title    string                               `json:"title"`
	Text     string                               `json:"text"`
	Columns  []string                             `json:"columns"`
	Rows     [][]string                           `json:"rows"`
	Fields   []Input                              `json:"fields"`
	Actions  []string                             `json:"actions"`
	Progress *float64                             `json:"progress"`
	Submit   func(string, int, map[string]string) `json:"-"`
}

type Input struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Value  string `json:"value"`
	Secret bool   `json:"secret"`
}

// EventPublisher accepts namespaced JSON events emitted by Wasm plugins.
type EventPublisher interface {
	Publish(topic string, data json.RawMessage, retain bool) error
	ClearPrefix(prefix string)
}

type LayoutProvider interface {
	AddPane(region, pane string, weight int) error
	AddPaneAt(region, pane string, weight int, position string) error
	RemovePane(region, pane string)
	Panes() []ui.PaneSpec
	Builtin(region string, enabled bool)
	Weight(region, pane string, weight int)
}

var trackFields = []struct {
	key string
	get func(Track) any
}{
	{"title", func(t Track) any { return t.Title }},
	{"artist", func(t Track) any { return t.Artist }},
	{"album", func(t Track) any { return t.Album }},
	{"genre", func(t Track) any { return t.Genre }},
	{"year", func(t Track) any { return t.Year }},
	{"path", func(t Track) any { return t.Path }},
	{"duration", func(t Track) any { return t.Duration }},
	{"stream", func(t Track) any { return t.Stream }},
	{"album_art_url", func(t Track) any { return t.ArtURL }},
}

// TrackData returns the track table of t as event data.
func TrackData(t Track) map[string]any {
	data := make(map[string]any, len(trackFields))
	for _, f := range trackFields {
		data[f.key] = f.get(t)
	}
	return data
}
