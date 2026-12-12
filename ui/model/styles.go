package model

import (
	"image/color"
	"strings"
	"sync/atomic"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/ui"
)

// styleGen increments on every theme rebuild so render caches invalidate when
// styles change outside SetTheme.
var styleGen atomic.Uint64

const cursorMarker = "▸"

// Model-specific lipgloss styles. They have no initializers: rebuildModelStyles
// builds them from init for the default palette and again on every theme
// change. A style omitted there renders unstyled under every theme.
var (
	titleStyle               lipgloss.Style
	trackStyle               lipgloss.Style
	timeStyle                lipgloss.Style
	statusStyle              lipgloss.Style
	feedbackActivityStyle    lipgloss.Style
	feedbackSuccessStyle     lipgloss.Style
	feedbackWarningStyle     lipgloss.Style
	dimStyle                 lipgloss.Style
	labelStyle               lipgloss.Style
	eqActiveStyle            lipgloss.Style
	eqInactiveStyle          lipgloss.Style
	playlistActiveStyle      lipgloss.Style
	playlistItemStyle        lipgloss.Style
	playlistSelectedStyle    lipgloss.Style
	playlistUnavailableStyle lipgloss.Style
	selectionBackground      string
	helpStyle                lipgloss.Style
	helpKeyStyle             lipgloss.Style
	errorStyle               lipgloss.Style

	seekFillStyle lipgloss.Style
	seekDimStyle  lipgloss.Style
	volBarStyle   lipgloss.Style
	activeToggle  lipgloss.Style
	// favMarkerStyle paints the favorite heart in the theme's red so it
	// reads as a deliberate accent instead of inheriting the dim/unavailable
	// look. The glyph carries U+FE0E (text presentation) so terminals render
	// it as a compact font glyph rather than a large color emoji.
	favMarkerStyle lipgloss.Style
	// favRemovedStyle mutes the same filled heart for unfavorite feedback:
	// identical attractive glyph, faded to signal the removed state instead
	// of switching to a thin outline glyph.
	favRemovedStyle lipgloss.Style
)

func init() { rebuildModelStyles() }

// rebuildModelStyles reconstructs all model-specific lipgloss styles from current color variables.
func rebuildModelStyles() {
	titleStyle = lipgloss.NewStyle().Foreground(ui.ColorTitle).Bold(true)
	trackStyle = lipgloss.NewStyle().Foreground(ui.ColorAccent)
	timeStyle = lipgloss.NewStyle().Foreground(ui.ColorText)
	statusStyle = lipgloss.NewStyle().Foreground(ui.ColorPlaying).Bold(true)
	feedbackActivityStyle = lipgloss.NewStyle().Foreground(ui.ColorDim)
	feedbackSuccessStyle = lipgloss.NewStyle().Foreground(ui.ColorPlaying).Bold(true)
	feedbackWarningStyle = lipgloss.NewStyle().Foreground(ui.ColorWarning).Bold(true)
	dimStyle = lipgloss.NewStyle().Foreground(ui.ColorDim)
	labelStyle = lipgloss.NewStyle().Foreground(ui.ColorText).Bold(true)
	eqActiveStyle = lipgloss.NewStyle().Foreground(ui.ColorAccent).Bold(true)
	eqInactiveStyle = lipgloss.NewStyle().Foreground(ui.ColorDim)
	playlistActiveStyle = lipgloss.NewStyle().Foreground(ui.ColorPlaying).Bold(true)
	playlistItemStyle = lipgloss.NewStyle().Foreground(ui.ColorText)
	playlistSelectedStyle = lipgloss.NewStyle().Foreground(ui.ColorAccent).Bold(true)
	playlistUnavailableStyle = lipgloss.NewStyle().Foreground(ui.ColorDim)
	selectionBackground = ""
	if ui.ColorBackground != nil {
		// The terminal supplies the default background. Only mix a tint when
		// the theme supplies both colors, including on light themes.
		br, bg, bb, _ := ui.ColorBackground.RGBA()
		ar, ag, ab, _ := ui.ColorAccent.RGBA()
		mix := func(base, accent uint32) uint8 { return uint8((base*9 + accent) / 10 >> 8) }
		tint := color.RGBA{R: mix(br, ar), G: mix(bg, ag), B: mix(bb, ab), A: 255}
		selectionBackground = ansi.Style{}.BackgroundColor(tint).String()
	}
	helpStyle = dimStyle
	helpKeyStyle = lipgloss.NewStyle().Foreground(ui.ColorText).Bold(true)
	errorStyle = lipgloss.NewStyle().Foreground(ui.ColorError)

	seekFillStyle = lipgloss.NewStyle().Foreground(ui.ColorSeekBar)
	seekDimStyle = lipgloss.NewStyle().Foreground(ui.ColorDim)
	volBarStyle = lipgloss.NewStyle().Foreground(ui.ColorVolume)
	activeToggle = lipgloss.NewStyle().Foreground(ui.ColorAccent).Bold(true)
	favMarkerStyle = lipgloss.NewStyle().Foreground(ui.ColorError)
	favRemovedStyle = lipgloss.NewStyle().Foreground(ui.ColorDim)
	styleGen.Add(1)
}

// selectedRow preserves colored markers and duration text across style resets.
func selectedRow(line string, width int) string {
	if selectionBackground == "" || width <= 0 {
		return line
	}
	line = truncate(line, width)
	pad := repeatSpaces(max(0, width-singleLineWidth(line)))
	return selectionBackground + strings.ReplaceAll(line, ansi.ResetStyle, ansi.ResetStyle+selectionBackground) + pad + ansi.ResetStyle
}
