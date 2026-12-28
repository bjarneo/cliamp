package model

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/theme"
)

func TestIPCEQMarksPluginCurveAsCustom(t *testing.T) {
	m := newHeadlessModel(t, &headlessEngine{}, nil)
	m.SetEQPreset("Studio", &[10]float64{3})
	result := ipcResult[ipc.EQInfo](t, runIPC(t, &m, "eq.get", ipc.Params{}))
	if result.Preset != "Custom" || result.Bands[0] != 3 || m.EQPresetName() != "Studio" {
		t.Fatalf("EQ = %+v, label = %q", result, m.EQPresetName())
	}
}

func TestIPCProviderTrackPageIndexes(t *testing.T) {
	tracks := []playlist.Track{{Path: "a.mp3"}, {Path: "b.mp3"}, {Path: "c.mp3"}}
	local := fixedTracksProvider{commandsTestProvider{name: "Local"}, tracks}
	m := Model{player: &playbackFakeEngine{}, playlist: playlist.New(), providers: []provider.Entry{{Key: "local", Provider: local}}}
	for offset := range tracks {
		page := ipcResult[ipc.Page[ipc.Track]](t, runIPC(t, &m, "provider.tracks", ipc.Params{Provider: "local", Playlist: "Mix", Offset: offset, Limit: 1}))
		if len(page.Items) != 1 || page.Items[0].Index != offset || page.Items[0].Path != tracks[offset].Path {
			t.Fatalf("page %d: %+v", offset, page)
		}
		more := offset+1 < len(tracks)
		if more != (page.NextOffset != nil) || more && *page.NextOffset != offset+1 {
			t.Fatalf("page %d: next offset %v, want a next page %v", offset, page.NextOffset, more)
		}
	}
}

func TestIPCSeekWaitsForDebouncedReplacement(t *testing.T) {
	engine := &playbackFakeEngine{playing: true, seekable: true, ytdlSeek: true, duration: time.Minute}
	m := streamSeekModel(engine)
	msg := ipcCall(t, "player.seek", ipc.Params{Position: new(10.0)})
	first := m.handleIPCCall(msg)
	m.doSeek(5 * time.Second)
	m.handleSeekTick(runSeekCmd(t, first))
	if job, _ := msg.Call.Jobs.Get(msg.Call.JobID); job.State != ipc.JobRunning {
		t.Fatalf("discarded seek ended the job: %+v", job)
	}
	last := runSeekCmd(t, m.tickSeek(time.Second))
	engine.position = last.target
	m.handleSeekTick(last)
	job, _ := msg.Call.Jobs.Get(msg.Call.JobID)
	result := ipcResult[ipc.StateResult](t, ipcOutcome{method: "player.seek", job: job})
	if result.State.Player.Position != 15 {
		t.Fatalf("position = %v, want 15", result.State.Player.Position)
	}
}

func TestIPCSeekJob(t *testing.T) {
	ten := 10.0
	for _, tc := range []struct {
		name   string
		params ipc.Params
	}{
		{name: "delta", params: ipc.Params{Delta: &ten}},
		{name: "position", params: ipc.Params{Position: &ten}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := &playbackFakeEngine{playing: true, duration: time.Minute}
			m := Model{player: engine, playlist: playlist.New()}
			if outcome := runIPC(t, &m, "player.seek", tc.params); outcome.code() != ipc.CodeConflict || len(engine.seekCalls) != 0 {
				t.Fatalf("not seekable: %s, %d seek calls", outcome.code(), len(engine.seekCalls))
			}
			engine.seekable = true
			engine.seekErr = errors.New("decoder failed")
			if outcome := runIPC(t, &m, "player.seek", tc.params); outcome.code() != ipc.CodeFailed || outcome.message() != "seek: decoder failed" {
				t.Fatalf("decoder error: %s: %s", outcome.code(), outcome.message())
			}
			engine.ytdlSeek = true
			engine.seekYTDLErr = engine.seekErr
			if outcome := runIPC(t, &m, "player.seek", tc.params); outcome.code() != ipc.CodeFailed || outcome.message() != "seek: decoder failed" {
				t.Fatalf("async decoder error: %s: %s", outcome.code(), outcome.message())
			}

			engine.seekYTDLErr = nil
			m.SetIPCBroker(ipc.NewBroker())
			rev := m.ipcState().Revision
			msg := ipcCall(t, "player.seek", tc.params)
			cmd := m.handleIPCCall(msg)
			if job, _ := msg.Call.Jobs.Get(msg.Call.JobID); job.State != ipc.JobRunning {
				t.Fatalf("before the decoder returns: %s", job.State)
			}
			engine.position = 10 * time.Second
			m.handleSeekTick(runSeekCmd(t, cmd))
			job, _ := msg.Call.Jobs.Get(msg.Call.JobID)
			result := ipcResult[ipc.StateResult](t, ipcOutcome{method: "player.seek", job: job})
			if result.State.Player.Position != 10 || result.State.Revision <= rev {
				t.Fatalf("after the decoder returns: %+v, want position 10 after revision %d", result.State, rev)
			}

			// A track change ends the seek in flight, so its job fails.
			old := ipcCall(t, "player.seek", tc.params)
			m.handleIPCCall(old)
			m.resetSeek()
			if job, _ := old.Call.Jobs.Get(old.Call.JobID); job.State != ipc.JobFailed || job.Error.Code != ipc.CodeConflict {
				t.Fatalf("track change: %+v", job)
			}
		})
	}
}

// A player adds the offset to its position, which moves on in the meantime. The
// longest seek of the protocol must not overflow there, because the sum is then
// before the start.
func TestIPCLongestSeekGoesForward(t *testing.T) {
	for name, startsDecoder := range map[string]bool{"in place": false, "new decoder": true} {
		t.Run(name, func(t *testing.T) {
			engine := &playbackFakeEngine{playing: true, seekable: true, seekWaits: startsDecoder, position: 20 * time.Second}
			m := Model{player: engine, playlist: playlist.New()}
			if outcome := runIPC(t, &m, "player.seek", ipc.Params{Delta: new(9223372036.0)}); outcome.code() != "" || len(engine.seekCalls) != 1 {
				t.Fatalf("seek: %s: %s, %d seek calls", outcome.code(), outcome.message(), len(engine.seekCalls))
			}
			if target := engine.position + time.Second + engine.seekCalls[0]; target < 0 {
				t.Errorf("target = %v, want a position after the start", target)
			}
		})
	}
}

// The revision of a queue that never changed is 1, so if_revision 0 is a
// stale revision and not an absent one.
func TestIPCIfRevisionZeroDetectsConflict(t *testing.T) {
	p := playlist.New()
	p.Add(playlist.Track{Path: "a.mp3", Title: "A"})
	m := Model{player: &playbackFakeEngine{}, playlist: p, configSaver: &recordingSaver{}}
	zero := uint64(0)
	if outcome := runIPC(t, &m, "queue.clear", ipc.Params{IfRevision: &zero}); outcome.code() != ipc.CodeConflict {
		t.Fatalf("queue.clear with if_revision 0 = %s, want %s", outcome.code(), ipc.CodeConflict)
	}
	if m.playlist.Len() != 1 {
		t.Fatalf("queue length = %d after a refused queue.clear, want 1", m.playlist.Len())
	}
}

func TestIPCStopKeepsOnlyQueueSelection(t *testing.T) {
	engine := &headlessEngine{}
	engine.playing = true
	m := newHeadlessModel(t, engine, nil, playlist.Track{Path: "/track.mp3"})
	state := ipcResult[ipc.StateResult](t, runIPC(t, &m, "player.stop", ipc.Params{})).State
	if state.Track != nil || state.Queue.Current == nil || state.Queue.Current.Path != "/track.mp3" {
		t.Fatalf("stopped state = %+v", state)
	}
}

func TestIPCQueueLoadEmptyStopsPlayback(t *testing.T) {
	eng := &playbackFakeEngine{playing: true}
	p := playlist.New()
	p.Add(playlist.Track{Path: "a.mp3", Title: "A"})
	p.SetIndex(0)
	empty := fixedTracksProvider{commandsTestProvider{name: "Local"}, nil}
	m := Model{player: eng, playlist: p, providers: []provider.Entry{{Key: "local", Name: "Local", Provider: empty}}}
	startedPlaybackTrack(&m, p.Tracks()[0])

	runIPC(t, &m, "queue.load", ipc.Params{Playlist: "Empty"}).mustOK(t)
	if eng.playing {
		t.Fatal("the old track still plays after the load of an empty playlist")
	}
}

func TestIPCMetadataRefreshPublishesPlayerState(t *testing.T) {
	engine := &headlessEngine{}
	engine.playing = true
	track := playlist.Track{Path: "/track.mp3"}
	m := newHeadlessModel(t, engine, nil, track)
	startedPlaybackTrack(&m, track)
	b := ipc.NewBroker()
	defer b.Close()
	m.SetIPCBroker(b)
	before := m.ipcState()
	m.handleEmbeddedMetaRefreshed(embeddedMetaRefreshedMsg{path: track.Path, gen: m.requests.stream, track: playlist.Track{Album: "New album"}})
	after, changed := m.publishIPCState()
	if !changed || after.Revision <= before.Revision || after.Track == nil || after.Track.Album != "New album" {
		t.Fatalf("state after metadata refresh = %+v", after)
	}
	if _, changed := m.publishIPCState(); changed {
		t.Fatal("duplicate event for unchanged metadata")
	}
	// An older playlist holds each tag except the disc number.
	m.handleEmbeddedMetaRefreshed(embeddedMetaRefreshedMsg{path: track.Path, gen: m.requests.stream, track: playlist.Track{DiscNumber: 2}})
	if state, changed := m.publishIPCState(); !changed || state.Track == nil || state.Track.DiscNumber != 2 {
		t.Fatalf("state after the refresh of the disc number = %+v, changed %t", state, changed)
	}
}

func TestDeviceChangesWaitForModelCommit(t *testing.T) {
	saver := &recordingSaver{}
	m := Model{player: &playbackFakeEngine{}, playlist: playlist.New(), configSaver: saver}
	first := ipcCall(t, "device.set", ipc.Params{Name: "usb"})
	second := ipcCall(t, "device.set", ipc.Params{Name: "headphones"})
	if m.handleIPCCall(first) == nil || m.handleIPCCall(second) != nil || m.switchDevice("dac", nil) != nil {
		t.Fatal("only the first switch should start")
	}
	if err := first.Call.Jobs.Cancel(first.Call.JobID); err != nil {
		t.Fatal(err)
	}
	if m.finishDeviceSwitch(deviceSwitchedMsg{name: "usb"}) == nil || m.audioDevice != "usb" || saver.saved["audio_device"] != `"usb"` {
		t.Fatal("the first switch did not commit before the second started")
	}
	if m.finishDeviceSwitch(deviceSwitchedMsg{name: "headphones"}) == nil {
		t.Fatal("the picker switch did not start")
	}
	job, _ := second.Call.Jobs.Get(second.Call.JobID)
	result := ipcResult[ipc.StateResult](t, ipcOutcome{method: "device.set", job: job})
	if result.State.Settings.Device != "headphones" || m.finishDeviceSwitch(deviceSwitchedMsg{name: "dac"}) != nil || m.audioDevice != "dac" {
		t.Fatalf("wrong switch order: %+v, current device %q", result, m.audioDevice)
	}
}

func TestIPCThemeSaveRunsOutsideUpdateInOrder(t *testing.T) {
	t.Cleanup(func() { applyThemeAll(theme.Default()) })
	saver := &recordingSaver{}
	m := Model{configSaver: saver, themeIdx: -1, themes: []theme.Theme{{Name: "First"}, {Name: "Second"}}}
	first := ipcCall(t, "theme.set", ipc.Params{Name: "first"})
	second := ipcCall(t, "theme.set", ipc.Params{Name: "second"})
	cmd := m.handleIPCCall(first)
	if cmd == nil || m.handleIPCCall(second) != nil || len(saver.saved) != 0 {
		t.Fatal("theme.set must defer the file write and queue the second request")
	}
	done := cmd().(ipcDoneMsg)
	if err := first.Call.Jobs.Cancel(first.Call.JobID); err != nil {
		t.Fatal(err)
	}
	next := done.apply(&m)
	if next == nil || m.ThemeName() != "First" || saver.saved["theme"] != `"First"` {
		t.Fatal("a caller disconnect lost a completed theme save")
	}
	next().(ipcDoneMsg).apply(&m)
	if m.ThemeName() != "Second" || saver.saved["theme"] != `"Second"` {
		t.Fatal("the second theme did not become active")
	}
}

func TestIPCThemeUnknownKeepsTheActiveTheme(t *testing.T) {
	m := Model{
		playlist: playlist.New(),
		themes:   []theme.Theme{{Name: "CustomA"}, {Name: "CustomB"}},
		themeIdx: 1,
	}
	if outcome := handleIPC(t, &m, "theme.set", ipc.Params{Name: "NonExistentThemeXYZ"}); outcome.code() != ipc.CodeNotFound {
		t.Fatalf("theme.set = %s, want %s", outcome.code(), ipc.CodeNotFound)
	}
	if m.ThemeName() != "CustomB" {
		t.Fatalf("ThemeName() = %q after an unknown theme, want CustomB", m.ThemeName())
	}
}

type recordingLimitSearchProvider struct {
	results  []playlist.Track
	gotLimit int
}

func (r *recordingLimitSearchProvider) Name() string                                { return "Lim" }
func (r *recordingLimitSearchProvider) Playlists() ([]playlist.PlaylistInfo, error) { return nil, nil }
func (r *recordingLimitSearchProvider) Tracks(string) ([]playlist.Track, error)     { return nil, nil }
func (r *recordingLimitSearchProvider) SearchTracks(_ context.Context, _ string, limit int) ([]playlist.Track, error) {
	r.gotLimit = limit
	return r.results, nil
}

func TestIPCProviderSearchDoesNotOverflowLargeOffset(t *testing.T) {
	prov := &recordingLimitSearchProvider{}
	m := Model{playlist: playlist.New(), providers: []provider.Entry{{Key: "lim", Provider: prov}}}
	page := ipcResult[ipc.Page[ipc.Track]](t, handleIPC(t, &m, "provider.search", ipc.Params{Provider: "lim", Query: "test", Offset: math.MaxInt, Limit: 25}))
	if len(page.Items) != 0 || page.NextOffset != nil {
		t.Fatalf("page = %+v, want an empty last page", page)
	}
	if prov.gotLimit != maxSearchLimit {
		t.Fatalf("search limit = %d, want %d", prov.gotLimit, maxSearchLimit)
	}
}

func TestIPCProviderSearchSkipsShowsBeforePaging(t *testing.T) {
	show := playlist.Track{ProviderMeta: map[string]string{playlist.MetaKind: playlist.MetaKindPodcastShow}}
	episode := playlist.Track{Path: "spotify:episode:abc"}
	prov := &recordingLimitSearchProvider{results: []playlist.Track{show, episode}}
	m := Model{playlist: playlist.New(), providers: []provider.Entry{{Key: "lim", Provider: prov}}}
	search := func() ipc.Page[ipc.Track] {
		return ipcResult[ipc.Page[ipc.Track]](t, handleIPC(t, &m, "provider.search", ipc.Params{Provider: "lim", Query: "show", Limit: 1}))
	}
	if page := search(); len(page.Items) != 1 || page.Items[0].Path != episode.Path || page.NextOffset != nil {
		t.Fatalf("unexpected first match: %+v", page)
	}
	prov.results = prov.results[:1]
	if page := search(); len(page.Items) != 0 {
		t.Fatalf("show-only search returned %+v", page)
	}
}
