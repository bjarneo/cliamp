package ui

import (
	"image/color"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/bjarneo/cliamp/theme"
)

func TestContrastingTextColor(t *testing.T) {
	tests := []struct {
		name   string
		accent string
		want   string
	}{
		{name: "light accent", accent: "#f7df50", want: "#000000"},
		{name: "dark accent", accent: "#3e4a5e", want: "#ffffff"},
		{name: "invalid accent", accent: "blue", want: "#ffffff"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := contrastingTextColor(tt.accent); got != tt.want {
				t.Errorf("contrastingTextColor(%q) = %q, want %q", tt.accent, got, tt.want)
			}
		})
	}
}

// testTheme is a complete custom theme with a light accent.
var testTheme = theme.Theme{
	Name:     "test",
	BG:       "#101418",
	Accent:   "#f7df50",
	BrightFG: "#f0f0f0",
	FG:       "#a0a0a0",
	Green:    "#50fa7b",
	Yellow:   "#f1fa8c",
	Red:      "#ff5555",
}

func TestPaletteFor(t *testing.T) {
	noBG := testTheme
	noBG.BG = ""
	tests := []struct {
		name  string
		theme theme.Theme
		want  Palette
	}{
		{
			name:  "default theme uses terminal colors",
			theme: theme.Default(),
			want: Palette{
				Title:        lipgloss.ANSIColor(2),
				Text:         lipgloss.NoColor{},
				Dim:          lipgloss.ANSIColor(8),
				Accent:       lipgloss.ANSIColor(11),
				Playing:      lipgloss.ANSIColor(2),
				SeekBar:      lipgloss.ANSIColor(11),
				Volume:       lipgloss.ANSIColor(2),
				Error:        lipgloss.ANSIColor(9),
				Warning:      lipgloss.ANSIColor(11),
				KeyBG:        lipgloss.ANSIColor(8),
				KeyFG:        lipgloss.ANSIColor(15),
				SpectrumLow:  lipgloss.ANSIColor(2),
				SpectrumMid:  lipgloss.ANSIColor(11),
				SpectrumHigh: lipgloss.ANSIColor(9),
			},
		},
		{
			name:  "custom theme maps its hex colors",
			theme: testTheme,
			want: Palette{
				Background:   lipgloss.Color("#101418"),
				Title:        lipgloss.Color("#f7df50"),
				Text:         lipgloss.Color("#f0f0f0"),
				Dim:          lipgloss.Color("#a0a0a0"),
				Accent:       lipgloss.Color("#f7df50"),
				Playing:      lipgloss.Color("#50fa7b"),
				SeekBar:      lipgloss.Color("#f7df50"),
				Volume:       lipgloss.Color("#50fa7b"),
				Error:        lipgloss.Color("#ff5555"),
				Warning:      lipgloss.Color("#f1fa8c"),
				KeyBG:        lipgloss.Color("#f7df50"),
				KeyFG:        lipgloss.Color("#000000"),
				SpectrumLow:  lipgloss.Color("#50fa7b"),
				SpectrumMid:  lipgloss.Color("#f1fa8c"),
				SpectrumHigh: lipgloss.Color("#ff5555"),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PaletteFor(tt.theme); got != tt.want {
				t.Fatalf("PaletteFor() =\n%+v\nwant\n%+v", got, tt.want)
			}
		})
	}
	t.Run("custom theme without a background keeps the terminal background", func(t *testing.T) {
		if got := PaletteFor(noBG).Background; got != nil {
			t.Fatalf("Background = %v, want nil", got)
		}
	})
}

// ApplyThemeColors writes the palette of the theme and the spectrum ANSI that
// the visualizers wrap their runs in.
func TestApplyThemeColors(t *testing.T) {
	t.Cleanup(func() { ApplyThemeColors(theme.Default()) })
	for _, th := range []theme.Theme{theme.Default(), testTheme} {
		t.Run(th.Name, func(t *testing.T) {
			ApplyThemeColors(th)
			p := PaletteFor(th)
			got := Palette{
				Background: ColorBackground, Title: ColorTitle, Text: ColorText,
				Dim: ColorDim, Accent: ColorAccent, Playing: ColorPlaying,
				SeekBar: ColorSeekBar, Volume: ColorVolume, Error: ColorError,
				Warning: ColorWarning, KeyBG: ColorKeyBG, KeyFG: ColorKeyFG,
				SpectrumLow: SpectrumLow, SpectrumMid: SpectrumMid, SpectrumHigh: SpectrumHigh,
			}
			if got != p {
				t.Fatalf("globals =\n%+v\nwant\n%+v", got, p)
			}

			fg := func(c color.Color) string { return lipgloss.NewStyle().Foreground(c).Render("x") }
			for _, tier := range []struct {
				tag   int
				level float64
				want  string
			}{
				{tag: -1, level: -1, want: "x"},
				{tag: 0, level: 0.1, want: fg(p.SpectrumLow)},
				{tag: 1, level: 0.4, want: fg(p.SpectrumMid)},
				{tag: 2, level: 0.9, want: fg(p.SpectrumHigh)},
				{tag: 3, level: -1, want: "x"},
			} {
				var sb strings.Builder
				w := styleRunWriter{sb: &sb}
				w.setTag(tier.tag)
				w.writeString("x")
				w.flush()
				if sb.String() != tier.want {
					t.Errorf("styleRunWriter(tag %d) = %q, want %q", tier.tag, sb.String(), tier.want)
				}
				if tier.level >= 0 {
					if got := specWrap(tier.level, "x"); got != tier.want {
						t.Errorf("specWrap(%v) = %q, want %q", tier.level, got, tier.want)
					}
				}
			}
			// Red Sector draws its stars in the dim colour and its bars in
			// the spectrum colours.
			for tag, c := range map[int]color.Color{
				1:                p.Dim,
				redSectorTagLow:  p.SpectrumLow,
				redSectorTagMid:  p.SpectrumMid,
				redSectorTagHigh: p.SpectrumHigh,
			} {
				var sb strings.Builder
				w := styleRunWriter{sb: &sb}
				w.switchStyle(redSectorTierStyle(tag))
				w.writeString("x")
				w.flush()
				if want := fg(c); sb.String() != want {
					t.Errorf("redSectorTierStyle(tag %d) = %q, want %q", tag, sb.String(), want)
				}
			}
		})
	}
}

// specWrap wraps body in the cached ANSI sequences for the spectrum color at
// the given row-bottom (0-1). One string concatenation instead of the several
// allocations a per-call lipgloss.Style.Render would perform.
func specWrap(rowBottom float64, body string) string {
	style := specANSI[specTag(rowBottom)]
	if style.prefix == "" {
		return body
	}
	return style.prefix + body + style.suffix
}

func TestMutedBetween(t *testing.T) {
	contrast := func(a, b color.Color) float64 {
		ar, ag, ab := rgb8(a)
		br, bg, bb := rgb8(b)
		return contrastRatio(relativeLuminance(ar, ag, ab), relativeLuminance(br, bg, bb))
	}
	tests := []struct {
		name string
		fg   string
		bg   string
		want color.RGBA
	}{
		// The contrast limit stops the blend before the largest share.
		{name: "Tokyo Night", fg: "#a9b1d6", bg: "#1a1b26", want: color.RGBA{R: 0x7d, G: 0x83, B: 0x9f, A: 0xff}},
		{name: "Catppuccin Latte", fg: "#4c4f69", bg: "#eff1f5", want: color.RGBA{R: 0x69, G: 0x6c, B: 0x82, A: 0xff}},
		// The largest share stops the blend before the contrast limit.
		{name: "white on black", fg: "#ffffff", bg: "#000000", want: color.RGBA{R: 0x8c, G: 0x8c, B: 0x8c, A: 0xff}},
		{name: "black on white", fg: "#000000", bg: "#ffffff", want: color.RGBA{R: 0x73, G: 0x73, B: 0x73, A: 0xff}},
		// A foreground below the contrast limit stays as it is.
		{name: "low contrast pair", fg: "#777777", bg: "#333333", want: color.RGBA{R: 0x77, G: 0x77, B: 0x77, A: 0xff}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fg, bg := lipgloss.Color(tt.fg), lipgloss.Color(tt.bg)
			got := mutedBetween(fg, bg)
			if got != tt.want {
				t.Fatalf("mutedBetween(%s, %s) = %v, want %v", tt.fg, tt.bg, got, tt.want)
			}
			if contrast(fg, bg) >= mutedMinContrast && contrast(got, bg) < mutedMinContrast {
				t.Errorf("contrast of %v on %s = %.2f, want %.1f or more", got, tt.bg, contrast(got, bg), mutedMinContrast)
			}
		})
	}
}

// ANSI color 11 is almost invisible on a light background. The default palette
// then takes a dark yellow with the contrast of text. A dark background and
// each named theme keep their colors.
func TestDefaultPaletteOnALightBackground(t *testing.T) {
	t.Cleanup(func() { SetTerminalBackground(nil) })
	ansi11 := color.Color(lipgloss.ANSIColor(11))
	named := PaletteFor(testTheme)
	for _, tt := range []struct {
		name, bg string
		light    bool
	}{
		{"white", "#ffffff", true},
		{"Catppuccin Latte", "#eff1f5", true},
		{"Solarized Light", "#fdf6e3", true},
		{"Gruvbox Light", "#fbf1c7", true},
		{"gray", "#808080", true},
		{"Solarized Dark", "#002b36", false},
		{"black", "#000000", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			SetTerminalBackground(nil)
			bg := lipgloss.Color(tt.bg)
			if got := SetTerminalBackground(bg); got != tt.light {
				t.Errorf("SetTerminalBackground reports a change = %v, want %v", got, tt.light)
			}
			p := PaletteFor(theme.Default())
			for role, c := range map[string]color.Color{"accent": p.Accent, "seek bar": p.SeekBar, "warning": p.Warning, "middle band": p.SpectrumMid} {
				ratio := contrastRatio(relativeLuminance(rgb8(c)), relativeLuminance(rgb8(bg)))
				if tt.light && ratio < mutedMinContrast {
					t.Errorf("contrast of the %s color %v = %.2f, want %.1f or more", role, c, ratio, mutedMinContrast)
				}
				if !tt.light && c != ansi11 {
					t.Errorf("%s color = %v, want ANSI color 11", role, c)
				}
			}
			if got := PaletteFor(testTheme); got != named {
				t.Errorf("a named theme changed to %+v", got)
			}
		})
	}
}

func TestDefaultPaletteDerivesDimFromTerminalColors(t *testing.T) {
	t.Cleanup(func() {
		SetTerminalForeground(nil)
		SetTerminalBackground(nil)
	})
	ansi8 := color.Color(lipgloss.ANSIColor(8))
	if got := PaletteFor(theme.Default()).Dim; got != ansi8 {
		t.Fatalf("Dim with no terminal colors = %v, want ANSI color 8", got)
	}

	// One color alone does not change the muted color.
	if SetTerminalForeground(lipgloss.Color("#a9b1d6")) {
		t.Fatal("SetTerminalForeground reported a change with no background")
	}
	if got := PaletteFor(theme.Default()).Dim; got != ansi8 {
		t.Fatalf("Dim with only a foreground = %v, want ANSI color 8", got)
	}

	if !SetTerminalBackground(lipgloss.Color("#1a1b26")) {
		t.Fatal("SetTerminalBackground reported no change for the second color")
	}
	want := color.Color(color.RGBA{R: 0x7d, G: 0x83, B: 0x9f, A: 0xff})
	if got := PaletteFor(theme.Default()).Dim; got != want {
		t.Fatalf("Dim with terminal colors = %v, want %v", got, want)
	}
	if SetTerminalBackground(lipgloss.Color("#1a1b26")) {
		t.Error("SetTerminalBackground reported a change for the same color")
	}
	if got, want := PaletteFor(testTheme).Dim, lipgloss.Color(testTheme.FG); got != want {
		t.Errorf("Dim of a named theme = %v, want its fg %v", got, want)
	}

	if !SetTerminalBackground(nil) {
		t.Fatal("SetTerminalBackground reported no change when it cleared the color")
	}
	if got := PaletteFor(theme.Default()).Dim; got != ansi8 {
		t.Errorf("Dim after the background was cleared = %v, want ANSI color 8", got)
	}
}
