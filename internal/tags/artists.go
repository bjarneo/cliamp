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
	if m == nil || len(names) < 2 {
		return m
	}
	seen := make(map[string]struct{}, len(names))
	list := make([]string, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		list = append(list, name)
	}
	if len(list) == 0 {
		return m
	}
	return allArtists{Metadata: m, names: strings.Join(list, ", ")}
}

// mp4Artists returns the names in the artist tag of an M4A file. Each name has a
// data atom of its own, and dhowden/tag returns the atoms after the first one as
// part of the text.
func mp4Artists(raw map[string]any) []string {
	const next = "data\x00\x00\x00\x01" // follows the size of an atom with text
	var names []string
	text, _ := raw["\xa9ART"].(string)
	if text == "" {
		text, _ = raw["\xa9art"].(string) // Some files have this name.
	}
	for {
		i := strings.Index(text, next)
		if i < 4 || len(text) < i+len(next)+4 {
			return append(names, text)
		}
		names = append(names, text[:i-4])
		text = text[i+len(next)+4:] // after the language of the text
	}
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
		if b.err != nil || len(text) == 0 || frame[9]&^2 != 0 {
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
