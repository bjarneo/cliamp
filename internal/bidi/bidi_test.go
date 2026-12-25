package bidi

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/internal/termtext"
)

// text decodes hex code points. A quoted part is literal text.
func text(t *testing.T, spec string) string {
	t.Helper()
	var b strings.Builder
	for i, part := range strings.Split(spec, `"`) {
		if i%2 == 1 {
			b.WriteString(part)
			continue
		}
		for _, code := range strings.Fields(part) {
			r, err := strconv.ParseUint(code, 16, 32)
			if err != nil {
				t.Fatal(err)
			}
			b.WriteRune(rune(r))
		}
	}
	return b.String()
}

// The expected values of the plain cases also match the output of fribidi.
func TestVisual(t *testing.T) {
	tests := []struct {
		name, in, want string
		rtl            bool
	}{
		{"two words", "0639 0645 0631 0648 0020 062F 064A 0627 0628", "FE8F FE8E FEF3 FEA9 0020 FEED FEAE FEE4 FECB", true},
		{"lam alef", "0633 0644 0627 0645", "FEE1 FEFC FEB3", true},
		{"lam alef alone", "0644 0627", "FEFB", true},
		{"lam alef variants", "0644 0622 0020 0644 0623 0020 0644 0625", "FEF9 0020 FEF7 0020 FEF5", true},
		{"lam alef keeps marks", "0644 064E 0627 064B", "FEFB 064E 064B", true},
		{"lam alef from a decomposed alef", "0644 0627 0654", "FEF7", true},
		{"lam ZWNJ alef", "0644 200C 0627", "FE8D FEDD", true},
		{"lam ZWJ alef", "0644 200D 0627", "FE8E FEDF", true},
		{"Persian letters", "06AF 0686 067E 0698", "FB8B FB59 FB7D FB94", true},
		{"Urdu letters", "0679 06BE 06CC 06A9 0020 06C1 06D2", "FBAF FBA8 0020 FB8F FBFF FBAD FB68", true},
		{"ZWNJ", "0645 06CC 200C 062E 0648 0627 0647 0645", "FEE2 FEEB FE8D FEEE FEA7 FBFD FEE3", true},
		{"ZWJ", "0647 200D", "FEEB", true},
		{"mark stays after its letter", "0645 064E", "FEE1 064E", true},
		{"marks do not break a join", "0628 064E 0628 0651 0650", "FE90 0650 0651 FE91 064E", true},
		{"tatweel", "0628 0640 0628", "FE90 0640 FE91", true},
		{"alef maksura", "0649 0628 0649 0628 0649", "FEF0 FE92 FBE9 FE92 FBE8", true},
		{"high hamza u", "0677 0020 0628 0677", "0677 FE91 0020 FBDD", true},
		{"hamza", "0621 0628", "FE8F FE80", true},
		{"no form, joins right", "0628 06EE 0628", "FE8F 06EE FE91", true},
		{"no form, joins both", "0628 0750 0628", "FE90 0750 FE91", true},
		{"presentation forms", "FECB FEE4 0628", "FE8F FEE4 FECB", true},
		{"Hebrew", "05E9 05DC 05D5 05DD", "05DD 05D5 05DC 05E9", true},
		{"Hebrew point", "05E9 05B8 05DC", "05DC 05E9 05B8", true},
		{"brackets and year", `0639 0645 0631 0648 " (Live) 2024"`, `"2024 (Live) " FEED FEAE FEE4 FECB`, true},
		{"left-to-right base", `"Song " 0639 0645 0631 " 12 mix"`, `"Song 12 " FEAE FEE4 FECB " mix"`, false},
		{"year first", `"2024 " 0639 0645 0631 0648`, `FEED FEAE FEE4 FECB " 2024"`, true},
		{"Arabic digits", `0639 0645 0631 0020 0661 0662`, `0661 0662 0020 FEAE FEE4 FECB`, true},
		{"quotes and signs mirror", `05D0 00AB 05D1 00BB 2039 05D2 203A "<" 05D3 ">"`, `"<" 05D3 ">" 2039 05D2 203A 00AB 05D1 00BB 05D0`, true},
		{"brackets around Arabic", `"a (" 05D0 ") b"`, `"a (" 05D0 ") b"`, false},
		{"Arabic digits alone", "0662 0660 0662 0664 0020 0661 0662", "0661 0662 0020 0662 0660 0662 0664", false},
		{"Arabic digits before Latin", `0661 0662 0020 0663 " a"`, `0663 0020 0661 0662 " a"`, false},
		{"number sign keeps its number", "0628 0020 0600 0661 0662", "0600 0661 0662 0020 FE8F", true},
		{"number sign without a number", "0628 0600", "FE8F 0600", true},
		{"separators do not split a title", `0639 0645 "  " 0628 " │ " 0631 " · " 062F " ─ " 0627`, `FE8D " ─ " FEA9 " · " FEAD " │ " FE8F "  " FEE2 FECB`, true},
		{"direction marks go", "200F 05D0 200E 05D1 061C", "05D1 05D0", true},
		{"emoji joiner stays", "05D0 0020 1F468 200D 1F469", "1F468 200D 1F469 0020 05D0", true},
		{"wide text", "05D0 0020 4E2D 6587", "4E2D 6587 0020 05D0", true},
		{"no right-to-left text", `"plain 12 (x)"`, `"plain 12 (x)"`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, rtl := Visual(text(t, tt.in))
			if want := text(t, tt.want); got != want || rtl != tt.rtl {
				t.Errorf("Visual = %U, %t, want %U, %t", []rune(got), rtl, []rune(want), tt.rtl)
			}
		})
	}
}

// amr is عمرو, and amrV is how a terminal must get it. salam holds a lam-alef,
// so its visual form is one cell narrower.
const (
	amr    = "\u0639\u0645\u0631\u0648"
	amrV   = "\uFEED\uFEAE\uFEE4\uFECB"
	salam  = "\u0633\u0644\u0627\u0645"
	salamV = "\uFEE1\uFEFC\uFEB3"
)

func TestFrame(t *testing.T) {
	const red, reset = "\x1b[31m", "\x1b[m"
	tests := []struct{ name, in, want string }{
		{"text", amr, amrV},
		{"lam alef pads at the right", salam, salamV + " "},
		{"border keeps its column", "│ " + salam + " │", "│ " + salamV + "  │"},
		{"two spaces end a segment", amr + "  3:45", amrV + "  3:45"},
		{"separator ends a segment", amr + " · " + salam + " · 12", amrV + " · " + salamV + "  · 12"},
		{"newline ends a segment", "12 " + amr + "\n34", amrV + " 12\n34"},
		{"style ends a segment", red + "1. " + reset + amr + red + " 9" + reset, red + "1. " + reset + amrV + red + " 9" + reset},
		{"cursor stays", "▸ " + amr, "▸ " + amrV},
		{"symbols stay", "♫ ★ ♥\uFE0E " + amr, "♫ ★ ♥\uFE0E " + amrV},
		{"emoji is part of the title", "\U0001F3B5 " + amr, amrV + " \U0001F3B5"},
		{"symbol in a field is part of the title", Field("★ " + amr), amrV + " ★"},
		{"number is part of a plain title", "15. " + amr, amrV + " .15"},
		{"field keeps the number out", "15. " + Field(amr), "15. " + amrV},
		{"field keeps the duration out", Field(amr) + " 3:45", amrV + " 3:45"},
		{"field starts with digits", "15. " + Field("2024 "+amr) + " 3:45", "15. " + amrV + " 2024 3:45"},
		{"window stays", "♫ " + Window(amr) + " 5", "♫ " + amr + " 5"},
		{"window without its end", red + "\u202D" + amr + reset + amr, red + amr + reset + amrV},
		{"private-use glyph ends a segment", amr + " \uE0B0 " + amr, amrV + " \uE0B0 " + amrV},
		{"link stays", "\x1b]8;;http://x\x1b\\" + amr + "\x1b]8;;\x1b\\", "\x1b]8;;http://x\x1b\\" + amrV + "\x1b]8;;\x1b\\"},
		{"title string is not text", "\x1b]0;" + amr + "\a" + amr, "\x1b]0;" + amr + "\a" + amrV},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Frame(tt.in)
			if got != tt.want {
				t.Errorf("Frame(%+q)\n got %+q\nwant %+q", tt.in, got, tt.want)
			}
			if g, w := ansi.StringWidth(got), ansi.StringWidth(tt.in); g != w {
				t.Errorf("width = %d, want %d", g, w)
			}
			if strings.ContainsFunc(got, IsMark) {
				t.Errorf("a mark reached the terminal: %+q", got)
			}
		})
	}
}

func TestFrameUnderline(t *testing.T) {
	const on, off = underlineOn, underlineOff
	ain, meem, reh, waw := "\u0639", "\u0645", "\u0631", "\u0648"
	tests := []struct{ name, in, want string }{
		{"one letter", ain + on + meem + off + reh + waw, "\uFEED\uFEAE" + on + "\uFEE4" + off + "\uFECB"},
		{"first letters", on + ain + meem + off + reh + waw, "\uFEED\uFEAE" + on + "\uFEE4\uFECB" + off},
		{"lam of a lam alef", on + "\u0644" + off + "\u0627" + meem, "\uFEE1" + on + "\uFEFB" + off + " "},
		{"alef of a lam alef", "\u0644" + on + "\u0627" + off, on + "\uFEFB" + off + " "},
		{"underlined before the field", on + "x" + Field(amr) + off, on + "x" + amrV + off},
		{"runs on to the next field", ain + on + meem + Boundary + "1" + off, on + "\uFEE2" + off + "\uFECB" + on + "1" + off},
		{"color inside an underline", on + "\x1b[38;5;4m" + amr + off, on + "\x1b[38;5;4m" + amrV + off},
		{"reset ends it", "\x1b[1;4mx\x1b[m" + amr, "\x1b[1;4mx\x1b[m" + amrV},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Frame(tt.in); got != tt.want {
				t.Errorf("Frame(%+q)\n got %+q\nwant %+q", tt.in, got, tt.want)
			}
		})
	}
}

// Frames without a right-to-left letter come back as they are.
var plainFrames = []string{
	"",
	"╭──╮\n│ CLIAMP  12:34 │\n╰──╯",
	"\x1b[1;38;2;1;2;3m▸ 01. Daft Punk\x1b[m · \x1b[4mOne\x1b[24m More Time  5:20",
	"天使のテーゼ  한국어 · é e\u0301",
	"\U0001F468\u200D\U0001F469\u200D\U0001F467 \U0001F1F3\U0001F1F4 ♥\uFE0E ♥\uFE0F",
	// A Kitty placeholder: U+10EEEE with marks that number its row and column.
	"\x1b[38;5;42m\U0010EEEE\u0305\u0305\U0010EEEE\u0591\u0610\U0010EEEE\u0615\u05AB\U0010EEEE\u064B\u0657\x1b[39m",
	"\x1b_Ga=T,f=100;AAAA\x1b\\",
	"\u06F1\u06F2 \u200F",
}

func TestFrameKeepsPlainFrames(t *testing.T) {
	for _, in := range plainFrames {
		if got := Frame(in); got != in {
			t.Errorf("Frame(%+q) = %+q", in, got)
		}
		// A right-to-left line elsewhere in the frame must not change it either.
		if got, want := Frame(in+"\n"+amr), in+"\n"+amrV; got != want {
			t.Errorf("Frame = %+q, want %+q", got, want)
		}
		if n := testing.AllocsPerRun(20, func() { _, _ = Frame(in), HasRTL(in) }); n != 0 {
			t.Errorf("Frame(%+q) makes %v allocations", in, n)
		}
	}
	if n := testing.AllocsPerRun(20, func() { _ = HasRTL("Song " + "\u0639") }); n != 0 {
		t.Errorf("HasRTL makes %v allocations", n)
	}
}

// The marks must not change a width or a cut, and untrusted text must not be
// able to make one.
func TestMarks(t *testing.T) {
	for _, mark := range []string{Boundary, fieldStart, "\u2066", "\u2067", windowStart, windowEnd} {
		if w := ansi.StringWidth("a" + mark + "b"); w != 2 {
			t.Errorf("width with %+q = %d, want 2", mark, w)
		}
		if got := termtext.Clean("a" + mark + "b"); got != "ab" {
			t.Errorf("Clean kept %+q: %+q", mark, got)
		}
	}
	if got := Frame("a\u2066b\u2067" + amr); got != "ab"+amrV {
		t.Errorf("Frame kept an isolate: %+q", got)
	}
	row := "15. " + Field(amr) + " 3:45"
	if got, want := ansi.Truncate(row, 7, "…"), "15. "+fieldStart+amr[:4]+"…"; got != want {
		t.Errorf("Truncate = %+q, want %+q", got, want)
	}
	if got := Strip(row + Window("x")); got != "15. "+amr+" 3:45x" {
		t.Errorf("Strip = %+q", got)
	}
	if got := Field("Daft Punk"); got != "Daft Punk" {
		t.Errorf("Field = %+q", got)
	}
}

// separated holds each character that ends a segment of unmarked text.
var separated = []string{
	amr + "  " + salam + " │ " + amr + " · " + salam,
	amr + " · " + salam,
	amr + " ─ " + salam,
	amr + " \uE0B0 " + salam + "   2024",
	"Song  " + amr + " · 12 │ " + salam,
	"2024  " + amr,
}

// A field is one text: its order is that of Visual, also after a cut.
func TestFieldIsOneText(t *testing.T) {
	for _, title := range separated {
		visual, _ := Visual(title)
		width := ansi.StringWidth(title)
		pad := strings.Repeat(" ", width-ansi.StringWidth(visual))
		if got, want := Frame("15. "+Field(title)+" 3:45"), "15. "+visual+pad+" 3:45"; got != want {
			t.Errorf("Frame of the field %+q\n got %+q\nwant %+q", title, got, want)
		}
		if got, want := Frame("\x1b[1m"+Field(title)+"\x1b[m x"), "\x1b[1m"+visual+pad+"\x1b[m x"; got != want {
			t.Errorf("Frame of the styled field %+q\n got %+q\nwant %+q", title, got, want)
		}
		for cut := 2; cut < width; cut++ {
			cutTitle := ansi.Truncate(title, cut, "…")
			visual, _ := Visual(cutTitle)
			if !HasRTL(cutTitle) {
				continue
			}
			visual += strings.Repeat(" ", ansi.StringWidth(cutTitle)-ansi.StringWidth(visual))
			want := "15. " + visual + "   3:45"
			if got := Frame("15. " + Truncate(Field(title), cut, "…") + "   3:45"); got != want {
				t.Errorf("cut of %+q at %d\n got %+q\nwant %+q", title, cut, got, want)
			}
			// The end mark is gone.
			if got := Frame("15. " + ansi.Truncate(Field(title), cut, "…") + "   3:45"); got != want {
				t.Errorf("cut of %+q at %d without its end\n got %+q\nwant %+q", title, cut, got, want)
			}
		}
	}
}

// An Arabic number sign takes the next character into its cluster. The frame
// keeps its width, also at the end of a field.
func TestNumberSignKeepsWidth(t *testing.T) {
	for _, sign := range []string{"\u0600", "\u0601", "\u0602", "\u0603", "\u0604", "\u0605", "\u06DD", "\u08E2"} {
		for _, body := range []string{amr + sign, sign + amr, amr + " " + sign, amr + sign + "12", sign, sign + " " + salam + sign + sign} {
			for _, in := range []string{body + "  3:45", body + " · x", "│" + body + "│", "1. " + Field(body) + " 3:45", Field(body) + "x", body + "\x1b[m x"} {
				got := Frame(in)
				if g, w := ansi.StringWidth(got), ansi.StringWidth(in); g != w {
					t.Errorf("Frame(%+q) = %+q: width %d, want %d", in, got, g, w)
				}
			}
		}
	}
}

func TestSprintf(t *testing.T) {
	got := Frame(Sprintf("Added %d to %q, not %s: %v", 3, amr, "x"+Boundary, errors.New(amr+" 5")))
	if want := "Added 3 to \"" + amrV + "\", not x: 5 " + amrV; got != want {
		t.Errorf("message = %+q, want %+q", got, want)
	}
}

func TestWrap(t *testing.T) {
	visual := func(s string) string {
		v, _ := Visual(s)
		return v
	}
	tests := []struct {
		name, in string
		width    int
		want     string
	}{
		{"fits", Field(amr) + " " + amr, 9, Field(amr) + " " + amr},
		{"unknown width", amr + " " + amr, 0, amr + " " + amr},
		{"other text", strings.Repeat("x", 30), 10, strings.Repeat("x", 30)},
		{"other lines", strings.Repeat("x", 30) + "\n" + amr + " " + amr + "\n", 5, strings.Repeat("x", 30) + "\n" + amr + "\n" + amr + "\n"},
		{"at a space", "1. " + Field(amr+" "+salam+" "+amr), 13, "1. " + Window(salamV+" "+amrV) + "\n" + Window(amrV) + Boundary},
		{"in a word", "1. " + Field(strings.Repeat(amr, 3)), 7, "1. " + Window(visual(amr)) + "\n" + Window(visual(amr+amr[:6])) + "\n" + Window(visual(amr[6:])) + Boundary},
		{"the direction goes on", Field(amr + " Song Two"), 5, Window(amrV) + "\n" + Window("Song") + "\n" + Window("Two") + Boundary},
		{"after the field", Field(amr) + " (12 tracks)", 8, fieldStart + amr + Boundary + " (12\ntracks)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Wrap(tt.in, tt.width); got != tt.want {
				t.Errorf("Wrap\n got %+q\nwant %+q", got, tt.want)
			}
		})
	}
}

// Each row of a broken field has the order that it has in the complete text.
func TestWrapKeepsContext(t *testing.T) {
	const abc, cba = "\u05D0\u05D1\u05D2\u05D3\u05D4\u05D5", "\u05D5\u05D4\u05D3\u05D2\u05D1\u05D0"
	tests := []struct {
		name, in string
		width    int
		want     string
	}{
		{"direction", Field(amr + " Two " + salam), 8, "Two " + amrV + "\n" + salamV + " "},
		{"direction of a row without right-to-left text", Field(abc + " 123 Ab"), 7, cba + "\nAb 123"},
		{"numbers after Latin text", Field(abc + " Alphabet 12 34 \u05D0"), 8, cba + "\nAlphabet\n\u05D0 12 34"},
		{"numbers after right-to-left text", Field(abc + " 12 34 \u05D0"), 8, cba + "\n\u05D0 34 12"},
		{"left-to-right title", Field("Song " + abc + " 12"), 6, "Song\n" + cba + "\n12"},
		{"text after the field", "1. " + Field(abc+" Ab 12") + " (3)", 9, "1. " + cba + "\nAb 12 (3)"},
		{"break after the field", Field(abc) + " (12 tracks)", 7, cba + "\n(12\ntracks)"},
		{"break before the field", "Added " + Field(abc), 6, "Added\n" + cba},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Frame(Wrap(tt.in, tt.width)); got != tt.want {
				t.Errorf("rows\n got %+q\nwant %+q", got, tt.want)
			}
		})
	}
}

// An invisible joiner goes away beside a right-to-left letter, on either side
// of a run, and stays in an emoji.
func TestJoiners(t *testing.T) {
	const family = "\U0001F468\u200D\U0001F469"
	run := strings.Repeat("\u200D", 3)
	for in, want := range map[string]string{
		"\u05D0" + run + "\u05D1":        "\u05D1\u05D0",
		"\u05D0" + run + "a":             "a\u05D0",
		"a" + run + "\u05D0":             "a\u05D0",
		"\u05D0 " + family:               family + " \u05D0",
		"\u05D0\u05B0\u200D\u200F" + "b": "b\u05D0\u05B0",
	} {
		if got, _ := Visual(in); got != want {
			t.Errorf("Visual(%+q) = %+q, want %+q", in, got, want)
		}
	}
}

// Every glyph that is not in a right-to-left segment keeps its column.
func TestFrameKeepsColumns(t *testing.T) {
	for _, title := range []string{amr, salam, "2024 " + salam + " (Live)", "Song " + salam, "\u05E9\u05DC\u05D5\u05DD"} {
		line := fmt.Sprintf("│ ▸ 15. %s 3:45  │  Volume %s │", Field(title), Field(salam))
		got := Frame(line)
		for _, chrome := range []string{"15.", "3:45", "Volume"} {
			before, _, _ := strings.Cut(line, chrome)
			after, _, ok := strings.Cut(got, chrome)
			if !ok || ansi.StringWidth(before) != ansi.StringWidth(after) {
				t.Errorf("%q moved in %+q", chrome, got)
			}
		}
		if ansi.StringWidth(got) != ansi.StringWidth(line) || !strings.HasSuffix(got, "│") {
			t.Errorf("Frame(%+q) = %+q", line, got)
		}
	}
}

func FuzzFrame(f *testing.F) {
	for _, s := range plainFrames {
		f.Add(s)
	}
	for _, s := range []string{amr, salam, "15. " + Field(salam) + " 3:45", Window(amr), "\x1b[4m" + salam + "\x1b[24m", "\x1b[", "\u064E" + amr, "\u0600" + amr, "\u0631\u0600  ", "\u06DD \u0631 \u0605\u0604", amr + "  " + salam + " │ x · " + amr, "\u0662\u0663 12 \u0661", "(" + amr + "]", "\u1112\u1161 \u05D0 \u11AB"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if !utf8.ValidString(s) {
			_, _ = Visual(s)
			_ = Frame(s)
			return
		}
		visual, _ := Visual(s)
		if HasRTL(s) && !strings.ContainsRune(s, ansi.ESC) && strings.Count(visual, "\n") != strings.Count(s, "\n") {
			t.Fatalf("Visual(%+q) = %+q", s, visual)
		}
		got := Frame(s)
		if strings.ContainsFunc(got, IsMark) {
			t.Fatalf("Frame(%+q) kept a mark: %+q", s, got)
		}
		plain := !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == ansi.DEL || IsMark(r) })
		if !plain {
			return
		}
		// A field is one segment, whatever it holds.
		if _, tail := splitTail(s); HasRTL(s) && tail == "" && s[0] != ' ' && ansi.StringWidth(visual) <= ansi.StringWidth(s) {
			if got := Frame("1 " + Field(s) + "2"); !strings.HasPrefix(got, "1 "+visual) {
				t.Fatalf("Frame of the field %+q = %+q, want %+q in it", s, got, visual)
			}
		}
		for _, width := range []int{2, 7, 20} {
			for line := range strings.Lines(Wrap(s, width)) {
				if HasRTL(s) && ansi.StringWidth(line) > width {
					t.Fatalf("Wrap(%+q, %d) has the line %+q", s, width, line)
				}
			}
		}
		// Each segment keeps its width. This does not hold for the text that
		// returned above: the library joins characters of two segments into one
		// cluster across an escape or a removed mark.
		if g, w := ansi.StringWidth(got), ansi.StringWidth(s); g != w {
			t.Fatalf("Frame(%+q) = %+q: width %d, want %d", s, got, g, w)
		}
	})
}

// Strip and scan read bytes, so they must agree with IsMark on each character
// near the marks.
func TestStripMatchesIsMark(t *testing.T) {
	for r := rune(0x2000); r < 0x20C0; r++ {
		in, want := "a"+string(r)+"b", "a"+string(r)+"b"
		if IsMark(r) {
			want = "ab"
		}
		if got := Strip(in); got != want {
			t.Errorf("Strip(%+q) = %+q, want %+q", in, got, want)
		}
		if got := Frame(in); got != want {
			t.Errorf("Frame(%+q) = %+q, want %+q", in, got, want)
		}
	}
	for _, in := range []string{"", "\xe2", "a\xe2\x81", "\xe2\x80", "\xe2\x81\xa9", "\xe2\xe2\x81\xa8a\xe2\x81\xa9\xe2"} {
		want := strings.NewReplacer("\u2068", "", "\u2069", "").Replace(in)
		if got := Strip(in); got != want {
			t.Errorf("Strip(%+q) = %+q, want %+q", in, got, want)
		}
	}
}
