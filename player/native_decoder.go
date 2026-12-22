package player

import (
	"fmt"
	"runtime/debug"

	"github.com/gopxl/beep/v2"

	"github.com/bjarneo/cliamp/applog"
)

// nativeDecoder guards a decoder that runs in this process. Such a decoder can
// panic on damaged audio data, and a panic on the audio goroutine ends the
// process and leaves the terminal in raw mode. nativeDecoder ends the track
// with an error instead.
//
// It also ends the track after a short read. The WAV decoder of beep returns
// no samples and no end when the data stops before the size in the header.
type nativeDecoder struct {
	beep.StreamSeekCloser
	ended bool
	err   error
}

func (d *nativeDecoder) Stream(samples [][2]float64) (n int, ok bool) {
	if d.ended || d.err != nil {
		return 0, false
	}
	defer recoverDecoder(&d.err)
	n, ok = d.StreamSeekCloser.Stream(samples)
	if n < len(samples) {
		d.ended, ok = true, n > 0
	}
	return n, ok
}

// Seek clears the end and the error, so the decoder can play from another
// position.
func (d *nativeDecoder) Seek(p int) (err error) {
	defer recoverDecoder(&err)
	if err := d.StreamSeekCloser.Seek(p); err != nil {
		return err
	}
	d.ended, d.err = false, nil
	return nil
}

func (d *nativeDecoder) Err() error {
	if d.err != nil {
		return d.err
	}
	return d.StreamSeekCloser.Err()
}

// recoverDecoder is deferred around a call of a native decoder. It stores a
// panic of the decoder in err.
func recoverDecoder(err *error) {
	if r := recover(); r != nil {
		applog.Error("player: decoder panicked: %v\n%s", r, debug.Stack())
		*err = fmt.Errorf("decoder failed: %v", r)
	}
}
