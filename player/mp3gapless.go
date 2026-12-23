package player

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/mp3"
)

// MP3 has no native gapless support. Encoders put a Xing or Info header in
// a silent first frame, and LAME (and ffmpeg's libmp3lame) adds the encoder
// delay and the end padding to it. go-mp3 ignores all of this: it decodes the
// header frame as silence and plays the delay and the padding, which leaves
// about 50 ms of silence between two gapless tracks. The decoder below trims
// them the way ffmpeg and other gapless players do.

// mp3DecoderDelay is the delay of a standard MP3 synthesis filterbank, in
// samples. The LAME delay and padding fields leave it out.
const mp3DecoderDelay = 529

// mp3SyncScan bounds the search for the first frame after the ID3v2 tag.
const mp3SyncScan = 64 << 10

// mp3FrameProbe is the number of bytes of the first frame that the parser
// reads. It covers the header, the side info, the Xing fields and the LAME tag.
const mp3FrameProbe = 256

// mp3PaddingScan is the number of frames that the probe checks for padding. A
// constant bit rate that needs padding has it in at least 1 of 9 frames.
const mp3PaddingScan = 16

// mp3Gapless holds the samples that a gapless decoder drops.
type mp3Gapless struct {
	skip    int // at the start: the header frame, the encoder delay and the decoder delay
	padding int // at the end
	end     int // the track samples before the padding; 0 without a frame count
	sizeAt  int // the offset of the file size in the header frame; 0 without it
}

// mp3Probe holds the header metadata found at the start of an MP3 stream.
type mp3Probe struct {
	gapless mp3Gapless
	lowRate bool // MPEG-2 or MPEG-2.5 Layer III
	misread bool // go-mp3 plays the stream as noise
}

// decodeMP3 decodes MP3 with go-mp3 and trims the samples that the gapless
// metadata of the file marks as not part of the track.
func decodeMP3(rc io.ReadCloser) (beep.StreamSeekCloser, beep.Format, error) {
	rc, p := probeMP3(rc)
	return decodeMP3WithGapless(rc, p.gapless)
}

func decodeMP3WithGapless(rc io.ReadCloser, g mp3Gapless) (_ beep.StreamSeekCloser, _ beep.Format, err error) {
	defer recoverDecoder(&err)
	d, format, err := mp3.Decode(rc)
	if err != nil {
		return nil, beep.Format{}, err
	}
	return newMP3GaplessDecoder(&nativeDecoder{StreamSeekCloser: d}, g), format, nil
}

// probeMP3 reads the leading MP3 frame metadata at the start of rc and returns
// a reader for the decoder. A seekable rc is seeked back, so go-mp3 can still
// seek it. Otherwise the reader replays the bytes read, without the ID3v2 tag.
func probeMP3(rc io.ReadCloser) (io.ReadCloser, mp3Probe) {
	if s, ok := rc.(io.ReadSeeker); ok {
		start, err := s.Seek(0, io.SeekCurrent)
		if err != nil {
			return rc, mp3Probe{}
		}
		p := parseMP3Probe(s)
		if _, err := s.Seek(start, io.SeekStart); err != nil {
			return rc, mp3Probe{}
		}
		return rc, p
	}
	// No decoder needs the tag, and a cover can make it megabytes long.
	src := skipID3v2(&mp3Source{Reader: rc})
	var prefix bytes.Buffer
	p := parseMP3Probe(io.TeeReader(src, &prefix))
	return replayReadCloser{Reader: io.MultiReader(&prefix, src), Closer: rc}, p
}

// mp3Source reads a source that cannot seek. go-mp3 takes the plain
// io.ErrUnexpectedEOF of a broken connection for the end of the file, so
// mp3Source wraps it. An HTTP body returns that error 1 time, and the probe can
// be the reader that gets it, so mp3Source also keeps it.
type mp3Source struct {
	io.Reader
	err error
}

func (s *mp3Source) Read(p []byte) (int, error) {
	if s.err != nil {
		return 0, s.err
	}
	n, err := s.Reader.Read(p)
	if err == io.ErrUnexpectedEOF {
		err = fmt.Errorf("%w", err)
	}
	s.err = err
	return n, err
}

// replayReadCloser reads a replayed prefix and then the rest of the source.
type replayReadCloser struct {
	io.Reader
	io.Closer
}

func (r replayReadCloser) interrupt() {
	if intr, ok := r.Closer.(interface{ interrupt() }); ok {
		intr.interrupt()
	}
}

func id3v2TagSize(hdr []byte) int {
	size := int(hdr[6]&0x7f)<<21 | int(hdr[7]&0x7f)<<14 | int(hdr[8]&0x7f)<<7 | int(hdr[9]&0x7f)
	size += 10
	if hdr[5]&0x10 != 0 { // footer present
		size += 10
	}
	return size
}

// skipID3v2 returns a reader that starts after the ID3v2 tag of r. It jumps
// over the tag when r can seek, and discards the tag otherwise. The next read
// reports an error of r.
func skipID3v2(r io.Reader) io.Reader {
	var hdr [10]byte
	n, _ := io.ReadFull(r, hdr[:])
	if n < len(hdr) || string(hdr[:3]) != "ID3" {
		return io.MultiReader(bytes.NewReader(hdr[:n]), r)
	}
	rest := int64(id3v2TagSize(hdr[:]) - len(hdr))
	if s, ok := r.(io.Seeker); ok {
		_, _ = s.Seek(rest, io.SeekCurrent)
	} else {
		_, _ = io.CopyN(io.Discard, r, rest)
	}
	return r
}

// parseMP3Probe skips an ID3v2 tag and finds the first MPEG Layer III frame. It
// returns the gapless metadata, whether the stream is low-rate MPEG-2 or
// MPEG-2.5, and whether go-mp3 misreads it.
func parseMP3Probe(r io.Reader) mp3Probe {
	br := bufio.NewReaderSize(skipID3v2(r), 4096)
	var fallback mp3Probe
	hasFallback := false
	for range mp3SyncScan {
		fh, err := br.Peek(4)
		if err != nil {
			break
		}
		if mp3FrameHeaderValid(fh) {
			version := (fh[1] >> 3) & 3
			frame, _ := br.Peek(mp3FrameProbe)
			candidate := mp3Probe{
				gapless: parseMP3Frame(frame),
				lowRate: version != 3,
			}
			if !hasFallback {
				fallback = candidate
				hasFallback = true
			}
			if mp3FrameConfirmed(br, fh) {
				candidate.misread = goMP3Misreads(br)
				return candidate
			}
		}
		if _, err := br.Discard(1); err != nil {
			break
		}
	}
	return fallback
}

// mp3FrameConfirmed checks whether a second Layer III frame of the same MPEG
// version begins immediately after the frame starting with fh.
func mp3FrameConfirmed(br *bufio.Reader, fh []byte) bool {
	fsize := mp3FrameSize(fh)
	if fsize < 4 || fsize+4 > br.Size() {
		return false
	}
	buf, _ := br.Peek(fsize + 4)
	if len(buf) < fsize+4 {
		return false
	}
	next := buf[fsize : fsize+4]
	return mp3FrameHeaderValid(next) && ((next[1]>>3)&3) == ((fh[1]>>3)&3)
}

// goMP3Misreads reports whether go-mp3 plays the frames in br as noise. go-mp3
// adds the padding byte of an MPEG-2 frame before it halves the frame size, so
// an even size loses the byte. The next frames then take wrong data from the
// bit reservoir. Only 22.05 kHz needs padding, and 8 of its 14 bit rates have
// an even size.
func goMP3Misreads(br *bufio.Reader) bool {
	for range mp3PaddingScan {
		h, _ := br.Peek(4)
		if !mp3FrameHeaderValid(h) || (h[1]>>3)&3 != 2 || (h[2]>>2)&3 != 0 {
			return false
		}
		padded := h[2]&2 != 0
		if padded && (144000*mp3BitratesMPEG2[h[2]>>4]/22050)%2 == 0 {
			return true
		}
		if _, err := br.Discard(mp3FrameSize(h)); err != nil {
			return false
		}
	}
	return false
}

var (
	mp3BitratesMPEG1 = [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	mp3BitratesMPEG2 = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
)

// mp3FrameSize returns the byte length of the Layer III frame starting with h,
// or 0 if h is not a valid Layer III frame header.
func mp3FrameSize(h []byte) int {
	if !mp3FrameHeaderValid(h) {
		return 0
	}
	version := (h[1] >> 3) & 3
	bitrateIdx := h[2] >> 4
	rateIdx := (h[2] >> 2) & 3
	padding := int((h[2] >> 1) & 1)

	var sampleRate int
	switch version {
	case 3: // MPEG-1
		rates := [3]int{44100, 48000, 32000}
		sampleRate = rates[rateIdx]
		return 144000*mp3BitratesMPEG1[bitrateIdx]/sampleRate + padding
	case 2: // MPEG-2
		rates := [3]int{22050, 24000, 16000}
		sampleRate = rates[rateIdx]
		return 72000*mp3BitratesMPEG2[bitrateIdx]/sampleRate + padding
	case 0: // MPEG-2.5
		rates := [3]int{11025, 12000, 8000}
		sampleRate = rates[rateIdx]
		return 72000*mp3BitratesMPEG2[bitrateIdx]/sampleRate + padding
	default:
		return 0
	}
}

// mp3FrameHeaderValid reports whether h starts a Layer III frame header.
func mp3FrameHeaderValid(h []byte) bool {
	if len(h) < 4 || h[0] != 0xff || h[1]&0xe0 != 0xe0 {
		return false
	}
	version := (h[1] >> 3) & 3
	layer := (h[1] >> 1) & 3
	bitrate := h[2] >> 4
	rate := (h[2] >> 2) & 3
	return version != 1 && layer == 1 && bitrate != 0 && bitrate != 15 && rate != 3
}

// parseMP3Frame parses the Xing, Info or VBRI header and the LAME tag of the
// first frame. frame starts at the frame header.
func parseMP3Frame(frame []byte) mp3Gapless {
	if !mp3FrameHeaderValid(frame) {
		return mp3Gapless{}
	}
	mpeg1 := (frame[1]>>3)&3 == 3
	mono := frame[3]>>6 == 3
	samplesPerFrame := 576
	sideInfo := 9
	switch {
	case mpeg1 && mono:
		samplesPerFrame, sideInfo = 1152, 17
	case mpeg1:
		samplesPerFrame, sideInfo = 1152, 32
	case !mono:
		sideInfo = 17
	}

	// A VBRI header (Fraunhofer) sits at a fixed offset and has no delay fields.
	if len(frame) >= 40 && string(frame[36:40]) == "VBRI" {
		return mp3Gapless{skip: samplesPerFrame}
	}

	off := 4 + sideInfo
	if len(frame) < off+8 {
		return mp3Gapless{}
	}
	if tag := string(frame[off : off+4]); tag != "Xing" && tag != "Info" {
		return mp3Gapless{}
	}
	g := mp3Gapless{skip: samplesPerFrame}
	flags := binary.BigEndian.Uint32(frame[off+4:])
	off += 8
	framesAt := off
	if flags&1 != 0 { // frame count
		off += 4
	}
	if flags&2 != 0 { // byte count
		g.sizeAt = off
		off += 4
	}
	if flags&4 != 0 { // seek table
		off += 100
	}
	if flags&8 != 0 { // quality
		off += 4
	}
	if len(frame) < off+24 {
		return g
	}
	switch string(frame[off : off+4]) {
	case "LAME", "Lavf", "Lavc":
	default:
		return g
	}
	// 9 bytes of encoder version, then revision, lowpass, replay gain (8),
	// encoding flags and bitrate. Then 12 bits of delay, 12 of padding.
	b := frame[off+21 : off+24]
	delay := int(b[0])<<4 | int(b[1])>>4
	padding := int(b[1]&0x0f)<<8 | int(b[2])
	g.skip += delay + mp3DecoderDelay
	g.padding = max(padding-mp3DecoderDelay, 0)
	if flags&1 != 0 {
		g.end = int(binary.BigEndian.Uint32(frame[framesAt:]))*samplesPerFrame - delay - padding
	}
	return g
}

// withoutMP3Size returns r for a pipe to ffmpeg. When r is an MP3 file, it
// clears the file size in the header frame. ffmpeg compares this size with the
// size of its input. A pipe has no size, so ffmpeg takes the file for joined
// files, ignores the frame count and plays the padding at the end.
func withoutMP3Size(r io.Reader) io.Reader {
	r = skipID3v2(&mp3Source{Reader: r})
	frame := make([]byte, mp3FrameProbe)
	n, _ := io.ReadFull(r, frame)
	if at := parseMP3Frame(frame[:n]).sizeAt; at > 0 && at+4 <= n {
		clear(frame[at : at+4])
	}
	return io.MultiReader(bytes.NewReader(frame[:n]), r)
}

// mp3GaplessDecoder hides the samples that gapless metadata marks as not
// part of the track. Len, Position and Seek count only the track samples.
type mp3GaplessDecoder struct {
	beep.StreamSeekCloser
	mp3Gapless
	length int // track samples; 0 when the source length is unknown
	pos    int
}

// newMP3GaplessDecoder drops the first g.skip samples of d and stops
// g.padding samples before its end. It returns d unchanged when there is
// nothing to trim or the trim does not fit d.
func newMP3GaplessDecoder(d beep.StreamSeekCloser, g mp3Gapless) beep.StreamSeekCloser {
	if g.skip == 0 && g.padding == 0 {
		return d
	}
	length := 0
	if n := d.Len(); n > 0 {
		length = n - g.skip - g.padding
		if length <= 0 {
			return d
		}
	}
	dropSamples(d, g.skip)
	return &mp3GaplessDecoder{StreamSeekCloser: d, mp3Gapless: g, length: length}
}

// dropSamples reads n samples of s that do not play.
func dropSamples(s beep.Streamer, n int) {
	buf := make([][2]float64, 512)
	for n > 0 {
		got, ok := s.Stream(buf[:min(n, len(buf))])
		n -= got
		if !ok {
			break
		}
	}
}

func (d *mp3GaplessDecoder) Stream(samples [][2]float64) (int, bool) {
	first := 0
	if d.length > 0 {
		left := d.length - d.pos
		if left <= 0 {
			return 0, false
		}
		if len(samples) > left {
			samples = samples[:left]
		}
	} else if left := d.end - d.pos; left > 0 && left <= len(samples) {
		// The padding starts in this block. The audio can go on after it,
		// because the tag of joined files describes only the first one.
		n, ok := d.StreamSeekCloser.Stream(samples[:left])
		d.pos += n
		if n < left {
			return n, ok
		}
		dropSamples(d.StreamSeekCloser, d.padding)
		first = n
	}
	n, ok := d.StreamSeekCloser.Stream(samples[first:])
	d.pos += n
	return first + n, ok || first > 0
}

func (d *mp3GaplessDecoder) Len() int {
	if d.length > 0 {
		return d.length
	}
	return max(d.StreamSeekCloser.Len()-d.skip, 0)
}

func (d *mp3GaplessDecoder) Position() int { return d.pos }

func (d *mp3GaplessDecoder) Seek(p int) error {
	if p < 0 || (d.length > 0 && p > d.length) {
		return fmt.Errorf("mp3: seek position %v out of range [0, %v]", p, d.length)
	}
	if err := d.StreamSeekCloser.Seek(p + d.skip); err != nil {
		return err
	}
	d.pos = p
	return nil
}
