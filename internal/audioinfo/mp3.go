package audioinfo

import "os"

type mp3Frame struct {
	version    int // 1, 2 or 25 (MPEG 2.5)
	bitrate    int // kbps
	sampleRate int
	mono       bool
	frameLen   int
	samples    int
}

var mp3BitratesV1 = [...]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
var mp3BitratesV2 = [...]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
var mp3RatesV1 = [...]int{44100, 48000, 32000}
var mp3RatesV2 = [...]int{22050, 24000, 16000}
var mp3RatesV25 = [...]int{11025, 12000, 8000}

func parseMP3Frame(h [4]byte) (mp3Frame, bool) {
	if h[0] != 0xFF || h[1]&0xE0 != 0xE0 {
		return mp3Frame{}, false
	}
	verBits := (h[1] >> 3) & 3
	layer := (h[1] >> 1) & 3
	if verBits == 1 || layer != 1 { // only Layer III
		return mp3Frame{}, false
	}
	var version int
	var rates [3]int
	var bitrates [16]int
	var samples int
	switch verBits {
	case 3:
		version, rates, bitrates, samples = 1, mp3RatesV1, mp3BitratesV1, 1152
	case 2:
		version, rates, bitrates, samples = 2, mp3RatesV2, mp3BitratesV2, 576
	default:
		version, rates, bitrates, samples = 25, mp3RatesV25, mp3BitratesV2, 576
	}
	brIdx := int((h[2] >> 4) & 0x0F)
	srIdx := int((h[2] >> 2) & 0x03)
	if brIdx == 0 || brIdx == 15 || srIdx == 3 {
		return mp3Frame{}, false
	}
	bitrate := bitrates[brIdx]
	rate := rates[srIdx]
	if bitrate == 0 || rate == 0 {
		return mp3Frame{}, false
	}
	pad := int((h[2] >> 1) & 1)
	frameLen := (samples/8*bitrate*1000)/rate + pad
	if frameLen < 4 {
		return mp3Frame{}, false
	}
	return mp3Frame{
		version:    version,
		bitrate:    bitrate,
		sampleRate: rate,
		mono:       h[3]>>6 == 3,
		frameLen:   frameLen,
		samples:    samples,
	}, true
}

// mp3Duration reads an ID3v2 tag skip, the Xing/Info frame count, or a CBR
// estimate. Unknown or varying files return ok=false so ffprobe handles them.
func mp3Duration(f *os.File, size int64) (float64, bool) {
	offset := int64(0)
	var hdr [10]byte
	for offset+10 <= size {
		if n, _ := f.ReadAt(hdr[:], offset); n < 10 {
			return 0, false
		}
		if string(hdr[:3]) != "ID3" {
			break
		}
		ver, flags := hdr[3], hdr[5]
		if ver < 2 || ver > 4 {
			return 0, false
		}
		sz := int64(syncsafe(hdr[6:10]))
		total := int64(10) + sz
		if ver >= 4 && flags&0x10 != 0 {
			total += 10 // footer
		}
		if total <= 0 || offset+total > size {
			return 0, false
		}
		offset += total
	}
	if offset+4 > size {
		return 0, false
	}
	var first [4]byte
	if n, _ := f.ReadAt(first[:], offset); n < 4 {
		return 0, false
	}
	frame, ok := parseMP3Frame(first)
	if !ok {
		return 0, false
	}
	// Xing/Info header sits after the side information of the first frame.
	side := 32
	if frame.version == 1 {
		if frame.mono {
			side = 17
		}
	} else if frame.mono {
		side = 9
	} else {
		side = 17
	}
	var xbuf [12]byte
	if n, _ := f.ReadAt(xbuf[:], offset+4+int64(side)); n >= 8 {
		switch string(xbuf[:4]) {
		case "Xing", "Info":
			flags := uint32(xbuf[4])<<24 | uint32(xbuf[5])<<16 | uint32(xbuf[6])<<8 | uint32(xbuf[7])
			if flags&1 != 0 && n >= 12 {
				frames := uint32(xbuf[8])<<24 | uint32(xbuf[9])<<16 | uint32(xbuf[10])<<8 | uint32(xbuf[11])
				if frames > 0 {
					return float64(frames) * float64(frame.samples) / float64(frame.sampleRate), true
				}
			}
		}
	}
	// Without a Xing/Info frame count, accept a consistent CBR frame chain.
	end := size
	if end >= offset+128 {
		var tag [3]byte
		if n, _ := f.ReadAt(tag[:], end-128); n == 3 && string(tag[:]) == "TAG" {
			end -= 128
		}
	}
	cur := offset
	for i := 0; i < 4 && cur+4 <= end; i++ {
		var h [4]byte
		if n, _ := f.ReadAt(h[:], cur); n < 4 {
			return 0, false
		}
		pf, ok := parseMP3Frame(h)
		if !ok || pf.bitrate != frame.bitrate || pf.sampleRate != frame.sampleRate || pf.version != frame.version {
			return 0, false
		}
		cur += int64(pf.frameLen)
	}
	if cur > end || frame.bitrate == 0 {
		return 0, false
	}
	audioBytes := end - offset
	if audioBytes < int64(frame.frameLen) {
		return 0, false
	}
	return float64(audioBytes) * 8 / float64(frame.bitrate*1000), true
}

func syncsafe(b []byte) uint32 {
	return uint32(b[0]&0x7F)<<21 | uint32(b[1]&0x7F)<<14 | uint32(b[2]&0x7F)<<7 | uint32(b[3]&0x7F)
}
