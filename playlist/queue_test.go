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

// A play-next track plays outside the play order. A removal of the track that
// played before it must not take a track out of the rest of the order.
func TestRemoveWhilePlayNextTrackPlays(t *testing.T) {
	for _, tt := range []struct {
		name    string
		shuffle bool
		repeat  RepeatMode
		start   int   // the track that plays before the play-next tracks
		queue   []int // the play-next tracks
		remove  []int
		edit    func(p *Playlist)
		want    string // the titles that Next returns, "-" when it returns false
	}{
		{name: "first track", queue: []int{3}, remove: []int{0}, want: "BCD-"},
		{name: "middle track", start: 1, queue: []int{3}, remove: []int{1}, want: "CD-"},
		{name: "last track", start: 3, queue: []int{0}, remove: []int{3}, want: "-"},
		{name: "last track with repeat all", repeat: RepeatAll, start: 3, queue: []int{1}, remove: []int{3}, want: "ABCA"},
		{name: "last track with repeat all, then the first one", repeat: RepeatAll, start: 3, queue: []int{0}, remove: []int{3}, want: "BCAB"},
		{name: "a track before it", start: 1, queue: []int{3}, remove: []int{0}, want: "CD-"},
		{name: "the next track", queue: []int{3}, remove: []int{1}, want: "CD-"},
		{name: "the track and the next one", queue: []int{3}, remove: []int{0, 0}, want: "CD-"},
		{name: "the track and all that wait", start: 2, queue: []int{0}, remove: []int{2, 2}, want: "-"},
		{name: "the tracks between it and the play-next track", queue: []int{2}, remove: []int{1}, want: "D-"},
		{name: "all tracks before the play-next track", queue: []int{3}, remove: []int{0, 0, 0}, want: "-"},
		{name: "two play-next tracks", queue: []int{3, 2}, remove: []int{0}, want: "CBCD-"},
		{name: "the next track is also in play-next", queue: []int{3, 1}, remove: []int{0}, want: "BCD-"},
		{name: "repeat one", repeat: RepeatOne, queue: []int{3}, remove: []int{0}, want: "BBB"},
		{name: "then another play-next track plays", queue: []int{3}, remove: []int{0}, edit: func(p *Playlist) {
			p.Next() // B
			p.Queue(2)
			p.Next() // D
		}, want: "CD-"},
		{name: "then a waiting track moves up", queue: []int{3}, remove: []int{0}, edit: func(p *Playlist) { p.Move(1, 0) }, want: "CBD-"},
		{name: "then the next track moves down", queue: []int{3}, remove: []int{0}, edit: func(p *Playlist) { p.Move(0, 1) }, want: "CBD-"},
		{name: "then a played track moves down", start: 1, queue: []int{3}, remove: []int{1}, edit: func(p *Playlist) { p.Move(0, 2) }, want: "CDA-"},
		{name: "then the last waiting track moves up", start: 2, queue: []int{0}, remove: []int{2}, edit: func(p *Playlist) { p.Move(2, 0) }, want: "-"},
		{name: "then a reverse", start: 1, queue: []int{3}, remove: []int{1}, edit: func(p *Playlist) { p.Reverse() }, want: "A-"},
		{name: "then shuffle goes on and off", queue: []int{3}, remove: []int{0}, edit: func(p *Playlist) { p.ToggleShuffle(); p.ToggleShuffle() }, want: "BCD-"},
		{name: "then an undo of another edit", queue: []int{3}, remove: []int{0}, edit: func(p *Playlist) {
			before := p.Snapshot()
			p.Remove(0)
			p.Restore(before)
		}, want: "BCD-"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := makePlaylist(4, false)
			p.SetIndex(tt.start)
			p.SetRepeat(tt.repeat)
			for _, idx := range tt.queue {
				p.Queue(idx)
			}
			p.Next()
			for _, idx := range tt.remove {
				p.Remove(idx)
			}
			if tt.edit != nil {
				tt.edit(p)
			}
			assertOrderPosInvariant(t, p)

			preview, _ := p.Preview(len(tt.want), false, nil)
			var got, previewed strings.Builder
			for _, track := range preview {
				previewed.WriteString(track.Title)
			}
			for range len(tt.want) {
				hasNext := p.HasNext()
				peek, peeked := p.PeekNext()
				track, ok := p.Next()
				if hasNext != ok || peeked != ok || peek.Title != track.Title {
					t.Fatalf("HasNext() = %v and PeekNext() = (%q, %v), but Next() = (%q, %v)", hasNext, peek.Title, peeked, track.Title, ok)
				}
				if !ok {
					got.WriteString("-")
					break
				}
				got.WriteString(track.Title)
			}
			if got.String() != tt.want {
				t.Fatalf("Next() plays %q, want %q", got.String(), tt.want)
			}
			if tt.repeat == RepeatOff && previewed.String() != strings.TrimSuffix(tt.want, "-") {
				t.Fatalf("Preview() = %q, want %q", previewed.String(), tt.want)
			}
		})
	}
}

// Undo takes back a removal or a play-next edit after playback moved on. The
// track that plays, the modes and the new details stay.
func TestUndoAfterPlaybackMovedOn(t *testing.T) {
	remove := func(i int) func(p *Playlist) { return func(p *Playlist) { p.Remove(i) } }
	next := func(p *Playlist) { p.Next() }
	for _, tt := range []struct {
		name    string
		start   int
		queue   []int // the play-next tracks before the edit
		skips   int   // the Next calls before the edit
		removed int   // the row that edit removes, -1 for a play-next edit
		edit    func(p *Playlist)
		between func(p *Playlist)
		want    bool   // Undo reports a change
		rows    string // the rows after the undo
		current string
		queued  string // the play-next tracks after the undo
		next    string // the titles that Next returns after the undo, "-" at the end
	}{
		{name: "a row after the playing track", removed: 3, edit: remove(3), between: next, want: true, rows: "ABCDE", current: "B", next: "CDE-"},
		{name: "a row before the playing track", start: 2, removed: 0, edit: remove(0), between: next, want: true, rows: "ABCDE", current: "D", next: "E-"},
		{name: "a row that playback passed", removed: 1, edit: remove(1), between: next, want: true, rows: "ABCDE", current: "C", next: "DE-"},
		{name: "the playing track", start: 1, removed: 1, edit: remove(1), between: next, want: true, rows: "ABCDE", current: "D", next: "E-"},
		{name: "the last row", removed: 4, edit: remove(4), between: next, want: true, rows: "ABCDE", current: "B", next: "CDE-"},
		{name: "a row in play-next", queue: []int{2, 3}, removed: 2, edit: remove(2), between: next, want: true, rows: "ABCDE", current: "D", queued: "C", next: "CBCDE-"},
		{name: "a row while a play-next track plays", queue: []int{4, 3}, skips: 1, removed: 0, edit: remove(0), between: next, want: true, rows: "ABCDE", current: "D", next: "BCDE-"},
		{name: "a row and new details", removed: 2, edit: remove(2), between: func(p *Playlist) { p.SetTrack(1, Track{Title: "b"}) }, want: true, rows: "AbCDE", current: "A", next: "bCDE-"},
		{name: "a row and new tracks", removed: 2, edit: remove(2), between: func(p *Playlist) { p.Add(Track{Title: "F"}) }, want: true, rows: "ABCDEF", current: "A", next: "BCDEF-"},
		{name: "a row and repeat", start: 3, removed: 0, edit: remove(0), between: func(p *Playlist) { p.SetRepeat(RepeatAll) }, want: true, rows: "ABCDE", current: "D", next: "EABCDE"},
		{name: "a dequeue", queue: []int{3, 4}, removed: -1, edit: func(p *Playlist) { p.Dequeue(3) }, between: next, want: true, rows: "ABCDE", current: "E", queued: "D", next: "DBCDE-"},
		{name: "a clear", queue: []int{2, 3}, removed: -1, edit: func(p *Playlist) { p.ClearQueue() }, between: next, want: true, rows: "ABCDE", current: "B", queued: "CD", next: "CDE-"},
		{name: "a move", queue: []int{2, 3, 4}, removed: -1, edit: func(p *Playlist) { p.MoveQueue(0, 2) }, between: next, want: true, rows: "ABCDE", current: "D", queued: "CE", next: "CEBCDE-"},
		{name: "a queued track that played", removed: -1, edit: func(p *Playlist) { p.Queue(3) }, between: next, rows: "ABCDE", current: "D", next: "BCDE-"},
		{name: "a move of a track that played", queue: []int{2, 3, 4}, removed: -1, edit: func(p *Playlist) { p.MoveQueue(2, 0) }, between: next, rows: "ABCDE", current: "E", queued: "CD", next: "CDBCDE-"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := makePlaylist(5, false)
			p.SetIndex(tt.start)
			for _, idx := range tt.queue {
				p.Queue(idx)
			}
			for range tt.skips {
				p.Next()
			}
			before := p.QueueSnapshot()
			if tt.removed >= 0 {
				before = p.Snapshot()
			}
			tt.edit(p)
			after, edits := p.QueueSnapshot(), p.ListRevision()
			tt.between(p)
			if p.ListRevision() != edits {
				t.Fatal("playback raised the list revision")
			}

			if got := p.Undo(before, after, tt.removed); got != tt.want {
				t.Fatalf("Undo() = %v, want %v", got, tt.want)
			}
			assertOrderPosInvariant(t, p)
			if raised := p.ListRevision() != edits; raised != tt.want {
				t.Fatalf("Undo raised the list revision: %v, want %v", raised, tt.want)
			}
			if got := strings.Join(titles(p), ""); got != tt.rows {
				t.Fatalf("rows = %q, want %q", got, tt.rows)
			}
			if track, _ := p.Current(); track.Title != tt.current {
				t.Fatalf("Current() = %q, want %q", track.Title, tt.current)
			}
			var queued, played strings.Builder
			for i, track := range p.QueueTracks() {
				queued.WriteString(track.Title)
				if got := p.QueuePosition(p.queue[i]); got != i+1 {
					t.Fatalf("QueuePosition(%d) = %d, want %d", p.queue[i], got, i+1)
				}
			}
			if queued.String() != tt.queued {
				t.Fatalf("play-next = %q, want %q", queued.String(), tt.queued)
			}
			for range len(tt.next) {
				track, ok := p.Next()
				if !ok {
					played.WriteString("-")
					break
				}
				played.WriteString(track.Title)
			}
			if played.String() != tt.next {
				t.Fatalf("Next() plays %q, want %q", played.String(), tt.next)
			}
		})
	}
}

// With shuffle on, a removed track returns to its slot of the play order. In
// a new play order it waits in a random slot, so it still plays.
func TestUndoKeepsThePlayOrder(t *testing.T) {
	for _, tt := range []struct {
		name    string
		shuffle bool
		between func(p *Playlist)
		// same is true when the undo restores the old play order.
		same bool
	}{
		{name: "the same play order", shuffle: true, between: func(p *Playlist) { p.Next() }, same: true},
		{name: "a new play order", shuffle: true, between: func(p *Playlist) { p.ToggleShuffle(); p.ToggleShuffle() }},
		{name: "shuffle goes on", between: func(p *Playlist) { p.ToggleShuffle() }},
		{name: "shuffle goes off", shuffle: true, between: func(p *Playlist) { p.ToggleShuffle() }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := makePlaylist(30, tt.shuffle)
			p.Next()
			before := p.Snapshot()
			removed := p.order[20]
			p.Remove(removed)
			after := p.QueueSnapshot()
			tt.between(p)
			current, _ := p.Current()

			p.Undo(before, after, removed)

			assertOrderPosInvariant(t, p)
			if track, _ := p.Current(); track.Title != current.Title || p.Len() != 30 {
				t.Fatalf("%q plays in %d rows, want %q in 30 rows", track.Title, p.Len(), current.Title)
			}
			if tt.same && !slices.Equal(p.order, before.order) {
				t.Fatalf("play order = %v, want %v", p.order, before.order)
			}
			if !p.shuffle && !slices.IsSorted(p.order) {
				t.Fatalf("play order without shuffle = %v", p.order)
			}
			if p.shuffle && p.OrderPosition(removed) <= p.pos {
				t.Fatalf("the restored track has slot %d, want a slot after the current one %d", p.OrderPosition(removed), p.pos)
			}
		})
	}

	p := makePlaylist(1, true)
	before := p.Snapshot()
	p.Remove(0)
	after := p.QueueSnapshot()
	p.CycleRepeat()
	if !p.Undo(before, after, 0) || p.Len() != 1 || p.Index() != 0 || p.Repeat() != RepeatAll {
		t.Fatalf("undo in an empty list: %d rows, index %d, repeat %v", p.Len(), p.Index(), p.Repeat())
	}
}
