package model

import (
	"errors"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// A server can need longer for its answer than the time between the preload
// and the end of the track. The queue then waits for that answer, so the
// server gets 1 request for the next track.
func TestQueueWaitsForALatePreload(t *testing.T) {
	const next, third = "https://music.example/next.mp3", "https://music.example/third.mp3"
	answer := func(m *Model, preload tea.Cmd) {
		for _, msg := range runCmd(preload) {
			if _, ok := msg.(streamPreloadedMsg); ok {
				sendMsg(m, msg)
			}
		}
	}
	for _, tt := range []struct {
		name string
		// then runs after the end of the track, with the preload in flight.
		then   func(t *testing.T, m *Model, engine *armingEngine, preload tea.Cmd)
		starts []string // the requests of a normal start
		plays  string
	}{
		{name: "the answer arrives", plays: next, then: func(t *testing.T, m *Model, engine *armingEngine, preload tea.Cmd) {
			answer(m, preload)
			// The audio thread did not start the track yet.
			settleStarts(m, sendMsg(m, tickMsg(time.Now())))
			if engine.stopCalls != 0 || !engine.hasPreload {
				t.Fatal("the queue dropped the preload that just arrived")
			}
			engine.switchTo(next)
			engine.drained = false
			settleStarts(m, sendMsg(m, tickMsg(time.Now())))
		}},
		{name: "the server answers with an error", plays: next, starts: []string{next}, then: func(_ *testing.T, m *Model, engine *armingEngine, preload tea.Cmd) {
			engine.preloadErr = errors.New("http status 500")
			answer(m, preload)
			engine.hasPreload = false
			settleStarts(m, sendMsg(m, tickMsg(time.Now())))
		}},
		{name: "the answer takes too long", plays: next, starts: []string{next}, then: func(t *testing.T, m *Model, engine *armingEngine, _ tea.Cmd) {
			end := time.Now()
			for wait := time.Second; wait < preloadWait-time.Second; wait += time.Second {
				settleStarts(m, sendMsg(m, tickMsg(end.Add(wait))))
			}
			if len(engine.playCalls) != 0 {
				t.Fatal("the queue did not wait")
			}
			settleStarts(m, sendMsg(m, tickMsg(end.Add(preloadWait+time.Second))))
		}},
		{name: "the next track changes", plays: third, then: func(_ *testing.T, m *Model, engine *armingEngine, stale tea.Cmd) {
			fresh := sendMsg(m, PluginQueueMsg{Op: "remove", Index: 1})
			answer(m, stale)
			answer(m, fresh)
			engine.switchTo(third)
			engine.drained = false
			settleStarts(m, sendMsg(m, tickMsg(time.Now())))
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fireTicksAtOnce(t)
			m, engine, _ := endingModel(t, otherSong, next, third)
			preload := sendMsg(m, tickMsg(time.Now()))
			if !m.preloading {
				t.Fatal("no preload is in flight")
			}
			engine.position, engine.drained = engine.duration, true
			settleStarts(m, sendMsg(m, tickMsg(time.Now())))
			if engine.stopCalls != 0 || len(engine.playCalls) != 0 || m.playingTrack.Path != otherSong {
				t.Fatalf("the queue asked for %q again while the preload was on its way", engine.playCalls)
			}

			tt.then(t, m, engine, preload)

			if engine.sounds != tt.plays || m.playingTrack.Path != tt.plays {
				t.Fatalf("the player sounds %q and the state names %q, want %q", engine.sounds, m.playingTrack.Path, tt.plays)
			}
			if !slices.Equal(engine.playCalls, tt.starts) {
				t.Fatalf("starts = %q, want %q", engine.playCalls, tt.starts)
			}
		})
	}
}

// The connection of the track that ends can break in its last moment. The queue
// then also waits for the next track.
func TestQueueWaitsForALatePreloadAfterABreak(t *testing.T) {
	const next = "https://music.example/next.mp3"
	fireTicksAtOnce(t)
	m, engine, _ := endingModel(t, otherSong, next)
	preload := sendMsg(m, tickMsg(time.Now()))
	if !m.preloading {
		t.Fatal("no preload is in flight")
	}
	engine.position, engine.drained, engine.streamErr = 179*time.Second, true, errors.New("unexpected EOF")
	settleStarts(m, sendMsg(m, tickMsg(time.Now())))
	settleStarts(m, preload)
	settleStarts(m, sendMsg(m, tickMsg(time.Now())))
	if len(engine.playCalls) != 0 || engine.stopCalls != 0 || !engine.hasPreload {
		t.Fatalf("starts = %q, preloaded = %v, want the queue to wait", engine.playCalls, engine.hasPreload)
	}
}
