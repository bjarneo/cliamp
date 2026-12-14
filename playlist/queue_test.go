package playlist

import (
	"slices"
	"strings"
	"testing"
)

func TestQueueAndDequeue(t *testing.T) {
	p := makePlaylist(5, false)

	p.Queue(2)
	p.Queue(4)

	if p.QueueLen() != 2 {
		t.Fatalf("QueueLen() = %d, want 2", p.QueueLen())
	}

	// Dequeue first item
	if !p.Dequeue(2) {
		t.Fatal("Dequeue(2) = false, want true")
	}
	if p.QueueLen() != 1 {
		t.Fatalf("QueueLen() after dequeue = %d, want 1", p.QueueLen())
	}

	// Dequeue non-existent
	if p.Dequeue(2) {
		t.Fatal("Dequeue(2) again = true, want false")
	}
}

func TestQueuePosition(t *testing.T) {
	p := makePlaylist(5, false)

	p.Queue(1)
	p.Queue(3)
	p.Queue(4)

	if pos := p.QueuePosition(1); pos != 1 {
		t.Errorf("QueuePosition(1) = %d, want 1", pos)
	}
	if pos := p.QueuePosition(3); pos != 2 {
		t.Errorf("QueuePosition(3) = %d, want 2", pos)
	}
	if pos := p.QueuePosition(4); pos != 3 {
		t.Errorf("QueuePosition(4) = %d, want 3", pos)
	}
	if pos := p.QueuePosition(0); pos != 0 {
		t.Errorf("QueuePosition(0) = %d, want 0 (not queued)", pos)
	}
}

func TestQueueTracks(t *testing.T) {
	p := makePlaylist(5, false)

	p.Queue(0) // A
	p.Queue(2) // C
	p.Queue(4) // E

	qt := p.QueueTracks()
	if len(qt) != 3 {
		t.Fatalf("QueueTracks len = %d, want 3", len(qt))
	}
	if qt[0].Title != "A" || qt[1].Title != "C" || qt[2].Title != "E" {
		t.Errorf("QueueTracks = [%s, %s, %s], want [A, C, E]",
			qt[0].Title, qt[1].Title, qt[2].Title)
	}
}

func TestTracksAndQueue(t *testing.T) {
	p := makePlaylist(3, false)
	p.Queue(2)
	p.Queue(0)

	tracks, queue := p.TracksAndQueue()
	if len(tracks) != 3 || tracks[0].Title != "A" || tracks[2].Title != "C" {
		t.Fatalf("tracks = %+v, want A, B, C", tracks)
	}
	if !slices.Equal(queue, []int{2, 0}) {
		t.Fatalf("queue = %v, want [2 0]", queue)
	}
	tracks[0].Title = "Changed"
	queue[0] = 1
	if tracks, queue := p.TracksAndQueue(); tracks[0].Title != "A" || queue[0] != 2 {
		t.Fatalf("after a change to the returned slices: tracks[0] = %q, queue[0] = %d; want A, 2", tracks[0].Title, queue[0])
	}
}

// TrackWindow returns copies of a part of the playlist and the play-next
// position of each track in it.
func TestTrackWindow(t *testing.T) {
	p := makePlaylist(5, false)
	p.Queue(3)
	p.Queue(1)

	tests := []struct {
		name       string
		start      int
		limit      int
		wantTitles string
		wantNext   []int
	}{
		{name: "middle", start: 1, limit: 3, wantTitles: "BCD", wantNext: []int{2, 0, 1}},
		{name: "negative start", start: -1, limit: 2, wantTitles: "AB", wantNext: []int{0, 2}},
		{name: "limit past end", start: 3, limit: 10, wantTitles: "DE", wantNext: []int{1, 0}},
		{name: "start at end", start: 5, limit: 1},
		{name: "zero limit", start: 0, limit: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tracks, next := p.TrackWindow(tt.start, tt.limit)
			got := ""
			for _, track := range tracks {
				got += track.Title
			}
			if got != tt.wantTitles || !slices.Equal(next, tt.wantNext) {
				t.Fatalf("TrackWindow(%d, %d) = %q %v, want %q %v", tt.start, tt.limit, got, next, tt.wantTitles, tt.wantNext)
			}
		})
	}

	window, _ := p.TrackWindow(0, 1)
	window[0].Title = "changed"
	if tracks, _ := p.TrackWindow(0, 1); tracks[0].Title != "A" {
		t.Fatalf("a change to the TrackWindow result changed the playlist title to %q", tracks[0].Title)
	}
}

func TestQueueWindow(t *testing.T) {
	p := makePlaylist(5, false)
	for i := range 5 {
		p.Queue(i)
	}

	tests := []struct {
		name       string
		start      int
		limit      int
		wantTitles string
	}{
		{name: "middle", start: 1, limit: 2, wantTitles: "BC"},
		{name: "negative start", start: -2, limit: 2, wantTitles: "AB"},
		{name: "limit past end", start: 3, limit: 10, wantTitles: "DE"},
		{name: "start at end", start: 5, limit: 1},
		{name: "zero limit", start: 0, limit: 0},
		{name: "negative limit", start: 0, limit: -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tracks := p.QueueWindow(tt.start, tt.limit)
			got := ""
			for _, track := range tracks {
				got += track.Title
			}
			if got != tt.wantTitles {
				t.Fatalf("QueueWindow(%d, %d) titles = %q, want %q", tt.start, tt.limit, got, tt.wantTitles)
			}
		})
	}

	window := p.QueueWindow(1, 1)
	window[0].Title = "changed"
	if got := p.QueueWindow(1, 1)[0].Title; got != "B" {
		t.Fatalf("mutating QueueWindow result changed playlist title to %q", got)
	}
}

func TestQueueOutputsOwnProviderMeta(t *testing.T) {
	p := New()
	p.Replace([]Track{{ProviderMeta: map[string]string{"provider.id": "original"}}})
	p.Queue(0)

	window := p.QueueWindow(0, 1)
	window[0].ProviderMeta["provider.id"] = "window"
	queued := p.QueueTracks()
	queued[0].ProviderMeta["provider.id"] = "queue"

	if got := p.Tracks()[0].ProviderMeta["provider.id"]; got != "original" {
		t.Fatalf("metadata after queue output mutation = %q, want original", got)
	}
}

func TestQueuePositionsStayCoherentAcrossMutations(t *testing.T) {
	p := makePlaylist(5, false)
	p.Queue(1)
	p.Queue(3)
	p.Queue(1)
	p.Queue(4)
	assertQueuePositions(t, p, map[int]int{1: 1, 3: 2, 4: 4})

	// MoveQueue moves an entry: the entries between the two positions
	// move by one. The order becomes 4 1 3 1.
	if !p.MoveQueue(3, 0) {
		t.Fatal("MoveQueue(3, 0) = false, want true")
	}
	assertQueuePositions(t, p, map[int]int{1: 2, 3: 3, 4: 1})

	p.RemoveQueueAt(2)
	assertQueuePositions(t, p, map[int]int{1: 2, 4: 1})

	if !p.Dequeue(1) {
		t.Fatal("Dequeue(1) = false, want true")
	}
	assertQueuePositions(t, p, map[int]int{1: 2, 4: 1})

	if !p.Move(1, 2) {
		t.Fatal("Move(1, 2) = false, want true")
	}
	assertQueuePositions(t, p, map[int]int{2: 2, 4: 1})
	snapshot := p.Snapshot()

	if !p.Remove(0) {
		t.Fatal("Remove(0) = false, want true")
	}
	assertQueuePositions(t, p, map[int]int{1: 2, 3: 1})

	p.ClearQueue()
	assertQueuePositions(t, p, nil)
	p.Restore(snapshot)
	assertQueuePositions(t, p, map[int]int{2: 2, 4: 1})

	if track, ok := p.Next(); !ok || track.Title != "E" {
		t.Fatalf("Next() = (%q, %t), want (E, true)", track.Title, ok)
	}
	assertQueuePositions(t, p, map[int]int{2: 1})

	p.Replace([]Track{{Title: "replacement"}})
	assertQueuePositions(t, p, nil)
}

func assertQueuePositions(t *testing.T, p *Playlist, want map[int]int) {
	t.Helper()
	for idx := range p.Len() {
		if got := p.QueuePosition(idx); got != want[idx] {
			t.Fatalf("QueuePosition(%d) = %d, want %d", idx, got, want[idx])
		}
	}
}

func TestRestoreSnapshotRestoresTracksAndQueue(t *testing.T) {
	p := makePlaylist(3, false)
	p.Queue(0)
	p.Queue(2)
	snapshot := p.Snapshot()

	p.Remove(0)
	p.ClearQueue()
	p.Restore(snapshot)

	tracks := p.Tracks()
	if len(tracks) != 3 || tracks[0].Title != "A" {
		t.Fatalf("tracks after restore = %#v, want original tracks", tracks)
	}
	queued := p.QueueTracks()
	if len(queued) != 2 || queued[0].Title != "A" || queued[1].Title != "C" {
		t.Fatalf("queue after restore = %#v, want [A C]", queued)
	}
}

func TestClearQueue(t *testing.T) {
	p := makePlaylist(3, false)
	p.Queue(0)
	p.Queue(1)

	p.ClearQueue()

	if p.QueueLen() != 0 {
		t.Fatalf("QueueLen() after clear = %d, want 0", p.QueueLen())
	}
}

func TestRemoveQueueAt(t *testing.T) {
	p := makePlaylist(5, false)
	p.Queue(0) // A
	p.Queue(2) // C
	p.Queue(4) // E

	// Remove middle entry (C)
	p.RemoveQueueAt(1)

	qt := p.QueueTracks()
	if len(qt) != 2 {
		t.Fatalf("QueueTracks after remove = %d, want 2", len(qt))
	}
	if qt[0].Title != "A" || qt[1].Title != "E" {
		t.Errorf("QueueTracks = [%s, %s], want [A, E]", qt[0].Title, qt[1].Title)
	}
}

func TestRemoveQueueAtBounds(t *testing.T) {
	p := makePlaylist(3, false)
	p.Queue(0)

	// Out of bounds should be no-op
	p.RemoveQueueAt(-1)
	p.RemoveQueueAt(5)

	if p.QueueLen() != 1 {
		t.Fatalf("QueueLen() = %d, want 1", p.QueueLen())
	}
}

func TestQueueBoundsCheck(t *testing.T) {
	p := makePlaylist(3, false)

	// Queue out-of-bounds track indices
	p.Queue(-1)
	p.Queue(5)

	if p.QueueLen() != 0 {
		t.Fatalf("QueueLen() = %d, want 0 (invalid indices ignored)", p.QueueLen())
	}
}

// Move and MoveQueue move one entry. The entries between the two positions
// move by one, as in a list that a user drags. The current track and the
// play-next order follow their tracks.
func TestMoveShiftsTheEntriesBetween(t *testing.T) {
	p := makePlaylist(5, false)
	p.SetIndex(1)
	p.Queue(3)
	p.Queue(0)

	if !p.Move(0, 3) {
		t.Fatal("Move(0, 3) = false, want true")
	}
	if got := strings.Join(titles(p), ""); got != "BCDAE" {
		t.Fatalf("tracks = %s, want BCDAE", got)
	}
	if track, idx := p.Current(); track.Title != "B" || idx != 0 {
		t.Fatalf("current = %s at %d, want B at 0", track.Title, idx)
	}
	if got := queueTitles(p); got != "DA" {
		t.Fatalf("play-next = %s, want DA", got)
	}

	if !p.Move(4, 1) {
		t.Fatal("Move(4, 1) = false, want true")
	}
	if got := strings.Join(titles(p), ""); got != "BECDA" {
		t.Fatalf("tracks = %s, want BECDA", got)
	}
	if got := queueTitles(p); got != "DA" {
		t.Fatalf("play-next = %s, want DA", got)
	}

	p.Queue(1)
	if !p.MoveQueue(0, 2) {
		t.Fatal("MoveQueue(0, 2) = false, want true")
	}
	if got := queueTitles(p); got != "AED" {
		t.Fatalf("play-next = %s, want AED", got)
	}
	if !p.MoveQueue(2, 0) {
		t.Fatal("MoveQueue(2, 0) = false, want true")
	}
	if got := queueTitles(p); got != "DAE" {
		t.Fatalf("play-next = %s, want DAE", got)
	}
	assertQueuePositions(t, p, map[int]int{3: 1, 4: 2, 1: 3})
}

func queueTitles(p *Playlist) string {
	var out strings.Builder
	for _, track := range p.QueueTracks() {
		out.WriteString(track.Title)
	}
	return out.String()
}
