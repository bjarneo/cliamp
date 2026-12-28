package audioinfo

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func writeTemp(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func makeWAV(sampleRate, channels, bits, dataBytes int) []byte {
	byteRate := sampleRate * channels * bits / 8
	var out []byte
	out = append(out, "RIFF"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(36+dataBytes))
	out = append(out, "WAVE"...)
	out = append(out, "fmt "...)
	out = binary.LittleEndian.AppendUint32(out, 16)
	out = binary.LittleEndian.AppendUint16(out, 1)
	out = binary.LittleEndian.AppendUint16(out, uint16(channels))
	out = binary.LittleEndian.AppendUint32(out, uint32(sampleRate))
	out = binary.LittleEndian.AppendUint32(out, uint32(byteRate))
	out = binary.LittleEndian.AppendUint16(out, uint16(channels*bits/8))
	out = binary.LittleEndian.AppendUint16(out, uint16(bits))
	out = append(out, "data"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(dataBytes))
	out = append(out, make([]byte, dataBytes)...)
	return out
}

func makeFLAC(sampleRate int, totalSamples uint64) []byte {
	out := append([]byte("fLaC"), 0x80, 0, 0, 34)
	si := make([]byte, 34)
	word := uint64(sampleRate)<<44 | 1<<41 | 15<<36 | totalSamples
	binary.BigEndian.PutUint64(si[10:18], word)
	return append(out, si...)
}

func makeMP4(timescale uint32, duration uint32) []byte {
	box := func(typ string, body []byte) []byte {
		out := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
		out = append(out, typ...)
		return append(out, body...)
	}
	mvhd := make([]byte, 20)
	binary.BigEndian.PutUint32(mvhd[12:16], timescale)
	binary.BigEndian.PutUint32(mvhd[16:20], duration)
	moov := box("moov", box("mvhd", mvhd))
	return append(box("ftyp", []byte("M4A \x00\x00\x00\x00")), moov...)
}

func mp3Header(bitrateIdx, sampleRateIdx, pad byte) []byte {
	return []byte{0xFF, 0xFB, bitrateIdx<<4 | sampleRateIdx<<2 | pad<<1, 0}
}

func makeXingMP3(frames uint32) []byte {
	frame := make([]byte, 417)
	copy(frame, mp3Header(9, 0, 0))
	xoff := 4 + 32
	copy(frame[xoff:], "Xing")
	binary.BigEndian.PutUint32(frame[xoff+4:], 1)
	binary.BigEndian.PutUint32(frame[xoff+8:], frames)
	tag := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, 5}
	tag = append(tag, []byte("TAGXX")...)
	return append(tag, frame...)
}

func makeCBRMP3(frames int) []byte {
	// 32 kbps MPEG1 Layer III at 44100 Hz: 104-byte frames, 1152 samples.
	frame := mp3Header(1, 0, 0)
	var out []byte
	for range frames {
		out = append(out, frame...)
		out = append(out, make([]byte, 100)...)
	}
	return out
}

func TestNativeDuration(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want int
	}{
		{"WAV", makeWAV(16000, 2, 16, 64000*123), 123},
		{"FLAC", makeFLAC(44100, 44100*77), 77},
		{"MP4", makeMP4(1000, 61500), 61},
		{"Xing MP3", makeXingMP3(1000), 26},
		{"CBR MP3", makeCBRMP3(500), 13},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeTemp(t, "song.bin", tt.data)
			got, ok := nativeDuration(path)
			if !ok || got != tt.want {
				t.Fatalf("nativeDuration() = %d, %v; want %d, true", got, ok, tt.want)
			}
		})
	}
}

func TestNativeDurationFallsBack(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{"text", []byte("not an audio file")},
		{"empty", nil},
		{"truncated WAV", makeWAV(16000, 2, 16, 32000)[:30]},
		{"truncated FLAC", makeFLAC(44100, 44100*3)[:20]},
		{"truncated MP4", makeMP4(1000, 5000)[:10]},
		{"MP3 with no frames", []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, 5}},
		{"MP3 with bad header", []byte{0xFF, 0xFB, 0xFF, 0x00}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeTemp(t, "song.bin", tt.data)
			if _, ok := nativeDuration(path); ok {
				t.Fatalf("nativeDuration() accepted %s", tt.name)
			}
		})
	}
}

// The persisted cache survives a new Cache and does not probe again until the
// file changes.
func TestCachePersists(t *testing.T) {
	dir, probed := fakeFFprobe(t, `:`)
	path := writeLength(t, filepath.Join(dir, "song.mp3"), "61.5")
	store := filepath.Join(t.TempDir(), "nested", "durations.json")

	var c Cache
	c.SetStore(store)
	if got := c.Durations(t.Context(), []string{path})[path]; got != 61 {
		t.Fatalf("first length = %d, want 61", got)
	}
	if got := probed(); got == "" {
		t.Fatal("first read did not use ffprobe")
	}
	if _, err := os.Stat(store); err != nil {
		t.Fatalf("cache file: %v", err)
	}
	var c2 Cache
	c2.SetStore(store)
	if got := c2.Durations(t.Context(), []string{path})[path]; got != 61 {
		t.Fatalf("persisted length = %d, want 61", got)
	}
	if got := probed(); got != "" {
		t.Fatalf("persisted read used ffprobe: %q", got)
	}
	// A change to the file invalidates both the memory and the stored entry.
	writeLength(t, path, "100.5")
	var c3 Cache
	c3.SetStore(store)
	if got := c3.Durations(t.Context(), []string{path})[path]; got != 100 {
		t.Fatalf("changed length = %d, want 100", got)
	}
	if got := probed(); got == "" {
		t.Fatal("changed file did not use ffprobe")
	}
}
