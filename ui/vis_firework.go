package ui

import (
	"math"
	"strings"
)

const (
	fireworkMin    = 5  // simultaneous bursts in quiet music
	fireworkMax    = 14 // simultaneous bursts in loud music
	fireworkCycle  = 48 // frames of one burst
	fireworkLaunch = 10 // frames of its launch
)

// fireworkSlot shows one burst after the other. The sound decides at the start
// of a burst whether the slot shows it.
type fireworkSlot struct {
	cycle uint64
	lit   bool
}

// fireworkClock returns the cycle and the age in frames of the burst of a slot.
// Both use the same offset, and the sound does not change it, so a burst keeps
// its place from the launch to the last particle.
func fireworkClock(slot int, frame uint64) (cycle, age uint64) {
	// Steps of 0.618 cycles spread the launches for any number of slots.
	t := frame + uint64(slot)*618%1000*fireworkCycle/1000
	return t / fireworkCycle, t % fireworkCycle
}

// renderFirework draws firework bursts using Braille dots. Each burst launches
// from the bottom with a rising trail, then explodes into a sphere of particles
// that drift downward with gravity and fade. Audio energy drives the number of
// simultaneous bursts and the size of each explosion.
func (v *Visualizer) renderFirework(bands []float64) string {
	height := v.Rows
	dotRows := height * 4
	dotCols := v.columns() * 2
	if dotRows < 4 || dotCols < 4 {
		return strings.Repeat("\n", max(0, height-1))
	}

	grid := v.dotMaskFor(dotRows * dotCols)

	var avgEnergy float64
	if len(bands) > 0 {
		var totalEnergy float64
		for _, e := range bands {
			totalEnergy += e
		}
		avgEnergy = totalEnergy / float64(len(bands))
	}

	numBursts := fireworkMin + int(avgEnergy*(fireworkMax-fireworkMin))
	first := v.fireworkSlots == nil
	if first {
		v.fireworkSlots = make([]fireworkSlot, fireworkMax)
	}

	for i := range v.fireworkSlots {
		cycle, age := fireworkClock(i, v.frame)
		slot := &v.fireworkSlots[i]
		if first || slot.cycle != cycle {
			*slot = fireworkSlot{cycle: cycle, lit: i < numBursts}
		}
		if !slot.lit {
			continue
		}

		// Seed changes each cycle so bursts appear in new positions.
		seed := cycle*104729 + uint64(i)*7919

		// Burst center spread across the upper portion of the panel.
		cx := int((seed * 6271) % uint64(dotCols))
		cy := int((seed*4391)%uint64(dotRows/2)) + dotRows/8

		// Associated band for energy-driven sizing.
		bandIdx := 0
		energy := 0.0
		if len(bands) > 0 {
			bandIdx = int(seed % uint64(len(bands)))
			energy = bands[bandIdx]
		}

		if age < fireworkLaunch {
			// Rising trail from bottom to burst center.
			progress := float64(age) / fireworkLaunch
			trailY := dotRows - 1 - int(float64(dotRows-1-cy)*progress)
			// Short trail of a few dots.
			for dy := range 4 {
				ty := trailY + dy
				if ty >= 0 && ty < dotRows && cx >= 0 && cx < dotCols {
					grid[ty*dotCols+cx] = true
				}
			}
		} else {
			// Burst expansion and fade.
			burstT := float64(age-fireworkLaunch) / (fireworkCycle - fireworkLaunch)

			maxRadius := 3.0 + energy*8.0
			// Fast expansion, then slow drift.
			radius := maxRadius * math.Min(burstT*3.0, 1.0)
			// Gravity pulls particles down over time.
			gravity := burstT * burstT * 5.0
			// Particles fade out over time.
			fade := max(0.0, 1.0-burstT*1.3)

			numParticles := 18 + int(energy*18)
			for p := range numParticles {
				angle := float64(p) / float64(numParticles) * 2 * math.Pi
				pSeed := seed + uint64(p)*2909
				speed := 0.6 + float64(pSeed%400)/1000.0

				px := cx + int(math.Cos(angle)*radius*speed)
				py := cy + int(math.Sin(angle)*radius*speed+gravity)

				// Stochastic fade — more particles disappear as time passes.
				if scatterHash(bandIdx, p, int(seed%100), v.frame) > fade {
					continue
				}

				if px >= 0 && px < dotCols && py >= 0 && py < dotRows {
					grid[py*dotCols+px] = true
				}
			}
		}
	}

	// Top rows bright (red), bottom dimmer (green) — fireworks in a night sky.
	return packBraille(grid, dotCols, height, v.columns(), specRowLevel)
}
