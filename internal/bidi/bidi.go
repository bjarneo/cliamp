// Package bidi puts right-to-left text in the order of the screen, and joins
// Arabic letters, for a terminal that does neither. cliamp keeps all text in
// logical order and converts only the finished frame.
package bidi

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/text/unicode/bidi"
	"golang.org/x/text/unicode/norm"
)

// The marks that the composition code puts in a frame for Frame. Each is zero
// cells wide. termtext.Clean removes all of them from untrusted text, and Frame
// and Strip remove them from the frame, so no mark reaches the terminal.
const (
	// Boundary ends a field or the text before it. The text after it resolves
	// on its own.
	Boundary = "\u2069" // POP DIRECTIONAL ISOLATE

	fieldStart = "\u2068" // FIRST STRONG ISOLATE

	windowStart = "\u202D" // LEFT-TO-RIGHT OVERRIDE
	windowEnd   = "\u202C" // POP DIRECTIONAL FORMATTING
)

const (
	boundaryRune    = '\u2069'
	fieldStartRune  = '\u2068'
	windowStartRune = '\u202D'
	windowEndRune   = '\u202C'
)

const (
	underlineOn  = "\x1b[4m"
	underlineOff = "\x1b[24m"
)

// char is one character with the data that the algorithm needs.
type char struct {
	r         rune
	class     bidi.Class
	level     uint8
	underline bool
}

// HasRTL reports whether s has text that can need another order: a letter of a
// right-to-left script or an Arabic-Indic digit. A mark alone does not count:
// Kitty image placeholders carry Hebrew and Arabic marks.
func HasRTL(s string) bool {
	rtl, _ := scan(s)
	return rtl
}

// scan reads s up to the first character that HasRTL looks for. mark is the
// position of the first mark before it, or -1. Frame calls scan for each frame,
// so it reads bytes and decodes only the characters that can be right-to-left.
func scan(s string) (rtl bool, mark int) {
	mark = -1
	for i := 0; i < len(s); {
		b := s[i]
		// The first right-to-left letter is U+05BE, so its first byte is 0xD6.
		// The 3-byte ranges start with 0xE0 or 0xEF, the 4-byte ones with 0xF0.
		if b < 0xD6 || b > 0xE0 && b < 0xEF {
			if b == markByte && mark < 0 && isMarkAt(s, i) {
				mark = i
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if isRTL(r) {
			return true, mark
		}
		i += size
	}
	return false, mark
}

func isRTL(r rune) bool {
	switch {
	case r >= 0x0590 && r <= 0x08FF, r >= 0xFB1D && r <= 0xFDFF, r >= 0xFE70 && r <= 0xFEFE,
		r >= 0x10800 && r <= 0x10FFF, r >= 0x1E800 && r <= 0x1EFFF:
	default:
		return false
	}
	c := classOf(r)
	return (c == bidi.R || c == bidi.AL || c == bidi.AN) && !isDirectionMark(r)
}

func classOf(r rune) bidi.Class {
	p, _ := bidi.LookupRune(r)
	return p.Class()
}

// isDirectionMark reports LRM, RLM and ALM.
func isDirectionMark(r rune) bool { return r == '\u200E' || r == '\u200F' || r == '\u061C' }

// Field marks s, a value in a row of other values, as text with a direction of
// its own. The row number, the duration or the label beside it then stays in
// its column, and s resolves as one text, also when it holds two spaces or
// another character that separates the parts of an unmarked row. It returns s
// when HasRTL is false.
func Field(s string) string {
	if !HasRTL(s) {
		return s
	}
	return fieldStart + s + Boundary
}

// Truncate is ansi.Truncate for a text with fields. The cut removes the end mark
// of a field, so Truncate puts it back.
func Truncate(s string, width int, tail string) string {
	s = ansi.Truncate(s, width, tail)
	if start := strings.LastIndex(s, fieldStart); start >= 0 && !strings.Contains(s[start:], Boundary) {
		s += Boundary
	}
	return s
}

// Sprintf is fmt.Sprintf for a message that holds names. Each string or error
// among args is a field, without the marks it had.
func Sprintf(format string, args ...any) string {
	marked := make([]any, len(args))
	for i, arg := range args {
		switch v := arg.(type) {
		case string:
			marked[i] = fieldArg(v)
		case error:
			marked[i] = fieldArg(v.Error())
		default:
			marked[i] = arg
		}
	}
	return fmt.Sprintf(format, marked...)
}

// fieldArg formats as its text does, as a field.
type fieldArg string

func (a fieldArg) Format(st fmt.State, verb rune) {
	_, _ = io.WriteString(st, Field(Strip(fmt.Sprintf(fmt.FormatString(st, verb), string(a)))))
}

// Window marks s as text that is already in visual order, so Frame keeps it.
func Window(s string) string { return windowStart + s + windowEnd }

// IsMark reports a mark of Field or Window, or one of the other two isolates,
// which Frame removes too.
func IsMark(r rune) bool {
	return r >= '\u2066' && r <= boundaryRune || r == windowStartRune || r == windowEndRune
}

// Each mark is markLen bytes and starts with markByte.
const (
	markByte = 0xE2
	markLen  = 3
)

// isMarkAt is IsMark for the character at position i of s.
func isMarkAt(s string, i int) bool {
	if len(s)-i < markLen || s[i] != markByte {
		return false
	}
	switch s[i+1] {
	case 0x80: // U+202C, U+202D
		return s[i+2] == 0xAC || s[i+2] == 0xAD
	case 0x81: // U+2066 to U+2069
		return s[i+2] >= 0xA6 && s[i+2] <= 0xA9
	}
	return false
}

// Strip removes the marks of Field and Window. It converts a frame for a
// terminal that reorders text itself.
func Strip(s string) string {
	for i := range len(s) {
		if s[i] == markByte && isMarkAt(s, i) {
			return stripFrom(s, i)
		}
	}
	return s
}

// stripFrom is Strip for s with its first mark at position mark.
func stripFrom(s string, mark int) string {
	var out strings.Builder
	out.Grow(len(s) - markLen)
	start := 0
	for i := mark; i < len(s); {
		if s[i] != markByte || !isMarkAt(s, i) {
			i++
			continue
		}
		out.WriteString(s[start:i])
		i += markLen
		start = i
	}
	out.WriteString(s[start:])
	return out.String()
}

// seal keeps the text after a removed mark apart from the text before it. An Arabic number sign
// there would take the next character into its cluster, and the row
// would lose that cell. A space of its own does not change the width.
func (f *framer) seal() {
	if r, _ := utf8.DecodeLastRuneInString(f.out.String()); isPrepend(r) {
		f.out.WriteByte(' ')
	}
}

// isPrepend reports a character that forms a cluster with the one after it, such
// as U+0600 ARABIC NUMBER SIGN.
func isPrepend(r rune) bool {
	if r < 0x0600 {
		return false
	}
	s := string(r) + "x"
	cluster, _ := ansi.FirstGraphemeCluster(s, ansi.GraphemeWidth)
	return cluster == s
}

// Visual returns s in visual order with its Arabic letters joined. rtl reports
// that the first strong letter gives s a right-to-left direction. The result is
// narrower than s when a lam and an alef become one letter.
func Visual(s string) (visual string, rtl bool) {
	if !HasRTL(s) {
		return s, false
	}
	text := strings.TrimRightFunc(s, isPrepend) // see splitTail
	visual, rtl = render(resolve(parse(text, false)))
	return visual + s[len(text):], rtl
}

// splitTail cuts the spaces and the number signs at the end of s, which stay
// there. Such a sign has no number, and it takes the next character of the row
// into its cluster, so it must not move away from it.
func splitTail(s string) (text, tail string) {
	text = strings.TrimRight(s, " ")
	for {
		r, size := utf8.DecodeLastRuneInString(text)
		if !isPrepend(r) {
			break
		}
		text = strings.TrimRight(text[:len(text)-size], " ")
	}
	return text, s[len(text):]
}

// Frame converts a rendered frame to visual order. Call it once, on the
// complete frame: it does not recognize text that it converted before.
//
// It converts each segment on its own, so a column, a border and a style stay
// in place. A field is one segment. Other text ends a segment at two spaces, at
// " · " and at a box, block or private-use glyph. A line end and an escape
// sequence other than underline on or off end each segment. Each line keeps its
// width.
func Frame(s string) string {
	rtl, mark := scan(s)
	switch {
	case !rtl && mark < 0:
		return s
	case !rtl:
		return stripFrom(s, mark)
	}
	f := framer{src: s}
	f.out.Grow(len(s) + len(s)/8)
	for f.pos < len(s) {
		f.next()
	}
	f.flush(f.pos)
	return f.out.String()
}

// Display returns a rendered frame for the terminal: Frame when on, the result
// of Enabled, is true, and Strip when the terminal orders text itself.
func Display(s string, on bool) string {
	if on {
		return Frame(s)
	}
	return Strip(s)
}

type framer struct {
	src   string
	out   strings.Builder
	pos   int
	start int // first byte of the open segment

	underline      bool // state at pos
	startUnderline bool // state at start
}

// flush converts the open segment, which ends at end.
func (f *framer) flush(end int) {
	if end > f.start {
		segment := f.src[f.start:end]
		if HasRTL(segment) {
			segment = convert(segment, f.startUnderline, false)
		}
		f.out.WriteString(segment)
	}
	f.start, f.startUnderline = end, f.underline
}

// field converts a field, which starts with a mark of size bytes, as one
// segment. It stops at the end mark, which next removes.
func (f *framer) field(size int) {
	f.mark(size)
	closed := false
scan:
	for f.pos < len(f.src) {
		rest := f.src[f.pos:]
		r, size := utf8.DecodeRuneInString(rest)
		switch {
		case strings.HasPrefix(rest, underlineOn):
			f.underline, size = true, len(underlineOn)
		case strings.HasPrefix(rest, underlineOff):
			f.underline, size = false, len(underlineOff)
		case IsMark(r):
			closed = r == boundaryRune
			break scan
		case r < ' ' || r == ansi.DEL:
			break scan
		}
		f.pos += size
	}
	segment := f.src[f.start:f.pos]
	if !closed {
		// A cut took the end mark. The padding after the ellipsis is not a
		// part of the field, nor is the text after that.
		if i := strings.Index(segment, "…  "); i >= 0 {
			segment = segment[:i+len("…")]
			f.pos = f.start + len(segment)
			f.underline = underlineEnd(segment, f.startUnderline)
		}
	}
	if HasRTL(segment) {
		segment = convert(segment, f.startUnderline, true)
	}
	f.out.WriteString(segment)
	f.start, f.startUnderline = f.pos, f.underline
}

// mark ends the segment and removes a mark of size bytes.
func (f *framer) mark(size int) {
	f.flush(f.pos)
	f.seal()
	f.pos += size
	f.start = f.pos
}

// keep ends the segment and copies the next n bytes unchanged.
func (f *framer) keep(n int) {
	f.flush(f.pos)
	f.out.WriteString(f.src[f.pos : f.pos+n])
	f.pos += n
	f.start = f.pos
}

// underlineAfter returns the underline state after the escape sequence seq.
func underlineAfter(seq string, underline bool) bool {
	params, ok := strings.CutPrefix(seq, "\x1b[")
	if !ok || !strings.HasSuffix(params, "m") {
		return underline
	}
	params = strings.TrimSuffix(params, "m")
	skip := 0
	color := false
	for param := range strings.SplitSeq(params, ";") {
		switch {
		case color: // the arguments of a color can look like other codes
			color = false
			skip = map[string]int{"2": 3, "5": 1}[param]
		case skip > 0:
			skip--
		case param == "38" || param == "48" || param == "58":
			color = true
		case param == "4":
			underline = true
		case param == "" || param == "0" || param == "24":
			underline = false
		}
	}
	return underline
}

func (f *framer) next() {
	rest := f.src[f.pos:]
	switch b := rest[0]; {
	case b == ' ':
		n := len(rest) - len(strings.TrimLeft(rest, " "))
		switch {
		case n > 1:
			f.keep(n)
		case strings.HasPrefix(rest, " · "):
			f.keep(len(" · "))
		default:
			f.pos++
		}
	case b == ansi.ESC:
		n := escapeLen(rest)
		switch rest[:n] {
		case underlineOn:
			f.underline = true
			f.pos += n
		case underlineOff:
			f.underline = false
			f.pos += n
		default:
			f.underline = underlineAfter(rest[:n], f.underline)
			f.keep(n)
		}
	case b < ' ' || b == ansi.DEL:
		f.keep(1)
	case b < utf8.RuneSelf:
		f.pos++
	default:
		r, size := utf8.DecodeRuneInString(rest)
		switch {
		case r == windowStartRune:
			f.window(size)
		case r == fieldStartRune:
			f.field(size)
		case IsMark(r):
			f.mark(size)
		case isFrameGlyph(r):
			f.keep(size)
		default:
			f.pos += size
		}
	}
}

// window copies text that is in visual order. A cut can take its end mark, so
// it also ends at a line end and at an escape sequence.
func (f *framer) window(mark int) {
	f.mark(mark)
	rest := f.src[f.pos:]
	n := strings.IndexAny(rest, windowEnd+"\n\x1b")
	if n < 0 {
		n = len(rest)
	}
	f.out.WriteString(Strip(rest[:n]))
	f.pos += n
	f.start = f.pos
}

// isFrameGlyph reports a character that draws a part of the frame: a box line,
// a block, a Braille dot, or a private-use glyph such as an image placeholder.
func isFrameGlyph(r rune) bool {
	return r >= 0x2500 && r <= 0x259F || r >= 0x2800 && r <= 0x28FF ||
		r >= 0xE000 && r <= 0xF8FF || r >= 0x1FB00 && r <= 0x1FBFF || r >= 0xF0000
}

// escapeLen returns the length of the escape sequence that starts s.
func escapeLen(s string) int {
	if len(s) < 2 {
		return len(s)
	}
	switch s[1] {
	case '[':
		for i := 2; i < len(s); i++ {
			if s[i] >= 0x40 && s[i] <= 0x7E {
				return i + 1
			}
			if s[i] < 0x20 || s[i] > 0x3F {
				return i
			}
		}
		return len(s)
	case ']', 'P', 'X', '^', '_': // strings that end at ST, and OSC also at BEL
		for i := 2; i < len(s); i++ {
			if s[i] == ansi.BEL && s[1] == ']' {
				return i + 1
			}
			if s[i] == ansi.ESC {
				if i+1 < len(s) && s[i+1] == '\\' {
					return i + 2
				}
				return i
			}
		}
		return len(s)
	}
	i := 1
	for i < len(s) && s[i] >= 0x20 && s[i] <= 0x2F {
		i++
	}
	if i < len(s) && s[i] >= 0x30 && s[i] <= 0x7E {
		i++
	}
	return i
}

// convert returns one segment in visual order and at its old width. The spaces
// at its ends separate it from its neighbors, so they stay. So does a symbol
// that starts it, such as a cursor, unless the segment is a marked field: there
// the symbol is a part of the text.
func convert(segment string, underline, field bool) string {
	body := strings.TrimLeft(segment, " ")
	lead := segment[:len(segment)-len(body)]
	if !field {
		n := symbolsLen(body)
		lead, body = segment[:len(lead)+n], body[n:]
	}
	text, tail := splitTail(body)

	visual, _ := render(resolve(parse(text, underline)))
	visual = restyle(visual, text, underline)
	pad := ansi.StringWidth(segment) - ansi.StringWidth(lead+visual+tail)
	if pad < 0 {
		// Text that joins into other clusters after reordering. Its width
		// matters more than its order.
		return segment
	}
	return lead + visual + strings.Repeat(" ", pad) + tail
}

// restyle makes visual, which starts and ends without underline, start and end
// in the states that text has.
func restyle(visual, text string, underline bool) string {
	if !underline && strings.IndexByte(text, ansi.ESC) < 0 {
		return visual
	}
	end := underlineEnd(text, underline)
	if underline {
		if rest, ok := strings.CutPrefix(visual, underlineOn); ok {
			visual = rest
		} else {
			visual = underlineOff + visual
		}
	}
	rest, off := strings.CutSuffix(visual, underlineOff)
	switch {
	case end && off:
		return rest
	case end:
		return visual + underlineOn
	case strings.Contains(visual, underlineOff):
		return visual
	}
	return visual + underlineOff
}

// underlineEnd returns the underline state after text.
func underlineEnd(text string, underline bool) bool {
	if on, off := strings.LastIndex(text, underlineOn), strings.LastIndex(text, underlineOff); on != off {
		return on > off
	}
	return underline
}

// symbolsLen returns the length of the UI symbols that start s, each with a
// space after it.
func symbolsLen(s string) int {
	n := 0
	for {
		r, size := utf8.DecodeRuneInString(s[n:])
		if r < 0x2190 || r > 0x2BFF || !unicode.IsSymbol(r) {
			return n
		}
		end := n + size
		for _, selector := range []string{"\uFE0E", "\uFE0F"} {
			if strings.HasPrefix(s[end:], selector) {
				end += len(selector)
			}
		}
		if !strings.HasPrefix(s[end:], " ") {
			return n
		}
		n = end + 1
	}
}

// parse returns the characters of s, composed where Unicode has one code for a
// letter and its marks. It reads underline on and off, and removes them.
func parse(s string, underline bool) []char {
	var text strings.Builder
	var underlined []bool // for each byte of text
	styled := strings.IndexByte(s, ansi.ESC) >= 0
	if styled {
		for len(s) > 0 {
			switch {
			case strings.HasPrefix(s, underlineOn):
				underline, s = true, s[len(underlineOn):]
			case strings.HasPrefix(s, underlineOff):
				underline, s = false, s[len(underlineOff):]
			default:
				text.WriteByte(s[0])
				underlined = append(underlined, underline)
				s = s[1:]
			}
		}
		s = text.String()
	}
	out := make([]char, 0, len(s)/2+1)
	for pos := 0; pos < len(s); {
		n := norm.NFC.NextBoundaryInString(s[pos:], true)
		if n <= 0 {
			n = len(s) - pos
		}
		on := underline
		if styled {
			on = slices.Contains(underlined[pos:pos+n], true)
		}
		for _, r := range norm.NFC.String(s[pos : pos+n]) {
			if !IsMark(r) {
				out = append(out, char{r: r, class: classOf(r), underline: on})
			}
		}
		pos += n
	}
	return out
}

// render joins the letters of text, which has its levels, and returns it in
// visual order. Underlined clusters get their own underline on and off.
func render(text []char, base uint8) (string, bool) {
	text = dropControls(shape(text))
	var logical strings.Builder
	for _, c := range text {
		logical.WriteRune(c.r)
	}

	type cluster struct {
		text      string
		level     uint8
		underline bool
	}
	clusters := make([]cluster, 0, len(text))
	highest, lowestOdd := uint8(0), uint8(255)
	for s, i := logical.String(), 0; len(s) > 0; {
		g, _ := ansi.FirstGraphemeCluster(s, ansi.GraphemeWidth)
		if g == "" {
			g = s
		}
		c := cluster{text: g, level: text[i].level}
		for range g {
			c.underline = c.underline || text[i].underline
			i++
		}
		if c.level%2 == 1 {
			lowestOdd = min(lowestOdd, c.level)
			r, size := utf8.DecodeRuneInString(g)
			if m, ok := mirrored[r]; ok {
				c.text = string(m) + g[size:]
			}
		}
		highest = max(highest, c.level)
		clusters = append(clusters, c)
		s = s[len(g):]
	}

	// L2: reverse each run of a level or higher, from the highest level down
	// to the lowest odd one.
	for level := highest; level >= lowestOdd; level-- {
		for i := 0; i < len(clusters); i++ {
			if clusters[i].level < level {
				continue
			}
			end := i + 1
			for end < len(clusters) && clusters[end].level >= level {
				end++
			}
			slices.Reverse(clusters[i:end])
			i = end
		}
	}

	var out strings.Builder
	out.Grow(logical.Len())
	underline := false
	for _, c := range clusters {
		if c.underline != underline {
			underline = c.underline
			if underline {
				out.WriteString(underlineOn)
			} else {
				out.WriteString(underlineOff)
			}
		}
		out.WriteString(c.text)
	}
	if underline {
		out.WriteString(underlineOff)
	}
	return out.String(), base == 1
}

// dropControls removes the invisible controls whose work is done. A joiner
// stays where no right-to-left letter is beside it, because an emoji can need
// it.
func dropControls(text []char) []char {
	drop := make([]bool, len(text))
	beside := false // the last character that is not invisible is such a letter
	visit := func(i int) {
		c := text[i]
		switch {
		case isDirectionMark(c.r):
			drop[i] = true
		case c.r == zwj || c.r == zwnj:
			drop[i] = drop[i] || beside
		case c.class != bidi.BN && c.class != bidi.NSM:
			beside = c.class == bidi.R || c.class == bidi.AL
		}
	}
	for i := range text {
		visit(i)
	}
	beside = false
	for i := len(text) - 1; i >= 0; i-- {
		visit(i)
	}
	kept := text[:0]
	for i, c := range text {
		if !drop[i] {
			kept = append(kept, c)
		}
	}
	return kept
}

// resolve gives each character of text its embedding level by the Unicode
// Bidirectional Algorithm, UAX #9. text is one paragraph without explicit
// embeddings, so it is one isolating run sequence. It returns the base level,
// which is 0 or 1.
func resolve(text []char) ([]char, uint8) {
	base := uint8(0)
	// P2, P3: the first strong character sets the base direction.
	for _, c := range text {
		if c.class == bidi.L {
			break
		}
		if c.class == bidi.R || c.class == bidi.AL {
			base = 1
			break
		}
	}
	embedding := bidi.L
	if base == 1 {
		embedding = bidi.R
	}

	// X9: the rules do not see the invisible controls.
	seq := make([]int, 0, len(text))
	for i, c := range text {
		if c.class != bidi.BN {
			seq = append(seq, i)
		}
	}
	class := make([]bidi.Class, len(seq))
	for i, at := range seq {
		class[i] = text[at].class
	}
	resolveWeak(class, embedding)
	resolveBrackets(text, seq, class, embedding)
	resolveNeutral(class, embedding)

	// I1, I2.
	for i, at := range seq {
		level := base
		switch class[i] {
		case bidi.R:
			level = 1
		case bidi.L:
			level = base * 2
		case bidi.EN, bidi.AN:
			level = 2
		}
		text[at].level = level
	}
	// L1: the white space at the end goes back to the base level.
	for i := len(text) - 1; i >= 0; i-- {
		if c := text[i].class; c != bidi.WS && c != bidi.BN && c != bidi.S && c != bidi.B {
			break
		}
		text[i].level = base
	}
	// A control takes the level of the character before it.
	for i := range text {
		if text[i].class == bidi.BN {
			text[i].level = base
			if i > 0 {
				text[i].level = text[i-1].level
			}
		}
	}
	return text, base
}

// resolveWeak applies the rules W1 to W7.
func resolveWeak(class []bidi.Class, embedding bidi.Class) {
	// W1: a mark takes the class of the character before it.
	prev := embedding
	for i, c := range class {
		if c == bidi.NSM {
			class[i] = prev
		}
		prev = class[i]
	}
	// W2, W3: a European digit after an Arabic letter is an Arabic digit.
	strong := embedding
	for i, c := range class {
		switch c {
		case bidi.L, bidi.R, bidi.AL:
			strong = c
		case bidi.EN:
			if strong == bidi.AL {
				class[i] = bidi.AN
			}
		}
	}
	for i, c := range class {
		if c == bidi.AL {
			class[i] = bidi.R
		}
	}
	// W4: one separator between two numbers of a type joins them.
	for i := 1; i < len(class)-1; i++ {
		before, after := class[i-1], class[i+1]
		if before == after && (class[i] == bidi.ES && before == bidi.EN ||
			class[i] == bidi.CS && (before == bidi.EN || before == bidi.AN)) {
			class[i] = before
		}
	}
	// W5, W6: terminators next to a European number join it. The other
	// separators and terminators are neutral.
	for i := 0; i < len(class); i++ {
		switch class[i] {
		case bidi.ES, bidi.CS:
			class[i] = bidi.ON
		case bidi.ET:
			end := i + 1
			for end < len(class) && class[end] == bidi.ET {
				end++
			}
			to := bidi.ON
			if i > 0 && class[i-1] == bidi.EN || end < len(class) && class[end] == bidi.EN {
				to = bidi.EN
			}
			for ; i < end; i++ {
				class[i] = to
			}
			i--
		}
	}
	// W7: a European number after a Latin letter is Latin text.
	strong = embedding
	for i, c := range class {
		switch c {
		case bidi.L, bidi.R:
			strong = c
		case bidi.EN:
			if strong == bidi.L {
				class[i] = bidi.L
			}
		}
	}
}

// strongOf returns the direction that a class has for the neutral rules, where
// a number counts as right-to-left. ok is false for a neutral class.
func strongOf(c bidi.Class) (dir bidi.Class, ok bool) {
	switch c {
	case bidi.L:
		return bidi.L, true
	case bidi.R, bidi.EN, bidi.AN:
		return bidi.R, true
	}
	return bidi.ON, false
}

// maxBrackets is the stack size that BD16 sets.
const maxBrackets = 63

// resolveBrackets applies the rule N0: the two brackets of a pair get one
// direction.
func resolveBrackets(text []char, seq []int, class []bidi.Class, embedding bidi.Class) {
	type open struct {
		closing rune
		at      int
	}
	var stack []open
	var pairs [][2]int
scan:
	for i, at := range seq {
		if class[i] != bidi.ON {
			continue
		}
		r := text[at].r
		p, _ := bidi.LookupRune(r)
		if !p.IsBracket() {
			continue
		}
		if p.IsOpeningBracket() {
			if len(stack) == maxBrackets {
				break
			}
			stack = append(stack, open{closing: mirrored[r], at: i})
			continue
		}
		for j := len(stack) - 1; j >= 0; j-- {
			if stack[j].closing == r {
				pairs = append(pairs, [2]int{stack[j].at, i})
				stack = stack[:j]
				continue scan
			}
		}
	}
	slices.SortFunc(pairs, func(a, b [2]int) int { return a[0] - b[0] })
	for _, pair := range pairs {
		same, opposite := false, false
		for _, c := range class[pair[0]+1 : pair[1]] {
			if dir, ok := strongOf(c); ok {
				same = same || dir == embedding
				opposite = opposite || dir != embedding
			}
		}
		if !same && !opposite {
			continue
		}
		dir := embedding
		if !same {
			before := embedding
			for i := pair[0] - 1; i >= 0; i-- {
				if d, ok := strongOf(class[i]); ok {
					before = d
					break
				}
			}
			dir = before
		}
		for _, i := range pair {
			class[i] = dir
			// A mark on a bracket follows the bracket.
			for j := i + 1; j < len(seq) && text[seq[j]].class == bidi.NSM; j++ {
				class[j] = dir
			}
		}
	}
}

// resolveNeutral applies the rules N1 and N2: neutral text between two parts of
// one direction gets it. Other neutral text gets the base direction.
func resolveNeutral(class []bidi.Class, embedding bidi.Class) {
	before := embedding
	for i := 0; i < len(class); i++ {
		if dir, ok := strongOf(class[i]); ok {
			before = dir
			continue
		}
		end, after := i, embedding
		for ; end < len(class); end++ {
			if dir, ok := strongOf(class[end]); ok {
				after = dir
				break
			}
		}
		to := embedding
		if before == after {
			to = before
		}
		for ; i < end; i++ {
			class[i] = to
		}
		i--
	}
}

// mirrored holds the characters that swap in right-to-left text.
var mirrored = mirrorTable(
	"()", "[]", "{}", "<>", "«»", "‹›", "≤≥", "⁅⁆", "⁽⁾", "₍₎", "༺༻", "༼༽", "᚛᚜",
	"⌈⌉", "⌊⌋", "❨❩", "❪❫", "❬❭", "❮❯", "❰❱", "❲❳", "❴❵", "⟅⟆", "⟦⟧", "⟨⟩",
	"⟪⟫", "⟬⟭", "⟮⟯", "⦃⦄", "⦅⦆", "⦇⦈", "⦉⦊", "⦋⦌", "⦍⦐", "⦏⦎", "⦑⦒", "⦓⦔",
	"⦕⦖", "⦗⦘", "⧘⧙", "⧚⧛", "⧼⧽", "⸢⸣", "⸤⸥", "⸦⸧", "⸨⸩", "〈〉", "《》", "「」",
	"『』", "【】", "〔〕", "〖〗", "〘〙", "〚〛", "（）", "［］", "｛｝", "｟｠", "｢｣",
)

func mirrorTable(pairs ...string) map[rune]rune {
	table := make(map[rune]rune, 2*len(pairs))
	for _, pair := range pairs {
		r := []rune(pair)
		table[r[0]], table[r[1]] = r[1], r[0]
	}
	return table
}
