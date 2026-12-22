package player

import (
	"errors"
	"strings"
)

// CaptureSinkPrefix starts the name of each null sink that cliamp creates to
// capture Soloist audio. cliamp records these sinks, so playing into one makes
// an audio loop.
const CaptureSinkPrefix = "cliamp_soloist_"

// DefaultAudioDevice is the name of the system default output in the list of
// devices. The output of cliamp follows it when the system default changes.
const DefaultAudioDevice = "default"

// AudioDevice represents an available audio output device (sink/endpoint).
type AudioDevice struct {
	Index       int
	Name        string // internal identifier (sink name, UID, or device ID)
	Description string // human-readable label
	Active      bool   // true when cliamp plays on this device
}

// ErrDeviceNotFound is wrapped by SwitchAudioDevice when no audio device has
// the given name.
var ErrDeviceNotFound = errors.New("not found")

// IsDefaultAudioDevice reports whether name selects the system default output.
func IsDefaultAudioDevice(name string) bool {
	return name == "" || strings.EqualFold(name, DefaultAudioDevice)
}
