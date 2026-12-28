package player

// xingSeekTable is the parsed Xing/Info header of the first MPEG audio frame.
// It identifies whether the file is CBR ("Info") or VBR ("Xing") and carries
// the encoder's own frame count and audio byte length, which together give the
// accurate duration that a possibly-short metadata hint lacks.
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
	// The "Info" marker denotes CBR, for which proportional mapping is exact.
	vbr bool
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
// tag. It returns nil when the buffer is not MP3 or has no such header, in
// which case the caller keeps the output-side seek path.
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
	if audioBytes <= 0 {
		// Encoder omitted the byte count: use the audio length implied by the
		// buffer size (total minus the ID3v2 tag).
		audioBytes = b.total - start
	}
	if audioBytes <= 0 {
		return nil
	}
	if b.total > 0 && audioBytes > b.total-start {
		// A byte count beyond the known download would map a seek past the end
		// of the input.
		return nil
	}
	var t xingSeekTable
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
	return &t
}

func be32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}
