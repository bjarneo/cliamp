package player

import (
	"math"

	"github.com/gopxl/beep/v2"
)

const (
	// limiterRelease is the time constant in seconds with which the level
	// rises again. It is long, so the level does not follow single beats.
	limiterRelease = 2.0
	// limiterMinGain bounds the effect of a broken sample. The EQ and the
	// volume together do not boost a sample by more than 18 dB.
	limiterMinGain = 1.0 / 8
)

// limiter lowers the level when a peak is over full scale. An EQ band, a volume
// above 0 dB or the resampler can push loud music there, and the output would
// cut off each peak. The limiter sets the gain that the highest peak needs, and the
// gain then rises slowly. It changes nothing while all peaks fit.
type limiter struct {
	drop    float64 // the current gain is 1 - drop
	release float64 // the part of drop that ends with each frame
}

func newLimiter(sampleRate beep.SampleRate) limiter {
	return limiter{release: 1 / (limiterRelease * float64(sampleRate))}
}

func (l *limiter) apply(samples [][2]float64) {
	for i := range samples {
		s := &samples[i]
		if l.drop > 0 {
			if l.drop -= l.drop * l.release; l.drop < 1e-4 {
				l.drop = 0
			}
		}
		if peak := max(math.Abs(s[0]), math.Abs(s[1])); peak*(1-l.drop) > 1 {
			l.drop = 1 - max(1/peak, limiterMinGain)
		}
		if l.drop == 0 {
			continue
		}
		s[0] *= 1 - l.drop
		s[1] *= 1 - l.drop
	}
}
