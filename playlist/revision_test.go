package playlist

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestRevisionIncrementsForStateChanges(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*Playlist) func()
	}{
		{
			name: "add",
			setup: func(p *Playlist) func() {
				return func() { p.Add(Track{Title: "A"}) }
			},
		},
		{
			name: "replace",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				return func() { p.Replace([]Track{{Title: "B"}}) }
			},
		},
		{
			name: "activate selected queued track",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"}, Track{Title: "B"}, Track{Title: "C"})
				p.Queue(2)
				p.Next()
				return func() { p.ActivateSelected() }
			},
		},
		{
			name: "next",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"}, Track{Title: "B"})
				return func() { p.Next() }
			},
		},
		{
			name: "next clears unavailable queue",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"}, Track{Title: "B", Unplayable: true})
				p.Queue(1)
				return func() { p.Next() }
			},
		},
		{
			name: "prev",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"}, Track{Title: "B"})
				p.SetIndex(1)
				return func() { p.Prev() }
			},
		},
		{
			name: "set index",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"}, Track{Title: "B"})
				return func() { p.SetIndex(1) }
			},
		},
		{
			name: "queue",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				return func() { p.Queue(0) }
			},
		},
		{
			name: "dequeue",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				p.Queue(0)
				return func() { p.Dequeue(0) }
			},
		},
		{
			name: "remove queue entry",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				p.Queue(0)
				return func() { p.RemoveQueueAt(0) }
			},
		},
		{
			name: "move queue entry",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"}, Track{Title: "B"})
				p.Queue(0)
				p.Queue(1)
				return func() { p.MoveQueue(0, 1) }
			},
		},
		{
			name: "clear queue",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				p.Queue(0)
				return p.ClearQueue
			},
		},
		{
			name: "move track",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"}, Track{Title: "B"})
				return func() { p.Move(0, 1) }
			},
		},
		{
			name: "remove track",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				return func() { p.Remove(0) }
			},
		},
		{
			name: "set track",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				return func() { p.SetTrack(0, Track{Title: "B"}) }
			},
		},
		{
			name: "toggle shuffle",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				return p.ToggleShuffle
			},
		},
		{
			name: "cycle repeat",
			setup: func(p *Playlist) func() {
				return p.CycleRepeat
			},
		},
		{
			name: "set repeat",
			setup: func(p *Playlist) func() {
				return func() { p.SetRepeat(RepeatAll) }
			},
		},
		{
			name: "restore",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				snapshot := p.Snapshot()
				p.Add(Track{Title: "B"})
				return func() { p.Restore(snapshot) }
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := New()
			mutate := tt.setup(p)
			before := p.Revision()
			mutate()
			if got, want := p.Revision(), before+1; got != want {
				t.Errorf("Revision() = %d, want %d", got, want)
			}
		})
	}
}

// Only an edit of the rows or of the play-next entries raises the list
// revision, so an undo can tell an edit from playback.
func TestListRevision(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(*Playlist)
		want bool
	}{
		{name: "replace", run: func(p *Playlist) { p.Replace([]Track{{Title: "X"}}) }, want: true},
		{name: "remove", run: func(p *Playlist) { p.Remove(0) }, want: true},
		{name: "move", run: func(p *Playlist) { p.Move(0, 1) }, want: true},
		{name: "reverse", run: func(p *Playlist) { p.Reverse() }, want: true},
		{name: "queue", run: func(p *Playlist) { p.Queue(0) }, want: true},
		{name: "dequeue", run: func(p *Playlist) { p.Dequeue(1) }, want: true},
		{name: "remove a play-next entry", run: func(p *Playlist) { p.RemoveQueueAt(0) }, want: true},
		{name: "move a play-next entry", run: func(p *Playlist) { p.MoveQueue(0, 1) }, want: true},
		{name: "clear play-next", run: func(p *Playlist) { p.ClearQueue() }, want: true},
		{name: "restore", run: func(p *Playlist) { p.Restore((&Playlist{queuedIdx: -1}).Snapshot()) }, want: true},
		{name: "restore play-next", run: func(p *Playlist) { p.Restore(New().QueueSnapshot()) }, want: true},
		{name: "add", run: func(p *Playlist) { p.Add(Track{Title: "X"}) }},
		{name: "next", run: func(p *Playlist) { p.Next() }},
		{name: "previous", run: func(p *Playlist) { p.Next(); p.Next(); p.Next(); p.Prev() }},
		{name: "set index", run: func(p *Playlist) { p.SetIndex(2) }},
		{name: "rewind", run: func(p *Playlist) { before := p.Snapshot(); p.Next(); p.Rewind(before) }},
		{name: "new details", run: func(p *Playlist) { p.SetTrack(0, Track{Title: "X"}) }},
		{name: "shuffle", run: func(p *Playlist) { p.ToggleShuffle() }},
		{name: "repeat", run: func(p *Playlist) { p.CycleRepeat() }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := makePlaylist(4, false)
			p.Queue(1)
			p.Queue(2)
			revision, list := p.Revision(), p.ListRevision()
			tt.run(p)
			if p.Revision() == revision {
				t.Fatal("the call did not change the playlist")
			}
			if raised := p.ListRevision() != list; raised != tt.want {
				t.Fatalf("list revision raised = %v, want %v", raised, tt.want)
			}
		})
	}
}

// New details of a track leave its index alone, so they do not count as a
// change since an older revision. Each other change counts.
func TestChangedSince(t *testing.T) {
	details := func(p *Playlist) {
		track, _ := p.Track(0)
		track.DurationSecs++
		p.SetTrack(0, track)
	}
	next := func(p *Playlist) { p.Next() }
	remove := func(p *Playlist) { p.Remove(3) }
	for _, tt := range []struct {
		name  string
		steps []func(*Playlist)
		want  bool
	}{
		{name: "nothing"},
		{name: "new details", steps: []func(*Playlist){details}},
		{name: "new details twice", steps: []func(*Playlist){details, details}},
		{name: "track change", steps: []func(*Playlist){next}, want: true},
		{name: "edit", steps: []func(*Playlist){remove}, want: true},
		{name: "edit before new details", steps: []func(*Playlist){remove, details}, want: true},
		{name: "edit after new details", steps: []func(*Playlist){details, remove}, want: true},
		{name: "edit between new details", steps: []func(*Playlist){details, remove, details}, want: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := makePlaylist(4, false)
			details(p)
			revision := p.Revision()
			for _, step := range tt.steps {
				step(p)
			}
			if got := p.ChangedSince(revision); got != tt.want {
				t.Errorf("ChangedSince(%d) = %v at revision %d, want %v", revision, got, p.Revision(), tt.want)
			}
			if p.ChangedSince(p.Revision()) {
				t.Error("the playlist changed since its own revision")
			}
			if !p.ChangedSince(p.Revision() + 1) {
				t.Error("a revision that does not exist yet counts as the current one")
			}
		})
	}
}

func TestRevisionUnchangedByNoopMutations(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*Playlist) func()
	}{
		{
			name: "add no tracks",
			setup: func(p *Playlist) func() {
				return func() { p.Add() }
			},
		},
		{
			name: "replace identical state",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				tracks := p.Tracks()
				return func() { p.Replace(tracks) }
			},
		},
		{
			name: "activate current selection",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				return func() { p.ActivateSelected() }
			},
		},
		{
			name: "next at end",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				return func() { p.Next() }
			},
		},
		{
			name: "next repeat one",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				p.SetRepeat(RepeatOne)
				return func() { p.Next() }
			},
		},
		{
			name: "prev at beginning",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				return func() { p.Prev() }
			},
		},
		{
			name: "prev repeat all one track",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				p.SetRepeat(RepeatAll)
				return func() { p.Prev() }
			},
		},
		{
			name: "set current index",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				return func() { p.SetIndex(0) }
			},
		},
		{
			name: "set invalid index",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				return func() { p.SetIndex(1) }
			},
		},
		{
			name: "queue invalid index",
			setup: func(p *Playlist) func() {
				return func() { p.Queue(0) }
			},
		},
		{
			name: "dequeue missing track",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				return func() { p.Dequeue(0) }
			},
		},
		{
			name: "remove invalid queue entry",
			setup: func(p *Playlist) func() {
				return func() { p.RemoveQueueAt(0) }
			},
		},
		{
			name: "move queue entry to itself",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				p.Queue(0)
				return func() { p.MoveQueue(0, 0) }
			},
		},
		{
			name: "clear empty queue",
			setup: func(p *Playlist) func() {
				return p.ClearQueue
			},
		},
		{
			name: "move track to itself",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A"})
				return func() { p.Move(0, 0) }
			},
		},
		{
			name: "remove invalid track",
			setup: func(p *Playlist) func() {
				return func() { p.Remove(0) }
			},
		},
		{
			name: "set identical track",
			setup: func(p *Playlist) func() {
				p.Add(Track{Title: "A", ProviderMeta: map[string]string{"id": "1"}})
				track, ok := p.Track(0)
				if !ok {
					t.Fatal("Track(0) = false")
				}
				return func() { p.SetTrack(0, track) }
			},
		},
		{
			name: "set invalid track",
			setup: func(p *Playlist) func() {
				return func() { p.SetTrack(0, Track{Title: "A"}) }
			},
		},
		{
			name: "set same repeat mode",
			setup: func(p *Playlist) func() {
				return func() { p.SetRepeat(RepeatOff) }
			},
		},
		{
			name: "restore matching snapshot",
			setup: func(p *Playlist) func() {
				snapshot := p.Snapshot()
				return func() { p.Restore(snapshot) }
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := New()
			mutate := tt.setup(p)
			before := p.Revision()
			mutate()
			if got := p.Revision(); got != before {
				t.Errorf("Revision() = %d, want %d", got, before)
			}
		})
	}
}

func TestRevisionUnchangedByReadOnlyCalls(t *testing.T) {
	p := New()
	p.Add(Track{Title: "A"}, Track{Title: "B"})
	p.Queue(1)
	before := p.Revision()

	reads := []func(){
		func() { p.Revision() },
		func() { p.Len() },
		func() { p.Current() },
		func() { p.Index() },
		func() { p.CurrentIsQueued() },
		func() { p.PeekNext() },
		func() { p.QueuePosition(1) },
		func() { p.QueueLen() },
		func() { p.QueueTracks() },
		func() { p.QueueWindow(0, 1) },
		func() { p.Snapshot() },
		func() { p.Tracks() },
		func() { p.Track(0) },
		func() { p.OrderWindow(0, 1) },
		func() { p.OrderPosition(1) },
		func() { p.Shuffled() },
		func() { p.Repeat() },
	}
	for _, read := range reads {
		read()
	}

	if got := p.Revision(); got != before {
		t.Errorf("Revision() after reads = %d, want %d", got, before)
	}
}

func TestEqualTrack(t *testing.T) {
	base := Track{
		Path:         "/a.mp3",
		Title:        "Song",
		Artist:       "Artist",
		ProviderMeta: map[string]string{"id": "1"},
	}
	tests := []struct {
		name string
		a, b Track
		want bool
	}{
		{name: "identical", a: base, b: cloneTrack(base), want: true},
		{name: "different meta value", a: base, b: Track{Path: "/a.mp3", Title: "Song", Artist: "Artist", ProviderMeta: map[string]string{"id": "2"}}, want: false},
		{name: "nil vs empty meta", a: Track{Path: "/a.mp3"}, b: Track{Path: "/a.mp3", ProviderMeta: map[string]string{}}, want: false},
		{name: "different user rating", a: base, b: func() Track { t := cloneTrack(base); t.UserRating = 5; return t }(), want: false},
		{name: "same playback context", a: WithPlaybackContext([]Track{base})[0], b: WithPlaybackContext([]Track{base})[0], want: true},
		{name: "different playback context", a: WithPlaybackContext([]Track{base})[0], b: base, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := equalTrack(tt.a, tt.b); got != tt.want {
				t.Errorf("equalTrack() = %v, want %v", got, tt.want)
			}
		})
	}
}

// Two lists are equal only when each context in them is equal, also when a
// list holds the contexts of more than one source.
func TestEqualTracksComparesEachContext(t *testing.T) {
	x := []Track{{Path: "/x1.mp3"}, {Path: "/x2.mp3"}}
	y := []Track{{Path: "/y1.mp3"}, {Path: "/y2.mp3"}}
	longer := append(slices.Clone(y), Track{Path: "/y3.mp3"})
	list := func(second []Track) []Track {
		return append(WithPlaybackContext(x), WithPlaybackContext(second)[:2]...)
	}
	if !equalTracks(list(y), list(y)) {
		t.Error("two lists with equal contexts are not equal")
	}
	if equalTracks(list(y), list(longer)) {
		t.Error("two lists are equal, but the context of the second source differs")
	}
}

// Each track of a list from Jellyfin or Emby holds the complete list as its
// context. A second load of the list and an undo must not compare all contexts.
// The limit is far above the time of a linear comparison, and far below the
// time of 400 million track comparisons.
func TestReplaceWithTheSameLongContext(t *testing.T) {
	tracks := make([]Track, 20000)
	for i := range tracks {
		tracks[i] = Track{Path: fmt.Sprintf("/music/%d.mp3", i), Title: "T", ProviderMeta: map[string]string{"id": "1"}}
	}
	p := New()
	p.Replace(WithPlaybackContext(tracks))
	before, snapshot, start := p.Revision(), p.Snapshot(), time.Now()
	p.Replace(WithPlaybackContext(tracks))
	p.Restore(snapshot)
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("a second load and a restore took %v", took)
	}
	if got := p.Revision(); got != before {
		t.Errorf("Revision() = %d, want %d, because the list did not change", got, before)
	}
}
