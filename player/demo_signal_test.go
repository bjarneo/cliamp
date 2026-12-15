package player

import (
	"math"
	"testing"
)

func demoFrames(n int, end float64, seed uint64) [][2]float64 {
	frames := make([][2]float64, n)
	demoFill(n, end, 44100, seed, func(i int, l, r float64) { frames[i] = [2]float64{l, r} })
	return frames
}

func TestDemoFillIsBoundedAndAudible(t *testing.T) {
	tests := []struct {
		name string
		end  float64
		seed uint64
	}{
		{"start", 0.1, 1},
		{"on a beat", 12.5, 1},
		{"between beats", 12.74, 1},
		{"late", 7200.3, 42},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var peak float64
			for i, f := range demoFrames(4096, tt.end, tt.seed) {
				if math.IsNaN(f[0]) || math.IsNaN(f[1]) || math.Abs(f[0]) > 1 || math.Abs(f[1]) > 1 {
					t.Fatalf("frame %d = %v, want values in [-1, 1]", i, f)
				}
				peak = max(peak, math.Abs(f[0]), math.Abs(f[1]))
			}
			if peak < 0.01 {
				t.Fatalf("peak = %v, want an audible signal", peak)
			}
		})
	}
}

// demoFill turns the phase of each tone by a fixed step per frame. A long
// read and a short read end at the same time, so their last frames must be
// equal. A phase that drifts shows as a difference.
func TestDemoFillPhaseDoesNotDrift(t *testing.T) {
	const long, short, end = 8192, 64, 12.5
	a, b := demoFrames(long, end, 7), demoFrames(short, end, 7)
	for i := range b {
		for ch := range 2 {
			if d := math.Abs(b[i][ch] - a[long-short+i][ch]); d > 1e-6 {
				t.Fatalf("frame %d channel %d drifts by %v", i, ch, d)
			}
		}
	}
}

func TestDemoFillDependsOnTimeAndSeed(t *testing.T) {
	differs := func(a, b [][2]float64) bool {
		for i := range a {
			if a[i] != b[i] {
				return true
			}
		}
		return false
	}
	base := demoFrames(512, 10, 1)
	if differs(base, demoFrames(512, 10, 1)) {
		t.Fatal("demoFill is not deterministic")
	}
	if !differs(base, demoFrames(512, 11, 1)) {
		t.Fatal("the signal did not change with time")
	}
	if !differs(base, demoFrames(512, 10, 2)) {
		t.Fatal("the signal did not change with the seed")
	}
}
