package fuzzy

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// plainLetters maps the lower-case letters that have no accent mark to drop to
// the letters that people type for them.
var plainLetters = map[rune]string{
	'ß': "ss", 'æ': "ae", 'œ': "oe", 'þ': "th",
	'ð': "d", 'đ': "d", 'ħ': "h", 'ı': "i", 'ł': "l", 'ŋ': "n", 'ø': "o", 'ŧ': "t",
	'ς': "σ", // the last letter of a Greek word
}

// Fold returns s in the form that Match compares: in lower case and without
// accents. An accented letter gives the same text as 1 rune and as a letter
// with a separate mark, which file names from macOS can have.
func Fold(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r >= utf8.RuneSelf }) {
		return strings.ToLower(s)
	}
	return string(appendFold(make([]rune, 0, len(s)), s))
}

// appendFold appends the runes of Fold(s) to buf.
func appendFold(buf []rune, s string) []rune {
	// NFC joins a letter and its marks into 1 rune where Unicode has one. The
	// scripts before Hebrew need no NFC, because all their marks are accents.
	if strings.ContainsFunc(s, func(r rune) bool { return r >= 0x0590 && !isAccent(r) }) {
		s = norm.NFC.String(s)
	}
	for _, r := range s {
		if r < utf8.RuneSelf {
			buf = append(buf, unicode.ToLower(r))
			continue
		}
		if isAccent(r) {
			continue
		}
		r = withoutAccents(unicode.ToLower(r))
		if plain, ok := plainLetters[r]; ok {
			for _, p := range plain {
				buf = append(buf, p)
			}
			continue
		}
		buf = append(buf, r)
	}
	return buf
}

// withoutAccents returns the letter of r when r is 1 letter with accents. Any
// other rune stays, such as a voiced kana, which is another letter.
func withoutAccents(r rune) rune {
	marks := norm.NFD.PropertiesString(string(r)).Decomposition()
	letter, n := utf8.DecodeRune(marks)
	if n == 0 {
		return r
	}
	for marks = marks[n:]; len(marks) > 0; marks = marks[n:] {
		var mark rune
		if mark, n = utf8.DecodeRune(marks); !isAccent(mark) {
			return r
		}
	}
	return letter
}

// isAccent reports whether r is in a Unicode block of combining accents. The
// marks of other scripts are not, such as a Thai tone or a Hebrew vowel.
func isAccent(r rune) bool {
	return r >= 0x0300 && r <= 0x036f ||
		r >= 0x1ab0 && r <= 0x1aff ||
		r >= 0x1dc0 && r <= 0x1dff ||
		r >= 0xfe20 && r <= 0xfe2f
}

// joinedLower returns s in lower case and with its accents, each letter and
// its marks as 1 rune where Unicode has one.
func joinedLower(s string) string {
	return norm.NFC.String(strings.ToLower(s))
}
