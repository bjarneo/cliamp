package audioinfo

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// oggPage returns a page of 300 bytes of data. first marks the first page of
// its stream.
func oggPage(serial byte, first bool) []byte {
	page := make([]byte, 27+2+300)
	copy(page, "OggS")
	if first {
		page[5] = 2
	}
	page[14] = serial
	page[26], page[27], page[28] = 2, 255, 45
	return page
}

func TestChainedOgg(t *testing.T) {
	song := func(serial byte) []byte {
		return slices.Concat(oggPage(serial, true), slices.Repeat(oggPage(serial, false), 300))
	}
	for _, tt := range []struct {
		name string
		file []byte
		want bool
	}{
		{"1 song", song(1), false},
		{"2 songs", slices.Concat(song(1), song(2)), true},
		{"3 songs", slices.Concat(song(1), song(2), song(3)), true},
		{"2 songs and a tag", slices.Concat(song(1), song(2), make([]byte, 128)), true},
		{"1 song and a tag", slices.Concat(song(1), make([]byte, 128)), false},
		{"a short second song", slices.Concat(song(1), oggPage(2, true)), true},
		{"a video", slices.Concat(oggPage(1, true), oggPage(2, true), oggPage(2, false), oggPage(1, false), oggPage(2, false)), false},
		{"1 page", oggPage(1, true), false},
		{"cut in the first page", oggPage(1, true)[:100], false},
		{"cut in the header", oggPage(1, true)[:20], false},
		{"other format", make([]byte, 5000), false},
		{"empty", nil, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a.ogg")
			if err := os.WriteFile(path, tt.file, 0o600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if got := ChainedOgg(f); got != tt.want {
				t.Errorf("ChainedOgg = %v, want %v", got, tt.want)
			}
		})
	}
}
