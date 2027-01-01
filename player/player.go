package player

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/gopxl/beep/v2"
)

// Quality holds configurable audio output parameters.
type Quality struct {
	SampleRate      int // output sample rate in Hz (e.g. 44100, 48000)
	BufferMs        int // speaker buffer in milliseconds
	ResampleQuality int // beep resample quality factor (1–4)
	BitDepth        int // PCM bit depth for FFmpeg output: 16 or 32 (32 = lossless)
}

// StreamerFactory creates a beep.StreamSeekCloser for a custom URI scheme
// (e.g., spotify:track:xxx). Returns the streamer, its format, the track
// duration, and any error.
type StreamerFactory func(uri string) (beep.StreamSeekCloser, beep.Format, time.Duration, error)

// Interrupter is an optional interface of a streamer from a StreamerFactory
// whose Stream can block on network I/O. Stop and a track change call
// Interrupt before they take the speaker lock. Interrupt makes a blocked
// Stream return, and Stream then ends the track. Interrupt must not wait for
// Stream or take a lock that Stream holds. Close follows it.
type Interrupter interface {
	Interrupt()
}

// PauseNotifier is an optional interface of a streamer from a StreamerFactory
// backed by an external realtime source. TogglePause calls SetPaused outside
// the speaker lock so the external source pauses and resumes with the speaker.
type PauseNotifier interface {
	SetPaused(paused bool)
}

// LockFreeStatus is an optional interface of a streamer from a StreamerFactory
// whose Position, Len, and Err methods are thread-safe without holding the
// speaker lock.
type LockFreeStatus interface {
	LockFreeStatus()
}

// RealTime is an optional interface of a streamer from a StreamerFactory that
// gets its audio only in real time. The player plays it at 1.0x, because each
// other speed needs more or less audio than the source delivers.
type RealTime interface {
	RealTime()
}

// ExternalPlayer handles playback directly outside Beep's speaker chain, for
// example Spotify Soloist in direct OS-audio mode. Implementations must be
// safe for concurrent calls and must not block indefinitely in Stop, SetPaused,
// Seek, or SetVolume.
type ExternalPlayer interface {
	Play(ctx context.Context, uri string, knownDuration, offset time.Duration) error
	Stop()
	SetPaused(paused bool)
	Seek(d time.Duration) error
	SetVolume(db, minDB float64)
	PositionAndDuration() (pos, dur time.Duration)
	Drained() bool
	Seekable() bool
	Err() error
}

// ErrPreloadUnsupported reports that the track or active playback engine cannot
// open a second concurrent stream for gapless preloading.
var ErrPreloadUnsupported = errors.New("preload unsupported for source")

// ErrOutputLost reports that the audio output ended after a device error, for
// example because the sound server restarted. oto opens one output for each
// process, so only a restart of cliamp brings the sound back.
var ErrOutputLost = errors.New("audio output lost. Restart cliamp")

// Player is the audio engine managing the playback pipeline:
//
//	[Gapless] -> [Speed] -> [10x Biquad EQ] -> [Tap] -> [Volume + Mono] -> [Ctrl] -> speaker
//	     ↑
//	     ├─ current: [Decode A] → [Resample A]
//	     └─ next:    [Decode B] → [Resample B]  (preloaded)
//
// The tap sits before volume, so the visualizer sees the level before the
// volume gain and the mono downmix.
//
// Lock order: lifecycleMu, then the speaker lock, then mu, then
// gaplessStreamer.mu. A path can skip a lock, but it must not take them in a
// different order. The audio goroutine holds the speaker lock while it
// streams, and the gapless swap callback takes mu on that goroutine. So a
// path that holds mu must not call speaker.Lock. suspendMu is taken with no
// lock held or with only lifecycleMu held. speaker.Drop takes the speaker lock
// under suspendMu. navBuffer.mu and ytdl.mu are leaf locks. A decoder interrupt runs
// before speaker.Lock, so it must not take a lock that Stream holds.
// Close pipelines and wait for processes only after these locks are released.
type Player struct {
	replayGain      replayGainState
	mu              sync.Mutex
	lifecycleMu     sync.Mutex // serializes source commits without covering setup or process waits
	sr              beep.SampleRate
	gapless         *gaplessStreamer
	speeder         *atempoStreamer
	current         *trackPipeline // active track's resources
	nextPipeline    *trackPipeline // preloaded track's resources
	started         bool           // true after first speaker.Play()
	suspendMu       sync.Mutex     // guards suspended, suspendTimer, dropQueued and speaker suspend/resume/drop calls
	suspended       bool           // true when speaker.Suspend() has been called
	suspendTimer    *time.Timer    // suspends the speaker after the end of a track, or nil
	dropQueued      bool           // the suspended speaker holds samples of a stopped track or from before a seek; the next resume drops them
	ctrl            *beep.Ctrl
	volMin          atomic.Uint64 // dB floor stored as Float64bits, range [-90, 0]
	volume          atomic.Uint64 // dB stored as Float64bits, range [volMin, +6]
	muted           atomic.Bool
	speed           atomic.Uint64     // playback speed ratio as Float64bits; 1.0 = normal
	eqBands         [10]atomic.Uint64 // dB stored as math.Float64bits
	eqActive        atomic.Uint32     // bitmask of active EQ bands
	tap             atomic.Pointer[tap]
	tapDisabled     atomic.Bool // false means tap capture is enabled
	playing         atomic.Bool
	paused          atomic.Bool
	mono            atomic.Bool
	resampleQuality int
	bitDepth        int // 16 or 32
	tapBufferFrames int
	// speakerBufferFrames is the audio backend's buffer, in frames: the latency
	// between a frame reaching the tap and the same frame being heard.
	speakerBufferFrames int
	// audioReady is non-nil when NewDeferred initializes the output in the
	// background. It closes when the open ends; audioErr holds that result.
	audioReady chan struct{}
	audioErr   error

	gaplessAdvance atomic.Bool   // set when gapless transition fires
	playGen        atomic.Uint64 // current UI playback request; rejects stale asynchronous starts
	preloadGen     atomic.Uint64 // current preload request; rejects stale background preloads

	lastPlayedDuration time.Duration // real duration of the track finished by the last gapless swap

	ytdl ytdlCoordinator

	// seekCancelMu is a leaf lock guarding in-flight prepared ffmpeg seek
	// cancellation, so a superseding seek or Stop aborts an extended wait
	// immediately without waiting for Player.mu or speaker.Lock.
	seekCancelMu sync.Mutex
	seekCancel   context.CancelFunc
	seekGen      uint64

	streamTitle atomic.Value // stores string, set by ICY reader callback

	// The source registries are guarded by mu. Register writes them, and
	// buildPipeline reads them when a track starts.
	customFactories  map[string]StreamerFactory // URI scheme prefix -> factory (e.g. "spotify:" -> fn)
	externalPlayers  map[string]ExternalPlayer  // URI scheme prefix -> direct external playback engine
	noPreloadSchemes map[string]bool            // URI scheme prefixes that cannot preload concurrently
	hostHeaders      *httpclient.HostHeaders    // optional: custom headers for the stream requests of one server
	hostClientCache  *http.Client               // httpClient with hostHeaders; nil when hostHeaders is nil
	bufferedURLMatch func(string) bool          // optional: returns true for URLs needing navBuffer pipeline
	sourceResolvers  map[string]SourceResolver  // URI scheme prefix -> play-time source resolver (e.g. "tidal://")

	activeExt     ExternalPlayer     // active external player when playing outside Beep; guarded by mu
	extActive     atomic.Bool        // lock-free mirror of activeExt != nil for visualizer sample reads
	extPlayCancel context.CancelFunc // cancels an in-flight ExternalPlayer.Play; guarded by mu
	extPlayGen    uint64             // identifies the active ExternalPlayer.Play call; guarded by mu
	extPlayMu     sync.Mutex         // held for each ExternalPlayer.Play call; taken before lifecycleMu

	streamMetaResolver StreamMetadataResolver // optional: API-based now-playing for streams without ICY
	metaCancel         context.CancelFunc     // cancels the active metadata poller; guarded by mu
	metaGen            uint64                 // increments when metadata polling stops or starts, guarded by mu

	closing  atomic.Int32 // detached pipeline closes in flight; Close waits for them
	building atomic.Int32 // starts, preloads and yt-dlp seeks in flight; Close waits for them

	closeOnce sync.Once // sets closeEnd
	closeEnd  time.Time // end of the wait of Close for building
}

// StreamMetadataResolver matches a stream URL to a now-playing fetcher for
// broadcasters that carry no inline ICY metadata (e.g. NTS, FIP) and instead
// publish the current track via a separate JSON API. It returns a fetch
// function, the poll interval, and ok=false when the URL is not recognized.
type StreamMetadataResolver func(streamURL string) (fetch func(ctx context.Context) (string, error), interval time.Duration, ok bool)

// maxAnalysisWindow is the largest window the visualizer asks for in one read
// (the classic peak meter's 4096-sample FFT). The package cannot import ui, so
// the value is duplicated here; it only needs to be an upper bound.
const maxAnalysisWindow = 4096

// speakerRead is the most audio that the speaker takes from a track in 1 read,
// in samples: half of the speaker buffer, and 2 times that at double speed.
func (p *Player) speakerRead() int {
	return int(float64(p.speakerBufferFrames/2) * playback.MaxSpeed)
}

// tapRingFrames sizes the tap's ring buffer. The waveform read position sits
// speakerFrames behind the newest frame — that is where audio is actually
// audible — so the ring has to hold that lag *plus* a full analysis window on
// top of it. Sized to the backend buffer alone, the oldest end of the window
// would read frames that have already been overwritten.
func tapRingFrames(speakerFrames int) int {
	return max(4096, speakerFrames+maxAnalysisWindow)
}

// New creates a Player and initializes the speaker with the given quality
// settings before it returns.
func New(q Quality) (*Player, error) {
	p, err := newPlayer(q)
	if err != nil {
		return nil, err
	}
	if err := p.openAudio(); err != nil {
		return nil, err
	}
	p.suspended = true
	return p, nil
}

// NewDeferred creates a Player and opens the speaker in the background, so a
// caller can paint its first frame without waiting for the audio device. The
// first playback waits for the open and returns its error if it failed.
func NewDeferred(q Quality) (*Player, error) {
	return newDeferred(q, func(p *Player) error { return p.openAudio() })
}

// newDeferred runs open in the background for NewDeferred and its test.
func newDeferred(q Quality, open func(*Player) error) (*Player, error) {
	p, err := newPlayer(q)
	if err != nil {
		return nil, err
	}
	p.audioReady = make(chan struct{})
	p.suspended = true
	go func() {
		p.audioErr = open(p)
		close(p.audioReady)
	}()
	return p, nil
}

// newPlayer builds the Player without touching the audio device.
func newPlayer(q Quality) (*Player, error) {
	if q.SampleRate <= 0 || q.BufferMs <= 0 || q.ResampleQuality <= 0 {
		return nil, fmt.Errorf("invalid quality settings: SampleRate=%d, BufferMs=%d, ResampleQuality=%d",
			q.SampleRate, q.BufferMs, q.ResampleQuality)
	}
	sr := beep.SampleRate(q.SampleRate)
	bitDepth := q.BitDepth
	if bitDepth != 32 {
		bitDepth = 16
	}
	p := &Player{
		sr:                  sr,
		resampleQuality:     q.ResampleQuality,
		bitDepth:            bitDepth,
		tapBufferFrames:     tapRingFrames(sr.N(time.Duration(q.BufferMs) * time.Millisecond)),
		speakerBufferFrames: sr.N(time.Duration(q.BufferMs) * time.Millisecond),
	}
	p.volMin.Store(math.Float64bits(-50))
	p.speed.Store(math.Float64bits(1.0))
	p.gapless = &gaplessStreamer{}
	p.gapless.onSwap = func(token uint64) {
		// Called from audio thread (goroutine) when gapless transition occurs.
		// Swap current ← nextPipeline and close the old one. The API metadata
		// poller is intentionally not restarted here: gapless advance is for
		// finite tracks, while resolver-backed streams (NTS, FIP) are infinite
		// live radio that is never preloaded as a gapless next track.
		p.handleGaplessSwap(token)
	}
	p.gapless.failed = p.currentFailed
	return p, nil
}

// openAudio opens the speaker and suspends it immediately; the ALSA audio
// callback goroutine burns ~2% CPU even on silence. Resume is called on every
// track start.
//
// Suspend is also where a failed device open first becomes visible: oto
// opens the device on a background goroutine and only stores the error, so
// speaker.Init returns nil even when every candidate device failed. Without
// this check playback silently no-ops while the UI and `cliamp status` keep
// reporting "playing".
func (p *Player) openAudio() error {
	if err := speaker.Init(p.sr, p.speakerBufferFrames); err != nil {
		return fmt.Errorf("speaker init: %w", err)
	}
	if err := speaker.Suspend(); err != nil {
		return fmt.Errorf("audio output unavailable: %w%s", err, audioOutputHint(err))
	}
	return nil
}

// waitAudio waits for a deferred audio open. It is a no-op for a synchronous
// Player and for the test players that never touch the speaker.
func (p *Player) waitAudio() error {
	if p.audioReady == nil {
		return nil
	}
	<-p.audioReady
	return p.audioErr
}

// currentFailed reports whether the current track failed early. The gapless
// streamer calls it on the audio goroutine, under the speaker lock.
func (p *Player) currentFailed() bool {
	p.mu.Lock()
	cur := p.current
	p.mu.Unlock()
	if cur == nil || cur.streamErr() == nil {
		return false
	}
	pos, dur := cur.positionAndDuration()
	if cur.ytdlSeek && dur <= 0 {
		// yt-dlp can also exit with an error after it sent all the audio.
		return false
	}
	return FailedEarly(pos, dur)
}

func (p *Player) closeAsync(ps ...*trackPipeline) {
	hasAny := false
	for _, tp := range ps {
		if tp != nil {
			hasAny = true
			break
		}
	}
	if !hasAny {
		return
	}
	p.closing.Add(1)
	go func() {
		defer p.closing.Add(-1)
		closePipelines(ps...)
	}()
}

func initialStreamTitle(tp *trackPipeline) string {
	if tp == nil || tp.meta == nil {
		return ""
	}
	title, _ := tp.meta.latest.Load().(string)
	return title
}

func (p *Player) handleGaplessSwap(token uint64) {
	p.mu.Lock()
	next := p.nextPipeline
	if next == nil || next.gaplessToken != token {
		p.mu.Unlock()
		return
	}
	old := p.current
	p.setCurrentLocked(next)
	p.gaplessAdvance.Store(true)
	p.nextPipeline = nil
	p.streamTitle.Store(initialStreamTitle(next))
	if old != nil {
		// Stash the finished track's real duration before closing its
		// pipeline: once the swap lands, p.current reports the next track.
		if n := old.decoder.Len(); n > 0 && old.format.SampleRate != 0 {
			p.lastPlayedDuration = framesToDuration(int64(n), old.format.SampleRate)
		} else {
			p.lastPlayedDuration = old.knownDuration
		}
	}
	p.mu.Unlock()
	p.closeAsync(old)
}

// LastPlayedDuration returns the real duration of the track finished by the
// most recent gapless transition. Meaningful right after GaplessAdvanced
// reports true; callers use it when playlist metadata lacks a duration.
func (p *Player) LastPlayedDuration() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastPlayedDuration
}

// PlayAt opens path and starts playing it at offset. On the first call it
// builds the long-lived speed → EQ → tap → volume → ctrl chain and starts the
// speaker. Subsequent calls swap only the track source via the gapless
// streamer. knownDuration is the metadata duration (use 0 if unknown); it is
// used as a fallback when the decoder cannot determine the length (e.g. HTTP
// streams). A seekable decoder is positioned before the pipeline reaches the
// speaker, so no audio plays from 0:00. A yt-dlp page starts at 0, and the
// caller seeks it by restart. buildSource picks the pipeline.
func (p *Player) PlayAt(path string, knownDuration, offset time.Duration) error {
	return p.playAt(path, knownDuration, offset, 0)
}

// SetPlaybackGeneration invalidates asynchronous playback starts from older
// UI requests. It waits for an in-progress source commit to finish so a new
// generation cannot race its final ownership check.
func (p *Player) SetPlaybackGeneration(generation uint64) {
	p.lifecycleMu.Lock()
	p.playGen.Store(generation)
	p.mu.Lock()
	cancel := p.extPlayCancel
	p.extPlayCancel = nil
	p.mu.Unlock()
	p.lifecycleMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// PlayAtForGeneration is PlayAt that starts path only when generation is
// still current.
func (p *Player) PlayAtForGeneration(path string, knownDuration, offset time.Duration, generation uint64) error {
	return p.playAt(path, knownDuration, offset, generation)
}

// playAt builds the pipeline for path and plays it. A generation of 0 plays
// it without the check.
func (p *Player) playAt(path string, knownDuration, offset time.Duration, generation uint64) error {
	if ext := p.matchExternalPlayer(path); ext != nil {
		return p.playExternalForGeneration(ext, path, knownDuration, offset, generation)
	}
	if err := speaker.Err(); err != nil {
		return err
	}
	p.building.Add(1)
	defer p.building.Add(-1)
	tp, err := p.buildSource(path, knownDuration, offset, true, staleFor(&p.playGen, generation))
	if err != nil {
		return err
	}
	return p.playPipelineForGeneration(tp, generation)
}

func (p *Player) playExternalForGeneration(ext ExternalPlayer, path string, knownDuration, offset time.Duration, generation uint64) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	p.lifecycleMu.Lock()
	if generation != 0 && p.playGen.Load() != generation {
		p.lifecycleMu.Unlock()
		return nil
	}
	p.preloadGen.Add(1)
	oldCurrent, oldNext := p.stopBeepLocked()

	p.mu.Lock()
	prevCancel := p.extPlayCancel
	p.extPlayGen++
	playID := p.extPlayGen
	p.extPlayCancel = cancel
	prevExt := p.activeExt
	if prevExt != nil && prevExt != ext {
		p.activeExt = nil
		p.extActive.Store(false)
	}
	p.mu.Unlock()
	p.lifecycleMu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	if prevExt != nil && prevExt != ext {
		prevExt.Stop()
	}
	p.closeAsync(oldCurrent, oldNext)

	// The start before this one ends first, because it can still stop ext.
	p.extPlayMu.Lock()
	defer p.extPlayMu.Unlock()
	if ctx.Err() != nil {
		return nil
	}
	p.syncExternalVolume(ext)
	err := ext.Play(ctx, path, knownDuration, offset)

	p.lifecycleMu.Lock()
	p.mu.Lock()
	if p.extPlayGen == playID {
		p.extPlayCancel = nil
	}
	stale := ctx.Err() != nil || (generation != 0 && p.playGen.Load() != generation)
	if err != nil || stale {
		if p.activeExt == ext && err != nil {
			p.activeExt = nil
			p.extActive.Store(false)
			p.playing.Store(false)
			p.paused.Store(false)
		}
		p.mu.Unlock()
		p.lifecycleMu.Unlock()
		if stale {
			if err == nil {
				ext.Stop()
			}
			return nil
		}
		return fmt.Errorf("play at %v: %w", offset, err)
	}
	p.activeExt = ext
	p.extActive.Store(true)
	p.streamTitle.Store("")
	p.playing.Store(true)
	p.paused.Store(false)
	p.mu.Unlock()
	p.lifecycleMu.Unlock()
	// A volume change during Play did not reach ext, because it was not active.
	p.syncExternalVolume(ext)
	return nil
}

// staleFor returns a check that reports true once current no longer holds
// generation. It returns nil for a generation of 0, which is never stale.
func staleFor(current *atomic.Uint64, generation uint64) func() bool {
	if generation == 0 {
		return nil
	}
	return func() bool { return current.Load() != generation }
}

// playPipelineForGeneration wires a ready-to-play trackPipeline into the
// speaker chain, unless generation is not 0 and no longer current. On the
// first call it builds the long-lived speed → EQ → tap → volume → ctrl chain.
// Subsequent calls swap only the track source via the gapless streamer. A
// lost output refuses tp and leaves the current source alone.
func (p *Player) playPipelineForGeneration(tp *trackPipeline, generation uint64) error {
	if err := p.waitAudio(); err != nil {
		p.closeAsync(tp)
		return err
	}
	p.lifecycleMu.Lock()
	if generation != 0 && p.playGen.Load() != generation {
		p.lifecycleMu.Unlock()
		p.closeAsync(tp)
		return nil
	}
	if err := speaker.Err(); err != nil {
		p.lifecycleMu.Unlock()
		p.closeAsync(tp)
		return err
	}
	p.stopExternalLocked()
	// The suspended speaker still holds the samples of a paused track. Only
	// a plain resume of that track may play them.
	p.resumeSpeaker(p.paused.Load())

	// Collect old pipelines to close after releasing locks.
	var oldCurrent, oldNext *trackPipeline

	p.mu.Lock()
	started := p.started
	active := p.current
	next := p.nextPipeline
	if started {
		p.preloadGen.Add(1)
		if p.gapless != nil {
			p.gapless.SetNext(nil)
		}
	}
	p.mu.Unlock()

	if started {
		// Interrupt both active and queued pipelines before speaker.Lock.
		if active != nil {
			active.interrupt()
		}
		if next != nil {
			next.interrupt()
		}
		// Lock the speaker so the goroutine finishes any in-progress Stream()
		// call before we swap the source and unpause. The ctrl.Paused write
		// must happen under the speaker lock because the audio thread reads it
		// on every Stream() call.
		speaker.Lock()
		p.gapless.Replace(tp.stream)
		p.speeder.Reset()
		p.gaplessAdvance.Store(false)
		p.ctrl.Paused = false
		p.mu.Lock()
		p.preloadGen.Add(1)
		oldCurrent = p.current
		oldNext = p.nextPipeline
		p.setCurrentLocked(tp)
		p.nextPipeline = nil
		p.streamTitle.Store(initialStreamTitle(tp))
		p.playing.Store(true)
		p.paused.Store(false)
		p.mu.Unlock()
		speaker.Unlock()
	} else {
		// TogglePause and Stop read p.ctrl under the speaker lock, so the
		// first start writes it under that lock too.
		speaker.Lock()
		p.mu.Lock()
		p.preloadGen.Add(1)
		p.gapless.Replace(tp.stream)
		p.gaplessAdvance.Store(false)

		// Build the long-lived pipeline once
		p.speeder = newAtempoStreamer(p.gapless, &p.speed, int(p.sr))
		var s beep.Streamer = newEQStreamer(p.speeder, &p.eqBands, &p.eqActive, float64(p.sr))

		t := newTap(s, p.tapBufferFrames, int(p.sr), p.speakerBufferFrames)
		t.SetEnabled(!p.tapDisabled.Load())
		p.tap.Store(t)
		s = &volumeStreamer{s: t, vol: &p.volume, mono: &p.mono, muted: &p.muted, cachedDB: math.NaN()}
		ctrl := &beep.Ctrl{Streamer: s}
		p.ctrl = ctrl
		p.started = true
		p.setCurrentLocked(tp)
		oldNext, p.nextPipeline = p.nextPipeline, nil
		p.streamTitle.Store(initialStreamTitle(tp))
		p.playing.Store(true)
		p.paused.Store(false)
		p.mu.Unlock()
		speaker.Unlock()
		// speaker.Play takes the speaker lock itself.
		speaker.Play(ctrl)
	}
	// Start metadata polling while lifecycleMu is held so Stop cannot interleave.
	p.startStreamMetadata(tp.path)
	p.lifecycleMu.Unlock()
	// Close old resources asynchronously to avoid blocking the caller
	// on slow Close operations.
	p.closeAsync(oldCurrent, oldNext)
	return nil
}

// setCurrentLocked makes tp the active pipeline. The caller holds the speaker
// lock and p.mu.
func (p *Player) setCurrentLocked(tp *trackPipeline) {
	p.current = tp
	if p.speeder != nil {
		p.speeder.realTime = tp.realTime()
	}
}

// BeginPreload invalidates older preload work and returns the current token.
func (p *Player) BeginPreload() uint64 {
	return p.preloadGen.Add(1)
}

// PreloadForGeneration builds the pipeline for the next track and queues it
// for gapless transition, only when generation is still current.
// knownDuration is the metadata duration (use 0 if unknown). buildSource
// picks the pipeline.
func (p *Player) PreloadForGeneration(path string, knownDuration time.Duration, generation uint64) error {
	if p.activeExternal() != nil || p.matchExternalPlayer(path) != nil || p.isNoPreload(path) {
		return ErrPreloadUnsupported
	}
	p.building.Add(1)
	defer p.building.Add(-1)
	tp, err := p.buildSource(path, knownDuration, 0, false, staleFor(&p.preloadGen, generation))
	if errors.Is(err, errSourceSuperseded) {
		// A seek or a newer preload replaced this one, so nothing failed.
		return nil
	}
	if err != nil {
		return err
	}
	return p.preloadPipelineForGeneration(tp, generation)
}

// preloadPipelineForGeneration queues a ready trackPipeline for gapless
// transition, unless generation is not 0 and no longer current.
func (p *Player) preloadPipelineForGeneration(tp *trackPipeline, generation uint64) error {
	// Lock speaker to atomically swap the gapless next stream, ensuring no
	// in-flight transition reads from the old pipeline we're about to close.
	speaker.Lock()
	p.mu.Lock()
	if generation != 0 && p.preloadGen.Load() != generation {
		p.mu.Unlock()
		speaker.Unlock()
		p.closeAsync(tp)
		return nil
	}
	old := p.nextPipeline
	p.nextPipeline = tp
	// Keep Player's pipeline state and gapless' token registration atomic with
	// respect to the asynchronous transition callback.
	tp.gaplessToken = p.gapless.SetNext(tp.stream)
	p.mu.Unlock()
	speaker.Unlock()

	if old != nil {
		old.close()
	}
	return nil
}

// ClearPreload discards the preloaded next track.
// It locks speaker and mu in order so a concurrent preload stays safe.
func (p *Player) ClearPreload() {
	p.preloadGen.Add(1)
	speaker.Lock()
	p.mu.Lock()
	p.gapless.SetNext(nil)
	old := p.nextPipeline
	p.nextPipeline = nil
	p.mu.Unlock()
	speaker.Unlock()

	p.closeAsync(old)
}

// GaplessAdvanced returns true (once) when a gapless transition happened.
func (p *Player) GaplessAdvanced() bool {
	return p.gaplessAdvance.CompareAndSwap(true, false)
}

// MissedStart returns the position that the current track was to start at and
// the error of the seek to it, when that seek failed and the track plays from
// its beginning. The error is nil when the track started where PlayAt asked.
func (p *Player) MissedStart() (time.Duration, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.current == nil {
		return 0, nil
	}
	return p.current.missedStart, p.current.missedErr
}

// TogglePause toggles between paused and playing states.
// When pausing, the speaker suspends to save CPU and keeps queued samples so
// resume continues from the paused position. After a seek in the pause, resume
// drops them.
func (p *Player) TogglePause() {
	p.lifecycleMu.Lock()
	defer p.lifecycleMu.Unlock()

	if !p.playing.Load() {
		return
	}

	if ext := p.activeExternal(); ext != nil {
		paused := !p.paused.Load()
		p.paused.Store(paused)
		ext.SetPaused(paused)
		return
	}

	if p.paused.Load() {
		p.dropQueuedSamples() // while the chain still sends silence
	}
	speaker.Lock()
	if p.ctrl == nil {
		speaker.Unlock()
		return
	}
	paused := !p.ctrl.Paused
	p.ctrl.Paused = paused
	p.paused.Store(paused)
	var pauseNotify PauseNotifier
	p.mu.Lock()
	if p.current != nil {
		pauseNotify, _ = p.current.decoder.(PauseNotifier)
	}
	p.mu.Unlock()
	speaker.Unlock()

	if pauseNotify != nil {
		pauseNotify.SetPaused(paused)
	}
	if paused {
		p.suspendSpeaker(false, 0)
	} else {
		p.resumeSpeaker(false)
	}
}

// stopExternalLocked cancels any in-flight external playback and stops the
// active external player. Caller must hold p.lifecycleMu.
func (p *Player) stopExternalLocked() {
	p.mu.Lock()
	ext := p.activeExt
	cancel := p.extPlayCancel
	p.activeExt = nil
	p.extPlayCancel = nil
	p.extActive.Store(false)
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if ext != nil {
		ext.Stop()
	}
}

// stopBeepLocked halts any active Beep pipeline and suspends the speaker.
// Caller must hold p.lifecycleMu.
func (p *Player) stopBeepLocked() (*trackPipeline, *trackPipeline) {
	// Read this before the interrupt below, which can end the track early.
	drained := p.gapless != nil && p.gapless.Drained()
	p.mu.Lock()
	active := p.current
	next := p.nextPipeline
	if p.gapless != nil {
		p.gapless.SetNext(nil)
	}
	p.mu.Unlock()
	if active != nil {
		// Read the error before interrupt, which makes ffmpeg fail by itself.
		p.noteYTDLDirectFailure(active)
		active.interrupt()
	}
	if next != nil {
		next.interrupt()
	}

	// Lock speaker to ensure the goroutine finishes any in-progress Stream()
	// call, then clear the source and pause. After unlock, the speaker will
	// only see silence from the gapless streamer (paused ctrl).
	speaker.Lock()
	if p.gapless != nil {
		p.gapless.Clear()
	}
	p.speeder.Reset()
	p.gaplessAdvance.Store(false)
	if p.ctrl != nil {
		p.ctrl.Paused = true
	}
	p.mu.Lock()
	oldCurrent := p.current
	oldNext := p.nextPipeline
	p.setCurrentLocked(nil)
	p.nextPipeline = nil
	p.streamTitle.Store("")
	p.playing.Store(false)
	p.paused.Store(false)
	p.mu.Unlock()
	speaker.Unlock()

	p.stopStreamMetadata()
	var after time.Duration
	if drained {
		// The speaker buffer still holds the end of the track.
		after = framesToDuration(int64(p.speakerBufferFrames), p.sr)
	}
	p.suspendSpeaker(!drained, after)
	return oldCurrent, oldNext
}

// Stop halts playback and releases resources. The speaker is suspended so
// the ALSA audio callback goroutine blocks (zero CPU) instead of streaming
// silence. Resume is called automatically on the next track start. The next
// start drops the samples that the speaker queued. When the track played to
// its end, they are its last samples, and the speaker suspends after them.
func (p *Player) Stop() {
	// Reject a preload still loading in the background, as ClearPreload does,
	// so it cannot arm a next track on the stopped player.
	p.preloadGen.Add(1)
	p.CancelSeek()
	p.lifecycleMu.Lock()
	p.stopExternalLocked()
	oldCurrent, oldNext := p.stopBeepLocked()
	p.lifecycleMu.Unlock()

	// Close decoder resources after releasing all locks.
	closePipelines(oldCurrent, oldNext)
}

// Seek moves the playback position by the given duration (positive or negative).
// It returns nil immediately for non-seekable streams (e.g., Icecast radio).
// seekPrefetched seeks behind a prefetch. A streamer from a StreamerFactory has
// no prefetch, so its own Seek runs under the speaker lock.
// Clears the preloaded next pipeline to prevent a stale gapless transition.
func (p *Player) Seek(d time.Duration) error {
	if ext := p.activeExternal(); ext != nil {
		return ext.Seek(d)
	}
	p.mu.Lock()
	cur := p.current
	p.mu.Unlock()
	if cur == nil {
		return nil
	}

	// yt-dlp seek-by-restart: handled outside the speaker lock via SeekYTDL.
	if cur.ytdlSeek {
		return p.SeekYTDL(d)
	}

	if !cur.seekable {
		return nil
	}
	if cur.livePrefetch != nil {
		return p.seekPrefetched(cur, d)
	}

	p.lifecycleMu.Lock()
	speaker.Lock()
	p.mu.Lock()
	if p.current != cur {
		p.mu.Unlock()
		speaker.Unlock()
		p.lifecycleMu.Unlock()
		return nil
	}
	p.mu.Unlock()
	newSample := relativeSeekSample(cur, d)
	if err := cur.decoder.Seek(newSample); err != nil {
		speaker.Unlock()
		p.lifecycleMu.Unlock()
		return err
	}
	if resetter, ok := cur.stream.(interface{ Reset() }); ok {
		resetter.Reset()
	}
	old := p.restartLocked(cur)
	speaker.Unlock()
	p.dropOnResume()
	p.lifecycleMu.Unlock()
	p.closeAsync(old)
	return nil
}

// SeekWaits reports whether Seek waits for the first audio at the new position.
// The caller then keeps Seek off its event loop.
func (p *Player) SeekWaits() bool {
	if p.activeExternal() != nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.current != nil && p.current.seekable && p.current.livePrefetch != nil
}

// restartLocked plays cur from its new position after a seek. It returns the
// preloaded next pipeline for a close, because the gapless boundary moved. It
// keeps gaplessAdvance, because the caller can still have to follow a switch to
// cur. The caller holds the speaker lock.
func (p *Player) restartLocked(cur *trackPipeline) (next *trackPipeline) {
	p.speeder.Reset()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.preloadGen.Add(1)
	p.gapless.Replace(cur.stream)
	next, p.nextPipeline = p.nextPipeline, nil
	return next
}

// CancelSeek cancels an in-flight prepared ffmpeg seek (for example during an
// extended progressive download wait), so a superseding seek or Stop proceeds
// immediately.
func (p *Player) CancelSeek() {
	p.seekCancelMu.Lock()
	p.seekGen++
	cancel := p.seekCancel
	p.seekCancel = nil
	p.seekCancelMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (p *Player) beginSeekCancel() (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	p.seekCancelMu.Lock()
	p.seekGen++
	gen := p.seekGen
	prev := p.seekCancel
	p.seekCancel = cancel
	p.seekCancelMu.Unlock()
	if prev != nil {
		prev()
	}
	return ctx, func() {
		p.seekCancelMu.Lock()
		if p.seekGen == gen {
			p.seekCancel = nil
		}
		p.seekCancelMu.Unlock()
		cancel()
	}
}

// seekPrefetched is Seek for a track with a prefetch. The old audio plays until
// the audio at the new position is there. When the source does not answer
// within prefetchWait, the track is silent at the new position until it does,
// and the caller goes on. ffmpeg starts at the new position before any lock,
// because it needs time.
func (p *Player) seekPrefetched(cur *trackPipeline, d time.Duration) error {
	var prepared *preparedFFmpegSeek
	seeker, restarts := cur.decoder.(preparedFFmpegSeeker)
	if restarts {
		ctx, done := p.beginSeekCancel()
		var err error
		prepared, err = seeker.prepareSeek(ctx, relativeSeekSample(cur, d))
		done()
		if err != nil {
			return err
		}
	}

	p.lifecycleMu.Lock()
	speaker.Lock()
	p.mu.Lock()
	stale := p.current != cur || restarts && !seeker.seekMatches(prepared)
	p.mu.Unlock()
	if stale {
		speaker.Unlock()
		p.lifecycleMu.Unlock()
		_ = prepared.close()
		return nil
	}
	sample := relativeSeekSample(cur, d)
	var interrupt func()
	var oldPipe *ffmpegPipe
	move := func() error { return cur.decoder.Seek(sample) }
	if restarts {
		interrupt = seeker.interrupt
		move = func() error {
			oldPipe, _ = seeker.commitPreparedSeek(prepared)
			return nil
		}
	}
	// The old audio cannot end the track before endSeek, so cur stays current.
	seek := cur.livePrefetch.startSeek(framesToDuration(int64(sample), cur.format.SampleRate), interrupt, func() (time.Duration, error) {
		err := move()
		return framesToDuration(int64(cur.decoder.Position()), cur.format.SampleRate), err
	})
	speaker.Unlock()

	if restarts {
		// The interrupt ended the read of the old pipe, so this comes at once.
		<-seek.landed
	}
	cur.livePrefetch.waitSeek(seek)

	speaker.Lock()
	err := cur.livePrefetch.endSeek(seek)
	var oldNext *trackPipeline
	if err == nil {
		oldNext = p.restartLocked(cur)
	}
	speaker.Unlock()
	if err == nil {
		p.dropOnResume()
	}
	p.lifecycleMu.Unlock()
	if oldPipe != nil {
		_ = oldPipe.stop()
	}
	p.closeAsync(oldNext)
	return err
}

type preparedFFmpegSeeker interface {
	prepareSeek(context.Context, int) (*preparedFFmpegSeek, error)
	seekMatches(*preparedFFmpegSeek) bool
	commitPreparedSeek(*preparedFFmpegSeek) (*ffmpegPipe, bool)
	interrupt()
}

func relativeSeekSample(cur *trackPipeline, d time.Duration) int {
	pos, _ := cur.positionAndDuration()
	target := pos + d
	if target <= 0 {
		return 0
	}
	frames := durationToFrames(target, int(cur.format.SampleRate))
	if frames > math.MaxInt {
		frames = math.MaxInt
	}
	newSample := int(frames)
	// A duration rounds the length down, so 1 ns more gives the exact frames.
	if length := int(durationToFrames(cur.decoderDuration()+1, int(cur.format.SampleRate))); length > 0 && newSample >= length {
		return length - 1
	}
	return newSample
}

// Position returns the current playback position.
// streamOffset is added for yt-dlp streams restarted at a time offset.
func (p *Player) Position() time.Duration {
	pos, _ := p.PositionAndDuration()
	return pos
}

// Duration returns the total duration of the current track.
// For seekable local files it comes from the decoder sample count.
// For HTTP streams with zero decoder length, it returns knownDuration.
func (p *Player) Duration() time.Duration {
	_, dur := p.PositionAndDuration()
	return dur
}

// PositionAndDuration returns both position and duration.
// It skips the speaker lock for prefetched streams and lock-free decoders.
func (p *Player) PositionAndDuration() (time.Duration, time.Duration) {
	if ext := p.activeExternal(); ext != nil {
		return ext.PositionAndDuration()
	}
	p.mu.Lock()
	cur := p.current
	p.mu.Unlock()
	if cur == nil {
		return 0, 0
	}
	if cur.livePrefetch != nil {
		return cur.positionAndDuration()
	}
	if _, ok := cur.decoder.(atomicClock); ok {
		return cur.positionAndDuration()
	}
	if _, ok := cur.decoder.(LockFreeStatus); ok {
		return cur.positionAndDuration()
	}
	speaker.Lock()
	defer speaker.Unlock()
	return p.positionAndDurationLocked()
}

// positionAndDurationLocked is the rule of Position, Duration and
// PositionAndDuration: the clock of the current pipeline. The caller holds
// the speaker lock.
func (p *Player) positionAndDurationLocked() (time.Duration, time.Duration) {
	p.mu.Lock()
	cur := p.current
	p.mu.Unlock()
	if cur == nil {
		return 0, 0
	}
	return cur.positionAndDuration()
}

// SetVolumeMin sets the minimum volume floor in dB, clamped to [-90, 0].
// If the current volume is below the new floor it is immediately raised to match.
// A NaN floor is ignored.
func (p *Player) SetVolumeMin(db float64) {
	if math.IsNaN(db) {
		return
	}
	newMin := max(min(db, 0), -90)
	p.volMin.Store(math.Float64bits(newMin))
	for {
		cur := p.volume.Load()
		curDB := math.Float64frombits(cur)
		if curDB >= newMin {
			break
		}
		if p.volume.CompareAndSwap(cur, math.Float64bits(newMin)) {
			break
		}
	}
	if ext := p.activeExternal(); ext != nil {
		p.syncExternalVolume(ext)
	}
}

// VolumeMin returns the current minimum volume floor in dB.
func (p *Player) VolumeMin() float64 {
	return math.Float64frombits(p.volMin.Load())
}

// SetVolume sets the volume in dB, clamped to [VolumeMin, +6].
// A NaN volume is ignored.
func (p *Player) SetVolume(db float64) {
	if math.IsNaN(db) {
		return
	}
	minDB := p.VolumeMin()
	clamped := max(min(db, 6), minDB)
	p.volume.Store(math.Float64bits(clamped))
	if ext := p.activeExternal(); ext != nil {
		p.syncExternalVolume(ext)
	}
}

// Volume returns the current volume in dB.
func (p *Player) Volume() float64 {
	return math.Float64frombits(p.volume.Load())
}

// Mute silences the output without changing the configured gain.
func (p *Player) SetMuted(muted bool) {
	p.muted.Store(muted)
	if ext := p.activeExternal(); ext != nil {
		p.syncExternalVolume(ext)
	}
}

func (p *Player) Muted() bool { return p.muted.Load() }

func (p *Player) syncExternalVolume(ext ExternalPlayer) {
	db, floor := p.Volume(), p.VolumeMin()
	if p.Muted() {
		db = floor
	}
	ext.SetVolume(db, floor)
}

// DecodedSampleRate is the decoder rate before the output resampler.
func (p *Player) DecodedSampleRate() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.current == nil {
		return 0
	}
	return int(p.current.format.SampleRate)
}

// SetSpeed sets the playback speed ratio, clamped to
// [playback.MinSpeed, playback.MaxSpeed].
// 1.0 is normal speed, 2.0 is double speed, etc. A NaN ratio is ignored.
func (p *Player) SetSpeed(ratio float64) {
	if math.IsNaN(ratio) {
		return
	}
	p.speed.Store(math.Float64bits(max(min(ratio, playback.MaxSpeed), playback.MinSpeed)))
}

// Speed returns the current playback speed ratio.
func (p *Player) Speed() float64 {
	return math.Float64frombits(p.speed.Load())
}

// TrackSpeed returns the speed of the active track. It is 1.0 for a RealTime
// source and an external player, and Speed for all others.
func (p *Player) TrackSpeed() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.activeExt != nil || p.current.realTime() {
		return 1
	}
	return p.Speed()
}

// ToggleMono switches between stereo and mono (L+R downmix) output.
func (p *Player) ToggleMono() {
	p.mono.Store(!p.mono.Load())
}

// Mono returns true if mono output is enabled.
func (p *Player) Mono() bool {
	return p.mono.Load()
}

// SetEQBand sets a single EQ band's gain in dB, clamped to [-12, +12].
// A NaN gain is ignored.
func (p *Player) SetEQBand(band int, dB float64) {
	if band < 0 || band >= 10 || math.IsNaN(dB) {
		return
	}
	clamped := max(min(dB, 12), -12)
	p.eqBands[band].Store(math.Float64bits(clamped))
	p.setEQActiveBit(band, isEQGainActive(clamped))
}

func (p *Player) setEQActiveBit(band int, active bool) {
	bit := uint32(1) << band
	for {
		old := p.eqActive.Load()
		next := old &^ bit
		if active {
			next = old | bit
		}
		if next == old || p.eqActive.CompareAndSwap(old, next) {
			break
		}
	}
}

// EQBands returns a copy of all 10 EQ band gains.
func (p *Player) EQBands() [10]float64 {
	var bands [10]float64
	for i := range 10 {
		bands[i] = math.Float64frombits(p.eqBands[i].Load())
	}
	return bands
}

// IsPlaying returns true if a track is loaded and playing (possibly paused).
func (p *Player) IsPlaying() bool {
	return p.playing.Load()
}

// IsPaused returns true if playback is paused.
func (p *Player) IsPaused() bool {
	return p.paused.Load()
}

// IsLiveStream reports whether ICY headers identify the current response as
// live radio. A known duration takes precedence over transport metadata.
func (p *Player) IsLiveStream() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.current != nil && p.current.live && p.current.knownDuration <= 0 && p.current.decodedDuration <= 0
}

// Drained returns true if the current track ended with no preloaded next track.
func (p *Player) Drained() bool {
	if ext := p.activeExternal(); ext != nil {
		return ext.Drained()
	}
	return p.gapless.Drained()
}

// HasPreload returns true if a next track is already queued for gapless transition.
func (p *Player) HasPreload() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.nextPipeline != nil
}

// StreamTitle returns the current ICY stream title (e.g., "Artist - Song").
// Returns "" when no ICY metadata has been received.
func (p *Player) StreamTitle() string {
	v, _ := p.streamTitle.Load().(string)
	return v
}

// StreamTitleICY reports whether the active stream has sent inline ICY
// metadata, as opposed to a title from the metadata resolver, Vorbis
// comments, or none at all.
func (p *Player) StreamTitleICY() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.current != nil && p.current.meta != nil && p.current.meta.icy.Load()
}

// setStreamTitleFor publishes title only when meta belongs to the active pipeline.
func (p *Player) setStreamTitleFor(meta *pipelineMeta, title string) {
	p.mu.Lock()
	if p.current != nil && p.current.meta == meta {
		p.streamTitle.Store(title)
	}
	p.mu.Unlock()
}

// RegisterStreamMetadataResolver installs a resolver used to pull now-playing
// metadata for streams that lack inline ICY metadata. Pass nil to disable.
func (p *Player) RegisterStreamMetadataResolver(r StreamMetadataResolver) {
	p.mu.Lock()
	p.streamMetaResolver = r
	p.mu.Unlock()
}

// startStreamMetadata restarts background now-playing polling for streamURL
// and cancels any previous poller.
func (p *Player) startStreamMetadata(streamURL string) {
	p.stopStreamMetadata()

	p.mu.Lock()
	resolver := p.streamMetaResolver
	p.mu.Unlock()
	if resolver == nil || streamURL == "" || !isURL(streamURL) {
		return
	}
	fetch, interval, ok := resolver(streamURL)
	if !ok || fetch == nil {
		return
	}
	if interval <= 0 {
		interval = 15 * time.Second
	}

	ctx, cancel := context.WithCancel(context.Background())
	p.mu.Lock()
	if p.metaCancel != nil {
		p.metaCancel()
	}
	p.metaGen++
	gen := p.metaGen
	p.metaCancel = cancel
	p.mu.Unlock()

	go p.pollStreamMetadata(ctx, gen, fetch, interval)
}

// stopStreamMetadata cancels the active metadata poller, if any.
func (p *Player) stopStreamMetadata() {
	p.mu.Lock()
	p.metaGen++
	cancel := p.metaCancel
	p.metaCancel = nil
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// pollStreamMetadata fetches the current title immediately and on each
// interval tick until ctx is cancelled. A stale poller cannot overwrite a
// newer track title.
func (p *Player) pollStreamMetadata(ctx context.Context, gen uint64, fetch func(context.Context) (string, error), interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		title, err := fetch(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil && title != "" {
			p.mu.Lock()
			if ctx.Err() == nil && p.metaGen == gen {
				p.streamTitle.Store(title)
			}
			p.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Seekable reports whether the current track supports seeking.
// Returns true for local files, buffered FFmpeg tracks, and yt-dlp streams
// with a known duration.
func (p *Player) Seekable() bool {
	if ext := p.activeExternal(); ext != nil {
		return ext.Seekable()
	}
	p.mu.Lock()
	cur := p.current
	p.mu.Unlock()
	if cur == nil {
		return false
	}
	return cur.seekable || (cur.ytdlSeek && cur.knownDuration > 0)
}

// StreamErr returns the current streamer error, if any. It returns
// ErrOutputLost first, also after a stop, because no other track can play.
// It skips the speaker lock for prefetched streams and lock-free decoders.
func (p *Player) StreamErr() error {
	if ext := p.activeExternal(); ext != nil {
		return ext.Err()
	}
	if p.audioReady != nil {
		select {
		case <-p.audioReady:
			if p.audioErr != nil {
				return p.audioErr
			}
		default:
		}
	}
	if err := speaker.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	cur := p.current
	p.mu.Unlock()
	if cur == nil {
		return nil
	}
	if cur.livePrefetch != nil {
		return cur.livePrefetch.Err()
	}
	if _, ok := cur.decoder.(atomicErr); ok {
		return cur.decoder.Err()
	}
	if _, ok := cur.decoder.(LockFreeStatus); ok {
		return cur.decoder.Err()
	}
	speaker.Lock()
	defer speaker.Unlock()
	p.mu.Lock()
	cur = p.current
	p.mu.Unlock()
	if cur == nil {
		return nil
	}
	if cur.livePrefetch != nil {
		return cur.livePrefetch.Err()
	}
	return cur.decoder.Err()
}

// SetTapEnabled enables or disables visualizer sample capture on the audio path.
func (p *Player) SetTapEnabled(enabled bool) {
	p.mu.Lock()
	p.tapDisabled.Store(!enabled)
	if t := p.tap.Load(); t != nil {
		t.SetEnabled(enabled)
	}
	p.mu.Unlock()
}

// SamplesInto copies the latest audio samples into dst without locking p.mu.
// It returns the number of samples written. While an ExternalPlayer plays,
// this reader and the two below give the demo signal of demo_signal.go.
func (p *Player) SamplesInto(dst []float64) int {
	if p.extActive.Load() {
		return p.demoInto(len(dst), func(i int, l, r float64) { dst[i] = (l + r) / 2 })
	}
	t := p.tap.Load()
	if t == nil {
		return 0
	}
	return t.SamplesInto(dst)
}

// WaveformSamplesInto copies audio samples at the current audible position.
// It returns the number of samples written.
func (p *Player) WaveformSamplesInto(dst []float64) int {
	if p.extActive.Load() {
		return p.demoInto(len(dst), func(i int, l, r float64) { dst[i] = (l + r) / 2 })
	}
	t := p.tap.Load()
	if t == nil {
		return 0
	}
	return t.WaveformSamplesInto(dst)
}

// StereoSamplesInto copies the latest stereo audio frames into dst.
// It returns the number of frames written.
func (p *Player) StereoSamplesInto(dst [][2]float64) int {
	if p.extActive.Load() {
		return p.demoInto(len(dst), func(i int, l, r float64) { dst[i] = [2]float64{l, r} })
	}
	t := p.tap.Load()
	if t == nil {
		return 0
	}
	return t.StereoSamplesInto(dst)
}

// SampleRate returns the output sample rate in Hz.
func (p *Player) SampleRate() int {
	return int(p.sr)
}

// StreamBytes returns the bytes downloaded and total content length for the
// current HTTP stream. Returns (0, 0) for local files or when no counter exists.
func (p *Player) StreamBytes() (downloaded, total int64) {
	p.mu.Lock()
	cur := p.current
	p.mu.Unlock()
	if cur == nil {
		return 0, 0
	}
	if cur.bytesRead != nil {
		downloaded = cur.bytesRead.Load()
	}
	total = cur.contentLength
	return downloaded, total
}

// RegisterStreamerFactory registers a factory for a custom URI scheme prefix
// (e.g., "spotify:"). When buildPipeline encounters a path starting with this
// prefix, it calls the factory to create the decoder instead of the normal
// file/HTTP pipeline.
func (p *Player) RegisterStreamerFactory(scheme string, f StreamerFactory) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.customFactories == nil {
		p.customFactories = make(map[string]StreamerFactory)
	}
	p.customFactories[scheme] = f
}

// RegisterExternalPlayer registers an ExternalPlayer for a URI scheme prefix
// (e.g., "spotify:"). Matching paths play through ext instead of Beep.
func (p *Player) RegisterExternalPlayer(scheme string, ext ExternalPlayer) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.externalPlayers == nil {
		p.externalPlayers = make(map[string]ExternalPlayer)
	}
	p.externalPlayers[scheme] = ext
}

// RegisterNoPreloadScheme marks a URI scheme prefix whose backend cannot open a
// second concurrent stream for gapless preloading.
func (p *Player) RegisterNoPreloadScheme(scheme string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.noPreloadSchemes == nil {
		p.noPreloadSchemes = make(map[string]bool)
	}
	p.noPreloadSchemes[scheme] = true
}

func (p *Player) activeExternal() ExternalPlayer {
	p.mu.Lock()
	ext := p.activeExt
	p.mu.Unlock()
	return ext
}

// RegisterBufferedURLMatcher registers a function that identifies HTTP URLs
// requiring the buffered download + ffmpeg pipeline (e.g. Subsonic stream
// endpoints). This replaces hardcoded URL pattern checks.
func (p *Player) RegisterBufferedURLMatcher(match func(string) bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.bufferedURLMatch = match
}

// RegisterHostHeaders sets custom headers for the stream requests to one
// server. A request to any other origin, also after a redirect, gets none.
// A Subsonic stream URL on that origin plays through the buffered download,
// so only Go sends the request and the headers never reach an ffmpeg
// command line. Other URLs on that origin keep their usual route.
func (p *Player) RegisterHostHeaders(h *httpclient.HostHeaders) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hostHeaders = h
	p.hostClientCache = nil
	if h != nil {
		p.hostClientCache = h.Client(httpClient)
	}
}

// hostClient returns the HTTP client for path and whether path is a
// Subsonic stream URL on the origin that has custom headers. Any other URL
// gets the shared client, also on that origin.
func (p *Player) hostClient(path string) (*http.Client, bool) {
	p.mu.Lock()
	h, c := p.hostHeaders, p.hostClientCache
	p.mu.Unlock()
	if h.MatchesURL(path) && playlist.IsSubsonicStreamURL(path) {
		return c, true
	}
	return httpClient, false
}

// bufferedRoute returns the HTTP client for the buffered download of path
// and whether path takes the buffered route. buffered is true when the
// source resolver asked for it. The route changes for a Subsonic stream URL
// on the headers origin only.
func (p *Player) bufferedRoute(path string, buffered bool) (*http.Client, bool) {
	client, hasHeaders := p.hostClient(path)
	return client, buffered || hasHeaders || p.isBufferedURL(path)
}

// ResolvedSource is a playable source produced by a SourceResolver at play
// time: either a direct HTTP URL, or an ordered list of media segment URLs
// whose concatenated bytes form one progressive stream (e.g. unencrypted
// DASH fMP4 segments). Buffered sends URL to the buffered download and
// ffmpeg pipeline, for a finite file at a signed URL that no buffered-URL
// matcher can recognize.
type ResolvedSource struct {
	URL      string
	Segments []string
	Buffered bool
	// Open supplies a finite encoded stream on the download worker. The
	// reader must stop when its context ends. The player owns decoding.
	Open func(context.Context) (io.ReadCloser, int64, error) `json:"-"`
	// Refused gets the error when the server answers 401 or 403 to the
	// buffered download of URL. It returns the URL that the player tries next,
	// 1 time, or the error to report.
	Refused func(error) (string, error) `json:"-"`
	// Missing does the same for a server that answers 404.
	Missing func(error) (string, error) `json:"-"`
}

// SourceResolver turns a custom URI (e.g. "tidal://track/123") into a
// ResolvedSource when playback starts. Resolving at play time keeps
// short-lived signed URLs fresh no matter how long a track sat in the queue.
// ctx ends when a newer request replaces the start.
type SourceResolver func(ctx context.Context, uri string) (ResolvedSource, error)

// RegisterSourceResolver registers a resolver for a custom URI scheme prefix.
// Unlike RegisterStreamerFactory, the provider only supplies bytes to fetch;
// decoding stays in the player's buffered ffmpeg pipeline.
func (p *Player) RegisterSourceResolver(scheme string, r SourceResolver) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sourceResolvers == nil {
		p.sourceResolvers = make(map[string]SourceResolver)
	}
	p.sourceResolvers[scheme] = r
}

// HasSourceResolver reports whether a registered SourceResolver claims path.
// Such a path opens over the network when playback starts.
func (p *Player) HasSourceResolver(path string) bool {
	return p.matchSourceResolver(path) != nil
}

// suspendSpeaker suspends the ALSA audio callback goroutine so it blocks
// on a condition variable instead of busy-looping. Safe to call multiple
// times. The speaker keeps the samples that it queued. When drop is true,
// they belong to a track that stopped, and the next resume drops them.
// The speaker plays on for the time after, unless a resume comes before.
func (p *Player) suspendSpeaker(drop bool, after time.Duration) {
	p.suspendMu.Lock()
	defer p.suspendMu.Unlock()

	if p.suspended {
		p.dropQueued = p.dropQueued || drop
		return
	}
	if p.suspendTimer != nil {
		return
	}
	if after <= 0 {
		p.suspendLocked(drop)
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(after, func() {
		p.suspendMu.Lock()
		defer p.suspendMu.Unlock()
		if p.suspendTimer == timer {
			p.suspendTimer = nil
			p.suspendLocked(drop)
		}
	})
	p.suspendTimer = timer
}

// suspendLocked suspends the speaker. The caller holds suspendMu.
func (p *Player) suspendLocked(drop bool) {
	if err := speaker.Suspend(); err != nil {
		// Non-fatal: the ALSA driver may return an error if the context
		// has already hit a terminal error. Continue without tracking
		// the suspended state so we don't try to resume a dead context.
		return
	}
	p.suspended = true
	p.dropQueued = drop
}

// dropOnResume marks the samples that a suspended speaker queued as old,
// because a seek moved the track. A playing speaker has no such samples.
func (p *Player) dropOnResume() {
	p.suspendMu.Lock()
	defer p.suspendMu.Unlock()
	p.dropQueued = p.suspended
}

// dropQueuedSamples drops the samples that the suspended speaker queued, when
// they are old. The speaker then reads new samples at once, so call it only
// while the chain sends silence.
func (p *Player) dropQueuedSamples() {
	p.suspendMu.Lock()
	defer p.suspendMu.Unlock()
	if p.suspended && p.dropQueued {
		speaker.Drop()
		p.dropQueued = false
	}
}

// resumeSpeaker resumes the ALSA audio callback goroutine. Safe to call
// multiple times; subsequent calls are no-ops. When drop is true, or when
// Stop marked the queued samples, it drops them first. The speaker then reads
// new samples at once, so drop only while the chain sends silence: before a
// new source starts, or after Stop cleared the source.
func (p *Player) resumeSpeaker(drop bool) {
	p.suspendMu.Lock()
	defer p.suspendMu.Unlock()

	if p.suspendTimer != nil {
		p.suspendTimer.Stop()
		p.suspendTimer = nil
	}
	if !p.suspended {
		return
	}
	if drop || p.dropQueued {
		speaker.Drop()
		p.dropQueued = false
	}
	if err := speaker.Resume(); err != nil {
		return
	}
	p.suspended = false
}

// closeBuildLimit limits the wait of Close for the starts in flight. A start
// through a StreamerFactory does not check whether it is stale. A quit calls
// Close 2 times, and both calls share the limit.
const closeBuildLimit = 500 * time.Millisecond

// Close stops the speaker, clears all active streams, and waits for detached
// close goroutines to finish. It also ends the starts and preloads in flight,
// so each one removes its temporary file before the process exits.
func (p *Player) Close() {
	p.playGen.Add(1)
	p.Stop()
	speaker.Clear()
	p.closeOnce.Do(func() { p.closeEnd = time.Now().Add(closeBuildLimit) })
	for p.building.Load() > 0 && time.Now().Before(p.closeEnd) {
		time.Sleep(5 * time.Millisecond)
	}
	for p.closing.Load() > 0 {
		time.Sleep(5 * time.Millisecond)
	}
}
