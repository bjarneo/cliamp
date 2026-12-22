// Package termtext makes text from files and servers safe to print on a
// terminal.
package termtext

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// Clean removes the escape sequences and the control characters of value. A
// line break or a tab becomes a space. A title can hold codes that change the
// window title, clear the screen or write to the clipboard. It can also hold
// characters that reverse the direction of the text after them.
func Clean(value string) string {
	printableASCII := true
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c < 0x20 || c > 0x7e {
			printableASCII = false
			break
		}
	}
	if printableASCII {
		return value
	}
	value = ansi.Strip(value)
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t' || r == '\u2028' || r == '\u2029':
			return ' '
		case isUnsafe(r):
			return -1
		default:
			return r
		}
	}, value)
}

// isUnsafe reports a control character, or a character that changes the
// direction of the text after it.
func isUnsafe(r rune) bool {
	return unicode.IsControl(r) || r >= '\u202a' && r <= '\u202e' || r >= '\u2066' && r <= '\u2069'
}

// CleanLines is Clean for a text of more than one line. It keeps the line
// breaks.
func CleanLines(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = Clean(line)
	}
	return strings.Join(lines, "\n")
}
