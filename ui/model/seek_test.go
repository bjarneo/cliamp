package model

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/ui"
)

func TestSetSeekStepLarge(t *testing.T) {
	t.Run("sets positive value", func(t *testing.T) {
		m := Model{}
		m.SetSeekStepLarge(45 * time.Second)
		if got, want := m.seekStepLarge, 45*time.Second; got != want {
			t.Fatalf("seekStepLarge = %v, want %v", got, want)
		}
	})

	t.Run("resets non-positive to default", func(t *testing.T) {
		tests := []time.Duration{0, -5 * time.Second}
		for _, in := range tests {
			m := Model{}
			m.SetSeekStepLarge(in)
			if got, want := m.seekStepLarge, 30*time.Second; got != want {
				t.Fatalf("SetSeekStepLarge(%v): seekStepLarge = %v, want %v", in, got, want)
			}
		}
	})

	t.Run("clamps too-small positive value", func(t *testing.T) {
		m := Model{}
		m.SetSeekStepLarge(5 * time.Second)
		if got, want := m.seekStepLarge, 6*time.Second; got != want {
			t.Fatalf("seekStepLarge = %v, want %v", got, want)
		}
	})
}

// streamSeekModel returns a model playing a seekable stream track, the shape
// that routes seeks through the debounce path.
func streamSeekModel(eng *playbackFakeEngine) Model {
	m := Model{player: eng, playlist: playlist.New()}
	m.setPlaybackTrack(playlist.Track{Path: "https://nav/stream", Stream: true})
	return m
}

func TestStreamSeekDebounceSumsPresses(t *testing.T) {
	eng := &playbackFakeEngine{playing: true, seekable: true, duration: time.Hour}
	m := streamSeekModel(eng)

	for range 3 {
		if cmd := m.doSeek(5 * time.Second); cmd != nil {
			t.Fatal("doSeek returned a command, want the seek debounced")
		}
	}
	if len(eng.seekCalls) != 0 {
		t.Fatalf("Seek calls during debounce = %d, want 0", len(eng.seekCalls))
	}

	cmd := m.tickSeek(time.Duration(seekDebounceTicks) * ui.TickFast)
	if cmd == nil {
		t.Fatal("tickSeek returned nil, want the summed seek to fire")
	}
	if msg := cmd(); msg.(seekTickMsg).target != 15*time.Second {
		t.Fatalf("seek target = %v, want 15s", msg.(seekTickMsg).target)
	}
	if len(eng.seekCalls) != 1 || eng.seekCalls[0] != 15*time.Second {
		t.Fatalf("Seek calls = %v, want one 15s seek", eng.seekCalls)
	}
}

// A decoder restart can outlast the debounce window. The seek queued meanwhile
// must wait for the running one, or the two restarts race and the older target
// wins.
func TestStreamSeekWaitsForRunningSeek(t *testing.T) {
	eng := &playbackFakeEngine{playing: true, seekable: true, duration: time.Hour}
	m := streamSeekModel(eng)

	m.doSeek(10 * time.Second)
	first := m.tickSeek(time.Duration(seekDebounceTicks) * ui.TickFast)
	if first == nil {
		t.Fatal("tickSeek returned nil, want the first seek to fire")
	}

	// Second burst lands while the first restart is still running.
	m.doSeek(20 * time.Second)
	if cmd := m.tickSeek(time.Duration(seekDebounceTicks) * ui.TickFast); cmd != nil {
		t.Fatal("tickSeek returned a command, want the seek deferred until the first completes")
	}
	if len(eng.seekCalls) != 0 {
		t.Fatalf("Seek calls before the first seek runs = %v, want none", eng.seekCalls)
	}

	msg := first()
	eng.position = 10 * time.Second // the first restart landed
	updated, cmd := m.Update(msg)
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("Update returned nil, want the deferred seek to fire")
	}
	cmd()

	if len(eng.seekCalls) != 2 {
		t.Fatalf("Seek calls = %v, want the first and the deferred seek", eng.seekCalls)
	}
	if got := eng.seekCalls[0] + eng.seekCalls[1]; got != 30*time.Second {
		t.Fatalf("final position = %v, want the latest target 30s", got)
	}
	if !m.seek.active {
		t.Fatal("seek.active = false, want the seek still marked active")
	}
}

// A seek in a local M4A or Opus file starts ffmpeg, which is slower than the
// repeat of a held key. The first press seeks at once, in a command. The
// presses that follow while it runs make one more seek.
func TestHeldSeekKeyInALocalFFmpegFile(t *testing.T) {
	eng := &changeEngine{playbackFakeEngine{playing: true, seekable: true, seekStartsDecoder: true, position: time.Minute, duration: time.Hour}}
	m := startedModel(eng, playlist.Track{Path: "/music/song.m4a"})

	seek := m.handleKey(tea.KeyPressMsg{Code: tea.KeyRight})
	if seek == nil {
		t.Fatal("the first press started no seek")
	}
	for range 9 {
		if cmd := m.handleKey(tea.KeyPressMsg{Code: tea.KeyRight}); cmd != nil {
			t.Fatal("a press during the seek started another seek")
		}
	}
	if len(eng.seekCalls) != 0 {
		t.Fatalf("seeks inside the key handler = %v, want none", eng.seekCalls)
	}
	for seek != nil {
		msg, ok := seek().(seekTickMsg)
		if !ok {
			break
		}
		updated, next := m.Update(msg)
		m, seek = updated.(Model), next
	}

	if want := []time.Duration{5 * time.Second, 45 * time.Second}; !slices.Equal(eng.seekCalls, want) {
		t.Errorf("seeks = %v, want %v", eng.seekCalls, want)
	}
	if eng.position != 110*time.Second || m.seek.active {
		t.Errorf("position = %v, seek active %v, want 1m50s and no active seek", eng.position, m.seek.active)
	}
}

// The seek to a resume position in such a file also runs in a command.
func TestResumeSeekInALocalFFmpegFile(t *testing.T) {
	eng := &changeEngine{playbackFakeEngine{playing: true, seekable: true, seekStartsDecoder: true, duration: time.Hour}}
	m := startedModel(eng, playlist.Track{Path: "/music/song.m4a"})
	m.SetResume("/music/song.m4a", 300)

	seek := m.applyResume()
	if seek == nil || len(eng.seekCalls) != 0 {
		t.Fatalf("resume command %v, seeks inside applyResume = %v, want a command and no seek", seek != nil, eng.seekCalls)
	}
	updated, _ := m.Update(seek())
	m = updated.(Model)
	if eng.position != 5*time.Minute || m.seek.active || m.resume.path != "" {
		t.Fatalf("position = %v, seek active %v, hint %q, want 5m0s and no hint", eng.position, m.seek.active, m.resume.path)
	}
}

// A seek that completes after the track changed says nothing about the new
// track, so its completion must not touch the new track's seek state.
func TestStaleSeekCompletionIgnored(t *testing.T) {
	eng := &playbackFakeEngine{playing: true, seekable: true, duration: time.Hour}
	m := streamSeekModel(eng)

	m.doSeek(10 * time.Second)
	stale := m.tickSeek(time.Duration(seekDebounceTicks) * ui.TickFast)
	if stale == nil {
		t.Fatal("tickSeek returned nil, want the seek to fire")
	}
	msg := stale()

	// The track changes while that seek is still running.
	m.beginPlaybackTrack(playlist.Track{Path: "https://nav/other", Stream: true})
	m.seek.active = true
	m.seek.targetPos = 42 * time.Second

	updated, cmd := m.Update(msg)
	m = updated.(Model)
	if cmd != nil {
		t.Fatal("Update returned a command for a stale completion, want none")
	}
	if !m.seek.active || m.seek.targetPos != 42*time.Second {
		t.Fatalf("new track seek state = active:%v target:%v, want it untouched", m.seek.active, m.seek.targetPos)
	}

	// The new track can still seek: the stale seek must not have left it blocked.
	if cmd := m.seekAbsolute(60 * time.Second); cmd == nil {
		t.Fatal("seekAbsolute returned nil, want the new track's seek to fire")
	}
}

// The resume marker rides on one seek only. If a newer target chains onto it,
// the marker must still be spent, or a later restart seeks back to it.
func TestChainedSeekConsumesResumeMarker(t *testing.T) {
	eng := &playbackFakeEngine{playing: true, seekable: true, duration: time.Hour}
	m := streamSeekModel(eng)
	m.resume.path = "https://nav/stream"
	m.resume.secs = 300

	resumeSeek := m.seekCmd(300*time.Second, true)
	m.seek.active = true
	m.seek.inFlight = true

	// A newer seek arrives while the resume seek is running.
	m.doSeek(30 * time.Second)
	m.tickSeek(time.Duration(seekDebounceTicks) * ui.TickFast)
	if !m.seek.pending {
		t.Fatal("seek.pending = false, want the newer target queued")
	}

	updated, cmd := m.Update(resumeSeek())
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("Update returned nil, want the chained seek to fire")
	}
	if m.resume.path != "" || m.resume.secs != 0 {
		t.Fatalf("resume state = %q/%ds, want it consumed", m.resume.path, m.resume.secs)
	}
}

// A failed seek must not swallow the target the user queued behind it.
func TestPendingSeekSurvivesFailedSeek(t *testing.T) {
	eng := &playbackFakeEngine{playing: true, seekable: true, duration: time.Hour}
	m := streamSeekModel(eng)

	m.doSeek(10 * time.Second)
	first := m.tickSeek(time.Duration(seekDebounceTicks) * ui.TickFast)
	if first == nil {
		t.Fatal("tickSeek returned nil, want the first seek to fire")
	}
	first()

	m.doSeek(20 * time.Second)
	m.tickSeek(time.Duration(seekDebounceTicks) * ui.TickFast)
	if !m.seek.pending {
		t.Fatal("seek.pending = false, want the newer target queued")
	}

	failed := seekTickMsg{err: errors.New("ffmpeg restart failed"), target: 10 * time.Second, gen: m.seek.gen}
	updated, cmd := m.Update(failed)
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("Update returned nil after a failed seek, want the queued target to fire")
	}
	cmd()
	if len(eng.seekCalls) != 2 {
		t.Fatalf("Seek calls = %v, want the failed seek and the queued one", eng.seekCalls)
	}
}

// A key replaces the target of a seek in flight, and the timer starts the next
// seek. The replaced seek ends at once and must report nothing.
func TestReplacedSeekReportsNothing(t *testing.T) {
	for _, tt := range []struct {
		name   string
		err    error
		resume bool
	}{
		{name: "lands"},
		{name: "fails", err: errors.New("yt-dlp restart failed")},
		{name: "resume", resume: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			eng := &playbackFakeEngine{
				playing: true, paused: true, ytdlSeek: true, seekable: true,
				position: time.Minute, duration: time.Hour,
			}
			m := streamSeekModel(eng)
			m.seek.unpause = true
			if tt.resume {
				m.resume.path, m.resume.secs = m.playingTrack.Path, 300
			}
			debounce := time.Duration(seekDebounceTicks) * ui.TickFast

			m.doSeek(10 * time.Second)
			if m.tickSeek(debounce) == nil {
				t.Fatal("the first seek did not start")
			}
			m.doSeek(10 * time.Second)
			target := m.seek.targetPos
			if cmd := m.handleSeekTick(seekTickMsg{err: tt.err, resume: tt.resume, gen: m.seek.gen}); cmd != nil {
				t.Error("the replaced seek started a command")
			}
			if text := m.status.text; text != "" {
				t.Errorf("status = %q, want none", text)
			}
			if !eng.paused || !m.seek.unpause {
				t.Error("the replaced seek ended the pause")
			}
			if !m.seek.active || m.seek.targetPos != target {
				t.Errorf("seek = %v to %v, want an active seek to %v", m.seek.active, m.seek.targetPos, target)
			}
			if m.resume.path != "" || m.resume.secs != 0 {
				t.Errorf("resume = %q at %d s, want it consumed", m.resume.path, m.resume.secs)
			}

			next := m.tickSeek(debounce)
			if next == nil {
				t.Fatal("the timer did not start the next seek")
			}
			m.handleSeekTick(next().(seekTickMsg))
			if m.seek.active || eng.paused {
				t.Errorf("after the next seek: active = %v, paused = %v, want neither", m.seek.active, eng.paused)
			}
		})
	}
}

// TestSeekBarPlayheadTracksProgress checks that the bar keeps the panel width,
// carries a head everywhere but the very end, and never moves backwards.
func TestSeekBarPlayheadTracksProgress(t *testing.T) {
	const width = 40
	// recomputeLayout inside the constructor sets the panel width, so pin the
	// bar width after the model exists.
	m := newLayoutTestModel(80, 24)
	m.layout.panelWidth = width

	m.cachedDur = time.Duration(width) * time.Second

	prevFilled := -1
	for step := 0; step < width; step++ {
		m.cachedPos = time.Duration(step) * time.Second
		bar := ansi.Strip(m.renderSeekBar())

		if got := lipgloss.Width(bar); got != width {
			t.Fatalf("step %d: bar width = %d, want %d: %q", step, got, width, bar)
		}
		if got := strings.Count(bar, seekHeadGlyph); got != 1 {
			t.Fatalf("step %d: head count = %d, want 1: %q", step, got, bar)
		}
		filled := strings.Count(bar, seekFillGlyph)
		if filled != step {
			t.Fatalf("step %d: played cells = %d, want %d: %q", step, filled, step, bar)
		}
		if filled < prevFilled {
			t.Fatalf("step %d: fill went backwards, %d after %d", step, filled, prevFilled)
		}
		prevFilled = filled
	}

	// At the end the bar is simply full: there is no cell left for the head.
	m.cachedPos = m.cachedDur
	if got, want := ansi.Strip(m.renderSeekBar()), strings.Repeat(seekFillGlyph, width); got != want {
		t.Fatalf("bar at end = %q, want %q", got, want)
	}
}

// TestSeekBarSeparatesFillFromRemainder checks that played and unplayed cells
// use different glyphs, so the bar is readable without relying on color.
func TestSeekBarSeparatesFillFromRemainder(t *testing.T) {
	if seekFillGlyph == seekEmptyGlyph {
		t.Fatal("fill and remainder glyphs must differ")
	}
	m := newLayoutTestModel(80, 24)
	m.layout.panelWidth = 20

	m.cachedDur = 100 * time.Second
	m.cachedPos = 50 * time.Second

	bar := ansi.Strip(m.renderSeekBar())
	for _, want := range []string{seekFillGlyph, seekHeadGlyph, seekEmptyGlyph} {
		if !strings.Contains(bar, want) {
			t.Fatalf("half-played bar should show %q: %q", want, bar)
		}
	}
}

// A stop drops a seek that waits for its debounce or still runs. The seek
// does not land on the stopped player, and the media controls get no
// Seeked signal.
func TestStopDropsASeek(t *testing.T) {
	for _, tc := range []struct {
		name string
		seek func(m *Model) tea.Cmd
	}{
		{name: "debounced key seek", seek: func(m *Model) tea.Cmd {
			return m.handleKey(tea.KeyPressMsg{Code: tea.KeyRight})
		}},
		{name: "running seek", seek: func(m *Model) tea.Cmd {
			updated, cmd := m.Update(playback.SetPositionMsg{Position: time.Minute})
			*m = updated.(Model)
			return cmd
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := &playbackFakeEngine{playing: true, seekable: true, duration: time.Hour, position: 10 * time.Second}
			m := streamSeekModel(eng)
			notifier := &fakeNotifier{}
			m.notifier = notifier
			cmd := tc.seek(&m)

			updated, _ := m.Update(playback.StopMsg{})
			m = updated.(Model)
			if m.seek.active || m.seek.inFlight || m.seek.pending || m.seek.timer != 0 {
				t.Fatalf("seek state after the stop = %+v, want none", m.seek)
			}
			if tick := m.tickSeek(time.Duration(seekDebounceTicks) * ui.TickFast); tick != nil {
				cmd = tick
			}
			if cmd != nil {
				if msg, ok := cmd().(seekTickMsg); ok {
					updated, _ = m.Update(msg)
					m = updated.(Model)
				}
			}
			if len(notifier.seeked) != 0 {
				t.Fatalf("Seeked signals = %v, want none after the stop", notifier.seeked)
			}
		})
	}
}

// A seek that fails in place says so, as a seek that restarts a decoder does.
func TestFailedSeekInPlaceShowsTheError(t *testing.T) {
	const want = "Seek failed; playback continues from the previous position: decoder failed"
	for _, tt := range []struct {
		name string
		msg  tea.Msg
	}{
		{name: "arrow key", msg: tea.KeyPressMsg{Code: tea.KeyRight}},
		{name: "previous track key", msg: tea.KeyPressMsg{Code: '<', Text: "<"}},
		{name: "relative seek of a media control", msg: playback.SeekMsg{Offset: 5 * time.Second}},
		{name: "position of a media control", msg: playback.SetPositionMsg{Position: time.Minute}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			eng := &playbackFakeEngine{playing: true, seekable: true, position: 20 * time.Second, duration: time.Hour, seekErr: errors.New("decoder failed")}
			m := startedModel(eng, playlist.Track{Path: "/music/song.flac"})
			updated, _ := m.Update(tt.msg)
			if got := updated.(Model).status.text; got != want || len(eng.seekCalls) != 1 {
				t.Fatalf("status after %d seeks = %q, want %q", len(eng.seekCalls), got, want)
			}
		})
	}
}
