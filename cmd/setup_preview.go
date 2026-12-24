package cmd

import (
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/ui"
)

type previewTickMsg struct {
	vis *ui.Visualizer
	at  time.Time
}

func (a *appearanceState) tick() tea.Cmd {
	vis := a.preview
	return tea.Tick(80*time.Millisecond, func(at time.Time) tea.Msg {
		return previewTickMsg{vis, at}
	})
}

// Feed the player's own renderer a silent demo signal. Setup never opens an audio device.
func (a *appearanceState) spectrum(width, rows int) []string {
	v := a.preview
	mode, ok := ui.StringToVisModeExact(a.selectedVis())
	if !ok && rows > 0 {
		return []string{ansi.Truncate("Plugin preview available in the player", width, "…")}
	}
	if v == nil || !ok || mode == ui.VisNone || rows <= 0 {
		return nil
	}
	v.Cols, v.Rows = width, rows
	if v.Mode != mode {
		v.SetMode(mode)
	}
	phase := float64(a.now.UnixMilli()%60000) / 1000
	wave := func(i int) float64 {
		x := float64(i)*.012 + phase*3
		return .55*math.Sin(x) + .25*math.Sin(x*2.5+phase)
	}
	v.Tick(ui.VisTickContext{
		Now: a.now, Playing: true,
		Analyze: func(spec ui.VisAnalysisSpec) []float64 {
			if spec.BandCount == 0 {
				samples := v.EnsureSampleBuf(spec.FFTSize)
				for i := range samples {
					samples[i] = wave(i)
				}
				v.SetWaveSamples(samples)
				return nil
			}
			bands := make([]float64, spec.BandCount)
			for i := range bands {
				x := float64(i) / float64(len(bands))
				bands[i] = (.54 + .28*math.Sin(phase*4+x*13) + .17*math.Cos(x*41-phase*6)) * (1 - .4*x)
			}
			return bands
		},
		StereoSamplesInto: func(samples [][2]float64) int {
			left, right := .6+.4*math.Sin(phase*5), .6+.4*math.Cos(phase*4)
			for i := range samples {
				samples[i] = [2]float64{wave(i) * left, wave(i+30) * right}
			}
			return len(samples)
		},
	})
	return strings.Split(v.Render(), "\n")
}

func (m *setupModel) renderThemePreviewPane(width, height int) string {
	s, a := m.styles, &m.appearance
	name := a.selectedVis()
	title := a.selectedTheme().Name
	if a.selectedTheme().IsDefault() {
		title = "Terminal"
	}
	lines := []string{
		spread(s.title.Render("Preview"), s.text.Render(bidi.Field(ansi.Truncate(title, width-9, "…"))), width),
		"",
		s.ok.Render("▶ ") + s.text.Render("M83 · ") + s.textBold.Render("Midnight City"),
	}
	if a.err != nil {
		lines[1] = s.err.Render(ansi.Truncate(a.err.Error(), width, "…"))
	}
	rows := min(10, max(3, height-9))
	lines = append(lines, a.spectrum(width, rows)...)
	fill := (width - 13) * 102 / 243
	lines = append(lines, s.text.Render("01:42 ")+s.accent.Render(strings.Repeat("━", fill)+"●")+
		s.dim.Render(strings.Repeat("─", width-13-fill)+" 04:03"), "", s.textBold.Render(bidi.Field(name)))
	if blurb := visualizerBlurb(name); blurb != "" {
		lines = append(lines, wrapPlain(s.text, blurb, width)...)
	}
	if height-len(lines) >= 3 && ansi.StringWidth(m.renderSwatchRow()) <= width {
		lines = append(lines, "", m.renderSwatchRow())
	}
	return strings.Join(clipLines(fitToHeight(lines, height), width, height), "\n")
}
