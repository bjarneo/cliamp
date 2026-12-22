package model

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/ui"
)

// startedModel returns a Model that plays the first of tracks on engine.
func startedModel(engine player.Engine, tracks ...playlist.Track) Model {
	pl := playlist.New()
	pl.Replace(tracks)
	pl.SetIndex(0)
	m := Model{player: engine, playlist: pl, vis: ui.NewVisualizer(float64(engine.SampleRate()))}
	m.SetVisualizer("none")
	startedPlaybackTrack(&m, tracks[0])
	return m
}

// readTestLog sends the log to a file until the test ends, and returns a
// function that reads it.
func readTestLog(t *testing.T) func() string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cliamp.log")
	closeLog, err := applog.Init(path, applog.LevelWarn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeLog() })
	return func() string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return string(data)
	}
}

// A lost audio output stops playback with one log line and an error that asks
// for a restart. A reconnect cannot bring the sound back. The exit save still
// gets the position, so the track continues there after the restart.
func TestLostOutputStopsPlayback(t *testing.T) {
	lost := fmt.Errorf("%w: No such device", player.ErrOutputLost)
	next := playlist.Track{Path: "/music/next.flac"}
	tests := []struct {
		name     string
		track    playlist.Track
		wantSecs int // the position that the exit save gets
	}{
		{"local file", playlist.Track{Path: "/music/song.flac"}, 42},
		{"podcast episode", playlist.Track{Path: "https://cdn.example.com/ep.mp3", Stream: true, DurationSecs: 3600}, 42},
		{"yt-dlp page", playlist.Track{Path: "https://www.youtube.com/watch?v=a", Stream: true, DurationSecs: 3600}, 0},
		{"radio station", playlist.Track{Path: "https://radio.example.com/live", Stream: true, Realtime: true}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			readLog := readTestLog(t)
			engine := &playbackFakeEngine{playing: true, seekable: true, position: 42 * time.Second, duration: time.Hour}
			m := startedModel(engine, tt.track, next)
			engine.streamErr = lost

			now := time.Now()
			for i := range 3 {
				updated, _ := m.Update(tickMsg(now.Add(time.Duration(i) * ui.TickFast)))
				m = updated.(Model)
			}

			if engine.playing || engine.stopCalls != 1 {
				t.Fatalf("playing = %v after %d stops, want one stop", engine.playing, engine.stopCalls)
			}
			if !errors.Is(m.err, player.ErrOutputLost) {
				t.Fatalf("err = %v, want ErrOutputLost", m.err)
			}
			if !m.reconnect.at.IsZero() || len(engine.playCalls) != 0 {
				t.Fatalf("reconnect at %v, starts %v, want no restart", m.reconnect.at, engine.playCalls)
			}
			if got := strings.Count(readLog(), "audio output lost"); got != 1 {
				t.Fatalf("log lines of the lost output = %d, want 1:\n%s", got, readLog())
			}

			m.quit()
			path, secs, _ := m.ResumeState()
			if secs != tt.wantSecs || (secs > 0 && path != tt.track.Path) {
				t.Fatalf("exit resume = (%q, %d), want %d seconds of the track", path, secs, tt.wantSecs)
			}
		})
	}
}

// The player refuses each start on a lost output. The Model must show that
// error and must not retry, also when the start was a reconnect.
func TestStartOnLostOutputIsNotRetried(t *testing.T) {
	lost := fmt.Errorf("%w: No such device", player.ErrOutputLost)
	for _, attempts := range []int{0, 2} {
		t.Run(fmt.Sprintf("%d reconnect attempts", attempts), func(t *testing.T) {
			engine := &playbackFakeEngine{playErr: lost, streamErr: lost}
			m := startedModel(engine, playlist.Track{Path: "https://cdn.example.com/ep.mp3", Stream: true, DurationSecs: 3600})
			cmd := m.playCurrentTrack()
			m.reconnect.attempts = attempts

			settlePlay(t, &m, cmd)

			if m.buffering || engine.playing {
				t.Fatalf("buffering = %v, playing = %v, want a stopped player", m.buffering, engine.playing)
			}
			if !m.reconnect.at.IsZero() {
				t.Fatalf("reconnect at %v, want none", m.reconnect.at)
			}
			if !errors.Is(m.err, player.ErrOutputLost) {
				t.Fatalf("err = %v, want ErrOutputLost", m.err)
			}
		})
	}
}
