package termtext

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// JSON returns v as JSON in 1 line, or on more lines with indent for each
// level. encoding/json leaves the characters of isUnsafe above U+001F as they
// are, and a terminal acts on them. JSON escapes them, so the value stays the
// same.
func JSON(v any, indent string) (string, error) {
	marshal := json.Marshal
	if indent != "" {
		marshal = func(v any) ([]byte, error) { return json.MarshalIndent(v, "", indent) }
	}
	data, err := marshal(v)
	if err != nil {
		return "", err
	}
	text := string(data)
	if strings.IndexFunc(text, isEscaped) < 0 {
		return text, nil
	}
	var b strings.Builder
	for _, r := range text {
		if isEscaped(r) {
			fmt.Fprintf(&b, `\u%04x`, r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String(), nil
}

// isEscaped reports an unsafe character that encoding/json puts in its output.
// The line breaks of an indented text are not part of a value.
func isEscaped(r rune) bool { return r != '\n' && isUnsafe(r) }

// PrintJSON writes v to w as indented JSON.
func PrintJSON(w io.Writer, v any) error {
	text, err := JSON(v, "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, text)
	return err
}
