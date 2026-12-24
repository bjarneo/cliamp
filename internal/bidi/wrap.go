package bidi

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/text/unicode/bidi"
)

// Wrap breaks each line of s with right-to-left text at width cells, before
// Frame changes its order. A terminal breaks a line after that, so the start of
// a title would land on the last row. A field that continues on the next row
// keeps its direction. Lines without right-to-left text stay as they are, and
// so does s when width is 0.
func Wrap(s string, width int) string {
	if width <= 0 || !HasRTL(s) {
		return s
	}
	var out strings.Builder
	for line := range strings.Lines(s) {
		if HasRTL(line) && ansi.StringWidth(line) > width {
			wrapLine(&out, line, width)
		} else {
			out.WriteString(line)
		}
	}
	return out.String()
}

func wrapLine(out *strings.Builder, line string, width int) {
	// place is a position where the line can break, with the cells before it on
	// its row and the start mark of the field that is open there.
	type place struct {
		pos, cells int
		field      string
	}
	start := 0
	var at, space place
	for at.pos < len(line) {
		rest := line[at.pos:]
		r, size := utf8.DecodeRuneInString(rest)
		switch {
		case r == boundaryRune:
			at.field = ""
			at.pos += size
			continue
		case IsMark(r):
			at.field = continuation(r, rest[size:])
			at.pos += size
			continue
		case r == ansi.ESC:
			at.pos += escapeLen(rest)
			continue
		}
		cluster, cells := ansi.FirstGraphemeCluster(rest, ansi.GraphemeWidth)
		if at.cells+cells <= width || at.cells == 0 {
			at.pos += len(cluster)
			at.cells += cells
			if cluster == " " {
				space = at
			}
			continue
		}
		// Break at a space, unless that leaves the row mostly empty.
		if cluster != " " && 2*space.cells >= width {
			at = space
		}
		out.WriteString(strings.TrimRight(line[start:at.pos], " "))
		if at.field != "" {
			out.WriteString(Boundary)
		}
		out.WriteString("\n" + at.field)
		start = len(line) - len(strings.TrimLeft(line[at.pos:], " "))
		at.pos, at.cells, space = start, 0, place{}
	}
	out.WriteString(line[start:])
}

// continuation returns the start mark for the rest of a field that starts with
// the mark r and the text after it.
func continuation(r rune, text string) string {
	switch r {
	case fieldStartLTRRune:
		return fieldStartLTR
	case fieldStartRTLRune:
		return fieldStartRTL
	}
	for _, r := range text {
		if IsMark(r) {
			break
		}
		switch classOf(r) {
		case bidi.R, bidi.AL:
			return fieldStartRTL
		case bidi.L:
			return fieldStartLTR
		}
	}
	return fieldStartLTR
}
