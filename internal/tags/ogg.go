package tags

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"slices"

	"github.com/dhowden/tag"
)

// readOgg reads the tags of an Ogg Vorbis or Ogg Opus file. Its comments have
// the format of a FLAC comment block.
func readOgg(r io.Reader, pictures bool) (tag.Metadata, error) {
	packet, err := oggComments(r)
	if err != nil {
		return nil, err
	}
	b := flacReader{r: bytes.NewReader(packet), left: int64(len(packet))}
	if b.comments(pictures); b.err != nil {
		return nil, b.err
	}
	m, err := tag.ReadFLACTags(bytes.NewReader(append([]byte("fLaC\x84\x00\x00\x00"), b.block...)))
	if err != nil {
		return m, err
	}
	return withArtists(m, b.artists), nil
}

// oggComments returns the comments of the first Vorbis or Opus stream. They
// start on a page of their own, and pages of other streams can be between the
// pages of the comments.
func oggComments(r io.Reader) ([]byte, error) {
	var stream, comments []byte
	for {
		header := make([]byte, 27)
		if _, err := io.ReadFull(r, header); err != nil {
			return nil, err
		}
		if string(header[:4]) != "OggS" {
			return nil, errors.New("damaged Ogg page")
		}
		sizes := make([]byte, header[26])
		if _, err := io.ReadFull(r, sizes); err != nil {
			return nil, err
		}
		size := 0
		for _, s := range sizes {
			size += int(s)
		}
		page := make([]byte, size)
		if _, err := io.ReadFull(r, page); err != nil {
			return nil, err
		}
		serial := header[14:18]
		if stream == nil {
			for _, name := range []string{"\x03vorbis", "OpusTags"} {
				if start, ok := bytes.CutPrefix(page, []byte(name)); ok {
					stream, page = serial, start
				}
			}
		}
		if bytes.Equal(serial, stream) {
			comments = append(comments, page...)
			if slices.ContainsFunc(sizes, func(s byte) bool { return s < 255 }) {
				return comments, nil // The packet ends on this page.
			}
		} else if position := int64(binary.LittleEndian.Uint64(header[6:])); position > 0 {
			return nil, errors.New("no comments before the audio of the Ogg file")
		}
	}
}
