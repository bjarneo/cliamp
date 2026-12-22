//go:build !linux && !darwin

package spotify

import (
	"context"
	"errors"
	"time"
)

const soloistCaptureSampleRate = 44100

// soloistCaptureProbe reports no PCM capture. Soloist plays directly through
// the OS audio output on this platform, such as WASAPI on Windows.
func soloistCaptureProbe(request bool) (mode, hint string) { return "", "" }

type soloistCapture struct{}

func newSoloistCapture() (*soloistCapture, error) {
	return nil, errors.New("audio capture is not supported on this platform")
}

func (c *soloistCapture) attach(int) error { return nil }

func (c *soloistCapture) waitReady(context.Context, time.Duration) (rate int, err error) {
	return soloistCaptureSampleRate, nil
}

func (c *soloistCapture) ended() bool      { return false }
func (c *soloistCapture) SinkName() string { return "" }
func (c *soloistCapture) Ring() *pcmRing   { return nil }
func (c *soloistCapture) Close()           {}
