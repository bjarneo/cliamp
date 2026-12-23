package model

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/ui"
)

// pluginStateTestMsg is a message that Update ignores. It runs the deferred
// block of update, which publishes the plugin state.
type pluginStateTestMsg struct{}

func newPluginStateModel(engine *playbackFakeEngine, tracks ...playlist.Track) Model {
	pl := playlist.New()
	pl.Replace(tracks)
	pl.SetIndex(0)
	return Model{
		player:   engine,
		playlist: pl,
		provider: commandsTestProvider{name: "Test"},
		vis:      ui.NewVisualizer(float64(engine.SampleRate())),
		rt:       &runtimeServices{pluginState: new(atomic.Pointer[PluginState])},
	}
}

// Wasm plugins read the track that plays, as the events and the media
// controls report it, and not the current row of the playlist.
func TestPluginStateReportsThePlayingTrack(t *testing.T) {
	tests := []struct {
		name      string
		run       func(t *testing.T) Model
		wantTrack plugin.Track
		wantState func(t *testing.T, s PluginState)
	}{
		{
			name: "a list replaces the queue during playback",
			run: func(t *testing.T) Model {
				m := newPluginStateModel(&playbackFakeEngine{playing: true},
					playlist.Track{Title: "Old", Artist: "Band", Path: "old.mp3", DurationSecs: 180})
				m.requests.tracks = 1
				updated, _ := m.Update(tracksLoadedMsg{
					tracks: []playlist.Track{
						{Title: "New 1", Path: "new1.mp3", DurationSecs: 180},
						{Title: "New 2", Path: "new2.mp3", DurationSecs: 180},
					},
					providerName: "Test",
					gen:          1,
				})
				m = updated.(Model)
				if !m.playbackDetached {
					t.Fatal("playbackDetached = false, want the old track to keep playing")
				}
				return m
			},
			wantTrack: plugin.Track{Title: "Old", Artist: "Band", Path: "old.mp3", Duration: 180},
			wantState: func(t *testing.T, s PluginState) {
				if s.Status != "playing" || s.Count != 2 || s.Index != 0 {
					t.Errorf("status, count, index = %q, %d, %d; want playing, 2, 0", s.Status, s.Count, s.Index)
				}
				if queue := s.Queue(); len(queue) != 2 || queue[0].Title != "New 1" || queue[1].Title != "New 2" {
					t.Errorf("queue = %+v, want the new list", queue)
				}
			},
		},
		{
			name: "a radio stream with a stream title",
			run: func(t *testing.T) Model {
				station := playlist.Track{Title: "Station", Path: "https://radio.example.com/live", Stream: true}
				m := newPluginStateModel(&playbackFakeEngine{playing: true, live: true}, station)
				m.setPlaybackTrack(station)
				m.streamTitle = "Artist - Song"
				updated, _ := m.Update(pluginStateTestMsg{})
				return updated.(Model)
			},
			wantTrack: plugin.Track{Title: "Song", Artist: "Artist", Path: "https://radio.example.com/live", Stream: true, Live: true},
		},
		{
			name: "stopped",
			run: func(t *testing.T) Model {
				m := newPluginStateModel(&playbackFakeEngine{},
					playlist.Track{Title: "A", Path: "a.mp3", Year: 2001, TrackNumber: 3},
					playlist.Track{Title: "B", Path: "b.mp3"})
				m.playlist.Queue(1)
				updated, _ := m.Update(pluginStateTestMsg{})
				return updated.(Model)
			},
			wantTrack: plugin.Track{Title: "A", Path: "a.mp3", Year: 2001, Number: 3},
			wantState: func(t *testing.T, s PluginState) {
				if s.Status != "stopped" || !s.HasNext {
					t.Errorf("status, has next = %q, %v; want stopped, true", s.Status, s.HasNext)
				}
				if queue := s.Queue(); len(queue) != 2 || queue[0].Queued || !queue[1].Queued || queue[1].Index != 1 {
					t.Errorf("queue = %+v, want B queued at index 1", queue)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := tt.run(t)
			got := m.PluginStateLoader()()
			if got.Track != tt.wantTrack {
				t.Errorf("track = %+v, want %+v", got.Track, tt.wantTrack)
			}
			if tt.wantState != nil {
				tt.wantState(t, got)
			}
		})
	}
}

// No permission guards the track events, track.get and queue.list. An old
// stream URL of a server that is not configured still holds a login, so a
// plugin gets it without the login.
func TestPluginsGetNoServerLogin(t *testing.T) {
	const login = "&s=salt&t=token&u=user"
	const want = "https://old.example/rest/stream?c=cliamp&id=s1"
	track := playlist.Track{Title: "Song", Path: want + login, Stream: true,
		AlbumArtURL: "https://old.example/rest/getCoverArt?c=cliamp&id=s1" + login}
	m := newPluginStateModel(&playbackFakeEngine{playing: true}, track)
	m.setPlaybackTrack(track)
	m.publishPluginState()
	state := m.PluginStateLoader()()

	for name, got := range map[string]plugin.Track{"playing track": state.Track, "queue row": state.Queue()[0].Track} {
		if got.Path != want || got.ArtURL != "" {
			t.Errorf("%s = %q with the cover %q, want %q and no cover", name, got.Path, got.ArtURL, want)
		}
	}
	if event := trackToMap(track); event["path"] != want || event["album_art_url"] != "" {
		t.Errorf("event = %v, want the path %q and no cover", event, want)
	}
	// The track.change and playback.state events and the panes read this cover.
	if got := m.artworkURL(track); got != "" {
		t.Errorf("cover = %q, want none", got)
	}
	m.handlePluginStreamFormat(PluginStreamFormatMsg{SampleRate: 48000, Path: state.Track.Path})
	if m.pluginFormat.SampleRate != 48000 {
		t.Error("the format report of a plugin did not reach the track")
	}
	if m.playingTrack.Path != track.Path {
		t.Errorf("playing path = %q, want the URL with its login", m.playingTrack.Path)
	}
}

// With no plugin loaded, the Model publishes nothing, and a read returns a
// stopped state at normal speed.
func TestPluginStateLoaderWithoutPlugins(t *testing.T) {
	m := Model{player: &playbackFakeEngine{playing: true}, playlist: playlist.New()}
	updated, _ := m.Update(pluginStateTestMsg{})
	m = updated.(Model)
	got := m.PluginStateLoader()()
	if got.Status != "stopped" || got.Speed != 1 || got.Queue() != nil {
		t.Fatalf("PluginStateLoader()() = %+v, want stopped at speed 1 with no queue", got)
	}
}

// The states share the queue until the playlist changes, so an Update does
// not copy a long playlist again.
func TestPluginStateRebuildsQueueOnPlaylistChange(t *testing.T) {
	m := newPluginStateModel(&playbackFakeEngine{},
		playlist.Track{Title: "A", Path: "a.mp3"},
		playlist.Track{Title: "B", Path: "b.mp3"})
	m.publishPluginState()
	load := m.PluginStateLoader()
	first := load().Queue()
	m.publishPluginState()
	if second := load().Queue(); &second[0] != &first[0] {
		t.Fatal("the queue was built again with no playlist change")
	}
	m.playlist.Add(playlist.Track{Title: "C", Path: "c.mp3"})
	m.publishPluginState()
	if third := load().Queue(); len(third) != 3 || third[2].Title != "C" {
		t.Fatalf("queue = %+v, want the added track", third)
	}
}

// A plugin can give a row of queue.list back to queue.add, so the row holds
// each detail that a plugin can set.
func TestPluginQueueRowHoldsEachDetail(t *testing.T) {
	m := newPluginStateModel(&playbackFakeEngine{}, playlist.Track{
		Path: "https://radio.example.com/live", Title: "A", Artist: "B", Album: "C", Genre: "D", Year: 1999,
		TrackNumber: 8, DiscNumber: 2, DurationSecs: 60, Stream: true, Realtime: true, AlbumArtURL: "https://example.com/a.jpg",
	})
	m.publishPluginState()
	want := plugin.Track{
		Path: "https://radio.example.com/live", Title: "A", Artist: "B", Album: "C", Genre: "D", Year: 1999,
		Number: 8, Disc: 2, Duration: 60, Stream: true, Live: true, ArtURL: "https://example.com/a.jpg",
	}
	if got := m.PluginStateLoader()().Queue()[0].Track; got != want {
		t.Errorf("queue row = %+v, want %+v", got, want)
	}
}

// A publish does not copy the playlist. The first read of the queue builds
// the rows from the playlist at that time.
func TestPluginStateBuildsQueueOnFirstRead(t *testing.T) {
	m := newPluginStateModel(&playbackFakeEngine{},
		playlist.Track{Title: "A", Path: "a.mp3"},
		playlist.Track{Title: "B", Path: "b.mp3"})
	m.publishPluginState()
	m.playlist.Add(playlist.Track{Title: "C", Path: "c.mp3"})
	if queue := m.PluginStateLoader()().Queue(); len(queue) != 3 || queue[2].Title != "C" {
		t.Fatalf("queue = %+v, want the playlist at the first read", queue)
	}
}

// Plugins read the state on their own goroutines while Update publishes it.
// Run with -race.
func TestPluginStateConcurrentReads(t *testing.T) {
	m := newPluginStateModel(&playbackFakeEngine{playing: true},
		playlist.Track{Title: "A", Path: "a.mp3"})
	// main.go takes the loader from the Model that New returned. The
	// copies that Update returns publish to its store.
	load := m.PluginStateLoader()
	var stop atomic.Bool
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				s := load()
				for _, e := range s.Queue() {
					_ = e.Title
				}
				_ = s.Track.Title
			}
		}()
	}
	for i := range 200 {
		m.playlist.Add(playlist.Track{Title: "T", Path: "t.mp3"})
		msgs := []any{playback.SetSpeedMsg{Ratio: 1 + float64(i%4)/4}, playback.ToggleMonoMsg{}, pluginStateTestMsg{}}
		updated, _ := m.Update(msgs[i%len(msgs)])
		m = updated.(Model)
	}
	stop.Store(true)
	wg.Wait()
	if got := load().Count; got != 201 {
		t.Fatalf("count = %d, want 201", got)
	}
}

// A hook runs on the plugin goroutine while Update goes on, and it must read
// the state that includes the change its event reports. No Update runs in
// these cases, so the hook would read the old state if the Model published
// the state only at the end of Update.
func TestPluginHookReadsTheChangeOfItsEvent(t *testing.T) {
	b := playlist.Track{Title: "B", Path: "b.mp3"}
	tests := []struct {
		event  string
		report string // a test guest report
		emit   func(m *Model, engine *playbackFakeEngine)
		want   string
	}{
		{plugin.EventTrackChange, "title", func(m *Model, _ *playbackFakeEngine) {
			m.playlist.SetIndex(1)
			m.setPlaybackTrack(b)
			m.nowPlaying(b)
		}, "B|B"},
		{plugin.EventPlaybackState, "status", func(m *Model, engine *playbackFakeEngine) {
			engine.paused = true
			m.notifyPlaybackChange()
		}, "paused|paused"},
		{plugin.EventQueueChange, "count", func(m *Model, _ *playbackFakeEngine) {
			m.playlist.Add(playlist.Track{Title: "C", Path: "c.mp3"})
			m.emitPluginEvents()
		}, "3|3"},
		{plugin.EventPlaybackStop, "stop", func(m *Model, _ *playbackFakeEngine) {
			m.stopByUser()
		}, "stopped"},
	}
	for _, tt := range tests {
		t.Run(tt.event, func(t *testing.T) {
			mgr, reports, _ := newReportTestPlugin(t, tt.event, tt.report)
			a := playlist.Track{Title: "A", Path: "a.mp3"}
			engine := &playbackFakeEngine{playing: true}
			m := newPluginStateModel(engine, a, b)
			m.pluginMgr = mgr
			m.ensureRuntime().pluginEmit = &pluginEmitState{}
			m.setPlaybackTrack(a)
			load := m.PluginStateLoader()
			mgr.SetStateProvider(plugin.StateProvider{
				PlayerState:   func() string { return load().Status },
				CurrentTrack:  func() plugin.Track { return load().Track },
				PlaylistCount: func() int { return load().Count },
			})
			m.emitPluginEvents()
			m.publishPluginState()

			tt.emit(&m, engine)
			select {
			case got := <-reports:
				if got != tt.want {
					t.Fatalf("hook read %q, want %q", got, tt.want)
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("the %s hook did not run", tt.event)
			}
		})
	}
}

// main.go configures the Model after New, and no Update runs before the
// app.start hook. The hook must read the configured track and EQ.
func TestAppStartHookReadsTheConfiguredModel(t *testing.T) {
	mgr, reports, _ := newReportTestPlugin(t, plugin.EventAppStart,
		"start")
	pl := playlist.New()
	pl.Replace([]playlist.Track{{Title: "A", Path: "a.mp3"}, {Title: "B", Path: "b.mp3"}})
	pl.SetIndex(0)
	m := New(&playbackFakeEngine{}, pl, nil, "", nil, nil, nil, nil, mgr, nil)
	load := m.PluginStateLoader()
	mgr.SetStateProvider(plugin.StateProvider{
		CurrentIndex: func() int { return load().Index },
		EQBands:      func() [10]float64 { return load().EQBands },
	})

	m.SetInitialTrack(1)
	bands := [10]float64{4}
	m.SetEQPreset("", &bands)
	m.Init()
	select {
	case got := <-reports:
		if got != "1|4" {
			t.Fatalf("hook read %q, want %q", got, "1|4")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the app.start hook did not run")
	}
}

// A plugin that draws the queue gets an event for each change of the queue,
// also when the change keeps the number of tracks and the current index.
func TestQueueChangeEvent(t *testing.T) {
	tracks := []playlist.Track{{Path: "a.mp3"}, {Path: "b.mp3"}, {Path: "c.mp3"}}
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, m *Model)
		want   string // the report of the event, or "" for no event
	}{
		{"move", func(t *testing.T, m *Model) {
			runIPC(t, m, "queue.move", ipc.Params{From: ptr(2), To: ptr(1)}).mustOK(t)
		}, "3|3"},
		{"another list of the same length", func(_ *testing.T, m *Model) {
			m.replacePlaylist([]playlist.Track{{Path: "x.mp3"}, {Path: "y.mp3"}, {Path: "z.mp3"}})
		}, "3|3"},
		{"new title", func(_ *testing.T, m *Model) {
			m.playlist.SetTrack(1, playlist.Track{Path: "b.mp3", Title: "B"})
		}, "3|3"},
		{"removal", func(t *testing.T, m *Model) {
			runIPC(t, m, "queue.remove", ipc.Params{Index: ptr(2)}).mustOK(t)
		}, "2|2"},
		{"next track", func(_ *testing.T, m *Model) { m.playlist.Next() }, "3|3"},
		{"cursor", func(_ *testing.T, m *Model) { m.plCursor = 1 }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr, reports, _ := newReportTestPlugin(t, plugin.EventQueueChange, "count")
			m := newPluginStateModel(&playbackFakeEngine{}, tracks...)
			m.pluginMgr = mgr
			m.ensureRuntime().pluginEmit = &pluginEmitState{}
			load := m.PluginStateLoader()
			mgr.SetStateProvider(plugin.StateProvider{PlaylistCount: func() int { return load().Count }})
			m.emitPluginEvents() // the first call snapshots
			tc.change(t, &m)
			m.emitPluginEvents()
			m.emitPluginEvents()
			if tc.want != "" {
				select {
				case got := <-reports:
					if got != tc.want {
						t.Fatalf("report = %q, want %q", got, tc.want)
					}
				case <-time.After(3 * time.Second):
					t.Fatalf("no event, want %q", tc.want)
				}
			}
			select {
			case got := <-reports:
				t.Fatalf("extra event %q", got)
			case <-time.After(300 * time.Millisecond):
			}
		})
	}
}
