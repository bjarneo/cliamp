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

// flacMaxFrame limits the bytes of 1 frame, because the FLAC library reads a
// lost part of zeros as 1 value. The largest frame, with 65535 samples in 8
// channels of 32 bits, needs 2 MiB. It is a variable so that tests can lower it.
var flacMaxFrame = 3 << 20

// flacReadFrames is the size of 1 read from the FLAC library. When a frame does
// not decode, the library also drops the samples before it in the same read.
const flacReadFrames = 512

// flacMaxSkips limits the damaged parts that 1 call of Stream passes, because a
// seek and a close wait for it.
const flacMaxSkips = 4

// flacDecoder plays a FLAC source. It counts its position, because the FLAC
// library reports the end of the track after an error.
//
// In a local file it also passes damaged frames and does its own seek. The
// library decodes the whole file for the first seek in a file without a seek
// table. When 1 frame of that file does not decode, its seek fails and moves
// the position.
type flacDecoder struct {
	beep.StreamSeekCloser // decodes from a frame of source
	source                io.Closer
	pos                   int

	file   *os.File // nil when source is not a local file
	header []byte   // starts each new decoder
	start  int64    // offset of the first frame
	fixed  uint32   // flacFixedBits of the first frame
}

func decodeFLAC(rc io.ReadCloser) (beep.StreamSeekCloser, beep.Format, error) {
	s, format, err := flac.Decode(rc)
	if err != nil {
		return nil, beep.Format{}, err
	}
	d := &flacDecoder{StreamSeekCloser: s, source: rc, pos: s.Position()}
	if file, ok := rc.(*os.File); ok && d.readHeader(file) == nil {
		d.file = file
		if first, err := d.decoderAt(d.start); err == nil {
			d.StreamSeekCloser = first
		}
	}
	return d, format, nil
}

// readHeader reads STREAMINFO and finds the first frame.
func (d *flacDecoder) readHeader(file *os.File) error {
	d.header = make([]byte, flacHeaderSize)
	if _, err := file.ReadAt(d.header, 0); err != nil {
		return err
	}
	if bytes.HasPrefix(d.header, []byte("ID3")) {
		d.start = int64(id3v2TagSize(d.header))
		if _, err := file.ReadAt(d.header, d.start); err != nil {
			return err
		}
	}
	if !bytes.HasPrefix(d.header, []byte("fLaC")) {
		return errors.New("no signature")
	}
	d.header[4] |= 0x80 // no metadata block follows in a new decoder

	var buf [4]byte
	d.start += 4
	for last := false; !last; {
		if _, err := file.ReadAt(buf[:], d.start); err != nil {
			return err
		}
		last = buf[0]&0x80 != 0
		d.start += 4 + int64(binary.BigEndian.Uint32(buf[:])&0xffffff)
	}
	if _, err := file.ReadAt(buf[:], d.start); err != nil {
		return err
	}
	if buf[0] != 0xff || buf[1]&^1 != 0xf8 {
		return errors.New("no frame after the metadata")
	}
	d.fixed = binary.BigEndian.Uint32(buf[:]) & flacFixedBits
	return nil
}

// Stream decodes the next samples. After a damaged part of a local file, it
// continues with the next intact frame.
func (d *flacDecoder) Stream(samples [][2]float64) (int, bool) {
	n, skips := 0, 0
	for n < len(samples) {
		sn, ok := d.StreamSeekCloser.Stream(samples[n:min(n+flacReadFrames, len(samples))])
		n += sn
		d.pos += sn
		if ok {
			continue
		}
		if skips == flacMaxSkips || !d.skipDamage() {
			break
		}
		skips++
	}
	return n, n > 0 || len(samples) == 0
}

// skipDamage moves to the next intact frame of a local file after an error. It
// returns false when there is no error or no such frame.
func (d *flacDecoder) skipDamage() bool {
	if d.file == nil || d.Err() == nil {
		return false
	}
	_, next, err := d.find(d.pos)
	if err != nil || next == nil {
		return false
	}
	d.StreamSeekCloser, d.pos = next, next.Position()
	return true
}

func (d *flacDecoder) Position() int { return d.pos }

// Seek moves playback to sample p. When p is in a damaged part of the file,
// playback moves to the next intact frame. When Seek fails, playback continues
// where it was.
func (d *flacDecoder) Seek(p int) error {
	if d.file == nil {
		return errors.New("flac: the source cannot seek")
	}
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
	d.StreamSeekCloser, d.pos = target, target.Position()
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
	damaged := make(map[int64]bool)
	for lo, hi := d.start, info.Size(); lo < hi; {
		mid := lo + (hi-lo)/2
		s, at, err := d.frameFrom(mid, hi, damaged)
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
// there is no such frame. damaged keeps the offsets that do not decode, because
// the search comes to the frame before a lost part many times.
func (d *flacDecoder) frameFrom(off, end int64, damaged map[int64]bool) (beep.StreamSeekCloser, int64, error) {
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
			if damaged[at] {
				continue
			}
			if s, err := d.decoderAt(at); err == nil {
				return s, at, nil
			}
			damaged[at] = true
		}
		off += int64(n)
	}
	return nil, 0, nil
}

// decoderAt returns a decoder at the frame that starts at offset at.
func (d *flacDecoder) decoderAt(at int64) (beep.StreamSeekCloser, error) {
	data := &flacData{io.NewSectionReader(d.file, at, math.MaxInt64-at), flacMaxFrame}
	s, _, err := flac.Decode(io.MultiReader(bytes.NewReader(d.header), data))
	if err != nil {
		return nil, err
	}
	return &flacFrames{s, data}, nil
}

// flacFrames is a decoder of the FLAC library that reads a limited number of
// bytes for each call.
type flacFrames struct {
	beep.StreamSeekCloser
	data *flacData
}

func (f *flacFrames) Stream(samples [][2]float64) (int, bool) {
	f.data.left = flacMaxFrame
	return f.StreamSeekCloser.Stream(samples)
}

// flacData is the input of flacFrames. It fails when left is 0.
type flacData struct {
	io.Reader
	left int
}

func (r *flacData) Read(p []byte) (int, error) {
	if r.left <= 0 {
		return 0, errors.New("a frame has no end")
	}
	n, err := r.Reader.Read(p[:min(len(p), r.left)])
	r.left -= n
	return n, err
}

func (d *flacDecoder) Close() error { return d.source.Close() }
