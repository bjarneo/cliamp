// Package tags reads the tags of an audio file with dhowden/tag.
package tags

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"io"
	"maps"
	"strings"

	"github.com/dhowden/tag"
)

// Read reads the tags of the audio file r from its start. Without pictures, it
// does not read the images of a FLAC file.
//
// For FLAC and Ogg, dhowden/tag allocates the image size that a picture block
// names, up to 4 GB, before it reads the image. Go cannot recover when the
// system refuses that memory. Read thus copies the tag blocks and checks each
// size against the size of the file.
func Read(r io.ReadSeeker, pictures bool) (tag.Metadata, error) {
	size, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	b := flacReader{r: r, left: size}
	magic := string(b.take(4))
	if magic == "fLaC" {
		m, err := tag.ReadFLACTags(bytes.NewReader(b.tagBlocks(pictures)))
		return withArtists(m, b.artists), err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if magic == "OggS" {
		return readOgg(r, pictures)
	}
	m, err := tag.ReadFrom(r)
	if err != nil {
		return m, err
	}
	switch m.Format() {
	case tag.MP4:
		maps.DeleteFunc(m.Raw(), wrongType)
		return withArtists(m, mp4Artists(m.Raw())), nil
	case tag.ID3v2_3, tag.ID3v2_4:
		return withArtists(m, id3Artists(r, size)), nil
	}
	return m, nil
}

// wrongType reports whether an M4A tag holds a value of another type than its
// name asks for, such as a number as the title. dhowden/tag panics when it
// returns such a tag.
func wrongType(name string, value any) bool {
	_, text := value.(string)
	if name == "trkn_count" || name == "disk_count" {
		return text // A custom tag can have this name.
	}
	return !text && (strings.HasPrefix(name, "\xa9") || name == "aART")
}

// flacReader reads the parts of a FLAC metadata block and keeps them in block.
// The sizes inside a comment or picture block count, not the size in its header,
// because some taggers write a wrong header. dhowden/tag has the same rule.
type flacReader struct {
	r     io.ReadSeeker
	left  int64 // bytes from the position of r to the end of the file
	block []byte
	err   error

	artists []string // the values of the ARTIST comments
}

// tagBlocks returns a FLAC stream with the comment and picture blocks up to the
// first damaged block.
func (b *flacReader) tagBlocks(pictures bool) []byte {
	out := []byte("fLaC")
	for last := false; !last; {
		b.block = nil
		header := b.take(4)
		if b.err != nil {
			break
		}
		last, header[0] = header[0]&0x80 != 0, header[0]&0x7f
		switch size := binary.BigEndian.Uint32(header) & 0xffffff; header[0] {
		case 4:
			b.comments(pictures)
		case 6:
			b.picture(pictures)
		default:
			b.skip(size)
		}
		if b.err == nil {
			out = append(out, b.block...)
		}
	}
	return append(out, 0x81, 0, 0, 0) // An empty padding block ends the stream.
}

func (b *flacReader) comments(pictures bool) {
	var artists []string
	b.take(b.size(binary.LittleEndian)) // the name of the encoder
	for n := b.size(binary.LittleEndian); n > 0 && b.err == nil; n-- {
		comment := b.take(b.size(binary.LittleEndian))
		name, value, _ := strings.Cut(string(comment), "=")
		if strings.EqualFold(name, "metadata_block_picture") && !(pictures && validPicture(value)) {
			comment[0] = '_' // dhowden/tag does not read a comment with this name.
		}
		if strings.EqualFold(name, "artist") {
			artists = append(artists, value)
		}
	}
	if b.err == nil { // tagBlocks drops a damaged block.
		b.artists = append(b.artists, artists...)
	}
}

// validPicture reports whether text holds a complete picture block.
func validPicture(text string) bool {
	data, err := base64.StdEncoding.DecodeString(text)
	b := flacReader{r: bytes.NewReader(data), left: int64(len(data))}
	b.picture(true)
	return err == nil && b.err == nil
}

func (b *flacReader) picture(keep bool) {
	b.take(4)                        // the type of the picture
	b.take(b.size(binary.BigEndian)) // the MIME type
	b.take(b.size(binary.BigEndian)) // the description
	b.take(16)                       // the width, the height and the colors
	if image := b.size(binary.BigEndian); keep {
		b.take(image)
	} else {
		b.skip(image)
	}
}

// size reads the size of the next part.
func (b *flacReader) size(order binary.ByteOrder) uint32 {
	if n := b.take(4); b.err == nil {
		return order.Uint32(n)
	}
	return 0
}

// take adds the next n bytes to block and returns them.
func (b *flacReader) take(n uint32) []byte {
	if !b.has(n) {
		return nil
	}
	start := len(b.block)
	b.block = append(b.block, make([]byte, n)...)
	_, b.err = io.ReadFull(b.r, b.block[start:])
	return b.block[start:]
}

// skip moves past the next n bytes and drops block.
func (b *flacReader) skip(n uint32) {
	if b.has(n) {
		b.block = nil
		_, b.err = b.r.Seek(int64(n), io.SeekCurrent)
	}
}

// has reports whether the file holds n more bytes. It counts them as read.
func (b *flacReader) has(n uint32) bool {
	if b.err == nil && int64(n) > b.left {
		b.err = io.ErrUnexpectedEOF
	}
	b.left -= int64(n)
	return b.err == nil
}
