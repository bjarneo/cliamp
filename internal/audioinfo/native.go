package audioinfo

import (
	"encoding/binary"
	"math"
	"os"

	"github.com/bjarneo/cliamp/playlist"
)

// nativeDuration reads the length of the common local formats in-process so
// that ffprobe is only started for formats the parser does not know. ok is
// false when the file is not recognized or is malformed; Duration then falls
// back to ffprobe.
func nativeDuration(path string) (int, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return 0, false
	}
	var head [12]byte
	n, _ := f.ReadAt(head[:], 0)
	if n < 4 {
		return 0, false
	}
	switch {
	case n >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WAVE":
		secs, ok := wavDuration(f, info.Size())
		return validSeconds(secs, ok)
	case string(head[:4]) == "fLaC":
		secs, ok := flacDuration(f, info.Size())
		return validSeconds(secs, ok)
	case n >= 8 && string(head[4:8]) == "ftyp":
		secs, ok := mp4Duration(f, info.Size())
		return validSeconds(secs, ok)
	case (n >= 3 && string(head[:3]) == "ID3") || (head[0] == 0xFF && head[1]&0xE0 == 0xE0):
		secs, ok := mp3Duration(f, info.Size())
		return validSeconds(secs, ok)
	}
	return 0, false
}

// validSeconds bounds a native result to the range Duration accepts. A
// positive but under-1-second result rounds down to 0, as ffprobe's whole
// seconds do; ok is still true so ffprobe is not started.
func validSeconds(secs float64, ok bool) (int, bool) {
	if !ok || math.IsNaN(secs) || math.IsInf(secs, 0) || secs <= 0 || secs > playlist.MaxDurationSecs {
		return 0, false
	}
	return int(secs), true
}

// wavDuration reads the fmt and data chunks of a RIFF/WAVE file. It accepts
// only uncompressed sizes; RF64 and streaming sizes fall back to ffprobe.
func wavDuration(f *os.File, size int64) (float64, bool) {
	pos := int64(12)
	var byteRate uint32
	var dataSize int64
	haveFmt, haveData := false, false
	var hdr [8]byte
	for pos+8 <= size {
		if n, _ := f.ReadAt(hdr[:], pos); n < 8 {
			break
		}
		id := string(hdr[:4])
		sz := int64(binary.LittleEndian.Uint32(hdr[4:8]))
		body := pos + 8
		if sz < 0 || sz > size-body {
			return 0, false
		}
		switch id {
		case "fmt ":
			if sz < 16 {
				return 0, false
			}
			var fmtBuf [16]byte
			if n, _ := f.ReadAt(fmtBuf[:], body); n < len(fmtBuf) {
				return 0, false
			}
			byteRate = binary.LittleEndian.Uint32(fmtBuf[8:12])
			haveFmt = true
		case "data":
			if sz == 0 || sz == 0xFFFFFFFF {
				return 0, false
			}
			dataSize = sz
			haveData = true
			if haveFmt && byteRate > 0 {
				return float64(dataSize) / float64(byteRate), true
			}
		}
		pos = body + sz + sz%2
	}
	if haveFmt && haveData && byteRate > 0 {
		return float64(dataSize) / float64(byteRate), true
	}
	return 0, false
}

// flacDuration reads sample rate and total samples from the STREAMINFO block.
func flacDuration(f *os.File, size int64) (float64, bool) {
	if size < 4+4+34 {
		return 0, false
	}
	var hdr [4]byte
	if n, _ := f.ReadAt(hdr[:], 4); n < 4 {
		return 0, false
	}
	if hdr[0]&0x7F != 0 { // the first metadata block is STREAMINFO
		return 0, false
	}
	if int(hdr[1])<<16|int(hdr[2])<<8|int(hdr[3]) < 34 {
		return 0, false
	}
	var si [34]byte
	if n, _ := f.ReadAt(si[:], 8); n < len(si) {
		return 0, false
	}
	word := binary.BigEndian.Uint64(si[10:18])
	sampleRate := uint32(word >> 44)
	totalSamples := word & ((1 << 36) - 1)
	if sampleRate == 0 || totalSamples == 0 {
		return 0, false
	}
	return float64(totalSamples) / float64(sampleRate), true
}

// mp4Duration finds the movie header (mvhd) of an MP4/M4A file and divides its
// duration by its timescale. Fragmented files with a zero movie duration fall
// back to ffprobe.
func mp4Duration(f *os.File, size int64) (float64, bool) {
	const maxMoov = 64 << 20
	pos := int64(0)
	for pos+8 <= size {
		var hdr [16]byte
		n, _ := f.ReadAt(hdr[:8], pos)
		if n < 8 {
			break
		}
		boxSize := int64(binary.BigEndian.Uint32(hdr[:4]))
		typ := string(hdr[4:8])
		headerLen := int64(8)
		if boxSize == 1 {
			if n, _ = f.ReadAt(hdr[8:16], pos+8); n < 8 {
				return 0, false
			}
			u := binary.BigEndian.Uint64(hdr[8:16])
			if u > uint64(size) {
				return 0, false
			}
			boxSize = int64(u)
			headerLen = 16
		} else if boxSize == 0 {
			boxSize = size - pos
		}
		if boxSize < headerLen || boxSize > size-pos {
			return 0, false
		}
		if typ == "moov" {
			bodyLen := boxSize - headerLen
			if bodyLen > maxMoov {
				return 0, false
			}
			body := make([]byte, bodyLen)
			if n, _ := f.ReadAt(body, pos+headerLen); int64(n) < bodyLen {
				return 0, false
			}
			return findMvhd(body)
		}
		pos += boxSize
	}
	return 0, false
}

// findMvhd walks the direct children of moov and reads the mvhd duration.
func findMvhd(moov []byte) (float64, bool) {
	off := 0
	for off+8 <= len(moov) {
		boxSize := int64(binary.BigEndian.Uint32(moov[off : off+4]))
		typ := string(moov[off+4 : off+8])
		headerLen := int64(8)
		if boxSize == 1 {
			if off+16 > len(moov) {
				return 0, false
			}
			u := binary.BigEndian.Uint64(moov[off+8 : off+16])
			if u > uint64(len(moov)) {
				return 0, false
			}
			boxSize = int64(u)
			headerLen = 16
		} else if boxSize == 0 {
			boxSize = int64(len(moov) - off)
		}
		if boxSize < headerLen || boxSize > int64(len(moov)-off) {
			return 0, false
		}
		if typ == "mvhd" {
			body := moov[off+int(headerLen) : off+int(boxSize)]
			if len(body) < 20 {
				return 0, false
			}
			switch body[0] {
			case 0:
				timescale := binary.BigEndian.Uint32(body[12:16])
				duration := binary.BigEndian.Uint32(body[16:20])
				if timescale == 0 || duration == 0 || duration == 0xFFFFFFFF {
					return 0, false
				}
				return float64(duration) / float64(timescale), true
			case 1:
				if len(body) < 32 {
					return 0, false
				}
				timescale := binary.BigEndian.Uint32(body[20:24])
				duration := binary.BigEndian.Uint64(body[24:32])
				if timescale == 0 || duration == 0 || duration == ^uint64(0) {
					return 0, false
				}
				return float64(duration) / float64(timescale), true
			}
			return 0, false
		}
		off += int(boxSize)
	}
	return 0, false
}
