package playlist

import (
	"slices"
	"strings"
	"testing"
)

func TestNextRepeatOff(t *testing.T) {
	p := makePlaylist(3, false) // A B C

	// Advance through all tracks
	track, ok := p.Next()
	if !ok || track.Title != "B" {
		t.Fatalf("Next() = (%q, %v), want (B, true)", track.Title, ok)
	}

	track, ok = p.Next()
	if !ok || track.Title != "C" {
		t.Fatalf("Next() = (%q, %v), want (C, true)", track.Title, ok)
	}

	// Past the end with RepeatOff
	_, ok = p.Next()
	if ok {
		t.Fatal("Next() past end should return false with RepeatOff")
	}
}

func TestNextRepeatAll(t *testing.T) {
	p := makePlaylist(3, false) // A B C
	p.SetRepeat(RepeatAll)

	// Advance to end
	p.Next() // B
	p.Next() // C

	// Should wrap around
	track, ok := p.Next()
	if !ok || track.Title != "A" {
		t.Fatalf("Next() wrap = (%q, %v), want (A, true)", track.Title, ok)
	}
}

func TestNextRepeatOne(t *testing.T) {
	p := makePlaylist(3, false) // A B C
	p.SetRepeat(RepeatOne)

	// Should repeat the same track
	track, ok := p.Next()
	if !ok || track.Title != "A" {
		t.Fatalf("Next() RepeatOne = (%q, %v), want (A, true)", track.Title, ok)
	}

	track, ok = p.Next()
	if !ok || track.Title != "A" {
		t.Fatalf("Next() RepeatOne again = (%q, %v), want (A, true)", track.Title, ok)
	}
}

func TestNextWithQueue(t *testing.T) {
	p := makePlaylist(4, false) // A B C D
	p.Queue(2)                  // Queue C
	p.Queue(3)                  // Queue D

	// Queue should be played first
	track, ok := p.Next()
	if !ok || track.Title != "C" {
		t.Fatalf("Next() from queue = (%q, %v), want (C, true)", track.Title, ok)
	}

	track, ok = p.Next()
	if !ok || track.Title != "D" {
		t.Fatalf("Next() from queue = (%q, %v), want (D, true)", track.Title, ok)
	}

	// Queue exhausted, resume normal order
	track, ok = p.Next()
	if !ok || track.Title != "B" {
		t.Fatalf("Next() after queue = (%q, %v), want (B, true)", track.Title, ok)
	}
}

// TestNextPlaysQueuedNextTrackOnce checks that a queued track that is also
// next in play order plays once, and that the order then goes on after it.
func TestNextPlaysQueuedNextTrackOnce(t *testing.T) {
	tests := []struct {
		name   string
		repeat RepeatMode
		queue  []int
		want   string // titles that Next returns, "-" when it returns false
	}{
		{name: "next track", queue: []int{1}, want: "BCD-"},
		{name: "next tracks in order", queue: []int{1, 2}, want: "BCD-"},
		{name: "later track", queue: []int{2}, want: "CBCD-"},
		{name: "later then next track", queue: []int{2, 1}, want: "CBCD-"},
		{name: "repeat all", repeat: RepeatAll, queue: []int{1}, want: "BCDA"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := makePlaylist(4, false) // A B C D
			p.SetRepeat(tt.repeat)
			for _, idx := range tt.queue {
				p.Queue(idx)
			}
			var got strings.Builder
			for range len(tt.want) {
				track, ok := p.Next()
				if !ok {
					got.WriteString("-")
					break
				}
				got.WriteString(track.Title)
			}
			if got.String() != tt.want {
				t.Fatalf("Next() plays %q, want %q", got.String(), tt.want)
			}
		})
	}
}

func TestNextRepeatOneResumesOrderAfterQueuedTrack(t *testing.T) {
	p := makePlaylist(2, false) // A B
	p.SetRepeat(RepeatOne)
	p.Queue(1)

	track, ok := p.Next()
	if !ok || track.Title != "B" {
		t.Fatalf("Next() from queue = (%q, %v), want (B, true)", track.Title, ok)
	}

	track, ok = p.Next()
	if !ok || track.Title != "A" {
		t.Fatalf("Next() after queued repeat-one = (%q, %v), want (A, true)", track.Title, ok)
	}

	if current, idx := p.Current(); current.Title != "A" || idx != 0 {
		t.Fatalf("Current() = (%q, %d), want (A, 0)", current.Title, idx)
	}
}

func TestPrevBasic(t *testing.T) {
	p := makePlaylist(3, false)
	p.SetIndex(2) // C

	track, ok := p.Prev()
	if !ok || track.Title != "B" {
		t.Fatalf("Prev() = (%q, %v), want (B, true)", track.Title, ok)
	}

	track, ok = p.Prev()
	if !ok || track.Title != "A" {
		t.Fatalf("Prev() = (%q, %v), want (A, true)", track.Title, ok)
	}

	// At the beginning with RepeatOff
	_, ok = p.Prev()
	if ok {
		t.Fatal("Prev() at beginning should return false with RepeatOff")
	}
}

func TestPrevRepeatAll(t *testing.T) {
	p := makePlaylist(3, false)
	p.SetRepeat(RepeatAll)

	// At position 0, should wrap to end
	track, ok := p.Prev()
	if !ok || track.Title != "C" {
		t.Fatalf("Prev() wrap = (%q, %v), want (C, true)", track.Title, ok)
	}
}

// A play-next track plays outside the play order, so Prev goes back to the
// track that played before it.
func TestPrevFromPlayNextTrack(t *testing.T) {
	for _, tt := range []struct {
		name   string
		repeat RepeatMode
		start  int    // the track that plays before the play-next tracks
		queue  []int  // the play-next tracks
		remove int    // the row to remove, -1 for none
		want   string // the titles that Prev returns, "-" when it returns false
	}{
		{name: "first track", queue: []int{3}, remove: -1, want: "A-"},
		{name: "middle track", start: 1, queue: []int{3}, remove: -1, want: "BA-"},
		{name: "two play-next tracks", start: 1, queue: []int{3, 0}, remove: -1, want: "BA-"},
		{name: "the same track again", start: 1, queue: []int{1}, remove: -1, want: "BA-"},
		{name: "repeat all", repeat: RepeatAll, queue: []int{2}, remove: -1, want: "ADCB"},
		{name: "a play-next track that was next in order", start: 1, queue: []int{2}, remove: -1, want: "BA-"},
		{name: "after a removal of the track before it", start: 1, queue: []int{3}, remove: 1, want: "A-"},
		{name: "after a removal of the first track", queue: []int{3}, remove: 0, want: "-"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := makePlaylist(4, false) // A B C D
			p.SetIndex(tt.start)
			p.SetRepeat(tt.repeat)
			for _, idx := range tt.queue {
				p.Queue(idx)
			}
			for range tt.queue {
				p.Next()
			}
			if tt.remove >= 0 {
				p.Remove(tt.remove)
			}
			playing, _ := p.Current()
			var got strings.Builder
			for range len(tt.want) {
				track, ok := p.Prev()
				if !ok {
					if got.Len() == 0 && track.Title != playing.Title {
						t.Fatalf("Prev() without a previous track = %q, want %q", track.Title, playing.Title)
					}
					got.WriteString("-")
					break
				}
				got.WriteString(track.Title)
			}
			if got.String() != tt.want {
				t.Fatalf("Prev() plays %q, want %q", got.String(), tt.want)
			}
		})
	}
}

func TestPeekNextBasic(t *testing.T) {
	p := makePlaylist(3, false)

	track, ok := p.PeekNext()
	if !ok || track.Title != "B" {
		t.Fatalf("PeekNext() = (%q, %v), want (B, true)", track.Title, ok)
	}

	// PeekNext should NOT advance the position
	cur, _ := p.Current()
	if cur.Title != "A" {
		t.Fatalf("Current after PeekNext = %q, want A", cur.Title)
	}
}

func TestPeekNextAtEnd(t *testing.T) {
	p := makePlaylist(3, false)
	p.SetIndex(2) // C

	// RepeatOff at end
	_, ok := p.PeekNext()
	if ok {
		t.Fatal("PeekNext() at end with RepeatOff should return false")
	}
}

func TestPeekNextRepeatAll(t *testing.T) {
	p := makePlaylist(3, false)
	p.SetRepeat(RepeatAll)
	p.SetIndex(2) // C

	track, ok := p.PeekNext()
	if !ok || track.Title != "A" {
		t.Fatalf("PeekNext() RepeatAll at end = (%q, %v), want (A, true)", track.Title, ok)
	}
}

func TestPeekNextRepeatOne(t *testing.T) {
	p := makePlaylist(3, false)
	p.SetRepeat(RepeatOne)
	p.SetIndex(1) // B

	track, ok := p.PeekNext()
	if !ok || track.Title != "B" {
		t.Fatalf("PeekNext() RepeatOne = (%q, %v), want (B, true)", track.Title, ok)
	}
}

func TestPeekNextWithQueue(t *testing.T) {
	p := makePlaylist(3, false)
	p.Queue(2) // Queue C

	track, ok := p.PeekNext()
	if !ok || track.Title != "C" {
		t.Fatalf("PeekNext() with queue = (%q, %v), want (C, true)", track.Title, ok)
	}
}

func TestPeekNextRepeatOneUsesOrderAfterQueuedTrack(t *testing.T) {
	p := makePlaylist(2, false) // A B
	p.SetRepeat(RepeatOne)
	p.Queue(1)

	if track, ok := p.Next(); !ok || track.Title != "B" {
		t.Fatalf("Next() from queue = (%q, %v), want (B, true)", track.Title, ok)
	}

	track, ok := p.PeekNext()
	if !ok || track.Title != "A" {
		t.Fatalf("PeekNext() after queued repeat-one = (%q, %v), want (A, true)", track.Title, ok)
	}
}

func TestCurrentEmpty(t *testing.T) {
	p := New()

	_, idx := p.Current()
	if idx != -1 {
		t.Fatalf("Current() on empty = %d, want -1", idx)
	}
}

func TestIndexEmpty(t *testing.T) {
	p := New()

	if idx := p.Index(); idx != -1 {
		t.Fatalf("Index() on empty = %d, want -1", idx)
	}
}

func TestNextEmpty(t *testing.T) {
	p := New()

	_, ok := p.Next()
	if ok {
		t.Fatal("Next() on empty should return false")
	}
}

func TestPrevEmpty(t *testing.T) {
	p := New()

	_, ok := p.Prev()
	if ok {
		t.Fatal("Prev() on empty should return false")
	}
}

func TestSetIndex(t *testing.T) {
	p := makePlaylist(5, false)
	p.SetIndex(3) // D

	cur, idx := p.Current()
	if idx != 3 || cur.Title != "D" {
		t.Fatalf("Current() = (%q, %d), want (D, 3)", cur.Title, idx)
	}
}

func TestReplace(t *testing.T) {
	p := makePlaylist(3, false)
	p.SetIndex(2)

	// Replace with new tracks
	newTracks := []Track{
		{Title: "X"},
		{Title: "Y"},
	}
	p.Replace(newTracks)

	if p.Len() != 2 {
		t.Fatalf("Len() = %d, want 2", p.Len())
	}
	cur, idx := p.Current()
	if idx != 0 || cur.Title != "X" {
		t.Fatalf("Current() = (%q, %d), want (X, 0)", cur.Title, idx)
	}
}

// ReplaceAt starts the new list on track start. With shuffle on, start plays
// first and every other track follows once.
func TestReplaceAt(t *testing.T) {
	tracks := make([]Track, 10)
	for i := range tracks {
		tracks[i] = Track{Title: string(rune('K' + i))}
	}
	tests := []struct {
		name    string
		shuffle bool
		replace func(*Playlist)
		want    int
	}{
		{name: "start", replace: func(p *Playlist) { p.ReplaceAt(tracks, 6) }, want: 6},
		{name: "zero", replace: func(p *Playlist) { p.ReplaceAt(tracks, 0) }, want: 0},
		{name: "negative", replace: func(p *Playlist) { p.ReplaceAt(tracks, -1) }, want: 0},
		{name: "past end", replace: func(p *Playlist) { p.ReplaceAt(tracks, 10) }, want: 0},
		{name: "shuffle start", shuffle: true, replace: func(p *Playlist) { p.ReplaceAt(tracks, 6) }, want: 6},
		{name: "shuffle last", shuffle: true, replace: func(p *Playlist) { p.ReplaceAt(tracks, 9) }, want: 9},
		{name: "shuffle past end", shuffle: true, replace: func(p *Playlist) { p.ReplaceAt(tracks, 10) }, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := makePlaylist(3, tt.shuffle)
			p.SetIndex(1)
			p.Queue(0)

			tt.replace(p)

			cur, idx := p.Current()
			if idx != tt.want || cur.Title != tracks[tt.want].Title {
				t.Fatalf("Current() = (%q, %d), want (%q, %d)", cur.Title, idx, tracks[tt.want].Title, tt.want)
			}
			if p.QueueLen() != 0 || p.CurrentIsQueued() {
				t.Fatalf("queue = %d queued=%v, want cleared", p.QueueLen(), p.CurrentIsQueued())
			}
			played := []int{idx}
			for {
				if _, ok := p.Next(); !ok {
					break
				}
				_, idx = p.Current()
				played = append(played, idx)
			}
			want := []int{tt.want}
			for i := range tracks {
				if i > tt.want || (tt.shuffle && i < tt.want) {
					want = append(want, i)
				}
			}
			if tt.shuffle {
				slices.Sort(played[1:])
			}
			if !slices.Equal(played, want) {
				t.Fatalf("played %v, want %v", played, want)
			}
		})
	}
}
