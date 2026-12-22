package ui

import (
	"image/color"
	"math"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/bjarneo/cliamp/theme"
)

// CLIAMP color palette. With no theme configured these are the standard ANSI
// terminal colors (0-15), which adapt to the user's terminal theme. They have
// no initializers: ApplyThemeColors is the single place that sets them, from
// init for the default palette and again on every theme change.
var (
	ColorBackground color.Color
	ColorTitle      color.Color
	ColorText       color.Color
	ColorDim        color.Color
	ColorAccent     color.Color
	ColorPlaying    color.Color
	ColorSeekBar    color.Color
	ColorVolume     color.Color
	ColorError      color.Color
	ColorWarning    color.Color
	ColorKeyBG      color.Color
	ColorKeyFG      color.Color
	SpectrumLow     color.Color
	SpectrumMid     color.Color
	SpectrumHigh    color.Color
)

func init() { ApplyThemeColors(theme.Default()) }

// terminalFG and terminalBG hold the default colors that the terminal
// reports. They are nil until the terminal answers. The default theme derives
// its muted color from them, and its accent on a light background.
var terminalFG, terminalBG color.Color

// TerminalColorsResetDelay is the wait before a program reads the terminal
// colors again, after a theme with a background gave way to the default
// theme. The renderer writes a queued query before its next frame, and that
// frame hands the default colors back to the terminal. The delay is therefore
// longer than the slowest renderer frame: 200 ms at lowPowerUIFPS in main.go.
const TerminalColorsResetDelay = 500 * time.Millisecond

// SetTerminalForeground records the default foreground color of the terminal.
// Nil clears it. It reports whether the muted color or the accent of the
// default theme changed. After a change, call ApplyThemeColors and rebuild
// each Palette that the caller keeps.
func SetTerminalForeground(c color.Color) bool { return setTerminalColor(&terminalFG, c) }

// SetTerminalBackground records the default background color of the terminal.
// It works like SetTerminalForeground.
func SetTerminalBackground(c color.Color) bool { return setTerminalColor(&terminalBG, c) }

func setTerminalColor(dst *color.Color, c color.Color) bool {
	dim, accent := defaultDim(), defaultAccent()
	*dst = c
	return defaultDim() != dim || defaultAccent() != accent
}

// defaultDim returns the muted color of the default theme: a blend of the
// terminal colors when the terminal has reported both, and ANSI color 8 as
// the fallback. Most terminal palettes give color 8 a contrast below 3:1 on
// the background.
func defaultDim() color.Color {
	if terminalFG == nil || terminalBG == nil {
		return lipgloss.ANSIColor(8)
	}
	return mutedBetween(terminalFG, terminalBG)
}

// defaultAccent returns the accent and warning color of the default theme:
// ANSI color 11, or a dark yellow when the terminal reports a light
// background. Most terminal palettes give color 11 a contrast below 2:1 there.
func defaultAccent() color.Color {
	if terminalBG == nil {
		return lipgloss.ANSIColor(11)
	}
	bg := relativeLuminance(rgb8(terminalBG))
	if bg <= lightLuminance {
		return lipgloss.ANSIColor(11)
	}
	// Black has the contrast of text on each light background, so the loop
	// always ends.
	for share := 100; ; share-- {
		c := color.RGBA{R: uint8(0x9a * share / 100), G: uint8(0x67 * share / 100), A: 0xff}
		if contrastRatio(relativeLuminance(rgb8(c)), bg) >= mutedMinContrast {
			return c
		}
	}
}

// Palette holds the colors that a theme gives the UI. A nil Background keeps
// the terminal background.
type Palette struct {
	Background   color.Color
	Title        color.Color
	Text         color.Color
	Dim          color.Color
	Accent       color.Color
	Playing      color.Color
	SeekBar      color.Color
	Volume       color.Color
	Error        color.Color
	Warning      color.Color
	KeyBG        color.Color
	KeyFG        color.Color
	SpectrumLow  color.Color
	SpectrumMid  color.Color
	SpectrumHigh color.Color
}

// PaletteFor returns the colors of t and changes no UI state. The default
// theme, with empty hex values, maps to the standard ANSI terminal colors.
// Its muted color and its accent are the exceptions. See defaultDim and
// defaultAccent.
func PaletteFor(t theme.Theme) Palette {
	if t.IsDefault() {
		accent := defaultAccent()
		return Palette{
			Title:        lipgloss.ANSIColor(2),
			Text:         lipgloss.NoColor{},
			Dim:          defaultDim(),
			Accent:       accent,
			Playing:      lipgloss.ANSIColor(2),
			SeekBar:      accent,
			Volume:       lipgloss.ANSIColor(2),
			Error:        lipgloss.ANSIColor(9),
			Warning:      accent,
			KeyBG:        lipgloss.ANSIColor(8),
			KeyFG:        lipgloss.ANSIColor(15),
			SpectrumLow:  lipgloss.ANSIColor(2),
			SpectrumMid:  accent,
			SpectrumHigh: lipgloss.ANSIColor(9),
		}
	}
	p := Palette{
		Title:        lipgloss.Color(t.Accent),
		Text:         lipgloss.Color(t.BrightFG),
		Dim:          lipgloss.Color(t.FG),
		Accent:       lipgloss.Color(t.Accent),
		Playing:      lipgloss.Color(t.Green),
		SeekBar:      lipgloss.Color(t.Accent),
		Volume:       lipgloss.Color(t.Green),
		Error:        lipgloss.Color(t.Red),
		Warning:      lipgloss.Color(t.Yellow),
		KeyBG:        lipgloss.Color(t.Accent),
		KeyFG:        lipgloss.Color(contrastingTextColor(t.Accent)),
		SpectrumLow:  lipgloss.Color(t.Green),
		SpectrumMid:  lipgloss.Color(t.Yellow),
		SpectrumHigh: lipgloss.Color(t.Red),
	}
	if t.BG != "" {
		p.Background = lipgloss.Color(t.BG)
	}
	return p
}

// ApplyThemeColors sets the color variables to the palette of t and rebuilds
// the visualizer ANSI that derives from them.
func ApplyThemeColors(t theme.Theme) {
	p := PaletteFor(t)
	ColorBackground = p.Background
	ColorTitle = p.Title
	ColorText = p.Text
	ColorDim = p.Dim
	ColorAccent = p.Accent
	ColorPlaying = p.Playing
	ColorSeekBar = p.SeekBar
	ColorVolume = p.Volume
	ColorError = p.Error
	ColorWarning = p.Warning
	ColorKeyBG = p.KeyBG
	ColorKeyFG = p.KeyFG
	SpectrumLow = p.SpectrumLow
	SpectrumMid = p.SpectrumMid
	SpectrumHigh = p.SpectrumHigh

	refreshSpecANSI()
	refreshRedSectorANSI()
	refreshYinYangANSI()
	refreshEtherealANSI()
	refreshMusicVisANSI(t)
}

const (
	// mutedMinContrast is the WCAG AA contrast for text. The built-in themes
	// keep their muted color at this contrast or more.
	mutedMinContrast = 4.5
	// mutedMaxBlend is the largest share of the background in the muted
	// color, in percent.
	mutedMaxBlend = 45
	// lightLuminance is the relative luminance above which black has more
	// contrast than white.
	lightLuminance = 0.179
)

// mutedBetween returns a color for secondary text on bg. It blends fg toward
// bg as far as mutedMaxBlend, and stops while the contrast on bg is still
// mutedMinContrast. When fg itself has less contrast, it returns fg.
func mutedBetween(fg, bg color.Color) color.Color {
	fgR, fgG, fgB := rgb8(fg)
	bgR, bgG, bgB := rgb8(bg)
	bgLuminance := relativeLuminance(bgR, bgG, bgB)
	muted := color.RGBA{R: fgR, G: fgG, B: fgB, A: 0xff}
	for share := 1; share <= mutedMaxBlend; share++ {
		mix := func(f, b uint8) uint8 {
			return uint8((int(f)*(100-share) + int(b)*share + 50) / 100)
		}
		c := color.RGBA{R: mix(fgR, bgR), G: mix(fgG, bgG), B: mix(fgB, bgB), A: 0xff}
		if contrastRatio(relativeLuminance(c.R, c.G, c.B), bgLuminance) < mutedMinContrast {
			break
		}
		muted = c
	}
	return muted
}

// rgb8 returns the 8-bit channels of c.
func rgb8(c color.Color) (r, g, b uint8) {
	r16, g16, b16, _ := c.RGBA()
	return uint8(r16 >> 8), uint8(g16 >> 8), uint8(b16 >> 8)
}

// relativeLuminance returns the WCAG relative luminance of an sRGB color.
func relativeLuminance(r, g, b uint8) float64 {
	linear := func(channel uint8) float64 {
		component := float64(channel) / 255
		if component <= 0.04045 {
			return component / 12.92
		}
		return math.Pow((component+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}

// contrastRatio returns the WCAG contrast of two relative luminances.
func contrastRatio(a, b float64) float64 {
	return (max(a, b) + 0.05) / (min(a, b) + 0.05)
}

func contrastingTextColor(hex string) string {
	value, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 24)
	if err != nil {
		return "#ffffff"
	}
	luminance := relativeLuminance(uint8(value>>16), uint8(value>>8), uint8(value))
	if luminance > lightLuminance {
		return "#000000"
	}
	return "#ffffff"
}
