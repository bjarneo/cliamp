package model

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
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
			path, secs := m.ResumeState()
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

// A file that fails in the middle did not play to its end. The next track
// starts, and the listener and the log get the reason.
func TestFailedTrackIsNotAFullPlay(t *testing.T) {
	failure := errors.New("CRC-16 checksum mismatch")
	tests := []struct {
		name         string
		position     time.Duration // of 180 seconds
		err          error
		wantLog      string
		wantStatus   string
		wantScrobble bool
	}{
		{name: "failure near the start", position: 8 * time.Second, err: failure, wantLog: "stopped at 00:08", wantStatus: "Skipped A: CRC-16 checksum mismatch"},
		{name: "failure in the first half", position: 80 * time.Second, err: failure, wantLog: "stopped at 01:20", wantStatus: "Skipped the rest of A: CRC-16 checksum mismatch"},
		{name: "failure in the second half", position: 100 * time.Second, err: failure, wantLog: "stopped at 01:40", wantStatus: "Skipped the rest of A: CRC-16 checksum mismatch", wantScrobble: true},
		{name: "failure in the last seconds", position: 178 * time.Second, err: failure, wantScrobble: true},
		{name: "end without an error", position: 8 * time.Second, wantScrobble: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			readLog := readTestLog(t)
			c := newPlaybackChange()
			c.engine.position, c.engine.streamErr, c.engine.drained = tt.position, tt.err, true

			updated, _ := c.m.Update(tickMsg(time.Now()))
			m := updated.(Model)

			if got := m.playlist.Index(); got != 1 || !m.buffering {
				t.Fatalf("queue index = %d, buffering %v, want a start of the next track", got, m.buffering)
			}
			if got := readLog(); (got != "") != (tt.wantLog != "") || !strings.Contains(got, tt.wantLog) {
				t.Errorf("log = %q, want %q", got, tt.wantLog)
			}
			if m.status.text != tt.wantStatus {
				t.Errorf("status = %q, want %q", m.status.text, tt.wantStatus)
			}
			if m.rt != nil && m.rt.reports != nil {
				m.rt.reports.waitIdle(t)
			}
			if got := c.reporter.scrobbled(); (len(got) > 0) != tt.wantScrobble {
				t.Errorf("scrobbles = %v, want one: %v", got, tt.wantScrobble)
			}
		})
	}
}

// A stream that breaks in its last 3 seconds counts as played to its end, as it
// does at a gapless switch. A break at another place and a station get their
// restarts.
func TestStreamThatBreaksAtItsEndIsAFullPlay(t *testing.T) {
	song := playlist.Track{Path: "https://music.example/song.mp3", Title: "Song", Stream: true, DurationSecs: 180}
	station := playlist.Track{Path: "https://radio.example/live", Title: "Station", Stream: true, Realtime: true, DurationSecs: 180}
	next := playlist.Track{Path: "/music/next.flac", Title: "Next"}
	for _, tt := range []struct {
		name     string
		track    playlist.Track
		until    time.Duration
		length   time.Duration // the length that the engine knows
		restarts bool
	}{
		{name: "last seconds", track: song, until: 178 * time.Second, length: 3 * time.Minute},
		{name: "last seconds of a length from the metadata", track: song, until: 178 * time.Second},
		{name: "earlier", track: song, until: 170 * time.Second, length: 3 * time.Minute, restarts: true},
		{name: "after a length that is too short", track: song, until: 190 * time.Second, restarts: true},
		{name: "station", track: station, until: 178 * time.Second, restarts: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reporter := &countingReporter{}
			engine := &flakyEngine{}
			engine.seekable, engine.duration = true, tt.length
			engine.play = func(string, time.Duration) flakyPlay {
				if len(engine.playCalls) > 0 {
					return flakyPlay{}
				}
				return flakyPlay{until: tt.until, err: errors.New("unexpected EOF"), ends: true}
			}
			m := newHeadlessModel(t, engine, []provider.Entry{{Key: "p", Name: "P", Provider: reporter}}, tt.track, next)
			playFor(t, &m, 40)
			m.rt.reports.waitIdle(t)

			starts, scrobbles := []string{tt.track.Path, next.Path}, 1
			if tt.restarts {
				starts, scrobbles = []string{tt.track.Path, tt.track.Path}, 0
			}
			if !slices.Equal(engine.playCalls, starts) {
				t.Errorf("starts = %v, want %v", engine.playCalls, starts)
			}
			if got := reporter.scrobbled(); len(got) != scrobbles {
				t.Errorf("scrobbles = %v, want %d", got, scrobbles)
			}
		})
	}
}

// yt-dlp can exit with an error after it sent all the audio. Without a length,
// cliamp cannot tell this from a page that breaks in its middle, and a restart
// would play the page from 0:00. So only a page without audio starts again.
func TestPageWithoutALengthIsNotRepeated(t *testing.T) {
	page := playlist.Track{Path: "https://soundcloud.com/artist/page", Artist: "Artist", Title: "Page", Stream: true}
	song := playlist.Track{Path: "https://music.example/song.mp3", Title: "Song", Stream: true, DurationSecs: 180}
	broadcast := page
	broadcast.Realtime = true
	for _, tt := range []struct {
		name     string
		queue    []playlist.Track
		repeat   playlist.RepeatMode
		until    time.Duration
		restarts bool
		status   string
	}{
		{name: "last page", queue: []playlist.Track{page}, until: 14 * time.Second, status: "Skipped the rest of Artist - Page: HTTP Error 503"},
		{name: "a song follows", queue: []playlist.Track{page, song}, until: 14 * time.Second, status: "Skipped the rest of Artist - Page: HTTP Error 503"},
		{name: "short page with repeat all", queue: []playlist.Track{page}, repeat: playlist.RepeatAll, until: 4 * time.Second},
		{name: "page without audio", queue: []playlist.Track{page, song}, restarts: true},
		{name: "live page", queue: []playlist.Track{broadcast, song}, until: 14 * time.Second, restarts: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &flakyEngine{}
			engine.play = func(path string, _ time.Duration) flakyPlay {
				if path == song.Path {
					return flakyPlay{}
				}
				return flakyPlay{until: tt.until, err: errors.New("yt-dlp: [soundcloud] 1: HTTP Error 503"), ends: true}
			}
			m := newHeadlessModel(t, engine, nil, tt.queue...)
			m.playlist.SetRepeat(tt.repeat)
			playFor(t, &m, 5)

			restarts := startsOf(engine.playCalls, page.Path) - 1
			if tt.restarts != (restarts > 0) {
				t.Fatalf("restarts = %d, want a restart: %v", restarts, tt.restarts)
			}
			if tt.restarts {
				return
			}
			if m.status.text != tt.status || m.playlist.Index() != len(tt.queue)-1 || engine.playing != (len(tt.queue) > 1) {
				t.Fatalf("status = %q, index = %d, playing = %v, want the end of the page", m.status.text, m.playlist.Index(), engine.playing)
			}
		})
	}
}

// Repeat starts a file again after its end. A file that fails in its first
// seconds would then start again and again, so playback stops.
func TestRepeatStopsOnAFileThatFailsAtOnce(t *testing.T) {
	engine := &flakyEngine{}
	engine.play = func(string, time.Duration) flakyPlay {
		return flakyPlay{until: 4 * time.Second, err: errors.New("unexpected EOF"), ends: true}
	}
	m := newHeadlessModel(t, engine, nil, playlist.Track{Path: "/music/bad.flac", Title: "Bad", DurationSecs: 180})
	m.playlist.SetRepeat(playlist.RepeatAll)
	playFor(t, &m, 30)
	if len(engine.playCalls) != 1 || engine.playing {
		t.Errorf("starts = %d, playing = %v, want 1 start and a stop", len(engine.playCalls), engine.playing)
	}
	if m.err == nil || !strings.Contains(m.err.Error(), "unexpected EOF") {
		t.Errorf("error = %v, want the reason", m.err)
	}
}

// The stream check waits for the end of a seek. A stream that fails in that
// time also waits, and connects again after it.
func TestFailedStreamWaitsForTheSeekGrace(t *testing.T) {
	engine := &playbackFakeEngine{playing: true, drained: true, position: time.Minute, duration: time.Hour, streamErr: errors.New("unexpected EOF")}
	m := startedModel(engine, playlist.Track{Path: "https://cdn.example.com/ep.mp3", Stream: true}, playlist.Track{Path: "/music/next.flac"})
	m.seek.grace = 10
	now := time.Now()
	updated, _ := m.Update(tickMsg(now))
	m = updated.(Model)
	if m.playlist.Index() != 0 || !m.reconnect.at.IsZero() {
		t.Fatalf("queue index = %d, reconnect at %v during the grace time, want the stream to wait", m.playlist.Index(), m.reconnect.at)
	}
	updated, _ = m.Update(tickMsg(now.Add(time.Second)))
	m = updated.(Model)
	if m.playlist.Index() != 0 || m.reconnect.at.IsZero() {
		t.Fatalf("queue index = %d, reconnect at %v after the grace time, want a reconnect", m.playlist.Index(), m.reconnect.at)
	}
}
