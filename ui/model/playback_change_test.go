package model

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/provider"
)

// countingReporter counts the scrobbles of each track.
type countingReporter struct {
	plainProv
	mu        sync.Mutex
	scrobbles []string
}

func (r *countingReporter) CanReportPlayback(playlist.Track) bool { return true }

func (r *countingReporter) ReportNowPlaying(playlist.Track, time.Duration, bool) error { return nil }

func (r *countingReporter) ReportScrobble(track playlist.Track, _, _ time.Duration, _ bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.scrobbles = append(r.scrobbles, track.Path)
	return nil
}

func (r *countingReporter) scrobbled() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.scrobbles...)
}

// changeEngine moves its position as a player does: a start plays from its
// offset through startsAtOffset, a stop goes to 0 and a seek that works moves
// the position.
type changeEngine struct {
	playbackFakeEngine
}

func (e *changeEngine) Stop() {
	e.position = 0
	e.playbackFakeEngine.Stop()
}

func (e *changeEngine) Seek(d time.Duration) error {
	if err := e.playbackFakeEngine.Seek(d); err != nil {
		return err
	}
	e.position += d
	return nil
}

func (e *changeEngine) SeekYTDL(d time.Duration) error {
	if err := e.playbackFakeEngine.SeekYTDL(d); err != nil {
		return err
	}
	e.position += d
	return nil
}

// ipcUntilDone is a test message: send the call, then run its commands until
// its job ends.
type ipcUntilDone struct{ call IPCCallMsg }

// playbackChange is the Model and fakes that one playback-changing message
// runs against.
type playbackChange struct {
	m        Model
	engine   *changeEngine
	notifier *fakeNotifier
	reporter *countingReporter
}

// newPlaybackChange returns a Model that plays a.mp3 at 150 of 180 seconds,
// past the scrobble threshold, with b.mp3 and c.mp3 after it.
func newPlaybackChange() playbackChange {
	engine := &changeEngine{playbackFakeEngine: playbackFakeEngine{playing: true, position: 150 * time.Second, duration: 180 * time.Second, startsAtOffset: true}}
	reporter := &countingReporter{}
	m := newColumnTestModel(100, 30)
	m.playlist.Replace([]playlist.Track{
		{Title: "A", Path: "a.mp3", DurationSecs: 180},
		{Title: "B", Path: "b.mp3", DurationSecs: 180},
		{Title: "C", Path: "c.mp3", DurationSecs: 180},
	})
	m.playlist.SetIndex(0)
	m.player = engine
	m.providers = []provider.Entry{{Key: "p", Name: "P", Provider: reporter}}
	m.playingTrack, m.playingTrackActive, m.playingTrackStarted = playlist.Track{Title: "A", Path: "a.mp3", DurationSecs: 180}, true, true
	notifier := &fakeNotifier{}
	m.notifier = notifier
	// The media controls already show this state.
	m.notifyPlaybackChange()
	notifier.updates = nil
	return playbackChange{m: m, engine: engine, notifier: notifier, reporter: reporter}
}

// playbackChangeNav returns a browser that shows the track d.mp3. With
// confirm, it asks to replace the queue.
func playbackChangeNav(confirm bool) navBrowserState {
	return navBrowserState{
		prov:           commandsTestProvider{name: "Browse"},
		visible:        true,
		mode:           navBrowseModeByAlbum,
		screen:         navBrowseScreenTracks,
		tracks:         []playlist.Track{{Title: "D", Path: "d.mp3"}},
		confirmReplace: confirm,
	}
}

// Each message that changes the playback state tells the media controls
// once, and a message that changes nothing does not. Each message that
// leaves the track that plays scrobbles it once.
func TestPlaybackChangesNotifyAndScrobbleOnce(t *testing.T) {
	key := func(text string) tea.Msg { return tea.KeyPressMsg{Text: text} }
	tests := []struct {
		name  string
		setup func(c *playbackChange)
		msg   func(t *testing.T) tea.Msg
		// notify is true when the message changes the state that the media
		// controls show.
		notify bool
		// scrobble is true when the message leaves a.mp3.
		scrobble bool
	}{
		{name: "next key", msg: func(*testing.T) tea.Msg { return key(">") }, notify: true, scrobble: true},
		{name: "next message", msg: func(*testing.T) tea.Msg { return playback.NextMsg{} }, notify: true, scrobble: true},
		{name: "IPC next", msg: func(t *testing.T) tea.Msg { return ipcCall(t, "player.next", ipc.Params{}) }, notify: true, scrobble: true},
		{name: "prev key restarts a stream", msg: func(*testing.T) tea.Msg { return key("<") }, notify: true, scrobble: true},
		{name: "prev key rewinds a file", setup: func(c *playbackChange) { c.engine.seekable = true },
			msg: func(*testing.T) tea.Msg { return key("<") }, notify: true, scrobble: true},
		{name: "prev message", msg: func(*testing.T) tea.Msg { return playback.PrevMsg{} }, notify: true, scrobble: true},
		{name: "stop key", msg: func(*testing.T) tea.Msg { return key("s") }, notify: true, scrobble: true},
		{name: "stop message", msg: func(*testing.T) tea.Msg { return playback.StopMsg{} }, notify: true, scrobble: true},
		{name: "IPC stop", msg: func(t *testing.T) tea.Msg { return ipcCall(t, "player.stop", ipc.Params{}) }, notify: true, scrobble: true},
		{name: "quit key", msg: func(*testing.T) tea.Msg { return key("q") }, scrobble: true},
		{name: "quit message", msg: func(*testing.T) tea.Msg { return playback.QuitMsg{} }, scrobble: true},
		{name: "IPC queue.play", msg: func(t *testing.T) tea.Msg { return ipcCall(t, "queue.play", ipc.Params{Index: ptr(2)}) }, notify: true, scrobble: true},
		{name: "IPC queue.clear", msg: func(t *testing.T) tea.Msg { return ipcCall(t, "queue.clear", ipc.Params{}) }, notify: true, scrobble: true},
		{name: "plugin jump", msg: func(*testing.T) tea.Msg { return PluginQueueMsg{Op: "jump", Index: 2} }, notify: true, scrobble: true},
		{name: "enter on a row", setup: func(c *playbackChange) { c.m.plCursor = 2 },
			msg: func(*testing.T) tea.Msg { return tea.KeyPressMsg{Code: tea.KeyEnter} }, notify: true, scrobble: true},
		{name: "IPC queue.add with play", msg: func(t *testing.T) tea.Msg {
			return ipcCall(t, "queue.add", ipc.Params{Tracks: []ipc.Track{{Title: "D", Path: "d.mp3"}}, Play: true})
		}, notify: true, scrobble: true},
		{name: "IPC queue.load", setup: func(c *playbackChange) {
			load := fixedTracksProvider{commandsTestProvider{name: "Load"}, []playlist.Track{{Title: "D", Path: "d.mp3"}}}
			c.m.providers = append(c.m.providers, provider.Entry{Key: "load", Name: "Load", Provider: load})
		}, msg: func(t *testing.T) tea.Msg {
			return ipcUntilDone{ipcCall(t, "queue.load", ipc.Params{Provider: "load", Playlist: "any"})}
		}, notify: true, scrobble: true},
		{name: "a file browser replace", msg: func(*testing.T) tea.Msg {
			return fbTracksResolvedMsg{tracks: []playlist.Track{{Title: "D", Path: "d.mp3"}}, replace: true}
		}, notify: true, scrobble: true},
		{name: "search play now", setup: func(c *playbackChange) {
			c.m.netSearch = netSearchState{active: true, screen: netSearchResults, results: []playlist.Track{{Title: "D", Path: "d.mp3"}}}
		}, msg: func(*testing.T) tea.Msg { return tea.KeyPressMsg{Code: tea.KeyEnter} }, notify: true, scrobble: true},
		{name: "album play now", setup: func(c *playbackChange) { c.m.requests.searchOverlayAlbum = 1 },
			msg: func(*testing.T) tea.Msg {
				return searchOverlayAlbumTracksMsg{gen: 1, action: searchOverlayAlbumPlay, album: playlist.Track{Title: "Album"},
					tracks: []playlist.Track{{Title: "D", Path: "d.mp3"}}}
			}, notify: true, scrobble: true},
		{name: "album replace", setup: func(c *playbackChange) { c.m.requests.searchOverlayAlbum = 1 },
			msg: func(*testing.T) tea.Msg {
				return searchOverlayAlbumTracksMsg{gen: 1, action: searchOverlayAlbumReplace, album: playlist.Track{Title: "Album"},
					tracks: []playlist.Track{{Title: "D", Path: "d.mp3"}}}
			}, notify: true, scrobble: true},
		{name: "enter on a browser track", setup: func(c *playbackChange) { c.m.navBrowser = playbackChangeNav(false) },
			msg: func(*testing.T) tea.Msg { return tea.KeyPressMsg{Code: tea.KeyEnter} }, notify: true, scrobble: true},
		{name: "a browser replace", setup: func(c *playbackChange) { c.m.navBrowser = playbackChangeNav(true) },
			msg: func(*testing.T) tea.Msg { return tea.KeyPressMsg{Code: tea.KeyEnter} }, notify: true, scrobble: true},
		{name: "a playlist manager load", setup: func(c *playbackChange) {
			c.m.plManager.visible = true
			c.m.plManager.screen = plMgrScreenTracks
			c.m.plManager.selPlaylist = "Mix"
			c.m.plManager.tracks = []playlist.Track{{Title: "D", Path: "d.mp3"}}
		}, msg: func(*testing.T) tea.Msg { return tea.KeyPressMsg{Code: tea.KeyEnter} }, notify: true, scrobble: true},
		{name: "remove key on the playing row", setup: func(c *playbackChange) { c.m.focus = focusPlaylist },
			msg: func(*testing.T) tea.Msg { return key("x") }, notify: true, scrobble: true},
		{name: "IPC queue.remove of the playing row", msg: func(t *testing.T) tea.Msg {
			return ipcCall(t, "queue.remove", ipc.Params{Index: ptr(0)})
		}, notify: true, scrobble: true},
		{name: "plugin remove of the playing row", msg: func(*testing.T) tea.Msg {
			return PluginQueueMsg{Op: "remove", Index: 0}
		}, notify: true, scrobble: true},
		{name: "a gapless advance", setup: func(c *playbackChange) {
			c.engine.gaplessAdvanced = true
			c.engine.lastPlayedDuration = 180 * time.Second
		}, msg: func(*testing.T) tea.Msg { return tickMsg(time.Now()) }, notify: true, scrobble: true},
		{name: "a drained track", setup: func(c *playbackChange) { c.engine.drained = true },
			msg: func(*testing.T) tea.Msg { return tickMsg(time.Now()) }, notify: true, scrobble: true},
		{name: "a drained last track", setup: func(c *playbackChange) {
			c.engine.drained = true
			c.m.playlist.SetIndex(2)
		}, msg: func(*testing.T) tea.Msg { return tickMsg(time.Now()) }, notify: true, scrobble: true},
		{name: "pause message", msg: func(*testing.T) tea.Msg { return playback.PauseMsg{} }, notify: true},
		{name: "pause key", msg: func(*testing.T) tea.Msg { return key("space") }, notify: true},
		{name: "IPC toggle", msg: func(t *testing.T) tea.Msg { return ipcCall(t, "player.toggle", ipc.Params{}) }, notify: true},
		{name: "seek", setup: func(c *playbackChange) { c.engine.seekable = true },
			msg: func(*testing.T) tea.Msg { return playback.SetPositionMsg{Position: 10 * time.Second} }, notify: true},
		{name: "a seek within the second", setup: func(c *playbackChange) { c.engine.seekable = true },
			msg: func(*testing.T) tea.Msg {
				return playback.SetPositionMsg{Position: 150*time.Second + 500*time.Millisecond}
			}, notify: true},
		{name: "volume message", msg: func(*testing.T) tea.Msg { return playback.SetVolumeMsg{VolumeDB: -6} }, notify: true},
		{name: "volume key", msg: func(*testing.T) tea.Msg { return key("+") }, notify: true},
		{name: "a tick a second later", setup: func(c *playbackChange) { c.engine.position += time.Second },
			msg: func(*testing.T) tea.Msg { return tickMsg(time.Now()) }, notify: true},
		{name: "a new stream title", setup: func(c *playbackChange) {
			c.m.playingTrack.Stream = true
			c.m.notifyPlaybackChange()
			c.notifier.updates = nil
			c.engine.streamTitle = "Tycho - Awake"
		}, msg: func(*testing.T) tea.Msg { return tickMsg(time.Now()) }, notify: true},
		{name: "a tick within the second", msg: func(*testing.T) tea.Msg { return tickMsg(time.Now()) }},
		{name: "the same volume", msg: func(*testing.T) tea.Msg { return playback.SetVolumeMsg{VolumeDB: 0} }},
		{name: "a cursor key", msg: func(*testing.T) tea.Msg { return key("j") }},
		{name: "a track that never started", setup: func(c *playbackChange) { c.m.playingTrackStarted = false },
			msg: func(*testing.T) tea.Msg { return key(">") }, notify: true},
		{name: "a track under half played", setup: func(c *playbackChange) { c.engine.position = 60 * time.Second },
			msg: func(*testing.T) tea.Msg { return key(">") }, notify: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newPlaybackChange()
			if tt.setup != nil {
				tt.setup(&c)
			}
			m := c.m
			if msg := tt.msg(t); msg != nil {
				if run, ok := msg.(ipcUntilDone); ok {
					finishIPC(t, &m, run.call).mustOK(t)
				} else {
					next, _ := m.Update(msg)
					m = next.(Model)
				}
			}
			if m.rt != nil && m.rt.reports != nil {
				m.rt.reports.waitIdle(t)
			}
			wantUpdates := 0
			if tt.notify {
				wantUpdates = 1
			}
			if got := len(c.notifier.updates); got != wantUpdates {
				t.Fatalf("notifier updates = %d, want %d: %+v", got, wantUpdates, c.notifier.updates)
			}
			if tt.notify {
				if _, now := m.playbackState(); c.notifier.updates[0] != now {
					t.Fatalf("notified state = %+v, want the current %+v", c.notifier.updates[0], now)
				}
			}
			want := 0
			if tt.scrobble {
				want = 1
			}
			got := c.reporter.scrobbled()
			if len(got) != want {
				t.Fatalf("scrobbles = %v, want %d of a.mp3", got, want)
			}
			if want == 1 && got[0] != "a.mp3" {
				t.Fatalf("scrobbles = %v, want a.mp3", got)
			}
		})
	}
}

// The playback.state plugin event fires once for a change, not again for a
// message that changes nothing.
func TestPlaybackStateEventFiresOncePerChange(t *testing.T) {
	c := newPlaybackChange()
	mgr, messages, _ := newReportTestPlugin(t, "playback.state", "event_status")
	c.m.pluginMgr = mgr
	c.m.ensureRuntime().pluginEmit = &pluginEmitState{}

	next, _ := c.m.Update(playback.PauseMsg{})
	next, _ = next.(Model).Update(tickMsg(time.Now()))
	_, _ = next.(Model).Update(tea.KeyPressMsg{Text: "j"})

	select {
	case got := <-messages:
		if got != "paused" {
			t.Fatalf("playback.state status = %q, want paused", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no playback.state event for the pause")
	}
	select {
	case got := <-messages:
		t.Fatalf("second playback.state event %q, want none", got)
	case <-time.After(100 * time.Millisecond):
	}
}

// A track that is left once scrobbles once, also when a stop or a start of
// the next track follows.
func TestLeaveTrackReportsEachStartOnce(t *testing.T) {
	c := newPlaybackChange()
	m := c.m
	m.leaveTrack(180*time.Second, 180*time.Second)
	m.stopPlayback()
	m.leaveTrack(180*time.Second, 180*time.Second)
	if m.rt != nil && m.rt.reports != nil {
		m.rt.reports.waitIdle(t)
	}
	if got := c.reporter.scrobbled(); len(got) != 1 {
		t.Fatalf("scrobbles = %v, want one", got)
	}
}

// A rewind with previous scrobbles the play so far when it lands, and the
// replay can scrobble again. A rewind that fails plays on as the same play,
// which scrobbles once when it is left.
func TestRewindStartsAReplayWhenItLands(t *testing.T) {
	seekErr := errors.New("seek failed")
	tests := []struct {
		name  string
		setup func(e *changeEngine)
		// drain ends the play at the end of the track instead of with a skip
		// at 170 seconds.
		drain bool
		want  int
	}{
		{name: "an in-place rewind", want: 2},
		{name: "a failed in-place rewind", setup: func(e *changeEngine) { e.seekErr = seekErr }, want: 1},
		{name: "a decoder rewind", setup: func(e *changeEngine) { e.ytdlSeek = true }, want: 2},
		{name: "a failed decoder rewind", setup: func(e *changeEngine) {
			e.ytdlSeek = true
			e.seekYTDLErr = seekErr
		}, want: 1},
		{name: "a failed early rewind", setup: func(e *changeEngine) {
			e.position = 20 * time.Second
			e.seekErr = seekErr
		}, drain: true, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newPlaybackChange()
			c.engine.seekable = true
			if tt.setup != nil {
				tt.setup(c.engine)
			}
			m := c.m
			if cmd := m.prevTrack(); cmd != nil {
				next, _ := m.Update(cmd())
				m = next.(Model)
			}
			if tt.drain {
				c.engine.position = 180 * time.Second
				c.engine.drained = true
				next, _ := m.Update(tickMsg(time.Now()))
				m = next.(Model)
			} else {
				c.engine.position = 170 * time.Second
				m.nextTrack()
			}
			if m.rt != nil && m.rt.reports != nil {
				m.rt.reports.waitIdle(t)
			}
			if got := c.reporter.scrobbled(); len(got) != tt.want {
				t.Fatalf("scrobbles = %v, want %d", got, tt.want)
			}
		})
	}
}

// play lets the track play on for d.
func (c *playbackChange) play(d time.Duration) { c.engine.position += d }

// run runs the command of a seek and gives its result to the Model. A newer
// target that waited for that seek lands too.
func (c *playbackChange) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	next, follow := c.m.Update(cmd())
	c.m = next.(Model)
	if c.m.seek.inFlight {
		c.run(follow)
	}
}

// restart breaks the stream and lets it start again where it broke.
func (c *playbackChange) restart(t *testing.T) {
	t.Helper()
	c.m.scheduleReconnect(time.Now())
	cmd, ok := c.m.restartStream()
	if !ok {
		t.Fatal("the stream did not restart")
	}
	next, _ := c.m.Update(streamPlayedFrom(t, cmd))
	c.m = next.(Model)
}

// A play counts by the time that the listener heard. A part that a seek skips
// does not count, and a part that a seek repeats does. The part before a resume
// position counts, because the listener heard it before.
func TestScrobbleCountsWhatPlayed(t *testing.T) {
	const s = time.Second
	seek := func(c *playbackChange, target time.Duration) { c.run(c.m.seekAbsolute(target)) }
	for _, tt := range []struct {
		name  string
		start time.Duration // the track plays from here, of 180 s
		steps func(t *testing.T, c *playbackChange)
		want  int
	}{
		{name: "a short play", steps: func(_ *testing.T, c *playbackChange) { c.play(10 * s) }},
		{name: "a seek past half and a skip",
			steps: func(_ *testing.T, c *playbackChange) { c.play(10 * s); seek(c, 150*s); c.play(5 * s) }},
		{name: "a seek past half and the rest",
			steps: func(_ *testing.T, c *playbackChange) { c.play(10 * s); seek(c, 150*s); c.play(30 * s) }},
		{name: "half of the track around a seek",
			steps: func(_ *testing.T, c *playbackChange) { c.play(60 * s); seek(c, 100*s); c.play(40 * s) }, want: 1},
		{name: "half of the track and a seek back",
			steps: func(_ *testing.T, c *playbackChange) { c.play(95 * s); seek(c, 10*s); c.play(5 * s) }, want: 1},
		{name: "a resume past half and the rest", start: 150 * s,
			steps: func(_ *testing.T, c *playbackChange) { c.play(30 * s) }, want: 1},
		{name: "a full play and a replay with a seek",
			steps: func(_ *testing.T, c *playbackChange) {
				c.play(100 * s)
				c.run(c.m.prevTrack())
				seek(c, 150*s)
				c.play(5 * s)
			}, want: 1},
		{name: "a full play and a seek before the rewind lands",
			steps: func(_ *testing.T, c *playbackChange) {
				c.play(100 * s)
				rewind := c.m.prevTrack()
				seek(c, 150*s)
				c.run(rewind)
				c.play(5 * s)
			}, want: 1},
		{name: "a play with a seek and a full replay",
			steps: func(_ *testing.T, c *playbackChange) {
				c.play(10 * s)
				seek(c, 150*s)
				c.run(c.m.prevTrack())
				c.play(100 * s)
			}, want: 1},
		{name: "a restart after a seek",
			steps: func(t *testing.T, c *playbackChange) {
				c.play(10 * s)
				seek(c, 150*s)
				c.restart(t)
				c.play(5 * s)
			}},
		{name: "a restart after a seek back",
			steps: func(t *testing.T, c *playbackChange) {
				c.play(95 * s)
				seek(c, 2*s)
				c.restart(t)
				c.play(5 * s)
			}, want: 1},
	} {
		for _, decoder := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/starts a decoder=%t", tt.name, decoder), func(t *testing.T) {
				c := newPlaybackChange()
				c.engine.position, c.engine.seekable, c.engine.seekWaits = tt.start, true, decoder
				tt.steps(t, &c)
				c.m.nextTrack()
				if !c.m.WaitReports(5 * time.Second) {
					t.Fatal("the reports did not run")
				}
				if got := c.reporter.scrobbled(); len(got) != tt.want {
					t.Errorf("scrobbles = %v, want %d", got, tt.want)
				}
			})
		}
	}
}

// The scrobble event gives plugins the time that played.
func TestScrobbleEventGivesWhatPlayed(t *testing.T) {
	c := newPlaybackChange()
	mgr, messages, _ := newReportTestPlugin(t, plugin.EventTrackScrobble, "played")
	c.m.pluginMgr = mgr
	c.engine.position, c.engine.seekable = 95*time.Second, true
	c.run(c.m.seekAbsolute(10 * time.Second))
	c.play(5 * time.Second)
	c.m.nextTrack()
	select {
	case got := <-messages:
		if got != "100" {
			t.Errorf("played_secs = %s, want 100", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no track.scrobble event")
	}
}

// positionReporter is a serverReporter that starts a track at its stored
// position, as Audiobookshelf does.
type positionReporter struct{ serverReporter }

func (*positionReporter) CanTrackPosition(playlist.Track) bool { return true }

func (*positionReporter) TrackPosition(playlist.Track) time.Duration { return 0 }

// A server that stores the position gets the place where the listener left the
// track, also when a seek skipped most of it. The next start uses that place.
func TestASeekReachesAStoredPosition(t *testing.T) {
	reporter := &positionReporter{}
	c := newPlaybackChange()
	c.m.providers = []provider.Entry{{Key: "p", Name: "P", Provider: reporter}}
	c.engine.position, c.engine.seekable = 10*time.Second, true
	c.run(c.m.seekAbsolute(150 * time.Second))
	c.m.nextTrack()
	if !c.m.WaitReports(5 * time.Second) {
		t.Fatal("the reports did not run")
	}
	if want := []string{"a.mp3 2m30s of 3m0s"}; !slices.Equal(reporter.reports, want) {
		t.Errorf("reports = %q, want %q", reporter.reports, want)
	}
}

// Before half of the track, that server gets no scrobble. The last progress
// report then gives it the position.
func TestLeftPositionReachesItsServer(t *testing.T) {
	const under, over = 65 * time.Second, 150 * time.Second
	for _, tt := range []struct {
		name     string
		position time.Duration
		setup    func(c *playbackChange)
		msg      tea.Msg
		want     string // the last progress report, empty for none
	}{
		{name: "quit", position: under, msg: playback.QuitMsg{}, want: "a.mp3 at 1m5s"},
		{name: "next", position: under, msg: playback.NextMsg{}, want: "a.mp3 at 1m5s"},
		{name: "stop", position: under, msg: playback.StopMsg{}, want: "a.mp3 at 1m5s"},
		{name: "quit while paused", position: under, setup: func(c *playbackChange) { c.engine.paused = true },
			msg: playback.QuitMsg{}, want: "a.mp3 at 1m5s"},
		{name: "quit before a seek lands", position: under, setup: func(c *playbackChange) {
			c.m.playingTrack.Stream, c.engine.seekable = true, true
			c.m.seekRelative(35*time.Second, seekDebounceTicks)
		}, msg: playback.QuitMsg{}, want: "a.mp3 at 1m40s"},
		{name: "quit after previous went to the start", position: under, setup: func(c *playbackChange) {
			c.engine.seekable = true
			c.run(c.m.prevTrack())
		}, msg: playback.QuitMsg{}, want: "a.mp3 at 0s"},
		{name: "quit past half", position: over, msg: playback.QuitMsg{}},
		{name: "a stream without audio yet", position: 0, msg: playback.QuitMsg{}},
		{name: "a start that missed the stored position", position: under,
			setup: func(c *playbackChange) { c.m.missedStart = 100 * time.Second }, msg: playback.QuitMsg{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stored, server := &positionReporter{}, &serverReporter{}
			for _, side := range []struct {
				name string
				prov playlist.Provider
				got  *serverReporter
				want string
			}{
				{"with a stored position", stored, &stored.serverReporter, tt.want},
				{"without a stored position", server, server, ""},
			} {
				c := newPlaybackChange()
				c.m.providers = []provider.Entry{{Key: "p", Name: "P", Provider: side.prov}}
				c.engine.position = tt.position
				if tt.setup != nil {
					tt.setup(&c)
				}
				next, _ := c.m.Update(tt.msg)
				if !next.(Model).WaitReports(5 * time.Second) {
					t.Fatal("the reports did not run")
				}
				if side.got.progress != side.want {
					t.Errorf("server %s: last progress = %q, want %q", side.name, side.got.progress, side.want)
				}
			}
		})
	}
}

// serverReporter records the reports of a provider that keeps the listening
// position on a server.
type serverReporter struct {
	plainProv
	mu       sync.Mutex
	reports  []string
	progress string // the last progress report
}

func (r *serverReporter) CanReportPlayback(playlist.Track) bool { return true }

func (r *serverReporter) ReportNowPlaying(playlist.Track, time.Duration, bool) error { return nil }

func (r *serverReporter) ReportProgress(track playlist.Track, position time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.progress = fmt.Sprintf("%s at %v", track.Path, position)
	return nil
}

func (r *serverReporter) ReportScrobble(track playlist.Track, elapsed, duration time.Duration, _ bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reports = append(r.reports, fmt.Sprintf("%s %v of %v", track.Path, elapsed, duration))
	return nil
}

// localReporter is a serverReporter that keeps the listening state on this
// computer, as Podcasts does.
type localReporter struct{ serverReporter }

func (*localReporter) HasPlaybackState() bool { return true }

func (*localReporter) PlaybackState(playlist.Track) (provider.PlaybackState, bool) {
	return provider.PlaybackState{}, false
}

// A provider that keeps the listening state on this computer gets the position
// where the listener leaves a track, however short the listen was. A provider
// with a server gets only a listen of half the track.
func TestLeftPositionReachesALocalStore(t *testing.T) {
	const under, over = 65 * time.Second, 150 * time.Second
	seek := func(target time.Duration) func(*playbackChange) {
		return func(c *playbackChange) {
			c.m.playingTrack.Stream = true
			c.engine.seekable = true
			c.m.seekRelative(target-c.engine.position, seekDebounceTicks)
		}
	}
	for _, tt := range []struct {
		name     string
		position time.Duration
		setup    func(c *playbackChange)
		msg      tea.Msg
		local    []string
		server   []string
	}{
		{name: "quit", position: under, msg: tea.KeyPressMsg{Code: 'q', Text: "q"}, local: []string{"a.mp3 1m5s of 3m0s"}},
		{name: "quit message", position: under, msg: playback.QuitMsg{}, local: []string{"a.mp3 1m5s of 3m0s"}},
		{name: "next", position: under, msg: playback.NextMsg{}, local: []string{"a.mp3 1m5s of 3m0s"}},
		{name: "stop", position: under, msg: playback.StopMsg{}, local: []string{"a.mp3 1m5s of 3m0s"}},
		{name: "quit while paused", position: under, setup: func(c *playbackChange) { c.engine.paused = true },
			msg: playback.QuitMsg{}, local: []string{"a.mp3 1m5s of 3m0s"}},
		{name: "quit past half", position: over, msg: playback.QuitMsg{},
			local: []string{"a.mp3 2m30s of 3m0s"}, server: []string{"a.mp3 2m30s of 3m0s"}},
		{name: "natural end", position: 180 * time.Second, setup: func(c *playbackChange) { c.engine.drained = true },
			msg: tickMsg(time.Now()), local: []string{"a.mp3 3m0s of 3m0s"}, server: []string{"a.mp3 3m0s of 3m0s"}},
		{name: "quit after a gapless switch", position: time.Second, setup: switchGapless, msg: playback.QuitMsg{},
			local: []string{"a.mp3 3m0s of 3m0s", "b.mp3 1s of 3m20s"}, server: []string{"a.mp3 3m0s of 3m0s"}},
		{name: "a seek that waits at a gapless switch", position: time.Second,
			setup: func(c *playbackChange) { switchGapless(c); seek(6 * time.Second)(c) }, msg: tickMsg(time.Now()),
			local: []string{"a.mp3 3m0s of 3m0s"}, server: []string{"a.mp3 3m0s of 3m0s"}},
		{name: "quit before a seek lands", position: under, setup: seek(100 * time.Second),
			msg: playback.QuitMsg{}, local: []string{"a.mp3 1m40s of 3m0s"}},
		{name: "quit past half before a seek back lands", position: over, setup: seek(20 * time.Second),
			msg: playback.QuitMsg{}, local: []string{"a.mp3 20s of 3m0s"}, server: []string{"a.mp3 2m30s of 3m0s"}},
		{name: "quit before a seek to the start lands", position: under, setup: seek(0),
			msg: playback.QuitMsg{}, local: []string{"a.mp3 0s of 3m0s"}},
		{name: "quit after a seek to the start", position: under, setup: func(c *playbackChange) { c.run(c.m.seekAbsolute(0)) },
			msg: playback.QuitMsg{}, local: []string{"a.mp3 0s of 3m0s"}},
		{name: "next after a seek of a stream to the start", position: under,
			setup: func(c *playbackChange) {
				c.m.playingTrack.Stream = true
				c.engine.seekable = true
				c.run(c.m.seekAbsolute(0))
			}, msg: playback.NextMsg{}, local: []string{"a.mp3 0s of 3m0s"}},
		{name: "quit after previous went to the start", position: over,
			setup: func(c *playbackChange) { c.engine.seekable = true; c.run(c.m.prevTrack()) }, msg: playback.QuitMsg{},
			local: []string{"a.mp3 2m30s of 3m0s", "a.mp3 0s of 3m0s"}, server: []string{"a.mp3 2m30s of 3m0s"}},
		{name: "quit after a missed start", position: under, setup: missStart(100 * time.Second), msg: playback.QuitMsg{}},
		{name: "stop past half after a missed start", position: over, setup: missStart(170 * time.Second),
			msg: playback.StopMsg{}, server: []string{"a.mp3 2m50s of 3m0s"}},
		{name: "natural end before the position that the start missed", position: 180 * time.Second,
			setup: func(c *playbackChange) { missStart(200 * time.Second)(c); c.engine.drained = true },
			msg:   tickMsg(time.Now()), local: []string{"a.mp3 3m0s of 3m0s"}, server: []string{"a.mp3 3m0s of 3m0s"}},
		{name: "next past the position that the start missed", position: over, setup: missStart(100 * time.Second),
			msg: playback.NextMsg{}, local: []string{"a.mp3 2m30s of 3m0s"}, server: []string{"a.mp3 2m30s of 3m0s"}},
		{name: "quit after a missed start and before a seek lands", position: under,
			setup: func(c *playbackChange) { missStart(100 * time.Second)(c); seek(20 * time.Second)(c) },
			msg:   playback.QuitMsg{}, local: []string{"a.mp3 20s of 3m0s"}},
		{name: "quit before the engine knows the length", position: under, setup: func(c *playbackChange) { c.engine.duration = 0 },
			msg: playback.QuitMsg{}, local: []string{"a.mp3 1m5s of 0s"}},
		{name: "a stream without audio yet", position: 0, msg: playback.QuitMsg{}},
		{name: "a track that never started", position: under,
			setup: func(c *playbackChange) { c.m.playingTrackStarted = false }, msg: playback.QuitMsg{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			local, server := &localReporter{}, &serverReporter{}
			for _, side := range []struct {
				name string
				prov playlist.Provider
				got  func() []string
				want []string
			}{
				{"local", local, func() []string { return local.reports }, tt.local},
				{"server", server, func() []string { return server.reports }, tt.server},
			} {
				c := newPlaybackChange()
				c.m.providers = []provider.Entry{{Key: "p", Name: "P", Provider: side.prov}}
				c.engine.position = tt.position
				if tt.setup != nil {
					tt.setup(&c)
				}
				next, _ := c.m.Update(tt.msg)
				if !next.(Model).WaitReports(5 * time.Second) {
					t.Fatal("the reports did not run")
				}
				if got := side.got(); !slices.Equal(got, side.want) {
					t.Errorf("%s reports = %q, want %q", side.name, got, side.want)
				}
			}
		})
	}
}

// missStart lets the track play from its beginning, because the engine could not
// start it at its stored position.
func missStart(stored time.Duration) func(*playbackChange) {
	return func(c *playbackChange) { c.m.missedStart = stored }
}

// The engine is at 0 while a broken stream starts again, also in a play that
// went back to the start. The listener is not there.
func TestRestartAfterARewindReportsNoStart(t *testing.T) {
	local := &localReporter{}
	c := newPlaybackChange()
	c.m.providers = []provider.Entry{{Key: "p", Name: "P", Provider: local}}
	c.engine.seekable = true
	c.run(c.m.seekAbsolute(0))
	c.play(65 * time.Second)
	c.restart(t)
	c.m.quit()
	if !c.m.WaitReports(5 * time.Second) {
		t.Fatal("the reports did not run")
	}
	if want := []string{"a.mp3 1m5s of 3m0s"}; !slices.Equal(local.reports, want) {
		t.Errorf("reports = %q, want %q", local.reports, want)
	}
}

// The engine is stopped while a broken stream restarts and after a restart that
// failed. The listener still left the track where it broke, and a restart that
// works goes on with the same play.
func TestBrokenStreamIsLeftWhereItBroke(t *testing.T) {
	song := playlist.Track{Path: "https://music.example/song.mp3", Title: "Song", Stream: true}
	failed := flakyPlay{refused: errors.New("connection refused")}
	const length, broke, early = 3 * time.Minute, 2 * time.Minute, 5 * time.Second
	for _, tt := range []struct {
		name    string
		broke   time.Duration
		missed  time.Duration // the saved position that the first start missed
		restart flakyPlay
		loads   bool    // the listener leaves while the first restart loads
		leave   tea.Msg // nil waits until no restart is left
		left    time.Duration
	}{
		{name: "next while a restart loads", broke: broke, loads: true, leave: playback.NextMsg{}, left: broke},
		{name: "quit while a restart loads", broke: broke, loads: true, leave: playback.QuitMsg{}, left: broke},
		{name: "next after a failed restart", broke: broke, restart: failed, leave: playback.NextMsg{}, left: broke},
		{name: "stop after a failed restart", broke: broke, restart: failed, leave: playback.StopMsg{}, left: broke},
		{name: "quit after a failed restart", broke: broke, restart: failed, leave: playback.QuitMsg{}, left: broke},
		{name: "quit near the start", broke: early, restart: failed, leave: playback.QuitMsg{}, left: early},
		{name: "quit before the saved position", broke: early, missed: time.Minute, restart: failed, leave: playback.QuitMsg{}, left: time.Minute},
		{name: "quit when the restart needs a sign-in", broke: broke, restart: flakyPlay{refused: playlist.ErrNeedsAuth}, leave: playback.QuitMsg{}, left: broke},
		{name: "quit when the restart has no output", broke: broke, restart: flakyPlay{refused: player.ErrOutputLost}, leave: playback.QuitMsg{}, left: broke},
		{name: "no restart is left", broke: broke, restart: failed, left: broke},
		{name: "quit after a restart that works", broke: broke, restart: flakyPlay{until: 150 * time.Second}, leave: playback.QuitMsg{}, left: 150 * time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			local, server := &localReporter{}, &serverReporter{}
			report := []string{fmt.Sprintf("%s %v of %v", song.Path, tt.left, length)}
			listens := report
			if tt.left < length/2 {
				listens = nil
			}
			if tt.missed > 0 {
				report = nil // the store keeps the position that the start missed
			}
			for _, side := range []struct {
				name string
				prov playlist.Provider
				got  *[]string
				want []string
			}{
				{"local", local, &local.reports, report},
				{"server", server, &server.reports, listens},
			} {
				engine := &flakyEngine{}
				engine.seekable, engine.duration = true, length
				engine.play = func(path string, _ time.Duration) flakyPlay {
					switch {
					case path != song.Path:
						return flakyPlay{}
					case len(engine.playCalls) == 0:
						return flakyPlay{until: tt.broke, err: errors.New("connection reset"), ends: true}
					}
					return tt.restart
				}
				m := newHeadlessModel(t, engine, []provider.Entry{{Key: "p", Name: "P", Provider: side.prov}}, song, playlist.Track{Path: "/music/next.flac", Title: "Next"})
				m.headless = false
				if tt.missed > 0 {
					m.SetResume(song.Path, int(tt.missed.Seconds()))
					engine.missedStartErr = errors.New("read stalled")
				}
				playFor(t, &m, 1)
				if tt.loads {
					sendMsg(&m, tickMsg(time.Now().Add(time.Minute)))
				} else {
					tickUntil(t, &m, 100, func() bool { return tt.leave != nil && len(engine.playCalls) == 2 })
				}
				if tt.leave != nil {
					sendMsg(&m, tt.leave)
				}
				if !m.WaitReports(5 * time.Second) {
					t.Fatal("the reports did not run")
				}
				if !slices.Equal(*side.got, side.want) {
					t.Errorf("%s reports = %q, want %q", side.name, *side.got, side.want)
				}
				left := int(tt.left.Seconds())
				if b := m.listening.bookmarks[side.prov.Name()]; b.index != 0 || b.seconds != left {
					t.Errorf("the source goes on at row %d, %d s, want %d s of the song", b.index, b.seconds, left)
				}
				if _, quit := tt.leave.(playback.QuitMsg); !quit {
					continue
				}
				if path, secs := m.ResumeState(); path != song.Path || secs != left {
					t.Errorf("the exit keeps %q at %d s, want %d s of the song", path, secs, left)
				}
			}
		})
	}
}

// switchGapless lets the engine play the next track. The model has not followed
// the switch yet.
func switchGapless(c *playbackChange) {
	c.engine.gaplessAdvanced, c.engine.lastPlayedDuration = true, 180*time.Second
	c.engine.duration = 200 * time.Second
}

// The engine can also switch while a message already runs. The clock then
// belongs to the next track, and the track that ended still played to its end.
func TestLeaveAtALateGaplessSwitch(t *testing.T) {
	for name, leave := range map[string]func(m *Model){
		"quit":  func(m *Model) { m.quit() },
		"stop":  func(m *Model) { m.stopPlayback() },
		"start": func(m *Model) { m.startTrack(playlist.Track{Path: "c.mp3"}) },
	} {
		t.Run(name, func(t *testing.T) {
			local := &localReporter{}
			c := newPlaybackChange()
			c.m.providers = []provider.Entry{{Key: "p", Name: "P", Provider: local}}
			c.engine.position = time.Second
			switchGapless(&c)
			leave(&c.m)
			if !c.m.WaitReports(5 * time.Second) {
				t.Fatal("the reports did not run")
			}
			if want := []string{"a.mp3 3m0s of 3m0s"}; !slices.Equal(local.reports, want) {
				t.Errorf("reports = %q, want %q", local.reports, want)
			}
			if path, _ := c.m.ResumeState(); path != "" {
				t.Errorf("the exit keeps %q, want no track that ended", path)
			}
		})
	}
}

// slowReporter is a localReporter that starts a track where the last report left
// it. A report takes a moment, as a write to a file does.
type slowReporter struct {
	localReporter
	position time.Duration
}

func (r *slowReporter) ReportScrobble(_ playlist.Track, elapsed, _ time.Duration, _ bool) error {
	time.Sleep(20 * time.Millisecond)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.position = elapsed
	return nil
}

func (*slowReporter) CanTrackPosition(playlist.Track) bool { return true }

func (r *slowReporter) TrackPosition(playlist.Track) time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.position
}

func TestReplayStartsAtTheLeftPosition(t *testing.T) {
	c := newPlaybackChange()
	c.m.providers = []provider.Entry{{Key: "p", Name: "P", Provider: &slowReporter{position: time.Second}}}
	track := c.m.playingTrack
	track.Stream = true

	streamPlayedFrom(t, c.m.playTrack(track))

	if got, want := c.engine.playAtOffsets, []time.Duration{150 * time.Second}; !slices.Equal(got, want) {
		t.Errorf("starts = %v, want %v", got, want)
	}
}
