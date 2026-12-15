package player

import (
	"math"
	"time"
)

// An ExternalPlayer plays outside Beep and gives cliamp no PCM. While it
// plays, the visualizers get the demo signal: tones whose levels change at
// random, so the display moves although it does not follow the music.

// demoPartials is the number of tones in the demo signal.
const demoPartials = 14

// demoOmega holds the angular frequency of each tone. The tones are 0.6
// octaves apart and start at 55 Hz, which spreads them over the spectrum.
var demoOmega = func() (omega [demoPartials]float64) {
	for k := range omega {
		omega[k] = 2 * math.Pi * 55 * math.Pow(2, 0.6*float64(k))
	}
	return omega
}()

// demoEpoch is the time origin of the demo signal. It also seeds the noise,
// so each run of cliamp shows a different pattern.
var demoEpoch = time.Now()

// demoHash maps a lattice point of one noise stream to [0, 1).
func demoHash(stream uint64, i int64) float64 {
	h := uint64(i)*0x9E3779B97F4A7C15 ^ stream*0xBF58476D1CE4E5B9
	h ^= h >> 31
	h *= 0x94D049BB133111EB
	h ^= h >> 29
	return float64(h>>11) / (1 << 53)
}

// demoNoise is smooth value noise in [0, 1) along x.
func demoNoise(stream uint64, x float64) float64 {
	i := math.Floor(x)
	f := x - i
	a, b := demoHash(stream, int64(i)), demoHash(stream, int64(i)+1)
	return a + (b-a)*f*f*(3-2*f)
}

// demoFill makes the n frames of the demo signal that end at second end, and
// gives each frame to put with values in [-1, 1]. The result depends only on
// the arguments. The level of each tone stays the same for one call, which
// gives the spectrum analysis clean tones.
func demoFill(n int, end, sampleRate float64, seed uint64, put func(i int, l, r float64)) {
	var left, right, sin, cos, stepSin, stepCos [demoPartials]float64
	beat := end * 2 // 120 beats a minute
	kick := math.Exp(-6*(beat-math.Floor(beat))) * demoHash(seed, int64(beat))
	start := end - float64(n)/sampleRate
	for k := range demoPartials {
		stream := seed + uint64(k)*2 + 1
		// The higher tones are quieter and change faster.
		level := demoNoise(stream, end*(1.2+0.3*float64(k)))
		level = level * level / (1 + 0.2*float64(k))
		if k < 2 {
			level = max(level, kick)
		}
		pan := demoNoise(stream+1, end*0.4)
		left[k] = level * (1 - 0.6*pan)
		right[k] = level * (0.4 + 0.6*pan)
		sin[k], cos[k] = math.Sincos(demoOmega[k] * start)
		stepSin[k], stepCos[k] = math.Sincos(demoOmega[k] / sampleRate)
	}
	for i := range n {
		var l, r float64
		for k := range demoPartials {
			l += left[k] * sin[k]
			r += right[k] * sin[k]
			// Turn the phase by one sample. This costs much less than a
			// sine for each tone of each frame.
			sin[k], cos[k] = sin[k]*stepCos[k]+cos[k]*stepSin[k], cos[k]*stepCos[k]-sin[k]*stepSin[k]
		}
		put(i, max(-1, min(1, l/3)), max(-1, min(1, r/3)))
	}
}

// demoInto gives put the latest n frames of the demo signal while an
// ExternalPlayer plays. It returns the number of frames.
func (p *Player) demoInto(n int, put func(i int, l, r float64)) int {
	if p.paused.Load() || p.tapDisabled.Load() {
		return 0
	}
	demoFill(n, time.Since(demoEpoch).Seconds(), float64(p.sr), uint64(demoEpoch.UnixNano()), put)
	return n
}
