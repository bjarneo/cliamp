package player

import (
	"math"
	"testing"

	"github.com/gopxl/beep/v2"
)

// limitedTone sends a tone with this peak through the limiter in blocks. It
// returns the frames before and after the limiter.
func limitedTone(l *limiter, peak, freq float64, rate beep.SampleRate, seconds float64) (in, out [][2]float64) {
	in = make([][2]float64, int(seconds*float64(rate)))
	for i := range in {
		v := peak * math.Sin(2*math.Pi*freq*float64(i)/float64(rate))
		in[i] = [2]float64{v, -v / 2}
	}
	out = append(out, in...)
	for rest := out; len(rest) > 0; {
		n := min(512, len(rest))
		l.apply(rest[:n])
		rest = rest[n:]
	}
	return in, out
}

// A tone over full scale keeps its shape at a lower level. A cut at full scale
// would bend each wave.
func TestLimiterKeepsTheShapeOfLoudTones(t *testing.T) {
	for _, tc := range []struct {
		peak, freq float64
		rate       beep.SampleRate
	}{
		{1.2, 1000, 44100},
		{2.5, 60, 44100},
		{4, 25, 44100},
		{2.5, 60, 192000},
	} {
		l := newLimiter(tc.rate)
		in, out := limitedTone(&l, tc.peak, tc.freq, tc.rate, 1)
		period := int(float64(tc.rate) / tc.freq)
		var worst, top float64
		for i, frame := range out {
			for c := range frame {
				top = max(top, math.Abs(frame[c]))
				if i > period {
					worst = max(worst, math.Abs(frame[c]-in[i][c]/tc.peak))
				}
			}
		}
		if top > 1+1e-9 {
			t.Errorf("%+v: the highest peak is %v, want at most 1", tc, top)
		}
		if worst > 0.03 {
			t.Errorf("%+v: a sample is %v away from the shape of the tone", tc, worst)
		}
	}
}

func TestLimiterLeavesOtherSoundAlone(t *testing.T) {
	l := newLimiter(44100)
	in, out := limitedTone(&l, 1, 440, 44100, 0.5)
	for i := range in {
		if in[i] != out[i] {
			t.Fatalf("frame %d = %v, want %v", i, out[i], in[i])
		}
	}

	// The level comes back after a loud part, and a broken sample does not
	// mute the sound after it.
	for _, loud := range []float64{2, math.Inf(1), math.NaN()} {
		l.apply([][2]float64{{loud, loud}})
		_, out = limitedTone(&l, 0.5, 440, 44100, 0.01)
		if got := math.Abs(out[25][0]); got < 0.05 {
			t.Errorf("after %v the sound has the level %v", loud, got)
		}
		limitedTone(&l, 0.5, 440, 44100, 20)
		if l.drop != 0 {
			t.Errorf("20 seconds after %v the level is still lower by %v", loud, l.drop)
		}
	}
}
