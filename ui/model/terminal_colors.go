package model

import (
	"image/color"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
)

// terminalColorsFocusDelay covers a terminal that loads a new color scheme
// after it gets the focus back.
const terminalColorsFocusDelay = time.Second

// terminalColorsDueMsg asks the Model to read the terminal colors again.
type terminalColorsDueMsg struct{}

// terminalColorsLaterCmd sends terminalColorsDueMsg after delay.
func terminalColorsLaterCmd(delay time.Duration) tea.Cmd {
	return teaTick(delay, func(time.Time) tea.Msg { return terminalColorsDueMsg{} })
}

// usesTerminalColors reports whether the default theme draws on a screen.
// Only then are the colors that the terminal reports its own: View gives the
// terminal the default colors of a theme with a background.
func (m Model) usesTerminalColors() bool {
	return !m.headless && m.themeIdx == -1 && ui.ColorBackground == nil
}

// askTerminalColors asks the terminal for its default foreground and
// background colors. The answers arrive as tea.ForegroundColorMsg and
// tea.BackgroundColorMsg. It returns nil when the default theme is not in
// use.
func (m Model) askTerminalColors() tea.Cmd {
	if !m.usesTerminalColors() {
		return nil
	}
	return tea.Batch(tea.RequestForegroundColor, tea.RequestBackgroundColor)
}

// terminalColorReported records a default color that the terminal reported
// and rebuilds the default theme. It drops an answer that arrives under
// another theme.
func (m Model) terminalColorReported(c color.Color, record func(color.Color) bool) {
	if c != nil && m.usesTerminalColors() && record(c) {
		applyThemeAll(theme.Default())
	}
}
