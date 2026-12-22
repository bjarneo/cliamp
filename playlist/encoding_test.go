package playlist

import (
	"testing"

	"golang.org/x/text/encoding/charmap"
)

func TestSanitizeTagCleanString(t *testing.T) {
	// Regular ASCII/Latin text should pass through unchanged
	got := sanitizeTag("Hello World")
	if got != "Hello World" {
		t.Errorf("sanitizeTag(%q) = %q, want unchanged", "Hello World", got)
	}
}

func TestSanitizeTagEmpty(t *testing.T) {
	if got := sanitizeTag(""); got != "" {
		t.Errorf("sanitizeTag empty = %q, want empty", got)
	}
}

func TestSanitizeTagLowDensityAccents(t *testing.T) {
	// French/German text with a few accented chars (< 1/3 high) should pass through
	input := "Beyonce feat. Jay-Z"
	got := sanitizeTag(input)
	if got != input {
		t.Errorf("sanitizeTag(%q) = %q, want unchanged", input, got)
	}
}

func TestSanitizeTagDoubleDecodedUTF8(t *testing.T) {
	// Simulate double-decoded UTF-8: the original UTF-8 bytes for "café"
	// (63 61 66 c3 a9) interpreted as Latin-1 produce: c a f Ã ©
	// The raw bytes c3 a9 are valid UTF-8 for 'é', so sanitizeTag should recover "café".
	input := "caf\u00c3\u00a9" // c a f U+00C3 U+00A9 (Latin-1 decode of UTF-8 "é")
	got := sanitizeTag(input)
	if got != "café" {
		t.Errorf("sanitizeTag(%q) = %q, want %q", input, got, "café")
	}
}

func TestSanitizeTagHighUnicode(t *testing.T) {
	// If the string contains runes > U+00FF, it can't be simple mojibake
	input := "日本語テスト"
	got := sanitizeTag(input)
	if got != input {
		t.Errorf("sanitizeTag(%q) = %q, want unchanged", input, got)
	}
}

// Short names in Latin scripts have many accents for their length.
func TestSanitizeTagKeepsCorrectNames(t *testing.T) {
	names := []string{
		"MØ", "Zoé", "Céu", "Tiê", "Más", "Olé", "Tú", "Röd", "Açaí", "Guè", "Döndüm", "Ömrüm", "Ahí",
		"Tété", "Été 67", "DÖF", "Ásdís", "MÍA", "¡Tré!", "Aït", "Él", "Così", "Där", "Åh",
		"Hääyöaie", "Öö ja päev", "Þú Og Ég", "Þú", "Öö", "Ó", "÷", "×", "°°°", "···", "«\u00a0À\u00a0»",
		"Björk", "Beyoncé", "Sigur Rós", "Édith Piaf", "Motörhead",
	}
	for _, name := range names {
		if got := sanitizeTag(name); got != name {
			t.Errorf("sanitizeTag(%q) = %q, want unchanged", name, got)
		}
	}
	if got := TrackFromFilename("/music/Tú.mp3").Title; got != "Tú" {
		t.Errorf("title from the file name Tú.mp3 = %q, want Tú", got)
	}
}

func TestSanitizeTagRepairsLegacyText(t *testing.T) {
	tests := []struct {
		codePage *charmap.Charmap
		texts    []string
	}{
		{charmap.Windows1251, []string{
			"Кино", "Группа крови", "Нет", "Чиж & Co", "Noize MC - Выдыхай", "01 - Кино - Звезда", "«Кино»",
			// The word "cнег" starts with a Latin c, a common typing error.
			"За окном идёт дождь\nи на улице темно\nа потом пошёл cнег",
		}},
		{charmap.Windows1255, []string{"שלום", "עברית", "אני", "שיר לשלום"}},
		{charmap.Windows1256, []string{"فيروز", "عمرو دياب", "نور"}},
		{charmap.Windows874, []string{"เพลง", "คาราบาว", "ลาบานูน"}},
	}
	for _, tt := range tests {
		for _, text := range tt.texts {
			raw, err := tt.codePage.NewEncoder().String(text)
			if err != nil {
				t.Fatal(err)
			}
			damaged, err := charmap.ISO8859_1.NewDecoder().String(raw)
			if err != nil {
				t.Fatal(err)
			}
			if got := sanitizeTag(damaged); got != text {
				t.Errorf("%s: sanitizeTag(%q) = %q, want %q", tt.codePage, damaged, got, text)
			}
		}
	}
}
