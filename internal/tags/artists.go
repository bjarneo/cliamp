package tags

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"

	"github.com/dhowden/tag"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

// allArtists is the metadata of a song by more than 1 artist.
type allArtists struct {
	tag.Metadata
	names string
}

func (m allArtists) Artist() string { return m.names }

// withArtists returns m with all names as its artist, such as "Queen, David
// Bowie". dhowden/tag keeps only the last name of a FLAC or Ogg file, and it
// writes the names of an MP3 or M4A file without a separator.
func withArtists(m tag.Metadata, names []string) tag.Metadata {
	seen := make(map[string]struct{}, len(names))
	var list []string
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		list = append(list, name)
	}
	if m == nil || len(names) < 2 || len(list) == 0 {
		return m
	}
	return allArtists{Metadata: m, names: strings.Join(list, ", ")}
}

// mp4Artists returns the names in the artist tag of an M4A file. Each name has a
// data atom of its own, and dhowden/tag returns the atoms after the first one as
// part of the text. The raw text holds each name preceded (except the first) by a
// 4-byte big-endian size, the 4-byte atom name "data", a 4-byte version/flags and
// a 4-byte locale. Empty names are kept so the caller can count all atoms.
func mp4Artists(raw map[string]any) []string {
	text, ok := raw["\xa9ART"].(string)
	if !ok || len(text) == 0 {
		return nil
	}
	var names []string
	pos := 0
	for pos < len(text) {
		end := nextDataAtom(text[pos:])
		if end < 0 {
			names = append(names, text[pos:])
			break
		}
		names = append(names, text[pos:pos+end])
		// Skip the size(4) + "data"(4) + version/flags(4) + locale(4) header.
		pos += end + 16
	}
	return names
}

// nextDataAtom returns the offset of the next 4-byte big-endian size field
// immediately followed by the 4-byte atom name "data", or -1 if none exists.
// The size field is decoded as a full 32-bit big-endian integer, so artist
// atoms larger than 127 bytes are accepted.
func nextDataAtom(s string) int {
	for i := 4; i+4 <= len(s); i++ {
		if s[i:i+4] == "data" {
			size := uint32(s[i-4])<<24 | uint32(s[i-3])<<16 | uint32(s[i-2])<<8 | uint32(s[i-1])
			// Sanity-check: size must cover the 8-byte atom header, the 8-byte
			// data-header (version/flags + locale), and at least 1 byte of text.
			if size >= 17 {
				return i - 4
			}
		}
	}
	return -1
}

// id3Artists returns the names in the artist frame of the ID3v2.3 or ID3v2.4 tag
// at the start of r. A NUL is between 2 names. The result is empty for the rare
// tags that need more than the frame sizes to find the frame.
func id3Artists(r io.ReadSeeker, size int64) []string {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil
	}
	b := flacReader{r: r, left: size}
	header := b.take(10)
	if b.err != nil || string(header[:3]) != "ID3" {
		return nil
	}
	version, extended, unsync := header[3], header[5]&0x40 != 0, header[5]&0x80 != 0
	if extended || unsync && version == 3 {
		return nil // The sizes of ID3v2.3 do not count the bytes that unsync adds.
	}
	b.left = min(b.left, int64(syncsafe(header[6:])))
	for {
		b.block = nil
		frame := b.take(10)
		if b.err != nil || frame[0] == 0 {
			return nil
		}
		length := binary.BigEndian.Uint32(frame[4:])
		if version == 4 {
			length = syncsafe(frame[4:])
		}
		if string(frame[:4]) != "TPE1" {
			b.skip(length)
			continue
		}
		text := b.take(length)
		if b.err != nil || len(text) == 0 || frame[9]&^(2|0x08|0x80) != 0 {
			return nil // The frame is damaged, compressed or encrypted.
		}
		if unsync || frame[9]&2 != 0 {
			text = bytes.ReplaceAll(text, []byte{0xff, 0}, []byte{0xff})
		}
		names := strings.Split(id3Text(text[0], text[1:]), "\x00")
		for i := range names {
			names[i] = strings.TrimPrefix(names[i], "\ufeff") // Each name can have a byte order mark.
		}
		return names
	}
}

// syncsafe returns the number in b, which has 7 bits in each byte.
func syncsafe(b []byte) uint32 {
	return uint32(b[0])<<21 | uint32(b[1])<<14 | uint32(b[2])<<7 | uint32(b[3])
}

// id3Text decodes text by the encoding byte of its ID3v2 frame.
func id3Text(kind byte, text []byte) string {
	var from encoding.Encoding = charmap.ISO8859_1
	switch kind {
	case 1:
		from = unicode.UTF16(unicode.LittleEndian, unicode.UseBOM)
	case 2:
		from = unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM)
	case 3:
		return string(text)
	}
	decoded, _ := from.NewDecoder().Bytes(text)
	return string(decoded)
}
