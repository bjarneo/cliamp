package model

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/ui"
)

func TestSetInitialTrackSelectsRestoredContextWithoutPlayback(t *testing.T) {
	tracks := []playlist.Track{{Path: "one", Title: "One"}, {Path: "two", Title: "Two"}, {Path: "three", Title: "Three"}}
	pl := playlist.New()
	pl.Add(tracks...)
	m := Model{playlist: pl}

	m.SetInitialTrack(1)

	current, index := pl.Current()
	if index != 1 || current.Title != "Two" || m.plCursor != 1 {
		t.Fatalf("restored selection = current:%q index:%d cursor:%d", current.Title, index, m.plCursor)
	}
	if len(m.playbackContext) != 3 {
		t.Fatalf("playback context length = %d, want 3", len(m.playbackContext))
	}
}

func TestStartPosition(t *testing.T) {
	tests := []struct {
		name       string
		resumePath string
		resumeSecs int
		track      playlist.Track
		want       time.Duration
	}{
		{
			name:       "matching track",
			resumePath: "/a.flac",
			resumeSecs: 95,
			track:      playlist.Track{Path: "/a.flac"},
			want:       95 * time.Second,
		},
		{
			name:       "different track",
			resumePath: "/a.flac",
			resumeSecs: 95,
			track:      playlist.Track{Path: "/b.flac"},
		},
		{
			name:  "nothing saved",
			track: playlist.Track{Path: "/a.flac"},
		},
		{
			name:       "zero seconds",
			resumePath: "/a.flac",
			resumeSecs: 0,
			track:      playlist.Track{Path: "/a.flac"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := Model{}
			m.resume.path = tc.resumePath
			m.resume.secs = tc.resumeSecs
			if got := m.startPosition(tc.track)(); got != tc.want {
				t.Fatalf("startPosition() = %v, want %v", got, tc.want)
			}
			// applyResume clears the hint once playback starts, so a failed
			// PlayAt can still be retried at the same position.
			if again := m.startPosition(tc.track)(); again != tc.want {
				t.Errorf("second startPosition() = %v, want %v", again, tc.want)
			}
		})
	}
}

type zeroPositionProv struct {
	plainProv
	ownsTrack bool
}

func (p *zeroPositionProv) CanTrackPosition(playlist.Track) bool       { return p.ownsTrack }
func (p *zeroPositionProv) TrackPosition(playlist.Track) time.Duration { return 0 }

// A provider's 0 means "start over", so it must win over a stale startup hint
// rather than being read as "no answer".
func TestStartPositionProviderZeroWins(t *testing.T) {
	track := playlist.Track{Path: "http://example/item", Stream: true}
	m := Model{provider: &zeroPositionProv{ownsTrack: true}}
	m.resume.path = track.Path
	m.resume.secs = 95

	if got := m.startPosition(track)(); got != 0 {
		t.Errorf("startPosition() = %v, want 0", got)
	}
}

// Resolving a position must not spend the hint, so a failed PlayAt can be
// retried at the same position; applyResume clears it once playback starts.
func TestStartPositionKeepsHintUntilPlaybackStarts(t *testing.T) {
	track := playlist.Track{Path: "http://example/item", Stream: true}
	m := Model{provider: &zeroPositionProv{ownsTrack: true}}
	m.resume.path = track.Path
	m.resume.secs = 95

	m.startPosition(track)()

	if m.resume.secs != 95 {
		t.Errorf("resume.secs = %d, want 95", m.resume.secs)
	}
}

func TestStartPositionIgnoresUnrelatedPositionProvider(t *testing.T) {
	track := playlist.Track{Path: "http://example/item", Stream: true}
	m := Model{provider: &zeroPositionProv{}}
	m.resume.path = track.Path
	m.resume.secs = 95

	if got := m.startPosition(track)(); got != 95*time.Second {
		t.Errorf("startPosition() = %v, want 1m35s", got)
	}
}

type savedPositionProv struct{ plainProv }

func (p *savedPositionProv) CanTrackPosition(track playlist.Track) bool {
	return strings.HasPrefix(track.Path, "http://example/")
}
func (p *savedPositionProv) TrackPosition(playlist.Track) time.Duration { return 12 * time.Minute }

// A track that does not start at its beginning says where it starts. When the
// stream of an episode cannot seek, the track says so and the position stays.
func TestResumedTrackShowsItsPosition(t *testing.T) {
	const cannotSeek = "Couldn't resume at 12:00; playing from the start: the stream cannot seek"
	for _, tt := range []struct {
		name    string
		path    string
		hint    int  // seconds
		ignored bool // the player starts at 0 and cannot seek
		live    bool
		restart bool
		want    string
		missed  time.Duration // the position that stays
	}{
		{name: "local file", path: "/music/mix.flac", hint: 163, want: "Resumed at 02:43"},
		{name: "position of a provider", path: "http://example/episode.mp3", want: "Resumed at 12:00"},
		{name: "position of a provider, no seek", path: "http://example/episode.mp3", ignored: true, want: cannotSeek, missed: 12 * time.Minute},
		{name: "restart, no seek", path: "http://example/episode.mp3", ignored: true, restart: true, want: cannotSeek, missed: 12 * time.Minute},
		{name: "no saved position", path: "/music/mix.flac"},
		{name: "start at 0", path: "/music/mix.flac", hint: 163, ignored: true},
		{name: "station of a provider", path: "http://example/radio", ignored: true, live: true},
		{name: "station with a hint", path: "http://other/radio", hint: 163, ignored: true},
		{name: "restart of a broken stream", path: "http://other/song.mp3", hint: 163, restart: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &playbackFakeEngine{seekable: !tt.ignored, startsAtOffset: !tt.ignored, duration: time.Hour}
			prov := &savedPositionProv{}
			pl := playlist.New()
			pl.Add(playlist.Track{Path: tt.path, Title: "Mix", Stream: playlist.IsURL(tt.path), Realtime: tt.live, DurationSecs: 3600})
			m := Model{
				player: engine, playlist: pl, vis: ui.NewVisualizer(44100), provider: prov,
				providers: []provider.Entry{{Key: "stub", Name: "Plain", Provider: prov}},
			}
			m.SetResume(tt.path, tt.hint)
			start := m.playCurrentTrack()
			if tt.restart {
				m.reconnect.attempts = 1
			}
			settlePlay(t, &m, start)
			if m.status.text != tt.want {
				t.Errorf("status = %q, want %q", m.status.text, tt.want)
			}
			if m.missedStart != tt.missed {
				t.Errorf("missed start = %v, want %v", m.missedStart, tt.missed)
			}
		})
	}
}

// startProv is a progressProv that also records the position of the
// now-playing report.
type startProv struct{ progressProv }

func (p *startProv) ReportNowPlaying(_ playlist.Track, position time.Duration, _ bool) error {
	p.reports <- position
	return nil
}

// A track that cannot start at its saved position plays from the beginning.
// No store may take that low position for the place of the listener.
func TestMissedStartKeepsSavedPosition(t *testing.T) {
	const saved = 100 * time.Minute
	readLog := readTestLog(t)
	track := playlist.Track{Path: "https://cdn.example.com/ep.mp3", Title: "Episode", Stream: true, DurationSecs: 7200}
	engine := &playbackFakeEngine{seekable: true, duration: 2 * time.Hour, missedStartErr: errors.New("connection reset")}
	prov := &startProv{progressProv{reports: make(chan time.Duration, 1)}}
	pl := playlist.New()
	pl.Add(track)
	m := Model{
		player: engine, playlist: pl, vis: ui.NewVisualizer(44100), provider: prov,
		providers: []provider.Entry{{Key: "stub", Name: "Plain", Provider: prov}},
	}
	var resumeSaves []int
	m.SetResumeSaver(func(_ playlist.Track, secs int, _ []playlist.Track, _ int) { resumeSaves = append(resumeSaves, secs) })
	m.SetResume(track.Path, int(saved.Seconds()))
	nextReport := func() time.Duration {
		t.Helper()
		select {
		case position := <-prov.reports:
			return position
		case <-time.After(5 * time.Second):
			t.Fatal("the provider got no report")
			return 0
		}
	}

	settlePlay(t, &m, m.playCurrentTrack())

	if len(engine.seekCalls) != 0 || m.seek.active || m.resume.path != "" {
		t.Errorf("seeks %v, seek active %v, hint %q, want no second seek", engine.seekCalls, m.seek.active, m.resume.path)
	}
	const warning = "Couldn't resume at 1:40:00; playing from the start: connection reset"
	if m.status.text != warning {
		t.Errorf("status = %q, want %q", m.status.text, warning)
	}
	if got := readLog(); !strings.Contains(got, "connection reset") {
		t.Errorf("log = %q, want the cause", got)
	}
	if got := nextReport(); got != saved {
		t.Errorf("now-playing report at %v, want %v", got, saved)
	}

	for _, step := range []struct {
		name     string
		position time.Duration
		seek     bool // a seek of the listener landed at position
		want     time.Duration
	}{
		{name: "from the start", position: 30 * time.Second, want: saved},
		{name: "past the saved position", position: 110 * time.Minute, want: 110 * time.Minute},
		{name: "after a seek", position: 5 * time.Minute, seek: true, want: 5 * time.Minute},
	} {
		engine.position = step.position
		if step.seek {
			m.finishSeek()
		}
		m.lastProgressReport, m.lastResumeSave = time.Time{}, time.Time{}
		m.tickProgressReport(time.Now())
		if got := nextReport(); got != step.want {
			t.Errorf("%s: progress report at %v, want %v", step.name, got, step.want)
		}
		want := int(step.want.Seconds())
		m.tickResumeSave(time.Now())
		if got := resumeSaves[len(resumeSaves)-1]; got != want {
			t.Errorf("%s: resume save at %d, want %d", step.name, got, want)
		}
		m.rememberSource(engine.PositionAndDuration())
		if got := m.listening.bookmarks[m.playingProvider].seconds; got != want {
			t.Errorf("%s: source bookmark at %d, want %d", step.name, got, want)
		}
		m.reconnect = reconnectState{}
		m.scheduleReconnect(time.Now())
		if got := m.reconnect.position; got != want {
			t.Errorf("%s: reconnect at %d, want %d", step.name, got, want)
		}
		m.keepExitResume()
		if _, got := m.ResumeState(); got != want {
			t.Errorf("%s: exit save at %d, want %d", step.name, got, want)
		}
	}

	m.missedStart = saved
	engine.missedStartErr = nil
	settlePlay(t, &m, m.playCurrentTrack())
	if m.missedStart != 0 {
		t.Errorf("missed start = %v after a new start, want 0", m.missedStart)
	}
}

// A Mixcloud show starts at 0:00 and then seeks to its saved position. No store
// may take the low position while that seek runs or after it fails.
func TestResumeSeekKeepsSavedPosition(t *testing.T) {
	const saved = 5400 // seconds
	track := playlist.Track{Path: "https://www.mixcloud.com/creator/show/", Stream: true, DurationSecs: 7200}
	for _, tt := range []struct {
		name     string
		ended    bool // the seek ended before the quit
		err      error
		position time.Duration
		want     int
	}{
		{name: "the seek runs", position: 8 * time.Second, want: saved},
		{name: "the seek failed", ended: true, err: errors.New("no audio data"), position: 8 * time.Second, want: saved},
		{name: "the seek landed", ended: true, position: (saved - 2) * time.Second, want: saved - 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			readLog := readTestLog(t)
			engine := &playbackFakeEngine{playing: true, ytdlSeek: true, seekable: true, duration: 2 * time.Hour, seekYTDLErr: tt.err}
			m := startedModel(engine, track)
			m.SetResume(track.Path, saved)
			seek := m.applyResume()
			if tt.ended {
				updated, _ := m.Update(seek())
				m = updated.(Model)
			}
			engine.position = tt.position
			m.quit()
			if _, got := m.ResumeState(); got != tt.want {
				t.Errorf("exit save at %d, want %d", got, tt.want)
			}
			if got := readLog(); strings.Contains(got, "no audio data") != (tt.err != nil) {
				t.Errorf("log = %q, want the cause %v", got, tt.err)
			}
		})
	}
}

// Quit ends a start in flight. Its report must not act on the closed player.
func TestQuitIgnoresTheStartInFlight(t *testing.T) {
	readLog := readTestLog(t)
	engine := &playbackFakeEngine{playErr: errors.New("a newer request replaced this one")}
	m := startedModel(engine, playlist.Track{Path: "https://cdn.example.com/ep.mp3", Stream: true, DurationSecs: 3600})
	start := m.playCurrentTrack()
	m.quit()
	settlePlay(t, &m, start)
	if m.err != nil || readLog() != "" {
		t.Fatalf("error %v, log %q, want none", m.err, readLog())
	}
}

// A reconnect that cannot reach the lost position is a failed reconnect. It
// must not play the track from its beginning.
func TestReconnectRetriesAMissedStart(t *testing.T) {
	track := playlist.Track{Path: "https://cdn.example.com/book.mp3", Stream: true, DurationSecs: 7200}
	engine := &playbackFakeEngine{playing: true, seekable: true, position: 2500 * time.Second, duration: 2 * time.Hour, missedStartErr: errors.New("read stalled")}
	m := startedModel(engine, track)
	now := time.Now()
	m.scheduleReconnect(now)

	for attempt := 1; attempt <= streamRestarts; attempt++ {
		now = now.Add(time.Minute)
		cmd, restarted := m.tickReconnect(now)
		if !restarted {
			t.Fatalf("attempt %d did not restart the track", attempt)
		}
		settlePlay(t, &m, cmd)
		if got := engine.playAtOffsets[len(engine.playAtOffsets)-1]; got != 2500*time.Second {
			t.Fatalf("attempt %d started at %v, want 41m40s", attempt, got)
		}
		if engine.playing {
			t.Fatalf("attempt %d plays from the beginning", attempt)
		}
		if scheduled := !m.reconnect.at.IsZero(); scheduled != (attempt < streamRestarts) {
			t.Fatalf("attempt %d scheduled another reconnect: %v", attempt, scheduled)
		}
		now = m.reconnect.at
	}
	if m.err == nil || !strings.Contains(m.err.Error(), "stream lost") || !strings.Contains(m.err.Error(), "read stalled") {
		t.Fatalf("error = %v, want the lost stream with its cause", m.err)
	}

	// Space starts the track at the lost position again.
	engine.missedStartErr = nil
	settlePlay(t, &m, m.togglePlayPause())
	if got := engine.playAtOffsets[len(engine.playAtOffsets)-1]; got != 2500*time.Second || !engine.playing || m.err != nil {
		t.Fatalf("retry started at %v, playing %v, error %v", got, engine.playing, m.err)
	}
}
