package model

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// armingEngine arms a preload and tells it, as the real engine does.
type armingEngine struct{ switchingEngine }

func (e *armingEngine) PreloadForGeneration(path string, dur time.Duration, generation uint64) error {
	if e.preloadGeneration != generation {
		return nil
	}
	e.hasPreload = true
	return e.switchingEngine.PreloadForGeneration(path, dur, generation)
}

// positionStore is a provider that stores a position for the tracks in at.
type positionStore struct {
	plainProv
	at    map[string]time.Duration
	asked []string
}

func (p *positionStore) CanTrackPosition(track playlist.Track) bool {
	_, ok := p.at[track.Path]
	return ok
}

func (p *positionStore) TrackPosition(track playlist.Track) time.Duration {
	p.asked = append(p.asked, track.Path)
	return p.at[track.Path]
}

const (
	endingEpisode = "https://shows.example/1.mp3"
	storedEpisode = "https://shows.example/2.mp3"
	newEpisode    = "https://shows.example/3.mp3"
	otherSong     = "https://music.example/song.mp3"
	storedVideo   = "https://www.youtube.com/watch?v=episode"
)

// endingModel plays the first of paths 2 seconds before its end. The episodes
// belong to store, and the song to a server that stores no positions.
func endingModel(t *testing.T, paths ...string) (*Model, *armingEngine, *positionStore) {
	t.Helper()
	store := &positionStore{at: map[string]time.Duration{
		endingEpisode: 170 * time.Second, // the last progress report before the end
		storedEpisode: 40 * time.Minute,
		storedVideo:   40 * time.Minute,
		newEpisode:    0,
	}}
	tracks := make([]playlist.Track, 0, len(paths))
	for _, path := range paths {
		tracks = append(tracks, playlist.Track{Path: path, Title: path, DurationSecs: 3600, Stream: true})
	}
	engine := &armingEngine{}
	engine.startsAtOffset = true
	m := newHeadlessModel(t, engine, []provider.Entry{
		{Key: "shows", Name: "Shows", Provider: store}, {Key: "music", Name: "Music", Provider: &countingReporter{}},
	}, tracks...)
	settleStarts(&m, m.playCurrentTrack())
	engine.position, engine.duration = 178*time.Second, 180*time.Second
	store.asked, engine.playCalls, engine.playAtOffsets = nil, nil, nil
	return &m, engine, store
}

// A gapless switch starts a track at 0:00, and the next progress report then
// replaces its stored position. A track with a stored position therefore
// starts through the player at that position, and each other track keeps the
// gapless switch.
func TestQueueReachesATrackWithAStoredPosition(t *testing.T) {
	for _, tt := range []struct {
		name  string
		queue []string
		setup func(m *Model)
		want  string        // the track that plays next
		start time.Duration // where it starts, 0 for a gapless switch
	}{
		{name: "an episode with a position", queue: []string{endingEpisode, storedEpisode}, want: storedEpisode, start: 40 * time.Minute},
		{name: "an episode after a song", queue: []string{otherSong, storedEpisode}, want: storedEpisode, start: 40 * time.Minute},
		{name: "a video with a position", queue: []string{endingEpisode, storedVideo}, want: storedVideo, start: 40 * time.Minute},
		{name: "play next", queue: []string{endingEpisode, otherSong, storedEpisode}, setup: func(m *Model) { m.playlist.Queue(2) },
			want: storedEpisode, start: 40 * time.Minute},
		{name: "shuffle", queue: []string{endingEpisode, storedEpisode}, setup: func(m *Model) { m.playlist.ToggleShuffle() },
			want: storedEpisode, start: 40 * time.Minute},
		{name: "a new episode", queue: []string{endingEpisode, newEpisode}, want: newEpisode},
		{name: "a song", queue: []string{endingEpisode, otherSong}, want: otherSong},
		{name: "repeat one", queue: []string{endingEpisode}, setup: func(m *Model) { m.playlist.SetRepeat(playlist.RepeatOne) }, want: endingEpisode},
		{name: "repeat all with 1 episode", queue: []string{endingEpisode}, setup: func(m *Model) { m.playlist.SetRepeat(playlist.RepeatAll) }, want: endingEpisode},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fireTicksAtOnce(t)
			readLog := readTestLog(t)
			m, engine, store := endingModel(t, tt.queue...)
			if tt.setup != nil {
				tt.setup(m)
			}

			question := sendMsg(m, tickMsg(time.Now()))
			if len(store.asked) != 0 {
				t.Fatalf("the event loop asked for the position of %q", store.asked)
			}
			for _, msg := range runCmd(question) {
				if _, ok := msg.(streamPreloadedMsg); ok {
					sendMsg(m, msg)
				}
			}
			if armed := engine.hasPreload; armed != (tt.start == 0) || m.preloading {
				t.Fatalf("armed = %v, still loading = %v, want a preload only without a stored position", armed, m.preloading)
			}
			if more := runCmd(sendMsg(m, tickMsg(time.Now()))); slices.ContainsFunc(more, func(msg tea.Msg) bool {
				_, ok := msg.(streamPreloadedMsg)
				return ok
			}) {
				t.Fatal("the next tick asked again")
			}

			if engine.hasPreload {
				engine.switchTo(tt.want)
			} else {
				engine.position, engine.drained = engine.duration, true
			}
			start := sendMsg(m, tickMsg(time.Now()))
			engine.drained = false
			settleStarts(m, start)

			if engine.sounds != tt.want || m.playingTrack.Path != tt.want {
				t.Fatalf("the player sounds %q and the state names %q, want %q", engine.sounds, m.playingTrack.Path, tt.want)
			}
			if tt.start == 0 {
				if len(engine.playCalls) != 0 {
					t.Fatalf("starts = %q, want a gapless switch", engine.playCalls)
				}
			} else if !slices.Equal(engine.playAtOffsets, []time.Duration{tt.start}) || !strings.Contains(m.status.text, "Resumed at 40:00") {
				t.Fatalf("starts at %v with the status %q, want 1 start at %v", engine.playAtOffsets, m.status.text, tt.start)
			}
			if m.err != nil || readLog() != "" {
				t.Fatalf("error = %v, log = %q, want neither", m.err, readLog())
			}
		})
	}
}

// An answer that comes after the next track changed belongs to the old next
// track. The new one gets its own question.
func TestQueueEditDropsTheQuestionForAStoredPosition(t *testing.T) {
	fireTicksAtOnce(t)
	m, engine, store := endingModel(t, endingEpisode, storedEpisode, newEpisode)
	stale := sendMsg(m, tickMsg(time.Now()))
	fresh := sendMsg(m, PluginQueueMsg{Op: "remove", Index: 1})
	for _, cmd := range []tea.Cmd{stale, fresh} {
		for _, msg := range runCmd(cmd) {
			if _, ok := msg.(streamPreloadedMsg); ok {
				sendMsg(m, msg)
			}
		}
	}
	if want := []string{storedEpisode, newEpisode}; !slices.Equal(store.asked, want) {
		t.Fatalf("asked for %q, want %q", store.asked, want)
	}
	if !engine.hasPreload || !slices.Equal(engine.preloadCalls, []string{newEpisode}) || m.preloadFailed != "" {
		t.Fatalf("preloads = %q, armed %v, refused %q, want %q armed", engine.preloadCalls, engine.hasPreload, m.preloadFailed, newEpisode)
	}
}
