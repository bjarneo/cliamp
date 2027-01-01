package player

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func buildTestWAV(sampleRate, channels, bitsPerSample, numFrames int, extraChunk bool) []byte {
	blockAlign := channels * (bitsPerSample / 8)
	byteRate := sampleRate * blockAlign
	dataSize := numFrames * blockAlign

	var body bytes.Buffer
	body.WriteString("WAVE")
	if extraChunk {
		// Odd-sized LIST chunk to exercise RIFF word-alignment padding.
		body.WriteString("JUNK")
		_ = binary.Write(&body, binary.LittleEndian, uint32(5))
		body.Write([]byte("hello\x00"))
	}
	body.WriteString("fmt ")
	_ = binary.Write(&body, binary.LittleEndian, uint32(16))
	_ = binary.Write(&body, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(&body, binary.LittleEndian, uint16(channels))
	_ = binary.Write(&body, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&body, binary.LittleEndian, uint32(byteRate))
	_ = binary.Write(&body, binary.LittleEndian, uint16(blockAlign))
	_ = binary.Write(&body, binary.LittleEndian, uint16(bitsPerSample))

	body.WriteString("data")
	_ = binary.Write(&body, binary.LittleEndian, uint32(dataSize))
	pcm := make([]byte, dataSize)
	for i := range numFrames {
		// Encode frame index into sample bytes for offset verification.
		binary.LittleEndian.PutUint16(pcm[i*blockAlign:], uint16(i))
	}
	body.Write(pcm)

	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(body.Len()))
	out.Write(body.Bytes())
	return out.Bytes()
}

func TestWAVSeekPlan(t *testing.T) {
	// 44100 Hz, stereo, 16-bit PCM (4 bytes/frame), 10 seconds = 441000 frames.
	data := buildTestWAV(44100, 2, 16, 441000, true)
	nb := newCompletedTestNavBuffer(t, data)
	s := &navFFmpegStreamer{nb: nb, sr: 44100}

	// Extra JUNK chunk adds 8 + 5 + 1(pad) = 14 bytes -> dataStart = 44 + 14 = 58.
	plan := s.seekPlanFor(3 * 44100)
	wantOffset := int64(58 + 3*44100*4)
	if plan.byteOffset != wantOffset {
		t.Fatalf("byteOffset = %d, want %d", plan.byteOffset, wantOffset)
	}
	if len(plan.prefix) != 44 || string(plan.prefix[0:4]) != "RIFF" || string(plan.prefix[8:12]) != "WAVE" {
		t.Fatalf("unexpected WAV prefix header: len=%d", len(plan.prefix))
	}
	if plan.residualSecs != 0 {
		t.Fatalf("residualSecs = %v, want 0", plan.residualSecs)
	}
	wantRem := uint32(7 * 44100 * 4)
	if gotRem := binary.LittleEndian.Uint32(plan.prefix[40:44]); gotRem != wantRem {
		t.Fatalf("prefix data size = %d, want %d", gotRem, wantRem)
	}

	// Target past end of WAV falls back to zero plan.
	if past := s.seekPlanFor(11 * 44100); past.byteOffset != 0 {
		t.Fatalf("past-EOF WAV byteOffset = %d, want 0", past.byteOffset)
	}

	// Non-PCM audio format (e.g. ADPCM format 2) falls back to zero plan.
	adpcm := buildTestWAV(44100, 2, 16, 44100, false)
	binary.LittleEndian.PutUint16(adpcm[20:22], 2)
	nbADPCM := newCompletedTestNavBuffer(t, adpcm)
	if p := nbADPCM.wavSeekPlan(0.5); p.byteOffset != 0 {
		t.Fatalf("ADPCM wavSeekPlan byteOffset = %d, want 0", p.byteOffset)
	}
}

func TestWAVSeekPlanRealFFmpeg(t *testing.T) {
	if !ffmpegAvailable() {
		t.Skip("ffmpeg not installed")
	}
	// Build a 4s PCM WAV: 2s silence + 2s 440Hz sine, seek to 2.5s via plan.
	path := filepath.Join(t.TempDir(), "test.wav")
	cmd := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "anullsrc=r=44100:cl=stereo:d=2",
		"-f", "lavfi", "-i", "sine=f=440:r=44100:d=2",
		"-filter_complex", "[0:a][1:a]concat=n=2:v=0:a=1[a]",
		"-map", "[a]", "-c:a", "pcm_s16le", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg wav generation failed: %v (%s)", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	nb := newCompletedTestNavBuffer(t, data)
	plan := nb.wavSeekPlan(2.5)
	if plan.byteOffset == 0 || len(plan.prefix) != 44 {
		t.Fatalf("unexpected wavSeekPlan: %+v", plan)
	}

	sliced := append(append([]byte(nil), plan.prefix...), data[plan.byteOffset:]...)
	dec := exec.Command("ffmpeg", "-v", "error", "-i", "pipe:0", "-f", "s16le", "-ac", "2", "-ar", "44100", "pipe:1")
	dec.Stdin = bytes.NewReader(sliced)
	pcm, err := dec.Output()
	if err != nil {
		t.Fatalf("ffmpeg decode of sliced WAV failed: %v", err)
	}
	// 1.5s remaining at 44100Hz * 4 bytes/frame = 264,600 bytes.
	gotSecs := float64(len(pcm)) / float64(44100*4)
	if math.Abs(gotSecs-1.5) > 0.02 {
		t.Fatalf("decoded duration = %.4fs, want 1.500s", gotSecs)
	}
}

func TestFLACSeekPlanAndRealFFmpeg(t *testing.T) {
	if !ffmpegAvailable() {
		t.Skip("ffmpeg not installed")
	}
	// Generate a 6s FLAC via ffmpeg, inspect packet offset near 3s with ffprobe,
	// then splice a real SEEKTABLE metadata block into the FLAC header.
	dir := t.TempDir()
	flacPath := filepath.Join(dir, "test.flac")
	gen := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=f=440:r=44100:d=6",
		"-c:a", "flac", flacPath)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg flac generation failed: %v (%s)", err, out)
	}
	raw, err := os.ReadFile(flacPath)
	if err != nil {
		t.Fatal(err)
	}
	// Without a SEEKTABLE, flacSeekPlan falls back cleanly to zero.
	if p := newCompletedTestNavBuffer(t, raw).flacSeekPlan(3.0); p.byteOffset != 0 {
		t.Fatalf("FLAC without SEEKTABLE returned byteOffset=%d, want 0", p.byteOffset)
	}

	// Parse STREAMINFO and locate the first audio frame.
	if len(raw) < 42 || string(raw[:4]) != "fLaC" {
		t.Fatalf("unexpected FLAC header")
	}
	streamInfo := raw[8:42]
	pos := 4
	for {
		isLast := raw[pos]&0x80 != 0
		blen := int(raw[pos+1])<<16 | int(raw[pos+2])<<8 | int(raw[pos+3])
		pos += 4 + blen
		if isLast {
			break
		}
	}
	audioFrames := raw[pos:]

	// Find a real frame boundary past 2 seconds using ffprobe.
	probe := exec.Command("ffprobe", "-v", "error", "-show_entries", "packet=pts,pos", "-of", "csv=p=0", flacPath)
	probeOut, err := probe.Output()
	if err != nil {
		t.Skipf("ffprobe unavailable: %v", err)
	}
	var spSample, spAbsPos uint64
	for _, line := range bytes.Split(bytes.TrimSpace(probeOut), []byte("\n")) {
		parts := bytes.Split(line, []byte(","))
		if len(parts) != 2 {
			continue
		}
		var pts, ppos uint64
		for _, c := range parts[0] {
			pts = pts*10 + uint64(c-'0')
		}
		for _, c := range parts[1] {
			ppos = ppos*10 + uint64(c-'0')
		}
		if pts >= 2*44100 && ppos > uint64(pos) {
			spSample = pts
			spAbsPos = ppos
			break
		}
	}
	if spSample == 0 {
		t.Skip("could not locate seekpoint frame via ffprobe")
	}
	spRelOffset := spAbsPos - uint64(pos)

	// Reassemble FLAC with STREAMINFO + SEEKTABLE (two entries + placeholder) + audioFrames.
	var withTable bytes.Buffer
	withTable.WriteString("fLaC")
	withTable.Write([]byte{0x00, 0, 0, 34}) // STREAMINFO, not last
	withTable.Write(streamInfo)
	withTable.Write([]byte{0x83, 0, 0, 54}) // SEEKTABLE (3 * 18 = 54), last
	_ = binary.Write(&withTable, binary.BigEndian, uint64(0))
	_ = binary.Write(&withTable, binary.BigEndian, uint64(0))
	_ = binary.Write(&withTable, binary.BigEndian, uint16(4096))
	_ = binary.Write(&withTable, binary.BigEndian, spSample)
	_ = binary.Write(&withTable, binary.BigEndian, spRelOffset)
	_ = binary.Write(&withTable, binary.BigEndian, uint16(4096))
	_ = binary.Write(&withTable, binary.BigEndian, ^uint64(0)) // placeholder
	_ = binary.Write(&withTable, binary.BigEndian, uint64(0))
	_ = binary.Write(&withTable, binary.BigEndian, uint16(0))
	withTable.Write(audioFrames)

	flacBytes := withTable.Bytes()
	nb := newCompletedTestNavBuffer(t, flacBytes)
	s := &navFFmpegStreamer{nb: nb, sr: 44100}

	// Seek to 3.5s: should jump to spSample with residual = 3.5s - spSample/44100.
	plan := s.seekPlanFor(int(3.5 * 44100))
	wantFirstFrame := int64(4 + 38 + 58)
	if plan.byteOffset != wantFirstFrame+int64(spRelOffset) {
		t.Fatalf("byteOffset = %d, want %d", plan.byteOffset, wantFirstFrame+int64(spRelOffset))
	}
	wantResidual := 3.5 - float64(spSample)/44100.0
	if math.Abs(plan.residualSecs-wantResidual) > 0.001 {
		t.Fatalf("residualSecs = %.4f, want %.4f", plan.residualSecs, wantResidual)
	}

	// Feed prefix + mid-stream frames + output -ss residual to real ffmpeg and check decoded length = 2.5s.
	sliced := append(append([]byte(nil), plan.prefix...), flacBytes[plan.byteOffset:]...)
	dec := exec.Command("ffmpeg", "-v", "error", "-i", "pipe:0",
		"-ss", "1.000", "-f", "s16le", "-ac", "1", "-ar", "44100", "pipe:1")
	dec.Stdin = bytes.NewReader(sliced)
	pcm, err := dec.Output()
	if err != nil {
		t.Fatalf("ffmpeg decode of sliced FLAC failed: %v", err)
	}
	wantDur := 6.0 - float64(spSample)/44100.0 - 1.0
	gotDur := float64(len(pcm)) / float64(44100*2)
	if math.Abs(gotDur-wantDur) > 0.05 {
		t.Fatalf("decoded FLAC duration = %.3fs, want %.3fs", gotDur, wantDur)
	}
}
