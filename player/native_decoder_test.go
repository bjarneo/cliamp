package player

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gopxl/beep/v2"
)

// decoderType names a decoder. A native decoder gives the name of the decoder
// that it guards.
func decoderType(d beep.StreamSeekCloser) string {
	if n, ok := d.(*nativeDecoder); ok {
		d = n.StreamSeekCloser
	}
	return fmt.Sprintf("%T", d)
}

// panicDecoder panics while its data is damaged.
type panicDecoder struct {
	beep.StreamSeekCloser
	damaged bool
	streams int
}

func (d *panicDecoder) Stream(samples [][2]float64) (int, bool) {
	d.streams++
	if d.damaged {
		panic("index out of range")
	}
	return len(samples), true
}

func (d *panicDecoder) Seek(int) error {
	if d.damaged {
		panic("slice bounds out of range")
	}
	return nil
}

func (d *panicDecoder) Err() error { return nil }

func TestNativeDecoderTurnsPanicIntoError(t *testing.T) {
	inner := &panicDecoder{damaged: true}
	d := &nativeDecoder{StreamSeekCloser: inner}
	buf := make([][2]float64, 8)

	for range 2 {
		if n, ok := d.Stream(buf); n != 0 || ok {
			t.Fatalf("Stream = (%d, %v) on damaged data, want (0, false)", n, ok)
		}
	}
	if inner.streams != 1 {
		t.Errorf("the decoder got %d reads, want none after the panic", inner.streams)
	}
	if err := d.Err(); err == nil || !strings.Contains(err.Error(), "index out of range") {
		t.Errorf("Err() = %v, want the panic", err)
	}
	if err := d.Seek(0); err == nil || !strings.Contains(err.Error(), "slice bounds out of range") {
		t.Errorf("Seek() = %v, want the panic", err)
	}

	inner.damaged = false
	if err := d.Seek(0); err != nil {
		t.Fatal(err)
	}
	if n, ok := d.Stream(buf); n != len(buf) || !ok || d.Err() != nil {
		t.Errorf("Stream = (%d, %v) with error %v after a seek, want (%d, true)", n, ok, d.Err(), len(buf))
	}
}

// panicReader panics in the decoder that reads it.
type panicReader struct{}

func (panicReader) Read([]byte) (int, error) { panic("index out of range") }

func (panicReader) Close() error { return nil }

func TestDecoderOpenTurnsPanicIntoError(t *testing.T) {
	tests := []struct {
		name string
		open func(io.ReadCloser) error
	}{
		{"file", func(rc io.ReadCloser) error {
			_, _, err := decodeWithExt(rc, ".flac")
			return err
		}},
		{"probed MP3", func(rc io.ReadCloser) error {
			_, _, err := decodeMP3WithGapless(rc, mp3Gapless{})
			return err
		}},
		{"Ogg stream", func(rc io.ReadCloser) error {
			_, _, err := newChainedOggStreamer(rc, 44100, 1, nil)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.open(panicReader{}); err == nil || !strings.Contains(err.Error(), "index out of range") {
				t.Errorf("open = %v, want the panic", err)
			}
		})
	}
}
