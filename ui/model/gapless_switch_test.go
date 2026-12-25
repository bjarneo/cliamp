package model

import (
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// switchingEngine can switch to the next track by itself, as the audio thread
// does at the end of a track. As in the real engine, a start, a seek and a stop
// drop the report of that switch.
type switchingEngine struct {
	headlessEngine
	sounds   string // the path of the track that sounds
	onChange func() // runs once, when the Model asks for a new start
}

func (e *switchingEngine) SetPlaybackGeneration(generation uint64) {
	if e.onChange != nil {
		e.onChange()
		e.onChange = nil
	}
	e.headlessEngine.SetPlaybackGeneration(generation)
}

func (e *switchingEngine) PlayAtForGeneration(path string, dur, offset time.Duration, generation uint64) error {
	if e.playGeneration != generation {
		return nil
	}
	e.sounds, e.gaplessAdvanced = path, false
	e.position, e.duration = offset, 180*time.Second
	return e.PlayAt(path, dur, offset)
}

func (e *switchingEngine) Seek(d time.Duration) error {
	e.gaplessAdvanced = false
	e.position += d
	return e.headlessEngine.Seek(d)
}

func (e *switchingEngine) Stop() {
	e.headlessEngine.Stop()
	e.sounds, e.gaplessAdvanced, e.position = "", false, 0
}

func (e *switchingEngine) switchTo(path string) {
	e.sounds, e.gaplessAdvanced, e.hasPreload = path, true, false
	e.position, e.lastPlayedDuration = 100*time.Millisecond, 180*time.Second
}

// The audio thread changes to the preloaded track, and the Model learns it with
// the next message. Each message in between acts on the track that sounds, so
// the state never names another one.
func TestMessageAfterAGaplessSwitchActsOnTheTrackThatSounds(t *testing.T) {
	const a, b, c, d = "https://music.example/a.mp3", "https://music.example/b.mp3", "https://music.example/c.mp3", "https://music.example/d.mp3"
	message := func(msg tea.Msg) func(*testing.T) tea.Msg { return func(*testing.T) tea.Msg { return msg } }
	call := func(method string, params ipc.Params) func(*testing.T) tea.Msg {
		return func(t *testing.T) tea.Msg { return ipcCall(t, method, params) }
	}
	tests := []struct {
		name string
		msg  func(*testing.T) tea.Msg
		want string // the track that sounds at the end, "" when playback stops
	}{
		{name: "tick", msg: message(tickMsg(time.Now())), want: b},
		{name: "next", msg: message(playback.NextMsg{}), want: c},
		{name: "IPC next", msg: call("player.next", ipc.Params{}), want: c},
		{name: "next key", msg: message(tea.KeyPressMsg{Text: ">"}), want: c},
		{name: "previous", msg: message(playback.PrevMsg{}), want: a},
		{name: "IPC queue.play", msg: call("queue.play", ipc.Params{Index: ptr(3)}), want: d},
		{name: "IPC seek", msg: call("player.seek", ipc.Params{Position: ptr(60.0)}), want: b},
		{name: "pause", msg: message(playback.PauseMsg{}), want: b},
		{name: "IPC playnext.add", msg: call("playnext.add", ipc.Params{Index: ptr(3)}), want: b},
		{name: "IPC queue.move of the next row", msg: call("queue.move", ipc.Params{From: ptr(1), To: ptr(3)}), want: b},
		{name: "IPC queue.repeat", msg: call("queue.repeat", ipc.Params{Mode: "one"}), want: b},
		{name: "stop", msg: message(playback.StopMsg{})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fireTicksAtOnce(t)
			reporter := &countingReporter{}
			engine := &switchingEngine{}
			engine.seekable = true
			m := newHeadlessModel(t, engine, []provider.Entry{{Key: "p", Name: "Plain", Provider: reporter}},
				playlist.Track{Path: a, Title: "A", DurationSecs: 180}, playlist.Track{Path: b, Title: "B", DurationSecs: 180},
				playlist.Track{Path: c, Title: "C", DurationSecs: 180}, playlist.Track{Path: d, Title: "D", DurationSecs: 180})
			m.headless, m.focus = false, focusPlaylist
			settleStarts(&m, m.playCurrentTrack())
			engine.switchTo(b)

			start := sendMsg(&m, tt.msg(t))
			// A tick comes before a slow start ends.
			sendMsg(&m, tickMsg(time.Now()))
			settleStarts(&m, start)
			sendMsg(&m, tickMsg(time.Now()))
			m.rt.reports.waitIdle(t)

			if engine.sounds != tt.want {
				t.Fatalf("the player sounds %q, want %q", engine.sounds, tt.want)
			}
			title := ""
			if state := m.ipcState(); state.Track != nil {
				title = state.Track.Path
			}
			if title != tt.want {
				t.Fatalf("the state names %q while %q sounds", title, engine.sounds)
			}
			if history := historyPaths(t, m); !slices.Contains(history, a) || !slices.Contains(history, b) {
				t.Fatalf("history = %v, want both tracks that sounded", history)
			}
			if got := reporter.scrobbled(); !slices.Equal(got, []string{a}) {
				t.Fatalf("scrobbles = %v, want 1 of the track that ended", got)
			}
		})
	}
}

// A key acts on the row under the cursor, also when the track changed since
// the last tick.
func TestKeyAfterAGaplessSwitchActsOnTheCursorRow(t *testing.T) {
	const a, b, c, d = "/music/a.flac", "/music/b.flac", "/music/c.flac", "/music/d.flac"
	tests := []struct {
		name  string
		key   tea.KeyPressMsg
		want  string // the track that sounds at the end
		queue []string
	}{
		{name: "enter", key: tea.KeyPressMsg{Code: tea.KeyEnter}, want: d, queue: []string{a, b, c, d}},
		{name: "x", key: tea.KeyPressMsg{Text: "x"}, want: b, queue: []string{a, b, c}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fireTicksAtOnce(t)
			engine := &switchingEngine{}
			m := newHeadlessModel(t, engine, nil, playlist.Track{Path: a}, playlist.Track{Path: b}, playlist.Track{Path: c}, playlist.Track{Path: d})
			m.headless, m.focus = false, focusPlaylist
			settleStarts(&m, m.playCurrentTrack())
			m.plCursor = 3
			engine.switchTo(b)

			start := sendMsg(&m, tt.key)
			sendMsg(&m, tickMsg(time.Now()))
			settleStarts(&m, start)
			var queue []string
			for _, track := range m.playlist.Tracks() {
				queue = append(queue, track.Path)
			}
			track, _ := m.currentPlaybackTrack()
			if engine.sounds != tt.want || track.Path != tt.want || !slices.Equal(queue, tt.queue) {
				t.Fatalf("%q sounds as %q in %v, want %q in %v", engine.sounds, track.Path, queue, tt.want, tt.queue)
			}
		})
	}
}

// The audio thread can also switch while the Model starts another track. The
// start replaces the audio, so the queue does not move again.
func TestGaplessSwitchDuringAStartKeepsTheQueue(t *testing.T) {
	fireTicksAtOnce(t)
	engine := &switchingEngine{}
	m := newHeadlessModel(t, engine, nil,
		playlist.Track{Path: "/music/a.flac"}, playlist.Track{Path: "/music/b.flac"}, playlist.Track{Path: "/music/c.flac"})
	settleStarts(&m, m.playCurrentTrack())
	engine.onChange = func() { engine.switchTo("/music/b.flac") }

	start := sendMsg(&m, playback.NextMsg{})
	sendMsg(&m, tickMsg(time.Now()))
	settleStarts(&m, start)
	if track, _ := m.currentPlaybackTrack(); track.Path != engine.sounds || engine.sounds != "/music/b.flac" || m.playlist.Index() != 1 {
		t.Fatalf("the state names %q at index %d while %q sounds, want the second track", track.Path, m.playlist.Index(), engine.sounds)
	}
}

// A seek waits for its last key press. When the track ends in that time, the
// seek does not move the next track.
func TestGaplessSwitchDropsASeekOfTheEndedTrack(t *testing.T) {
	fireTicksAtOnce(t)
	engine := &switchingEngine{}
	engine.seekable = true
	m := newHeadlessModel(t, engine, nil,
		playlist.Track{Path: "https://music.example/a.mp3", Stream: true, DurationSecs: 180},
		playlist.Track{Path: "https://music.example/b.mp3", Stream: true, DurationSecs: 180})
	m.headless = false
	settleStarts(&m, m.playCurrentTrack())
	engine.position = 175 * time.Second
	now := time.Now()
	sendMsg(&m, tickMsg(now))
	sendMsg(&m, tea.KeyPressMsg{Code: tea.KeyRight})
	if !m.seek.active || m.seek.timer == 0 {
		t.Fatalf("seek = %+v, want one that waits", m.seek)
	}

	engine.switchTo("https://music.example/b.mp3")
	runCmd(sendMsg(&m, tickMsg(now.Add(time.Second))))
	if len(engine.seekCalls) != 0 || m.seek.active {
		t.Fatalf("seeks = %v, active = %v, want none in the next track", engine.seekCalls, m.seek.active)
	}
}

// A seek just after the switch gives the media controls the new position.
func TestSeekAfterAGaplessSwitchReportsItsPosition(t *testing.T) {
	engine := &switchingEngine{}
	engine.seekable = true
	m := newHeadlessModel(t, engine, nil, playlist.Track{Path: "/music/a.flac"}, playlist.Track{Path: "/music/b.flac"},
		playlist.Track{Path: "https://music.example/c.mp3", Stream: true, DurationSecs: 180})
	notifier := &fakeNotifier{}
	m.notifier = notifier
	settleStarts(&m, m.playCurrentTrack())
	engine.switchTo("/music/b.flac")

	sendMsg(&m, playback.SetPositionMsg{Position: time.Minute})
	last := notifier.updates[len(notifier.updates)-1]
	if last.Track.URL != playlist.FileURL("/music/b.flac") || last.Position != time.Minute {
		t.Fatalf("media controls got %q at %s, want the second track at 1m0s", last.Track.URL, last.Position)
	}
}
