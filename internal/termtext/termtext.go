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
// window title, clear the screen or write to the clipboard.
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
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		default:
			return r
		}
	}, value)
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
