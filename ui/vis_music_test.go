package ui

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/bjarneo/cliamp/theme"
)

var musicVisModes = []struct {
	name string
	mode VisMode
}{
	{"DreamWarp", VisDreamWarp},
	{"EmberScope", VisEmberScope},
	{"FractalBloom", VisFractalBloom},
	{"LightSynth", VisLightSynth},
	{"PetalStream", VisPetalStream},
	{"ScopeForms", VisScopeForms},
	{"SmokeChasers", VisSmokeChasers},
	{"Transmute", VisTransmute},
	{"WaveSheet", VisWaveSheet},
	{"IonCloud", VisIonCloud},
}

func TestMusicVisualizersFitPanel(t *testing.T) {
	sizes := []struct{ cols, rows int }{
		{1, 1},
		{4, 2},
		{13, 3},
		{76, 7},
		{140, 24},
	}
	for _, m := range musicVisModes {
		t.Run(m.name, func(t *testing.T) {
			for _, sz := range sizes {
				t.Run(fmt.Sprintf("%dx%d", sz.cols, sz.rows), func(t *testing.T) {
					v := NewVisualizer(44100)
					v.Cols, v.Rows, v.Mode = sz.cols, sz.rows, m.mode
					now := time.Unix(1700000000, 0)
					for frame := range 5 {
						v.Tick(VisTickContext{
							Now:     now.Add(time.Duration(frame) * TickFast),
							Playing: true,
						})
					}
					out := v.Render()
					lines := strings.Split(out, "\n")
					if len(lines) != sz.rows {
						t.Fatalf("got %d rows, want %d", len(lines), sz.rows)
					}
					for r, line := range lines {
						if got := lipgloss.Width(line); got != sz.cols {
							t.Fatalf("row %d: got width %d, want %d", r, got, sz.cols)
						}
					}
				})
			}
		})
	}
}

// Windows can report no elapsed time between the frame and a resize.
func TestEmberScopeResizeAtZeroDelta(t *testing.T) {
	e := newEmberScopeEngine().(*emberScopeEngine)
	var canvas musicVisCanvas
	for _, size := range []struct{ cols, rows int }{{148, 96}, {200, 100}} {
		t.Run(fmt.Sprintf("%dx%d", size.cols, size.rows), func(t *testing.T) {
			canvas.resize(size.cols, size.rows)
			before := e.tick
			// Both driver paths resize the engine before drawing the frame.
			e.resize(size.cols, size.rows)
			if e.tick != before {
				t.Fatal("resize advanced the scene before a frame delta was known")
			}
			e.draw(&musicVisInput{}, &canvas)
			visible := false
			for _, ink := range canvas.cells {
				visible = visible || ink != mvInkGround
			}
			if !visible {
				t.Fatal("the first frame at the new size is empty")
			}
			tick := e.tick
			e.draw(&musicVisInput{}, &canvas)
			if e.tick != tick {
				t.Fatal("a second frame without elapsed time advanced the scene")
			}
		})
	}
}

func TestDreamWarpPick(t *testing.T) {
	tests := []struct {
		share float32
		want  uint32
	}{
		{0, 0},
		{0.5, 1 << 31},
		{math.Nextafter32(1, 0), 1<<32 - 1<<8},
		{1, math.MaxUint32},
	}
	for _, tt := range tests {
		if got := dwPick(tt.share); got != tt.want {
			t.Errorf("dwPick(%v) = %d, want %d", tt.share, got, tt.want)
		}
	}
}

// TestScopeFormsHypercubeTurnsSmoothly draws the hypercube past the wrap of its
// angle and checks that no frame moves its points much more than the others.
func TestScopeFormsHypercubeTurnsSmoothly(t *testing.T) {
	e := newScopeFormsEngine().(*scopeFormsEngine)
	e.from, e.to = sfHyper, sfHyper
	e.quiet = 0
	var canvas musicVisCanvas
	canvas.resize(148, 96)
	e.resize(148, 96)
	in := musicVisInput{playing: true, bands: 32, loudness: 0.3, dt: 0.05}
	for i := range in.levels {
		in.levels[i] = 0.3
	}
	const settle = 100
	var prev [sfPoints]sfFormPt
	var usual float64
	wraps := 0
	for frame := range 2600 {
		e.sinceChange, e.beats = 0, 0
		before := e.hyper
		e.draw(&in, &canvas)
		var move float64
		for i := range prev {
			var d float64
			for axis := range 3 {
				x := float64(e.forms[i].at[axis] - prev[i].at[axis])
				d += x * x
			}
			move += math.Sqrt(d) / sfPoints
		}
		prev = e.forms
		if e.hyper < before {
			wraps++
		}
		switch {
		case frame < settle:
		case frame == settle:
			usual = move
		case move > 5*usual:
			t.Fatalf("frame %d moved the points by %.3f, frame %d by %.3f", frame, move, settle, usual)
		}
	}
	if wraps == 0 {
		t.Fatal("the angle never wrapped")
	}
}

func TestMusicVisualizersBrailleAndTransparentBG(t *testing.T) {
	signal := make([]float64, 2048)
	for i := range signal {
		signal[i] = 0.6 * float64((i*29)%100-50) / 50.0
	}
	for _, m := range musicVisModes {
		t.Run(m.name, func(t *testing.T) {
			v := NewVisualizer(44100)
			v.Cols, v.Rows, v.Mode = 76, 7, m.mode
			now := time.Unix(1700000000, 0)
			ctx := VisTickContext{
				Playing: true,
				Analyze: func(spec VisAnalysisSpec) []float64 {
					return v.Analyze(signal, spec)
				},
			}
			for frame := range 20 {
				ctx.Now = now.Add(time.Duration(frame) * TickFast)
				v.Tick(ctx)
			}
			out := v.Render()
			if strings.Contains(out, "48;2;") || strings.Contains(out, "48;5;") {
				t.Fatal("visualizer painted a solid background")
			}
			lit := 0
			for _, r := range stripSGR(out) {
				if r == '\n' {
					continue
				}
				if r < '\u2800' || r > '\u28ff' {
					t.Fatalf("non-Braille rune %q", r)
				}
				if r != '\u2800' {
					lit++
				}
			}
			if lit == 0 {
				t.Fatal("visualizer drew zero lit Braille cells under signal")
			}
		})
	}
}

func TestMusicVisualizersRenderIdempotent(t *testing.T) {
	for _, m := range musicVisModes {
		t.Run(m.name, func(t *testing.T) {
			v := NewVisualizer(44100)
			v.Cols, v.Rows, v.Mode = 60, 7, m.mode
			now := time.Unix(1700000000, 0)
			v.Tick(VisTickContext{Now: now, Playing: true})
			v.Tick(VisTickContext{Now: now.Add(TickFast), Playing: true})
			first := v.Render()
			second := v.Render()
			if first != second {
				t.Fatal("consecutive Render calls without Tick produced different output")
			}
		})
	}
}

func TestMusicVisualizersFollowThemeColors(t *testing.T) {
	t.Cleanup(func() { ApplyThemeColors(theme.Default()) })
	signal := make([]float64, 2048)
	for i := range signal {
		signal[i] = 0.7 * float64((i*31)%100-50) / 50.0
	}
	for _, m := range musicVisModes {
		t.Run(m.name, func(t *testing.T) {
			ApplyThemeColors(theme.Default())
			v := NewVisualizer(44100)
			v.Cols, v.Rows, v.Mode = 76, 7, m.mode
			now := time.Unix(1700000000, 0)
			ctx := VisTickContext{
				Playing: true,
				Analyze: func(spec VisAnalysisSpec) []float64 {
					return v.Analyze(signal, spec)
				},
			}
			for frame := range 15 {
				ctx.Now = now.Add(time.Duration(frame) * TickFast)
				v.Tick(ctx)
			}
			defaultFrame := v.Render()
			if strings.Contains(defaultFrame, "38;2;") {
				t.Fatal("default theme emitted 24-bit truecolor instead of terminal ANSI colors")
			}

			ApplyThemeColors(testTheme)
			customFrame := v.Render()
			if stripSGR(customFrame) != stripSGR(defaultFrame) {
				t.Fatal("changing theme altered Braille geometry without a tick")
			}
			if customFrame == defaultFrame {
				t.Fatal("changing to a custom theme did not recolor the frame")
			}

			ApplyThemeColors(theme.Default())
			restoredFrame := v.Render()
			if restoredFrame != defaultFrame {
				t.Fatal("returning to default theme did not restore terminal ANSI output")
			}
		})
	}
}

func TestMusicVisualizersPauseAndOverlay(t *testing.T) {
	for _, m := range musicVisModes {
		t.Run(m.name, func(t *testing.T) {
			v := NewVisualizer(44100)
			v.Cols, v.Rows, v.Mode = 60, 7, m.mode
			now := time.Unix(1700000000, 0)
			v.Tick(VisTickContext{Now: now, Playing: true})
			v.Tick(VisTickContext{Now: now.Add(TickFast), Playing: true})
			before := v.Render()

			// Overlay active should suspend advancement.
			v.Tick(VisTickContext{Now: now.Add(time.Second), Playing: true, OverlayActive: true})
			if got := v.Render(); got != before {
				t.Fatal("overlay active advanced the visualizer")
			}

			// Pause should keep the paused frame and settle cleanly.
			v.Tick(VisTickContext{Now: now.Add(2 * time.Second), Paused: true})
			if got := v.Render(); got == "" {
				t.Fatal("paused frame rendered empty")
			}
		})
	}
}
