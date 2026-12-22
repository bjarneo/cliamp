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

// brailleDots returns the dots of a Braille frame as a grid of rows.
func brailleDots(frame string) [][]bool {
	lines := strings.Split(stripSGR(frame), "\n")
	dots := make([][]bool, len(lines)*4)
	for r, line := range lines {
		for col, ch := range []rune(line) {
			for dr := range 4 {
				for dc := range 2 {
					lit := ch >= 0x2800 && ch <= 0x28ff && byte(ch-0x2800)&brailleBit[dr][dc] != 0
					if c := col*2 + dc; c >= len(dots[r*4+dr]) {
						dots[r*4+dr] = append(dots[r*4+dr], lit)
					}
				}
			}
		}
	}
	return dots
}

func TestSakuraPetalsStayOnScreen(t *testing.T) {
	v := NewVisualizer(44100)
	v.Cols, v.Rows, v.frame = 60, 8, lateFrame
	// lone returns a dot inside the panel with no dot near it in other. A
	// petal moves by 1 row and 1 column per frame at most.
	lone := func(dots, other [][]bool) (row, col int, found bool) {
		const near = 2
		for r := near; r < len(dots)-near; r++ {
			for c := near; c < len(dots[r])-near; c++ {
				if !dots[r][c] {
					continue
				}
				ok := false
				for dr := -near; dr <= near; dr++ {
					for dc := -near; dc <= near; dc++ {
						ok = ok || other[r+dr][c+dc]
					}
				}
				if !ok {
					return r, c, true
				}
			}
		}
		return 0, 0, false
	}
	before := brailleDots(v.renderSakura(uniformBands(unsteadyLevel(0))))
	most, fewest := 0, sakuraMax
	for i := 1; i <= 2000; i++ {
		v.frame++
		after := brailleDots(v.renderSakura(uniformBands(unsteadyLevel(i))))
		if r, c, found := lone(after, before); found {
			t.Fatalf("frame %d: a petal appeared at row %d, column %d", i, r, c)
		}
		if r, c, found := lone(before, after); found {
			t.Fatalf("frame %d: a petal vanished at row %d, column %d", i, r, c)
		}
		before = after
		n := 0
		for _, shown := range v.sakuraShown {
			if shown {
				n++
			}
		}
		most, fewest = max(most, n), min(fewest, n)
	}
	if most == fewest {
		t.Fatalf("the sound never changed the number of petals from %d", most)
	}
}

func TestFireworkBurstKeepsItsPlace(t *testing.T) {
	v := NewVisualizer(44100)
	v.Cols, v.Rows, v.frame = 60, 8, lateFrame
	v.renderFirework(uniformBands(unsteadyLevel(0)))
	for i := 1; i <= 2000; i++ {
		before := append([]fireworkSlot(nil), v.fireworkSlots...)
		v.frame++
		v.renderFirework(uniformBands(unsteadyLevel(i)))
		for slot, now := range v.fireworkSlots {
			_, age := fireworkClock(slot, v.frame)
			if changed := now != before[slot]; changed && age != 0 {
				t.Fatalf("frame %d: slot %d changed from %+v to %+v at age %d", i, slot, before[slot], now, age)
			}
			if age == 0 && now.cycle != before[slot].cycle+1 {
				t.Fatalf("frame %d: slot %d went from cycle %d to %d", i, slot, before[slot].cycle, now.cycle)
			}
		}
	}
}
