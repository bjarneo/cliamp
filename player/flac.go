package player

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/flac"
)

// flacHeaderSize is the size of the signature and the STREAMINFO block, which
// start each FLAC file.
const flacHeaderSize = 4 + 4 + 34

// flacFixedBits selects the bits of a frame header that are the same in each
// frame of a file: the sync code, the block size strategy, the sample rate and
// the sample size.
const flacFixedBits = 0xffff0f0f

// flacDecoder plays a local FLAC file and does its own seek. The FLAC library
// decodes the whole file for the first seek in a file without a seek table.
// When 1 frame of that file does not decode, its seek fails and moves the
// position.
type flacDecoder struct {
	beep.StreamSeekCloser // decodes from a frame of file
	file                  *os.File
	header                []byte // starts each new decoder
	start                 int64  // offset of the first frame
	fixed                 uint32 // flacFixedBits of the first frame
}

func decodeFLAC(rc io.ReadCloser) (beep.StreamSeekCloser, beep.Format, error) {
	s, format, err := flac.Decode(rc)
	if err != nil {
		return nil, beep.Format{}, err
	}
	if file, ok := rc.(*os.File); ok {
		d := &flacDecoder{StreamSeekCloser: s, file: file}
		if err := d.readHeader(); err == nil {
			return d, format, nil
		}
	}
	return s, format, nil
}

// readHeader reads STREAMINFO and finds the first frame.
func (d *flacDecoder) readHeader() error {
	d.header = make([]byte, flacHeaderSize)
	if _, err := d.file.ReadAt(d.header, 0); err != nil {
		return err
	}
	if !bytes.HasPrefix(d.header, []byte("fLaC")) {
		return errors.New("no signature")
	}
	d.header[4] |= 0x80 // no metadata block follows in a new decoder

	var buf [4]byte
	d.start = 4
	for last := false; !last; {
		if _, err := d.file.ReadAt(buf[:], d.start); err != nil {
			return err
		}
		last = buf[0]&0x80 != 0
		d.start += 4 + int64(binary.BigEndian.Uint32(buf[:])&0xffffff)
	}
	if _, err := d.file.ReadAt(buf[:], d.start); err != nil {
		return err
	}
	if buf[0] != 0xff || buf[1]&^1 != 0xf8 {
		return errors.New("no frame after the metadata")
	}
	d.fixed = binary.BigEndian.Uint32(buf[:]) & flacFixedBits
	return nil
}

// Seek moves playback to sample p. When p is in a damaged part of the file,
// playback moves to the next intact frame. When Seek fails, playback continues
// where it was.
func (d *flacDecoder) Seek(p int) error {
	target, after, err := d.find(p)
	if err != nil {
		return fmt.Errorf("flac: %w", err)
	}
	if target == nil || !streamTo(target, p) {
		// A file that was cut without a new encode starts at a position above
		// 0, so p can also be before its first frame.
		target = after
	}
	if target == nil {
		return errors.New("flac: the position is after the end of the audio")
	}
	d.StreamSeekCloser = target
	return nil
}

// streamTo reads s up to sample p. It returns false when s ends before p.
func streamTo(s beep.StreamSeekCloser, p int) bool {
	buf := make([][2]float64, 1024)
	for left := p - s.Position(); left > 0; {
		n, ok := s.Stream(buf[:min(left, len(buf))])
		if !ok {
			return false
		}
		left -= n
	}
	return true
}

// find returns a decoder at the last intact frame that starts at or before
// sample p, and a decoder at the next intact frame. Each is nil when the file
// has no such frame.
//
// Each frame holds its position, so find halves the part of the file that can
// hold the border between the 2 frames until nothing is left of it.
func (d *flacDecoder) find(p int) (before, after beep.StreamSeekCloser, err error) {
	info, err := d.file.Stat()
	if err != nil {
		return nil, nil, err
	}
	for lo, hi := d.start, info.Size(); lo < hi; {
		mid := lo + (hi-lo)/2
		s, at, err := d.frameFrom(mid, hi)
		switch {
		case err != nil:
			return nil, nil, err
		case s == nil:
			hi = mid
		case s.Position() > p:
			after, hi = s, mid
		default:
			before, lo = s, at+1
		}
	}
	return before, after, nil
}

// frameFrom returns a decoder at the first intact frame that starts in the
// bytes from off to end, and the offset of that frame. The decoder is nil when
// there is no such frame.
func (d *flacDecoder) frameFrom(off, end int64) (beep.StreamSeekCloser, int64, error) {
	buf := make([]byte, 32<<10)
	for off < end {
		n, err := d.file.ReadAt(buf, off)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, 0, err
		}
		n -= 3 // each place needs 4 bytes
		if n <= 0 {
			break
		}
		for i := range int(min(int64(n), end-off)) {
			if binary.BigEndian.Uint32(buf[i:])&flacFixedBits != d.fixed {
				continue
			}
			// The audio data can hold the same bits. Only a frame has the
			// correct checksums.
			at := off + int64(i)
			r := io.MultiReader(bytes.NewReader(d.header), io.NewSectionReader(d.file, at, math.MaxInt64-at))
			if s, _, err := flac.Decode(r); err == nil {
				return s, at, nil
			}
		}
		off += int64(n)
	}
	return nil, 0, nil
}

func (d *flacDecoder) Close() error { return d.file.Close() }
