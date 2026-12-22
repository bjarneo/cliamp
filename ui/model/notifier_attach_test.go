package model

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/playlist"
)

type fakeNotifier struct {
	updates []playback.State
	seeked  []time.Duration
}

func (f *fakeNotifier) Update(state playback.State) {
	f.updates = append(f.updates, state)
}

func (f *fakeNotifier) Seeked(position time.Duration) {
	f.seeked = append(f.seeked, position)
}

func TestAttachNotifierPublishesCurrentPlaybackState(t *testing.T) {
	pl := playlist.New()
	pl.Add(playlist.Track{
		Title:      "Song",
		Artist:     "Artist",
		Album:      "Album",
		Path:       "/tmp/song.mp3",
		UserRating: 4,
	})

	notifier := &fakeNotifier{}
	m := Model{
		player:   &playbackFakeEngine{playing: true, duration: time.Hour},
		playlist: pl,
	}

	next, _ := m.Update(AttachNotifier(notifier))
	nextModel := next.(Model)
	if nextModel.notifier != notifier {
		t.Fatal("notifier was not attached to model")
	}
	if len(notifier.updates) != 1 {
		t.Fatalf("notifier update count = %d, want 1", len(notifier.updates))
	}

	want := playback.State{
		Status: playback.StatusPlaying,
		Track: playback.Track{
			Title:      "Song",
			Artist:     "Artist",
			Album:      "Album",
			UserRating: 4,
			URL:        playlist.FileURL("/tmp/song.mp3"),
			Duration:   time.Hour,
		},
		VolumeMinDB: -50,
		Speed:       1,
	}
	if got := notifier.updates[0]; got != want {
		t.Fatalf("notifier update = %#v, want %#v", got, want)
	}
}

// A new playback speed reaches the media controls, which move their progress
// bar with it. The same speed again is not a change.
func TestSpeedChangeReachesTheMediaControls(t *testing.T) {
	notifier := &fakeNotifier{}
	var m tea.Model = Model{player: &playbackFakeEngine{playing: true}, playlist: playlist.New(), notifier: notifier}
	for _, ratio := range []float64{1.5, 1.5, 0.5} {
		m, _ = m.Update(playback.SetSpeedMsg{Ratio: ratio})
	}
	if len(notifier.updates) != 2 || notifier.updates[0].Speed != 1.5 || notifier.updates[1].Speed != 0.5 {
		t.Fatalf("updates = %+v, want the speeds 1.5 and 0.5", notifier.updates)
	}
}

// A paused track sends no position updates. When it plays only at 1.0x, a
// client that sets another rate still gets the real one back.
func TestSpeedChangeKeepsTheRateOfAPausedRealTimeTrack(t *testing.T) {
	notifier := &fakeNotifier{}
	var m tea.Model = Model{player: &playbackFakeEngine{playing: true, paused: true, realTime: true}, playlist: playlist.New(), notifier: notifier}
	for want, ratio := range []float64{1, 1.5, 1.5} {
		m, _ = m.Update(playback.SetSpeedMsg{Ratio: ratio})
		if n := len(notifier.updates); n != want+1 || notifier.updates[n-1].Speed != 1 {
			t.Fatalf("updates after rate %v = %+v, want %d with the speed 1", ratio, notifier.updates, want+1)
		}
	}
}
