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

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// flakyEngine accepts each start, as the buffered HTTP pipeline does before it
// decodes a frame. play then tells where the audio of that start ends.
type flakyEngine struct {
	headlessEngine
	play      func(path string, offset time.Duration) flakyPlay
	streamErr error
	size      int64 // the content length that the server sends
}

// flakyPlay is the result of one start. The zero value plays without an end.
type flakyPlay struct {
	until   time.Duration // the position when the audio ends
	err     error         // the decoder error at that point
	ends    bool
	refused error // the start itself fails with it
}

func (e *flakyEngine) PlayAtForGeneration(path string, dur, offset time.Duration, generation uint64) error {
	if e.playGeneration != generation {
		return nil
	}
	p := e.play(path, offset)
	if p.refused != nil {
		e.playCalls = append(e.playCalls, path)
		return p.refused
	}
	if err := e.PlayAt(path, dur, offset); err != nil {
		return err
	}
	e.position, e.streamErr, e.drained = p.until, p.err, p.ends
	return nil
}

func (e *flakyEngine) Stop() {
	e.headlessEngine.Stop()
	e.position, e.streamErr, e.drained = 0, nil, false
}

func (e *flakyEngine) StreamErr() error { return e.streamErr }

func (e *flakyEngine) StreamBytes() (downloaded, total int64) { return 0, e.size }

// The engine knows the stream only while it has it.
func (e *flakyEngine) IsLiveStream() bool { return e.live && e.playing }

func (e *flakyEngine) Seekable() bool { return e.seekable && e.playing }

func (e *flakyEngine) Duration() time.Duration {
	if !e.playing {
		return 0
	}
	return e.duration
}

func (e *flakyEngine) PositionAndDuration() (time.Duration, time.Duration) {
	return e.position, e.Duration()
}

// playFor starts the current track and runs tickFor.
func playFor(t *testing.T, m *Model, seconds int) {
	t.Helper()
	fireTicksAtOnce(t)
	settleStarts(m, m.playCurrentTrack())
	tickFor(t, m, seconds)
}

// settleStarts applies the results of the starts and the preloads that cmd
// runs, and of those that follow from a result.
func settleStarts(m *Model, cmd tea.Cmd) {
	pending := []tea.Cmd{cmd}
	for len(pending) > 0 {
		next := pending[0]
		pending = pending[1:]
		if next == nil {
			continue
		}
		switch msg := next().(type) {
		case tea.BatchMsg:
			pending = append(pending, msg...)
		case streamPlayedMsg, streamPreloadedMsg:
			updated, cmd := m.Update(msg)
			*m = updated.(Model)
			pending = append(pending, cmd)
		}
	}
}

// tickFor runs one tick a second for that many seconds and applies the result
// of each start.
func tickFor(t *testing.T, m *Model, seconds int) {
	t.Helper()
	tickUntil(t, m, seconds, func() bool { return false })
}

// tickUntil is tickFor that ends early when done is true.
func tickUntil(t *testing.T, m *Model, seconds int, done func() bool) {
	t.Helper()
	now := time.Now()
	for range seconds {
		if done() {
			return
		}
		now = now.Add(time.Second)
		updated, cmd := m.Update(tickMsg(now))
		*m = updated.(Model)
		settleStarts(m, cmd)
	}
}

// startsOf counts the starts of path.
func startsOf(calls []string, path string) int {
	n := 0
	for _, call := range calls {
		if call == path {
			n++
		}
	}
	return n
}

// A server can answer each request with status 200 and still send no audio, or
// send a file that always breaks at the same byte. Such a stream gets a fixed
// number of restarts. Then the queue goes on, and a live station stops.
func TestStreamWithoutAudioGetsBoundedRestarts(t *testing.T) {
	const bad = "https://music.example/bad.mp3"
	song := playlist.Track{Path: bad, Title: "Bad", Stream: true, DurationSecs: 180}
	station := playlist.Track{Path: bad, Title: "Station", Stream: true, Realtime: true}
	broadcast := playlist.Track{Path: "https://www.youtube.com/watch?v=live", Title: "Live", Stream: true, Realtime: true}
	next := playlist.Track{Path: "https://music.example/next.mp3", Title: "Next", Stream: true, DurationSecs: 180}
	link := playlist.Track{Path: bad, Title: "Link", Stream: true}
	other := song
	other.Path = "https://music.example/other.mp3"
	broken := errors.New("ffmpeg decode: exit status 183")

	tests := []struct {
		name     string
		tracks   []playlist.Track
		repeat   playlist.RepeatMode
		until    time.Duration
		err      error
		seekable bool
		size     int64
		stored   time.Duration // the position that a provider keeps for each track
		starts   int
		want     string // the path that plays at the end, "" when playback stops
	}{
		{name: "page instead of a song", tracks: []playlist.Track{song, next}, err: broken, seekable: true, starts: 1 + streamRestarts, want: next.Path},
		{name: "file that breaks at one byte", tracks: []playlist.Track{song, next}, until: time.Minute, err: broken, seekable: true, starts: 1 + streamRestarts, want: next.Path},
		{name: "file without ranges that breaks at one byte", tracks: []playlist.Track{song, next}, until: time.Minute, err: broken, starts: 1 + streamRestarts, want: next.Path},
		{name: "link to a file that breaks at one byte", tracks: []playlist.Track{link, next}, until: time.Minute, err: broken, size: 1 << 20, starts: 1 + streamRestarts, want: next.Path},
		{name: "link to a page", tracks: []playlist.Track{link, next}, err: broken, starts: 1 + streamRestarts, want: next.Path},
		{name: "last track of the queue", tracks: []playlist.Track{song}, err: broken, seekable: true, starts: 1 + streamRestarts},
		{name: "single track with repeat all", tracks: []playlist.Track{song}, repeat: playlist.RepeatAll, err: broken, seekable: true, starts: 1 + streamRestarts},
		{name: "repeat one", tracks: []playlist.Track{song, next}, repeat: playlist.RepeatOne, err: broken, seekable: true, starts: 1 + streamRestarts},
		{name: "each track with repeat all", tracks: []playlist.Track{song, other}, repeat: playlist.RepeatAll, err: broken, seekable: true, starts: 1 + streamRestarts},
		{name: "stored positions with repeat all", tracks: []playlist.Track{song, other}, repeat: playlist.RepeatAll, err: broken, seekable: true, stored: time.Minute, starts: 1 + streamRestarts},
		{name: "station", tracks: []playlist.Track{station, next}, err: broken, starts: 1 + streamRestarts},
		{name: "station that closes each connection", tracks: []playlist.Track{station, next}, starts: 1 + streamRestarts},
		{name: "yt-dlp live stream that ends at once", tracks: []playlist.Track{broadcast, next}, starts: 1 + ytdlLiveDrainRestarts, want: next.Path},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := &flakyEngine{size: tt.size}
			engine.seekable = tt.seekable
			engine.play = func(path string, offset time.Duration) flakyPlay {
				if path == next.Path {
					return flakyPlay{}
				}
				return flakyPlay{until: max(tt.until, offset), err: tt.err, ends: true}
			}
			var providers []provider.Entry
			if tt.stored > 0 {
				store := &positionStore{at: map[string]time.Duration{song.Path: tt.stored, other.Path: tt.stored}}
				providers = []provider.Entry{{Key: "shows", Name: "Shows", Provider: store}}
			}
			m := newHeadlessModel(t, engine, providers, tt.tracks...)
			m.playlist.SetRepeat(tt.repeat)
			playFor(t, &m, 200)

			if got := startsOf(engine.playCalls, tt.tracks[0].Path); got != tt.starts {
				t.Fatalf("starts of the bad stream = %d, want %d", got, tt.starts)
			}
			if limit := tt.starts * len(tt.tracks); len(engine.playCalls) > limit {
				t.Fatalf("starts = %d, want at most %d", len(engine.playCalls), limit)
			}
			if tt.want == "" {
				if engine.playing || m.err == nil || !strings.Contains(m.err.Error(), "Space to retry") {
					t.Fatalf("playing = %v, err = %v, want a stop with the key that retries", engine.playing, m.err)
				}
				return
			}
			if got, _ := m.currentPlaybackTrack(); !engine.playing || got.Path != tt.want {
				t.Fatalf("playing = %v, track = %q, want %q", engine.playing, got.Path, tt.want)
			}
		})
	}
}

// A restart goes on where the stream broke. A provider that keeps positions
// has only the last report, which can be 15 seconds older.
func TestRestartGoesOnWhereTheStreamBroke(t *testing.T) {
	const path = "https://shows.example/1.mp3"
	const reported, broke = 20 * time.Minute, 20*time.Minute + 14*time.Second
	reset := errors.New("connection reset")
	for _, tt := range []struct {
		name  string
		plays []flakyPlay // the result of each start
		want  []time.Duration
	}{
		{"a break after the last report", []flakyPlay{{until: broke, err: reset, ends: true}, {until: broke}}, []time.Duration{reported, broke}},
		{"a restart that fails", []flakyPlay{{until: broke, err: reset, ends: true}, {refused: reset}, {until: broke}},
			[]time.Duration{reported, broke, broke}},
		{"no audio before the break", []flakyPlay{{err: reset, ends: true}, {until: reported}}, []time.Duration{reported, reported}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var starts []time.Duration
			engine := &flakyEngine{}
			engine.seekable = true
			engine.play = func(_ string, offset time.Duration) flakyPlay {
				starts = append(starts, offset)
				return tt.plays[min(len(starts), len(tt.plays))-1]
			}
			store := &positionStore{at: map[string]time.Duration{path: reported}}
			m := newHeadlessModel(t, engine, []provider.Entry{{Key: "shows", Name: "Shows", Provider: store}},
				playlist.Track{Path: path, Title: "Episode", Stream: true, DurationSecs: 3600})
			playFor(t, &m, 10)
			if !slices.Equal(starts, tt.want) {
				t.Fatalf("the starts are at %v, want %v", starts, tt.want)
			}

			// A new start asks the provider again.
			settleStarts(&m, m.playCurrentTrack())
			if got := starts[len(starts)-1]; len(starts) != len(tt.want)+1 || got != reported {
				t.Fatalf("starts = %v, want a new start at %v", starts, reported)
			}
		})
	}
}

// Ten seconds of new audio past the last failure count as a recovery. A long
// track or a station can then lose its connection any number of times.
func TestRecoveredStreamGetsNewRestarts(t *testing.T) {
	const drops = 12
	path := "https://music.example/long.mp3"
	song := playlist.Track{Path: path, Title: "Long", Stream: true, DurationSecs: 7200}
	station := playlist.Track{Path: path, Title: "Station", Stream: true, Realtime: true}
	unflagged := playlist.Track{Path: path, Title: "Station", Stream: true}
	tests := []struct {
		name      string
		track     playlist.Track
		seekable  bool
		progress  time.Duration // the new audio of each connection
		recovered bool
	}{
		{name: "song that goes on after each drop", track: song, seekable: true, progress: 30 * time.Second, recovered: true},
		{name: "song with less audio than a recovery", track: song, seekable: true, progress: 9 * time.Second},
		{name: "station that drops each minute", track: station, progress: time.Minute, recovered: true},
		{name: "station that plays a moment", track: station, progress: 9 * time.Second},
		{name: "station without a live flag", track: unflagged, progress: time.Minute, recovered: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := &flakyEngine{}
			engine.seekable = tt.seekable
			engine.play = func(_ string, offset time.Duration) flakyPlay {
				if len(engine.playCalls) >= drops {
					return flakyPlay{until: offset}
				}
				return flakyPlay{until: offset + tt.progress, err: errors.New("connection reset"), ends: true}
			}
			m := newHeadlessModel(t, engine, nil, tt.track)
			playFor(t, &m, 100)

			want := 1 + streamRestarts
			if tt.recovered {
				want = 1 + drops
			}
			if len(engine.playCalls) != want || engine.playing != tt.recovered {
				t.Fatalf("starts = %d, playing = %v, want %d and %v", len(engine.playCalls), engine.playing, want, tt.recovered)
			}
			if tt.seekable && engine.playAtOffsets[2] != 2*tt.progress {
				t.Fatalf("offsets = %v, want each restart at the last failure", engine.playAtOffsets)
			}
		})
	}
}

// The engine knows that a plain URL is live only while it plays. When each
// restart fails, the station still stops instead of moving the queue on.
func TestUnflaggedStationThatDoesNotRestartStops(t *testing.T) {
	station := playlist.Track{Path: "https://radio.example/live", Title: "Radio", Stream: true}
	engine := &flakyEngine{}
	engine.live = true
	engine.play = func(string, time.Duration) flakyPlay {
		if len(engine.playCalls) > 0 {
			return flakyPlay{refused: errors.New("connection refused")}
		}
		return flakyPlay{until: time.Minute, err: errors.New("connection reset"), ends: true}
	}
	m := newHeadlessModel(t, engine, nil, station, playlist.Track{Path: "/music/next.flac", Title: "Next"})
	playFor(t, &m, 100)

	if engine.playing || m.playlist.Index() != 0 || m.err == nil || len(engine.playCalls) != 1+streamRestarts {
		t.Fatalf("playing = %v, index = %d, err = %v, starts = %d, want a stop on the station", engine.playing, m.playlist.Index(), m.err, len(engine.playCalls))
	}
}

// A failed restart stops the engine. The track is still the active one until the
// last restart fails, so the state names it.
func TestStateNamesTheTrackThatWaitsForARestart(t *testing.T) {
	station := playlist.Track{Path: "https://radio.example/live", Title: "Radio", Stream: true, Realtime: true}
	engine := &flakyEngine{}
	engine.play = func(string, time.Duration) flakyPlay {
		if len(engine.playCalls) > 0 {
			return flakyPlay{refused: errors.New("connection refused")}
		}
		return flakyPlay{until: time.Minute, err: errors.New("connection reset"), ends: true}
	}
	m := newHeadlessModel(t, engine, nil, station)
	playFor(t, &m, 0)
	tickUntil(t, &m, 100, func() bool { return m.reconnect.attempts == 2 && !m.reconnect.at.IsZero() })
	if state := m.ipcState(); state.Track == nil || state.Track.Path != station.Path || state.Player.StreamError != "connection refused" {
		t.Fatalf("while the restart waits: track = %+v, player = %+v, want the station and the error", state.Track, state.Player)
	}
	tickUntil(t, &m, 100, func() bool { return m.reconnect.at.IsZero() && !m.buffering })
	if state := m.ipcState(); state.Track != nil {
		t.Fatalf("after the last restart: track = %+v, want none", state.Track)
	}
}

// A replace can put a new list in the queue while a stream plays on. The
// restarts still belong to that stream, and after the last one the new list
// starts at its first row.
func TestDetachedStreamKeepsItsRestarts(t *testing.T) {
	song := playlist.Track{Path: "https://music.example/song.mp3", Title: "Song", Stream: true, DurationSecs: 180}
	for _, tt := range []struct {
		name    string
		restart flakyPlay
		before  int // the restarts before the replace
	}{
		{name: "each restart breaks", restart: flakyPlay{until: 30 * time.Second, err: errors.New("connection reset"), ends: true}},
		{name: "each restart fails", restart: flakyPlay{refused: errors.New("connection refused")}},
		{name: "a restart failed before the replace", restart: flakyPlay{refused: errors.New("connection refused")}, before: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &flakyEngine{}
			engine.play = func(path string, _ time.Duration) flakyPlay {
				switch {
				case path != song.Path:
					return flakyPlay{}
				case len(engine.playCalls) == 0:
					return flakyPlay{until: 30 * time.Second, err: errors.New("connection reset"), ends: true}
				}
				return tt.restart
			}
			m := newHeadlessModel(t, engine, nil, song)
			playFor(t, &m, 0)
			if tt.before > 0 {
				tickUntil(t, &m, 100, func() bool { return len(engine.playCalls) > tt.before && m.startPending() })
			}
			m.replacePlayerPlaylist([]playlist.Track{
				{Path: "/music/one.flac", Title: "One"},
				{Path: "/music/two.flac", Title: "Two"},
			}, queueOrigin{})
			tickFor(t, &m, 100)

			want := append(slices.Repeat([]string{song.Path}, 1+streamRestarts), "/music/one.flac")
			if !slices.Equal(engine.playCalls, want) {
				t.Fatalf("starts = %v, want %v", engine.playCalls, want)
			}
		})
	}
}

// A stream that waits for a restart still plays, also after a failed restart,
// when the engine has no stream.
func TestStreamThatRestartsCountsAsPlaying(t *testing.T) {
	engine := &flakyEngine{}
	engine.play = func(string, time.Duration) flakyPlay {
		if len(engine.playCalls) == 0 {
			return flakyPlay{until: time.Minute, err: errors.New("connection reset"), ends: true}
		}
		return flakyPlay{refused: errors.New("connection refused")}
	}
	m := newHeadlessModel(t, engine, nil,
		playlist.Track{Path: "https://radio.example/1", Title: "One", Stream: true, Realtime: true},
		playlist.Track{Path: "https://radio.example/2", Title: "Two", Stream: true, Realtime: true})
	playFor(t, &m, 0)
	tickUntil(t, &m, 100, func() bool { return len(engine.playCalls) == 2 && m.startPending() })
	if engine.playing || !m.startPending() {
		t.Fatalf("playing = %v, waits = %v, want a failed restart and a wait", engine.playing, m.startPending())
	}

	m.activeProviderPlaylistID = "one"
	if !m.radioPlayingHere("one") {
		t.Error("the channel does not play in the list of the stations")
	}
	m.plCursor = 1
	m.jumpToPlaying()
	if m.plCursor != 0 {
		t.Errorf("cursor = %d after the jump to the playing track, status %q", m.plCursor, m.status.text)
	}
	if _, err := m.removeTrack(0, true); err != nil || !strings.Contains(m.status.text, "Playback stopped.") {
		t.Errorf("status = %q, error %v, want the stop of the playback", m.status.text, err)
	}
}

// The first episode of a feed that the user plays takes the place of a broken
// stream. That stream does not drop the feed while it loads. It goes on when
// the feed fails.
func TestBrokenStreamWaitsWhileAFeedLoads(t *testing.T) {
	station := playlist.Track{Path: "https://radio.example/live", Title: "Radio", Stream: true, Realtime: true}
	feed := playlist.Track{Path: "https://shows.example/feed.xml", Title: "Show", Stream: true, Feed: true}
	episode := playlist.Track{Path: "https://shows.example/1.mp3", Title: "Episode", Stream: true, DurationSecs: 3600}
	reset := errors.New("connection reset")
	for _, tt := range []struct {
		name     string
		attempts int   // the restarts that cliamp planned before the user plays the feed
		running  bool  // the last of them still runs then, and it fails
		resume   bool  // the user pauses and resumes while the feed loads
		err      error // the feed does not load
		want     string
	}{
		{name: "the stream breaks while the feed loads", want: episode.Path},
		{name: "before the first restart", attempts: 1, want: episode.Path},
		{name: "after a failed restart", attempts: 2, want: episode.Path},
		{name: "a pause and a resume", attempts: 2, resume: true, want: episode.Path},
		{name: "the last restart fails", attempts: streamRestarts, running: true, want: episode.Path},
		{name: "the feed does not load", attempts: 2, err: errors.New("http status 503"), want: station.Path},
	} {
		t.Run(tt.name, func(t *testing.T) {
			down := false
			engine := &flakyEngine{play: func(path string, _ time.Duration) flakyPlay {
				if down && path == station.Path {
					return flakyPlay{refused: reset}
				}
				return flakyPlay{until: time.Minute}
			}}
			m := newHeadlessModel(t, engine, nil, station, feed)
			playFor(t, &m, 0)
			down = true
			breakStream := func() { engine.streamErr, engine.drained = reset, true }
			if tt.attempts > 0 {
				breakStream()
				tickUntil(t, &m, 100, func() bool { return m.reconnect.attempts == tt.attempts && !m.reconnect.at.IsZero() })
			}
			var restart tea.Cmd
			if tt.running {
				restart = sendMsg(&m, tickMsg(time.Now().Add(time.Hour)))
			}

			// The test gives the answer of the feed, so nothing sends the request.
			m.playIndex(1)
			answer := feedTrackResolvedMsg{err: tt.err, gen: m.requests.stream, queue: m.feedRequest}
			if tt.err == nil {
				answer.tracks = []playlist.Track{episode}
			}
			if tt.attempts == 0 {
				breakStream()
			}
			if tt.resume {
				m.togglePlayPause()
				settleStarts(&m, m.togglePlayPause())
			}
			settleStarts(&m, restart)
			starts := len(engine.playCalls)
			tickFor(t, &m, 40)
			if len(engine.playCalls) != starts {
				t.Fatalf("starts while the feed loads = %v, want none", engine.playCalls[starts:])
			}
			if got := m.reconnectLabel(); got != "Loading feed..." {
				t.Fatalf("label = %q, want no countdown", got)
			}

			down = false
			settleStarts(&m, sendMsg(&m, answer))
			tickFor(t, &m, 5)
			if got, _ := m.currentPlaybackTrack(); !engine.playing || got.Path != tt.want {
				t.Fatalf("playing = %v, track = %q, want %q", engine.playing, got.Path, tt.want)
			}
			if tt.err != nil && !strings.Contains(m.status.text, "Couldn't play Show — "+tt.err.Error()) {
				t.Fatalf("status = %q, want the error of the feed", m.status.text)
			}
		})
	}
}

// When the queue gives up on a stream, the status and the log name the track
// and the error. The track scrobbles only when enough of it played.
func TestLostStreamReportsAndScrobblesWhatPlayed(t *testing.T) {
	for _, tt := range []struct {
		name  string
		until time.Duration
		want  int
	}{
		{name: "breaks near the start", until: 5 * time.Second},
		{name: "breaks past half its length", until: 120 * time.Second, want: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reporter := &countingReporter{}
			engine := &flakyEngine{play: func(path string, _ time.Duration) flakyPlay {
				if strings.HasSuffix(path, "bad.mp3") {
					return flakyPlay{until: tt.until, err: errors.New("unexpected EOF"), ends: true}
				}
				return flakyPlay{}
			}}
			engine.seekable, engine.duration = true, 180*time.Second
			m := newHeadlessModel(t, engine, []provider.Entry{{Key: "p", Name: "P", Provider: reporter}},
				playlist.Track{Path: "https://music.example/bad.mp3", Title: "Bad", Stream: true, DurationSecs: 180},
				playlist.Track{Path: "https://music.example/next.mp3", Title: "Next", Stream: true, DurationSecs: 180})
			logPath := filepath.Join(t.TempDir(), "cliamp.log")
			closeLog, err := applog.Init(logPath, applog.LevelWarn)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = closeLog() })
			playFor(t, &m, 0)
			tickUntil(t, &m, 100, func() bool { return m.playlist.Index() == 1 })
			m.rt.reports.waitIdle(t)

			if m.playlist.Index() != 1 || !strings.Contains(m.status.text, "Skipped Bad") || !strings.Contains(m.status.text, "unexpected EOF") {
				t.Fatalf("index = %d, status = %q, want the next track and the reason", m.playlist.Index(), m.status.text)
			}
			if log, err := os.ReadFile(logPath); err != nil || !strings.Contains(string(log), "bad.mp3") || !strings.Contains(string(log), "unexpected EOF") {
				t.Fatalf("log = %q, %v, want the path and the error", log, err)
			}
			if got := reporter.scrobbled(); len(got) != tt.want {
				t.Fatalf("scrobbles = %v, want %d", got, tt.want)
			}
		})
	}
}

// A restart does not help when the disk for the audio is full.
func TestFullDiskGetsNoRestart(t *testing.T) {
	engine := &flakyEngine{play: func(path string, _ time.Duration) flakyPlay {
		if strings.HasSuffix(path, "big.mp3") {
			full := &player.BufferError{Dir: "/var/tmp", Err: errors.New("no space left on device")}
			return flakyPlay{until: 30 * time.Second, err: full, ends: true}
		}
		return flakyPlay{}
	}}
	engine.seekable, engine.duration = true, 180*time.Second
	big, small := "https://music.example/big.mp3", "https://music.example/small.mp3"
	m := newHeadlessModel(t, engine, nil,
		playlist.Track{Path: big, Title: "Big", Stream: true, DurationSecs: 180},
		playlist.Track{Path: small, Title: "Small", Stream: true, DurationSecs: 180})
	playFor(t, &m, 0)
	tickUntil(t, &m, 100, func() bool { return m.playlist.Index() == 1 })

	if want := []string{big, small}; !slices.Equal(engine.playCalls, want) {
		t.Fatalf("starts = %v, want %v", engine.playCalls, want)
	}
	if want := "Skipped Big: no space left on device in /var/tmp"; m.status.text != want {
		t.Fatalf("status = %q, want %q", m.status.text, want)
	}
}

// A track that played ends the run of the tracks that failed before it. When the
// disk gets full later and nothing follows, playback stops on that track and
// shows the full disk.
func TestFullDiskAfterASkippedTrack(t *testing.T) {
	song := playlist.Track{Path: "/music/song.flac", Title: "Song"}
	dead := playlist.Track{Path: "/music/dead.flac", Title: "Dead"}
	mix := playlist.Track{Path: "https://music.example/mix.mp3", Title: "Mix", Stream: true, DurationSecs: 3600}
	missing := errors.New("no such file or directory")
	full := &player.BufferError{Dir: "/var/tmp", Err: errors.New("no space left on device")}
	for _, tt := range []struct {
		name   string
		played time.Duration
		index  int
		err    error
	}{
		{name: "the mix played", played: 20 * time.Minute, index: 2, err: full},
		{name: "the mix gave almost no audio", played: 2 * time.Second, index: 1, err: missing},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &flakyEngine{play: func(path string, _ time.Duration) flakyPlay {
				switch path {
				case dead.Path:
					return flakyPlay{refused: missing}
				case mix.Path:
					return flakyPlay{until: tt.played, err: full, ends: true}
				}
				return flakyPlay{until: 3 * time.Minute, ends: true}
			}}
			m := newHeadlessModel(t, engine, nil, song, dead, mix)
			playFor(t, &m, 10)
			if state := m.ipcState(); engine.playing || state.Queue.Index != tt.index || state.Player.StreamError != tt.err.Error() {
				t.Fatalf("playing = %v, index = %d, stream_error = %q, want a stop at index %d with %q", engine.playing, state.Queue.Index, state.Player.StreamError, tt.index, tt.err)
			}
		})
	}
}

// A start without audio reports no progress, so the position that the provider
// stored for an episode stays.
func TestStreamWithoutAudioKeepsTheStoredPosition(t *testing.T) {
	reporter := &progressPathProvider{}
	engine := &flakyEngine{play: func(string, time.Duration) flakyPlay {
		return flakyPlay{err: errors.New("ffmpeg decode: exit status 183"), ends: true}
	}}
	m := newHeadlessModel(t, engine, []provider.Entry{{Key: "p", Name: "P", Provider: reporter}},
		playlist.Track{Path: "https://pod.example/1.mp3", Title: "Episode", Stream: true, DurationSecs: 3600})
	playFor(t, &m, 100)
	m.rt.reports.waitIdle(t)

	if len(reporter.progress) != 0 {
		t.Fatalf("progress reports = %v, want none", reporter.progress)
	}
}

// A restart that fails with a yt-dlp error can fail the same way for each
// video, so the queue stays on the track. An unavailable video is skipped.
func TestLostVideoSkipsOnlyWhenItIsUnavailable(t *testing.T) {
	video := playlist.Track{Path: "https://www.youtube.com/watch?v=one", Title: "One", Stream: true, DurationSecs: 180}
	next := playlist.Track{Path: "https://www.youtube.com/watch?v=two", Title: "Two", Stream: true, DurationSecs: 180}
	for _, tt := range []struct {
		name    string
		refused string
		want    int
	}{
		{name: "sign-in check", refused: "yt-dlp: Sign in to confirm you're not a bot"},
		{name: "removed video", refused: "yt-dlp: Video unavailable", want: 1},
		{name: "blocked video", refused: "yt-dlp: The uploader has not made this video available in your country", want: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &flakyEngine{}
			engine.play = func(path string, _ time.Duration) flakyPlay {
				switch {
				case path != video.Path:
					return flakyPlay{}
				case len(engine.playCalls) == 0:
					return flakyPlay{until: time.Minute, err: errors.New("yt-dlp: connection reset"), ends: true}
				}
				return flakyPlay{refused: errors.New(tt.refused)}
			}
			m := newHeadlessModel(t, engine, nil, video, next)
			playFor(t, &m, 100)

			if got := startsOf(engine.playCalls, video.Path); got != 1+streamRestarts {
				t.Fatalf("starts of the video = %d, want %d", got, 1+streamRestarts)
			}
			if m.playlist.Index() != tt.want || engine.playing != (tt.want == 1) || (m.err != nil) != (tt.want == 0) {
				t.Fatalf("index = %d, playing = %v, err = %v, want index %d", m.playlist.Index(), engine.playing, m.err, tt.want)
			}
		})
	}
}

// The texts come from yt-dlp 2026.12.12 and from YouTube.
func TestYTDLUnavailable(t *testing.T) {
	for _, tt := range []struct {
		text string
		want bool
	}{
		{"[youtube] a: Video unavailable. This video is no longer available due to a copyright claim", true},
		{"[youtube] a: Private video. Sign in if you've been granted access to this video", true},
		{"[youtube] a: This video has been removed for violating YouTube's Terms of Service", true},
		{"[youtube] a: The uploader has not made this video available in your country", true},
		{"[youtube] a: Join this channel to get access to members-only content like this video, and other exclusive perks.", true},
		{"[youtube] a: This video is only available to Music Premium members", true},
		{"[youtube] a: This video requires payment to watch.", true},
		{"[youtube] a: Sign in to confirm your age. This video may be inappropriate for some users.", true},
		{"[youtube] a: This live event will begin in 3 hours.", true},
		{"[youtube] a: Premieres in 47 minutes", true},
		{"[soundcloud] 1: This video is DRM protected", true},
		{"[soundcloud] 1: This video is not available from your location due to geo restriction", true},
		{"[soundcloud] a/b: Unable to download JSON metadata: HTTP Error 404: Not Found (caused by <HTTPError 404: Not Found>)", true},
		{"[mixcloud] a_b: Track not found", true},
		{"[mixcloud] a_b: Track unavailable in your country due to licensing restrictions", true},

		// These hit each video, or they end by themselves.
		{"[youtube] a: Sign in to confirm you're not a bot. Use --cookies-from-browser or --cookies for the authentication.", false},
		{"[youtube] a: This content isn't available, try again later. The current session has been rate-limited by YouTube for up to an hour.", false},
		{"[youtube] a: Requested format is not available. Use --list-formats for a list of available formats", false},
		{"[youtube] a: The following content is not available on this app.", false},
		{"[youtube] a: Unable to download API page: HTTP Error 403: Forbidden (caused by <HTTPError 403: Forbidden>)", false},
		{"[youtube] a: Unable to download webpage: HTTP Error 429: Too Many Requests", false},
		{"[youtube] a: Unable to download webpage: <urllib3.connection.HTTPSConnection>: Failed to resolve 'www.youtube.com'", false},
	} {
		if got := ytdlUnavailable(errors.New("yt-dlp: " + tt.text)); got != tt.want {
			t.Errorf("ytdlUnavailable(%q) = %v, want %v", tt.text, got, tt.want)
		}
	}
	if ytdlUnavailable(nil) {
		t.Error("ytdlUnavailable(nil) = true")
	}
}

// A headless user finds an outage in the log and in the runtime state.
func TestOutageLeavesALogAndAnError(t *testing.T) {
	const path = "https://radio.example/live"
	readLog := readTestLog(t)
	engine := &flakyEngine{}
	engine.play = func(string, time.Duration) flakyPlay {
		if len(engine.playCalls) == 0 {
			return flakyPlay{until: time.Minute, err: errors.New("connection reset"), ends: true}
		}
		return flakyPlay{refused: errors.New("no route to host")}
	}
	m := newHeadlessModel(t, engine, nil, playlist.Track{Path: path, Title: "Radio", Stream: true, Realtime: true})
	playFor(t, &m, 100)

	log := readLog()
	for i, delay := range []string{"1s", "2s", "4s", "8s", "16s"} {
		cause := "no route to host"
		if i == 0 {
			cause = "connection reset"
		}
		if want := fmt.Sprintf("reconnecting in %s (cause: %s)", delay, cause); strings.Count(log, want) != 1 {
			t.Errorf("restart %d is not in the log once: %q", i+1, want)
		}
	}
	if !strings.Contains(log, "stream lost: no route to host") {
		t.Error("the log does not hold the end of the restarts")
	}
	if t.Failed() {
		t.Logf("log:\n%s", log)
	}
	if state := m.ipcState(); state.Player.State != "stopped" || !strings.Contains(state.Player.StreamError, "no route to host") {
		t.Errorf("state = %q with the error %q, want stopped with the cause", state.Player.State, state.Player.StreamError)
	}
}

// The row of a restart names the cause, so that the listener can act on it.
func TestRestartRowNamesTheCause(t *testing.T) {
	m := keybindingTestModel()
	m.focus, m.layout.panelWidth = focusPlaylist, 74
	m.reconnect = reconnectState{attempts: 2, at: time.Now().Add(4 * time.Second)}
	const label = "Retry 2/5 in 4s · s stops"
	if got := ansi.Strip(m.renderTransient()); got != label {
		t.Errorf("row = %q, want %q", got, label)
	}
	m.startErr = fmt.Errorf("play at 0s: http get: %w", errors.New("no route to host"))
	if got, want := ansi.Strip(m.renderTransient()), label+" · no route to host"; got != want {
		t.Errorf("row = %q, want %q", got, want)
	}
}

// A play-next entry that breaks does not count as a row of the queue, so
// repeat All still reaches the row that plays.
func TestBrokenPlayNextEntriesDoNotEndThePass(t *testing.T) {
	bad := playlist.Track{Path: "https://music.example/bad.mp3", Title: "Bad", Stream: true, DurationSecs: 180}
	good := playlist.Track{Path: "https://music.example/good.mp3", Title: "Good", Stream: true, DurationSecs: 180}
	engine := &flakyEngine{play: func(path string, _ time.Duration) flakyPlay {
		if path == bad.Path {
			return flakyPlay{err: errors.New("ffmpeg decode: exit status 183"), ends: true}
		}
		return flakyPlay{}
	}}
	m := newHeadlessModel(t, engine, nil, bad, good)
	m.playlist.SetRepeat(playlist.RepeatAll)
	m.playlist.Queue(0)
	m.playlist.Queue(0)
	playFor(t, &m, 150)

	if track, _ := m.currentPlaybackTrack(); !engine.playing || track.Path != good.Path {
		t.Fatalf("playing = %v, track = %q, want the good row", engine.playing, track.Path)
	}
}
