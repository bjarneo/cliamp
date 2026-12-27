package player

// xingSeekTable is the parsed Xing/Info header of the first MPEG audio frame.
// It carries the encoder's own byte-position table for the file, which is what
// makes a byte offset exact for VBR MP3 where the bytes-per-second ratio is
// not proportional to the audio frames.
type xingSeekTable struct {
	// audioBytes is the "bytes" field: the total size of the audio payload
	// (the first frame through the end, excluding any leading ID3v2 tag).
	audioBytes int64
	// frames is the "frames" field: the encoded frame count, or 0 when the
	// encoder omitted it.
	frames uint32
	// totalTime is frames converted to seconds (samples per frame over the
	// encoded sample rate). It is the accurate duration denominator, unlike a
	// possibly-short metadata hint, and is in time so it is independent of the
	// output sample rate.
	totalTime float64
	// vbr is true when the header used the "Xing" marker (variable bitrate).
	// The "Info" marker denotes CBR, for which proportional mapping is exact
	// and better than the quantized 8-bit TOC.
	vbr bool
	// toc maps each whole percent of the audio to its byte position, stored
	// as a fraction toc[i]/256 of audioBytes.
	toc [100]byte
}

// byteOffset maps a fraction of the audio (0..1) to a byte offset within the
// audio payload (0..audioBytes). The TOC entry toc[i] is the byte position at
// i percent of the audio, so the index is frac*100; between entries it
// interpolates linearly, and the last entry interpolates toward the end of the
// payload (toc value 256). A fraction of exactly 0 or 1 clamps to the
// payload boundaries.
func (t *xingSeekTable) byteOffset(frac float64) int64 {
	if frac <= 0 {
		return 0
	}
	if frac >= 1 {
		return t.audioBytes
	}
	scaled := frac * 100
	i := int(scaled)
	var v float64
	if i >= 99 {
		f := scaled - 99
		v = float64(t.toc[99]) + f*(256-float64(t.toc[99]))
	} else {
		f := scaled - float64(i)
		v = float64(t.toc[i]) + f*(float64(t.toc[i+1])-float64(t.toc[i]))
	}
	return int64(v * float64(t.audioBytes) / 256)
}

// mpegFrameSideInfoSize returns the side-information size in bytes of an MPEG
// Layer III frame header, or 0 when the four bytes are not such a header.
func mpegFrameSideInfoSize(hdr [4]byte) int {
	if hdr[0] != 0xFF || hdr[1]&0xE0 != 0xE0 {
		return 0
	}
	version := hdr[1] >> 3 & 0x3 // 3 = MPEG1, 2 = MPEG2, 0 = MPEG2.5
	if hdr[1]>>1&0x3 != 1 {      // Layer III only
		return 0
	}
	mono := hdr[3]>>6&0x3 == 0x3
	if version == 3 { // MPEG1
		if mono {
			return 17
		}
		return 32
	}
	// MPEG2 / MPEG2.5
	if mono {
		return 9
	}
	return 17
}

// mpegFrameSampleInfo returns the samples per frame and the encoded sample rate
// of a validated MPEG Layer III frame header.
func mpegFrameSampleInfo(hdr [4]byte) (samplesPerFrame, sampleRate int) {
	version := hdr[1] >> 3 & 0x3
	srIdx := hdr[2] >> 2 & 0x3
	if srIdx > 2 {
		// Reserved sample-rate index: the header is malformed.
		return 0, 0
	}
	switch version {
	case 3: // MPEG1
		return 1152, [3]int{44100, 48000, 32000}[srIdx]
	case 2: // MPEG2
		return 576, [3]int{22050, 24000, 16000}[srIdx]
	default: // MPEG2.5
		return 576, [3]int{11025, 12000, 8000}[srIdx]
	}
}

// xingSeekTable parses the Xing/Info header that many MP3 encoders (LAME,
// ffmpeg, ...) write into the first audio frame, immediately after the ID3v2
// tag. It returns nil when the buffer is not MP3, has no such header, or the
// header carries no usable seek table, in which case the caller falls back to
// proportional mapping.
func (b *navBuffer) xingSeekTable() *xingSeekTable {
	start := b.audioStart()
	b.readMu.Lock()
	defer b.readMu.Unlock()

	var buf [256]byte
	n, err := b.readAt(buf[:], start, nil)
	if err != nil && n == 0 {
		return nil
	}
	if n < 4 {
		return nil
	}
	var hdr [4]byte
	copy(hdr[:], buf[:4])
	side := mpegFrameSideInfoSize(hdr)
	if side == 0 {
		return nil
	}
	pos := 4 + side
	if n < pos+8 {
		return nil
	}
	var vbr bool
	switch magic := string(buf[pos : pos+4]); magic {
	case "Xing":
		vbr = true
	case "Info":
	default:
		return nil
	}
	flags := be32(buf[pos+4 : pos+8])
	if flags&0x4 == 0 { // no seek table
		return nil
	}
	pos += 8
	var frames uint32
	if flags&0x1 != 0 { // frame count
		if n < pos+4 {
			return nil
		}
		frames = be32(buf[pos : pos+4])
		pos += 4
	}
	var audioBytes int64
	if flags&0x2 != 0 { // byte count
		if n < pos+4 {
			return nil
		}
		audioBytes = int64(be32(buf[pos : pos+4]))
		pos += 4
	}
	if n < pos+100 {
		return nil
	}
	var t xingSeekTable
	copy(t.toc[:], buf[pos:pos+100])
	if audioBytes <= 0 {
		// Encoder omitted the byte count: use the audio length implied by the
		// buffer size (total minus the ID3v2 tag).
		audioBytes = b.total - start
	}
	if audioBytes <= 0 {
		return nil
	}
	if b.total > 0 && audioBytes > b.total-start {
		// A byte count beyond the known download means the table maps past the
		// end of the input; it is no better than the proportional fallback.
		return nil
	}
	t.audioBytes = audioBytes
	t.frames = frames
	t.vbr = vbr
	if frames > 0 {
		samplesPerFrame, sampleRate := mpegFrameSampleInfo(hdr)
		if samplesPerFrame == 0 || sampleRate == 0 {
			// Malformed frame header (e.g. a reserved sample-rate index): no
			// usable duration, so reject the table rather than guess.
			return nil
		}
		t.totalTime = float64(frames) * float64(samplesPerFrame) / float64(sampleRate)
	}
	if t.toc[99] == 0 {
		// The 99% mark can never sit at byte zero; a zero there means the
		// encoder left the table unfilled and it must not be used.
		return nil
	}
	for i := 1; i < len(t.toc); i++ {
		if t.toc[i] < t.toc[i-1] {
			// Entries must not decrease; a decreasing table maps later seeks
			// to earlier bytes.
			return nil
		}
	}
	return &t
}

func be32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}
