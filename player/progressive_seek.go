package player

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
)

// seekPlan describes how navFFmpegStreamer.startPipe resumes a progressive
// download near a seek target without decoding from byte zero.
type seekPlan struct {
	// byteOffset is where the navReader starts reading in navBuffer (> 0).
	byteOffset int64
	// prefix, when non-empty, is prepended before the bytes read from
	// byteOffset (for example a minimal fLaC+STREAMINFO header or a 44-byte
	// RIFF/WAVE header).
	prefix []byte
	// residualSecs is an output-side -ss offset applied after resuming at
	// byteOffset, used when the byte boundary precedes the exact target (as
	// with FLAC seekpoints).
	residualSecs float64
}

// prefixReadCloser feeds prefix bytes before delegating reads to tail.
// Closing closes tail, which interrupts a blocked navReader.
type prefixReadCloser struct {
	prefix *bytes.Reader
	tail   io.ReadCloser
}

func (r *prefixReadCloser) Read(p []byte) (int, error) {
	if r.prefix.Len() > 0 {
		return r.prefix.Read(p)
	}
	return r.tail.Read(p)
}

func (r *prefixReadCloser) Close() error {
	return r.tail.Close()
}

// readAvailableAt reads exactly len(dst) bytes from the already-downloaded
// portion of b at off without blocking on the download.
func (b *navBuffer) readAvailableAt(dst []byte, off int64) bool {
	if off < 0 || off+int64(len(dst)) > b.downloadedBytes() {
		return false
	}
	b.readMu.Lock()
	n, err := b.readAt(dst, off, nil)
	b.readMu.Unlock()
	return n == len(dst) && (err == nil || err == io.EOF)
}

type flacSeekPoint struct {
	sampleNumber uint64
	streamOffset uint64
}

// flacSeekPlan inspects the FLAC metadata blocks at audioStart (STREAMINFO and
// SEEKTABLE) and returns a seek plan that prepends a minimal 42-byte
// fLaC+STREAMINFO header, resumes at the seekpoint frame at or before
// targetSecs, and trims the small residual with output-side -ss. Returns a zero
// plan when the buffer is not FLAC, has no usable SEEKTABLE, or the target
// lands in the first frame.
func (b *navBuffer) flacSeekPlan(targetSecs float64) seekPlan {
	if targetSecs <= 0 {
		return seekPlan{}
	}
	start := b.audioStart()
	var magic [4]byte
	if !b.readAvailableAt(magic[:], start) || string(magic[:]) != "fLaC" {
		return seekPlan{}
	}

	pos := start + 4
	var (
		streamInfo [34]byte
		hasInfo    bool
		sampleRate uint32
		points     []flacSeekPoint
	)
	const maxBlocks = 1024
	const maxSeekTableBytes = 1 << 20
	for range maxBlocks {
		var hdr [4]byte
		if !b.readAvailableAt(hdr[:], pos) {
			return seekPlan{}
		}
		isLast := hdr[0]&0x80 != 0
		blockType := hdr[0] & 0x7F
		if blockType == 127 {
			return seekPlan{}
		}
		blockLen := int64(hdr[1])<<16 | int64(hdr[2])<<8 | int64(hdr[3])
		bodyOff := pos + 4
		nextPos := bodyOff + blockLen
		if nextPos > b.downloadedBytes() {
			return seekPlan{}
		}

		switch blockType {
		case 0: // STREAMINFO
			if blockLen != 34 {
				return seekPlan{}
			}
			if !b.readAvailableAt(streamInfo[:], bodyOff) {
				return seekPlan{}
			}
			sampleRate = uint32(streamInfo[10])<<12 | uint32(streamInfo[11])<<4 | uint32(streamInfo[12])>>4
			if sampleRate == 0 {
				return seekPlan{}
			}
			hasInfo = true
		case 3: // SEEKTABLE
			if blockLen > 0 && blockLen%18 == 0 && blockLen <= maxSeekTableBytes {
				raw := make([]byte, blockLen)
				if !b.readAvailableAt(raw, bodyOff) {
					return seekPlan{}
				}
				for i := 0; i < len(raw); i += 18 {
					sn := binary.BigEndian.Uint64(raw[i : i+8])
					if sn == ^uint64(0) { // placeholder point
						continue
					}
					off := binary.BigEndian.Uint64(raw[i+8 : i+16])
					points = append(points, flacSeekPoint{sampleNumber: sn, streamOffset: off})
				}
			}
		}

		pos = nextPos
		if isLast {
			break
		}
	}
	if !hasInfo || len(points) == 0 {
		return seekPlan{}
	}

	firstFrame := pos
	targetSample := uint64(math.Round(targetSecs * float64(sampleRate)))
	var chosen flacSeekPoint
	found := false
	for _, pt := range points {
		if pt.sampleNumber > targetSample {
			break
		}
		chosen = pt
		found = true
	}
	if !found || chosen.streamOffset == 0 || chosen.streamOffset > math.MaxInt64-uint64(firstFrame) {
		return seekPlan{}
	}
	byteOffset := firstFrame + int64(chosen.streamOffset)
	if b.total > 0 && byteOffset >= b.total {
		return seekPlan{}
	}

	// Build a minimal 42-byte FLAC header: "fLaC" + last STREAMINFO block.
	prefix := make([]byte, 4+4+34)
	copy(prefix[:4], "fLaC")
	prefix[4] = 0x80 // isLast=1, blockType=0 (STREAMINFO)
	prefix[5] = 0
	prefix[6] = 0
	prefix[7] = 34
	copy(prefix[8:], streamInfo[:])

	residual := float64(targetSample-chosen.sampleNumber) / float64(sampleRate)
	return seekPlan{
		byteOffset:   byteOffset,
		prefix:       prefix,
		residualSecs: residual,
	}
}

// wavSeekPlan inspects a RIFF/WAVE header at offset 0 and returns a sample-
// exact seek plan for uncompressed PCM (format 1) and IEEE float (format 3)
// WAV streams. It prepends a synthetic 44-byte RIFF/WAVE header and resumes
// directly at the frame-aligned byte offset in the data chunk with zero
// residual decode.
func (b *navBuffer) wavSeekPlan(targetSecs float64) seekPlan {
	if targetSecs <= 0 {
		return seekPlan{}
	}
	var riff [12]byte
	if !b.readAvailableAt(riff[:], 0) || string(riff[:4]) != "RIFF" || string(riff[8:12]) != "WAVE" {
		return seekPlan{}
	}

	var (
		fmtChunk   [16]byte
		hasFmt     bool
		sampleRate uint32
		blockAlign uint16
		dataStart  int64
		dataSize   uint64
	)
	pos := int64(12)
	const maxChunks = 1024
	for range maxChunks {
		var hdr [8]byte
		if !b.readAvailableAt(hdr[:], pos) {
			return seekPlan{}
		}
		id := string(hdr[:4])
		size := uint64(binary.LittleEndian.Uint32(hdr[4:8]))
		bodyOff := pos + 8

		switch id {
		case "fmt ":
			if size < 16 || bodyOff+16 > b.downloadedBytes() {
				return seekPlan{}
			}
			if !b.readAvailableAt(fmtChunk[:], bodyOff) {
				return seekPlan{}
			}
			audioFmt := binary.LittleEndian.Uint16(fmtChunk[0:2])
			channels := binary.LittleEndian.Uint16(fmtChunk[2:4])
			sr := binary.LittleEndian.Uint32(fmtChunk[4:8])
			byteRate := binary.LittleEndian.Uint32(fmtChunk[8:12])
			align := binary.LittleEndian.Uint16(fmtChunk[12:14])
			bits := binary.LittleEndian.Uint16(fmtChunk[14:16])
			if (audioFmt != 1 && audioFmt != 3) || channels == 0 || sr == 0 || align == 0 || bits == 0 {
				return seekPlan{}
			}
			if uint64(byteRate) != uint64(sr)*uint64(align) {
				return seekPlan{}
			}
			sampleRate = sr
			blockAlign = align
			hasFmt = true
		case "data":
			dataStart = bodyOff
			dataSize = size
		}
		if dataStart > 0 {
			break
		}
		// RIFF chunks with odd sizes are followed by a 1-byte pad.
		step := size + (size & 1)
		if step > uint64(math.MaxInt64-bodyOff) {
			return seekPlan{}
		}
		pos = bodyOff + int64(step)
	}
	if !hasFmt || dataStart == 0 {
		return seekPlan{}
	}

	frameOffset := int64(math.Round(targetSecs * float64(sampleRate)))
	if frameOffset <= 0 || frameOffset > math.MaxInt64/int64(blockAlign) {
		return seekPlan{}
	}
	byteDelta := frameOffset * int64(blockAlign)
	if byteDelta > math.MaxInt64-dataStart {
		return seekPlan{}
	}

	var availData uint64
	if b.total > dataStart {
		availData = uint64(b.total - dataStart)
	}
	if dataSize > 0 && dataSize != 0xFFFFFFFF && (availData == 0 || dataSize < availData) {
		availData = dataSize
	}
	if availData > 0 && uint64(byteDelta) >= availData {
		return seekPlan{}
	}

	remData := uint32(0xFFFFFFFF)
	riffSize := uint32(0xFFFFFFFF)
	if availData > 0 {
		if rem := availData - uint64(byteDelta); rem <= 0xFFFFFF00 {
			remData = uint32(rem)
			riffSize = 36 + remData
		}
	}

	prefix := make([]byte, 44)
	copy(prefix[0:4], "RIFF")
	binary.LittleEndian.PutUint32(prefix[4:8], riffSize)
	copy(prefix[8:12], "WAVE")
	copy(prefix[12:16], "fmt ")
	binary.LittleEndian.PutUint32(prefix[16:20], 16)
	copy(prefix[20:36], fmtChunk[:])
	copy(prefix[36:40], "data")
	binary.LittleEndian.PutUint32(prefix[40:44], remData)

	return seekPlan{
		byteOffset: dataStart + byteDelta,
		prefix:     prefix,
	}
}
