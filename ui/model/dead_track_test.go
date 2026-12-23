package model

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// playsUnless returns the play func of a flakyEngine. A path in refused fails
// to start with its error. A path in ends plays for 3 minutes and ends. Any
// other track plays on.
func playsUnless(refused map[string]error, ends ...string) func(string, time.Duration) flakyPlay {
	return func(path string, _ time.Duration) flakyPlay {
		return flakyPlay{refused: refused[path], until: 3 * time.Minute, ends: slices.Contains(ends, path)}
	}
}

// When the queue moves on by itself to a track that does not start, it goes
// on with the next one.
func TestQueueSkipsATrackThatDoesNotStart(t *testing.T) {
	first := playlist.Track{Path: "/music/first.flac", Title: "First"}
	last := playlist.Track{Path: "/music/last.flac", Title: "Last"}
	dead := []struct {
		name  string
		track playlist.Track
		err   string
	}{
		{name: "missing file", track: playlist.Track{Path: "/music/dead.flac"}, err: "no such file or directory"},
		{name: "song", track: playlist.Track{Path: "https://music.example/dead.mp3", Stream: true, DurationSecs: 180}, err: "http status 404 Not Found"},
		{name: "station", track: playlist.Track{Path: "https://radio.example/dead", Stream: true, Realtime: true}, err: "connection refused"},
		{name: "plugin track", track: playlist.Track{Path: "qobuz://track/1", Stream: true, DurationSecs: 180}, err: "resolve source: track not found"},
		{name: "unavailable video", track: playlist.Track{Path: "https://www.youtube.com/watch?v=dead", Stream: true, DurationSecs: 180}, err: "yt-dlp: Video unavailable"},
	}
	modes := []struct {
		name string
		set  func(*playlist.Playlist)
	}{
		{name: "repeat off", set: func(*playlist.Playlist) {}},
		{name: "repeat all", set: func(p *playlist.Playlist) { p.SetRepeat(playlist.RepeatAll) }},
		{name: "shuffle", set: func(p *playlist.Playlist) { p.ToggleShuffle() }},
		{name: "play next", set: func(p *playlist.Playlist) { p.Queue(1) }},
	}
	for _, tt := range dead {
		for _, mode := range modes {
			t.Run(tt.name+"/"+mode.name, func(t *testing.T) {
				tt.track.Title = "Dead"
				engine := &flakyEngine{play: playsUnless(map[string]error{tt.track.Path: errors.New(tt.err)}, first.Path)}
				m := newHeadlessModel(t, engine, nil, first, tt.track, last)
				mode.set(m.playlist)
				playFor(t, &m, 0)
				tickUntil(t, &m, 10, func() bool { return m.playlist.Index() == 2 })

				if got, _ := m.currentPlaybackTrack(); !engine.playing || got.Path != last.Path {
					t.Fatalf("playing = %v, track = %q, starts = %v, want the last track", engine.playing, got.Path, engine.playCalls)
				}
				if state := m.ipcState(); m.err != nil || state.Player.StreamError != "" || state.Queue.Index != 2 {
					t.Fatalf("err = %v, stream_error = %q, index = %d, want no error at index 2", m.err, state.Player.StreamError, state.Queue.Index)
				}
				if startsOf(engine.playCalls, tt.track.Path) == 1 && !strings.Contains(m.status.text, "Skipped Dead: "+tt.err) {
					t.Fatalf("status = %q, want the skipped track and its error", m.status.text)
				}
			})
		}
	}
}

// When no track of the queue starts, for example because a server is down,
// playback stops after 1 pass. The queue is then again at the track that
// failed first, with the same play order and the same play-next entries.
func TestQueueStopsWhereTheFirstTrackFailed(t *testing.T) {
	var tracks []playlist.Track
	for i := range 4 {
		tracks = append(tracks, playlist.Track{Path: fmt.Sprintf("https://music.example/%d.mp3", i), Title: fmt.Sprint(i), Stream: true, DurationSecs: 180})
	}
	for _, tt := range []struct {
		name     string
		set      func(*playlist.Playlist)
		starts   []int // the rows that start, nil when the order is random
		most     int   // the largest number of starts of a random order
		playNext int   // the play-next entries at the end
	}{
		{name: "repeat off", set: func(*playlist.Playlist) {}, starts: []int{0, 1, 2, 3}},
		{name: "last track", set: func(p *playlist.Playlist) { p.SetIndex(2) }, starts: []int{2, 3}},
		{name: "repeat all", set: func(p *playlist.Playlist) { p.SetRepeat(playlist.RepeatAll) }, starts: []int{0, 1, 2, 3, 0}},
		{name: "repeat one", set: func(p *playlist.Playlist) { p.SetRepeat(playlist.RepeatOne) }, starts: []int{0, 0}},
		{name: "play next", set: func(p *playlist.Playlist) { p.Queue(3); p.Queue(2) }, starts: []int{0, 3, 2, 1, 2, 3}, playNext: 1},
		{name: "shuffle", set: func(p *playlist.Playlist) { p.ToggleShuffle() }, most: 4},
		{name: "shuffle and repeat all", set: func(p *playlist.Playlist) { p.ToggleShuffle(); p.SetRepeat(playlist.RepeatAll) }, most: 9},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &flakyEngine{}
			engine.play = func(path string, _ time.Duration) flakyPlay {
				if len(engine.playCalls) == 0 {
					return flakyPlay{until: 3 * time.Minute, ends: true}
				}
				return flakyPlay{refused: fmt.Errorf("start %s: connection refused", path)}
			}
			m := newHeadlessModel(t, engine, nil, tracks...)
			tt.set(m.playlist)
			order, _ := m.playlist.OrderWindow(0, len(tracks))
			playFor(t, &m, 10)

			var starts []int
			for _, path := range engine.playCalls {
				starts = append(starts, trackIndexByPath(tracks, path))
			}
			if tt.starts != nil && !slices.Equal(starts, tt.starts) || tt.starts == nil && len(starts) > tt.most {
				t.Fatalf("starts = %v, want %v or at most %d", starts, tt.starts, tt.most)
			}
			failed := starts[1]
			state := m.ipcState()
			if engine.playing || state.Player.State != "stopped" || state.Queue.Index != failed || m.plCursor != failed || state.Queue.PlayNext != tt.playNext {
				t.Fatalf("state = %q, index = %d, cursor = %d, play next = %d, want a stop on row %d", state.Player.State, state.Queue.Index, m.plCursor, state.Queue.PlayNext, failed)
			}
			if after, _ := m.playlist.OrderWindow(0, len(tracks)); !slices.Equal(after, order) {
				t.Fatalf("play order = %v, want %v", after, order)
			}
			want := "start " + tracks[failed].Path + ": connection refused"
			if state.Player.StreamError != want || m.err == nil || !strings.HasSuffix(m.err.Error(), want) {
				t.Fatalf("stream_error = %q, err = %v, want the first error", state.Player.StreamError, m.err)
			}
		})
	}
}

// With shuffle and repeat All, a new order starts after the last track. The
// queue still reaches the 1 track that plays.
func TestShuffledQueueReachesTheTrackThatPlays(t *testing.T) {
	good := playlist.Track{Path: "/music/good.flac", Title: "Good"}
	refused := map[string]error{}
	tracks := []playlist.Track{good}
	for i := range 4 {
		path := fmt.Sprintf("/music/dead-%d.flac", i)
		refused[path] = errors.New("no such file or directory")
		tracks = append(tracks, playlist.Track{Path: path})
	}
	for round := range 40 {
		engine := &flakyEngine{play: playsUnless(refused, good.Path)}
		m := newHeadlessModel(t, engine, nil, tracks...)
		m.playlist.SetRepeat(playlist.RepeatAll)
		m.playlist.ToggleShuffle()
		playFor(t, &m, 5)

		if got := startsOf(engine.playCalls, good.Path); !engine.playing || got < 5 {
			t.Fatalf("round %d: playing = %v, starts of the good track = %d, all starts = %v", round, engine.playing, got, engine.playCalls)
		}
	}
}

// A yt-dlp error that the next video can hit too, and a provider that needs a
// sign-in, stop the queue on the track.
func TestQueueStaysOnAnErrorThatNeedsTheUser(t *testing.T) {
	first := playlist.Track{Path: "/music/first.flac", Title: "First"}
	for _, tt := range []struct {
		name  string
		track playlist.Track
		err   error
	}{
		{name: "yt-dlp sign-in check", track: playlist.Track{Path: "https://www.youtube.com/watch?v=one", Stream: true}, err: errors.New("yt-dlp: Sign in to confirm you're not a bot")},
		{name: "provider sign-in", track: playlist.Track{Path: "https://music.example/1.mp3", Stream: true}, err: fmt.Errorf("spotify: %w", playlist.ErrNeedsAuth)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &flakyEngine{play: playsUnless(map[string]error{tt.track.Path: tt.err}, first.Path)}
			m := newHeadlessModel(t, engine, nil, first, tt.track, playlist.Track{Path: "/music/last.flac"})
			playFor(t, &m, 10)

			state := m.ipcState()
			if engine.playing || state.Queue.Index != 1 || len(engine.playCalls) != 2 {
				t.Fatalf("playing = %v, index = %d, starts = %v, want a stop on the track", engine.playing, state.Queue.Index, engine.playCalls)
			}
			if state.Player.StreamError != tt.err.Error() {
				t.Fatalf("stream_error = %q, want %q", state.Player.StreamError, tt.err)
			}
		})
	}
}

// The state holds the error of a track that the user started, until another
// track starts or playback stops.
func TestStateHoldsTheErrorOfAFailedStart(t *testing.T) {
	dead := playlist.Track{Path: "https://music.example/dead.mp3", Title: "Dead", Stream: true}
	refused := errors.New("http status 404 Not Found")
	for _, tt := range []struct {
		name string
		end  func(*testing.T, *Model)
	}{
		{name: "next track", end: func(t *testing.T, m *Model) { runIPC(t, m, "player.next", ipc.Params{}).mustOK(t) }},
		{name: "stop", end: func(t *testing.T, m *Model) { runIPC(t, m, "player.stop", ipc.Params{}).mustOK(t) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &flakyEngine{play: playsUnless(map[string]error{dead.Path: refused})}
			m := newHeadlessModel(t, engine, nil, dead, playlist.Track{Path: "/music/next.flac"})
			start := m.playCurrentTrack()
			if state := m.ipcState().Player; !state.Buffering || state.StreamError != "" {
				t.Fatalf("while the track starts: %+v, want buffering and no error", state)
			}
			before := m.runtimeFingerprint()
			settleStarts(&m, start)

			state := m.ipcState().Player
			if state.State != "stopped" || state.Buffering || state.StreamError != refused.Error() {
				t.Fatalf("after the failed start: %+v, want stopped with the error", state)
			}
			if after := m.runtimeFingerprint(); !playbackFingerprintChanged(before, after) || after.streamError != refused.Error() {
				t.Fatal("the player topic does not publish the error")
			}
			if m.playlist.Index() != 0 || len(engine.playCalls) != 1 {
				t.Fatalf("index = %d, starts = %v, want a stop on the track that the user started", m.playlist.Index(), engine.playCalls)
			}
			tt.end(t, &m)
			if got := m.ipcState().Player.StreamError; got != "" {
				t.Fatalf("stream_error = %q after %s, want none", got, tt.name)
			}
		})
	}
}

// While a track loads, the engine still holds the stream before it. The state
// does not give the error of that stream to the new track.
func TestStateHidesTheErrorOfTheStreamBefore(t *testing.T) {
	broken := playlist.Track{Path: "https://music.example/broken.mp3", Title: "Broken", Stream: true, DurationSecs: 180}
	engine := &flakyEngine{play: func(path string, _ time.Duration) flakyPlay {
		if path == broken.Path {
			return flakyPlay{err: errors.New("unexpected EOF"), ends: true}
		}
		return flakyPlay{}
	}}
	m := newHeadlessModel(t, engine, nil, broken, playlist.Track{Path: "/music/next.flac"})
	settleStarts(&m, m.playCurrentTrack())
	if got := m.ipcState().Player.StreamError; got != "unexpected EOF" {
		t.Fatalf("stream_error = %q, want the error of the broken stream", got)
	}
	start := m.skipNext()
	if state := m.ipcState().Player; !state.Buffering || state.StreamError != "" {
		t.Fatalf("while the next track loads: %+v, want buffering and no error", state)
	}
	settleStarts(&m, start)
	if got := m.ipcState().Player.StreamError; got != "" {
		t.Fatalf("stream_error = %q, want none", got)
	}
}

// An unavailable video that repeat One plays again stops playback. A start
// that the user asks for still skips to the next track.
func TestUnavailableVideoDoesNotRepeatWithoutEnd(t *testing.T) {
	video := playlist.Track{Path: "https://www.youtube.com/watch?v=gone", Title: "Gone", Stream: true}
	next := playlist.Track{Path: "/music/next.flac", Title: "Next"}
	for _, tt := range []struct {
		name   string
		repeat playlist.RepeatMode
		tracks []playlist.Track
		starts int
		index  int
	}{
		{name: "repeat one", repeat: playlist.RepeatOne, tracks: []playlist.Track{video, next}, starts: 1},
		{name: "repeat all with 1 track", repeat: playlist.RepeatAll, tracks: []playlist.Track{video}, starts: 1},
		{name: "repeat all", repeat: playlist.RepeatAll, tracks: []playlist.Track{video, next}, starts: 2, index: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &flakyEngine{}
			engine.play = func(path string, _ time.Duration) flakyPlay {
				if path == video.Path && len(engine.playCalls) < 20 {
					return flakyPlay{refused: errors.New("yt-dlp: Video unavailable")}
				}
				return flakyPlay{}
			}
			m := newHeadlessModel(t, engine, nil, tt.tracks...)
			m.playlist.SetRepeat(tt.repeat)
			playFor(t, &m, 5)

			if len(engine.playCalls) != tt.starts || m.playlist.Index() != tt.index || engine.playing != (tt.index == 1) {
				t.Fatalf("starts = %d, index = %d, playing = %v, want %d starts at index %d", len(engine.playCalls), m.playlist.Index(), engine.playing, tt.starts, tt.index)
			}
		})
	}
}

// A feed that does not load is a track that does not start. When the queue
// reached the feed by itself, it also moves past an episode that does not start.
func TestQueueSkipsAFeedThatDoesNotLoad(t *testing.T) {
	first := playlist.Track{Path: "/music/first.flac", Title: "First"}
	feed := playlist.Track{Path: "https://pod.example/feed.xml", Title: "Show", Feed: true}
	last := playlist.Track{Path: "/music/last.flac", Title: "Last"}
	dead := playlist.Track{Path: "https://pod.example/1.mp3", Title: "One", Stream: true}
	second := playlist.Track{Path: "https://pod.example/2.mp3", Title: "Two", Stream: true}
	for _, tt := range []struct {
		name   string
		tracks []playlist.Track
		err    error
		want   string
		plays  string
	}{
		{name: "feed error", err: errors.New("http status 503"), want: "http status 503", plays: last.Path},
		{name: "empty feed", want: "no episodes found in feed", plays: last.Path},
		{name: "dead first episode", tracks: []playlist.Track{dead, second}, want: "Skipped One: http status 410", plays: second.Path},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &flakyEngine{play: playsUnless(map[string]error{dead.Path: errors.New("http status 410")}, first.Path)}
			m := newHeadlessModel(t, engine, nil, first, feed, last)
			playFor(t, &m, 0)
			// The tick returns the command that loads the feed. The test does
			// not run it, because it uses the network.
			updated, _ := m.Update(tickMsg(time.Now()))
			m = updated.(Model)
			if m.playlist.Index() != 1 || !m.feedLoading {
				t.Fatalf("index = %d, loading = %v, want the feed to load", m.playlist.Index(), m.feedLoading)
			}
			if len(engine.preloadCalls) != 0 {
				t.Fatalf("preloads = %v, want none, because a feed has no audio", engine.preloadCalls)
			}
			updated, cmd := m.Update(feedTrackResolvedMsg{tracks: tt.tracks, err: tt.err, gen: m.requests.stream, queue: m.feedRequest})
			m = updated.(Model)
			settleStarts(&m, cmd)

			if got, _ := m.currentPlaybackTrack(); !engine.playing || got.Path != tt.plays || !strings.Contains(m.status.text, tt.want) {
				t.Fatalf("playing = %v, track = %q, status = %q, want %q", engine.playing, got.Path, m.status.text, tt.plays)
			}
		})
	}
}

// A song can end while the feed that the user chose still loads. The queue then
// waits, because the start of another track drops the episodes. It moves past the
// feed only when the feed does not load.
func TestQueueWaitsWhileAFeedLoads(t *testing.T) {
	song := playlist.Track{Path: "https://music.example/song.mp3", Title: "Song", Stream: true, DurationSecs: 180}
	feed := playlist.Track{Path: "https://pod.example/feed.xml", Title: "Show", Feed: true}
	last := playlist.Track{Path: "/music/last.flac", Title: "Last"}
	episode := playlist.Track{Path: "https://pod.example/1.mp3", Title: "One", Stream: true, DurationSecs: 3600}
	full := &player.BufferError{Dir: "/var/tmp", Err: errors.New("no space left on device")}
	for _, tt := range []struct {
		name string
		song flakyPlay
		err  error // the feed does not load
		want string
	}{
		{name: "the song plays on", song: flakyPlay{until: time.Minute}, want: episode.Path},
		{name: "the song ends", song: flakyPlay{until: 3 * time.Minute, ends: true}, want: episode.Path},
		{name: "the disk is full", song: flakyPlay{until: time.Minute, err: full, ends: true}, want: episode.Path},
		{name: "the feed does not load", song: flakyPlay{until: 3 * time.Minute, ends: true}, err: errors.New("http status 503"), want: last.Path},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &flakyEngine{play: func(path string, _ time.Duration) flakyPlay {
				if path == song.Path {
					return tt.song
				}
				return flakyPlay{}
			}}
			m := newHeadlessModel(t, engine, nil, song, feed, last)
			playFor(t, &m, 0)
			// The test gives the answer of the feed, so nothing sends the request.
			m.playIndex(1)
			answer := feedTrackResolvedMsg{err: tt.err, gen: m.requests.stream, queue: m.feedRequest}
			if tt.err == nil {
				answer.tracks = []playlist.Track{episode}
			}
			tickFor(t, &m, 20)
			if len(engine.playCalls) != 1 || len(engine.preloadCalls) != 0 || m.playlist.Index() != 1 {
				t.Fatalf("starts = %v, preloads = %v, index = %d while the feed loads, want no other track", engine.playCalls, engine.preloadCalls, m.playlist.Index())
			}
			settleStarts(&m, sendMsg(&m, answer))
			tickFor(t, &m, 5)
			if got, _ := m.currentPlaybackTrack(); !engine.playing || got.Path != tt.want {
				t.Fatalf("playing = %v, track = %q, starts = %v, want %q", engine.playing, got.Path, engine.playCalls, tt.want)
			}
			if tt.err != nil && !strings.Contains(m.status.text, "Couldn't play Show — "+tt.err.Error()) {
				t.Fatalf("status = %q, want the error of the feed", m.status.text)
			}
		})
	}
}

// A track can still start when the user plays a feed. Its failure does not drop
// the feed, and neither does a resume of a station.
func TestFeedOutlastsTheTrackBeforeIt(t *testing.T) {
	video := playlist.Track{Path: "https://www.youtube.com/watch?v=dead", Title: "Video", Stream: true, DurationSecs: 180}
	station := playlist.Track{
		Path: "https://old.example/live", Title: "Station", Stream: true, Realtime: true,
		ProviderMeta: map[string]string{"radio.name": "Station"},
	}
	moved := station
	moved.Path = "https://new.example/live"
	feed := playlist.Track{Path: "https://pod.example/feed.xml", Title: "Show", Feed: true}
	last := playlist.Track{Path: "/music/last.flac", Title: "Last"}
	episode := playlist.Track{Path: "https://pod.example/1.mp3", Title: "One", Stream: true, DurationSecs: 3600}
	refused := map[string]error{video.Path: errors.New("yt-dlp: Video unavailable"), station.Path: errors.New("http status 404")}
	for _, tt := range []struct {
		name   string
		first  playlist.Track
		plays  bool // the first track plays when the user plays the feed
		row    string
		starts []string
	}{
		{name: "an unavailable video", first: video, row: video.Path, starts: []string{video.Path}},
		{name: "a station that moved", first: station, row: moved.Path, starts: []string{station.Path}},
		{name: "a pause and a resume of a station", first: moved, plays: true, row: moved.Path, starts: []string{moved.Path}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &flakyEngine{play: playsUnless(refused)}
			directory := &stationRefreshTestProvider{commandsTestProvider: commandsTestProvider{name: "Radio"}, next: moved}
			m := newHeadlessModel(t, engine, []provider.Entry{{Key: "radio", Name: "Radio", Provider: directory}}, tt.first, feed, last)
			fireTicksAtOnce(t)
			start := m.playCurrentTrack()
			if tt.plays {
				settleStarts(&m, start)
				start = nil
			}
			// The test gives the answer of the feed, so nothing sends the request.
			m.playIndex(1)
			answer := feedTrackResolvedMsg{tracks: []playlist.Track{episode}, gen: m.requests.stream, queue: m.feedRequest}
			if tt.plays {
				m.togglePlayPause()
				start = m.togglePlayPause()
			}
			for range 3 { // the start, the lookup of the station and its answer
				start = run(&m, start)
			}
			if m.playlist.Index() != 1 || !m.feedRowLoads() || !slices.Equal(engine.playCalls, tt.starts) {
				t.Fatalf("index = %d, feed loads = %v, starts = %v, want the feed to load after %v", m.playlist.Index(), m.feedRowLoads(), engine.playCalls, tt.starts)
			}
			if first, _ := m.playlist.Track(0); first.Path != tt.row || engine.playing != tt.plays || engine.paused {
				t.Fatalf("first row = %q, playing = %v, paused = %v", first.Path, engine.playing, engine.paused)
			}

			settleStarts(&m, sendMsg(&m, answer))
			if got, _ := m.currentPlaybackTrack(); !engine.playing || got.Path != episode.Path {
				t.Fatalf("playing = %v, track = %q, want the episode", engine.playing, got.Path)
			}
		})
	}
}

// The state holds the error of a feed that the user started, but not while
// another track plays. The start of a feed clears an older error.
func TestStateHoldsTheErrorOfAFeedThatDoesNotLoad(t *testing.T) {
	song := playlist.Track{Path: "/music/song.flac", Title: "Song"}
	dead := playlist.Track{Path: "/music/dead.flac", Title: "Dead"}
	feed := playlist.Track{Path: "https://pod.example/feed.xml", Title: "Show", Feed: true}
	for _, tt := range []struct {
		name  string
		first playlist.Track
		err   error
		want  string
	}{
		{name: "nothing plays", first: dead, err: errors.New("http status 503"), want: "http status 503"},
		{name: "nothing plays, empty feed", first: dead, want: "no episodes found in feed"},
		{name: "a song plays", first: song, err: errors.New("http status 503")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &flakyEngine{play: playsUnless(map[string]error{dead.Path: errors.New("no such file or directory")})}
			m := newHeadlessModel(t, engine, nil, tt.first, feed)
			settleStarts(&m, m.playCurrentTrack())
			runIPC(t, &m, "queue.play", ipc.Params{Index: new(1)}).mustOK(t)
			if got := m.ipcState().Player.StreamError; got != "" {
				t.Fatalf("stream_error = %q while the feed loads, want none", got)
			}
			updated, _ := m.Update(feedTrackResolvedMsg{err: tt.err, gen: m.requests.stream, queue: m.feedRequest})
			m = updated.(Model)
			if got := m.ipcState().Player.StreamError; got != tt.want {
				t.Fatalf("stream_error = %q, want %q", got, tt.want)
			}
		})
	}
}

// The batch that continues a queue starts by itself, so the queue moves past
// a track of it that does not start.
func TestContinuedQueueSkipsATrackThatDoesNotStart(t *testing.T) {
	last := playlist.Track{Path: "/music/last.flac", Title: "Last"}
	engine := &flakyEngine{play: playsUnless(map[string]error{"/music/dead.flac": errors.New("no such file or directory")})}
	m := newHeadlessModel(t, engine, nil, last)
	m.queueContinue = queueContinueState{request: 1, after: &last, loading: true, resume: true}
	updated, cmd := m.Update(queueContinuedMsg{request: 1, after: last, tracks: []playlist.Track{{Path: "/music/dead.flac"}, {Path: "/music/good.flac"}}})
	m = updated.(Model)
	settleStarts(&m, cmd)

	if got, _ := m.currentPlaybackTrack(); !engine.playing || got.Path != "/music/good.flac" {
		t.Fatalf("playing = %v, track = %q, want the second track of the batch", engine.playing, got.Path)
	}
}

// A track that is added while the queue skips dead tracks stays in the queue
// when nothing plays.
func TestQueueKeepsAnEditWhileItSkips(t *testing.T) {
	refused := map[string]error{}
	tracks := []playlist.Track{{Path: "/music/first.flac"}}
	for i := range 3 {
		path := fmt.Sprintf("/music/dead-%d.flac", i)
		refused[path] = fmt.Errorf("open %s: no such file or directory", path)
		tracks = append(tracks, playlist.Track{Path: path})
	}
	engine := &flakyEngine{play: playsUnless(refused, tracks[0].Path)}
	m := newHeadlessModel(t, engine, nil, tracks[:3]...)
	playFor(t, &m, 0)
	updated, cmd := m.Update(tickMsg(time.Now()))
	m = updated.(Model)
	skip := settlePlay(t, &m, cmd)
	if m.playlist.Index() != 2 {
		t.Fatalf("index = %d, want the second dead track to start", m.playlist.Index())
	}
	runIPC(t, &m, "queue.add", ipc.Params{Tracks: []ipc.Track{{Path: tracks[3].Path}}}).mustOK(t)
	settleStarts(&m, skip)

	state := m.ipcState()
	if engine.playing || state.Queue.Length != 4 || state.Queue.Index != 2 || state.Player.StreamError != refused[tracks[2].Path].Error() {
		t.Fatalf("playing = %v, length = %d, index = %d, stream_error = %q, want 4 tracks and a stop at index 2", engine.playing, state.Queue.Length, state.Queue.Index, state.Player.StreamError)
	}
}
