package player

import (
	"os"
	"os/exec"
	"path/filepath"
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
// 15), an MPEG1 Layer III stereo frame carrying a Xing/Info header (frames and
// bytes fields, no seek table), and the audio payload padded to exactly
// audioBytes bytes. magic selects "Xing" (VBR) or "Info" (CBR).
func buildXingMP3(audioBytes, frames uint32, magic string) []byte {
	data := make([]byte, 0, 15+int(audioBytes))
	// ID3v2.4 header, syncsafe size 5.
	data = append(data, 'I', 'D', '3', 0x04, 0x00, 0x00, 0, 0, 0, 5)
	data = append(data, 'T', 'A', 'G', 'X', 'X')
	// MPEG1 Layer III stereo frame header (128 kbps, 44.1 kHz).
	data = append(data, 0xFF, 0xFB, 0x90, 0x00)
	data = append(data, make([]byte, 32)...) // side info
	data = append(data, magic...)
	data = append(data, 0, 0, 0, 0x03)        // flags: frames | bytes
	data = append(data, u32be(frames)...)     // frame count
	data = append(data, u32be(audioBytes)...) // byte count
	pad := int(audioBytes) - (len(data) - 15)
	data = append(data, make([]byte, pad)...)
	return data
}

func TestXingSeekTable(t *testing.T) {
	nb := newCompletedTestNavBuffer(t, buildXingMP3(25600, 10000, "Xing"))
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
}

func TestXingSeekTableInfoMagic(t *testing.T) {
	// CBR files use the "Info" magic; the header layout is identical.
	nb := newCompletedTestNavBuffer(t, buildXingMP3(25600, 10000, "Info"))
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

func TestXingSeekTableInvalidSampleRate(t *testing.T) {
	// byte2 = 0x9C sets a reserved sample-rate index (3); the header still
	// passes the Layer III sync check, so the sample-rate lookup must not panic.
	data := buildXingMP3(25600, 10000, "Xing")
	data[17] = 0x9C
	if nb := newCompletedTestNavBuffer(t, data); nb.xingSeekTable() != nil {
		t.Fatal("xingSeekTable() != nil for a reserved sample-rate index, want nil")
	}
}

func TestXingSeekTableOversizedByteCount(t *testing.T) {
	// A header whose "bytes" field claims more audio than the buffer holds
	// must be rejected so a seek never waits for a byte past the end.
	data := []byte{'I', 'D', '3', 0x04, 0x00, 0x00, 0, 0, 0, 0} // audioStart = 10
	data = append(data, 0xFF, 0xFB, 0x90, 0x00)                 // MPEG1 Layer III stereo
	data = append(data, make([]byte, 32)...)                    // side info
	data = append(data, 'X', 'i', 'n', 'g')
	data = append(data, 0, 0, 0, 0x03) // frames | bytes
	data = append(data, u32be(10000)...)
	data = append(data, u32be(1_000_000)...) // byte count far beyond the download
	data = append(data, make([]byte, 4096)...)
	if nb := newCompletedTestNavBuffer(t, data); nb.xingSeekTable() != nil {
		t.Fatal("xingSeekTable() != nil for an oversized byte count, want nil")
	}
}

func TestByteOffsetForCBR(t *testing.T) {
	// CBR ("Info") resumes from a byte offset: proportional mapping is exact.
	// MPEG1 = 1152 samples/frame; 10000 frames = 11,520,000 PCM frames at
	// 44.1 kHz. Half of that -> frac 0.5 -> audioStart 15 + 0.5*25600.
	nb := newCompletedTestNavBuffer(t, buildXingMP3(25600, 10000, "Info"))
	s := &navFFmpegStreamer{nb: nb, sr: 44100}
	if got, want := s.byteOffsetFor(10000*1152/2), int64(15+12800); got != want {
		t.Fatalf("byteOffsetFor(%d) = %d, want %d", 10000*1152/2, got, want)
	}
}

func TestByteOffsetForVBRFallsBack(t *testing.T) {
	// VBR ("Xing") must not use a byte offset: the proportional mapping drifts,
	// so the exact -ss path is kept (byteOffsetFor returns 0).
	nb := newCompletedTestNavBuffer(t, buildXingMP3(25600, 10000, "Xing"))
	s := &navFFmpegStreamer{nb: nb, sr: 44100}
	if got := s.byteOffsetFor(10000 * 1152 / 2); got != 0 {
		t.Fatalf("byteOffsetFor() = %d for VBR, want 0 (fall back to -ss)", got)
	}
}

func TestByteOffsetForNoTableFallsBack(t *testing.T) {
	// A valid MP3 without a Xing/Info header cannot be confirmed CBR, so the
	// byte-offset path is not used.
	data := []byte{'I', 'D', '3', 0x04, 0x00, 0x00, 0, 0, 0, 5}
	data = append(data, 'T', 'A', 'G', 'X', 'X') // audioStart = 15
	data = append(data, 0xFF, 0xFB, 0x90, 0x00)  // MPEG1 Layer III stereo header
	data = append(data, make([]byte, 32+512)...) // side info + payload, no Xing magic
	nb := newCompletedTestNavBuffer(t, data)
	s := &navFFmpegStreamer{nb: nb, sr: 44100}
	if got := s.byteOffsetFor(500); got != 0 {
		t.Fatalf("byteOffsetFor(500) = %d for headerless MP3, want 0", got)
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

func TestMpegFrameInfo(t *testing.T) {
	tests := []struct {
		name        string
		hdr         [4]byte
		wantSize    int
		wantSamples int
		wantRate    int
		wantOK      bool
	}{
		{"mpeg1 128kbps 44.1kHz no pad", [4]byte{0xFF, 0xFB, 0x90, 0x00}, 417, 1152, 44100, true},
		{"mpeg1 128kbps 44.1kHz pad", [4]byte{0xFF, 0xFB, 0x92, 0x00}, 418, 1152, 44100, true},
		{"mpeg1 320kbps 48kHz", [4]byte{0xFF, 0xFB, 0xE4, 0x00}, 960, 1152, 48000, true},
		{"mpeg2 64kbps 22.05kHz", [4]byte{0xFF, 0xF3, 0x80, 0x00}, 208, 576, 22050, true},
		{"free bitrate rejected", [4]byte{0xFF, 0xFB, 0x00, 0x00}, 0, 0, 0, false},
		{"bad bitrate 15 rejected", [4]byte{0xFF, 0xFB, 0xF0, 0x00}, 0, 0, 0, false},
		{"reserved sample rate rejected", [4]byte{0xFF, 0xFB, 0x9C, 0x00}, 0, 0, 0, false},
		{"reserved version rejected", [4]byte{0xFF, 0xEB, 0x90, 0x00}, 0, 0, 0, false},
		{"layer II rejected", [4]byte{0xFF, 0xFD, 0x90, 0x00}, 0, 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			size, samples, rate, ok := mpegFrameInfo(tt.hdr)
			if ok != tt.wantOK || size != tt.wantSize || samples != tt.wantSamples || rate != tt.wantRate {
				t.Fatalf("mpegFrameInfo(%x) = (%d, %d, %d, %v), want (%d, %d, %d, %v)",
					tt.hdr, size, samples, rate, ok, tt.wantSize, tt.wantSamples, tt.wantRate, tt.wantOK)
			}
		})
	}
}

func TestByteOffsetForVBRScansFrameHeaders(t *testing.T) {
	// Build a synthetic VBR MP3 with:
	// - 15-byte ID3v2 header
	// - 1 Xing metadata frame (417 bytes, MPEG1 128kbps 44.1kHz) -> skipped
	// - 10 audio frames at 128 kbps (417 bytes each)
	// - 10 audio frames at 320 kbps (1044 bytes each, 144*320000/44100=1044)
	// - 10 audio frames at 192 kbps with padding (627 bytes each, 144*192000/44100+1=627)
	var data []byte
	data = append(data, 'I', 'D', '3', 0x04, 0x00, 0x00, 0, 0, 0, 5)
	data = append(data, 'T', 'A', 'G', 'X', 'X') // audioStart = 15

	xingFrame := make([]byte, 417)
	copy(xingFrame[:4], []byte{0xFF, 0xFB, 0x90, 0x00})
	copy(xingFrame[36:40], "Xing")
	xingFrame[43] = 0x03
	copy(xingFrame[44:48], u32be(30))
	data = append(data, xingFrame...)

	firstAudioOffset := int64(len(data)) // 15 + 417 = 432
	appendFrames := func(hdr [4]byte, count int) int64 {
		size, _, _, ok := mpegFrameInfo(hdr)
		if !ok {
			t.Fatalf("invalid test frame header %x", hdr)
		}
		for range count {
			frame := make([]byte, size)
			copy(frame[:4], hdr[:])
			data = append(data, frame...)
		}
		return int64(len(data))
	}
	after128 := appendFrames([4]byte{0xFF, 0xFB, 0x90, 0x00}, 10) // 10 * 417 = 4170
	after320 := appendFrames([4]byte{0xFF, 0xFB, 0xE0, 0x00}, 10) // 10 * 1044 = 10440
	_ = appendFrames([4]byte{0xFF, 0xFB, 0xB2, 0x00}, 10)         // 10 * 627 = 6270

	nb := newCompletedTestNavBuffer(t, data)
	s := &navFFmpegStreamer{nb: nb, sr: 44100}

	// Frame 0 (first audio frame) returns 0 to start normally.
	if got := s.byteOffsetFor(500); got != 0 {
		t.Fatalf("byteOffsetFor(frame 0) = %d, want 0", got)
	}
	// Exact start of frame 10 (after 10 128kbps frames) -> after128.
	if got := s.byteOffsetFor(10 * 1152); got != after128 {
		t.Fatalf("byteOffsetFor(frame 10) = %d, want %d (firstAudio=%d)", got, after128, firstAudioOffset)
	}
	// Middle of frame 20 (first 192kbps padded frame) -> after320.
	if got := s.byteOffsetFor(20*1152 + 500); got != after320 {
		t.Fatalf("byteOffsetFor(frame 20.5) = %d, want %d", got, after320)
	}
	// Past the end of the downloaded frames -> falls back to 0 (-ss).
	if got := s.byteOffsetFor(40 * 1152); got != 0 {
		t.Fatalf("byteOffsetFor(past EOF) = %d, want 0", got)
	}
}

func TestByteOffsetForRealVBRMP3(t *testing.T) {
	if !ffmpegAvailable() {
		t.Skip("ffmpeg not installed")
	}
	// Generate a 6s VBR MP3: 3s silence (low bitrate ~32kbps) + 3s pink noise
	// (high bitrate ~256kbps), so byte density is strongly non-uniform.
	path := filepath.Join(t.TempDir(), "vbr.mp3")
	cmd := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "anullsrc=r=44100:cl=stereo:d=3",
		"-f", "lavfi", "-i", "anoisesrc=r=44100:c=pink:d=3",
		"-filter_complex", "[0:a][1:a]concat=n=2:v=0:a=1[a]",
		"-map", "[a]", "-c:a", "libmp3lame", "-q:a", "2", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg libmp3lame unavailable: %v (%s)", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	nb := newCompletedTestNavBuffer(t, data)
	table := nb.xingSeekTable()
	if table == nil || !table.vbr {
		t.Fatalf("expected VBR Xing header, got %+v", table)
	}

	s := &navFFmpegStreamer{nb: nb, sr: 44100}
	offset := s.byteOffsetFor(3 * 44100)
	if offset <= nb.audioStart() || offset >= int64(len(data)) {
		t.Fatalf("byteOffsetFor(3s) = %d, want inside (%d, %d)", offset, nb.audioStart(), len(data))
	}
	// Because the first 3s is silence and the second 3s is noise, the true 3s
	// frame boundary must sit well before the 50% midpoint of the file.
	midpoint := nb.audioStart() + table.audioBytes/2
	if offset >= midpoint {
		t.Fatalf("byteOffsetFor(3s) = %d >= midpoint %d; expected non-linear VBR boundary", offset, midpoint)
	}
	// Verify the returned offset points at a valid MPEG Layer III frame header.
	var hdr [4]byte
	copy(hdr[:], data[offset:offset+4])
	if _, _, _, ok := mpegFrameInfo(hdr); !ok {
		t.Fatalf("bytes at offset %d (%x) are not a valid MPEG frame header", offset, hdr)
	}
}
