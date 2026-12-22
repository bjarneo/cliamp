package model

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/bjarneo/cliamp/plugin"
)

func TestPluginScreen(t *testing.T) {
	m := Model{width: 60, height: 14}
	var action string
	var values map[string]string
	var index int
	page := plugin.Screen{Owner: "test", Title: "Select", Columns: []string{"Artist", "Title"}, Rows: [][]string{{"Alpha", "A"}, {"Beta", "B"}}, Fields: []plugin.Input{{Key: "secret", Secret: true}}, Actions: []string{"Preview", "Play"}, Submit: func(a string, i int, v map[string]string) { action, index, values = a, i, v }}
	m.pluginScreen = newPluginScreen(page)
	m.handlePaste("private")
	if strings.Contains(m.renderPluginScreen(), "private") {
		t.Fatal("secret value visible")
	}
	for _, k := range []tea.KeyPressMsg{{Code: tea.KeyTab}, {Code: 'b', Text: "b"}, {Code: tea.KeyRight}, {Code: tea.KeyEnter}} {
		m.handleKey(k)
	}
	if action != "Play" || index != 1 || values["secret"] != "private" || m.pluginScreen != nil {
		t.Fatalf("selection %s %d", action, index)
	}
	m.pluginScreen = newPluginScreen(page)
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	if action != "" || index != -1 || values != nil {
		t.Fatal("cancel submitted form values")
	}
}

// A plugin can open a screen before the terminal reports its size, and some
// terminals report 0.
func TestPluginScreenWithoutTerminalSize(t *testing.T) {
	page := plugin.Screen{Owner: "test", Title: "Select", Text: "one\ntwo", Rows: [][]string{{"Alpha"}, {"Beta"}}, Fields: []plugin.Input{{Key: "name"}}, Actions: []string{"Play"}}
	for _, size := range [][2]int{{0, 0}, {80, 0}, {0, 24}, {80, 3}, {80, 24}} {
		m := newLayoutTestModel(size[0], size[1])
		m.pluginScreen = newPluginScreen(page)
		if got := m.renderPluginScreen(); size[0] > 0 && !strings.Contains(got, "Play") {
			t.Errorf("%dx%d shows no button:\n%s", size[0], size[1], got)
		}
		m.View()
	}
}
