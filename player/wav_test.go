package player

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/iotest"
)

// wavFile returns a WAV file at 44100 Hz. size is the data size in its header.
func wavFile(channels, bits int, size uint32, data []byte) []byte {
	align := channels * bits / 8
	b := []byte("RIFF")
	b = binary.LittleEndian.AppendUint32(b, 36+size)
	b = append(b, "WAVEfmt "...)
	b = binary.LittleEndian.AppendUint32(b, 16)
	b = binary.LittleEndian.AppendUint16(b, 1)
	b = binary.LittleEndian.AppendUint16(b, uint16(channels))
	b = binary.LittleEndian.AppendUint32(b, 44100)
	b = binary.LittleEndian.AppendUint32(b, uint32(44100*align))
	b = binary.LittleEndian.AppendUint16(b, uint16(align))
	b = binary.LittleEndian.AppendUint16(b, uint16(bits))
	b = append(b, "data"...)
	b = binary.LittleEndian.AppendUint32(b, size)
	return append(b, data...)
}

// quietTone returns frames of a stereo tone with a peak of 0.035.
func quietTone(frames, bits int) []byte {
	var data []byte
	for i := range frames {
		v := int32(0.035 * math.Sin(2*math.Pi*440*float64(i)/44100) * math.MaxInt32)
		sample := binary.LittleEndian.AppendUint32(nil, uint32(v))[4-bits/8:]
		data = append(append(data, sample...), sample...)
	}
	return data
}

// A pipe or an HTTP body can end a read inside a frame. The decoder dropped
// the rest of the frame there, and all later samples were noise.
func TestWAVReadEndsInsideFrame(t *testing.T) {
	for _, bits := range []int{16, 24} {
		t.Run(fmt.Sprintf("%d bit", bits), func(t *testing.T) {
			tone := quietTone(5000, bits)
			file := wavFile(2, bits, uint32(len(tone)), tone)
			stream := func(r io.Reader) [][2]float64 {
				d, _, err := decodeWithExt(io.NopCloser(r), ".wav")
				if err != nil {
					t.Fatal(err)
				}
				defer d.Close()
				var out [][2]float64
				// Half of 1001 frames ends inside a frame.
				buf := make([][2]float64, 1001)
				for range 20 {
					n, _ := d.Stream(buf)
					out = append(out, buf[:n]...)
				}
				return out
			}
			want := stream(bytes.NewReader(file))
			got := stream(iotest.HalfReader(bytes.NewReader(file)))
			if len(want) != 5000 || len(got) != len(want) {
				t.Fatalf("streamed %d samples, want %d of 5000", len(got), len(want))
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("sample %d = %v, want %v", i, got[i], want[i])
				}
			}
		})
	}
}

// A WAV stream can end before the size in its header. The decoder then returned
// no samples and no end, and the prefetch read it in an endless loop.
func TestWAVStreamEndsBeforeItsSize(t *testing.T) {
	file := wavFile(2, 16, 30*44100*4, quietTone(5000, 16))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(file)
		w.(http.Flusher).Flush()
		if r.URL.Path == "/dropped.wav" {
			panic(http.ErrAbortHandler)
		}
	}))
	defer srv.Close()

	tests := []struct {
		name, path string
		wantErr    bool
	}{
		{name: "complete response", path: "/complete.wav"},
		{name: "dropped connection", path: "/dropped.wav", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &Player{sr: 44100, bitDepth: 16, resampleQuality: 1}
			tp, err := p.buildPipeline(srv.URL+tt.path, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tp.close()
			streamToEnd(t, tp.stream)
			if err := tp.streamErr(); (err != nil) != tt.wantErr {
				t.Errorf("stream error = %v, want an error: %v", err, tt.wantErr)
			}
		})
	}
}

func TestShortWAVFileSeeksBackAfterItsEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "short.wav")
	if err := os.WriteFile(path, wavFile(2, 16, 30*44100*4, quietTone(5000, 16)), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := decodeWithExt(f, ".wav")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	buf := make([][2]float64, 4096)
	for _, start := range []int{0, 4000} {
		if err := d.Seek(start); err != nil {
			t.Fatal(err)
		}
		if frames := streamToEnd(t, d); frames != 5000-start {
			t.Errorf("from %d: streamed %d samples, want %d", start, frames, 5000-start)
		}
		if n, ok := d.Stream(buf); n != 0 || ok {
			t.Errorf("Stream = (%d, %v) after the end, want (0, false)", n, ok)
		}
	}
}

// The decoder takes the size of a chunk as a signed number. It panicked on a
// negative size, and on the largest odd size, which it rounds up.
func TestWAVDamagedChunkSize(t *testing.T) {
	tone := quietTone(100, 16)
	file := wavFile(2, 16, uint32(len(tone)), tone)
	for _, size := range []uint32{0x80000010, 0x7FFFFFFF} {
		chunk := binary.LittleEndian.AppendUint32([]byte("LIST"), size)
		damaged := slices.Concat(file[:36], chunk, file[36:])
		if _, _, err := decodeWithExt(io.NopCloser(bytes.NewReader(damaged)), ".wav"); err == nil {
			t.Errorf("chunk size %#x: no error", size)
		}
	}
}

// The decoder takes the data size as a signed number and plays nothing when
// the size is not above 0.
func TestWAVWithoutUsableDataSize(t *testing.T) {
	tone := quietTone(1000, 16)
	tests := []struct {
		name    string
		size    uint32
		data    []byte
		wantErr bool
	}{
		{name: "over 2 GiB", size: 2_200_000_000, data: tone, wantErr: true},
		{name: "written to a pipe", size: 0xFFFFFFFF, data: tone, wantErr: true},
		{name: "unfinished recording", size: 0, data: tone, wantErr: true},
		{name: "empty track", size: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := wavFile(2, 16, tt.size, tt.data)
			d, _, err := decodeWithExt(io.NopCloser(bytes.NewReader(file)), ".wav")
			if (err != nil) != tt.wantErr {
				t.Fatalf("decode error = %v, want an error: %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if n, ok := d.Stream(make([][2]float64, 8)); n != 0 || ok || d.Err() != nil {
				t.Errorf("Stream = (%d, %v) with error %v, want a clean end", n, ok, d.Err())
			}
		})
	}
}

// Len and Position divide by the frame size.
func TestWAVFrameSizeOfZero(t *testing.T) {
	tone := quietTone(1000, 16)
	file := wavFile(2, 16, uint32(len(tone)), tone)
	file[32] = 0
	if _, _, err := decodeWithExt(io.NopCloser(bytes.NewReader(file)), ".wav"); err == nil {
		t.Error("no error for a frame size of 0")
	}
}
