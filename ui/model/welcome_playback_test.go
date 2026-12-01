package model

import (
	"testing"
	"time"

	"github.com/bjarneo/cliamp/playlist"
)

// TestWelcomeTrackEndsInsteadOfRepeating checks that the one-shot welcome
// track stops at its end even when repeat would wrap a single-track queue.
func TestWelcomeTrackEndsInsteadOfRepeating(t *testing.T) {
	welcome := playlist.Track{Path: "/music/welcome.mp3", Title: "Welcome"}
	eng := &playbackFakeEngine{playing: true, drained: true, duration: 3 * time.Second}
	p := playlist.New()
	p.Replace([]playlist.Track{welcome})
	p.SetIndex(0)
	p.SetRepeat(playlist.RepeatAll)

	m := Model{player: eng, playlist: p}
	m.SetWelcomeTrack(welcome.Path)
	startedPlaybackTrack(&m, welcome)

	m.tickDrain(time.Now())

	if eng.playing {
		t.Fatal("welcome track kept playing: repeat wrapped instead of ending")
	}
	if m.welcomePath != "" {
		t.Fatalf("welcomePath = %q after the track ended, want cleared", m.welcomePath)
	}
	if got := p.Index(); got != 0 {
		t.Fatalf("playlist index = %d after the welcome track ended, want 0", got)
	}
}

// TestWelcomeTrackDoesNotPreloadNext checks that no gapless pipeline is armed
// while the one-shot welcome track plays.
func TestWelcomeTrackDoesNotPreloadNext(t *testing.T) {
	welcome := playlist.Track{Path: "/music/welcome.mp3", Title: "Welcome"}
	eng := &playbackFakeEngine{playing: true, duration: 3 * time.Second}
	p := playlist.New()
	p.Replace([]playlist.Track{welcome})
	p.SetIndex(0)
	p.SetRepeat(playlist.RepeatAll)

	m := Model{player: eng, playlist: p}
	m.SetWelcomeTrack(welcome.Path)
	startedPlaybackTrack(&m, welcome)

	if cmd := m.preloadNext(); cmd != nil {
		t.Fatal("preloadNext armed a preload for the one-shot welcome track")
	}
	if len(eng.preloadCalls) != 0 {
		t.Fatalf("preloaded %v, want nothing", eng.preloadCalls)
	}
}
