package cmd

import (
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// fieldEditor manages cursor editing inside single-line setup form fields.
// Cursor is a byte offset kept on a valid UTF-8 rune boundary.
type fieldEditor struct {
	field  string
	cursor int
}

// begin aligns the cursor with field and value. Switching to a different field
// places the cursor at the end of its value.
func (e *fieldEditor) begin(field, value string) {
	if e.field != field {
		e.field = field
		e.cursor = len(value)
	}
	e.cursor = clampRuneBoundary(value, e.cursor)
}

// reset clears the active field tracking.
func (e *fieldEditor) reset() {
	e.field = ""
	e.cursor = 0
}

// applyKey processes a text-editing key for field and updates *value in place.
// handled is true when the editor consumed the key; changed is true when *value
// was modified.
func (e *fieldEditor) applyKey(field fieldSpec, value *string, prefilled map[string]string, msg tea.KeyPressMsg) (handled, changed bool) {
	e.begin(field.key, *value)

	switch msg.Code {
	case tea.KeyLeft:
		if e.cursor > 0 {
			_, size := utf8.DecodeLastRuneInString((*value)[:e.cursor])
			e.cursor -= size
		}
		return true, false
	case tea.KeyRight:
		if e.cursor < len(*value) {
			_, size := utf8.DecodeRuneInString((*value)[e.cursor:])
			e.cursor += size
		}
		return true, false
	case tea.KeyHome:
		e.cursor = 0
		return true, false
	case tea.KeyEnd:
		e.cursor = len(*value)
		return true, false
	case tea.KeyBackspace:
		if isUntouchedSecret(field, *value, prefilled) {
			*value = ""
			e.cursor = 0
			return true, true
		}
		if e.cursor > 0 {
			_, size := utf8.DecodeLastRuneInString((*value)[:e.cursor])
			start := e.cursor - size
			*value = (*value)[:start] + (*value)[e.cursor:]
			e.cursor = start
			return true, true
		}
		return true, false
	case tea.KeyDelete:
		if isUntouchedSecret(field, *value, prefilled) {
			*value = ""
			e.cursor = 0
			return true, true
		}
		if e.cursor < len(*value) {
			_, size := utf8.DecodeRuneInString((*value)[e.cursor:])
			*value = (*value)[:e.cursor] + (*value)[e.cursor+size:]
			return true, true
		}
		return true, false
	case tea.KeySpace:
		e.insert(field, value, prefilled, " ")
		return true, true
	}

	switch msg.String() {
	case "ctrl+a":
		e.cursor = 0
		return true, false
	case "ctrl+e":
		e.cursor = len(*value)
		return true, false
	case "ctrl+u":
		if *value == "" {
			return true, false
		}
		if isUntouchedSecret(field, *value, prefilled) || e.cursor == 0 {
			*value = ""
			e.cursor = 0
			return true, true
		}
		*value = (*value)[e.cursor:]
		e.cursor = 0
		return true, true
	case "ctrl+w":
		if isUntouchedSecret(field, *value, prefilled) {
			*value = ""
			e.cursor = 0
			return true, true
		}
		if e.cursor == 0 {
			return true, false
		}
		prefix := strings.TrimRight((*value)[:e.cursor], " \t")
		prefix = strings.TrimRightFunc(prefix, func(r rune) bool { return r != ' ' && r != '\t' })
		*value = prefix + (*value)[e.cursor:]
		e.cursor = len(prefix)
		return true, true
	}

	if len(msg.Text) > 0 && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0 {
		e.insert(field, value, prefilled, msg.Text)
		return true, true
	}
	return false, false
}

// insert inserts text at the cursor, replacing an untouched prefilled secret.
func (e *fieldEditor) insert(field fieldSpec, value *string, prefilled map[string]string, text string) {
	e.begin(field.key, *value)
	if isUntouchedSecret(field, *value, prefilled) {
		*value = text
		e.cursor = len(text)
		return
	}
	*value = (*value)[:e.cursor] + text + (*value)[e.cursor:]
	e.cursor += len(text)
}

// insertPaste sanitizes pasted text and inserts it at the cursor.
func (e *fieldEditor) insertPaste(field fieldSpec, value *string, prefilled map[string]string, content string) bool {
	clean := sanitizePaste(content)
	if clean == "" {
		return false
	}
	e.insert(field, value, prefilled, clean)
	return true
}

// renderInput formats an input value for display within maxW terminal cells.
// When focused, it renders a cursor caret and scrolls horizontally around the
// cursor so long URLs and tokens never wrap.
func (e *fieldEditor) renderInput(fieldKey, raw string, masked, focused bool, maxW int, s setupStyles) string {
	if maxW < 8 {
		maxW = 8
	}
	runes := []rune(raw)
	cursorRune := len(runes)
	if focused && e.field == fieldKey {
		b := clampRuneBoundary(raw, e.cursor)
		cursorRune = utf8.RuneCountInString(raw[:b])
	}
	if masked {
		for i := range runes {
			runes[i] = '•'
		}
	}

	if !focused {
		plain := string(runes)
		if plain == "" {
			return ""
		}
		return ansi.Truncate(plain, maxW, "…")
	}

	// Reserve 1 cell for the cursor glyph and up to 2 cells for horizontal
	// scroll markers when the value exceeds the visible window.
	caret := s.accent.Render("▎")
	viewW := maxW - 1
	if viewW < 4 {
		viewW = 4
	}

	totalW := runesWidth(runes)
	if totalW <= viewW {
		before := string(runes[:cursorRune])
		after := string(runes[cursorRune:])
		return s.text.Render(before) + caret + s.text.Render(after)
	}

	// Compute a horizontal slice around cursorRune that fits within viewW-2.
	innerW := max(2, viewW-2)
	start := cursorRune
	used := 0
	for start > 0 {
		w := runeCellWidth(runes[start-1])
		if used+w > innerW*2/3 {
			break
		}
		start--
		used += w
	}
	end := start
	used = 0
	for end < len(runes) {
		w := runeCellWidth(runes[end])
		if used+w > innerW {
			break
		}
		used += w
		end++
	}
	// Ensure the cursor stays inside [start, end].
	for cursorRune > end && end < len(runes) {
		end++
		for runesWidth(runes[start:end]) > innerW && start < cursorRune {
			start++
		}
	}

	var out strings.Builder
	if start > 0 {
		out.WriteString(s.dim.Render("‹"))
	}
	out.WriteString(s.text.Render(string(runes[start:cursorRune])))
	out.WriteString(caret)
	out.WriteString(s.text.Render(string(runes[cursorRune:end])))
	if end < len(runes) {
		out.WriteString(s.dim.Render("›"))
	}
	return out.String()
}

func isUntouchedSecret(field fieldSpec, cur string, prefilled map[string]string) bool {
	if !field.secret || cur == "" {
		return false
	}
	before, ok := prefilled[field.key]
	return ok && before != "" && cur == before
}

// typed appends text to cur, except in a secret field that still holds the
// value it was prefilled with: the first keystroke replaces the secret
// instead of appending to it.
func typed(field fieldSpec, cur, text string, prefilled map[string]string) string {
	if isUntouchedSecret(field, cur, prefilled) {
		return text
	}
	return cur + text
}

func clampRuneBoundary(s string, pos int) int {
	if pos < 0 {
		return 0
	}
	if pos > len(s) {
		return len(s)
	}
	for pos > 0 && pos < len(s) && !utf8.RuneStart(s[pos]) {
		pos--
	}
	return pos
}

func runeCellWidth(r rune) int {
	w := ansi.StringWidth(string(r))
	if w < 1 {
		return 1
	}
	return w
}

func runesWidth(rs []rune) int {
	return ansi.StringWidth(string(rs))
}

func sanitizePaste(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r':
			continue
		case r == '\t':
			b.WriteRune(' ')
		case r < 0x20:
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// removeLastRune trims the final UTF-8 rune from s.
func removeLastRune(s string) string {
	if len(s) > 0 {
		_, size := utf8.DecodeLastRuneInString(s)
		return s[:len(s)-size]
	}
	return s
}
