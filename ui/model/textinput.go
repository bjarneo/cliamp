package model

import (
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// textEditor shares a cursor between mutually exclusive inline text inputs.
// Switching fields starts at that field's end, while reopening a cleared field
// naturally clamps the cursor back to zero. A key that opens a field with a text
// in it clears the editor, so the cursor starts at the end each time.
type textEditor struct {
	field  string
	cursor int // byte offset at a UTF-8 rune boundary
}

func (e *textEditor) begin(field, value string) {
	if e.field != field {
		e.field = field
		e.cursor = len(value)
	}
	e.cursor = min(e.cursor, len(value))
	for e.cursor > 0 && e.cursor < len(value) && !utf8.RuneStart(value[e.cursor]) {
		e.cursor--
	}
}

// editText returns true only when the text changes. Cursor movement must not
// reset a selection, discard an error or cancel a search request.
func (m *Model) editText(field string, value *string, msg tea.KeyPressMsg) bool {
	original := *value
	m.textInput.begin(field, *value)
	editor := &m.textInput

	switch msg.String() {
	case "left":
		if editor.cursor > 0 {
			_, size := utf8.DecodeLastRuneInString((*value)[:editor.cursor])
			editor.cursor -= size
		}
	case "right":
		if editor.cursor < len(*value) {
			_, size := utf8.DecodeRuneInString((*value)[editor.cursor:])
			editor.cursor += size
		}
	case "home", "ctrl+a":
		editor.cursor = 0
	case "end", "ctrl+e":
		editor.cursor = len(*value)
	case "backspace":
		if editor.cursor > 0 {
			_, size := utf8.DecodeLastRuneInString((*value)[:editor.cursor])
			start := editor.cursor - size
			*value = (*value)[:start] + (*value)[editor.cursor:]
			editor.cursor = start
		}
	case "delete":
		if editor.cursor < len(*value) {
			_, size := utf8.DecodeRuneInString((*value)[editor.cursor:])
			*value = (*value)[:editor.cursor] + (*value)[editor.cursor+size:]
		}
	case "ctrl+w":
		start := strings.TrimRight((*value)[:editor.cursor], " \t")
		start = strings.TrimRightFunc(start, func(r rune) bool { return r != ' ' && r != '\t' })
		*value = start + (*value)[editor.cursor:]
		editor.cursor = len(start)
	case "ctrl+u":
		*value = (*value)[editor.cursor:]
		editor.cursor = 0
	default:
		if msg.Text == "" {
			return false
		}
		// physicalKey matched the key by its position; type what the
		// keyboard layout typed, so non-Latin text still works here.
		text := msg.Text
		if m.layoutText != "" {
			text = m.layoutText
		}
		*value = (*value)[:editor.cursor] + text + (*value)[editor.cursor:]
		editor.cursor += len(text)
	}
	return *value != original
}

func (m *Model) insertText(field string, value *string, text string) {
	m.textInput.begin(field, *value)
	*value = (*value)[:m.textInput.cursor] + text + (*value)[m.textInput.cursor:]
	m.textInput.cursor += len(text)
}

// textWithCursor keeps the insertion point visible, including inside a long
// pasted URL. Reserve space on both sides when the cursor is in the middle.
func (m Model) textWithCursor(field, value string, width int) string {
	m.textInput.begin(field, value)
	before, after := value[:m.textInput.cursor], value[m.textInput.cursor:]
	if width <= 0 {
		return before + "_" + after
	}
	room := width - 1
	right := ansi.StringWidth(after)
	if ansi.StringWidth(before)+right > room {
		keep := room - min(room/3, right)
		before = truncateLeft(before, keep)
		after = truncate(after, room-ansi.StringWidth(before))
	}
	return before + "_" + after
}

func truncateLeft(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if n := ansi.StringWidth(s); n > width {
		// A boundary inside a wide glyph must drop the whole glyph. Keeping
		// even one extra cell would push the cursor off the right edge.
		for n >= width && len(s) > 0 {
			cluster, cells := ansi.FirstGraphemeCluster(s, ansi.GraphemeWidth)
			s = s[len(cluster):]
			n -= cells
		}
		return "…" + s
	}
	return s
}
