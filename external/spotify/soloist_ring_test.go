package spotify

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"testing"
	"testing/iotest"
)

func TestPCMRingReadFloat32LE(t *testing.T) {
	frames := [][2]float64{{0.25, -0.25}, {0.5, -0.5}, {0.75, -0.75}}
	var raw []byte
	for _, f := range frames {
		raw = binary.LittleEndian.AppendUint32(raw, math.Float32bits(float32(f[0])))
		raw = binary.LittleEndian.AppendUint32(raw, math.Float32bits(float32(f[1])))
	}
	readErr := errors.New("read failed")

	tests := []struct {
		name    string
		src     io.Reader
		wantErr error
		want    [][2]float64
	}{
		{"whole frames", bytes.NewReader(raw), io.EOF, frames},
		{"frames split across reads", iotest.OneByteReader(bytes.NewReader(raw)), io.EOF, frames},
		{"partial last frame is dropped", bytes.NewReader(raw[:len(raw)-3]), io.EOF, frames[:2]},
		{"read error", io.MultiReader(bytes.NewReader(raw[:8]), iotest.ErrReader(readErr)), readErr, frames[:1]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ring := newPCMRing(1024)
			ring.SetActive(true)
			if err := ring.readFloat32LE(tt.src); !errors.Is(err, tt.wantErr) {
				t.Fatalf("readFloat32LE() error = %v, want %v", err, tt.wantErr)
			}
			got := make([][2]float64, 8)
			got = got[:ring.ReadFrames(got)]
			if len(got) != len(tt.want) {
				t.Fatalf("got %d frames, want %d", len(got), len(tt.want))
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("frame %d = %v, want %v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestPCMRingClearFailure(t *testing.T) {
	ring := newPCMRing(1024)
	ring.Fail(errors.New("capture ended"))
	if ring.Err() == nil {
		t.Fatal("Err() = nil after Fail")
	}
	ring.clearFailure()
	if err := ring.Err(); err != nil {
		t.Fatalf("Err() = %v after clearFailure", err)
	}
}
