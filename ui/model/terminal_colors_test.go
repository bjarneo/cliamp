package model

import (
	"fmt"
	"image/color"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
)

// The colors of a Tokyo Night terminal, and the muted color that the default
// theme blends from them.
var (
	tokyoNightFG    = tea.ForegroundColorMsg{Color: lipgloss.Color("#a9b1d6")}
	tokyoNightBG    = tea.BackgroundColorMsg{Color: lipgloss.Color("#1a1b26")}
	tokyoNightMuted = color.Color(color.RGBA{R: 0x7d, G: 0x83, B: 0x9f, A: 0xff})
)

var namedTestTheme = theme.Theme{
	Name:     "named",
	Accent:   "#88aacc",
	BrightFG: "#ffffff",
	FG:       "#445566",
	Green:    "#88cc88",
	Yellow:   "#ddcc77",
	Red:      "#ee1122",
}

// newTerminalColorsModel returns a Model on the default theme, with no
// terminal colors recorded. The cleanup restores that state.
func newTerminalColorsModel(t *testing.T) Model {
	t.Helper()
	reset := func() {
		ui.SetTerminalForeground(nil)
		ui.SetTerminalBackground(nil)
		applyThemeAll(theme.Default())
	}
	reset()
	t.Cleanup(reset)
	m := newLayoutTestModel(100, 30)
	m.themes = []theme.Theme{namedTestTheme}
	m.SetTheme("default")
	return m
}

func updateAll(t *testing.T, m Model, msgs ...tea.Msg) Model {
	t.Helper()
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	return m
}

// An answer that arrives under a named theme reports the colors that the
// theme set, so the default theme must not use it later.
func TestTerminalColorsSetTheDefaultMutedColor(t *testing.T) {
	ansi8 := color.Color(lipgloss.ANSIColor(8))
	tests := []struct {
		name        string
		setup       func(*Model)
		want        color.Color
		wantDefault color.Color // after a switch to the default theme
	}{
		{name: "default theme blends the terminal colors", setup: func(*Model) {}, want: tokyoNightMuted, wantDefault: tokyoNightMuted},
		{name: "named theme drops the answers", setup: func(m *Model) { m.SetTheme("named") }, want: lipgloss.Color(namedTestTheme.FG), wantDefault: ansi8},
		{name: "headless mode drops the answers", setup: func(m *Model) { m.headless = true }, want: ansi8, wantDefault: ansi8},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTerminalColorsModel(t)
			tt.setup(&m)
			m = updateAll(t, m, tokyoNightFG, tokyoNightBG)
			if got := ui.ColorDim; got != tt.want {
				t.Fatalf("ui.ColorDim = %v, want %v", got, tt.want)
			}
			if got := dimStyle.GetForeground(); got != tt.want {
				t.Errorf("dimStyle foreground = %v, want %v", got, tt.want)
			}
			m.SetTheme("default")
			if got := ui.ColorDim; got != tt.wantDefault {
				t.Errorf("ui.ColorDim under the default theme = %v, want %v", got, tt.wantDefault)
			}
		})
	}
}

// A light background changes the accent of the default theme, also when the
// terminal reports no foreground color. A named theme keeps its colors.
func TestLightTerminalChangesTheDefaultAccent(t *testing.T) {
	white := tea.BackgroundColorMsg{Color: lipgloss.Color("#ffffff")}
	for _, tt := range []struct {
		name  string
		theme string
		msg   tea.BackgroundColorMsg
		want  bool
	}{
		{"light background", "default", white, true},
		{"dark background", "default", tokyoNightBG, false},
		{"named theme on a light background", "named", white, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newTerminalColorsModel(t)
			m.SetTheme(tt.theme)
			row, warning := playlistSelectedStyle.GetForeground(), feedbackWarningStyle.GetForeground()
			updateAll(t, m, tt.msg)
			if got := playlistSelectedStyle.GetForeground(); (got != row) != tt.want {
				t.Errorf("selected row color = %v, was %v, want a change = %v", got, row, tt.want)
			}
			if got := feedbackWarningStyle.GetForeground(); (got != warning) != tt.want {
				t.Errorf("warning color = %v, was %v, want a change = %v", got, warning, tt.want)
			}
		})
	}
}

func msgTypes(cmd tea.Cmd) []string {
	var types []string
	for _, msg := range runCmd(cmd) {
		types = append(types, fmt.Sprintf("%T", msg))
	}
	slices.Sort(types)
	return types
}

func TestAskTerminalColors(t *testing.T) {
	query := []string{"tea.backgroundColorMsg", "tea.foregroundColorMsg"}
	tests := []struct {
		name  string
		setup func(*Model)
		want  []string
	}{
		{name: "default theme", setup: func(*Model) {}, want: query},
		{name: "named theme", setup: func(m *Model) { m.SetTheme("named") }},
		{name: "headless mode", setup: func(m *Model) { m.headless = true }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTerminalColorsModel(t)
			tt.setup(&m)
			if got := msgTypes(m.askTerminalColors()); !slices.Equal(got, tt.want) {
				t.Errorf("askTerminalColors() sends %v, want %v", got, tt.want)
			}
			_, cmd := m.Update(terminalColorsDueMsg{})
			if got := msgTypes(cmd); !slices.Equal(got, tt.want) {
				t.Errorf("Update(terminalColorsDueMsg) sends %v, want %v", got, tt.want)
			}
			if got, want := m.View().ReportFocus, tt.want != nil; got != want {
				t.Errorf("View().ReportFocus = %t, want %t", got, want)
			}
			_, cmd = m.Update(tea.FocusMsg{})
			if got, want := cmd != nil, tt.want != nil; got != want {
				t.Errorf("Update(tea.FocusMsg) returns a command = %t, want %t", got, want)
			}
		})
	}
}

// A theme with a background sets the default colors of the terminal. When
// the default theme comes back, the Model reads the terminal colors again
// after the renderer has reset them.
func TestReturnToDefaultThemeReadsTerminalColorsAgain(t *testing.T) {
	m := newTerminalColorsModel(t)
	m.SetTheme("named")
	m.themePicker.visible = true
	m.themePicker.savedName = "default"
	esc, ok := keyPressFor("esc")
	if !ok {
		t.Fatal("no key press for esc")
	}
	fireTicksAtOnce(t)
	next, cmd := m.Update(esc)
	if got := next.(Model).ThemeName(); !theme.IsDefaultName(got) {
		t.Fatalf("theme after Esc = %q, want the default theme", got)
	}
	if got := msgTypes(cmd); !slices.Contains(got, "model.terminalColorsDueMsg") {
		t.Fatalf("Update sends %v, want terminalColorsDueMsg", got)
	}
}
