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
type nativeDecoder struct {
	beep.StreamSeekCloser
	err error
}

func (d *nativeDecoder) Stream(samples [][2]float64) (n int, ok bool) {
	if d.err != nil {
		return 0, false
	}
	defer recoverDecoder(&d.err)
	return d.StreamSeekCloser.Stream(samples)
}

// Seek clears the error, so a decoder that failed can play from another
// position.
func (d *nativeDecoder) Seek(p int) (err error) {
	defer recoverDecoder(&err)
	if err := d.StreamSeekCloser.Seek(p); err != nil {
		return err
	}
	d.err = nil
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
