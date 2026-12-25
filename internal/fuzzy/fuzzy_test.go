package fuzzy

import (
	"strings"
	"sync"
	"testing"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// split returns s with each accented letter in its split Unicode form, as file
// names from macOS have it.
func split(s string) string { return norm.NFD.String(s) }

func TestHighlights(t *testing.T) {
	for _, tc := range []struct{ query, title, want string }{
		{"lst", "Love Story", "LSt"},
		{"allica", "Metallica", "allica"},
		{"second first", "First and Second", "FirstSecond"},
		{"天使テーゼ", "残酷な天使のテーゼ", "天使テーゼ"},
		{"'love story", "A Love Story", "Love Story"},
		{"'load", "Reload - Load", "Load"},
		{"^love", "A Love Story", ""},
		{"x", "", ""},
		{"beyonce", "Beyoncé — Déjà Vu", "Beyoncé"},
		{"bjork", split("Björk — Jóga"), split("Björk")},
		{"o", split("Sigur Rós"), split("ó")},
		{"jóga", "Bjork — Joga", "Joga"},
		{"strasse", "Die Straße", "Straße"},
		{"s", "Fuß", "ß"},
		{"^æ", "Aether", "Ae"},
		{"방", split("방탄소년단"), split("방")},
		{"bj", "Bj\xf6rk", "Bj"},
	} {
		mask := Highlights(tc.query, tc.title)
		if want := utf8.RuneCountInString(tc.title); len(mask) != want {
			t.Errorf("%q in %q has a mask of %d runes, want %d", tc.query, tc.title, len(mask), want)
			continue
		}
		var got strings.Builder
		for i, r := range []rune(tc.title) {
			if mask[i] {
				got.WriteRune(r)
			}
		}
		if got.String() != tc.want {
			t.Errorf("%q in %q highlights %q, want %q", tc.query, tc.title, got.String(), tc.want)
		}
	}
}

func TestMatch(t *testing.T) {
	tests := []struct {
		name   string
		query  string
		target string
		want   bool
	}{
		{"empty query matches", "", "anything", true},
		{"exact substring", "love", "Love Story", true},
		{"case insensitive", "LOVE", "love story", true},
		{"non-contiguous subsequence", "lst", "Love Story", true},
		{"missing char", "lovex", "Love Story", false},
		{"out of order", "ba", "ab", false},
		{"empty target non-empty query", "x", "", false},
		{"unicode subsequence", "café", "Le Café", true},
		{"words in any order", "reload metallica", "Metallica — Reload (1997)", true},
		{"abbreviated words", "mtlc rld", "Metallica — Reload (1997)", true},
		{"every word must match", "metallica load x", "Metallica — Reload (1997)", false},
		{"scattered across words", "opeth", "Polyphia - DENY THE FLESH", false},
		{"word must start at a word start", "tlc", "Metallica", false},
		{"literal substring inside a word", "allica", "Metallica", true},
		{"separator inside a query word", "ac/dc", "AC/DC - Thunderstruck", true},
		{"whitespace-only query matches", "  ", "anything", true},
		{"prefix phrase", "^queens of the stone age", "Queens of the Stone Age — Villains (2017)", true},
		{"prefix phrase is not fuzzy", "^opeth", "Eyes Wide Open — Through Life and Death (2021)", false},
		{"prefix phrase must start the name", "^stone age", "Queens of the Stone Age — R (2000)", false},
		{"prefix phrase keeps its separator", "^Opeth — ", "Opethian — Demo (2020)", false},
		{"contains phrase", "'stone age", "Queens of the Stone Age — R (2000)", true},
		{"contains phrase is not fuzzy", "'mtl", "Metallica — Reload (1997)", false},
		{"lone marker matches", "^", "anything", true},
		{"han and kana runes start words", "天使テーゼ", "残酷な天使のテーゼ", true},
		{"cjk runes in order", "テーゼ天使", "残酷な天使のテーゼ", false},
		{"hiragana rune starts a word", "なの", "残酷な天使のテーゼ", true},
		{"hangul syllables start words", "방탄", "방탄소년단 — 봄날", true},
		{"cjk word among latin words", "yoko 天使", "Yoko Takahashi — 残酷な天使のテーゼ", true},
		{"plain letters find an accent", "beyonce", "Beyoncé", true},
		{"every word ignores accents", "ros sigur", "Sigur Rós", true},
		{"accent finds plain letters", "beyoncé", "Beyonce", true},
		{"plain letters find a split accent", "bjork", split("Björk"), true},
		{"accent finds a split accent", "björk", split("Björk"), true},
		{"split accent finds an accent", split("björk"), "Björk", true},
		{"2 accents on a letter", "le hieu", "Lê Hiếu", true},
		{"accent without a single rune", "spinal tap", "Spın̈al Tap", true},
		{"letter without an accent mark", "mo", "MØ", true},
		{"letter that stands for 2", "strasse", "Straße", true},
		{"capital letter that stands for 2", "aether", "ÆTHER", true},
		{"icelandic letters", "med blodnasir", "Með blóðnasir", true},
		{"greek final sigma", "νίκος", "ΝΙΚΟΣ", true},
		{"other letter with an accent", "bjark", "Björk", false},
		{"prefix phrase ignores accents", "^bjork — j", "Björk — Jóga", true},
		{"contains phrase ignores accents", "'deja vu", split("Beyoncé — Déjà Vu"), true},
		{"lone accent matches", "\u0301", "anything", true},
		{"phrase of a lone accent matches", "'\u0301", "anything", true},
		{"voiced kana is another letter", "か", "が", false},
		{"voiced kana finds its split form", "が", split("が"), true},
		{"hangul syllable finds its split form", "방탄", split("방탄소년단"), true},
		{"hangul syllable is one letter", "바", "방탄", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, ok := Match(tt.query, tt.target); ok != tt.want {
				t.Fatalf("Match(%q, %q) ok = %v, want %v", tt.query, tt.target, ok, tt.want)
			}
		})
	}
}

func TestMatchRanking(t *testing.T) {
	// Each case asserts that `query` scores strictly higher against `high`
	// than against `low` (both must match).
	tests := []struct {
		name      string
		query     string
		high, low string
	}{
		{"prefix beats interior", "lov", "Love", "Beloved"},
		{"word boundary beats mid-word", "st", "Love Story", "august"},
		{"consecutive beats scattered", "abc", "abcdef", "axbxcx"},
		{"start beats later", "fo", "Foo Bar", "Bar Foo"},
		{"word start beats a later letter", "load", "Metallica — Load (1996)", "Metallica — Reload (1997)"},
		{"word start beats substring", "lica", "Lica Lu", "Metallica"},
		{"contains phrase at a word start beats mid-word", "'load", "Metallica — Load (1996)", "Metallica — Reload (1997)"},
		{"later word-start phrase beats mid-word", "'load", "Reload - Load (1996)", "Metallica - Reload (1997)"},
		{"adjacent cjk runes beat scattered ones", "天使", "残酷な天使のテーゼ", "天の使い"},
		{"typed accent beats a better position", "mø", "Songs of MØ", "Moby"},
		{"typed accent finds its split form", "björk", split("Tribute to Björk"), "Bjork"},
		{"typed accent in a phrase", "'mø", "Songs of MØ", "Moby"},
		{"each typed accent counts", "björk jóga", "Jóga by Björk", "Björk — Joga"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hi, okHi := Match(tt.query, tt.high)
			lo, okLo := Match(tt.query, tt.low)
			if !okHi || !okLo {
				t.Fatalf("both should match: high ok=%v, low ok=%v", okHi, okLo)
			}
			if hi <= lo {
				t.Fatalf("Match(%q,%q)=%d should beat Match(%q,%q)=%d",
					tt.query, tt.high, hi, tt.query, tt.low, lo)
			}
		})
	}
}

// Plain letters must not rank a name by its accents or by its Unicode form.
func TestAccentsKeepTheScore(t *testing.T) {
	const plain, accented = "Bjork — Joga", "Björk — Jóga"
	for _, query := range []string{"bjork", "joga", "oga", "bjork joga", "^bjork", "'joga"} {
		want, ok := Match(query, plain)
		if !ok {
			t.Fatalf("Match(%q, %q) failed", query, plain)
		}
		for _, target := range []string{accented, split(accented)} {
			if got, ok := Match(query, target); !ok || got != want {
				t.Errorf("Match(%q, %q) = %d, %v; want %d, true", query, target, got, ok, want)
			}
		}
	}
}

func TestFold(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"", ""},
		{"Metallica", "metallica"},
		{"BEYONCÉ", "beyonce"},
		{split("BEYONCÉ"), "beyonce"},
		{"Straße", "strasse"},
		{split("が"), "が"},
		{"Bj\xf6rk", "bj\ufffdrk"},
	} {
		if got := Fold(tt.in); got != tt.want {
			t.Errorf("Fold(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestFoldIgnoresTheUnicodeForm(t *testing.T) {
	for r := rune(utf8.RuneSelf); r <= unicode.MaxRune; r++ {
		joined := string(r)
		if s := split(joined); s != joined && Fold(s) != Fold(joined) {
			t.Errorf("Fold(%q) = %q, but Fold(%q) = %q", joined, Fold(joined), s, Fold(s))
		}
	}
}

func TestMatchConcurrentAndCompiledQueryReuse(t *testing.T) {
	var wg sync.WaitGroup
	queries := []string{"mtlc rld", "^queens", "'reload", "天使テーゼ", "  "}
	targets := []string{
		"Metallica — Reload (1997)",
		"Queens of the Stone Age — Villains",
		"残酷な天使のテーゼ",
		"No Match Here",
	}
	for _, q := range queries {
		wg.Add(1)
		go func(query string) {
			defer wg.Done()
			for range 50 {
				for _, target := range targets {
					_, _ = Match(query, target)
				}
			}
		}(q)
	}
	wg.Wait()
}
