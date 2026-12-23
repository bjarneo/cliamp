package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// Each option of a plugin takes 1 line, so the option under the cursor stays on
// the screen. The box has room for its title and its keys.
func TestPluginSelectFitsOnTheScreen(t *testing.T) {
	words, wide := strings.Repeat("some words ", 20), strings.Repeat("保存しました", 20)
	for _, size := range [][2]int{{120, 40}, {80, 24}, {40, 14}} {
		for _, tt := range []struct{ name, title, option, wantTitle, wantOption string }{
			{"short", "Choose the audio output", "Out", "Choose the audio output ", "Out "},
			{"long", words, words, "some words some words", "some words some"},
			{"wide characters", wide, wide, "保存しました保存しました", "保存しました保存"},
			{"line breaks and colors", "Pick\n1 of 60", "a\nb\x1b[31mc", "Pick 1 of 60 ", "a bc "},
		} {
			t.Run(fmt.Sprintf("%dx%d %s", size[0], size[1], tt.name), func(t *testing.T) {
				m := newLayoutTestModel(size[0], size[1])
				options := make([]string, 60)
				for i := range options {
					options[i] = fmt.Sprintf("%02d %s", i+1, tt.option)
				}
				sendMsg(&m, PluginSelectMsg{Title: tt.title, Options: options, Cursor: 50})
				view := ansi.Strip(m.View().Content)
				for _, text := range []string{"╭", "│ " + tt.wantTitle, "│ ▸ 50 " + tt.wantOption, "│   ↑/↓ move   enter select", "╰"} {
					if !strings.Contains(view, text) {
						t.Errorf("no %q on the screen:\n%s", text, view)
					}
				}
			})
		}
	}
}
