package model

import (
	"fmt"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/ui"
)

// TestStreamSeekEntryPoints checks that each way to seek a seekable stream
// restarts its decoder in a command, never in Update. A seek key waits for
// the debounce. The command seeks to the target from the position that the
// player reports when the command runs.
func TestStreamSeekEntryPoints(t *testing.T) {
	cases := []struct {
		name       string
		initialPos time.Duration
		settlePos  time.Duration
		want       time.Duration
		invoke     func(*Model) tea.Cmd
		check      func(*testing.T, *Model)
	}{
		{
			name:       "right key",
			initialPos: 3 * time.Second,
			settlePos:  5 * time.Second,
			want:       3 * time.Second,
			invoke: func(m *Model) tea.Cmd {
				return m.handleKey(tea.KeyPressMsg{Code: tea.KeyRight})
			},
		},
		{
			name:       "set position update",
			initialPos: 3 * time.Second,
			settlePos:  5 * time.Second,
			want:       5 * time.Second,
			invoke: func(m *Model) tea.Cmd {
				updated, cmd := m.Update(playback.SetPositionMsg{Position: 10 * time.Second})
				*m = updated.(Model)
				return cmd
			},
		},
		{
			name:       "jump enter",
			initialPos: 3 * time.Second,
			settlePos:  5 * time.Second,
			want:       5 * time.Second,
			invoke: func(m *Model) tea.Cmd {
				m.jump.active = true
				m.jump.input = "10"
				return m.handleJumpKey(tea.KeyPressMsg{Code: tea.KeyEnter})
			},
			check: func(t *testing.T, m *Model) {
				t.Helper()
				if m.jump.active {
					t.Fatal("jump mode remained active after enter")
				}
				if m.jump.input != "" {
					t.Fatalf("jump input = %q, want empty", m.jump.input)
				}
			},
		},
		{
			name:       "seek message",
			initialPos: 3 * time.Second,
			settlePos:  5 * time.Second,
			want:       2 * time.Second,
			invoke: func(m *Model) tea.Cmd {
				updated, cmd := m.Update(playback.SeekMsg{Offset: 4 * time.Second})
				*m = updated.(Model)
				return cmd
			},
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			eng := &playbackFakeEngine{playing: true, seekable: true, duration: time.Hour, position: tt.initialPos}
			m := streamSeekModel(eng)

			cmd := tt.invoke(&m)
			if tt.check != nil {
				tt.check(t, &m)
			}
			if cmd == nil {
				cmd = m.tickSeek(time.Duration(seekDebounceTicks) * ui.TickFast)
			}
			if len(eng.seekCalls) != 0 {
				t.Fatalf("Seek calls in Update = %v, want none", eng.seekCalls)
			}
			if cmd == nil {
				t.Fatal("no seek command, want the seek to run in a command")
			}

			eng.position = tt.settlePos
			if _, ok := cmd().(seekTickMsg); !ok {
				t.Fatal("seek command did not return seekTickMsg")
			}
			if len(eng.seekCalls) != 1 || eng.seekCalls[0] != tt.want {
				t.Fatalf("Seek calls = %v, want [%v]", eng.seekCalls, tt.want)
			}
		})
	}
}

// The player holds the old track until the next one starts. A seek in that time
// must not move the old track, and must not land in the new one.
func TestSeekWaitsForTheTrackThatBuffers(t *testing.T) {
	key := func(k tea.KeyPressMsg) func(*Model) tea.Cmd {
		return func(m *Model) tea.Cmd { return m.handleKey(k) }
	}
	message := func(msg tea.Msg) func(*Model) tea.Cmd {
		return func(m *Model) tea.Cmd {
			updated, _ := m.Update(msg)
			*m = updated.(Model)
			return nil // the ticks and reports of Update are no seek
		}
	}
	for _, tt := range []struct {
		name   string
		invoke func(*Model) tea.Cmd
	}{
		{"right", key(tea.KeyPressMsg{Code: tea.KeyRight})},
		{"left", key(tea.KeyPressMsg{Code: tea.KeyLeft})},
		{"shift+right", key(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})},
		{"5j", func(m *Model) tea.Cmd {
			m.handleKey(tea.KeyPressMsg{Code: '5', Text: "5"})
			return m.handleKey(tea.KeyPressMsg{Code: 'j', Text: "j"})
		}},
		{"media control seek", message(playback.SeekMsg{Offset: 4 * time.Second})},
		{"media control position", message(playback.SetPositionMsg{Position: 10 * time.Second})},
		{"jump prompt", func(m *Model) tea.Cmd {
			m.jump.active = true
			m.jump.input = "10"
			cmd := m.handleJumpKey(tea.KeyPressMsg{Code: tea.KeyEnter})
			if !m.jump.active || m.jump.err == "" {
				t.Error("the jump prompt closed without a reason")
			}
			return cmd
		}},
	} {
		for _, stream := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, stream %v", tt.name, stream), func(t *testing.T) {
				eng := &playbackFakeEngine{playing: true, seekable: true, position: 3 * time.Minute, duration: time.Hour}
				m := streamSeekModel(eng)
				m.vis = ui.NewVisualizer(float64(eng.SampleRate()))
				m.setPlaybackTrack(playlist.Track{Path: "https://nav/next", Stream: stream})
				m.buffering = true

				if cmd := tt.invoke(&m); cmd != nil {
					t.Error("got a command, want none")
				}
				if len(eng.seekCalls) != 0 {
					t.Errorf("seeks in the old track: %v", eng.seekCalls)
				}
				m.buffering = false // the next track starts
				if cmd := m.tickSeek(seekDebounceTicks * ui.TickFast); cmd != nil || m.seek.active {
					t.Errorf("the seek reached the next track, target %v", m.seek.targetPos)
				}
			})
		}
	}
}
