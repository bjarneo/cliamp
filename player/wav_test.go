package player

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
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
