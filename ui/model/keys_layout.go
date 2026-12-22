package model

import (
	"runtime"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// keyboardEnhancements asks the terminal (Kitty keyboard protocol) to send
// every key as an escape code that carries its position on a US layout, which
// physicalKey needs to match commands from a non-Latin layout, and the text
// the key typed. Terminals without the protocol ignore the request and send
// keys as before. It asks for nothing more once layoutKeysOff is set.
func (m Model) keyboardEnhancements() tea.KeyboardEnhancements {
	if m.layoutKeysOff {
		return tea.KeyboardEnhancements{}
	}
	return tea.KeyboardEnhancements{
		ReportAlternateKeys:        true,
		ReportAllKeysAsEscapeCodes: true,
		ReportAssociatedText:       true,
	}
}

// handleKeyboardEnhancements turns the layout keys off when the terminal
// reports key positions, or sends every key as an escape code, but not the
// typed text. The key parser then guesses the text of a shifted key from its
// code (Shift+A on AZERTY would type q, and Shift+/ would type /), so keys are
// better left as the terminal sent them before.
func (m *Model) handleKeyboardEnhancements(msg tea.KeyboardEnhancementsMsg) {
	m.distinctKeys = msg.SupportsKeyDisambiguation()
	if (msg.SupportsAlternateKeys() || msg.SupportsAllKeysAsEscapeCodes()) && !msg.SupportsAssociatedText() {
		m.layoutKeysOff = true
	}
}

// ctrlIWorks reports whether the terminal sends Ctrl+I and Tab as different
// keys. The Windows console names each key without a report.
func (m *Model) ctrlIWorks() bool {
	return m.distinctKeys || runtime.GOOS == "windows"
}

// usShifted holds what the US layout types with Shift on its non-letter keys.
var usShifted = map[rune]rune{
	'`': '~', '1': '!', '2': '@', '3': '#', '4': '$', '5': '%', '6': '^',
	'7': '&', '8': '*', '9': '(', '0': ')', '-': '_', '=': '+',
	'[': '{', ']': '}', '\\': '|', ';': ':', '\'': '"', ',': '<', '.': '>', '/': '?',
}

// physicalKey lets the commands work from a keyboard layout whose keys do not
// type Latin text, such as Cyrillic, Greek, Arabic or Hebrew. When the terminal
// reports where the key sits on a US layout (BaseCode), a key that types such a
// character is matched by that position: й and ض are q, Shift+؟ is ?, and
// Ctrl+л is ctrl+k. layoutText is what the key typed, for text fields; it is
// empty when the key was not rewritten.
//
// Keys that type ASCII or a Latin letter keep their character, so Latin
// layouts like AZERTY, QWERTZ or Dvorak behave as before: a on AZERTY is still
// a, and so is Ctrl+a; é stays é.
func physicalKey(msg tea.KeyPressMsg) (key tea.KeyPressMsg, layoutText string) {
	base := msg.BaseCode
	if base == 0 || base >= utf8.RuneSelf || !unicode.IsPrint(base) || !unicode.IsPrint(msg.Code) {
		return msg, ""
	}
	if msg.Code < utf8.RuneSelf || unicode.Is(unicode.Latin, msg.Code) {
		// The layout's own character wins. Without the position, Keystroke
		// names the key by that character too, not by where it sits.
		msg.BaseCode = 0
		return msg, ""
	}

	layoutText = msg.Text
	msg.Code = base
	msg.ShiftedCode = 0
	shift := msg.Mod.Contains(tea.ModShift)
	text := base
	if shifted, ok := usShifted[base]; ok {
		if shift {
			msg.ShiftedCode = shifted
			text = shifted
		}
	} else {
		if shift {
			msg.ShiftedCode = unicode.ToUpper(base)
		}
		// CapsLock types capitals as it does on a US layout, and Shift
		// turns them back into small letters.
		if shift != msg.Mod.Contains(tea.ModCapsLock) {
			text = unicode.ToUpper(base)
		}
	}
	if msg.Text != "" {
		msg.Text = string(text)
	}
	return msg, layoutText
}

// dropControlText clears the text of a key that typed a control character.
// With the associated text flag on, a terminal may send Enter, Tab, Backspace
// or Esc with that character as its text ("\x1b[13;1;13u" for Enter), and
// String then returns "\r" rather than "enter", so no binding matches. A
// control character is never typed text, so the key is named by its code.
func dropControlText(msg tea.KeyPressMsg) tea.KeyPressMsg {
	for _, r := range msg.Text {
		if unicode.IsControl(r) {
			msg.Text = ""
			break
		}
	}
	return msg
}

// isModifierKey reports whether code is a modifier or lock key on its own.
// Terminals report those as key presses once every key is sent as an escape
// code, and none of them is a command.
func isModifierKey(code rune) bool {
	switch code {
	case tea.KeyCapsLock, tea.KeyScrollLock, tea.KeyNumLock,
		tea.KeyLeftShift, tea.KeyLeftAlt, tea.KeyLeftCtrl, tea.KeyLeftSuper, tea.KeyLeftHyper, tea.KeyLeftMeta,
		tea.KeyRightShift, tea.KeyRightAlt, tea.KeyRightCtrl, tea.KeyRightSuper, tea.KeyRightHyper, tea.KeyRightMeta,
		tea.KeyIsoLevel3Shift, tea.KeyIsoLevel5Shift:
		return true
	}
	return false
}

// textFreeKey repairs the key sequence that Alacritty on macOS sends for a
// named key when the terminal reports the associated text. Up arrives as
// "\x1b[1;1;63232A". The third parameter is the text, a private-use
// character from U+F700 to U+F8FF, and no event type is set. The input parser
// does not know this form and returns it as unknown, so the key does nothing.
// textFreeKey drops the third parameter and decodes the rest with the same
// parser. Any other message returns false.
func textFreeKey(msg tea.Msg) (tea.KeyPressMsg, bool) {
	csi, ok := msg.(uv.UnknownCsiEvent)
	if !ok {
		return tea.KeyPressMsg{}, false
	}
	s := string(csi)
	if len(s) < 3 || s[len(s)-1] == 'u' {
		return tea.KeyPressMsg{}, false
	}
	params := strings.Split(s[2:len(s)-1], ";")
	if len(params) != 3 {
		return tea.KeyPressMsg{}, false
	}
	text, err := strconv.ParseUint(params[2], 10, 32)
	if err != nil || text < 0xF700 || text > 0xF8FF {
		return tea.KeyPressMsg{}, false
	}
	seq := "\x1b[" + params[0] + ";" + params[1] + s[len(s)-1:]
	var d uv.EventDecoder
	n, ev := d.Decode([]byte(seq))
	key, ok := ev.(uv.KeyPressEvent)
	if !ok || n != len(seq) {
		return tea.KeyPressMsg{}, false
	}
	return tea.KeyPressMsg(key), true
}
