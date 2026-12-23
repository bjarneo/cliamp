package model

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestTextEditorEditsAtRuneBoundaries(t *testing.T) {
	m := Model{}
	value := "a界b"

	m.editText("query", &value, tea.KeyPressMsg{Code: tea.KeyLeft})
	m.editText("query", &value, tea.KeyPressMsg{Code: tea.KeyLeft})
	m.editText("query", &value, tea.KeyPressMsg{Text: "!"})
	if value != "a!界b" {
		t.Fatalf("value after insertion = %q, want %q", value, "a!界b")
	}

	m.editText("query", &value, tea.KeyPressMsg{Code: tea.KeyDelete})
	if value != "a!b" {
		t.Fatalf("value after delete = %q, want %q", value, "a!b")
	}
	m.editText("query", &value, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if value != "ab" {
		t.Fatalf("value after backspace = %q, want %q", value, "ab")
	}
}

func TestTextEditorWordAndLineDeletion(t *testing.T) {
	m := Model{}
	value := "one two three"

	m.editText("query", &value, tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	if value != "one two " {
		t.Fatalf("value after Ctrl+W = %q, want %q", value, "one two ")
	}
	m.editText("query", &value, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if value != "" {
		t.Fatalf("value after Ctrl+U = %q, want empty", value)
	}
}

// A name field that opens with a text has its cursor at the end of the text,
// also when the user moved the cursor in that field before.
func TestNameFieldsOpenAtTheEnd(t *testing.T) {
	for _, tt := range []struct {
		name  string
		start []string
		open  string // the key that opens the field
		value func(*Model) string
		want  string
	}{
		{"rename", []string{"esc"}, "r", func(m *Model) string { return m.plManager.renameName }, "Mixz"},
		{"new playlist", []string{"esc", "/", "J", "a", "z", "enter"}, "enter", func(m *Model) string { return m.plManager.newName }, "Jazz"},
		{"playlist picker", []string{"esc", "w", "/", "J", "a", "z", "enter"}, "enter", func(m *Model) string { return m.plPicker.newName }, "Jazz"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, _ := managerTracksModel(t, "Mix")
			press(t, m, tt.start...)
			press(t, m, tt.open, "home", "esc", tt.open, "z")
			if got := tt.value(m); got != tt.want {
				t.Fatalf("name = %q, want %q", got, tt.want)
			}
		})
	}
}
