package model

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/ui"
)

type playbackFakeEngine struct {
	playing             bool
	gaplessAdvanced     bool
	drained             bool
	paused              bool
	ytdlSeek            bool
	live                bool
	seekable            bool
	position            time.Duration
	duration            time.Duration
	lastPlayedDuration  time.Duration
	seekErr             error
	seekYTDLErr         error
	playCalls           []string
	seekCalls           []time.Duration
	seekYTDLCalls       []time.Duration
	playAtOffsets       []time.Duration
	preloadCalls        []string
	preloadErr          error
	clearPreloadCalls   int
	cancelSeekCalls     int
	cancelSeekYTDLCalls int
	stopCalls           int
	playGeneration      uint64
	preloadGeneration   uint64
	hasPreload          bool
	eqBands             [eqBandCount]float64
	speed               float64 // 0 reads as the default speed 1.0
	realTime            bool    // the track plays only at 1.0x
	volume              float64
	muted               bool
	mono                bool
	streamTitle         string
	streamTitleICY      bool
	playErr             error // PlayAt and PlayAtForGeneration fail with it
	streamErr           error // StreamErr returns it
	startsAtOffset      bool  // PlayAt moves position to its offset, as a seekable decoder does
	missedStartErr      error // MissedStart returns it with the last offset of PlayAt
	seekWaits           bool
}

func (f *playbackFakeEngine) PlayAt(path string, _, offset time.Duration) error {
	if f.playErr != nil {
		return f.playErr
	}
	f.playAtOffsets = append(f.playAtOffsets, offset)
	if f.startsAtOffset {
		f.position = offset
	}
	f.playing = true
	f.paused = false
	f.playCalls = append(f.playCalls, path)
	return nil
}
func (f *playbackFakeEngine) SetPlaybackGeneration(generation uint64) {
	f.playGeneration = generation
}
func (f *playbackFakeEngine) PlayAtForGeneration(path string, dur, offset time.Duration, generation uint64) error {
	if f.playGeneration != generation {
		return nil
	}
	return f.PlayAt(path, dur, offset)
}
func (f *playbackFakeEngine) MissedStart() (time.Duration, error) {
	if f.missedStartErr == nil {
		return 0, nil
	}
	return f.playAtOffsets[len(f.playAtOffsets)-1], f.missedStartErr
}
func (f *playbackFakeEngine) BeginPreload() uint64 {
	f.preloadGeneration++
	return f.preloadGeneration
}
func (f *playbackFakeEngine) PreloadForGeneration(path string, _ time.Duration, generation uint64) error {
	if f.preloadGeneration != generation {
		return nil
	}
	f.preloadCalls = append(f.preloadCalls, path)
	return f.preloadErr
}
func (f *playbackFakeEngine) ClearPreload() {
	f.clearPreloadCalls++
	f.preloadGeneration++
	f.hasPreload = false
}
func (f *playbackFakeEngine) Stop() {
	f.stopCalls++
	f.playing, f.paused = false, false
}
func (f *playbackFakeEngine) Close()       {}
func (f *playbackFakeEngine) TogglePause() { f.paused = !f.paused }
func (f *playbackFakeEngine) Seek(d time.Duration) error {
	f.seekCalls = append(f.seekCalls, d)
	return f.seekErr
}
func (f *playbackFakeEngine) SeekYTDL(d time.Duration) error {
	f.seekYTDLCalls = append(f.seekYTDLCalls, d)
	return f.seekYTDLErr
}
func (f *playbackFakeEngine) CancelSeek()        { f.cancelSeekCalls++ }
func (f *playbackFakeEngine) CancelSeekYTDL()    { f.cancelSeekYTDLCalls++ }
func (f *playbackFakeEngine) IsPlaying() bool    { return f.playing }
func (f *playbackFakeEngine) IsPaused() bool     { return f.paused }
func (f *playbackFakeEngine) Drained() bool      { return f.drained }
func (f *playbackFakeEngine) HasPreload() bool   { return f.hasPreload }
func (f *playbackFakeEngine) Seekable() bool     { return f.seekable }
func (f *playbackFakeEngine) IsYTDLSeek() bool   { return f.ytdlSeek }
func (f *playbackFakeEngine) IsLiveStream() bool { return f.live }
func (f *playbackFakeEngine) SeekWaits() bool {
	return f.seekWaits
}
func (f *playbackFakeEngine) GaplessAdvanced() bool {
	if !f.gaplessAdvanced {
		return false
	}
	f.gaplessAdvanced = false
	return true
}
func (f *playbackFakeEngine) LastPlayedDuration() time.Duration { return f.lastPlayedDuration }
func (f *playbackFakeEngine) Position() time.Duration           { return f.position }
func (f *playbackFakeEngine) Duration() time.Duration           { return f.duration }
func (f *playbackFakeEngine) PositionAndDuration() (time.Duration, time.Duration) {
	return f.position, f.duration
}
func (f *playbackFakeEngine) SetVolumeMin(float64)                   {}
func (f *playbackFakeEngine) VolumeMin() float64                     { return -50 }
func (f *playbackFakeEngine) SetVolume(db float64)                   { f.volume = db }
func (f *playbackFakeEngine) Volume() float64                        { return f.volume }
func (f *playbackFakeEngine) SetMuted(muted bool)                    { f.muted = muted }
func (f *playbackFakeEngine) Muted() bool                            { return f.muted }
func (f *playbackFakeEngine) DecodedSampleRate() int                 { return 44100 }
func (f *playbackFakeEngine) ToggleMono()                            { f.mono = !f.mono }
func (f *playbackFakeEngine) Mono() bool                             { return f.mono }
func (f *playbackFakeEngine) SetEQBand(band int, gain float64)       { f.eqBands[band] = gain }
func (f *playbackFakeEngine) EQBands() [10]float64                   { return f.eqBands }
func (f *playbackFakeEngine) StreamErr() error                       { return f.streamErr }
func (f *playbackFakeEngine) StreamTitle() string                    { return f.streamTitle }
func (f *playbackFakeEngine) StreamTitleICY() bool                   { return f.streamTitleICY }
func (f *playbackFakeEngine) StreamBytes() (downloaded, total int64) { return 0, 0 }
func (f *playbackFakeEngine) SamplesInto([]float64) int              { return 0 }
func (f *playbackFakeEngine) WaveformSamplesInto([]float64) int      { return 0 }
func (f *playbackFakeEngine) StereoSamplesInto([][2]float64) int     { return 0 }
func (f *playbackFakeEngine) SampleRate() int                        { return 44100 }

// SetSpeed clamps like player.Player, so the speed keys see the same limits.
func (f *playbackFakeEngine) SetSpeed(ratio float64) { f.speed = max(min(ratio, 2.0), 0.25) }
func (f *playbackFakeEngine) Speed() float64 {
	if f.speed == 0 {
		return 1
	}
	return f.speed
}
func (f *playbackFakeEngine) TrackSpeed() float64 {
	if f.realTime {
		return 1
	}
	return f.Speed()
}

func TestApplyResumeRestartsMixcloudAtSavedPosition(t *testing.T) {
	track := playlist.Track{
		Title:        "Saved show",
		Path:         "https://www.mixcloud.com/creator/saved-show/",
		Stream:       true,
		DurationSecs: 3600,
	}
	player := &playbackFakeEngine{
		playing:  true,
		ytdlSeek: true,
		seekable: true,
		position: 5 * time.Second,
		duration: time.Hour,
	}
	m := Model{player: player, playlist: playlist.New(), playingTrack: track, playingTrackActive: true}
	m.SetResume(track.Path, 90)

	cmd := m.applyResume()
	if cmd == nil {
		t.Fatal("applyResume() = nil, want asynchronous Mixcloud seek")
	}
	msg, ok := cmd().(seekTickMsg)
	if !ok {
		t.Fatalf("resume command message = %T, want seekTickMsg", msg)
	}
	if msg.err != nil || !msg.resume || msg.target != 90*time.Second {
		t.Fatalf("resume message = %+v, want successful resume at 1m30s", msg)
	}
	if len(player.seekYTDLCalls) != 1 || player.seekYTDLCalls[0] != 85*time.Second {
		t.Fatalf("SeekYTDL calls = %v, want [1m25s]", player.seekYTDLCalls)
	}

	updated, _ := m.Update(msg)
	got := updated.(Model)
	if got.resume.path != "" || got.resume.secs != 0 {
		t.Fatalf("resume state was not cleared after success: %+v", got.resume)
	}
}

func TestStreamPlayedNotifiesOnceWithoutResume(t *testing.T) {
	track := playlist.Track{Title: "Show", Path: "https://www.mixcloud.com/creator/show/", Stream: true}
	pl := playlist.New()
	pl.Add(track)
	notifier := &fakeNotifier{}
	m := Model{
		player:    &playbackFakeEngine{playing: true},
		playlist:  pl,
		notifier:  notifier,
		buffering: true,
	}
	m.requests.stream = 1

	updated, _ := m.Update(streamPlayedMsg{path: track.Path, gen: 1})
	m = updated.(Model)
	if len(notifier.updates) != 1 {
		t.Fatalf("notifier updates = %d, want exactly 1", len(notifier.updates))
	}
}

func TestPlayStreamCmdSkipsSupersededGeneration(t *testing.T) {
	player := &playbackFakeEngine{}
	player.SetPlaybackGeneration(1)
	started := make(chan struct{})
	continueStart := make(chan struct{})
	cmd := playStreamCmd(player, "https://example.com/stream", 0, func() time.Duration {
		close(started)
		<-continueStart
		return 0
	}, 1)
	finished := make(chan tea.Msg, 1)
	go func() { finished <- cmd() }()
	<-started

	player.SetPlaybackGeneration(2)
	close(continueStart)
	<-finished
	if len(player.playCalls) != 0 {
		t.Fatalf("Play calls = %v, want none", player.playCalls)
	}
}

func TestPreloadStreamCmdSkipsSupersededGeneration(t *testing.T) {
	player := &playbackFakeEngine{}
	preloadGen := player.BeginPreload()
	cmd := preloadStreamCmd(player, "https://example.com/stream", 0, nil, 1, preloadGen)
	player.BeginPreload()

	_ = cmd()
	if len(player.preloadCalls) != 0 {
		t.Fatalf("Preload calls = %v, want none", player.preloadCalls)
	}
}

func TestStreamPlayedResumeKeepsNextTrackPreload(t *testing.T) {
	current := playlist.Track{
		Title: "Saved show", Path: "https://www.mixcloud.com/creator/saved-show/", Stream: true, DurationSecs: 3600,
	}
	next := playlist.Track{Title: "Next", Path: "/tmp/next.mp3", DurationSecs: 180}
	pl := playlist.New()
	pl.Add(current, next)
	player := &playbackFakeEngine{playing: true, ytdlSeek: true, seekable: true, duration: time.Hour}
	notifier := &fakeNotifier{}
	m := Model{player: player, playlist: pl, notifier: notifier, buffering: true}
	m.SetResume(current.Path, 90)
	m.requests.stream = 1

	updated, cmd := m.Update(streamPlayedMsg{path: current.Path, gen: 1})
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("streamPlayedMsg command = nil, want resume and preload batch")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatalf("streamPlayedMsg command = %T len=%d, want two-command batch", batch, len(batch))
	}
	if !m.preloading {
		t.Fatal("next track preload was not armed while resuming")
	}
	if len(notifier.updates) != 1 {
		t.Fatalf("notifier updates = %d, want exactly 1", len(notifier.updates))
	}
}

func TestApplyResumeFailureKeepsMixcloudPlayable(t *testing.T) {
	track := playlist.Track{
		Title:        "Saved show",
		Path:         "https://www.mixcloud.com/creator/saved-show/",
		Stream:       true,
		DurationSecs: 3600,
	}
	player := &playbackFakeEngine{
		playing:     true,
		ytdlSeek:    true,
		seekable:    true,
		duration:    time.Hour,
		seekYTDLErr: errors.New("seek not permitted"),
	}
	m := Model{player: player, playlist: playlist.New(), playingTrack: track, playingTrackActive: true}
	m.SetResume(track.Path, 90)

	msg := m.applyResume()().(seekTickMsg)
	updated, _ := m.Update(msg)
	got := updated.(Model)
	if got.resume.path != "" || got.resume.secs != 0 {
		t.Fatalf("failed resume remained armed: %+v", got.resume)
	}
	if !strings.Contains(got.status.text, "playing from the previous position") {
		t.Fatalf("status = %q, want fallback explanation", got.status.text)
	}
}

func TestQuitCapturesMixcloudResumePosition(t *testing.T) {
	track := playlist.Track{
		Title:        "Partly played show",
		Path:         "https://www.mixcloud.com/creator/partly-played/",
		Stream:       true,
		DurationSecs: 3600,
	}
	context := []playlist.Track{
		{Title: "Earlier", Path: "https://www.mixcloud.com/creator/earlier/", Stream: true},
		track,
		{Title: "Later", Path: "https://www.mixcloud.com/creator/later/", Stream: true},
	}
	player := &playbackFakeEngine{playing: true, position: 12*time.Minute + 34*time.Second}
	m := Model{player: player, playingTrack: track, playingTrackActive: true, playbackContext: context}

	m.quit()
	gotPath, gotSecs := m.ResumeState()
	if gotPath != track.Path || gotSecs != 754 {
		t.Fatalf("exit resume = (%q, %d), want (%q, 754)", gotPath, gotSecs, track.Path)
	}
	gotContext, gotIndex := m.ResumeContext()
	if len(gotContext) != 3 || gotIndex != 1 || gotContext[gotIndex].Path != track.Path {
		t.Fatalf("exit context = len:%d index:%d tracks:%+v", len(gotContext), gotIndex, gotContext)
	}
}

// Quit keeps a resume position only for a track that can seek back to it. A
// live stream has no position to return to, also when only the player knows
// that it is live.
func TestQuitResumeSkipsLiveStreams(t *testing.T) {
	tests := []struct {
		name   string
		track  playlist.Track
		engine playbackFakeEngine
		want   bool
	}{
		{name: "local file", track: playlist.Track{Path: "/music/song.flac"}, want: true},
		{name: "podcast stream", track: playlist.Track{Path: "https://cdn.example.com/ep.mp3", Stream: true}, engine: playbackFakeEngine{duration: time.Hour}, want: true},
		{name: "radio station", track: playlist.Track{Path: "https://radio.example.com/live", Stream: true, Realtime: true}},
		{name: "stream the player found live", track: playlist.Track{Path: "https://radio.example.com/live", Stream: true}, engine: playbackFakeEngine{live: true}},
		{name: "youtube video", track: playlist.Track{Path: "https://www.youtube.com/watch?v=a", Stream: true}, engine: playbackFakeEngine{duration: time.Hour}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := tt.engine
			engine.playing, engine.position = true, 42*time.Second
			m := Model{player: &engine, playingTrack: tt.track, playingTrackActive: true}

			m.quit()
			gotPath, gotSecs := m.ResumeState()
			if saved := gotPath == tt.track.Path && gotSecs == 42; saved != tt.want {
				t.Fatalf("exit resume = (%q, %d), want saved %v", gotPath, gotSecs, tt.want)
			}
		})
	}
}

// The quit message of media controls and headless signals keeps the resume
// position, as the q key does.
func TestQuitMsgCapturesResumePosition(t *testing.T) {
	track := playlist.Track{Title: "Song", Path: "/music/song.flac", DurationSecs: 240}
	pl := playlist.New()
	pl.Add(track)
	player := &playbackFakeEngine{playing: true, position: 42 * time.Second}
	m := Model{player: player, playlist: pl}

	updated, cmd := m.Update(playback.QuitMsg{})
	m = updated.(Model)
	if path, secs := m.ResumeState(); path != track.Path || secs != 42 {
		t.Fatalf("resume state = (%q, %d), want (%q, 42)", path, secs, track.Path)
	}
	if cmd == nil {
		t.Fatal("QuitMsg returned no command, want tea.Quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok || !m.quitting {
		t.Fatalf("quitting = %v, want a quit", m.quitting)
	}
}

// closingEngine stops when it closes, as the real player does.
type closingEngine struct {
	*playbackFakeEngine
	closed bool
}

func (e *closingEngine) Close() { e.playing, e.closed = false, true }

// Quit saves the position before it closes the player, because a closed
// terminal can end cliamp during the close. A second quit message saves
// nothing more.
func TestQuitSavesThePositionFirst(t *testing.T) {
	for _, tt := range []struct {
		name  string
		track playlist.Track
		want  []int
	}{
		{name: "local file", track: playlist.Track{Path: "/music/song.flac"}, want: []int{42}},
		{name: "radio station", track: playlist.Track{Path: "https://radio.example.com/live", Stream: true, Realtime: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &closingEngine{playbackFakeEngine: &playbackFakeEngine{playing: true, position: 42 * time.Second}}
			m := Model{player: engine, playingTrack: tt.track, playingTrackActive: true}
			var saved []int
			m.SetExitSaver(func(m Model) {
				if engine.closed {
					t.Error("the player closed before the save")
				}
				if path, secs := m.ResumeState(); path == tt.track.Path {
					saved = append(saved, secs)
				}
			})
			for range 2 {
				next, _ := m.Update(playback.QuitMsg{})
				m = next.(Model)
			}
			if !engine.closed || !slices.Equal(saved, tt.want) {
				t.Fatalf("closed = %v, saved positions = %v, want %v", engine.closed, saved, tt.want)
			}
		})
	}
}

func TestNavTrackPlaybackKeepsCompleteAlbumContext(t *testing.T) {
	player := &playbackFakeEngine{}
	p := playlist.New()
	album := []playlist.Track{
		{Title: "One", Path: "https://example.com/one", Stream: true},
		{Title: "Two", Path: "https://example.com/two", Stream: true},
		{Title: "Three", Path: "https://example.com/three", Stream: true},
	}
	m := Model{
		player:   player,
		playlist: p,
		vis:      ui.NewVisualizer(float64(player.SampleRate())),
		navBrowser: navBrowserState{
			tracks: album,
			cursor: 1,
		},
	}
	m.SetResumeSaver(func(playlist.Track, int, []playlist.Track, int) {})

	if cmd := m.handleNavTrackListKey(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd == nil {
		t.Fatal("handleNavTrackListKey(Enter) = nil, want playback command")
	}
	if len(m.playbackContext) != 3 || m.playbackContext[0].Title != "One" || m.playbackContext[2].Title != "Three" {
		t.Fatalf("playback context = %+v, want complete album", m.playbackContext)
	}
	if tracks := p.Tracks(); len(tracks) != 2 || tracks[0].Title != "Two" {
		t.Fatalf("live queue = %+v, want playback queue from selected track", tracks)
	}
}

func TestBeginPlaybackPersistsActualTrackAndCompleteContextImmediately(t *testing.T) {
	player := &playbackFakeEngine{}
	pl := playlist.New()
	album := make([]playlist.Track, 12)
	for i := range album {
		album[i] = playlist.Track{Title: fmt.Sprintf("Track %d", i+1), Path: fmt.Sprintf("https://example.com/%d", i+1), Stream: true}
	}
	m := Model{player: player, playlist: pl}
	var savedTrack playlist.Track
	var savedContext []playlist.Track
	var savedIndex, savedPosition int
	m.SetResumeSaver(func(track playlist.Track, positionSec int, context []playlist.Track, contextIndex int) {
		savedTrack = track
		savedPosition = positionSec
		savedContext = context
		savedIndex = contextIndex
	})
	album = playlist.WithPlaybackContext(album)
	pl.Add(album[11])

	m.beginPlaybackTrack(album[11])

	if savedTrack.Title != "Track 12" || savedIndex != 11 || savedPosition != 0 {
		t.Fatalf("saved playback = track:%q index:%d position:%d", savedTrack.Title, savedIndex, savedPosition)
	}
	if len(savedContext) != 12 {
		t.Fatalf("saved context length = %d, want 12", len(savedContext))
	}
}

func TestTickResumeSavePersistsPositionAndThrottlesWrites(t *testing.T) {
	track := playlist.Track{Title: "Track 12", Path: "https://example.com/12", Stream: true}
	player := &playbackFakeEngine{playing: true}
	pl := playlist.New()
	pl.Add(track)
	m := Model{player: player, playlist: pl, playingTrack: track, playingTrackActive: true, playbackContext: []playlist.Track{track}}
	var positions []int
	m.SetResumeSaver(func(_ playlist.Track, positionSec int, _ []playlist.Track, _ int) {
		positions = append(positions, positionSec)
	})
	base := time.Now()
	player.position = 42 * time.Second

	m.tickResumeSave(base)
	player.position = 43 * time.Second
	m.tickResumeSave(base.Add(time.Second))
	player.position = 47 * time.Second
	m.tickResumeSave(base.Add(resumeSaveInterval))

	if !slices.Equal(positions, []int{42, 47}) {
		t.Fatalf("saved positions = %v, want [42 47]", positions)
	}
}

func TestNavTrackListQueueStartsQueuedTrackWhenStopped(t *testing.T) {
	player := &playbackFakeEngine{}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Existing", Path: "https://example.com/existing", Stream: true},
		{Title: "Other", Path: "https://example.com/other", Stream: true},
	})
	p.SetIndex(0)

	m := Model{
		player:   player,
		playlist: p,
		vis:      ui.NewVisualizer(float64(player.SampleRate())),
		navBrowser: navBrowserState{
			tracks: []playlist.Track{
				{Title: "Queued", Path: "https://example.com/queued", Stream: true},
			},
		},
	}

	cmd := m.handleNavTrackListKey(tea.KeyPressMsg{Text: "q"})
	if cmd == nil {
		t.Fatal("handleNavTrackListKey(q) = nil, want command")
	}
	if current, idx := m.playlist.Current(); current.Title != "Queued" || idx != 2 {
		t.Fatalf("current = (%q,%d), want (\"Queued\",2)", current.Title, idx)
	}
	if m.plCursor != 2 {
		t.Fatalf("plCursor = %d, want 2", m.plCursor)
	}
	if p.QueueLen() != 0 {
		t.Fatalf("QueueLen() = %d, want 0 after starting queued track", p.QueueLen())
	}
}

func TestTogglePlayPauseRestartsQueuedCurrentTrack(t *testing.T) {
	player := &playbackFakeEngine{}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Base", Path: "base.mp3", DurationSecs: 180},
		{Title: "Other", Path: "other.mp3", DurationSecs: 180},
		{Title: "Queued", Path: "queued.mp3", DurationSecs: 180},
	})
	p.SetIndex(0)
	p.Queue(2)
	if track, ok := p.Next(); !ok || track.Title != "Queued" {
		t.Fatalf("Next() = (%q,%t), want (\"Queued\",true)", track.Title, ok)
	}
	if !p.CurrentIsQueued() {
		t.Fatal("CurrentIsQueued() = false, want true")
	}

	m := Model{
		player:   player,
		playlist: p,
		vis:      ui.NewVisualizer(float64(player.SampleRate())),
	}

	settlePlay(t, &m, m.togglePlayPause())

	if len(player.playCalls) != 1 || player.playCalls[0] != "queued.mp3" {
		t.Fatalf("playCalls = %v, want [queued.mp3]", player.playCalls)
	}
	if current, idx := m.playlist.Current(); current.Title != "Queued" || idx != 2 {
		t.Fatalf("current = (%q,%d), want (\"Queued\",2)", current.Title, idx)
	}
}

func TestTogglePlayPauseReconnectsLongPausedYTDLAtCurrentPosition(t *testing.T) {
	player := &playbackFakeEngine{
		playing:  true,
		paused:   true,
		ytdlSeek: true,
		position: 90 * time.Second,
	}
	p := playlist.New()
	p.Replace([]playlist.Track{{
		Title:        "YouTube Music",
		Path:         "https://music.youtube.com/watch?v=dQw4w9WgXcQ",
		Stream:       true,
		DurationSecs: 180,
	}})
	p.SetIndex(0)

	m := Model{
		player:   player,
		playlist: p,
		vis:      ui.NewVisualizer(float64(player.SampleRate())),
		pausedAt: time.Now().Add(-ytdlReconnectPauseThreshold),
	}

	cmd := m.togglePlayPause()
	if cmd == nil {
		t.Fatal("togglePlayPause() = nil, want reconnect command")
	}
	msg := cmd()
	if reconnect, ok := msg.(ytdlUnpauseReconnectMsg); !ok || reconnect.err != nil {
		t.Fatalf("cmd() = %#v, want successful ytdlUnpauseReconnectMsg", msg)
	}
	if len(player.seekYTDLCalls) != 1 || player.seekYTDLCalls[0] != 0 {
		t.Fatalf("seekYTDLCalls = %v, want [0]", player.seekYTDLCalls)
	}
	if !player.paused {
		t.Fatal("reconnect command unpaused the player, want the Update loop to do it")
	}
	if !m.seek.active || m.seek.targetPos != 90*time.Second {
		t.Fatalf("seek state = active:%v target:%s, want active target 1m30s", m.seek.active, m.seek.targetPos)
	}
}

// The unpause of a yt-dlp reconnect belongs to the track that it reconnected.
// A skip or a stop while yt-dlp restarts keeps the engine and the seek state
// that the skip or the stop left.
func TestYTDLUnpauseReconnectFollowsThePlayback(t *testing.T) {
	var second tea.Cmd
	tests := []struct {
		name           string
		during         func(m *Model)
		wantPlaying    bool
		wantPaused     bool
		wantSeekActive bool
		wantSeekTimer  int
		wantPath       string
	}{
		{
			name:        "reconnect lands",
			during:      func(*Model) {},
			wantPlaying: true,
			wantPath:    "https://music.youtube.com/watch?v=dQw4w9WgXcQ",
		},
		{
			name: "skip during the reconnect",
			during: func(m *Model) {
				settlePlay(nil, m, m.skipNext())
				// A debounced seek waits on the new track.
				m.seek.active = true
				m.seek.timer = seekDebounceTicks
			},
			wantPlaying:    true,
			wantSeekActive: true,
			wantSeekTimer:  seekDebounceTicks,
			wantPath:       "two.mp3",
		},
		{
			name:   "stop during the reconnect",
			during: func(m *Model) { m.stopByUser() },
		},
		{
			name:        "second unpause during the reconnect",
			during:      func(m *Model) { second = m.togglePlayPause() },
			wantPlaying: true,
			wantPath:    "https://music.youtube.com/watch?v=dQw4w9WgXcQ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			player := &playbackFakeEngine{playing: true, paused: true, ytdlSeek: true, position: 90 * time.Second}
			p := playlist.New()
			p.Replace([]playlist.Track{
				{Title: "One", Path: "https://music.youtube.com/watch?v=dQw4w9WgXcQ", Stream: true, DurationSecs: 180},
				{Title: "Two", Path: "two.mp3"},
			})
			p.SetIndex(0)
			m := Model{
				player:   player,
				playlist: p,
				vis:      ui.NewVisualizer(float64(player.SampleRate())),
				pausedAt: time.Now().Add(-ytdlReconnectPauseThreshold),
			}
			m.setPlaybackTrack(p.Tracks()[0])

			cmd := m.togglePlayPause()
			if cmd == nil {
				t.Fatal("togglePlayPause() = nil, want reconnect command")
			}
			second = nil
			tt.during(&m)
			for _, c := range []tea.Cmd{cmd, second} {
				if c == nil {
					continue
				}
				msg, ok := c().(ytdlUnpauseReconnectMsg)
				if !ok {
					t.Fatal("reconnect command did not return ytdlUnpauseReconnectMsg")
				}
				m.handleYTDLUnpauseReconnect(msg)
			}

			if player.playing != tt.wantPlaying || player.paused != tt.wantPaused {
				t.Fatalf("engine = playing %v paused %v, want playing %v paused %v",
					player.playing, player.paused, tt.wantPlaying, tt.wantPaused)
			}
			if m.seek.active != tt.wantSeekActive || m.seek.timer != tt.wantSeekTimer {
				t.Fatalf("seek = active %v timer %d, want active %v timer %d",
					m.seek.active, m.seek.timer, tt.wantSeekActive, tt.wantSeekTimer)
			}
			if tt.wantPlaying {
				if track, _ := m.currentPlaybackTrack(); track.Path != tt.wantPath {
					t.Fatalf("playing %q, want %q", track.Path, tt.wantPath)
				}
				if !m.pausedAt.IsZero() {
					t.Fatal("pausedAt still set, want it cleared for the playing track")
				}
			}
		})
	}
}

// After a long pause, a yt-dlp track needs a new stream before it plays on. A
// seek makes a new stream too, so it takes over the end of the pause.
func TestSeekAndUnpauseAfterALongPause(t *testing.T) {
	const page = "https://music.youtube.com/watch?v=dQw4w9WgXcQ"
	space, right := tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, tea.KeyPressMsg{Code: tea.KeyRight}
	type step func(t *testing.T, m *Model) tea.Cmd
	key := func(k tea.KeyPressMsg) step { return func(t *testing.T, m *Model) tea.Cmd { return m.handleKey(k) } }
	delay := func(t *testing.T, m *Model) tea.Cmd { return m.tickSeek(seekDebounceTicks * ui.TickFast) }
	pause := func(t *testing.T, m *Model) tea.Cmd { m.pause(); return nil }
	stop := func(t *testing.T, m *Model) tea.Cmd { m.stopByUser(); return nil }
	for _, tt := range []struct {
		name       string
		steps      []step
		seekErr    error
		wantPaused bool
		want       time.Duration
	}{
		{name: "space", steps: []step{key(space)}, want: 90 * time.Second},
		{name: "right", steps: []step{key(right), delay}, wantPaused: true, want: 95 * time.Second},
		{name: "space, right", steps: []step{key(space), key(right), delay}, want: 95 * time.Second},
		{name: "right, space", steps: []step{key(right), key(space)}, want: 95 * time.Second},
		{name: "right, delay, space", steps: []step{key(right), delay, key(space)}, want: 95 * time.Second},
		{name: "right, delay, right, space", steps: []step{key(right), delay, key(right), key(space)}, want: 100 * time.Second},
		{name: "space, right, failed seek", steps: []step{key(space), key(right), delay}, seekErr: errors.New("no network"), want: 90 * time.Second},
		{name: "space, pause", steps: []step{key(space), pause}, wantPaused: true, want: 90 * time.Second},
		{name: "space, right, pause", steps: []step{key(space), key(right), pause, delay}, wantPaused: true, want: 95 * time.Second},
		{name: "space, right, stop", steps: []step{key(space), key(right), stop, delay}, want: 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			eng := &playbackFakeEngine{
				playing: true, paused: true, ytdlSeek: true, seekable: true,
				position: 90 * time.Second, duration: 3 * time.Minute,
			}
			p := playlist.New()
			p.Replace([]playlist.Track{{Title: "One", Path: page, Stream: true, DurationSecs: 180}})
			m := Model{
				player:   eng,
				playlist: p,
				vis:      ui.NewVisualizer(float64(eng.SampleRate())),
				pausedAt: time.Now().Add(-ytdlReconnectPauseThreshold),
			}
			m.setPlaybackTrack(p.Tracks()[0])

			// The commands run after all keys, and an older one is superseded.
			var cmds []tea.Cmd
			for _, do := range tt.steps {
				if cmd := do(t, &m); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
			for len(cmds) > 0 {
				cmd := cmds[0]
				cmds = cmds[1:]
				before := len(eng.seekYTDLCalls)
				eng.seekYTDLErr = tt.seekErr
				msg := cmd()
				if done, ok := msg.(seekTickMsg); ok && done.err == nil && len(eng.seekYTDLCalls) > before {
					eng.position += eng.seekYTDLCalls[before]
				}
				switch msg := msg.(type) {
				case seekTickMsg:
					if next := m.handleSeekTick(msg); next != nil && m.seek.inFlight {
						cmds = append(cmds, next)
					}
				case ytdlUnpauseReconnectMsg:
					m.handleYTDLUnpauseReconnect(msg)
				}
			}
			if eng.paused != tt.wantPaused {
				t.Errorf("paused = %v, want %v", eng.paused, tt.wantPaused)
			}
			if tt.want != 0 && eng.position != tt.want {
				t.Errorf("position = %v, want %v", eng.position, tt.want)
			}
			if m.seek.unpause {
				t.Error("an unpause still waits")
			}
		})
	}
}

func TestPlayCurrentTrackUnplayableUsesSelectionOrder(t *testing.T) {
	player := &playbackFakeEngine{}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Queued", Path: "https://example.com/queued", Stream: true},
		{Title: "Missing", Unplayable: true},
		{Title: "Replacement", Path: "https://example.com/replacement", Stream: true},
	})
	p.SetIndex(1)
	p.Queue(0)

	m := Model{
		player:   player,
		playlist: p,
		provider: commandsTestProvider{name: "Test"},
		vis:      ui.NewVisualizer(float64(player.SampleRate())),
	}
	m.requests.tracks = 1

	cmd := m.playCurrentTrack()
	if cmd == nil {
		t.Fatal("playCurrentTrack() = nil, want command")
	}
	if idx := m.playlist.Index(); idx != 2 {
		t.Fatalf("playlist.Index() = %d, want 2", idx)
	}
	if m.plCursor != 2 {
		t.Fatalf("plCursor = %d, want 2", m.plCursor)
	}
	if m.status.text != "Track unavailable, skipping..." {
		t.Fatalf("status.text = %q, want %q", m.status.text, "Track unavailable, skipping...")
	}
	if m.status.kind != feedbackWarning {
		t.Fatalf("status.kind = %v, want %v", m.status.kind, feedbackWarning)
	}
	if p.QueueLen() != 1 {
		t.Fatalf("QueueLen() = %d, want 1", p.QueueLen())
	}
}

func TestPlayCurrentTrackUnplayableStopsWhenNoReplacementExists(t *testing.T) {
	player := &playbackFakeEngine{playing: true}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Playing", Path: "playing.mp3", DurationSecs: 2},
		{Title: "Missing", Unplayable: true},
	})
	p.SetIndex(1)

	m := Model{
		player:   player,
		playlist: p,
		vis:      ui.NewVisualizer(float64(player.SampleRate())),
	}

	if cmd := m.playCurrentTrack(); cmd != nil {
		t.Fatalf("playCurrentTrack() = %v, want nil", cmd)
	}
	if len(player.playCalls) != 0 {
		t.Fatalf("playCalls = %v, want none", player.playCalls)
	}
	if player.IsPlaying() {
		t.Fatal("player.IsPlaying() = true, want false")
	}
	if _, idx := m.playlist.Current(); idx != 1 {
		t.Fatalf("current index = %d, want 1", idx)
	}
	if m.status.text != "No available tracks" {
		t.Fatalf("status.text = %q, want %q", m.status.text, "No available tracks")
	}
	if m.status.kind != feedbackWarning {
		t.Fatalf("status.kind = %v, want %v", m.status.kind, feedbackWarning)
	}
}

func modelAfterProviderPlaylistLoadWhilePlaying(t *testing.T) (Model, *playbackFakeEngine) {
	t.Helper()

	player := &playbackFakeEngine{playing: true}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Old", Path: "old.mp3", DurationSecs: 180},
	})
	p.SetIndex(0)

	m := Model{
		player:   player,
		playlist: p,
		provider: commandsTestProvider{name: "Test"},
		vis:      ui.NewVisualizer(float64(player.SampleRate())),
	}
	m.requests.tracks = 1

	updated, _ := m.Update(tracksLoadedMsg{
		tracks: []playlist.Track{
			{Title: "New 1", Path: "new1.mp3", DurationSecs: 180},
			{Title: "New 2", Path: "new2.mp3", DurationSecs: 180},
		},
		providerName: "Test",
		gen:          1,
	})
	m = updated.(Model)

	return m, player
}

func TestProviderPlaylistLoadWhilePlayingKeepsNowPlayingTrack(t *testing.T) {
	m, player := modelAfterProviderPlaylistLoadWhilePlaying(t)

	track, idx := m.currentPlaybackTrack()
	if idx < 0 || track.Title != "Old" {
		t.Fatalf("currentPlaybackTrack() = (%q,%d), want old playing track", track.Title, idx)
	}
	if !m.playbackDetached {
		t.Fatal("playbackDetached = false, want true")
	}
	if player.clearPreloadCalls != 1 {
		t.Fatalf("ClearPreload calls = %d, want 1", player.clearPreloadCalls)
	}
	tracks := m.playlist.Tracks()
	if len(tracks) != 2 || tracks[0].Title != "New 1" || tracks[1].Title != "New 2" {
		t.Fatalf("playlist tracks = %#v, want new provider playlist only", tracks)
	}
	if info := m.renderTrackInfo(); !strings.Contains(info, "Old") {
		t.Fatalf("renderTrackInfo() = %q, want old playing track", info)
	}
}

func TestNextAfterProviderPlaylistLoadStartsFirstNewTrack(t *testing.T) {
	m, player := modelAfterProviderPlaylistLoadWhilePlaying(t)

	settlePlay(t, &m, m.nextTrack())

	if len(player.playCalls) == 0 || player.playCalls[0] != "new1.mp3" {
		t.Fatalf("playCalls = %v, want first new track", player.playCalls)
	}
	if m.playbackDetached {
		t.Fatal("playbackDetached = true, want false")
	}
	track, _ := m.currentPlaybackTrack()
	if track.Title != "New 1" {
		t.Fatalf("currentPlaybackTrack() = %q, want New 1", track.Title)
	}
}

func TestPreloadAfterProviderPlaylistLoadUsesFirstNewTrack(t *testing.T) {
	m, player := modelAfterProviderPlaylistLoadWhilePlaying(t)

	cmd := m.preloadNext()
	if cmd == nil {
		t.Fatal("preloadNext() = nil, want preload command")
	}
	_ = cmd()

	if len(player.preloadCalls) != 1 || player.preloadCalls[0] != "new1.mp3" {
		t.Fatalf("preloadCalls = %v, want first new track", player.preloadCalls)
	}
}

func TestPreloadNextSkipsCurrentYTDLTrackInRepeatOne(t *testing.T) {
	const path = "https://www.youtube.com/watch?v=current"
	player := &playbackFakeEngine{playing: true, duration: time.Minute, position: 50 * time.Second}
	p := playlist.New()
	p.Replace([]playlist.Track{{Title: "Current", Path: path, DurationSecs: 60}})
	p.SetIndex(0)
	p.SetRepeat(playlist.RepeatOne)

	m := Model{player: player, playlist: p}
	if cmd := m.preloadNext(); cmd != nil {
		t.Fatal("preloadNext() returned a command for the current repeat-one yt-dlp track")
	}
	if m.preloading {
		t.Fatal("preloading = true for the current repeat-one yt-dlp track")
	}
	if len(player.preloadCalls) != 0 {
		t.Fatalf("preloadCalls = %v, want none", player.preloadCalls)
	}
}

func TestPreloadNextKeepsDistinctYTDLTrack(t *testing.T) {
	player := &playbackFakeEngine{playing: true, duration: time.Minute, position: 50 * time.Second}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Current", Path: "https://www.youtube.com/watch?v=current", DurationSecs: 60},
		{Title: "Next", Path: "https://www.youtube.com/watch?v=next", DurationSecs: 60},
	})
	p.SetIndex(0)

	m := Model{player: player, playlist: p}
	cmd := m.preloadNext()
	if cmd == nil {
		t.Fatal("preloadNext() = nil, want distinct yt-dlp preload command")
	}
	_ = cmd()
	if len(player.preloadCalls) != 1 || player.preloadCalls[0] != "https://www.youtube.com/watch?v=next" {
		t.Fatalf("preloadCalls = %v, want distinct next URL", player.preloadCalls)
	}
}

func TestPreloadNextSkipsLiveStream(t *testing.T) {
	player := &playbackFakeEngine{playing: true}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Station 1", Path: "https://example.com/one", Stream: true, Realtime: true},
		{Title: "Station 2", Path: "https://example.com/two", Stream: true, Realtime: true},
	})
	p.SetIndex(0)

	m := Model{player: player, playlist: p}
	if cmd := m.preloadNext(); cmd != nil {
		t.Fatal("preloadNext() returned a command for a live stream, want nil")
	}
	if m.preloading {
		t.Fatal("preloading = true for a live stream, want false")
	}
}

func TestPreloadNextSkipsRuntimeDetectedLiveStream(t *testing.T) {
	player := &playbackFakeEngine{playing: true, live: true}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Station 1", Path: "https://example.com/one", Stream: true},
		{Title: "Station 2", Path: "https://example.com/two", Stream: true},
	})
	p.SetIndex(0)

	m := Model{player: player, playlist: p}
	if cmd := m.preloadNext(); cmd != nil {
		t.Fatal("preloadNext() returned a command for a runtime-detected live stream")
	}
}

func TestPreloadNextSkipsUnknownDurationStream(t *testing.T) {
	player := &playbackFakeEngine{playing: true}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Current", Path: "current.mp3"},
		{Title: "Unknown", Path: "https://example.com/unknown", Stream: true},
	})
	p.SetIndex(0)

	m := Model{player: player, playlist: p}
	if cmd := m.preloadNext(); cmd != nil {
		t.Fatal("preloadNext() returned a command without a known stream boundary")
	}
}

func TestDrainedLiveStreamReconnectsCurrentStation(t *testing.T) {
	player := &playbackFakeEngine{playing: true, drained: true}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Station 1", Path: "https://example.com/one", Stream: true, Realtime: true},
		{Title: "Station 2", Path: "https://example.com/two", Stream: true, Realtime: true},
	})
	p.SetIndex(0)

	m := Model{
		player:   player,
		playlist: p,
		vis:      ui.NewVisualizer(float64(player.SampleRate())),
	}
	m.SetVisualizer("none")

	now := time.Now()
	updated, _ := m.Update(tickMsg(now))
	m = updated.(Model)

	if got := m.playlist.Index(); got != 0 {
		t.Fatalf("playlist index = %d, want 0 after live stream drained", got)
	}
	if m.reconnect.at.IsZero() || !m.reconnect.at.After(now) {
		t.Fatalf("reconnect time = %v, want a future retry", m.reconnect.at)
	}
}

func newYTDLLiveDrainModel(player *playbackFakeEngine) Model {
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Live", Path: "https://music.youtube.com/watch?v=live1", Stream: true, Realtime: true},
		{Title: "Next", Path: "https://music.youtube.com/watch?v=next1", Stream: true, DurationSecs: 100},
	})
	p.SetIndex(0)
	m := Model{
		player:   player,
		playlist: p,
		vis:      ui.NewVisualizer(float64(player.SampleRate())),
	}
	m.SetVisualizer("none")
	return m
}

func TestDrainedYTDLLiveStreamReconnectsInPlace(t *testing.T) {
	m := newYTDLLiveDrainModel(&playbackFakeEngine{playing: true, drained: true})

	now := time.Now()
	updated, _ := m.Update(tickMsg(now))
	m = updated.(Model)

	if got := m.playlist.Index(); got != 0 {
		t.Fatalf("playlist index = %d, want 0 after live stream drained", got)
	}
	if m.reconnect.at.IsZero() || !m.reconnect.at.After(now) {
		t.Fatalf("reconnect time = %v, want a future retry", m.reconnect.at)
	}
}

// The live flag is a listing-time snapshot that favorites and saved playlists
// keep. Once the URL serves the finished recording the player knows its
// duration, and the drain is a normal end of track.
func TestDrainedYTDLRecordingWithStaleLiveFlagAdvances(t *testing.T) {
	m := newYTDLLiveDrainModel(&playbackFakeEngine{playing: true, drained: true, duration: 90 * time.Minute})

	updated, _ := m.Update(tickMsg(time.Now()))
	m = updated.(Model)

	if got := m.playlist.Index(); got != 1 {
		t.Fatalf("playlist index = %d, want 1 after the recording finished", got)
	}
	if !m.reconnect.at.IsZero() {
		t.Fatalf("reconnect time = %v, want none", m.reconnect.at)
	}
}

// failYTDLLiveRestart fires the pending reconnect and reports the restart as failed.
func failYTDLLiveRestart(t *testing.T, m Model, path string) Model {
	t.Helper()
	if m.reconnect.at.IsZero() {
		t.Fatal("no restart scheduled")
	}
	updated, _ := m.Update(tickMsg(m.reconnect.at.Add(time.Millisecond)))
	m = updated.(Model)
	updated, _ = m.Update(streamPlayedMsg{path: path, gen: m.requests.stream, err: errors.New("This live stream recording is not available.")})
	return updated.(Model)
}

// A failed restart may be a network outage rather than the end of the
// broadcast, so the stream gets backed-off retries before playback advances.
func TestYTDLLiveStreamThatCannotRestartRetriesThenAdvances(t *testing.T) {
	player := &playbackFakeEngine{playing: true, drained: true}
	m := newYTDLLiveDrainModel(player)
	livePath := m.playlist.Tracks()[0].Path

	now := time.Now()
	updated, _ := m.Update(tickMsg(now))
	m = updated.(Model)
	player.drained = false

	var delays []time.Duration
	for i := 0; i < ytdlLiveDrainRestarts; i++ {
		if got := m.playlist.Index(); got != 0 {
			t.Fatalf("playlist index = %d before restart %d, want 0", got, i+1)
		}
		before := time.Now()
		if i == 0 {
			before = now
		}
		delays = append(delays, m.reconnect.at.Sub(before).Round(time.Second))
		m = failYTDLLiveRestart(t, m, livePath)
	}

	if want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}; !slices.Equal(delays, want) {
		t.Fatalf("restart delays = %v, want %v", delays, want)
	}
	if got := m.playlist.Index(); got != 1 {
		t.Fatalf("playlist index = %d, want 1 after %d failed restarts", got, ytdlLiveDrainRestarts)
	}
	if m.reconnect.ytdlLiveDrain || m.reconnect.attempts != 0 {
		t.Fatalf("reconnect state = %+v, want cleared for the next track", m.reconnect)
	}
}

func TestYTDLLiveStreamRestartThatSucceedsStaysOnStream(t *testing.T) {
	player := &playbackFakeEngine{playing: true, drained: true}
	m := newYTDLLiveDrainModel(player)
	livePath := m.playlist.Tracks()[0].Path

	updated, _ := m.Update(tickMsg(time.Now()))
	m = updated.(Model)
	player.drained = false
	m = failYTDLLiveRestart(t, m, livePath)
	updated, _ = m.Update(tickMsg(m.reconnect.at.Add(time.Millisecond)))
	m = updated.(Model)
	updated, _ = m.Update(streamPlayedMsg{path: livePath, gen: m.requests.stream})
	m = updated.(Model)

	if got := m.playlist.Index(); got != 0 {
		t.Fatalf("playlist index = %d, want 0 after the stream came back", got)
	}
	if m.reconnect.ytdlLiveDrain || !m.reconnect.at.IsZero() {
		t.Fatalf("reconnect state = %+v, want no pending restart after a successful one", m.reconnect)
	}
}

// When the ended stream was the last track nothing else will report the
// stop, so the media controls must already show it.
func TestYTDLLiveStreamThatEndsTheQueueNotifiesStopped(t *testing.T) {
	player := &playbackFakeEngine{playing: true, drained: true}
	m := newYTDLLiveDrainModel(player)
	m.playlist.Replace(m.playlist.Tracks()[:1])
	m.playlist.SetIndex(0)
	notifier := &fakeNotifier{}
	m.notifier = notifier
	livePath := m.playlist.Tracks()[0].Path

	updated, _ := m.Update(tickMsg(time.Now()))
	m = updated.(Model)
	player.drained = false
	for i := 0; i < ytdlLiveDrainRestarts; i++ {
		m = failYTDLLiveRestart(t, m, livePath)
	}

	if len(notifier.updates) == 0 {
		t.Fatal("no playback notification after the last restart failed and the queue ended")
	}
	last := notifier.updates[len(notifier.updates)-1]
	if last.Status != playback.StatusStopped {
		t.Fatalf("last notified status = %v, want stopped", last.Status)
	}
	if _, now := m.playbackState(); last.Track != now.Track {
		t.Fatalf("last notified track = %+v, want the current %+v", last.Track, now.Track)
	}
}

// A start the user asked for that fails stays put, as before.
func TestYTDLLiveStreamFailedFirstStartDoesNotAdvance(t *testing.T) {
	player := &playbackFakeEngine{}
	m := newYTDLLiveDrainModel(player)
	track, _ := m.playlist.Current()

	m.playTrack(track)
	updated, _ := m.Update(streamPlayedMsg{path: track.Path, gen: m.requests.stream, err: errors.New("unavailable")})
	m = updated.(Model)

	if got := m.playlist.Index(); got != 0 {
		t.Fatalf("playlist index = %d, want 0 after a failed first start", got)
	}
}

func TestUnavailableYTDLTrackSkipsToNext(t *testing.T) {
	player := &playbackFakeEngine{}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Gone", Path: "https://www.youtube.com/watch?v=YMwftR69o9w", Stream: true},
		{Title: "Next", Path: "https://www.youtube.com/watch?v=next", Stream: true},
	})
	p.SetIndex(0)
	m := Model{player: player, playlist: p, vis: ui.NewVisualizer(44100)}
	m.SetVisualizer("none")
	track, _ := m.playlist.Current()
	m.playTrack(track)

	updated, cmd := m.Update(streamPlayedMsg{path: track.Path, gen: m.requests.stream, err: errors.New("yt-dlp: exit status 1: ERROR: [youtube] YMwftR69o9w: Video unavailable")})
	m = updated.(Model)
	if m.err != nil {
		t.Fatalf("err = %v, want the failure skipped", m.err)
	}
	if cmd == nil {
		t.Fatal("skip did not start the next track")
	}
	msg := streamPlayedFrom(t, cmd)
	if msg.path != "https://www.youtube.com/watch?v=next" {
		t.Fatalf("next path = %q", msg.path)
	}
}

// Playing another track while a drained live stream waits to restart ends the
// retries, so that track's own failed start stays put like any other.
func TestPlayDuringYTDLLiveRestartWaitDoesNotInheritRetries(t *testing.T) {
	player := &playbackFakeEngine{playing: true, drained: true}
	m := newYTDLLiveDrainModel(player)
	livePath := m.playlist.Tracks()[0].Path

	updated, _ := m.Update(tickMsg(time.Now()))
	m = updated.(Model)
	player.drained = false
	m = failYTDLLiveRestart(t, m, livePath)

	m.playlist.SetIndex(1)
	next, _ := m.playlist.Current()
	m.playTrack(next)
	updated, _ = m.Update(streamPlayedMsg{path: next.Path, gen: m.requests.stream, err: errors.New("unavailable")})
	m = updated.(Model)

	if got := m.playlist.Index(); got != 1 {
		t.Fatalf("playlist index = %d, want 1 after the chosen track failed to start", got)
	}
	if m.reconnect.ytdlLiveDrain || !m.reconnect.at.IsZero() {
		t.Fatalf("reconnect state = %+v, want no retry for a track the user started", m.reconnect)
	}
	if m.err == nil {
		t.Fatal("err = nil, want the failed start reported")
	}
}

func TestGaplessAdvanceDoesNotAlsoDrainNextTrack(t *testing.T) {
	player := &playbackFakeEngine{playing: true, gaplessAdvanced: true, drained: true}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "One", Path: "one.mp3", DurationSecs: 180},
		{Title: "Two", Path: "two.mp3", DurationSecs: 180},
		{Title: "Three", Path: "three.mp3", DurationSecs: 180},
	})
	p.SetIndex(0)

	m := Model{
		player:   player,
		playlist: p,
		vis:      ui.NewVisualizer(float64(player.SampleRate())),
	}
	m.SetVisualizer("none")

	updated, _ := m.Update(tickMsg(time.Now()))
	m = updated.(Model)
	if got := m.playlist.Index(); got != 1 {
		t.Fatalf("playlist index = %d, want one gapless advance to index 1", got)
	}
}

func TestBeginPlaybackTrackFetchesEmbeddedLyricsWithoutNetworkMetadata(t *testing.T) {
	m := Model{lyrics: lyricsState{visible: true}}
	track := playlist.Track{Title: "Local", EmbeddedLyrics: "Line one\nLine two"}

	_, cmd := m.beginPlaybackTrack(track)
	if cmd == nil {
		t.Fatal("beginPlaybackTrack() command = nil, want embedded lyrics command")
	}
	if !m.lyrics.loading {
		t.Fatal("lyrics.loading = false, want true")
	}

	msg, ok := cmd().(lyricsLoadedMsg)
	if !ok {
		t.Fatalf("lyrics command returned %T, want lyricsLoadedMsg", msg)
	}
	if msg.err != nil {
		t.Fatalf("lyrics command error = %v", msg.err)
	}
	if len(msg.lines) != 2 || msg.lines[0].Text != "Line one" || msg.lines[1].Text != "Line two" {
		t.Fatalf("lyrics lines = %+v, want embedded plain text", msg.lines)
	}
}

func TestBeginPlaybackTrackSplitsARemoteSongTitleForLyrics(t *testing.T) {
	m := Model{lyrics: lyricsState{visible: true}}
	track := playlist.Track{Path: "https://example.com/awake.mp3", Title: "Tycho - Awake", Stream: true}

	if _, cmd := m.beginPlaybackTrack(track); cmd == nil {
		t.Fatal("beginPlaybackTrack() command = nil, want a lyrics lookup")
	}
	if !m.lyrics.loading || m.lyrics.query != "Tycho\nAwake" {
		t.Fatalf("lyrics loading = %v, query = %q, want a lookup for Tycho / Awake", m.lyrics.loading, m.lyrics.query)
	}
}

func TestBeginPlaybackTrackCancelsPendingYTDLSeek(t *testing.T) {
	player := &playbackFakeEngine{}
	m := Model{player: player, playlist: playlist.New()}
	m.beginPlaybackTrack(playlist.Track{Path: "https://example.com/track", Stream: true})
	if player.cancelSeekYTDLCalls != 1 {
		t.Fatalf("CancelSeekYTDL calls = %d, want 1", player.cancelSeekYTDLCalls)
	}
}

func TestSupersedingSeekCancelsInFlightSeekAndCommitsNewTarget(t *testing.T) {
	player := &playbackFakeEngine{
		playing:   true,
		seekable:  true,
		seekWaits: true,
		duration:  5 * time.Minute,
	}
	pl := playlist.New()
	pl.Add(playlist.Track{Path: "https://example.com/song.mp3", Stream: true, DurationSecs: 300})
	pl.SetIndex(0)
	m := Model{player: player, playlist: pl}

	// First seek starts in flight.
	cmd := m.seekAbsolute(4 * time.Minute)
	if cmd == nil || !m.seek.inFlight {
		t.Fatal("first seek did not start in flight")
	}

	// Superseding seek cancels the in-flight seek and marks the new target pending.
	cmd2 := m.seekAbsolute(30 * time.Second)
	if cmd2 != nil {
		t.Fatal("second seek should wait for canceled first seek to return")
	}
	if player.cancelSeekCalls != 1 {
		t.Fatalf("CancelSeek calls = %d, want 1", player.cancelSeekCalls)
	}
	if !m.seek.pending || m.seek.targetPos != 30*time.Second {
		t.Fatalf("pending=%v target=%v, want true / 30s", m.seek.pending, m.seek.targetPos)
	}

	// Canceled first seek returns context.Canceled; Model commits the pending 30s target without warning.
	nextCmd := m.handleSeekTick(seekTickMsg{err: context.Canceled, target: 4 * time.Minute, gen: m.seek.gen})
	if nextCmd == nil {
		t.Fatal("handleSeekTick did not commit pending seek after cancel")
	}
	if m.status.text != "" {
		t.Fatalf("unexpected status warning: %q", m.status.text)
	}
	if !m.seek.inFlight || m.seek.pending {
		t.Fatalf("inFlight=%v pending=%v, want true / false", m.seek.inFlight, m.seek.pending)
	}
}

func TestGaplessAdvanceRefreshesLyricsAndArtwork(t *testing.T) {
	player := &playbackFakeEngine{playing: true, gaplessAdvanced: true}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Old", Artist: "Artist", Path: "old.mp3", DurationSecs: 180, EmbeddedLyrics: "old lyric", AlbumArtURL: "file:///old.jpg"},
		{Title: "New", Artist: "Artist", Path: "new.mp3", DurationSecs: 180, EmbeddedLyrics: "[00:01.00]new lyric", AlbumArtURL: "file:///new.jpg"},
	})
	p.SetIndex(0)

	m := Model{
		player:   player,
		playlist: p,
		vis:      ui.NewVisualizer(float64(player.SampleRate())),
		lyrics: lyricsState{
			visible: true,
			query:   "Artist\nOld",
		},
	}
	m.setPlaybackTrack(p.Tracks()[0])
	m.lyrics.lines = nil

	next, cmd := m.Update(tickMsg(time.Now()))
	m2 := next.(Model)
	if cmd == nil {
		t.Fatal("Update() command = nil, want lyric/preload/tick batch")
	}

	track, _ := m2.currentPlaybackTrack()
	if track.Title != "New" {
		t.Fatalf("current track = %q, want New", track.Title)
	}
	if track.AlbumArtURL != "file:///new.jpg" {
		t.Fatalf("AlbumArtURL = %q, want new artwork", track.AlbumArtURL)
	}
	if m2.lyrics.query != "Artist\nNew" {
		t.Fatalf("lyrics.query = %q, want new track query", m2.lyrics.query)
	}
	if !m2.lyrics.loading {
		t.Fatal("lyrics.loading = false, want true for new track fetch")
	}
}

func TestDrainedTrackDoesNotReRecordHistory(t *testing.T) {
	player := &playbackFakeEngine{playing: true, drained: true, duration: 120 * time.Second}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "First", Path: "/tmp/first.mp3"},
		{Title: "Second", Path: "/tmp/second.mp3"},
	})
	p.SetIndex(0)

	store := history.NewAt(filepath.Join(t.TempDir(), "history.toml"))
	m := Model{
		player:       player,
		playlist:     p,
		historyStore: store,
		vis:          ui.NewVisualizer(float64(player.SampleRate())),
	}
	m.SetVisualizer("none")
	updated, cmd := m.Update(tickMsg(time.Now()))
	m = updated.(Model)
	settlePlay(t, &m, cmd)

	entries, err := store.Recent(10)
	if err != nil {
		t.Fatal(err)
	}
	// The finished track is not re-recorded on drain; the next track that
	// auto-starts is recorded at its start.
	if len(entries) != 1 || entries[0].Track.Path != "/tmp/second.mp3" {
		t.Fatalf("history = %+v, want only the auto-started next track", entries)
	}
}

func TestGaplessAdvanceRecordsNewTrackAtStart(t *testing.T) {
	player := &playbackFakeEngine{
		playing:            true,
		gaplessAdvanced:    true,
		lastPlayedDuration: 90 * time.Second,
	}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Old", Path: "/tmp/old.mp3"},
		{Title: "New", Path: "/tmp/new.mp3"},
	})
	p.SetIndex(0)

	store := history.NewAt(filepath.Join(t.TempDir(), "history.toml"))
	m := Model{
		player:       player,
		playlist:     p,
		historyStore: store,
		vis:          ui.NewVisualizer(float64(player.SampleRate())),
	}
	m.SetVisualizer("none")

	m.Update(tickMsg(time.Now()))

	entries, err := store.Recent(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Track.Path != "/tmp/new.mp3" {
		t.Fatalf("history = %+v, want the starting track recorded on gapless advance", entries)
	}
	if m.playlist.Index() != 1 {
		t.Fatalf("playlist index = %d, want 1 after gapless advance", m.playlist.Index())
	}
}

func TestGaplessAdvanceRecordsNewTrackEvenWithoutDuration(t *testing.T) {
	player := &playbackFakeEngine{playing: true, gaplessAdvanced: true}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Old", Path: "/tmp/old.mp3"},
		{Title: "New", Path: "/tmp/new.mp3"},
	})
	p.SetIndex(0)

	store := history.NewAt(filepath.Join(t.TempDir(), "history.toml"))
	m := Model{
		player:       player,
		playlist:     p,
		historyStore: store,
		vis:          ui.NewVisualizer(float64(player.SampleRate())),
	}
	m.SetVisualizer("none")

	m.Update(tickMsg(time.Now()))

	entries, err := store.Recent(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Track.Path != "/tmp/new.mp3" {
		t.Fatalf("history = %+v, want the starting track recorded even with unknown duration", entries)
	}
	if m.playlist.Index() != 1 {
		t.Fatalf("playlist index = %d, want 1 after gapless advance", m.playlist.Index())
	}
}

func TestQueueToggleRearmsGaplessPreload(t *testing.T) {
	player := &playbackFakeEngine{playing: true, hasPreload: true}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Playing", Path: "a.mp3", DurationSecs: 180},
		{Title: "Order next", Path: "b.mp3", DurationSecs: 180},
		{Title: "Queued", Path: "c.mp3", DurationSecs: 180},
	})
	m := Model{
		player:     player,
		playlist:   p,
		plCursor:   2,
		preloadFor: "b.mp3",
	}

	cmd := m.handleKey(tea.KeyPressMsg{Text: "a"})
	if cmd == nil {
		t.Fatal("handleKey(a) = nil, want preload command")
	}
	if got := p.QueueLen(); got != 1 {
		t.Fatalf("QueueLen() = %d, want 1", got)
	}
	if player.clearPreloadCalls != 1 {
		t.Fatalf("ClearPreload calls = %d, want 1", player.clearPreloadCalls)
	}
	cmd()
	if len(player.preloadCalls) != 1 || player.preloadCalls[0] != "c.mp3" {
		t.Fatalf("preloadCalls = %v, want [c.mp3] (queued track, not order-next b.mp3)", player.preloadCalls)
	}
}

// A preload that fails is not retried on every tick. A new track starting gives
// it another try, and a different next track is still armed.
func TestFailedPreloadIsNotRetriedEveryTick(t *testing.T) {
	failed := func(t *testing.T) (Model, *playbackFakeEngine) {
		t.Helper()
		player := &playbackFakeEngine{playing: true, preloadErr: errors.New("decode failed")}
		p := playlist.New()
		p.Replace([]playlist.Track{
			{Title: "A", Path: "a.mp3", DurationSecs: 180},
			{Title: "B", Path: "b.mp3", DurationSecs: 180},
			{Title: "C", Path: "c.mp3", DurationSecs: 180},
		})
		p.SetIndex(0)
		m := Model{player: player, playlist: p, vis: ui.NewVisualizer(float64(player.SampleRate()))}
		m.SetVisualizer("none")
		m.setPlaybackTrack(p.Tracks()[0])

		cmd := m.preloadNext()
		if cmd == nil {
			t.Fatal("preloadNext() = nil, want b.mp3 preload")
		}
		updated, _ := m.Update(cmd())
		m = updated.(Model)
		for range 3 {
			updated, _ = m.Update(tickMsg(time.Now()))
			m = updated.(Model)
			if m.preloading {
				t.Fatal("tick started the failed b.mp3 preload again")
			}
		}
		if len(player.preloadCalls) != 1 || player.preloadCalls[0] != "b.mp3" {
			t.Fatalf("preloadCalls = %v, want one failed attempt for b.mp3", player.preloadCalls)
		}
		return m, player
	}

	t.Run("new track retries", func(t *testing.T) {
		m, _ := failed(t)
		updated, cmd := m.Update(PluginQueueMsg{Op: "jump", Index: 0})
		m = updated.(Model)
		settlePlay(t, &m, cmd)
		if !m.preloading {
			t.Fatal("b.mp3 was not preloaded again after a new track started")
		}
	})

	t.Run("different next track is armed", func(t *testing.T) {
		m, player := failed(t)
		player.preloadErr = nil
		updated, _ := m.Update(PluginQueueMsg{Op: "remove", Index: 1})
		updated, _ = updated.(Model).Update(tickMsg(time.Now()))
		if !updated.(Model).preloading {
			t.Fatal("tick did not arm c.mp3 after the failed b.mp3 was removed")
		}
	})
}

// A reconnect already scheduled when the user stops must not start playback
// again once its timer fires.
func TestStopCancelsScheduledReconnect(t *testing.T) {
	player := &playbackFakeEngine{playing: true, drained: true}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Station 1", Path: "https://example.com/one", Stream: true, Realtime: true},
		{Title: "Station 2", Path: "https://example.com/two", Stream: true, Realtime: true},
	})
	p.SetIndex(0)

	m := Model{
		player:   player,
		playlist: p,
		vis:      ui.NewVisualizer(float64(player.SampleRate())),
	}
	m.SetVisualizer("none")

	updated, _ := m.Update(tickMsg(time.Now()))
	m = updated.(Model)
	retryAt := m.reconnect.at
	if retryAt.IsZero() {
		t.Fatal("no reconnect scheduled after the live stream drained")
	}
	m.handleKey(tea.KeyPressMsg{Text: "s"})
	player.drained = false
	updated, _ = m.Update(tickMsg(retryAt.Add(time.Millisecond)))
	m = updated.(Model)

	if len(player.playCalls) != 0 || m.buffering {
		t.Fatalf("play calls = %v, buffering = %v after stop; want nothing started", player.playCalls, m.buffering)
	}
	if m.err != nil {
		t.Fatalf("err = %v after stop, want the pending reconnect message cleared", m.err)
	}
}

// Stopping while a drained yt-dlp live stream waits to retry ends the retries
// instead of letting them restart it or advance to the next track.
func TestStopCancelsYTDLLiveRestartRetries(t *testing.T) {
	player := &playbackFakeEngine{playing: true, drained: true}
	m := newYTDLLiveDrainModel(player)
	livePath := m.playlist.Tracks()[0].Path

	updated, _ := m.Update(tickMsg(time.Now()))
	m = updated.(Model)
	player.drained = false
	m = failYTDLLiveRestart(t, m, livePath)
	retryAt := m.reconnect.at
	playsBeforeStop := len(player.playCalls)

	m.handleKey(tea.KeyPressMsg{Text: "s"})
	updated, _ = m.Update(tickMsg(retryAt.Add(time.Millisecond)))
	m = updated.(Model)

	if got := m.playlist.Index(); got != 0 {
		t.Fatalf("playlist index = %d after stop, want 0", got)
	}
	if len(player.playCalls) != playsBeforeStop || m.buffering {
		t.Fatalf("play calls = %v, buffering = %v after stop; want nothing started", player.playCalls, m.buffering)
	}
	if m.reconnect != (reconnectState{}) {
		t.Fatalf("reconnect state = %+v after stop, want cleared", m.reconnect)
	}
}

// Stop clears only the reconnect's own message, not an error shown after it.
func TestStopKeepsErrorShownDuringReconnect(t *testing.T) {
	player := &playbackFakeEngine{playing: true, drained: true}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Title: "Station 1", Path: "https://example.com/one", Stream: true, Realtime: true},
	})
	p.SetIndex(0)

	m := Model{
		player:   player,
		playlist: p,
		vis:      ui.NewVisualizer(float64(player.SampleRate())),
	}
	m.SetVisualizer("none")

	updated, _ := m.Update(tickMsg(time.Now()))
	m = updated.(Model)
	if m.reconnect.at.IsZero() {
		t.Fatal("no reconnect scheduled after the live stream drained")
	}
	player.drained = false
	failure := errors.New("provider failed")
	updated, _ = m.Update(feedTrackResolvedMsg{err: failure})
	m = updated.(Model)
	m.handleKey(tea.KeyPressMsg{Text: "s"})

	if m.err == nil || !strings.Contains(m.err.Error(), "provider failed") {
		t.Fatalf("err = %v after stop, want provider failed kept", m.err)
	}
}

// cliamp.track.is_live() and the Model share this rule, so a plugin sees a
// finished recording with a stale yt-dlp live flag as the finite track it is.
func TestPlaysLive(t *testing.T) {
	ytdl := "https://music.youtube.com/watch?v=live1"
	tests := []struct {
		name   string
		track  playlist.Track
		engine *playbackFakeEngine
		want   bool
	}{
		{"yt-dlp live stream", playlist.Track{Path: ytdl, Stream: true, Realtime: true}, &playbackFakeEngine{}, true},
		{"yt-dlp recording with a stale live flag", playlist.Track{Path: ytdl, Stream: true, Realtime: true}, &playbackFakeEngine{duration: 90 * time.Minute}, false},
		{"radio station", playlist.Track{Path: "https://example.com/radio", Stream: true, Realtime: true}, &playbackFakeEngine{duration: time.Minute}, true},
		{"stream the player detected as live", playlist.Track{Path: "https://example.com/stream", Stream: true}, &playbackFakeEngine{live: true}, true},
		{"ordinary track", playlist.Track{Path: "/music/song.flac"}, &playbackFakeEngine{duration: 3 * time.Minute}, false},
		{"yt-dlp live stream with no player", playlist.Track{Path: ytdl, Stream: true, Realtime: true}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var engine player.Engine
			if tt.engine != nil {
				engine = tt.engine
			}
			if got := playsLive(tt.track, engine); got != tt.want {
				t.Fatalf("playsLive() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestNextKeyPlaysQueuedTrackOnce checks that > does not play a queued
// track again when the track was also next in play order. Before, the
// second > restarted the track that the first > started.
func TestNextKeyPlaysQueuedTrackOnce(t *testing.T) {
	a := playlist.Track{Title: "A", Path: "a.mp3"}
	b := playlist.Track{Title: "B", Path: "b.mp3"}
	c := playlist.Track{Title: "C", Path: "c.mp3"}
	d := playlist.Track{Title: "D", Path: "d.mp3"}
	x := playlist.Track{Title: "X", Path: "x.mp3"}
	tests := []struct {
		name   string
		tracks []playlist.Track
		start  int
		queue  func(m *Model)
		want   []string // the track that plays after each >, or "" when stopped
	}{
		{
			name:   "a on the next row",
			tracks: []playlist.Track{a, b, c},
			queue: func(m *Model) {
				m.handleKey(tea.KeyPressMsg{Code: tea.KeyDown})
				m.handleKey(tea.KeyPressMsg{Text: "a"})
			},
			want: []string{"b.mp3", "c.mp3"},
		},
		{
			name:   "search result queued after the last row",
			tracks: []playlist.Track{a, b},
			start:  1,
			queue:  func(m *Model) { m.queueTrackNext(x) },
			want:   []string{"x.mp3", ""},
		},
		{
			name:   "a on a later row keeps the play order",
			tracks: []playlist.Track{a, b, c, d},
			queue: func(m *Model) {
				m.handleKey(tea.KeyPressMsg{Code: tea.KeyDown})
				m.handleKey(tea.KeyPressMsg{Code: tea.KeyDown})
				m.handleKey(tea.KeyPressMsg{Text: "a"})
			},
			want: []string{"c.mp3", "b.mp3"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := playlist.New()
			p.Replace(tt.tracks)
			engine := &playbackFakeEngine{}
			m := Model{player: engine, playlist: p, vis: ui.NewVisualizer(float64(engine.SampleRate()))}
			m.SetVisualizer("none")
			settlePlay(t, &m, m.playIndex(tt.start))
			tt.queue(&m)

			var got []string
			for range tt.want {
				settlePlay(t, &m, m.handleKey(tea.KeyPressMsg{Text: ">"}))
				playing := ""
				if m.playingTrackActive {
					playing = m.playingTrack.Path
				}
				got = append(got, playing)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("> plays %q, want %q", got, tt.want)
			}
		})
	}
}

// TestNextTrackRulesAgree checks that the preload, a skip or drain through
// nextTrack, and a gapless switch all pick the same next track. After a
// replace detached the playing track, that is the selected row of the new
// list, or the first playable row after it.
func TestNextTrackRulesAgree(t *testing.T) {
	playing := playlist.Track{Title: "Playing", Path: "playing.mp3"}
	missing := playlist.Track{Title: "Missing", Path: "missing.mp3", Unplayable: true}
	a := playlist.Track{Title: "A", Path: "a.mp3"}
	b := playlist.Track{Title: "B", Path: "b.mp3"}
	tests := []struct {
		name     string
		tracks   []playlist.Track // the list the playing track came from
		detachTo []playlist.Track // the list that replaced it, when not nil
		want     string           // the path that plays next, or "" at the end
	}{
		{name: "next in order", tracks: []playlist.Track{playing, a}, want: "a.mp3"},
		{name: "unplayable row skipped", tracks: []playlist.Track{playing, missing, a}, want: "a.mp3"},
		{name: "end of the list", tracks: []playlist.Track{playing}},
		{name: "detached first row", tracks: []playlist.Track{playing}, detachTo: []playlist.Track{a, b}, want: "a.mp3"},
		{name: "detached unplayable first row", tracks: []playlist.Track{playing}, detachTo: []playlist.Track{missing, b}, want: "b.mp3"},
		{name: "detached with nothing playable", tracks: []playlist.Track{playing}, detachTo: []playlist.Track{missing}},
		{name: "detached empty list", tracks: []playlist.Track{playing}, detachTo: []playlist.Track{}},
	}
	for _, tt := range tests {
		setup := func(engine *playbackFakeEngine) Model {
			p := playlist.New()
			p.Replace(tt.tracks)
			m := Model{player: engine, playlist: p, vis: ui.NewVisualizer(float64(engine.SampleRate()))}
			m.SetVisualizer("none")
			startedPlaybackTrack(&m, playing)
			if tt.detachTo != nil {
				m.detachPlaybackTrack()
				m.replacePlaylist(tt.detachTo)
			}
			return m
		}
		t.Run(tt.name, func(t *testing.T) {
			m := setup(&playbackFakeEngine{playing: true})
			preloaded := ""
			if next, ok := m.preloadTarget(); ok {
				preloaded = next.Path
			}
			if preloaded != tt.want {
				t.Errorf("preloadTarget = %q, want %q", preloaded, tt.want)
			}

			engine := &playbackFakeEngine{playing: true}
			m = setup(engine)
			settlePlay(t, &m, m.nextTrack())
			if got := strings.Join(engine.playCalls, ","); got != tt.want {
				t.Errorf("nextTrack plays %q, want %q", got, tt.want)
			}

			m = setup(&playbackFakeEngine{playing: true, gaplessAdvanced: true})
			updated, _ := m.Update(tickMsg(time.Now()))
			m = updated.(Model)
			got := ""
			if track, idx := m.currentPlaybackTrack(); idx >= 0 && m.playingTrackActive {
				got = track.Path
			}
			if got != tt.want {
				t.Errorf("gapless switch plays %q, want %q", got, tt.want)
			}
			if m.playbackDetached {
				t.Error("playbackDetached = true after the advance, want false")
			}
		})
	}
}

// Repeat One replays a track when it ends, but a skip the user asks for moves
// on to the next track (#640).
func TestSkipNextMovesOnInRepeatOne(t *testing.T) {
	tests := []struct {
		name      string
		advance   func(m *Model) tea.Cmd
		wantIndex int
	}{
		{name: "skip moves on", advance: (*Model).skipNext, wantIndex: 1},
		{name: "track end replays", advance: (*Model).nextTrack, wantIndex: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			player := &playbackFakeEngine{playing: true}
			p := playlist.New()
			p.Replace([]playlist.Track{
				{Title: "One", Path: "one.mp3"},
				{Title: "Two", Path: "two.mp3"},
				{Title: "Three", Path: "three.mp3"},
			})
			p.SetIndex(0)
			p.SetRepeat(playlist.RepeatOne)
			m := Model{
				player:   player,
				playlist: p,
				vis:      ui.NewVisualizer(float64(player.SampleRate())),
			}
			m.setPlaybackTrack(p.Tracks()[0])

			settlePlay(t, &m, tt.advance(&m))

			if got := m.playlist.Index(); got != tt.wantIndex {
				t.Fatalf("Index() = %d, want %d", got, tt.wantIndex)
			}
			if got := m.playlist.Repeat(); got != playlist.RepeatOne {
				t.Fatalf("Repeat() = %v, want One", got)
			}
		})
	}
}

// A station goes on when another list replaces the queue. When the station starts
// again, the next track is still the selected row of the new list.
func TestNextAfterARestartOutsideTheQueue(t *testing.T) {
	station := playlist.Track{Path: "http://radio.test/live", Stream: true, Realtime: true}
	moved := playlist.Track{Path: "http://radio.test/moved", Stream: true, Realtime: true}
	for _, tt := range []struct {
		name  string
		again func(*Model) tea.Cmd
		want  string
	}{
		{name: "previous", again: (*Model).prevTrack, want: station.Path},
		{name: "a pause and a resume", again: func(m *Model) tea.Cmd {
			m.togglePlayPause()
			return m.togglePlayPause()
		}, want: station.Path},
		{name: "a new URL from the directory", again: func(m *Model) tea.Cmd {
			m.buffering = true
			return m.handleStationRefreshed(stationRefreshedMsg{path: station.Path, gen: m.requests.stream, track: moved, ok: true})
		}, want: moved.Path},
	} {
		t.Run(tt.name, func(t *testing.T) {
			eng := &playbackFakeEngine{playing: true, position: 10 * time.Second}
			pl := playlist.New()
			pl.Add(playlist.Track{Path: "/music/a.mp3"}, playlist.Track{Path: "/music/b.mp3"})
			m := Model{player: eng, playlist: pl}
			m.setPlaybackTrack(station)
			m.playingTrackStarted, m.playbackDetached = true, true

			settlePlay(t, &m, tt.again(&m))
			if m.playingTrack.Path != tt.want || !m.playbackDetached || len(eng.playCalls) != 1 {
				t.Fatalf("%q plays, detached %v, starts %v, want the station outside the queue", m.playingTrack.Path, m.playbackDetached, eng.playCalls)
			}
			settlePlay(t, &m, m.nextTrack())
			if m.playingTrack.Path != "/music/a.mp3" {
				t.Errorf("next plays %q, want the selected row", m.playingTrack.Path)
			}
		})
	}
}

// The track that loads can come from before the list that the user opened. Enter
// then starts the row at the cursor, also the first one.
func TestEnterStartsARowOfANewListWhileATrackLoads(t *testing.T) {
	station := playlist.Track{Path: "http://radio.test/live", Stream: true, Realtime: true}
	rows := []playlist.Track{{Path: "/music/a.mp3"}, {Path: "/music/b.mp3"}}
	for i, row := range rows {
		t.Run(row.Path, func(t *testing.T) {
			engine := &headlessEngine{}
			m := newHeadlessModel(t, engine, nil, station)
			m.headless = false
			load := m.playCurrentTrack()
			m.replacePlayerPlaylist(rows, queueOrigin{})
			m.plCursor = i

			settleStarts(&m, sendMsg(&m, tea.KeyPressMsg{Code: tea.KeyEnter}))
			settleStarts(&m, load)
			if got, _ := m.currentPlaybackTrack(); !engine.playing || got.Path != row.Path || !slices.Equal(engine.playCalls, []string{row.Path}) {
				t.Fatalf("playing = %v, track = %q, starts = %v, want the row at the cursor", engine.playing, got.Path, engine.playCalls)
			}
		})
	}
}
