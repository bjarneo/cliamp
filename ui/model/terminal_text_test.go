package model

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/theme"
)

// A device name, the file name of a theme and a system error come from outside
// cliamp. Their escape codes and direction controls must not reach the screen.
func TestPickersFilterTerminalCodes(t *testing.T) {
	const hostile = "\x1b[31mred\x1b]0;title\x07\u202egnp\u2028end\r"
	const want = "redgnp end"
	for _, tt := range []struct {
		name string
		open func(*Model)
	}{
		{"device", func(m *Model) {
			m.devicePicker.visible = true
			m.devicePicker.devices = []player.AudioDevice{{Name: "sink", Description: hostile}}
		}},
		{"device without a description", func(m *Model) {
			m.devicePicker.visible = true
			m.devicePicker.devices = []player.AudioDevice{{Name: hostile}}
		}},
		{"theme", func(m *Model) {
			m.themePicker.visible = true
			m.themes = []theme.Theme{{Name: hostile}}
		}},
		{"file browser error", func(m *Model) {
			m.fileBrowser.visible = true
			m.fileBrowser.err = hostile
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newLayoutTestModel(100, 30)
			tt.open(&m)
			view := m.View().Content
			if !strings.Contains(ansi.Strip(view), want) {
				t.Fatalf("the view does not show %q:\n%s", want, ansi.Strip(view))
			}
			for _, code := range []string{"\x1b[31mred", "\x1b]0;title", "\u202e", "\u2028", "\r"} {
				if strings.Contains(view, code) {
					t.Errorf("the view holds %q", code)
				}
			}
		})
	}
}
