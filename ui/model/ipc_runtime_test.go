package model

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
)

// Each method of the registry that the Model serves reaches a handler. The
// server answers the server methods, and main.go answers the plugin
// methods, so the Model has no case for them.
func TestIPCModelServesEveryRuntimeMethod(t *testing.T) {
	registry := ipc.DefaultRegistry()
	for _, method := range registry.Methods() {
		if method.Server || slices.Contains(ipc.PluginMethods, method.Name) {
			continue
		}
		t.Run(method.Name, func(t *testing.T) {
			raw, err := json.Marshal(sampleParams(method))
			if err != nil {
				t.Fatal(err)
			}
			if _, failure := registry.Check(method.Name, raw); failure != nil {
				t.Fatalf("sample params %s: %v", raw, failure)
			}
			var params ipc.Params
			if err := json.Unmarshal(raw, &params); err != nil {
				t.Fatal(err)
			}
			tracks := []playlist.Track{{Path: "/music/a.mp3", Title: "A"}, {Path: "/music/b.mp3", Title: "B"}}
			local := fixedTracksProvider{commandsTestProvider{name: "Local"}, tracks}
			pl := playlist.New()
			pl.Add(tracks...)
			m := Model{
				player:        &playbackFakeEngine{},
				playlist:      pl,
				vis:           ui.NewVisualizer(44100),
				configSaver:   &recordingSaver{},
				localProvider: local,
				providers:     []provider.Entry{{Key: "local", Name: "Local", Provider: local}},
			}
			// The commands of the call do not run, so a call that works
			// off the event loop makes no system call.
			msg := IPCCallMsg{Call: ipc.Call{Method: method.Name, Params: params, Jobs: ipc.NewJobStore()}}
			defer msg.Call.Jobs.CancelAll()
			job, err := msg.Call.Jobs.Create(t.Context(), method.Name, true)
			if err != nil {
				t.Fatal(err)
			}
			msg.Call.JobID = job.ID
			m.handleIPCCall(msg)
			job, _ = msg.Call.Jobs.Get(job.ID)
			if job.Error != nil && strings.HasPrefix(job.Error.Message, "this runtime does not serve") {
				t.Fatalf("%s reaches no handler: %s", method.Name, job.Error.Message)
			}
		})
	}
}

// sampleParams returns params that pass the schema of method: each required
// parameter and the first parameter of its one-of set, with a valid value.
func sampleParams(method ipc.Method) map[string]any {
	out := map[string]any{}
	for _, p := range method.Params {
		if !p.Required && (len(method.OneOf) == 0 || p.Name != method.OneOf[0]) {
			continue
		}
		low := 0.0
		if p.Min != nil {
			low = *p.Min
		}
		switch {
		case p.Name == "provider":
			out[p.Name] = "local"
		case len(p.Enum) > 0:
			out[p.Name] = p.Enum[0]
		case p.Type == ipc.TypeString:
			out[p.Name] = "Mix"
		case p.Type == ipc.TypeInteger:
			out[p.Name] = int(low)
		case p.Type == ipc.TypeNumber:
			out[p.Name] = low
		case p.Type == ipc.TypeBoolean:
			out[p.Name] = true
		case p.Type == ipc.TypeStrings:
			out[p.Name] = []string{"/music/a.mp3"}
		case p.Type == ipc.TypeNumbers:
			out[p.Name] = make([]float64, max(p.Items, 1))
		case p.Type == ipc.TypeTrack:
			out[p.Name] = map[string]any{"path": "/music/a.mp3"}
		case p.Type == ipc.TypeTracks:
			out[p.Name] = []map[string]any{{"path": "/music/a.mp3"}}
		}
	}
	return out
}

func TestIPCStateGetMatchesTheRetainedState(t *testing.T) {
	engine := &playbackFakeEngine{playing: true}
	pl := playlist.New()
	pl.Add(playlist.Track{
		Path:         "/music/song.flac",
		Title:        "Song",
		ProviderMeta: map[string]string{"provider.id": "track-1"},
	})
	broker := ipc.NewBroker()
	m := Model{player: engine, playlist: pl, vis: ui.NewVisualizer(float64(engine.SampleRate()))}
	m.SetIPCBroker(broker)

	state := ipcResult[ipc.State](t, runIPC(t, &m, "state.get", ipc.Params{}))
	if state.Track == nil || state.Track.ProviderMeta["provider.id"] != "track-1" || state.Queue.Current == nil {
		t.Fatalf("state tracks = %+v / %+v", state.Track, state.Queue.Current)
	}

	sub, err := broker.Subscribe([]string{ipc.TopicState})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	event := <-sub.Events()
	if !event.Retained {
		t.Fatal("the broker does not retain the state")
	}
	var retained ipc.State
	if err := json.Unmarshal(event.Data, &retained); err != nil {
		t.Fatal(err)
	}
	if retained.Revision == 0 || retained.Revision != state.Revision || retained.Queue.Revision != pl.Revision() {
		t.Fatalf("retained revision %d, queue revision %d; want %d and %d", retained.Revision, retained.Queue.Revision, state.Revision, pl.Revision())
	}
}

func TestIPCQueueAndPlayNextUseSeparateIndexes(t *testing.T) {
	engine := &playbackFakeEngine{}
	pl := playlist.New()
	pl.Add(
		playlist.Track{Path: "/music/one.flac", Title: "One"},
		playlist.Track{Path: "/music/two.flac", Title: "Two"},
	)
	m := Model{player: engine, playlist: pl, vis: ui.NewVisualizer(float64(engine.SampleRate()))}
	one, zero := 1, 0

	runIPC(t, &m, "playnext.add", ipc.Params{Index: &one}).mustOK(t)
	if pl.QueueLen() != 1 || pl.Len() != 2 {
		t.Fatalf("after playnext.add: play-next %d, queue %d; want 1 and 2", pl.QueueLen(), pl.Len())
	}
	runIPC(t, &m, "playnext.remove", ipc.Params{Index: &zero}).mustOK(t)
	if pl.QueueLen() != 0 || pl.Len() != 2 {
		t.Fatalf("after playnext.remove: play-next %d, queue %d; want 0 and 2", pl.QueueLen(), pl.Len())
	}
}

func TestIPCRevisionConflictPreventsMutation(t *testing.T) {
	pl := playlist.New()
	pl.Add(playlist.Track{Path: "/music/one.flac", Title: "One"})
	m := Model{player: &playbackFakeEngine{}, playlist: pl, vis: ui.NewVisualizer(44100)}
	stale := uint64(999)
	outcome := runIPC(t, &m, "queue.clear", ipc.Params{IfRevision: &stale})
	if outcome.code() != ipc.CodeConflict {
		t.Fatalf("queue.clear = %s, want %s", outcome.code(), ipc.CodeConflict)
	}
	var data map[string]uint64
	if err := json.Unmarshal(outcome.job.Error.Data, &data); err != nil || data["revision"] != pl.Revision() {
		t.Fatalf("conflict data = %s, want the revision %d", outcome.job.Error.Data, pl.Revision())
	}
	if pl.Len() != 1 {
		t.Fatalf("queue length = %d after a conflict, want 1", pl.Len())
	}
}

// The length of a file arrives after its start and raises the queue revision.
// An edit that names the revision from before the start then still runs, because
// each track keeps its index. After that edit, the old revision is stale.
func TestIPCRevisionAllowsNewTrackDetails(t *testing.T) {
	engine := &headlessEngine{}
	engine.duration = 3 * time.Minute
	m := newHeadlessModel(t, engine, nil)
	one, two := ipc.Track{Path: "/music/one.flac"}, ipc.Track{Path: "/music/two.flac"}
	msg := ipcCall(t, "queue.add", ipc.Params{Tracks: []ipc.Track{one, two}, Play: true})
	settleStarts(&m, m.handleIPCCall(msg))
	job, _ := msg.Call.Jobs.Get(msg.Call.JobID)
	before := ipcResult[ipc.AddResult](t, ipcOutcome{method: "queue.add", job: job}).State.Queue.Revision
	if got := m.playlist.Tracks()[0].DurationSecs; got != 180 || m.playlist.Revision() == before {
		t.Fatalf("length = %d at revision %d, want 180 at a revision above %d", got, m.playlist.Revision(), before)
	}

	runIPC(t, &m, "queue.add", ipc.Params{Tracks: []ipc.Track{two}, IfRevision: &before}).mustOK(t)
	outcome := runIPC(t, &m, "queue.remove", ipc.Params{Index: new(1), IfRevision: &before})
	if outcome.code() != ipc.CodeConflict || m.playlist.Len() != 3 {
		t.Fatalf("queue.remove after the edit = %q with %d tracks, want %s with 3", outcome.code(), m.playlist.Len(), ipc.CodeConflict)
	}
}

func TestIPCQueueRemoveStopsActivePlayback(t *testing.T) {
	engine := &playbackFakeEngine{playing: true}
	pl := playlist.New()
	pl.Add(
		playlist.Track{Path: "/music/one.flac", Title: "One"},
		playlist.Track{Path: "/music/two.flac", Title: "Two"},
	)
	m := Model{player: engine, playlist: pl, vis: ui.NewVisualizer(float64(engine.SampleRate()))}
	zero := 0
	runIPC(t, &m, "queue.remove", ipc.Params{Index: &zero}).mustOK(t)
	if engine.stopCalls != 1 || pl.Len() != 1 || pl.Tracks()[0].Title != "Two" {
		t.Fatalf("stops = %d, tracks = %+v; want 1 stop and Two", engine.stopCalls, pl.Tracks())
	}
}

// The settings methods return the new state and save it the way the
// matching TUI keys do.
func TestIPCSettingsMethods(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Cleanup(func() { applyThemeAll(theme.Default()) })
	on, off := true, false
	num := func(v float64) *float64 { return &v }
	band, gain := 3, 4.0
	for _, tc := range []struct {
		name      string
		method    string
		params    ipc.Params
		setup     func(*Model)
		check     func(ipc.State) bool
		wantCode  string
		wantSaved map[string]string
	}{
		{name: "shuffle on", method: "queue.shuffle", params: ipc.Params{Enabled: &on}, check: func(s ipc.State) bool { return s.Queue.Shuffle }, wantSaved: map[string]string{"shuffle": "true"}},
		{name: "shuffle toggle", method: "queue.shuffle", check: func(s ipc.State) bool { return s.Queue.Shuffle }, wantSaved: map[string]string{"shuffle": "true"}},
		{name: "shuffle off", method: "queue.shuffle", params: ipc.Params{Enabled: &off}, setup: func(m *Model) { m.playlist.ToggleShuffle() }, check: func(s ipc.State) bool { return !s.Queue.Shuffle }, wantSaved: map[string]string{"shuffle": "false"}},
		{name: "repeat one", method: "queue.repeat", params: ipc.Params{Mode: "one"}, check: func(s ipc.State) bool { return s.Queue.Repeat == "one" }, wantSaved: map[string]string{"repeat": `"One"`}},
		{name: "repeat cycle", method: "queue.repeat", check: func(s ipc.State) bool { return s.Queue.Repeat == "all" }, wantSaved: map[string]string{"repeat": `"All"`}},
		{name: "mono on", method: "player.mono", params: ipc.Params{Enabled: &on}, check: func(s ipc.State) bool { return s.Settings.Mono }, wantSaved: map[string]string{"mono": "true"}},
		{name: "mono off stays off", method: "player.mono", params: ipc.Params{Enabled: &off}, check: func(s ipc.State) bool { return !s.Settings.Mono }, wantSaved: map[string]string{"mono": "false"}},
		{name: "mono toggle", method: "player.mono", check: func(s ipc.State) bool { return s.Settings.Mono }, wantSaved: map[string]string{"mono": "true"}},
		{name: "mute toggle", method: "player.mute", check: func(s ipc.State) bool { return s.Settings.Muted }},
		{name: "volume", method: "player.volume", params: ipc.Params{DB: num(-6)}, check: func(s ipc.State) bool { return s.Settings.Volume == -6 }},
		{name: "volume delta", method: "player.volume", params: ipc.Params{Delta: num(2)}, setup: func(m *Model) { m.player.SetVolume(-6) }, check: func(s ipc.State) bool { return s.Settings.Volume == -4 }},
		{name: "speed", method: "player.speed", params: ipc.Params{Ratio: num(1.5)}, check: func(s ipc.State) bool { return s.Settings.Speed == 1.5 }, wantSaved: map[string]string{"speed": "1.50"}},
		{name: "speed delta", method: "player.speed", params: ipc.Params{Delta: num(0.25)}, check: func(s ipc.State) bool { return s.Settings.Speed == 1.25 }, wantSaved: map[string]string{"speed": "1.25"}},
		{name: "eq band", method: "eq.band", params: ipc.Params{Band: &band, Gain: &gain}, check: func(s ipc.State) bool { return s.Settings.EQ.Preset == "Custom" && s.Settings.EQ.Bands[3] == 4 }, wantSaved: map[string]string{"eq_preset": `"Custom"`, "eq": "[0, 0, 0, 4, 0, 0, 0, 0, 0, 0]"}},
		{name: "eq preset", method: "eq.set", params: ipc.Params{Preset: "rock"}, check: func(s ipc.State) bool { return s.Settings.EQ.Preset == "Rock" }, wantSaved: map[string]string{"eq_preset": `"Rock"`, "eq": "[0, 0, 0, 0, 0, 0, 0, 0, 0, 0]"}},
		{name: "eq custom in lower case", method: "eq.set", params: ipc.Params{Preset: "custom"}, check: func(s ipc.State) bool { return s.Settings.EQ.Preset == "Custom" }, wantSaved: map[string]string{"eq_preset": `"Custom"`, "eq": "[0, 0, 0, 0, 0, 0, 0, 0, 0, 0]"}},
		{name: "eq bands", method: "eq.set", params: ipc.Params{Bands: []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}}, check: func(s ipc.State) bool { return s.Settings.EQ.Preset == "Custom" && s.Settings.EQ.Bands[9] == 10 }, wantSaved: map[string]string{"eq_preset": `"Custom"`, "eq": "[1, 2, 3, 4, 5, 6, 7, 8, 9, 10]"}},
		{name: "eq unknown preset", method: "eq.set", params: ipc.Params{Preset: "rokc"}, wantCode: ipc.CodeNotFound},
		{name: "theme", method: "theme.set", params: ipc.Params{Name: "dracula"}, wantSaved: map[string]string{"theme": `"dracula"`}},
		{name: "theme default", method: "theme.set", params: ipc.Params{Name: "default"}, wantSaved: map[string]string{"theme": `""`}},
		{name: "theme listed default name", method: "theme.set", params: ipc.Params{Name: theme.DefaultName}, wantSaved: map[string]string{"theme": `""`}},
		{name: "theme default name in any case", method: "theme.set", params: ipc.Params{Name: strings.ToUpper(theme.DefaultName)}, wantSaved: map[string]string{"theme": `""`}},
		{name: "theme unknown", method: "theme.set", params: ipc.Params{Name: "no-such-theme"}, wantCode: ipc.CodeNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pl := playlist.New()
			pl.Add(
				playlist.Track{Path: "/music/one.flac", Title: "One"},
				playlist.Track{Path: "/music/two.flac", Title: "Two"},
				playlist.Track{Path: "/music/three.flac", Title: "Three"},
			)
			saver := &recordingSaver{}
			m := Model{player: &playbackFakeEngine{}, playlist: pl, configSaver: saver, vis: ui.NewVisualizer(44100)}
			if tc.setup != nil {
				tc.setup(&m)
			}

			outcome := runIPC(t, &m, tc.method, tc.params)
			if outcome.code() != tc.wantCode {
				t.Fatalf("%s = %s: %s, want %q", tc.method, outcome.code(), outcome.message(), tc.wantCode)
			}
			if tc.check != nil {
				if result := ipcResult[ipc.StateResult](t, outcome); !tc.check(result.State) {
					t.Fatalf("state after %s = %+v", tc.method, result.State)
				}
			}
			// The EQ and speed saves wait for a debounce.
			m.flushPendingEQSave()
			m.flushPendingSpeedSave()
			if !maps.Equal(saver.saved, tc.wantSaved) {
				t.Fatalf("saved = %v, want %v", saver.saved, tc.wantSaved)
			}
		})
	}
}

// player.speed is the speed of the track that plays, so a clock can follow it. A
// track that plays only in real time keeps 1. A client that reads only the
// player topic gets each change.
func TestIPCStateHasTheSpeedOfTheTrack(t *testing.T) {
	for _, tc := range []struct {
		name     string
		realTime bool
		want     float64
	}{
		{name: "file", want: 1.5},
		{name: "real-time track", realTime: true, want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pl := playlist.New()
			pl.Add(playlist.Track{Path: "/music/one.flac", Title: "One"})
			m := Model{player: &playbackFakeEngine{playing: true, realTime: tc.realTime}, playlist: pl, configSaver: &recordingSaver{}, vis: ui.NewVisualizer(44100)}
			broker := ipc.NewBroker()
			m.SetIPCBroker(broker)
			m.publishIPCRuntimeState()

			state := ipcResult[ipc.StateResult](t, runIPC(t, &m, "player.speed", ipc.Params{Ratio: new(1.5)})).State
			if state.Player.Speed != tc.want || state.Settings.Speed != 1.5 {
				t.Fatalf("player.speed = %v and settings.speed = %v, want %v and 1.5", state.Player.Speed, state.Settings.Speed, tc.want)
			}
			sub, err := broker.Subscribe([]string{ipc.TopicPlayer})
			if err != nil {
				t.Fatal(err)
			}
			defer sub.Close()
			var last ipc.State
			if err := json.Unmarshal((<-sub.Events()).Data, &last); err != nil {
				t.Fatal(err)
			}
			if last.Player.Speed != tc.want {
				t.Fatalf("player.speed of the last player event = %v, want %v", last.Player.Speed, tc.want)
			}
		})
	}
}

// The registry refuses the settings values that the Model cannot use, so
// they never reach the Model.
func TestIPCRegistryRefusesBadSettings(t *testing.T) {
	registry := ipc.DefaultRegistry()
	for _, tc := range []struct{ method, params string }{
		{"queue.repeat", `{"mode":"toggle"}`},
		{"queue.repeat", `{"mode":"bogus"}`},
		{"queue.shuffle", `{"enabled":"on"}`},
		{"player.speed", `{}`},
		{"player.speed", `{"ratio":0}`},
		{"player.volume", `{"db":-3,"delta":1}`},
		{"eq.band", `{"band":10,"gain":4}`},
		{"eq.set", `{"bands":[1,2,3]}`},
		{"theme.set", `{}`},
	} {
		if _, failure := registry.Check(tc.method, json.RawMessage(tc.params)); failure == nil || failure.Code != ipc.CodeInvalidParams {
			t.Errorf("%s %s = %v, want %s", tc.method, tc.params, failure, ipc.CodeInvalidParams)
		}
	}
}

// queue.load on the local provider replaces the queue and remembers the name
// of the loaded playlist.
func TestIPCQueueLoadReadsLocalPlaylist(t *testing.T) {
	tracks := []playlist.Track{{Path: "/music/a.mp3", Title: "A"}, {Path: "/music/b.mp3", Title: "B"}}
	local := fixedTracksProvider{commandsTestProvider{name: "Local"}, tracks}
	pl := playlist.New()
	pl.Add(playlist.Track{Path: "/music/old.mp3", Title: "Old"})
	m := Model{
		player:        &playbackFakeEngine{},
		playlist:      pl,
		vis:           ui.NewVisualizer(44100),
		localProvider: local,
		providers:     []provider.Entry{{Key: "local", Name: "Local", Provider: local}},
	}

	result := ipcResult[ipc.AddResult](t, runIPC(t, &m, "queue.load", ipc.Params{Playlist: "Mix"}))
	if result.Added != len(tracks) || result.State.Queue.Source != "Mix" || len(result.Items) != len(tracks) {
		t.Fatalf("result = %+v, want the 2 tracks of Mix", result)
	}
	if !reflect.DeepEqual(m.playlist.Tracks(), tracks) || m.loadedPlaylist != "Mix" {
		t.Fatalf("queue = %+v, loaded %q; want the tracks of Mix", m.playlist.Tracks(), m.loadedPlaylist)
	}
}

// queue.load starts on its index. An index past the last track fails the
// call before the queue or the loaded playlist change.
func TestIPCQueueLoadIndex(t *testing.T) {
	tracks := []playlist.Track{{Path: "/music/a.mp3", Title: "A"}, {Path: "/music/b.mp3", Title: "B"}, {Path: "/music/c.mp3", Title: "C"}}
	old := playlist.Track{Path: "/music/old.mp3", Title: "Old"}
	mix := []string{tracks[0].Path, tracks[1].Path, tracks[2].Path}
	for _, tc := range []struct {
		name        string
		index       int
		wantCode    string
		wantQueue   []string
		wantLoaded  string
		wantCurrent string
	}{
		{name: "last index", index: 2, wantQueue: mix, wantLoaded: "Mix", wantCurrent: tracks[2].Path},
		{name: "index past the end", index: 3, wantCode: ipc.CodeInvalidParams, wantQueue: []string{old.Path}, wantLoaded: "Old", wantCurrent: old.Path},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := fixedTracksProvider{commandsTestProvider{name: "Local"}, tracks}
			pl := playlist.New()
			pl.Add(old)
			m := Model{
				player:         &playbackFakeEngine{},
				playlist:       pl,
				vis:            ui.NewVisualizer(44100),
				localProvider:  local,
				loadedPlaylist: "Old",
				providers:      []provider.Entry{{Key: "local", Name: "Local", Provider: local}},
			}

			index := tc.index
			if outcome := runIPC(t, &m, "queue.load", ipc.Params{Provider: "local", Playlist: "Mix", Index: &index}); outcome.code() != tc.wantCode {
				t.Fatalf("queue.load = %s: %s, want %q", outcome.code(), outcome.message(), tc.wantCode)
			}
			current, _ := m.currentPlaybackTrack()
			if got := trackPaths(m.playlist.Tracks()); !reflect.DeepEqual(got, tc.wantQueue) || m.loadedPlaylist != tc.wantLoaded || current.Path != tc.wantCurrent {
				t.Fatalf("queue = %v, loaded %q, current %q; want %v, %q, %q", got, m.loadedPlaylist, current.Path, tc.wantQueue, tc.wantLoaded, tc.wantCurrent)
			}
		})
	}
}

var errTestDevice = errors.New("no such device")

// A device switch records the output device for the state and saves it in
// the config. A failed switch changes neither.
func TestIPCDeviceSwitchRecordsDevice(t *testing.T) {
	for _, tc := range []struct {
		name       string
		device     string
		err        error
		wantDevice string
		wantSaved  map[string]string
	}{
		{name: "switch", device: "usb", wantDevice: "usb", wantSaved: map[string]string{"audio_device": `"usb"`}},
		{name: "failed switch", device: "usb", err: errTestDevice, wantDevice: "speakers"},
		{name: "system default", device: "default", wantDevice: "", wantSaved: map[string]string{"audio_device": `""`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saver := &recordingSaver{}
			m := Model{player: &playbackFakeEngine{}, playlist: playlist.New(), configSaver: saver}
			m.SetAudioDevice("speakers")
			_ = m.deviceSwitched(tc.device, tc.err)
			if got := m.ipcState().Settings.Device; got != tc.wantDevice {
				t.Fatalf("state device = %q, want %q", got, tc.wantDevice)
			}
			if !maps.Equal(saver.saved, tc.wantSaved) {
				t.Fatalf("saved = %v, want %v", saver.saved, tc.wantSaved)
			}
		})
	}
}

// The state names the loaded saved playlist, and a change of the playlist or
// the device publishes a new revision.
func TestIPCStateRevisionFollowsSourceAndDevice(t *testing.T) {
	pl := playlist.New()
	pl.Add(playlist.Track{Path: "/music/one.flac", Title: "One"})
	m := Model{player: &playbackFakeEngine{}, playlist: pl, configSaver: &recordingSaver{}}
	m.SetIPCBroker(ipc.NewBroker())
	m.publishIPCRuntimeState()
	revision := m.rt.ipc.revision

	m.loadedPlaylist = "Lofi"
	m.publishIPCRuntimeState()
	if got := m.ipcState().Queue.Source; got != "Lofi" || m.rt.ipc.revision != revision+1 {
		t.Fatalf("source = %q at revision %d, want Lofi at %d", got, m.rt.ipc.revision, revision+1)
	}
	_ = m.deviceSwitched("usb", nil)
	m.publishIPCRuntimeState()
	if m.rt.ipc.revision != revision+2 {
		t.Fatalf("revision = %d after a device change, want %d", m.rt.ipc.revision, revision+2)
	}
}

// writableTestProvider records the saved-playlist writes that IPC forwards.
type writableTestProvider struct {
	commandsTestProvider
	created, renamed, deleted string
	added                     []string
	removed                   int
}

func (p *writableTestProvider) Tracks(string) ([]playlist.Track, error) {
	return []playlist.Track{{Path: "/music/one.flac", Title: "One"}}, nil
}
func (p *writableTestProvider) CreatePlaylist(_ context.Context, name string) (string, error) {
	p.created = name
	return name, nil
}
func (p *writableTestProvider) RenamePlaylist(oldName, newName string) error {
	p.renamed = oldName + ":" + newName
	return nil
}
func (p *writableTestProvider) DeletePlaylist(name string) error {
	p.deleted = name
	return nil
}
func (p *writableTestProvider) RemoveTrack(_ string, index int) error {
	p.removed = index
	return nil
}
func (p *writableTestProvider) AddTrackToPlaylist(_ context.Context, name string, track playlist.Track) error {
	p.added = append(p.added, name+":"+track.Path)
	return nil
}

// The playlist methods reach the writes of a provider. playlist.add counts
// the tracks that a provider without a batch write adds one at a time.
func TestIPCPlaylistMethodsReachTheProvider(t *testing.T) {
	prov := &writableTestProvider{commandsTestProvider: commandsTestProvider{name: "Writable"}}
	m := Model{
		player:    &playbackFakeEngine{},
		playlist:  playlist.New(),
		providers: []provider.Entry{{Key: "writable", Name: "Writable", Provider: prov}},
	}

	page := ipcResult[ipc.Page[ipc.Track]](t, runIPC(t, &m, "provider.tracks", ipc.Params{Provider: "writable", Playlist: "Mix"}))
	if len(page.Items) != 1 || page.Total == nil || *page.Total != 1 {
		t.Fatalf("provider.tracks = %+v, want 1 track", page)
	}
	tracks := []ipc.Track{{Path: "/a.flac"}, {Path: "/b.flac"}}
	if added := ipcResult[ipc.PlaylistAddResult](t, runIPC(t, &m, "playlist.add", ipc.Params{Provider: "writable", Playlist: "Mix", Tracks: tracks})); added.Added != 2 {
		t.Fatalf("playlist.add = %+v, want 2 added", added)
	}
	if want := []string{"Mix:/a.flac", "Mix:/b.flac"}; !reflect.DeepEqual(prov.added, want) {
		t.Fatalf("added = %v, want %v", prov.added, want)
	}
	runIPC(t, &m, "playlist.create", ipc.Params{Provider: "writable", Name: "New"}).mustOK(t)
	runIPC(t, &m, "playlist.rename", ipc.Params{Provider: "writable", Playlist: "New", Name: "Newer"}).mustOK(t)
	one := 1
	runIPC(t, &m, "playlist.remove", ipc.Params{Provider: "writable", Playlist: "Newer", Index: &one}).mustOK(t)
	runIPC(t, &m, "playlist.delete", ipc.Params{Provider: "writable", Playlist: "Newer"}).mustOK(t)
	if prov.created != "New" || prov.renamed != "New:Newer" || prov.removed != 1 || prov.deleted != "Newer" {
		t.Fatalf("writes = created %q, renamed %q, removed %d, deleted %q", prov.created, prov.renamed, prov.removed, prov.deleted)
	}
}

// While a skipped-to stream buffers, the state reports its start and the
// duration of its metadata, not the clock of the old pipeline. The start of
// the stream then publishes a new revision with the new clock.
func TestIPCStateFollowsAStreamStart(t *testing.T) {
	engine := &playbackFakeEngine{playing: true, seekable: true, position: 30 * time.Second, duration: 180 * time.Second}
	pl := playlist.New()
	pl.Add(
		playlist.Track{Path: "/music/a.mp3", Title: "A", DurationSecs: 180},
		playlist.Track{Path: "https://radio.example/show.mp3", Title: "Show", Stream: true, DurationSecs: 240},
	)
	pl.SetIndex(0)
	m := Model{player: engine, playlist: pl, vis: ui.NewVisualizer(float64(engine.SampleRate()))}
	m.SetIPCBroker(ipc.NewBroker())

	updated, _ := m.Update(playback.NextMsg{})
	m = updated.(Model)
	if !m.buffering {
		t.Fatal("the stream does not buffer after next")
	}
	state := m.ipcState()
	if state.Player.Position != 0 || state.Player.Duration != 240 {
		t.Fatalf("buffering clock = %v/%v, want 0/240", state.Player.Position, state.Player.Duration)
	}
	if _, playing := m.playbackState(); playing.Position != 0 || playing.Track.Duration != 240*time.Second {
		t.Fatalf("buffering playback state clock = %v/%v, want 0/4m0s", playing.Position, playing.Track.Duration)
	}
	buffered := state.Revision

	engine.position, engine.duration, engine.seekable = 0, 300*time.Second, false
	updated, _ = m.Update(streamPlayedMsg{path: "https://radio.example/show.mp3", gen: m.requests.stream})
	m = updated.(Model)
	state = m.ipcState()
	if state.Revision == buffered {
		t.Fatalf("revision = %d after the stream start, want a new one", state.Revision)
	}
	if state.Player.Duration != 300 || state.Player.Seekable {
		t.Fatalf("started state = duration %v, seekable %v, want 300, false", state.Player.Duration, state.Player.Seekable)
	}
}
