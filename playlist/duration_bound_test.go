package playlist

import (
	"math"
	"math/bits"
	"testing"
	"time"
)

// aboveBound returns a length above MaxDurationSecs, or false on a platform
// whose int is too small to hold one.
func aboveBound() (int, bool) {
	if bits.UintSize < 64 {
		return 0, false
	}
	v := int64(MaxDurationSecs) + 1
	return int(v), true
}

func TestKnownSecs(t *testing.T) {
	tests := []struct {
		name string
		in   int
		want int
	}{
		{"negative", -1, 0},
		{"zero", 0, 0},
		{"small", 12, 12},
		{"at the bound", MaxDurationSecs, MaxDurationSecs},
		{"minimum int", math.MinInt, 0},
	}
	if v, ok := aboveBound(); ok {
		tests = append(tests,
			struct {
				name string
				in   int
				want int
			}{"above the bound", v, 0},
			struct {
				name string
				in   int
				want int
			}{"maximum int", math.MaxInt, 0})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := KnownSecs(tt.in); got != tt.want {
				t.Fatalf("KnownSecs(%d) = %d, want %d", tt.in, got, tt.want)
			}
			track := Track{DurationSecs: tt.in}
			if got := track.KnownDurationSecs(); got != tt.want {
				t.Fatalf("KnownDurationSecs() = %d, want %d", got, tt.want)
			}
			if got, want := track.Duration(), time.Duration(tt.want)*time.Second; got != want {
				t.Fatalf("Duration() = %v, want %v", got, want)
			}
		})
	}
}

func TestTotalDurationSecsBound(t *testing.T) {
	tests := []struct {
		name   string
		tracks []Track
		want   int
	}{
		{"unknown values are skipped", []Track{{DurationSecs: 10}, {DurationSecs: -5}, {}, {DurationSecs: 20}}, 30},
		{"sum stops at the bound", []Track{{DurationSecs: MaxDurationSecs}, {DurationSecs: 5}, {DurationSecs: MaxDurationSecs}}, MaxDurationSecs},
	}
	if v, ok := aboveBound(); ok {
		tests = append(tests, struct {
			name   string
			tracks []Track
			want   int
		}{"a value above the bound is unknown", []Track{{DurationSecs: v}, {DurationSecs: 7}}, 7})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := TotalDurationSecs(tt.tracks); got != tt.want {
				t.Fatalf("TotalDurationSecs = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestPreviewSumBound(t *testing.T) {
	build := func(secs ...int) *Playlist {
		p := New()
		tracks := []Track{{Title: "now", DurationSecs: 1}}
		for _, s := range secs {
			tracks = append(tracks, Track{Title: "t", DurationSecs: s})
		}
		p.Replace(tracks)
		return p
	}
	t.Run("sum stops at the bound", func(t *testing.T) {
		_, got := build(MaxDurationSecs, MaxDurationSecs, 5).Preview(1, false, map[string]int{})
		if got != MaxDurationSecs {
			t.Fatalf("seconds = %d, want %d", got, MaxDurationSecs)
		}
	})
	t.Run("probed length at the bound", func(t *testing.T) {
		p := New()
		p.Replace([]Track{{Title: "now", DurationSecs: 1}, {Title: "t", Path: "/a.mp3"}})
		_, got := p.Preview(1, false, map[string]int{"/a.mp3": MaxDurationSecs})
		if got != MaxDurationSecs {
			t.Fatalf("seconds = %d, want %d", got, MaxDurationSecs)
		}
	})
	if v, ok := aboveBound(); ok {
		t.Run("track length above the bound is unknown", func(t *testing.T) {
			_, got := build(10, v).Preview(1, false, map[string]int{})
			if got != -1 {
				t.Fatalf("seconds = %d, want -1", got)
			}
		})
		t.Run("probed length above the bound is unknown", func(t *testing.T) {
			p := New()
			p.Replace([]Track{{Title: "now", DurationSecs: 1}, {Title: "t", Path: "/a.mp3"}})
			_, got := p.Preview(1, false, map[string]int{"/a.mp3": v})
			if got != -1 {
				t.Fatalf("seconds = %d, want -1", got)
			}
		})
	}
}
