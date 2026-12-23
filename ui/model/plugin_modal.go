package model

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"charm.land/lipgloss/v2"
)

// PluginSelectMsg asks the UI to show a selector requested by a plugin. OnDone
// runs with the chosen index, or -1 when the user cancels.
type PluginSelectMsg struct {
	Title   string
	Options []string
	// Cursor is the 1-based option to start on; 0 starts at the first one.
	Cursor   int
	OnDone   func(index int)
	OnCancel func()
}

// SetVisMsg asks the UI to switch the active visualizer. A plugin cannot touch
// the model directly, so it sends this instead.
type SetVisMsg struct {
	Name string
}

// pluginSelectBoxStyle holds the shared border and padding style for plugin selectors.
var pluginSelectBoxStyle = lipgloss.NewStyle().
	Border(lipgloss.RoundedBorder()).
	BorderForeground(lipgloss.Color("240")).
	Padding(0, 1)

// pluginSelectState is the open plugin selector.
type pluginSelectState struct {
	title          string
	options        []string
	cursor         int
	maxOptionWidth int
	widthComputed  bool
	onDone         func(index int)
	onCancel       func()
}

func newPluginSelectState(msg PluginSelectMsg, cursor int) *pluginSelectState {
	maxOptionWidth := 0
	options := make([]string, len(msg.Options))
	for i, option := range msg.Options {
		options[i] = terminalText(option)
		maxOptionWidth = max(maxOptionWidth, lipgloss.Width(options[i]))
	}
	return &pluginSelectState{
		title:          terminalText(msg.Title),
		options:        options,
		cursor:         cursor,
		maxOptionWidth: maxOptionWidth,
		widthComputed:  true,
		onDone:         msg.OnDone,
		onCancel:       msg.OnCancel,
	}
}

// handlePluginSelectKey drives the open selector. It returns true when the key was
// consumed.
func (m *Model) handlePluginSelectKey(msg tea.KeyPressMsg) bool {
	sel := m.pluginSelect
	if sel == nil || len(sel.options) == 0 {
		m.pluginSelect = nil
		return false
	}
	switch msg.String() {
	case "esc", "q":
		m.pluginSelect = nil
		if sel.onCancel != nil {
			sel.onCancel()
			return true
		}
		if sel.onDone != nil {
			sel.onDone(-1)
		}
	case "enter", "space":
		index := sel.cursor
		m.pluginSelect = nil
		if sel.onDone != nil {
			sel.onDone(index)
		}
	case "up", "k":
		sel.cursor = (sel.cursor - 1 + len(sel.options)) % len(sel.options)
	case "down", "j":
		sel.cursor = (sel.cursor + 1) % len(sel.options)
	case "home":
		sel.cursor = 0
	case "end":
		sel.cursor = len(sel.options) - 1
	}
	return true
}

// renderPluginSelect draws the selector as a centered box over the frame.
func (m Model) renderPluginSelect() string {
	sel := m.pluginSelect
	if sel == nil {
		return ""
	}
	optWidth := sel.maxOptionWidth
	if !sel.widthComputed {
		for _, option := range sel.options {
			optWidth = max(optWidth, lipgloss.Width(option))
		}
	}
	// width counts the padding of the box and not its border. A line that is
	// too long wraps, and the list then does not fit on the screen.
	const keys = "  ↑/↓ move   enter select   esc cancel"
	width := min(max(optWidth+6, lipgloss.Width(sel.title)+2, lipgloss.Width(keys)+2), max(20, m.layout.frameWidth-4))

	title := truncate(sel.title, width-2)
	// The list can be longer than the screen (the visualizer picker lists every
	// mode). Show a window around the cursor so the selected option is always
	// visible, with markers when there is more above or below.
	// Title, blank line, options, up to two "more" indicators, blank line,
	// footer and the box borders: keep the whole box inside the terminal.
	visible := len(sel.options)
	if maxRows := max(1, m.height-8); visible > maxRows {
		visible = maxRows
	}
	start := 0
	if sel.cursor >= visible {
		start = sel.cursor - visible + 1
	}
	if end := start + visible; end > len(sel.options) {
		start = max(0, len(sel.options)-visible)
	}
	end := min(start+visible, len(sel.options))

	var b strings.Builder
	b.WriteString(title)
	b.WriteString("\n\n")
	if start > 0 {
		b.WriteString(dimStyle.Render("  ↑ ") + truncate(fmt.Sprintf("%d more", start), width-6))
		b.WriteString("\n")
	}
	for i := start; i < end; i++ {
		option := truncate(sel.options[i], width-4)
		line := "  " + option
		if i == sel.cursor {
			line = "▸ " + option
		}
		b.WriteString(line)
		if i < end-1 || end < len(sel.options) {
			b.WriteString("\n")
		}
	}
	if end < len(sel.options) {
		b.WriteString(dimStyle.Render("  ↓ ") + truncate(fmt.Sprintf("%d more", len(sel.options)-end), width-6))
	}
	b.WriteString("\n\n")
	b.WriteString(dimStyle.Render(truncate(keys, width-2)))

	return pluginSelectBoxStyle.Width(width + 2).Render(b.String())
}

// overlayCentered places box over frame, centered. Whole frame lines are
// replaced inside the box's band, so the underlay styling cannot leak into it.
// The frame can have fewer lines than height, and the box can use them all.
func overlayCentered(frame, box string, width, height int) string {
	boxLines := strings.Split(box, "\n")
	boxWidth := 0
	for _, line := range boxLines {
		boxWidth = max(boxWidth, lipgloss.Width(line))
	}
	frameLines := strings.Split(frame, "\n")
	top := max(0, (height-len(boxLines))/2)
	left := max(0, (width-boxWidth)/2)
	for i, line := range boxLines {
		row := top + i
		if row >= height {
			break
		}
		for row >= len(frameLines) {
			frameLines = append(frameLines, "")
		}
		pad := left
		if pad > 0 {
			line = strings.Repeat(" ", pad) + line
		}
		frameLines[row] = line
	}
	return strings.Join(frameLines, "\n")
}
