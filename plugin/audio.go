package plugin

import (
	"math"
	"slices"
	"time"

	"github.com/bjarneo/cliamp/ui"
)

type audioFrame struct {
	Bands    []float64    `json:"bands"`
	Peaks    []float64    `json:"peaks"`
	Stereo   [][2]float64 `json:"stereo"`
	Loudness float64      `json:"loudness"`
	Beat     bool         `json:"beat"`
	Delta    float64      `json:"delta"`
	at       time.Time
	bass     float64
	lastBeat time.Time
}

// Analyze runs on the visualizer tick. The driver can reuse its buffers as
// soon as this returns. Workers only read the immutable copy.
func (m *Manager) Analyze(ctx ui.VisTickContext, name string) {
	n := 0
	if p := m.visualizer(name); p != nil {
		n = p.Bands
	}
	if n == 0 {
		if !m.wantAudio.Load() {
			return
		}
		n = 64
	}
	if ctx.Analyze == nil {
		return
	}
	frame := &audioFrame{at: ctx.Now}
	frame.Bands = slices.Clone(ctx.Analyze(ui.VisAnalysisSpec{BandCount: n, Tap: ui.VisTapAudible}))
	frame.Peaks = slices.Clone(frame.Bands)
	if ctx.StereoSamplesInto != nil && ctx.Playing && !ctx.Paused {
		buf := make([][2]float64, 256)
		frame.Stereo = buf[:ctx.StereoSamplesInto(buf)]
	}
	for _, pair := range frame.Stereo {
		frame.Loudness += pair[0]*pair[0] + pair[1]*pair[1]
	}
	frame.Loudness = math.Sqrt(frame.Loudness / float64(max(1, 2*len(frame.Stereo))))
	for _, v := range frame.Bands[:len(frame.Bands)/5] {
		frame.bass = max(frame.bass, v)
	}
	if prev := m.audio.Load(); prev != nil {
		frame.Delta = max(0, ctx.Now.Sub(prev.at).Seconds())
		frame.lastBeat = prev.lastBeat
		if frame.bass > prev.bass*1.25+.08 && ctx.Now.Sub(prev.lastBeat) > 180*time.Millisecond {
			frame.Beat = true
			frame.lastBeat = ctx.Now
		}
		for j := range min(len(prev.Peaks), len(frame.Peaks)) {
			frame.Peaks[j] = max(frame.Peaks[j], prev.Peaks[j]-frame.Delta)
		}
	}
	m.audio.Store(frame)
}
