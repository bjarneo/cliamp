package termtext

import (
	"encoding/json"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"unicode"
)

func TestClean(t *testing.T) {
	for _, tt := range []struct{ name, in, want string }{
		{"empty", "", ""},
		{"printable ASCII", "Artist - Song Title (2026) [FLAC]", "Artist - Song Title (2026) [FLAC]"},
		{"other scripts", "山下達郎 - Ærlig Ørken ♥", "山下達郎 - Ærlig Ørken ♥"},
		{"color", "\x1b[31mRed\x1b[0m Text", "Red Text"},
		{"line breaks and tabs", "Line1\nLine2\r\tEnd", "Line1 Line2  End"},
		{"control characters", "Safe\x00\x07\x7f\bText", "SafeText"},
		{"window title", "a\x1b]0;NEWTITLE\x07b", "ab"},
		{"clipboard", "a\x1b]52;c;cHduZWQ=\x1b\\b", "ab"},
		{"clear screen", "a\x1b[2J\x1b[Hb", "ab"},
		{"C1 control sequence", "a\u009b2Jb", "a2Jb"},
		{"escape without a sequence", "a\x1b", "a"},
		{"direction overrides", "a\u202egnos\u202c \u2067b\u2069", "agnos b"},
		{"line and paragraph separators", "a\u2028b\u2029c", "a b c"},
		{"right-to-left text and joined emoji", "\u05e9\u05dc\u05d5\u05dd \u200f\U0001f469\u200d\U0001f3a4", "\u05e9\u05dc\u05d5\u05dd \u200f\U0001f469\u200d\U0001f3a4"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Clean(tt.in); got != tt.want {
				t.Fatalf("Clean(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestCleanLines(t *testing.T) {
	in := "one\x1b[2J\n\ttwo\x1b]0;x\x07\r\nthree\n"
	if got, want := CleanLines(in), "one\n two \nthree\n"; got != want {
		t.Fatalf("CleanLines(%q) = %q, want %q", in, got, want)
	}
}

// The parts of a broken or nested sequence never form a new one.
func TestCleanLeavesNoControlCharacter(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	parts := []string{"\x1b", "\x1b]", "\x1b[", "\x1bP", "]52;c;", "0;", "2J", "\x07", "\x1b\\", "\\", "\u009b", "\u009d", "\x9b", "\xff", "a", "ø", "\n", "\t", "\x7f", "\x18"}
	for range 20000 {
		var b strings.Builder
		for range r.Intn(12) {
			b.WriteString(parts[r.Intn(len(parts))])
		}
		if got := Clean(b.String()); strings.ContainsFunc(got, unicode.IsControl) {
			t.Fatalf("Clean(%q) = %q, which has a control character", b.String(), got)
		}
	}
}

// A terminal acts on some characters that encoding/json does not escape.
func TestJSON(t *testing.T) {
	type track struct {
		Title string            `json:"title"`
		Meta  map[string]string `json:"meta,omitempty"`
	}
	in := track{Title: "a\u009b2Jb \x1b[31m\x7f \u202egnp.exe\u2069 Ærlig 山 ♥ \U0001f3a4 <b>&\n", Meta: map[string]string{"\u009dkey": "\u0085"}}
	for _, indent := range []string{"", "  "} {
		got, err := JSON(in, indent)
		if err != nil {
			t.Fatal(err)
		}
		if strings.ContainsFunc(strings.ReplaceAll(got, "\n", ""), isUnsafe) || strings.Contains(got, "\n") != (indent != "") {
			t.Errorf("JSON(%q) = %q, want no control character", indent, got)
		}
		if !strings.Contains(got, `a\u009b2Jb \u001b[31m\u007f \u202egnp.exe\u2069 Ærlig 山 ♥ 🎤`) {
			t.Errorf("JSON(%q) = %q, want escapes only for the unsafe characters", indent, got)
		}
		var back track
		if err := json.Unmarshal([]byte(got), &back); err != nil || !reflect.DeepEqual(back, in) {
			t.Errorf("JSON(%q) reads back as %+v, %v, want the same value", indent, back, err)
		}
	}
	plain := track{Title: "A <b> & \u2028 title"}
	var want, got strings.Builder
	enc := json.NewEncoder(&want)
	enc.SetIndent("", "  ")
	if err := enc.Encode(plain); err != nil {
		t.Fatal(err)
	}
	if err := PrintJSON(&got, plain); err != nil || got.String() != want.String() {
		t.Errorf("PrintJSON = %q, %v, want the text of encoding/json %q", got.String(), err, want.String())
	}
}
