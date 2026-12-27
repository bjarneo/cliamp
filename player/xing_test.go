package player

import (
	"testing"
	"time"
)

func TestMpegFrameSideInfoSize(t *testing.T) {
	tests := []struct {
		name string
		hdr  [4]byte
		want int
	}{
		{"mpeg1 stereo", [4]byte{0xFF, 0xFB, 0x90, 0x00}, 32},
		{"mpeg1 mono", [4]byte{0xFF, 0xFB, 0x90, 0xC0}, 17},
		{"mpeg2 stereo", [4]byte{0xFF, 0xF3, 0x90, 0x00}, 17},
		{"mpeg2 mono", [4]byte{0xFF, 0xF3, 0x90, 0xC0}, 9},
		{"mpeg2.5 mono", [4]byte{0xFF, 0xE3, 0x90, 0xC0}, 9},
		{"layer II", [4]byte{0xFF, 0xFE, 0x90, 0x00}, 0},
		{"bad sync", [4]byte{0x00, 0xFB, 0x90, 0x00}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mpegFrameSideInfoSize(tt.hdr); got != tt.want {
				t.Fatalf("mpegFrameSideInfoSize(%x) = %d, want %d", tt.hdr, got, tt.want)
			}
		})
	}
}

// u32be encodes v as four big-endian bytes.
func u32be(v uint32) []byte {
	return []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
}

// buildXingMP3 returns an in-memory MP3 with a 5-byte ID3v2 tag (audioStart =
// 15), an MPEG1 Layer III stereo frame carrying a Xing/Info header, and the
// audio payload padded to exactly audioBytes bytes. magic selects "Xing" or
// "Info".
func buildXingMP3(toc [100]byte, audioBytes, frames uint32, magic string) []byte {
	data := make([]byte, 0, 15+int(audioBytes))
	// ID3v2.4 header, syncsafe size 5.
	data = append(data, 'I', 'D', '3', 0x04, 0x00, 0x00, 0, 0, 0, 5)
	data = append(data, 'T', 'A', 'G', 'X', 'X')
	// MPEG1 Layer III stereo frame header (128 kbps, 44.1 kHz).
	data = append(data, 0xFF, 0xFB, 0x90, 0x00)
	data = append(data, make([]byte, 32)...) // side info
	data = append(data, magic...)
	data = append(data, 0, 0, 0, 0x07)        // flags: frames | bytes | toc
	data = append(data, u32be(frames)...)     // frame count
	data = append(data, u32be(audioBytes)...) // byte count
	data = append(data, toc[:]...)
	pad := int(audioBytes) - (len(data) - 15)
	data = append(data, make([]byte, pad)...)
	return data
}

func rampTOC() [100]byte {
	var toc [100]byte
	for i := range toc {
		toc[i] = byte(i)
	}
	return toc
}

func TestXingSeekTable(t *testing.T) {
	nb := newCompletedTestNavBuffer(t, buildXingMP3(rampTOC(), 25600, 10000, "Xing"))
	table := nb.xingSeekTable()
	if table == nil {
		t.Fatal("xingSeekTable() = nil, want a parsed table")
	}
	if table.audioBytes != 25600 {
		t.Fatalf("audioBytes = %d, want 25600", table.audioBytes)
	}
	if table.frames != 10000 {
		t.Fatalf("frames = %d, want 10000", table.frames)
	}
	if table.totalTime <= 0 {
		t.Fatalf("totalTime = %v, want > 0", table.totalTime)
	}
	if !table.vbr {
		t.Fatalf("vbr = false, want true for a \"Xing\" header")
	}
	for _, tt := range []struct {
		frac float64
		want int64
	}{
		{0, 0},
		{0.25, 2500},
		{0.5, 5000},
		{0.995, 17750},
		{1, 25600},
	} {
		if got := table.byteOffset(tt.frac); got != tt.want {
			t.Fatalf("byteOffset(%v) = %d, want %d", tt.frac, got, tt.want)
		}
	}
}

func TestXingSeekTableInfoMagic(t *testing.T) {
	// CBR files use the "Info" magic but the header layout is identical.
	nb := newCompletedTestNavBuffer(t, buildXingMP3(rampTOC(), 25600, 10000, "Info"))
	if table := nb.xingSeekTable(); table == nil || table.audioBytes != 25600 || table.vbr {
		t.Fatalf("xingSeekTable() = %+v, want a parsed CBR table (vbr=false) with audioBytes 25600", table)
	}
}

func TestXingSeekTableAbsent(t *testing.T) {
	// ID3v2 tag followed by raw bytes that are not a valid MPEG frame: the
	// buffer has no Xing header.
	data := append([]byte{'I', 'D', '3', 0x04, 0x00, 0x00, 0, 0, 0, 0}, make([]byte, 512)...)
	if nb := newCompletedTestNavBuffer(t, data); nb.xingSeekTable() != nil {
		t.Fatal("xingSeekTable() != nil, want nil for a headerless MP3")
	}
}

func TestXingSeekTableUnfilledTOC(t *testing.T) {
	// An all-zero TOC means the encoder could not fill the table; it must not
	// be used.
	var zero [100]byte
	if nb := newCompletedTestNavBuffer(t, buildXingMP3(zero, 25600, 10000, "Xing")); nb.xingSeekTable() != nil {
		t.Fatal("xingSeekTable() != nil, want nil for an all-zero TOC")
	}
}

func TestXingSeekTableDecreasingTOC(t *testing.T) {
	// A TOC entry lower than its predecessor maps a later seek fraction to an
	// earlier byte; the table must be rejected for the proportional fallback.
	toc := rampTOC()
	toc[51] = 10 // toc[50]=50, toc[51]=10: decreasing
	if nb := newCompletedTestNavBuffer(t, buildXingMP3(toc, 25600, 10000, "Xing")); nb.xingSeekTable() != nil {
		t.Fatal("xingSeekTable() != nil, want nil for a decreasing TOC")
	}
}

func TestByteOffsetForXing(t *testing.T) {
	// MPEG1 fixture (1152 samples/frame, 44.1 kHz): 10000 frames = 11,520,000
	// PCM sample frames. Seek to half of that.
	nb := newCompletedTestNavBuffer(t, buildXingMP3(rampTOC(), 25600, 10000, "Xing"))
	s := &navFFmpegStreamer{nb: nb, sr: 44100}
	s.total.Store(10000 * 1152)
	// frac 0.5 -> byteOffset(0.5) = 5000, plus audioStart 15.
	if got, want := s.byteOffsetFor(10000*1152/2), int64(15+5000); got != want {
		t.Fatalf("byteOffsetFor(%d) = %d, want %d", 10000*1152/2, got, want)
	}
}

func TestByteOffsetForProportional(t *testing.T) {
	// CBR MP3 with an ID3v2 tag and a valid Layer III frame but no Xing header:
	// the proportional mapping within the audio region is the fallback.
	data := []byte{'I', 'D', '3', 0x04, 0x00, 0x00, 0, 0, 0, 5}
	data = append(data, 'T', 'A', 'G', 'X', 'X')  // audioStart = 15
	data = append(data, 0xFF, 0xFB, 0x90, 0x00)   // MPEG1 Layer III stereo header
	data = append(data, make([]byte, 32+9964)...) // side info + non-Xing body
	nb := newCompletedTestNavBuffer(t, data)
	s := &navFFmpegStreamer{nb: nb}
	s.total.Store(1000)
	// audioStart 15, audioLen 10000, frac 0.5 -> 15 + 5000.
	if got, want := s.byteOffsetFor(500), int64(15+5000); got != want {
		t.Fatalf("byteOffsetFor(500) = %d, want %d", got, want)
	}
}

func TestByteOffsetForUsesXingFrames(t *testing.T) {
	// The encoded duration (20000 MPEG frames) overrides a short metadata
	// hint (10000 frames). A seek to a quarter of the true audio lands at
	// frac 0.25, not the hint's 0.5.
	nb := newCompletedTestNavBuffer(t, buildXingMP3(rampTOC(), 25600, 20000, "Xing"))
	s := &navFFmpegStreamer{nb: nb, sr: 44100}
	s.total.Store(10000 * 1152) // short hint, in PCM frames
	// True total: 20000*1152 PCM frames; a quarter of that.
	seekPos := 20000 * 1152 / 4
	// frac 0.25 -> byteOffset(0.25) = 2500, plus audioStart 15.
	if got, want := s.byteOffsetFor(seekPos), int64(15+2500); got != want {
		t.Fatalf("byteOffsetFor(%d) = %d, want %d", seekPos, got, want)
	}
}

func TestByteOffsetForCBRUsesProportional(t *testing.T) {
	// An "Info" (CBR) table must not route through the quantized 8-bit TOC:
	// proportional mapping is exact for CBR. frac 0.5 -> 15 + 0.5*25600.
	nb := newCompletedTestNavBuffer(t, buildXingMP3(rampTOC(), 25600, 10000, "Info"))
	s := &navFFmpegStreamer{nb: nb, sr: 44100}
	s.total.Store(10000 * 1152)
	if got, want := s.byteOffsetFor(10000*1152/2), int64(15+12800); got != want {
		t.Fatalf("byteOffsetFor(%d) = %d, want %d (proportional, not TOC)", 10000*1152/2, got, want)
	}
}

func TestXingSeekTableInvalidSampleRate(t *testing.T) {
	// byte2 = 0x9C sets a reserved sample-rate index (3); the header still
	// passes the Layer III sync check, so the sample-rate lookup must not panic.
	data := buildXingMP3(rampTOC(), 25600, 10000, "Xing")
	data[17] = 0x9C
	if nb := newCompletedTestNavBuffer(t, data); nb.xingSeekTable() != nil {
		t.Fatal("xingSeekTable() != nil for a reserved sample-rate index, want nil")
	}
}

func TestXingSeekTableOversizedByteCount(t *testing.T) {
	// A Xing header whose "bytes" field claims more audio than the buffer
	// holds must be rejected so a seek never waits for a byte past the end.
	data := []byte{'I', 'D', '3', 0x04, 0x00, 0x00, 0, 0, 0, 0} // audioStart = 10
	data = append(data, 0xFF, 0xFB, 0x90, 0x00)                 // MPEG1 Layer III stereo
	data = append(data, make([]byte, 32)...)                    // side info
	data = append(data, 'X', 'i', 'n', 'g')
	data = append(data, 0, 0, 0, 0x07) // frames | bytes | toc
	data = append(data, u32be(10000)...)
	data = append(data, u32be(1_000_000)...) // byte count far beyond the download
	toc := rampTOC()
	data = append(data, toc[:]...)
	data = append(data, make([]byte, 4096)...)
	if nb := newCompletedTestNavBuffer(t, data); nb.xingSeekTable() != nil {
		t.Fatal("xingSeekTable() != nil for an oversized byte count, want nil")
	}
}

func TestIsMP3RejectsADTS(t *testing.T) {
	// AAC/ADTS shares the 0xFFF sync with MP3 but is not Layer III.
	nb := newCompletedTestNavBuffer(t, []byte{0xFF, 0xF1, 0x50, 0x80, 0x00, 0x00, 0x00})
	if nb.isMP3() {
		t.Fatal("isMP3() = true for an ADTS header, want false")
	}
	// An ID3v2 tag followed by ADTS is still not MP3.
	data := []byte{'I', 'D', '3', 0x04, 0x00, 0x00, 0, 0, 0, 5}
	data = append(data, 'T', 'A', 'G', 'X', 'X')
	data = append(data, 0xFF, 0xF1, 0x50, 0x80)
	if nb2 := newCompletedTestNavBuffer(t, data); nb2.isMP3() {
		t.Fatal("isMP3() = true for ID3+ADTS, want false")
	}
}

func TestRecentRateExpiresStale(t *testing.T) {
	// A pause stops new samples, so a newest sample older than the window must
	// yield no recent-rate estimate (callers fall back to the average).
	now := time.Now()
	b := &navBuffer{rateSamples: []rateSample{
		{at: now.Add(-2 * time.Minute), bytes: 0},
		{at: now.Add(-90 * time.Second), bytes: 1000},
		{at: now.Add(-60 * time.Second), bytes: 2000},
	}}
	if got := b.recentRate(); got != 0 {
		t.Fatalf("recentRate() = %v, want 0 for a stale sample window", got)
	}
}

func TestRecentRateFresh(t *testing.T) {
	now := time.Now()
	b := &navBuffer{rateSamples: []rateSample{
		{at: now.Add(-10 * time.Second), bytes: 0},
		{at: now.Add(-5 * time.Second), bytes: 500},
	}}
	if got := b.recentRate(); got != 100 {
		t.Fatalf("recentRate() = %v, want 100", got)
	}
}
