//go:build !linux

package spotify

import "errors"

const soloistCaptureSampleRate = 44100

// CanPipeWireCapture always returns false on non-Linux platforms, where
// Soloist plays directly through Core Audio (macOS) or WASAPI (Windows).
func CanPipeWireCapture() bool { return false }

type soloistCapture struct{}

func newSoloistCapture() (*soloistCapture, error) {
	return nil, errors.New("PipeWire capture is only supported on Linux")
}

func (c *soloistCapture) SinkName() string { return "" }
func (c *soloistCapture) Ring() *pcmRing   { return nil }
func (c *soloistCapture) Close()           {}
