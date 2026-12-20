package player

// CaptureSinkPrefix starts the name of each null sink that cliamp creates to
// capture Soloist audio. cliamp records these sinks, so playing into one makes
// an audio loop.
const CaptureSinkPrefix = "cliamp_soloist_"

// AudioDevice represents an available audio output device (sink/endpoint).
type AudioDevice struct {
	Index       int
	Name        string // internal identifier (sink name, UID, or device ID)
	Description string // human-readable label
	Active      bool   // true when this is the current default
}
