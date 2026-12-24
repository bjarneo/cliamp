package model

import (
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/internal/fuzzy"
	"github.com/bjarneo/cliamp/plugin"
)

type pluginScreen struct {
	plugin.Screen
	focus, action, cursor int
	query                 string
	visible               []int
}

func newPluginScreen(page plugin.Screen) *pluginScreen {
	s := &pluginScreen{Screen: page}
	for i := range s.Fields {
		s.Fields[i].Value = terminalText(s.Fields[i].Value)
	}
	s.filter()
	return s
}

func (s *pluginScreen) filter() {
	s.visible = s.visible[:0]
	s.cursor = 0
	q := fuzzy.Fold(s.query)
	for i, row := range s.Rows {
		if q == "" || strings.Contains(fuzzy.Fold(strings.Join(row, " ")), q) {
			s.visible = append(s.visible, i)
		}
	}
}
func (s *pluginScreen) input() *plugin.Input {
	if s.focus < len(s.Fields) {
		return &s.Fields[s.focus]
	}
	return nil
}

func (m *Model) closePluginScreen(submit bool) {
	s := m.pluginScreen
	m.pluginScreen = nil
	m.textInput = textEditor{}
	if s.Submit == nil {
		return
	}
	if !submit {
		s.Submit("", -1, nil)
		return
	}
	idx := -1
	if len(s.visible) > 0 {
		idx = s.visible[s.cursor]
	}
	values := make(map[string]string, len(s.Fields))
	for _, f := range s.Fields {
		values[f.Key] = f.Value
	}
	s.Submit(s.Actions[s.action], idx, values)
}
func (m *Model) pluginScreenKey(msg tea.KeyPressMsg) {
	s := m.pluginScreen
	focuses := len(s.Fields) + 1
	switch msg.String() {
	case "esc":
		m.closePluginScreen(false)
	case "tab", "shift+tab":
		d := 1
		if msg.String() == "shift+tab" {
			d = -1
		}
		s.focus = (s.focus + d + focuses) % focuses
	case "enter":
		if s.focus+1 < len(s.Fields) {
			s.focus++
		} else {
			m.closePluginScreen(true)
		}
	case "up":
		s.cursor = max(0, s.cursor-1)
	case "down":
		s.cursor = max(0, min(len(s.visible)-1, s.cursor+1))
	default:
		if f := s.input(); f != nil {
			if len(f.Value) < 8192 || msg.Text == "" {
				m.editText("plugin:"+f.Key, &f.Value, msg)
			}
			return
		}
		switch msg.String() {
		case "left":
			s.action = (s.action + len(s.Actions) - 1) % len(s.Actions)
		case "right":
			s.action = (s.action + 1) % len(s.Actions)
		default:
			if len(s.Rows) > 0 && m.editText("plugin:filter", &s.query, msg) {
				s.filter()
			}
		}
	}
}

func (m Model) renderPluginScreen() string {
	s := m.pluginScreen
	w := max(1, m.width-4)
	strong := lipgloss.NewStyle().Bold(true)
	var lines []string
	add := func(text string) { lines = append(lines, "  "+truncate(text, w)) }
	add(strong.Render(fieldText(s.Title)) + dimStyle.Render("  "+s.Owner))
	add("")
	if s.Text != "" {
		for line := range strings.SplitSeq(s.Text, "\n") {
			add(terminalText(line))
			if len(lines) >= m.height/3 {
				break
			}
		}
	}
	if s.Progress != nil {
		n := int(float64(w) * min(1, max(0, *s.Progress)))
		add(strings.Repeat("━", n) + dimStyle.Render(strings.Repeat("─", w-n)))
	}
	for i, f := range s.Fields {
		value := f.Value
		if f.Secret {
			value = strings.Repeat("*", utf8.RuneCountInString(value))
		}
		label := fieldText(f.Label) + ": "
		if i == s.focus {
			if f.Secret {
				value += "_"
			} else {
				value = m.textWithCursor("plugin:"+f.Key, value, max(1, w-lipgloss.Width(label)-2))
			}
			label = "▸ " + strong.Render(label)
		} else {
			label = "  " + label
		}
		add(label + bidi.Field(value))
	}
	if len(s.Rows) > 0 {
		add("Filter: " + fieldText(s.query))
		row := func(cols []string) string {
			n := min(len(cols), max(1, w/6))
			if n == 0 {
				return ""
			}
			cw := max(1, (w-2)/n-1)
			var b strings.Builder
			for _, c := range cols[:n] {
				cell := bidi.Field(truncate(terminalText(c), cw))
				b.WriteString(cell)
				b.WriteString(strings.Repeat(" ", max(1, cw-lipgloss.Width(cell)+1)))
			}
			return b.String()
		}
		if len(s.Columns) > 0 {
			add(dimStyle.Render("  " + row(s.Columns)))
		}
		n := max(1, m.height-len(lines)-3)
		start := max(0, s.cursor-n+1)
		if len(s.visible) == 0 {
			add("No matches")
		}
		for i := start; i < min(len(s.visible), start+n); i++ {
			text := row(s.Rows[s.visible[i]])
			if i == s.cursor {
				add(strong.Render("▸ " + text))
			} else {
				add("  " + text)
			}
		}
	}
	// The height is 0 until the terminal reports its size.
	if rows := max(1, m.height-3); len(lines) > rows {
		start := max(0, min(len(lines)-rows, s.focus-1))
		lines = lines[start : start+rows]
	}
	add("")
	buttons := make([]string, len(s.Actions))
	for i, action := range s.Actions {
		buttons[i] = terminalText(action)
		if i == s.action {
			buttons[i] = strong.Render("[" + buttons[i] + "]")
		}
	}
	add(strings.Join(buttons, "   "))
	add(dimStyle.Render("Tab focus   ←/→ action   Enter submit   Esc cancel"))
	return strings.Join(lines, "\n")
}
