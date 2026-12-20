package model

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
)

// continueProvider continues after a track that carries its mark, the way
// the Plex provider marks the last track of a station batch.
type continueProvider struct {
	commandsTestProvider
	next  []playlist.Track
	err   error
	asked int
}

const continueMark = "test.continue"

func (p *continueProvider) CanContinueAfter(track playlist.Track) bool {
	return track.Meta(continueMark) != ""
}

func (p *continueProvider) ContinueAfter(context.Context, playlist.Track) ([]playlist.Track, error) {
	p.asked++
	return p.next, p.err
}

func marked(path string) playlist.Track {
	return playlist.Track{Path: path, ProviderMeta: map[string]string{continueMark: "1"}}
}

// continueModel returns a model whose queue is the batch 1, 2 with the mark
// on 2, and the provider that continues it with 3, 4.
func continueModel() (*Model, *continueProvider, []playlist.Track) {
	batch := []playlist.Track{{Path: "plex:track:s:1"}, marked("plex:track:s:2")}
	pl := playlist.New()
	pl.Replace(batch)
	m := New(&playbackFakeEngine{}, pl, nil, "", nil, nil, nil, nil, nil, nil)
	p := &continueProvider{
		commandsTestProvider: commandsTestProvider{name: "Plex"},
		next:                 []playlist.Track{{Path: "plex:track:s:3"}, marked("plex:track:s:4")},
	}
	m.provider = p
	return &m, p, batch
}

func TestContinueQueue(t *testing.T) {
	both := []string{"plex:track:s:1", "plex:track:s:2"}
	tests := []struct {
		name string
		// queue replaces the batch before the track starts, nil keeps it.
		queue []playlist.Track
		// track starts; the zero value is the marked last track of the batch.
		track playlist.Track
		// replace is the queue after the request went out, nil keeps it.
		replace    []playlist.Track
		err        error
		wantCmd    bool
		wantPath   []string
		wantStatus bool
	}{
		{name: "last track appends", wantCmd: true,
			wantPath: []string{"plex:track:s:1", "plex:track:s:2", "plex:track:s:3", "plex:track:s:4"}},
		{name: "earlier track asks nothing", track: playlist.Track{Path: "plex:track:s:1"}, wantPath: both},
		{name: "a track queued after the batch ends the list",
			queue:    []playlist.Track{{Path: "plex:track:s:1"}, marked("plex:track:s:2"), {Path: "/music/a.mp3"}},
			wantPath: []string{"plex:track:s:1", "plex:track:s:2", "/music/a.mp3"}},
		{name: "the same song without the mark asks nothing",
			queue: []playlist.Track{{Path: "/music/a.mp3"}, {Path: "plex:track:s:2"}},
			track: playlist.Track{Path: "plex:track:s:2"}, wantPath: []string{"/music/a.mp3", "plex:track:s:2"}},
		{name: "replaced queue is kept", wantCmd: true,
			replace: []playlist.Track{{Path: "/music/a.mp3"}}, wantPath: []string{"/music/a.mp3"}},
		{name: "a new queue that ends with the same song is kept", wantCmd: true,
			replace:  []playlist.Track{{Path: "/music/a.mp3"}, {Path: "plex:track:s:2"}},
			wantPath: []string{"/music/a.mp3", "plex:track:s:2"}},
		{name: "error appends nothing and warns", err: errors.New("offline"), wantCmd: true,
			wantPath: both, wantStatus: true},
		{name: "error for a replaced queue shows no warning", err: errors.New("offline"), wantCmd: true,
			replace: []playlist.Track{{Path: "/music/a.mp3"}}, wantPath: []string{"/music/a.mp3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, p, batch := continueModel()
			p.err = tt.err
			if tt.queue != nil {
				m.playlist.Replace(tt.queue)
			}
			track := tt.track
			if track.Path == "" {
				track = batch[1]
			}

			cmd := m.continueQueueCmd(track)
			if (cmd != nil) != tt.wantCmd {
				t.Fatalf("command = %v, want %v", cmd != nil, tt.wantCmd)
			}
			if cmd != nil {
				msg := cmd().(queueContinuedMsg)
				if tt.replace != nil {
					m.playlist.Replace(tt.replace)
				}
				m.handleQueueContinued(msg)
			}
			if got := queuePaths(*m); !slices.Equal(got, tt.wantPath) {
				t.Fatalf("queue = %v, want %v", got, tt.wantPath)
			}
			if (m.status.text != "") != tt.wantStatus {
				t.Fatalf("status = %q, want one: %v", m.status.text, tt.wantStatus)
			}
		})
	}
}

// Starting the last track of a batch asks for the next batch.
func TestBeginPlaybackTrackContinuesQueue(t *testing.T) {
	tests := []struct {
		name  string
		index int
		want  bool
	}{
		{name: "last track of the batch", index: 1, want: true},
		{name: "earlier track", index: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, _, batch := continueModel()
			_, cmd := m.beginPlaybackTrack(batch[tt.index])
			got := false
			for _, msg := range runCmd(cmd) {
				if _, ok := msg.(queueContinuedMsg); ok {
					got = true
				}
			}
			if got != tt.want {
				t.Fatalf("next batch requested = %v, want %v", got, tt.want)
			}
		})
	}
}

// The next batch of a station arrives while its last track plays. Its first
// track is preloaded at once, so the end of the batch stays gapless.
func TestQueueContinuedArmsNextTrack(t *testing.T) {
	m, player := armedModel()
	m.playlist.SetIndex(2)
	player.hasPreload, m.preloadFor = false, ""
	last, _ := m.playlist.Track(2)
	m.queueContinue = queueContinueState{request: 1, after: &last, loading: true}

	next, _ := m.Update(queueContinuedMsg{request: 1, after: last, tracks: []playlist.Track{{Title: "D", Path: "d.mp3", DurationSecs: 180}}})
	m = next.(Model)
	if !m.preloading || m.preloadFor != "d.mp3" {
		t.Fatalf("preloading %v for %q, want d.mp3 in flight at once", m.preloading, m.preloadFor)
	}
	if got := m.playlist.Index(); got != 2 {
		t.Fatalf("playing index = %d, want 2: a batch that arrives in time does not skip", got)
	}
}

// A batch that arrives after the queue ran out starts playing, so a station
// does not stop when its last track is skipped or ends before the answer.
// It does not start when the user began something else or pressed stop in
// the meantime. A last track that starts again asks for no second batch.
func TestQueueContinuedResumesAfterQueueEnd(t *testing.T) {
	tests := []struct {
		name       string
		between    func(m *Model, batch []playlist.Track)
		wantIndex  int
		wantResume bool
	}{
		{
			name:       "next pressed on the last track",
			between:    func(m *Model, _ []playlist.Track) { m.nextTrack() },
			wantIndex:  2,
			wantResume: true,
		},
		{
			name:      "the batch arrives while the last track plays",
			between:   func(*Model, []playlist.Track) {},
			wantIndex: 1,
		},
		{
			name: "another track was started after the end",
			between: func(m *Model, batch []playlist.Track) {
				m.nextTrack()
				m.playlist.SetIndex(0)
				m.beginPlaybackTrack(batch[0])
			},
			wantIndex: 0,
		},
		{
			// Next moves on from a track that repeats, so the batch does too.
			name: "next pressed on the last track with repeat One",
			between: func(m *Model, _ []playlist.Track) {
				m.playlist.SetRepeat(playlist.RepeatOne)
				m.skipNext()
			},
			wantIndex:  2,
			wantResume: true,
		},
		{
			name: "stop pressed after the end",
			between: func(m *Model, _ []playlist.Track) {
				m.nextTrack()
				m.stopByUser()
			},
			wantIndex: 1,
		},
		{
			// A feed row plays only after its feed resolves.
			name: "a feed row was started after the end",
			between: func(m *Model, _ []playlist.Track) {
				m.nextTrack()
				m.playTrack(playlist.Track{Path: "https://example.com/feed.xml", Feed: true})
			},
			wantIndex: 1,
		},
		{
			name: "the last track started again, then next pressed",
			between: func(m *Model, batch []playlist.Track) {
				_, cmd := m.beginPlaybackTrack(batch[1])
				runCmd(cmd)
				m.nextTrack()
			},
			wantIndex:  2,
			wantResume: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, p, batch := continueModel()
			engine := m.player.(*playbackFakeEngine)
			m.playlist.SetIndex(1)
			engine.playing = true
			_, cmd := m.beginPlaybackTrack(batch[1])
			var arrived queueContinuedMsg
			for _, msg := range runCmd(cmd) {
				if got, ok := msg.(queueContinuedMsg); ok {
					arrived = got
				}
			}
			if len(arrived.tracks) == 0 {
				t.Fatal("no next batch was requested")
			}

			tt.between(m, batch)
			if p.asked != 1 {
				t.Fatalf("batches asked = %d, want 1", p.asked)
			}
			resumed := m.handleQueueContinued(arrived) != nil && m.playlist.Index() == 2
			if got := len(queuePaths(*m)); got != 4 {
				t.Fatalf("queue length = %d, want 4", got)
			}
			if got := m.playlist.Index(); got != tt.wantIndex {
				t.Fatalf("playing index = %d, want %d", got, tt.wantIndex)
			}
			if resumed != tt.wantResume {
				t.Fatalf("resumed = %v, want %v", resumed, tt.wantResume)
			}
		})
	}
}

// With shuffle on, the last track of the queue plays before another one, and
// the queue runs out after that one. The batch is shuffled into the play
// order, so playback goes on with the track that follows there. Starting the
// first track of the batch instead would skip the one shuffled before it.
func TestQueueContinuedResumesInPlayOrder(t *testing.T) {
	// The shuffle has no seed to set, so the case runs until the second
	// track of the batch comes first in play order. Each run has an even
	// chance of that.
	for range 200 {
		m, p, batch := continueModel()
		m.player.(*playbackFakeEngine).playing = true
		m.playlist.SetIndex(1)
		m.playlist.ToggleShuffle()
		_, cmd := m.beginPlaybackTrack(batch[1])
		var arrived queueContinuedMsg
		for _, msg := range runCmd(cmd) {
			if got, ok := msg.(queueContinuedMsg); ok {
				arrived = got
			}
		}
		m.nextTrack()
		if got := m.playlist.Index(); got != 0 {
			t.Fatalf("playing index = %d, want 0: the other track plays second", got)
		}
		m.nextTrack()
		if p.asked != 1 {
			t.Fatalf("batches asked = %d, want 1", p.asked)
		}

		resumed := m.handleQueueContinued(arrived) != nil
		if m.playlist.OrderPosition(3) != 2 {
			continue
		}
		if !resumed || m.playlist.Index() != 3 {
			t.Fatalf("resumed = %v at index %d, want index 3: it is next in play order", resumed, m.playlist.Index())
		}
		m.nextTrack()
		if got := m.playlist.Index(); got != 2 {
			t.Fatalf("then playing index = %d, want 2: the other track of the batch still plays", got)
		}
		return
	}
	t.Fatal("the shuffle never put the second track of the batch first")
}

// An answer to a request that was given up does not end a newer request for
// the same track: the newer batch still starts after the queue ran out.
func TestQueueContinuedIgnoresEarlierRequest(t *testing.T) {
	m, p, batch := continueModel()
	m.player.(*playbackFakeEngine).playing = true
	m.playlist.SetIndex(1)

	p.err = errors.New("offline")
	earlier := m.continueQueueCmd(batch[1])().(queueContinuedMsg)
	// A track queued after the batch gives the request up. Removing it makes
	// the same track end the queue again.
	m.playlist.Add(playlist.Track{Path: "/music/a.mp3"})
	m.continueQueueCmd(batch[0])
	m.playlist.Remove(2)
	p.err = nil
	later := m.continueQueueCmd(batch[1])().(queueContinuedMsg)
	m.nextTrack()

	if cmd := m.handleQueueContinued(earlier); cmd != nil || m.status.text != "" {
		t.Fatalf("earlier answer: command %v, status %q, want it ignored", cmd != nil, m.status.text)
	}
	if m.handleQueueContinued(later) == nil {
		t.Fatal("the later batch did not start playing")
	}
	if got := len(queuePaths(*m)); got != 4 {
		t.Fatalf("queue length = %d, want 4", got)
	}
	if got := m.playlist.Index(); got != 2 {
		t.Fatalf("playing index = %d, want 2", got)
	}
}
