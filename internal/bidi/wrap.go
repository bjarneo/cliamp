package bidi

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Wrap breaks each line of s with right-to-left text at width cells, before
// Frame changes its order. A terminal breaks a line after that, so the start of
// a title would land on the last row. A field that breaks is converted here,
// because each of its rows needs the text of the others for its order. Lines
// without right-to-left text stay as they are, and so does s when width is 0.
func Wrap(s string, width int) string {
	if width <= 0 || !HasRTL(s) {
		return s
	}
	var out strings.Builder
	for line := range strings.Lines(s) {
		if HasRTL(line) && ansi.StringWidth(line) > width {
			writeRows(&out, line, breaks(line, width))
		} else {
			out.WriteString(line)
		}
	}
	return out.String()
}

// breaks returns the positions in line where a new row starts.
func breaks(line string, width int) []int {
	// place is a position where the line can break, with the cells before it on
	// its row.
	type place struct{ pos, cells int }
	var starts []int
	var at, space place
	for at.pos < len(line) {
		rest := line[at.pos:]
		r, size := utf8.DecodeRuneInString(rest)
		switch {
		case IsMark(r):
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
		start := len(line) - len(strings.TrimLeft(line[at.pos:], " "))
		starts = append(starts, start)
		at, space = place{pos: start}, place{}
	}
	return starts
}

// writeRows writes line with a new row at each position of starts.
func writeRows(out *strings.Builder, line string, starts []int) {
	pos := 0
	// plain writes the line up to end, which holds no part of a broken field.
	plain := func(end int) {
		for len(starts) > 0 && starts[0] <= end {
			out.WriteString(strings.TrimRight(line[pos:starts[0]], " ") + "\n")
			pos, starts = starts[0], starts[1:]
		}
		out.WriteString(line[pos:end])
		pos = end
	}
	for {
		mark := strings.Index(line[pos:], fieldStart)
		if mark < 0 {
			break
		}
		start := pos + mark + len(fieldStart)
		end := start
		if n := strings.IndexFunc(line[start:], func(r rune) bool { return IsMark(r) || r < ' ' || r == ansi.DEL }); n >= 0 {
			end += n
		} else {
			end = len(line)
		}
		plain(start - len(fieldStart))
		if len(starts) > 0 && starts[0] == start {
			out.WriteString("\n")
			starts = starts[1:]
		}
		var rows []string
		pos = start
		for len(starts) > 0 && starts[0] < end {
			rows = append(rows, line[pos:starts[0]])
			pos, starts = starts[0], starts[1:]
		}
		if rows == nil {
			out.WriteString(fieldStart + line[start:end])
		} else {
			out.WriteString(visualRows(append(rows, line[pos:end])))
		}
		pos = end
	}
	plain(len(line))
}

// visualRows returns the rows of one field in visual order. The levels come from
// the complete field and the order from each row, as UAX #9 tells in L1 and L2.
func visualRows(rows []string) string {
	var text []char
	bounds := make([][2]int, len(rows)) // each row in text, without its tail
	for i, row := range rows {
		body, tail := splitTail(row)
		start := len(text)
		text = append(text, parse(body, false)...)
		bounds[i] = [2]int{start, len(text)}
		text = append(text, parse(tail, false)...)
	}
	text, base := resolve(text)

	var out strings.Builder
	for i, row := range rows {
		body, tail := splitTail(row)
		visual, _ := render(slices.Clone(text[bounds[i][0]:bounds[i][1]]), base)
		pad := ansi.StringWidth(body) - ansi.StringWidth(visual)
		if pad < 0 {
			visual, pad = body, 0 // see convert
		}
		visual += strings.Repeat(" ", pad) + tail
		if i < len(rows)-1 {
			out.WriteString(Window(strings.TrimRight(visual, " ")) + "\n")
		} else {
			out.WriteString(Window(visual))
		}
	}
	return out.String()
}
