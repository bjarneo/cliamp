package fuzzy

import (
	"strings"
	"sync"
	"testing"
)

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
	} {
		mask := Highlights(tc.query, tc.title)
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
