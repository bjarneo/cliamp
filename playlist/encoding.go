package playlist

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
)

// legacyEncodings lists codepages commonly used by music taggers that wrote
// non-Latin text but marked the encoding as Latin-1.
var legacyEncodings = []encoding.Encoding{
	charmap.Windows1255, // Hebrew
	charmap.Windows1256, // Arabic
	charmap.Windows1251, // Cyrillic
	charmap.Windows1253, // Greek
	charmap.Windows874,  // Thai
}

// DecodeText returns text of an unknown encoding as UTF-8, such as the title
// that a radio station sends. Text that is not UTF-8 is Latin text, or text of
// another script that sanitizeTag knows.
func DecodeText(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	// A length limit can cut UTF-8 text inside its last character.
	for i := len(s) - 1; i > 0 && i > len(s)-utf8.UTFMax; i-- {
		if head := s[:i]; utf8.ValidString(head) && utf8.RuneCountInString(head) < i {
			return head
		}
	}
	latin, _ := charmap.ISO8859_1.NewDecoder().String(s)
	if text := sanitizeTag(latin); text != latin {
		return text
	}
	latin, _ = charmap.Windows1252.NewDecoder().String(s)
	return latin
}

// sanitizeNames repairs the names in the tags of t, as sanitizeTag does. The
// other names of the file decide about a name that is too short to be clear.
func sanitizeNames(t *Track) {
	names := []string{t.Title, t.Artist, t.Album}
	for _, name := range []*string{&t.Title, &t.Artist, &t.Album, &t.Genre} {
		*name = sanitizeTag(*name, names...)
	}
}

// sanitizeTag detects mojibake from legacy codepages and re-decodes to UTF-8.
//
// Many old ID3 taggers write non-Latin text using a Windows codepage but mark
// the encoding as Latin-1. The tag library faithfully decodes those bytes as
// Latin-1, producing garbled text. We detect this by checking for a high
// density of Latin-1 supplement characters (U+0080–U+00FF), reverse the
// Latin-1 decode to recover the original bytes, then try common codepages
// and pick the one that produces the most non-Latin script characters.
// A correct short name such as "Zoé" also has a high density, so
// hasLegacyWords checks the words before the codepages.
func sanitizeTag(s string, others ...string) string {
	if s == "" {
		return s
	}

	// Count runes in the Latin-1 supplement range (U+0080–U+00FF).
	// Real Latin text (French, German) rarely exceeds ~10% accented chars.
	// Mojibake from non-Latin scripts is almost entirely in this range.
	var total, highCount int
	for _, r := range s {
		total++
		if r >= 0x80 && r <= 0xFF {
			highCount++
		}
	}
	if total == 0 || highCount*3 < total {
		return s
	}

	// Reverse the Latin-1 decode to recover the original tag bytes.
	raw := make([]byte, 0, total)
	for _, r := range s {
		if r > 0xFF {
			return s // Contains runes outside Latin-1 — not simple mojibake
		}
		raw = append(raw, byte(r))
	}

	// The original bytes might be valid UTF-8 that was double-decoded.
	if utf8.Valid(raw) {
		return string(raw)
	}
	if !hasLegacyWords(s, others...) {
		return s
	}

	// Try legacy codepages; pick the one that produces the most
	// non-Latin letters (Hebrew, Cyrillic, Arabic, Greek, Thai, etc.).
	var bestText string
	var bestScore int
	for _, enc := range legacyEncodings {
		decoded, err := enc.NewDecoder().Bytes(raw)
		if err != nil {
			continue
		}
		text := string(decoded)
		if !utf8.ValidString(text) {
			continue
		}
		score := 0
		for _, r := range text {
			if unicode.IsLetter(r) && r > 0x024F {
				score++
			}
		}
		if score > bestScore {
			bestScore = score
			bestText = text
		}
	}

	if bestText != "" {
		return bestText
	}
	return s
}

// hasLegacyWords reports whether s looks like text of another script that was
// read as Latin-1. Each letter of such a word is above ASCII. A correct Latin
// word mixes accents with ASCII letters. A word of 1 or 2 accents, as in
// "Þú", can be both, so it does not count. When no word of s counts, the first
// text of others with such a word decides.
func hasLegacyWords(s string, others ...string) bool {
	words := strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || r < utf8.RuneSelf && !unicode.IsLetter(r)
	})
	var legacy, latin int
	for _, word := range words {
		var ascii, high, letters int
		for _, r := range word {
			if r < utf8.RuneSelf {
				ascii++
				continue
			}
			high++
			if unicode.IsLetter(r) {
				letters++
			}
		}
		switch {
		case ascii > 0 && high > 0:
			latin++
		case high >= 3 && letters > 0:
			legacy++
		}
	}
	if legacy == 0 && latin == 0 && len(others) > 0 {
		return hasLegacyWords(others[0], others[1:]...)
	}
	// One typing error must not stop the repair of long lyrics.
	return legacy > latin
}
