package plugin

import (
	"github.com/bjarneo/cliamp/ui"
	"testing"
	"time"
)

func TestAnalysisSnapshot(t *testing.T) {
	m := new(Manager)
	buf := make([]float64, 64)
	buf[0] = .3
	ctx := ui.VisTickContext{Now: time.Now(), Playing: true, Analyze: func(spec ui.VisAnalysisSpec) []float64 {
		if spec.BandCount != 64 || spec.Tap != ui.VisTapAudible {
			t.Fatalf("spec %+v", spec)
		}
		return buf
	}, StereoSamplesInto: func(dst [][2]float64) int { dst[0] = [2]float64{.5, -.5}; return 1 }}
	m.Analyze(ctx, "")
	if m.audio.Load() != nil {
		t.Fatal("analysis with no consumers")
	}
	m.wantAudio.Store(true)
	m.Analyze(ctx, "")
	first := m.audio.Load()
	buf[0] = 1
	ctx.Now = ctx.Now.Add(50 * time.Millisecond)
	m.Analyze(ctx, "")
	next := m.audio.Load()
	if first.Bands[0] != .3 || !next.Beat || next.Loudness != .5 || next.Delta != .05 {
		t.Fatal("bad audio snapshot")
	}
}
