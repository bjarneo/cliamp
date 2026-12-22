package spotify

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopxl/beep/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/player"
)

// soloistController owns the lazy Soloist daemon and the optional PCM capture
// for one SpotifyProvider instance: a PipeWire sink on Linux or a Core Audio
// tap on macOS.
type soloistController struct {
	opts       SoloistOptions
	useCapture bool

	// ctx is the parent of each start in capture mode. Close cancels it before
	// it takes mu, because a start holds mu.
	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	closed  bool
	capture *soloistCapture
	daemon  *soloistDaemon
	direct  *soloistDirectPlayer

	// starts numbers the track starts in capture mode. Each start has its own
	// goroutine, so an older one can come last. Only the newest may play.
	starts atomic.Uint64

	// activeStreamer is the number of the start that sent the last play command,
	// so closing an older streamer after a track switch never pauses the new one.
	activeStreamer atomic.Uint64

	idleMu sync.Mutex
	tracks int         // tracks that load or play in capture mode, guarded by idleMu
	idle   *time.Timer // runs closeIdle while tracks is 0, guarded by idleMu
}

// soloistIdleTimeout is the time without a track after which the capture and
// its Soloist stop. Both use CPU time also while nothing plays.
var soloistIdleTimeout = 5 * time.Minute

func newSoloistController(opts SoloistOptions) *soloistController {
	c := &soloistController{opts: opts}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	if soloistCaptureWanted(opts.Capture) {
		mode, hint := soloistCaptureProbe(true)
		c.useCapture = mode != ""
		if hint != "" {
			applog.Info("spotify: Soloist plays directly without PCM capture: %s", hint)
		}
	}
	c.direct = newSoloistDirectPlayer(c)
	return c
}

// UsesPCMCapture reports whether Soloist routes audio through cliamp's Beep
// pipeline via a PipeWire virtual null sink or a Core Audio tap.
func (c *soloistController) UsesPCMCapture() bool {
	return c != nil && c.useCapture
}

// DirectPlayer returns the player.ExternalPlayer used in direct OS-audio mode.
func (c *soloistController) DirectPlayer() player.ExternalPlayer {
	return c.direct
}

func (c *soloistController) ensureDaemon(ctx context.Context, withCapture bool) (*soloistDaemon, *soloistCapture, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, nil, fmt.Errorf("spotify: provider closed")
	}
	if c.capture != nil && c.capture.ended() {
		// Soloist plays into the sink of this capture, so both start again.
		c.daemon.Close()
		c.daemon = nil
		c.capture.Close()
		c.capture = nil
	}
	if c.daemon != nil && c.daemon.alive() {
		return c.daemon, c.capture, nil
	}
	if c.daemon != nil {
		c.daemon.Close()
		c.daemon = nil
	}

	sinkName := ""
	if withCapture {
		if c.capture == nil {
			capObj, err := newSoloistCapture()
			if err != nil {
				return nil, nil, fmt.Errorf("spotify: audio capture: %w", err)
			}
			c.capture = capObj
		}
		sinkName = c.capture.SinkName()
	}

	d, err := startSoloistDaemon(ctx, c.opts, sinkName)
	if err != nil {
		return nil, nil, err
	}
	c.daemon = d
	return d, c.capture, nil
}

// trackStarted stops the idle timer. A call of trackEnded must follow it.
func (c *soloistController) trackStarted() {
	c.idleMu.Lock()
	defer c.idleMu.Unlock()
	c.tracks++
	if c.idle != nil {
		c.idle.Stop()
		c.idle = nil
	}
}

func (c *soloistController) trackEnded() {
	c.idleMu.Lock()
	defer c.idleMu.Unlock()
	c.tracks--
	if c.tracks == 0 {
		c.idle = time.AfterFunc(soloistIdleTimeout, c.closeIdle)
	}
}

// closeIdle stops the capture and its Soloist. ensureDaemon starts them again
// for the next track.
func (c *soloistController) closeIdle() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.idleMu.Lock()
	inUse := c.tracks > 0
	c.idleMu.Unlock()
	if inUse || c.closed {
		return
	}
	applog.Info("spotify: stopping the idle Soloist and its capture")
	c.daemon.Close()
	c.capture.Close()
	c.daemon, c.capture = nil, nil
}

// NewCaptureStreamer starts uri on Soloist routed through the PCM capture and
// returns a beep.StreamSeekCloser feeding cliamp's Beep pipeline.
func (c *soloistController) NewCaptureStreamer(uri string) (_ beep.StreamSeekCloser, _ beep.Format, _ time.Duration, err error) {
	c.trackStarted()
	defer func() {
		if err != nil {
			c.trackEnded()
		}
	}()
	token := c.starts.Add(1)
	ctx, cancel := context.WithTimeout(c.ctx, 30*time.Second)
	defer cancel()

	d, capObj, err := c.ensureDaemon(ctx, true)
	if err != nil {
		return nil, beep.Format{}, 0, err
	}

	if err := capObj.attach(d.cmd.Process.Pid); err != nil {
		return nil, beep.Format{}, 0, err
	}

	rate, err := capObj.waitReady(ctx, soloistCaptureStartWait)
	if err != nil {
		return nil, beep.Format{}, 0, err
	}
	ring := capObj.Ring()
	takeOver := func() bool {
		if c.starts.Load() != token {
			return false
		}
		c.activeStreamer.Store(token)
		ring.SetActive(false)
		// Unity volume on Soloist so cliamp's volume, EQ, and visualizer get full-scale PCM.
		// A capture that is not ready does not mute the direct output of Soloist
		// yet, so Soloist stays silent until it is.
		if rate > 0 {
			_ = d.ws.SetVolume(ctx, 100)
		} else {
			_ = d.ws.SetVolume(ctx, 0)
		}
		return true
	}
	if err := d.playTrack(ctx, uri, 0, 0, takeOver); err != nil {
		return nil, beep.Format{}, 0, err
	}
	if rate == 0 {
		rate, err = capObj.waitReady(ctx, soloistCaptureReadyTimeout)
		if err == nil && rate == 0 {
			err = errors.New("spotify: Soloist did not open its audio output")
		}
		if err != nil {
			if c.activeStreamer.Load() == token {
				d.tracker.clearTrack()
				d.pause()
			}
			return nil, beep.Format{}, 0, err
		}
		_ = d.ws.SetVolume(ctx, 100)
	}
	ring.Reset()
	ring.SetActive(true)

	_, dur := d.tracker.positionAndDuration()
	s := newSoloistCaptureStreamer(c, d, ring, token, rate)
	return s, s.Format(), dur, nil
}

// Close shuts down the Soloist daemon and the PCM capture.
func (c *soloistController) Close() {
	if c == nil {
		return
	}
	if c.cancel != nil {
		c.cancel()
	}
	c.mu.Lock()
	c.closed = true
	d := c.daemon
	capObj := c.capture
	c.daemon = nil
	c.capture = nil
	c.mu.Unlock()

	if c.direct != nil {
		c.direct.closeWorker()
	}
	if d != nil {
		d.Close()
	}
	if capObj != nil {
		capObj.Close()
	}
}

// ----- PCM capture streamer (beep.StreamSeekCloser) -------------------------

const (
	soloistCaptureTailGrace    = 150 * time.Millisecond
	soloistCaptureStallTimeout = 100 * time.Millisecond

	// soloistCaptureStartWait is the time that a new capture gets to become
	// ready before the track starts. After it, Soloist starts the track
	// silent and has soloistCaptureReadyTimeout to open its audio output.
	soloistCaptureStartWait    = 500 * time.Millisecond
	soloistCaptureReadyTimeout = 10 * time.Second
)

type soloistCaptureStreamer struct {
	ctrl   *soloistController
	daemon *soloistDaemon
	ring   *pcmRing
	token  uint64
	rate   int // sample rate of the captured PCM

	closing    atomic.Bool
	stopCh     chan struct{}
	stopOnce   sync.Once
	paused     atomic.Bool
	finishedAt atomic.Int64 // unix nanos when track end was observed
	tail       int          // frames left to play after the track end; only Stream uses it

	mu     sync.Mutex
	closed bool
	err    error

	cmdCh   chan soloistCmd
	cmdDone chan struct{}
}

type soloistCmdKind int

const (
	soloistCmdPause soloistCmdKind = iota
	soloistCmdResume
	soloistCmdSeek
	soloistCmdVolume
)

type soloistCmd struct {
	kind  soloistCmdKind
	posMs int64
	vol   int
}

func newSoloistCaptureStreamer(ctrl *soloistController, d *soloistDaemon, ring *pcmRing, token uint64, rate int) *soloistCaptureStreamer {
	s := &soloistCaptureStreamer{
		ctrl:    ctrl,
		daemon:  d,
		ring:    ring,
		token:   token,
		rate:    rate,
		stopCh:  make(chan struct{}),
		cmdCh:   make(chan soloistCmd, 8),
		cmdDone: make(chan struct{}),
	}
	go s.cmdLoop()
	return s
}

func (s *soloistCaptureStreamer) cmdLoop() {
	defer close(s.cmdDone)
	for cmd := range s.cmdCh {
		// Coalesce burst seeks so rapid keypresses only dispatch the newest target.
		for cmd.kind == soloistCmdSeek {
			select {
			case next, ok := <-s.cmdCh:
				if !ok {
					goto run
				}
				if next.kind == soloistCmdSeek {
					cmd = next
					continue
				}
				s.execCmd(cmd)
				cmd = next
			default:
				goto run
			}
		}
	run:
		s.execCmd(cmd)
	}
}

// owner reports whether Soloist still belongs to this streamer. The next track
// takes over the daemon, the tracker and the ring when it starts to load.
func (s *soloistCaptureStreamer) owner() bool {
	return s.ctrl.activeStreamer.Load() == s.token
}

func (s *soloistCaptureStreamer) execCmd(cmd soloistCmd) {
	s.daemon.playMu.Lock()
	defer s.daemon.playMu.Unlock()
	if s.closing.Load() || !s.owner() || !s.daemon.alive() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	switch cmd.kind {
	case soloistCmdPause:
		_ = s.daemon.ws.Pause(ctx)
	case soloistCmdResume:
		_ = s.daemon.ws.Play(ctx, "")
	case soloistCmdSeek:
		_ = s.daemon.ws.Seek(ctx, cmd.posMs)
	}
}

func (s *soloistCaptureStreamer) enqueue(cmd soloistCmd) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.cmdCh <- cmd:
	default:
		// Drop oldest queued command when saturated so Seek/Pause never block the audio thread.
		select {
		case <-s.cmdCh:
		default:
		}
		select {
		case s.cmdCh <- cmd:
		default:
		}
	}
}

func (s *soloistCaptureStreamer) Format() beep.Format {
	return beep.Format{
		SampleRate:  beep.SampleRate(s.rate),
		NumChannels: 2,
		Precision:   4,
	}
}

// Stream fills all len(samples) frames from the PCM capture ring buffer.
// gaplessStreamer treats any short read (n < len(samples)) as track
// EOF, so Stream only returns fewer than len(samples) frames when the track
// finishes, is interrupted, or errors. If Soloist buffers mid-track without
// delivering audio for soloistCaptureStallTimeout, the remainder is filled
// with silence so speaker.Lock stays responsive without triggering EOF.
func (s *soloistCaptureStreamer) Stream(samples [][2]float64) (int, bool) {
	if len(samples) == 0 {
		return 0, !s.closing.Load()
	}

	filled := 0
	var waitTimer *time.Timer
	stopTimer := func() {
		if waitTimer == nil {
			return
		}
		if !waitTimer.Stop() {
			select {
			case <-waitTimer.C:
			default:
			}
		}
		waitTimer = nil
	}
	defer stopTimer()

	for filled < len(samples) {
		if s.closing.Load() {
			return 0, false
		}
		if err := s.captureOrDaemonErr(); err != nil {
			s.mu.Lock()
			s.err = err
			s.mu.Unlock()
			return 0, false
		}
		if n := s.readRing(samples[filled:]); n > 0 {
			filled += n
			stopTimer()
			continue
		}
		ended, tailWait := s.trackEndState()
		if ended {
			if filled > 0 {
				return filled, true
			}
			return 0, false
		}

		waitDur := soloistCaptureStallTimeout
		if tailWait > 0 && tailWait < waitDur {
			waitDur = tailWait
		}
		if waitTimer == nil {
			waitTimer = time.NewTimer(waitDur)
		}

		select {
		case <-s.stopCh:
			return 0, false
		case <-s.ring.Ready():
		case <-s.daemon.tracker.notify():
		case <-waitTimer.C:
			waitTimer = nil
			if ended, _ := s.trackEndState(); ended {
				if filled > 0 {
					return filled, true
				}
				return 0, false
			}
			// Soloist is buffering; pad the rest of this buffer with silence
			// and return a full read so gaplessStreamer does not drain early.
			clear(samples[filled:])
			return len(samples), true
		}
	}
	return filled, true
}

// readRing copies captured frames into dst. After the track finished, it stops
// at the end of the tail: the frames that the ring held at that moment, plus
// the grace window. The capture delivers silence after the track, so a ring
// with a backlog never runs empty.
func (s *soloistCaptureStreamer) readRing(dst [][2]float64) int {
	if !s.daemon.tracker.isFinished() {
		return s.ring.ReadFrames(dst)
	}
	if s.finishedAt.CompareAndSwap(0, time.Now().UnixNano()) {
		s.tail = s.ring.Buffered() + s.Format().SampleRate.N(soloistCaptureTailGrace)
	}
	n := s.ring.ReadFrames(dst[:min(len(dst), s.tail)])
	s.tail -= n
	return n
}

func (s *soloistCaptureStreamer) captureOrDaemonErr() error {
	if err := s.daemon.trackErr(); err != nil {
		return err
	}
	return s.ring.Err()
}

// trackEndState reports whether the track has finished and the capture tail
// has played or its grace window has elapsed. When the track finished but
// grace remains, tailWait returns the remaining duration to wait for trailing
// captured audio. Stream calls it when readRing returns no frames.
func (s *soloistCaptureStreamer) trackEndState() (ended bool, tailWait time.Duration) {
	finishedAt := s.finishedAt.Load()
	if finishedAt == 0 {
		return false, 0
	}
	if s.tail == 0 {
		return true, 0
	}
	if s.ring.Buffered() > 0 {
		return false, 0
	}
	elapsed := time.Duration(time.Now().UnixNano() - finishedAt)
	if elapsed >= soloistCaptureTailGrace {
		return true, 0
	}
	return false, soloistCaptureTailGrace - elapsed
}

func (s *soloistCaptureStreamer) Err() error {
	s.mu.Lock()
	err := s.err
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.captureOrDaemonErr()
}

func (s *soloistCaptureStreamer) Len() int {
	_, dur := s.daemon.tracker.positionAndDuration()
	return int(dur.Milliseconds() * int64(s.rate) / 1000)
}

func (s *soloistCaptureStreamer) Position() int {
	pos, _ := s.daemon.tracker.positionAndDuration()
	return int(pos.Milliseconds() * int64(s.rate) / 1000)
}

func (s *soloistCaptureStreamer) Seek(p int) error {
	if s.closing.Load() || !s.owner() {
		return nil
	}
	posMs := int64(p) * 1000 / int64(s.rate)
	s.daemon.tracker.setOptimisticSeek(posMs)
	s.ring.Reset()
	s.enqueue(soloistCmd{kind: soloistCmdSeek, posMs: posMs})
	return nil
}

// SetPaused implements player.PauseNotifier so Soloist pauses and resumes in
// lockstep with Beep's speaker suspend/resume. While the next track loads, a
// pause must not reach Soloist, or the load does not end. The Model pauses that
// track after its start.
func (s *soloistCaptureStreamer) SetPaused(paused bool) {
	if s.closing.Load() || !s.owner() {
		return
	}
	s.paused.Store(paused)
	s.daemon.tracker.setUserPaused(paused)
	if paused {
		s.ring.SetActive(false)
		s.enqueue(soloistCmd{kind: soloistCmdPause})
	} else {
		s.ring.Reset()
		s.ring.SetActive(true)
		s.enqueue(soloistCmd{kind: soloistCmdResume})
	}
}

// Interrupt implements player.Interrupter.
func (s *soloistCaptureStreamer) Interrupt() {
	s.closing.Store(true)
	s.stopOnce.Do(func() { close(s.stopCh) })
}

func (s *soloistCaptureStreamer) Close() error {
	s.Interrupt()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	close(s.cmdCh)
	s.mu.Unlock()
	defer s.ctrl.trackEnded()

	<-s.cmdDone

	// Only pause Soloist and silence the ring if no newer capture streamer took over.
	s.daemon.playMu.Lock()
	defer s.daemon.playMu.Unlock()
	if s.owner() {
		s.ring.SetActive(false)
		s.daemon.tracker.clearTrack()
		s.daemon.pause()
	}
	return nil
}

// LockFreeStatus implements player.LockFreeStatus because Position, Len, and
// Err read thread-safe tracker state without needing speaker.Lock().
func (*soloistCaptureStreamer) LockFreeStatus() {}

// RealTime implements player.RealTime because Soloist plays each track in real
// time.
func (*soloistCaptureStreamer) RealTime() {}

// Compile-time checks for optional player streamer interfaces.
var (
	_ beep.StreamSeekCloser = (*soloistCaptureStreamer)(nil)
	_ player.Interrupter    = (*soloistCaptureStreamer)(nil)
	_ player.PauseNotifier  = (*soloistCaptureStreamer)(nil)
	_ player.LockFreeStatus = (*soloistCaptureStreamer)(nil)
	_ player.RealTime       = (*soloistCaptureStreamer)(nil)
)

// ----- Direct Soloist player (player.ExternalPlayer) ------------------------

type soloistDirectPlayer struct {
	ctrl *soloistController

	mu        sync.Mutex
	daemon    *soloistDaemon
	active    bool
	lastVol   int
	hasVol    bool
	closed    bool
	cmdCh     chan soloistCmd
	cmdDone   chan struct{}
	closeOnce sync.Once
}

func newSoloistDirectPlayer(ctrl *soloistController) *soloistDirectPlayer {
	p := &soloistDirectPlayer{
		ctrl:    ctrl,
		lastVol: -1,
		cmdCh:   make(chan soloistCmd, 16),
		cmdDone: make(chan struct{}),
	}
	go p.cmdLoop()
	return p
}

func (p *soloistDirectPlayer) cmdLoop() {
	defer close(p.cmdDone)
	for cmd := range p.cmdCh {
		// Coalesce burst volume or seek commands to the latest value.
		for cmd.kind == soloistCmdVolume || cmd.kind == soloistCmdSeek {
			select {
			case next, ok := <-p.cmdCh:
				if !ok {
					goto run
				}
				if next.kind == cmd.kind {
					cmd = next
					continue
				}
				p.execCmd(cmd)
				cmd = next
			default:
				goto run
			}
		}
	run:
		p.execCmd(cmd)
	}
}

func (p *soloistDirectPlayer) execCmd(cmd soloistCmd) {
	p.mu.Lock()
	d := p.daemon
	p.mu.Unlock()
	if d == nil || !d.alive() {
		return
	}
	d.playMu.Lock()
	defer d.playMu.Unlock()
	// A late command of the old track must not start it again after a stop, and
	// it must not end the load of the next track.
	if cmd.kind != soloistCmdVolume && !d.tracker.hasStarted() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	switch cmd.kind {
	case soloistCmdPause:
		_ = d.ws.Pause(ctx)
	case soloistCmdResume:
		_ = d.ws.Play(ctx, "")
	case soloistCmdSeek:
		_ = d.ws.Seek(ctx, cmd.posMs)
	case soloistCmdVolume:
		_ = d.ws.SetVolume(ctx, cmd.vol)
	}
}

func (p *soloistDirectPlayer) enqueue(cmd soloistCmd) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	select {
	case p.cmdCh <- cmd:
	default:
		select {
		case <-p.cmdCh:
		default:
		}
		select {
		case p.cmdCh <- cmd:
		default:
		}
	}
}

func (p *soloistDirectPlayer) Play(ctx context.Context, uri string, knownDuration, offset time.Duration) error {
	d, _, err := p.ctrl.ensureDaemon(ctx, false)
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.daemon = d
	p.active = true
	vol := p.lastVol
	hasVol := p.hasVol
	p.mu.Unlock()

	if hasVol {
		_ = d.ws.SetVolume(ctx, vol)
	}
	if err := d.playTrack(ctx, uri, knownDuration, offset, nil); err != nil {
		p.mu.Lock()
		p.active = false
		p.mu.Unlock()
		return err
	}
	return nil
}

func (p *soloistDirectPlayer) Stop() {
	p.mu.Lock()
	d := p.daemon
	wasActive := p.active
	p.active = false
	p.mu.Unlock()

	if !wasActive || d == nil {
		return
	}
	d.playMu.Lock()
	defer d.playMu.Unlock()
	d.tracker.clearTrack()
	d.pause()
}

func (p *soloistDirectPlayer) SetPaused(paused bool) {
	p.mu.Lock()
	d := p.daemon
	active := p.active
	p.mu.Unlock()
	if !active || d == nil {
		return
	}
	d.tracker.setUserPaused(paused)
	if paused {
		p.enqueue(soloistCmd{kind: soloistCmdPause})
	} else {
		p.enqueue(soloistCmd{kind: soloistCmdResume})
	}
}

func (p *soloistDirectPlayer) Seek(delta time.Duration) error {
	p.mu.Lock()
	d := p.daemon
	active := p.active
	p.mu.Unlock()
	if !active || d == nil {
		return nil
	}
	pos, dur := d.tracker.positionAndDuration()
	target := max(pos+delta, 0)
	if dur > time.Second && target >= dur {
		target = dur - time.Second
	}
	ms := target.Milliseconds()
	d.tracker.setOptimisticSeek(ms)
	p.enqueue(soloistCmd{kind: soloistCmdSeek, posMs: ms})
	return nil
}

func (p *soloistDirectPlayer) SetVolume(db, minDB float64) {
	vol := dbToSoloistVolume(db, minDB)
	p.mu.Lock()
	changed := !p.hasVol || p.lastVol != vol
	p.lastVol = vol
	p.hasVol = true
	active := p.active
	p.mu.Unlock()
	if active && changed {
		p.enqueue(soloistCmd{kind: soloistCmdVolume, vol: vol})
	}
}

func (p *soloistDirectPlayer) PositionAndDuration() (time.Duration, time.Duration) {
	p.mu.Lock()
	d := p.daemon
	active := p.active
	p.mu.Unlock()
	if !active || d == nil {
		return 0, 0
	}
	return d.tracker.positionAndDuration()
}

// Drained reports the end of the track. After the end of Soloist, the rest of
// the track does not come, so the queue goes on.
func (p *soloistDirectPlayer) Drained() bool {
	p.mu.Lock()
	d := p.daemon
	active := p.active
	p.mu.Unlock()
	if !active || d == nil {
		return false
	}
	return d.tracker.isFinished() || !d.alive()
}

func (p *soloistDirectPlayer) Seekable() bool {
	p.mu.Lock()
	active := p.active
	p.mu.Unlock()
	return active
}

func (p *soloistDirectPlayer) Err() error {
	p.mu.Lock()
	d := p.daemon
	active := p.active
	p.mu.Unlock()
	if !active || d == nil {
		return nil
	}
	return d.trackErr()
}

func (p *soloistDirectPlayer) closeWorker() {
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		close(p.cmdCh)
		p.mu.Unlock()
		<-p.cmdDone
	})
}

// dbToSoloistVolume maps cliamp's dB volume [minDB, +6] onto Soloist's 0..100
// perceptual scale. Values at or below minDB mute (0), and 0 dB or above map
// to full volume (100).
func dbToSoloistVolume(db, minDB float64) int {
	if math.IsNaN(db) || math.IsNaN(minDB) {
		return 100
	}
	if db <= minDB {
		return 0
	}
	if db >= 0 || minDB >= 0 {
		return 100
	}
	pct := (db - minDB) / (-minDB) * 100.0
	return max(0, min(int(math.Round(pct)), 100))
}

var _ player.ExternalPlayer = (*soloistDirectPlayer)(nil)
