package player

import "time"

// Transport controls track playback, preloading, seeking, and stream state.
type Transport interface {
	// Playback control. The player picks the pipeline for each path.
	PlayAt(path string, knownDuration, offset time.Duration) error
	SetPlaybackGeneration(generation uint64)
	PlayAtForGeneration(path string, knownDuration, offset time.Duration, generation uint64) error
	MissedStart() (time.Duration, error)
	BeginPreload() uint64
	PreloadForGeneration(path string, knownDuration time.Duration, generation uint64) error
	ClearPreload()
	Stop()
	Close()
	TogglePause()

	// Seeking
	Seek(d time.Duration) error
	CancelSeek()
	SeekYTDL(d time.Duration) error
	CancelSeekYTDL()

	// State queries
	IsPlaying() bool
	IsPaused() bool
	Drained() bool
	HasPreload() bool
	Seekable() bool
	IsYTDLSeek() bool
	SeekWaits() bool
	IsLiveStream() bool
	GaplessAdvanced() bool
	LastPlayedDuration() time.Duration

	// Stream info
	StreamErr() error
	StreamTitle() string
	StreamTitleICY() bool
	StreamBytes() (downloaded, total int64)
}

// Clock reports the live playback position and track duration.
type Clock interface {
	Position() time.Duration
	Duration() time.Duration
	PositionAndDuration() (time.Duration, time.Duration)
}

// AudioControls adjusts volume, playback speed, mono downmix, and the 10-band EQ.
type AudioControls interface {
	SetVolumeMin(db float64)
	VolumeMin() float64
	SetVolume(db float64)
	Volume() float64
	SetMuted(bool)
	Muted() bool

	SetSpeed(ratio float64)
	Speed() float64
	TrackSpeed() float64

	ToggleMono()
	Mono() bool

	SetEQBand(band int, dB float64)
	EQBands() [10]float64
}

// VisualizerTap extracts recent audio samples and sample rates for visualizers.
type VisualizerTap interface {
	SamplesInto(dst []float64) int
	WaveformSamplesInto(dst []float64) int
	StereoSamplesInto(dst [][2]float64) int
	SampleRate() int
	DecodedSampleRate() int
}

// Engine is the full playback interface used by the TUI model. It composes
// Transport, Clock, AudioControls, and VisualizerTap, is satisfied by *Player,
// and can be replaced with a mock for testing.
type Engine interface {
	Transport
	Clock
	AudioControls
	VisualizerTap
}

// Compile-time checks that *Player satisfies Engine and each role interface.
var (
	_ Transport     = (*Player)(nil)
	_ Clock         = (*Player)(nil)
	_ AudioControls = (*Player)(nil)
	_ VisualizerTap = (*Player)(nil)
	_ Engine        = (*Player)(nil)
)
