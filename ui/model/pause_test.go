package model

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

func TestShouldReconnectOnUnpause(t *testing.T) {
	tests := []struct {
		name  string
		track playlist.Track
		idx   int
		pause time.Duration
		want  bool
	}{
		{
			name: "live http stream reconnects",
			track: playlist.Track{
				Path:     "https://radio.example.com/stream",
				Stream:   true,
				Realtime: true,
			},
			idx:  0,
			want: true,
		},
		{
			name: "short-paused yt-dlp stream does not reconnect",
			track: playlist.Track{
				Path:   "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
				Stream: true,
			},
			idx:   0,
			pause: ytdlReconnectPauseThreshold - time.Second,
			want:  false,
		},
		{
			name: "long-paused yt-dlp stream reconnects",
			track: playlist.Track{
				Path:   "https://music.youtube.com/watch?v=dQw4w9WgXcQ",
				Stream: true,
			},
			idx:   0,
			pause: ytdlReconnectPauseThreshold,
			want:  true,
		},
		{
			name: "invalid current index does not reconnect",
			track: playlist.Track{
				Path:     "https://radio.example.com/stream",
				Stream:   true,
				Realtime: true,
			},
			idx:  -1,
			want: false,
		},
		{
			name: "known duration live stream still reconnects",
			track: playlist.Track{
				Path:         "https://radio.example.com/show.mp3",
				Stream:       true,
				Realtime:     true,
				DurationSecs: 120,
			},
			idx:  0,
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldReconnectOnUnpause(tt.track, tt.idx, tt.pause); got != tt.want {
				t.Fatalf("shouldReconnectOnUnpause(...) = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTogglePlayPauseRestartsRuntimeLiveStationInPlace(t *testing.T) {
	player := &playbackFakeEngine{playing: true, paused: true, live: true}
	p := playlist.New()
	p.Add(
		playlist.Track{Title: "One", Path: "https://radio.example.com/one", Stream: true},
		playlist.Track{Title: "Two", Path: "https://radio.example.com/two", Stream: true},
		playlist.Track{Title: "Three", Path: "https://radio.example.com/three", Stream: true},
	)
	p.SetIndex(1)
	m := Model{player: player, playlist: p}

	cmd := m.togglePlayPause()
	if cmd == nil {
		t.Fatal("togglePlayPause() returned nil, want current-station restart command")
	}
	if got := p.Index(); got != 1 {
		t.Fatalf("playlist index = %d, want current station 1", got)
	}
	if player.stopCalls != 1 {
		t.Fatalf("Stop calls = %d, want 1 before reconnect", player.stopCalls)
	}
	if !m.buffering || m.playingTrack.Path != "https://radio.example.com/two" {
		t.Fatalf("restart state = buffering %v, track %q; want station two buffering", m.buffering, m.playingTrack.Path)
	}
}

// A flagged yt-dlp track whose player reports a duration is a finished
// recording: a short pause resumes it instead of reconnecting.
func TestTogglePlayPauseYTDLLiveFlagFollowsPlayerDuration(t *testing.T) {
	tests := []struct {
		name         string
		duration     time.Duration
		wantResume   bool
		wantSeekYTDL int
	}{
		{name: "still live reconnects", wantSeekYTDL: 1},
		{name: "finished recording resumes", duration: 90 * time.Minute, wantResume: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			player := &playbackFakeEngine{playing: true, paused: true, ytdlSeek: true, duration: tt.duration}
			p := playlist.New()
			p.Add(playlist.Track{Title: "Live", Path: "https://music.youtube.com/watch?v=live1", Stream: true, Realtime: true})
			p.SetIndex(0)
			m := Model{player: player, playlist: p, pausedAt: time.Now().Add(-time.Second)}

			cmd := m.togglePlayPause()
			if cmd != nil {
				cmd()
			}

			if got := len(player.seekYTDLCalls); got != tt.wantSeekYTDL {
				t.Fatalf("SeekYTDL calls = %d, want %d", got, tt.wantSeekYTDL)
			}
			if tt.wantResume && player.paused {
				t.Fatal("player still paused, want buffered audio resumed")
			}
		})
	}
}

// sendMsg sends msg to m and returns the command that follows.
func sendMsg(m *Model, msg tea.Msg) tea.Cmd {
	updated, cmd := m.Update(msg)
	*m = updated.(Model)
	return cmd
}

// pauseInputs are the entry points that pause, with the one that resumes.
var pauseInputs = []struct {
	name          string
	pause, resume func(t *testing.T) tea.Msg
}{
	{
		name:   "media controls pause and play",
		pause:  func(*testing.T) tea.Msg { return playback.PauseMsg{} },
		resume: func(*testing.T) tea.Msg { return playback.PlayMsg{} },
	},
	{
		name:   "media controls play-pause",
		pause:  func(*testing.T) tea.Msg { return playback.PlayPauseMsg{} },
		resume: func(*testing.T) tea.Msg { return playback.PlayPauseMsg{} },
	},
	{
		name:   "IPC pause and play",
		pause:  func(t *testing.T) tea.Msg { return ipcCall(t, "player.pause", ipc.Params{}) },
		resume: func(t *testing.T) tea.Msg { return ipcCall(t, "player.play", ipc.Params{}) },
	},
	{
		name:   "IPC toggle",
		pause:  func(t *testing.T) tea.Msg { return ipcCall(t, "player.toggle", ipc.Params{}) },
		resume: func(t *testing.T) tea.Msg { return ipcCall(t, "player.toggle", ipc.Params{}) },
	},
	{
		name:   "Space",
		pause:  func(*testing.T) tea.Msg { return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "} },
		resume: func(*testing.T) tea.Msg { return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "} },
	},
}

// A pause that arrives while a track loads holds the start. The track loads,
// and then it waits in pause until the user resumes.
func TestPauseWhileATrackLoadsStartsItPaused(t *testing.T) {
	song := playlist.Track{Path: "https://music.example/song.mp3", Title: "Song", Stream: true, DurationSecs: 180}
	first := playlist.Track{Path: "/music/first.flac", Title: "First", DurationSecs: 180}
	starts := []struct {
		name  string
		start func(t *testing.T, m *Model) tea.Cmd
	}{
		{name: "first start", start: func(_ *testing.T, m *Model) tea.Cmd {
			m.playlist.SetIndex(1)
			return m.playCurrentTrack()
		}},
		{name: "skip while a track plays", start: func(_ *testing.T, m *Model) tea.Cmd {
			settleStarts(m, m.playCurrentTrack())
			return sendMsg(m, playback.NextMsg{})
		}},
		{name: "skip while a track is paused", start: func(_ *testing.T, m *Model) tea.Cmd {
			settleStarts(m, m.playCurrentTrack())
			sendMsg(m, playback.PauseMsg{})
			return sendMsg(m, playback.NextMsg{})
		}},
	}
	for _, start := range starts {
		for _, input := range pauseInputs {
			t.Run(start.name+"/"+input.name, func(t *testing.T) {
				fireTicksAtOnce(t)
				engine := &headlessEngine{}
				m := newHeadlessModel(t, engine, nil, first, song)
				m.headless = false
				notifier := &fakeNotifier{}
				m.notifier = notifier
				load := start.start(t, &m)

				sendMsg(&m, input.pause(t))
				state := m.ipcState()
				if state.Player.State != "paused" || !state.Player.Buffering || state.Track == nil || state.Track.Path != song.Path {
					t.Fatalf("state while the track loads = %+v, track %+v, want paused, buffering and the song", state.Player, state.Track)
				}
				if engine.playing && !engine.paused {
					t.Fatal("the track before the song still sounds after the pause")
				}

				settleStarts(&m, load)
				state = m.ipcState()
				if !engine.playing || !engine.paused || state.Player.State != "paused" || state.Player.Buffering {
					t.Fatalf("engine playing = %v, paused = %v, state = %+v, want the loaded song in pause", engine.playing, engine.paused, state.Player)
				}
				for _, update := range notifier.updates[len(notifier.updates)-2:] {
					if update.Status != playback.StatusPaused {
						t.Fatalf("media controls got %v, want paused", update.Status)
					}
				}
				tickFor(t, &m, 30)
				if !engine.paused {
					t.Fatal("the song left the pause by itself")
				}

				calls := len(engine.playCalls)
				settleStarts(&m, sendMsg(&m, input.resume(t)))
				if !engine.playing || engine.paused || len(engine.playCalls) != calls {
					t.Fatalf("engine playing = %v, paused = %v, starts = %v, want the loaded song to play on", engine.playing, engine.paused, engine.playCalls)
				}
			})
		}
	}
}

// The engine can start a track before its result reaches Update. A pause in that
// moment stays, and a resume after it ends the pause.
func TestPauseBeforeTheResultOfAStart(t *testing.T) {
	song := playlist.Track{Path: "https://music.example/song.mp3", Title: "Song", Stream: true, DurationSecs: 180}
	for _, input := range pauseInputs {
		for _, resume := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/resume %v", input.name, resume), func(t *testing.T) {
				engine := &headlessEngine{}
				m := newHeadlessModel(t, engine, nil, song)
				m.headless = false
				result, ok := takeStreamPlayed(m.playCurrentTrack())
				if !ok || !engine.playing {
					t.Fatal("the engine did not start the song")
				}

				want := "paused"
				sendMsg(&m, input.pause(t))
				if resume {
					want = "playing"
					sendMsg(&m, input.resume(t))
				}
				settleStarts(&m, sendMsg(&m, result))
				if state := m.ipcState().Player.State; engine.paused == resume || state != want {
					t.Fatalf("engine paused = %v, state = %q, want %q", engine.paused, state, want)
				}
			})
		}
	}
}

// A resume, a start and a stop by the user each end the hold.
func TestPausedStartEndsWithTheNextAction(t *testing.T) {
	song := playlist.Track{Path: "https://music.example/song.mp3", Title: "Song", Stream: true, DurationSecs: 180}
	next := playlist.Track{Path: "https://music.example/next.mp3", Title: "Next", Stream: true, DurationSecs: 180}
	tests := []struct {
		name string
		msg  func(t *testing.T) tea.Msg
		want string // the path that plays at the end, "" when nothing does
	}{
		{name: "play", msg: func(*testing.T) tea.Msg { return playback.PlayMsg{} }, want: song.Path},
		{name: "toggle", msg: func(*testing.T) tea.Msg { return playback.PlayPauseMsg{} }, want: song.Path},
		{name: "Enter on the row that loads", msg: func(*testing.T) tea.Msg { return tea.KeyPressMsg{Code: tea.KeyEnter} }, want: song.Path},
		{name: "next", msg: func(*testing.T) tea.Msg { return playback.NextMsg{} }, want: next.Path},
		{name: "IPC queue.play", msg: func(t *testing.T) tea.Msg { return ipcCall(t, "queue.play", ipc.Params{Index: ptr(1)}) }, want: next.Path},
		{name: "stop", msg: func(*testing.T) tea.Msg { return playback.StopMsg{} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := &headlessEngine{}
			m := newHeadlessModel(t, engine, nil, song, next)
			m.headless, m.focus = false, focusPlaylist
			load := m.playCurrentTrack()
			sendMsg(&m, playback.PauseMsg{})

			follow := sendMsg(&m, tt.msg(t))
			if got := m.ipcState().Player.State; got != "stopped" {
				t.Fatalf("state = %q while the track loads, want no pause", got)
			}
			settleStarts(&m, load)
			settleStarts(&m, follow)
			if tt.want == "" {
				if engine.playing {
					t.Fatal("the song plays after the stop")
				}
				// The pause belongs to the start that the stop ended.
				settleStarts(&m, sendMsg(&m, playback.PlayMsg{}))
				tt.want = song.Path
			}
			if got, _ := m.currentPlaybackTrack(); !engine.playing || engine.paused || got.Path != tt.want {
				t.Fatalf("playing = %v, paused = %v, track = %q, want %q to play", engine.playing, engine.paused, got.Path, tt.want)
			}
		})
	}
}

// A skip while the old track is paused starts the new track with sound. The
// state then names no pause while the new track loads.
func TestSkipWhilePausedPlaysTheNextTrack(t *testing.T) {
	engine := &headlessEngine{}
	m := newHeadlessModel(t, engine, nil,
		playlist.Track{Path: "/music/first.flac", Title: "First"},
		playlist.Track{Path: "https://music.example/song.mp3", Title: "Song", Stream: true, DurationSecs: 180})
	settleStarts(&m, m.playCurrentTrack())
	sendMsg(&m, playback.PauseMsg{})

	load := sendMsg(&m, playback.NextMsg{})
	if got := m.ipcState().Player; got.State != "playing" || !got.Buffering {
		t.Fatalf("state while the next track loads = %+v, want playing and buffering", got)
	}
	settleStarts(&m, sendMsg(&m, playback.PlayMsg{}))
	settleStarts(&m, load)
	if !engine.playing || engine.paused || len(engine.playCalls) != 2 {
		t.Fatalf("playing = %v, paused = %v, starts = %v, want the next track to play", engine.playing, engine.paused, engine.playCalls)
	}
}

// A pause holds the restart of a stream that broke, also after a restart that
// failed. The resume restarts the stream at once, where it broke.
func TestPauseHoldsTheRestartOfABrokenStream(t *testing.T) {
	const path = "https://music.example/stream"
	song := playlist.Track{Path: path, Title: "Song", Stream: true, DurationSecs: 180}
	station := playlist.Track{Path: path, Title: "Station", Stream: true, Realtime: true}
	for _, track := range []playlist.Track{song, station} {
		for _, failed := range []int{0, 1} {
			for _, input := range pauseInputs {
				t.Run(fmt.Sprintf("%s after %d failed restarts/%s", track.Title, failed, input.name), func(t *testing.T) {
					engine := &flakyEngine{}
					engine.seekable = !track.Realtime
					engine.play = func(_ string, offset time.Duration) flakyPlay {
						switch n := len(engine.playCalls); {
						case n == 0:
							return flakyPlay{until: time.Minute, err: errors.New("connection reset"), ends: true}
						case n <= failed:
							return flakyPlay{refused: errors.New("connection refused")}
						}
						return flakyPlay{until: offset}
					}
					m := newHeadlessModel(t, engine, nil, track)
					m.headless = false
					fireTicksAtOnce(t)
					settleStarts(&m, m.playCurrentTrack())
					tickUntil(t, &m, 30, func() bool { return m.reconnect.attempts == failed+1 && !m.reconnect.at.IsZero() })

					sendMsg(&m, input.pause(t))
					if state := m.ipcState(); state.Player.State != "paused" || state.Track == nil || state.Track.Path != path {
						t.Fatalf("state = %+v, track %+v, want the paused stream", state.Player, state.Track)
					}
					tickFor(t, &m, 60)
					if len(engine.playCalls) != 1+failed || m.ipcState().Player.State != "paused" {
						t.Fatalf("starts = %d, state = %q, want no restart in the pause", len(engine.playCalls), m.ipcState().Player.State)
					}
					if !m.isFullyIdle() {
						t.Fatal("the tick does not slow down in the pause")
					}

					settleStarts(&m, sendMsg(&m, input.resume(t)))
					if !engine.playing || engine.paused || len(engine.playCalls) != 2+failed {
						t.Fatalf("playing = %v, paused = %v, starts = %d, want a restart at once", engine.playing, engine.paused, len(engine.playCalls))
					}
					if !track.Realtime && engine.position != time.Minute {
						t.Fatalf("position = %s, want the restart where the stream broke", engine.position)
					}
				})
			}
		}
	}
}

// A stream that breaks while it is paused waits for the resume.
func TestPausedStreamDoesNotRestart(t *testing.T) {
	engine := &flakyEngine{play: func(_ string, offset time.Duration) flakyPlay { return flakyPlay{until: offset} }}
	engine.seekable = true
	m := newHeadlessModel(t, engine, nil, playlist.Track{Path: "https://music.example/song.mp3", Title: "Song", Stream: true, DurationSecs: 180})
	playFor(t, &m, 1)
	sendMsg(&m, playback.PauseMsg{})
	engine.position, engine.streamErr, engine.drained = 30*time.Second, errors.New("connection reset"), true
	tickFor(t, &m, 60)
	if !engine.playing || !engine.paused || len(engine.playCalls) != 1 {
		t.Fatalf("playing = %v, paused = %v, starts = %d, want the stream to stay in pause", engine.playing, engine.paused, len(engine.playCalls))
	}

	sendMsg(&m, playback.PlayMsg{})
	tickFor(t, &m, 5)
	if !engine.playing || engine.paused || !slices.Equal(engine.playAtOffsets, []time.Duration{0, 30 * time.Second}) {
		t.Fatalf("playing = %v, paused = %v, offsets = %v, want a restart after the resume", engine.playing, engine.paused, engine.playAtOffsets)
	}
}

// When the track that loads does not start, the queue moves on and the next
// track waits in pause. A track that the user started stops with its error.
func TestPausedStartThatFails(t *testing.T) {
	dead := playlist.Track{Path: "/music/dead.flac", Title: "Dead"}
	next := playlist.Track{Path: "/music/next.flac", Title: "Next"}
	refused := errors.New("no such file")
	for _, tt := range []struct {
		name  string
		start func(m *Model) tea.Cmd
		state string
		path  string
	}{
		{name: "the queue moved on by itself", start: func(m *Model) tea.Cmd { return m.playFollowing(dead) }, state: "paused", path: next.Path},
		{name: "started by the user", start: func(m *Model) tea.Cmd { return m.playCurrentTrack() }, state: "stopped", path: dead.Path},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &flakyEngine{play: playsUnless(map[string]error{dead.Path: refused})}
			m := newHeadlessModel(t, engine, nil, dead, next)
			load := tt.start(&m)
			sendMsg(&m, playback.PauseMsg{})
			settleStarts(&m, load)
			if got, _ := m.currentPlaybackTrack(); m.ipcState().Player.State != tt.state || got.Path != tt.path {
				t.Fatalf("state = %q, track = %q, want %q and %q", m.ipcState().Player.State, got.Path, tt.state, tt.path)
			}
			settleStarts(&m, sendMsg(&m, playback.NextMsg{}))
			if m.ipcState().Player.State == "paused" {
				t.Fatal("the pause outlived the start that it held")
			}
		})
	}
}

// The directory lookup of a station that moved is part of the start, so the
// pause holds the new URL too.
func TestPauseHoldsAStationLookup(t *testing.T) {
	station := playlist.Track{
		Path: "https://old.example/live", Title: "Radio", Stream: true, Realtime: true,
		ProviderMeta: map[string]string{"radio.name": "Radio"},
	}
	moved := station
	moved.Path = "https://new.example/live"
	engine := &flakyEngine{play: playsUnless(map[string]error{station.Path: errors.New("http status 404")})}
	radio := &stationRefreshTestProvider{commandsTestProvider: commandsTestProvider{name: "Radio"}, next: moved}
	m := newHeadlessModel(t, engine, []provider.Entry{{Key: "radio", Name: "Radio", Provider: radio}}, station)
	lookup := settlePlay(t, &m, m.playCurrentTrack())
	sendMsg(&m, playback.PauseMsg{})
	for _, msg := range runCmd(lookup) {
		settleStarts(&m, sendMsg(&m, msg))
	}
	if got, _ := m.currentPlaybackTrack(); !engine.playing || !engine.paused || got.Path != moved.Path {
		t.Fatalf("playing = %v, paused = %v, track = %q, want the moved station in pause", engine.playing, engine.paused, got.Path)
	}
}

// The view names the pause, and the footer tells what Space does.
func TestViewShowsAPausedStart(t *testing.T) {
	m := newLayoutTestModel(100, 30)
	m.player = &playbackFakeEngine{}
	m.playlist.Replace([]playlist.Track{{Path: "https://music.example/song.mp3", Title: "Song", Stream: true, DurationSecs: 180}})
	m.playCurrentTrack()
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "Buffering...") || !strings.Contains(view, "Pause") {
		t.Fatalf("view = %s\nwant the load and the key that pauses", view)
	}
	sendMsg(&m, playback.PauseMsg{})
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "⏸ Paused") || strings.Contains(view, "Buffering...") || !strings.Contains(view, "Resume") {
		t.Fatalf("view = %s\nwant the pause and the key that resumes", view)
	}

	m.buffering = false
	m.reconnect.attempts, m.reconnect.at = 2, time.Now().Add(time.Second)
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "⏸ Paused") || strings.Contains(view, "Retry 2/5") || !strings.Contains(view, "Reconnects on resume") {
		t.Fatalf("view = %s\nwant the pause without a countdown", view)
	}
}
