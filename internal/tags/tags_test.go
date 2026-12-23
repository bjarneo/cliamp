package tags

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"io"
	"runtime"
	"slices"
	"testing"
)

// block returns a FLAC metadata block. size is the size in its header.
func block(kind byte, size int, data []byte) []byte {
	return append([]byte{kind, byte(size >> 16), byte(size >> 8), byte(size)}, data...)
}

// comments returns the data of a Vorbis comment block.
func comments(list ...string) []byte {
	data := append(binary.LittleEndian.AppendUint32(nil, 3), "enc"...)
	data = binary.LittleEndian.AppendUint32(data, uint32(len(list)))
	for _, c := range list {
		data = append(binary.LittleEndian.AppendUint32(data, uint32(len(c))), c...)
	}
	return data
}

// picture returns the data of a picture block that names size as the size of
// its image.
func picture(size uint32, image string) []byte {
	data := []byte{0, 0, 0, 3, 0, 0, 0, 10}
	data = append(data, "image/jpeg\x00\x00\x00\x05cover"...)
	data = append(data, make([]byte, 16)...)
	return append(binary.BigEndian.AppendUint32(data, size), image...)
}

func flac(blocks ...[]byte) []byte {
	return append([]byte("fLaC"), slices.Concat(blocks...)...)
}

func TestReadFLAC(t *testing.T) {
	const last, damaged = 0x80, 0xfffffff0
	info := block(0, 34, make([]byte, 34))
	song := comments("TITLE=Song", "ARTIST=Artist")
	cover := picture(5, "image")
	asComment := func(data []byte) string {
		return "METADATA_BLOCK_PICTURE=" + base64.StdEncoding.EncodeToString(data)
	}
	tests := []struct {
		name  string
		file  []byte
		cover bool
	}{
		{"cover after the comments", flac(info, block(4, len(song), song), block(6|last, len(cover), cover)), true},
		{"cover before the comments", flac(info, block(6, len(cover), cover), block(1, 9, make([]byte, 9)), block(4|last, len(song), song)), true},
		{"no cover", flac(info, block(4|last, len(song), song)), false},
		{"damaged cover size", flac(info, block(4, len(song), song), block(6|last, 60, picture(damaged, "image"))), false},
		{"damaged MIME type size", flac(info, block(4, len(song), song), block(6|last, 60, []byte{0, 0, 0, 3, 0xff, 0xff, 0xff, 0xf0, 1})), false},
		{"cut in the cover", flac(info, block(4, len(song), song), block(6|last, len(cover), cover[:20])), false},
		{"cut before the last block", flac(info, block(4, len(song), song)), false},
		{"wrong sizes in the headers", flac(info, block(4, 7, song), block(6|last, 0, cover)), true},
		{"cover in a comment", flac(info, block(4|last, 0, comments("TITLE=Song", "ARTIST=Artist", asComment(cover)))), true},
		{"damaged cover in a comment", flac(info, block(4|last, 0, comments("TITLE=Song", asComment(picture(damaged, "image")), "ARTIST=Artist"))), false},
		{"cover comment that is not base64", flac(info, block(4|last, 0, comments("metadata_block_picture=?", "TITLE=Song", "ARTIST=Artist"))), false},
	}
	for _, tt := range tests {
		for _, pictures := range []bool{true, false} {
			t.Run(tt.name, func(t *testing.T) {
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				m, err := Read(bytes.NewReader(tt.file), pictures)
				runtime.ReadMemStats(&after)
				if err != nil {
					t.Fatal(err)
				}
				if m.Title() != "Song" || m.Artist() != "Artist" {
					t.Errorf("title, artist = %q, %q, want Song, Artist", m.Title(), m.Artist())
				}
				if got := m.Picture() != nil; got != (tt.cover && pictures) {
					t.Errorf("cover = %v with pictures %v", got, pictures)
				} else if got && string(m.Picture().Data) != "image" {
					t.Errorf("image = %q", m.Picture().Data)
				}
				if n := after.TotalAlloc - before.TotalAlloc; n > 64<<20 {
					t.Errorf("Read allocated %d bytes for a file of %d bytes", n, len(tt.file))
				}
			})
		}
	}
}

// oggPages returns the pages of an Ogg stream with packet at position.
func oggPages(stream byte, position uint64, packet []byte) []byte {
	var out []byte
	for ended := false; !ended; {
		size := min(len(packet), 255*255)
		sizes := slices.Repeat([]byte{255}, size/255)
		if ended = size < 255*255; ended {
			sizes = append(sizes, byte(size%255))
		}
		page := append([]byte("OggS\x00\x00"), binary.LittleEndian.AppendUint64(nil, position)...)
		page = append(page, stream, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, byte(len(sizes)))
		out = slices.Concat(out, page, sizes, packet[:size])
		packet = packet[size:]
	}
	return out
}

func TestReadOgg(t *testing.T) {
	packet := func(name string, list ...string) []byte { return append([]byte(name), comments(list...)...) }
	cover := func(size uint32, image string) string {
		return "METADATA_BLOCK_PICTURE=" + base64.StdEncoding.EncodeToString(picture(size, image))
	}
	image := string(make([]byte, 100_000))
	long := oggPages(1, 0, packet("\x03vorbis", cover(100_000, image), "TITLE=Song", "ARTIST=Artist"))
	first := len(long) - len(long)%(27+255+255*255) // the pages before the last one
	video := oggPages(2, 0, []byte("\x81theora"))
	audio := oggPages(1, 960, make([]byte, 1000))
	tests := []struct {
		name  string
		file  []byte
		image string
		fails bool
	}{
		{"Vorbis", slices.Concat(oggPages(1, 0, []byte("\x01vorbis")), oggPages(1, 0, packet("\x03vorbis", "TITLE=Song", "ARTIST=Artist")), audio), "", false},
		{"Opus", slices.Concat(oggPages(1, 0, []byte("OpusHead")), oggPages(1, 0, packet("OpusTags", "TITLE=Song", "ARTIST=Artist")), audio), "", false},
		{"cover", slices.Concat(oggPages(1, 0, packet("OpusTags", "TITLE=Song", cover(5, "image"), "ARTIST=Artist")), audio), "image", false},
		{"cover on 3 pages", slices.Concat(long, audio), image, false},
		{"other stream between the pages", slices.Concat(video, long[:first], video, long[first:], audio), image, false},
		{"damaged cover size", slices.Concat(oggPages(1, 0, packet("OpusTags", "TITLE=Song", cover(0xfffffff0, "image"), "ARTIST=Artist")), audio), "", false},
		{"no comments", slices.Concat(oggPages(1, 0, []byte("\x7fFLAC")), audio, long), "", true},
		{"cut in the comments", long[:first], "", true},
		{"damaged page", slices.Concat(long[:first], []byte("OggX"), long[first+4:]), "", true},
		{"damaged comment size", oggPages(1, 0, []byte("OpusTags\xff\xff\xff\xf0enc")), "", true},
	}
	for _, tt := range tests {
		for _, pictures := range []bool{true, false} {
			t.Run(tt.name, func(t *testing.T) {
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				m, err := Read(bytes.NewReader(tt.file), pictures)
				runtime.ReadMemStats(&after)
				if n := after.TotalAlloc - before.TotalAlloc; n > 64<<20 {
					t.Errorf("Read allocated %d bytes for a file of %d bytes", n, len(tt.file))
				}
				if (err != nil) != tt.fails {
					t.Fatalf("Read error = %v, want an error: %v", err, tt.fails)
				}
				if tt.fails {
					return
				}
				if m.Title() != "Song" || m.Artist() != "Artist" {
					t.Errorf("title, artist = %q, %q, want Song, Artist", m.Title(), m.Artist())
				}
				var got string
				if m.Picture() != nil {
					got = string(m.Picture().Data)
				}
				if want := tt.image; got != want && pictures || got != "" && !pictures {
					t.Errorf("image of %d bytes with pictures %v, want %d bytes", len(got), pictures, len(want))
				}
			})
		}
	}
}

// countReader counts the bytes that Read takes.
type countReader struct {
	io.ReadSeeker
	n int
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.ReadSeeker.Read(p)
	c.n += n
	return n, err
}

// A scan does not use the covers, so Read must not read them.
func TestReadSkipsFLACPictures(t *testing.T) {
	cover := picture(1<<20, string(make([]byte, 1<<20)))
	song := comments("TITLE=Song")
	r := &countReader{ReadSeeker: bytes.NewReader(flac(block(6, len(cover), cover), block(4|0x80, len(song), song)))}
	m, err := Read(r, false)
	if err != nil || m.Title() != "Song" {
		t.Fatalf("Read = %v, %v, want the title Song", m, err)
	}
	if r.n > 1000 {
		t.Errorf("Read took %d bytes, want no image", r.n)
	}
}

// atom returns an M4A atom.
func atom(name string, parts ...[]byte) []byte {
	data := slices.Concat(parts...)
	return slices.Concat(binary.BigEndian.AppendUint32(nil, uint32(8+len(data))), []byte(name), data)
}

// dhowden/tag panics for a tag that holds a value of another type than its name
// asks for. Read leaves such a tag out and keeps the others.
func TestReadM4AWrongType(t *testing.T) {
	const text, jpeg, png, number = 1, 13, 14, 21
	value := func(name string, kind byte, data string) []byte {
		return atom(name, atom("data", []byte{0, 0, 0, kind, 0, 0, 0, 0}, []byte(data)))
	}
	tests := map[string][]byte{
		"number as the title":        value("\xa9nam", number, "\x05"),
		"JPEG as the title":          value("\xa9nam", jpeg, "image"),
		"PNG as the album":           value("\xa9alb", png, "image"),
		"number as the album artist": value("aART", number, "\x05"),
		"number as the lyrics":       value("\xa9lyr", number, "\x05"),
		"text as the number of tracks": atom("----", atom("mean", []byte("\x00\x00\x00\x00com.apple.iTunes")),
			atom("name", []byte("\x00\x00\x00\x00trkn_count")), atom("data", []byte("\x00\x00\x00\x01\x00\x00\x00\x0012"))),
	}
	for name, wrong := range tests {
		t.Run(name, func(t *testing.T) {
			list := atom("ilst", wrong, value("\xa9ART", text, "Artist"))
			file := slices.Concat(atom("ftyp", []byte("M4A ")), atom("moov", atom("udta", atom("meta", make([]byte, 4), list))))
			m, err := Read(bytes.NewReader(file), true)
			if err != nil {
				t.Fatal(err)
			}
			_, tracks := m.Track()
			if others := m.Title() + m.Album() + m.AlbumArtist() + m.Lyrics(); m.Artist() != "Artist" || others != "" || tracks != 0 {
				t.Errorf("artist = %q, other tags = %q, %d tracks, want only the artist", m.Artist(), others, tracks)
			}
		})
	}
}

// Read gives other formats to dhowden/tag from their start.
func TestReadOtherFormats(t *testing.T) {
	r := bytes.NewReader([]byte("ID3\x03\x00\x00\x00\x00\x00\x0fTIT2\x00\x00\x00\x05\x00\x00\x00Song"))
	if _, err := r.Seek(5, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if m, err := Read(r, false); err != nil || m.Title() != "Song" {
		t.Errorf("Read = %v, %v, want the title Song", m, err)
	}
	if m, err := Read(bytes.NewReader(nil), false); err == nil {
		t.Errorf("Read of an empty file = %v, want an error", m)
	}
}
