package playlist

import (
	"encoding/binary"
	"os"
	"path/filepath"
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

// id3Tag returns an ID3v2.3 tag with the text frames in id, value pairs. Each
// frame has the mark for Latin-1.
func id3Tag(frames ...string) []byte {
	var body []byte
	for i := 0; i+1 < len(frames); i += 2 {
		body = append(body, frames[i]...)
		body = binary.BigEndian.AppendUint32(body, uint32(1+len(frames[i+1])))
		body = append(body, 0, 0, 0)
		body = append(body, frames[i+1]...)
	}
	size := len(body)
	return append([]byte{'I', 'D', '3', 3, 0, 0, byte(size >> 21), byte(size >> 14 & 0x7f), byte(size >> 7 & 0x7f), byte(size & 0x7f)}, body...)
}

// A name of only short words can be correct or damaged. The other names of the
// file decide.
func TestDecodeText(t *testing.T) {
	for _, tt := range []struct {
		name, raw, want string
	}{
		{"empty", "", ""},
		{"ASCII", "Daft Punk - Aerodynamic", "Daft Punk - Aerodynamic"},
		{"UTF-8", "Björk – Jóga", "Björk – Jóga"},
		{"UTF-8 cut inside a character", "Björk – J\xc3", "Björk – J"},
		{"Latin-1", "Beyonc\xe9 - D\xe9j\xe0 Vu", "Beyoncé - Déjà Vu"},
		{"Latin-1 at the end", "Beyonc\xe9", "Beyoncé"},
		{"Windows-1252", "Guns N\x92 Roses \x96 Don\x92t Cry", "Guns N’ Roses – Don’t Cry"},
		{"Windows-1251", "\xca\xe8\xed\xee - \xc3\xf0\xf3\xef\xef\xe0 \xea\xf0\xee\xe2\xe8", "Кино - Группа крови"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := DecodeText(tt.raw); got != tt.want {
				t.Errorf("DecodeText(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestReadTagsShortNames(t *testing.T) {
	tests := []struct {
		name                 string
		codePage             *charmap.Charmap
		title, artist, album string
	}{
		{"damaged artist", charmap.Windows1251, "Полковнику никто не пишет", "Би-2", "Би-2"},
		{"damaged title", charmap.Windows1251, "Ты и я", "Земфира", "Вендетта"},
		{"only the album is clear", charmap.Windows1251, "Мы", "Би-2", "Молоко"},
		{"correct title", charmap.ISO8859_1, "Þú", "Björk", "Debut"},
		{"correct title and artist", charmap.ISO8859_1, "Ó", "Þú", "Með suð í eyrum við spilum endalaust"},
		{"no name is clear", charmap.ISO8859_1, "Þú", "Öö", "Ó"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			encode := func(s string) string {
				raw, err := tt.codePage.NewEncoder().String(s)
				if err != nil {
					t.Fatal(err)
				}
				return raw
			}
			title, artist, album := encode(tt.title), encode(tt.artist), encode(tt.album)
			for name, data := range map[string][]byte{
				"song.mp3": id3Tag("TIT2", title, "TPE1", artist, "TALB", album),
				"song.wav": wavFile(infoList("INFO", "INAM", title, "IART", artist, "IPRD", album)),
			} {
				path := filepath.Join(t.TempDir(), name)
				if err := os.WriteFile(path, data, 0o644); err != nil {
					t.Fatal(err)
				}
				got := TrackFromPath(path)
				if got.Title != tt.title || got.Artist != tt.artist || got.Album != tt.album {
					t.Errorf("%s: title %q, artist %q, album %q, want %q, %q, %q", name, got.Title, got.Artist, got.Album, tt.title, tt.artist, tt.album)
				}
			}
		})
	}
}
