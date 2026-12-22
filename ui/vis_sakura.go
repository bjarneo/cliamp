package ui

import (
	"math"
	"strings"
)

// sakuraShapes defines petal silhouettes as (row, col) dot offsets from center.
// Large shapes represent close petals, small ones distant petals.
var sakuraShapes = [][][2]int{
	// Large — 6 dots, wide teardrop
	{{0, 1}, {1, 0}, {1, 1}, {1, 2}, {2, 0}, {2, 1}},
	{{0, 1}, {1, 0}, {1, 1}, {1, 2}, {2, 1}, {2, 2}},
	{{0, 1}, {0, 2}, {1, 0}, {1, 1}, {1, 2}, {2, 1}},
	// Medium — 4 dots
	{{0, 1}, {1, 0}, {1, 1}, {2, 0}},
	{{0, 0}, {1, 0}, {1, 1}, {2, 1}},
	{{0, 0}, {0, 1}, {1, 1}, {2, 1}},
	// Small — 2-3 dots, distant
	{{0, 0}, {1, 1}},
	{{0, 1}, {1, 0}},
	{{0, 0}, {0, 1}, {1, 0}},
}

const (
	sakuraMin = 12 // petals in silence
	sakuraMax = 28 // petals in loud music
)

// renderSakura draws individual cherry blossom petals drifting slowly downward.
// Each petal is a small Braille silhouette with its own fall speed and gentle
// lateral sway. Energy controls how many petals are on screen — quiet passages
// show a sparse, contemplative drift while louder music fills the air. A petal
// joins or leaves above or below the panel, so none pops in mid-air.
func (v *Visualizer) renderSakura(bands []float64) string {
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

	numPetals := sakuraMin + int(avgEnergy*(sakuraMax-sakuraMin))
	first := v.sakuraShown == nil
	if first {
		v.sakuraShown = make([]bool, sakuraMax)
	}

	for p := range sakuraMax {
		seed := uint64(p)*104729 + 7919

		// Shape — first 3 are large, next 3 medium, last 3 small.
		shapeIdx := int(seed * 4391 % uint64(len(sakuraShapes)))
		shape := sakuraShapes[shapeIdx]

		// Large shapes fall slower (close), small ones faster (distant).
		fallSpeed := 1
		if shapeIdx >= 6 {
			fallSpeed = 2
		}

		// X: spread across entire panel width.
		baseX := int(seed % uint64(dotCols))

		// Y: slow scroll with off-screen buffer for smooth entry/exit.
		wrapH := dotRows + 10
		baseY := int((seed * 3037) % uint64(wrapH))
		y := (baseY+int(v.frame)*fallSpeed/8)%wrapH - 5
		if first || y < -2 || y >= dotRows {
			v.sakuraShown[p] = p < numPetals
		}
		if !v.sakuraShown[p] {
			continue
		}

		// Gentle lateral sway — each petal has its own phase.
		swayPhase := float64(seed%1000) / 1000.0 * 2 * math.Pi
		sway := math.Sin(float64(v.frame)*0.015+swayPhase) * 3.0
		x := baseX + int(sway)

		// Stamp petal onto grid.
		for _, dot := range shape {
			dr := y + dot[0]
			dc := x + dot[1]
			if dr >= 0 && dr < dotRows && dc >= 0 && dc < dotCols {
				grid[dr*dotCols+dc] = true
			}
		}
	}

	// Top rows bright, bottom dimmer.
	return packBraille(grid, dotCols, height, v.columns(), specRowLevel)
}
