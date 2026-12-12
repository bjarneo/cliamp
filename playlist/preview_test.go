package playlist

import (
	"slices"
	"testing"
)

func TestPreviewMatchesPlayback(t *testing.T) {
	for _, tc := range []struct {
		name              string
		repeat            RepeatMode
		queue             []int
		detached, shuffle bool
		seconds           int
	}{
		{name: "linear", seconds: 50},
		{name: "queued next consumes its place", queue: []int{1, 2}, seconds: 50},
		{name: "out of order", queue: []int{3, 2}, seconds: 80},
		{name: "detached", queue: []int{2}, detached: true, seconds: 60},
		{name: "one after queue", queue: []int{3}, repeat: RepeatOne, seconds: -1},
		{name: "all wraps", repeat: RepeatAll, seconds: -1},
		{name: "shuffle ends before random wrap", repeat: RepeatAll, shuffle: true, seconds: -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := New()
			p.Replace([]Track{{Title: "A", DurationSecs: 10}, {Title: "Skip", Unplayable: true}, {Title: "B", DurationSecs: 20}, {Title: "C", DurationSecs: 30}})
			if tc.shuffle {
				p.SetTrack(1, Track{Title: "D", DurationSecs: 9})
				p.ToggleShuffle()
			}
			p.SetRepeat(tc.repeat)
			for _, i := range tc.queue {
				p.Queue(i)
			}
			rev := p.Revision()
			before := p.Snapshot()
			next, seconds := p.Preview(6, tc.detached, map[string]int{})
			if !p.matches(before) || p.Revision() != rev || seconds != tc.seconds || len(next) == 0 {
				t.Fatalf("preview changed state or duration: %v, %d", next, seconds)
			}
			for i, track := range next {
				var got Track
				if tc.detached && i == 0 {
					sel, _ := p.ActivateSelected()
					got = sel.Track
				} else {
					got, _ = p.Next()
				}
				if got.Title != track.Title {
					t.Fatalf("preview %d: %s, actual %s", i, track.Title, got.Title)
				}
			}
			if tc.shuffle && !p.atShuffleWrap() {
				t.Fatal("preview predicted the next shuffle")
			}
		})
	}
	p := New()
	p.Replace([]Track{{Title: "A"}, {Title: "B"}, {Title: "C", DurationSecs: 42}})
	next, seconds := p.Preview(3, false, map[string]int{})
	if seconds != -1 || !slices.Equal([]string{next[0].Title, next[1].Title}, []string{"B", "C"}) {
		t.Fatalf("unknown length: %v %d", next, seconds)
	}
}
