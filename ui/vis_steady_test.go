package ui

import (
	"math"
	"strings"
	"testing"
)

// unsteadyLevel returns a sound level that changes in each frame.
func unsteadyLevel(frame int) float64 {
	return 0.5 + 0.35*math.Sin(float64(frame)*0.9)
}

// lateFrame is a frame after 10 minutes. A position of frame times speed jumps
// further the longer cliamp runs.
const lateFrame = 12000

func TestPulseTurnsSteadily(t *testing.T) {
	v := NewVisualizer(44100)
	v.Cols, v.Rows, v.frame = 40, 7, lateFrame
	v.renderPulse(uniformBands(unsteadyLevel(0)))
	for i := 1; i <= 200; i++ {
		v.frame++
		before := v.pulseTurn
		out := v.renderPulse(uniformBands(unsteadyLevel(i)))
		turn := math.Mod(v.pulseTurn-before+2*math.Pi, 2*math.Pi)
		if turn < 0.015 || turn > 0.056 {
			t.Fatalf("frame %d turned the shape by %.3f, want 0.015 to 0.055", i, turn)
		}
		if again := v.renderPulse(uniformBands(unsteadyLevel(i))); again != out {
			t.Fatalf("frame %d changed in a second render", i)
		}
	}
}

func TestBinaryScrollsSteadily(t *testing.T) {
	v := NewVisualizer(44100)
	v.Cols, v.Rows, v.frame = 60, 12, lateFrame
	rows := func(i int) []string {
		return strings.Split(stripSGR(v.renderBinary(uniformBands(unsteadyLevel(i)))), "\n")
	}
	// changed returns the share of the digits that differ when the picture
	// moved up by shift rows.
	changed := func(before, after []string, shift int) float64 {
		n, diff := 0, 0
		for r := 0; r+shift < len(before); r++ {
			for c := range len(after[r]) {
				n++
				if after[r][c] != before[r+shift][c] {
					diff++
				}
			}
		}
		return float64(diff) / float64(n)
	}
	before := rows(0)
	for i := 1; i <= 200; i++ {
		v.frame++
		after := rows(i)
		// A level change also turns some digits, so allow for a quarter.
		if got := min(changed(before, after, 0), changed(before, after, 1)); got > 0.25 {
			t.Fatalf("frame %d changed %.0f%% of the digits, want a scroll of 0 or 1 rows", i, 100*got)
		}
		before = after
	}
}
