package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/ui/model"
)

// pluginStateProvider gives Wasm plugins read access to the playback state. The
// values come from the state that the Model publishes before each plugin
// event and after each Update, so cliamp.track.* reports the track that
// plays. Position and Duration read the engine clock, which moves between
// Updates.
func pluginStateProvider(clock engineClock, load func() model.PluginState) plugin.StateProvider {
	return plugin.StateProvider{
		Theme:         func() any { return load().Theme },
		PlayerState:   func() string { return load().Status },
		Position:      func() float64 { return clock.Position().Seconds() },
		Duration:      func() float64 { return clock.Duration().Seconds() },
		Volume:        func() float64 { return load().Volume },
		Speed:         func() float64 { return load().Speed },
		Mono:          func() bool { return load().Mono },
		RepeatMode:    func() string { return load().Repeat },
		Shuffle:       func() bool { return load().Shuffle },
		EQBands:       func() [10]float64 { return load().EQBands },
		StreamTitle:   func() string { return load().StreamTitle },
		CurrentTrack:  func() plugin.Track { return load().Track },
		PlaylistCount: func() int { return load().Count },
		CurrentIndex:  func() int { return load().Index },
		HasNext:       func() bool { return load().HasNext },
		QueueList: func() []plugin.QueueEntry {
			if queue := load().Queue; queue != nil {
				return queue()
			}
			return nil
		},
	}
}

// engineClock is the part of the player that pluginStateProvider reads live.
type engineClock interface {
	Position() time.Duration
	Duration() time.Duration
}

// pluginControlProvider gives Wasm plugins control of playback. Each control
// sends a message to the Model through send, so the Update loop makes every
// player change, tells the media controls and saves the settings.
// state, when set, names the playing track of a format report.
func pluginControlProvider(send func(tea.Msg), state func() model.PluginState) plugin.ControlProvider {
	return plugin.ControlProvider{
		Operation:   pluginOperation(send),
		SetVolume:   func(db float64) { send(playback.SetVolumeMsg{VolumeDB: db}) },
		SetSpeed:    func(ratio float64) { send(playback.SetSpeedMsg{Ratio: ratio}) },
		SetEQBand:   func(band int, db float64) { send(model.SetEQBandMsg{Band: band, Gain: db}) },
		ToggleMono:  func() { send(playback.ToggleMonoMsg{}) },
		TogglePause: func() { send(playback.PlayPauseMsg{}) },
		Stop:        func() { send(playback.StopMsg{}) },
		Seek: func(secs float64) {
			send(playback.SeekMsg{Offset: time.Duration(secs * float64(time.Second))})
		},
		SetEQPreset: func(name string, bands *[10]float64) {
			send(model.SetEQPresetMsg{Name: name, Bands: bands})
		},
		Next: func() { send(playback.NextMsg{}) },
		Prev: func() { send(playback.PrevMsg{}) },
		QueueAdd: func(path string) {
			send(model.PluginQueueMsg{Op: "add", Path: path})
		},
		QueueAddTrack: func(t plugin.Track) {
			send(model.PluginQueueMsg{Op: "add_track", Track: playlist.Track{
				Path: t.Path, Title: t.Title, Artist: t.Artist, Album: t.Album,
				Genre: t.Genre, Year: t.Year, DurationSecs: t.Duration, Stream: t.Stream,
			}})
		},
		QueueAppend: func(rows []plugin.Track) {
			tracks := make([]playlist.Track, len(rows))
			for j, t := range rows {
				tracks[j] = playlist.Track{Path: t.Path, Title: t.Title, Artist: t.Artist, Album: t.Album, Genre: t.Genre, Year: t.Year, TrackNumber: t.Number, DurationSecs: t.Duration, Stream: t.Stream || playlist.IsURL(t.Path) || playlist.IsPluginURI(t.Path), Realtime: t.Live}
			}
			send(model.PluginQueueMsg{Op: "append", Tracks: tracks})
		},
		QueueJump: func(index int) {
			send(model.PluginQueueMsg{Op: "jump", Index: index})
		},
		QueueRemove: func(index int) {
			send(model.PluginQueueMsg{Op: "remove", Index: index})
		},
		QueueMove: func(from, to int) {
			send(model.PluginQueueMsg{Op: "move", Index: from, To: to})
		},
		SetStreamTitle: func(title string) {
			send(model.PluginStreamTitleMsg{Title: title})
		},
		SetStreamFormat: func(f plugin.StreamFormat) {
			var path string
			if state != nil {
				path = state().Track.Path
			}
			send(model.PluginStreamFormatMsg{Codec: f.Codec, SampleRate: f.SampleRate, BitDepth: f.BitDepth, Bitrate: f.Bitrate, Path: path})
		},
	}
}

// A private job store keeps replies local to the caller. The Model applies
// the same operation and revision checks as for a remote client.
func pluginOperation(send func(tea.Msg)) func(context.Context, string, string, json.RawMessage) (any, error) {
	registry := ipc.DefaultOperationRegistry()
	return func(ctx context.Context, group, op string, params json.RawMessage) (any, error) {
		library := strings.HasPrefix(op, "provider.") || strings.HasPrefix(op, "playlist.") || op == "lyrics" || op == "history" || op == "history.clear" || op == "load"
		if library != (group == "library") || strings.HasPrefix(op, "plugin.") || strings.HasPrefix(op, "runtime.") || op == "save" {
			return nil, errors.New("operation unavailable")
		}
		if failure := registry.Validate(op, params); failure != nil {
			return nil, errors.New(failure.Message)
		}
		jobs := ipc.NewJobStore(ipc.WithJobStoreCapacity(1))
		job, err := jobs.CreateWithContext(ctx, op)
		if err != nil {
			return nil, err
		}
		send(model.V2RequestMsg{Request: ipc.V2Request{Operation: op, Params: params}, Jobs: jobs, JobID: job.ID})
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case e := <-jobs.Events():
			if e.Job.Error != nil {
				return nil, errors.New(e.Job.Error.Message)
			}
			if len(e.Job.Result) == 0 {
				return true, nil
			}
			return e.Job.Result, nil
		}
	}
}

// newOrderedSender returns a send func for the Plugin providers and the V2 jobs
// of the socket, and a stop func. A plugin calls a control or cliamp.message
// while it holds its own lock, and the socket acknowledges a job before the
// Model runs it. send, which is prog.Send, waits until the event loop reads
// the message. The returned func only queues the message and returns at
// once. One goroutine passes the queued messages to send in order, as
// mediactl does for D-Bus calls. The queue has no bound, so no message is
// lost.
const maxOrderedSenderQueue = 2048

func newOrderedSender(send func(tea.Msg)) (queue func(tea.Msg), stop func()) {
	tryQueue, stop := newOrderedTrySender(send)
	return func(msg tea.Msg) { tryQueue(msg) }, stop
}

func newOrderedTrySender(send func(tea.Msg)) (queue func(tea.Msg) bool, stop func()) {
	var (
		mu      sync.Mutex
		pending []tea.Msg
		stopped bool
	)
	wake := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-wake:
			}
			mu.Lock()
			msgs := pending
			pending = nil
			mu.Unlock()
			for _, msg := range msgs {
				select {
				case <-done:
					return
				default:
				}
				send(msg)
			}
		}
	}()
	queue = func(msg tea.Msg) bool {
		mu.Lock()
		if stopped || len(pending) >= maxOrderedSenderQueue {
			mu.Unlock()
			return false
		}
		pending = append(pending, msg)
		mu.Unlock()
		select {
		case wake <- struct{}{}:
		default:
		}
		return true
	}
	return queue, sync.OnceFunc(func() {
		mu.Lock()
		stopped = true
		pending = nil
		mu.Unlock()
		close(done)
	})
}

// pluginUIProvider lets Wasm plugins show a status message.
func pluginUIProvider(send func(tea.Msg), headless bool) plugin.UIProvider {
	return plugin.UIProvider{
		ShowScreen: func(page plugin.Screen) {
			if !headless {
				send(page)
			}
		},
		ShowMessage: func(text string, duration time.Duration) {
			send(model.ShowStatusMsg{Text: text, Duration: duration})
		},
		ShowSelect: showSelectFor(send, headless),
		SetVis: func(name string) {
			send(model.SetVisMsg{Name: name})
		},
	}
}

// showSelectFor returns nil in headless mode: there is no UI to answer a
// selector, and the API reports it as unavailable instead of accepting a
// request nobody can complete.
func showSelectFor(send func(tea.Msg), headless bool) func(string, []string, int, func(int), func()) {
	if headless {
		return nil
	}
	return func(title string, options []string, cursor int, onDone func(index int), onCancel func()) {
		send(model.PluginSelectMsg{Title: title, Options: options, Cursor: cursor, OnDone: onDone, OnCancel: onCancel})
	}
}
