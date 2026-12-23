package spotify

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/applog"
)

const (
	soloistWSReadyTimeout   = 15 * time.Second
	soloistLoginWaitTimeout = 10 * time.Second
	soloistTrackStartWait   = 15 * time.Second

	// soloistOutputWait limits the read of the last output after Soloist
	// ended, because a child of Soloist can keep the pipe open.
	soloistOutputWait = 500 * time.Millisecond
)

// soloistTrackTracker maintains the synchronized playback state of one active
// track driven on Soloist, shared by PCM capture mode and Direct mode.
type soloistTrackTracker struct {
	mu       sync.Mutex
	notifyCh chan struct{} // closed and replaced on every state change

	// Auth / daemon state
	authSeen bool
	loggedIn bool

	// Active track state
	active        bool
	targetURI     string
	playingURI    string // canonical item URI Soloist started (may differ on track relinking)
	decoderURI    string
	format        soloistFormat
	playAcked     bool // command_result for play arrived
	awaitingStart bool
	started       bool
	startedAt     time.Time
	userPaused    bool
	finished      bool
	status        string
	durationMs    int64
	maxPosMs      int64
	posAnchorMs   int64
	posAnchorAt   time.Time
	posSpeed      float64
	lastErr       error

	// request counts the play requests, so the end of an old request does not
	// touch the track of a newer one.
	request uint64
	// abandonedUntil is the time until which Soloist can still start a track
	// that cliamp gave up.
	abandonedUntil time.Time

	// Optional hook invoked outside lock when Soloist moves to another URI
	// (e.g. Spotify Autoplay) or starts a track that cliamp gave up, so the
	// daemon can pause it immediately.
	onAutoplay func()
}

func newSoloistTrackTracker() *soloistTrackTracker {
	return &soloistTrackTracker{
		notifyCh: make(chan struct{}),
	}
}

func (t *soloistTrackTracker) signalLocked() {
	close(t.notifyCh)
	t.notifyCh = make(chan struct{})
}

func (t *soloistTrackTracker) notify() <-chan struct{} {
	t.mu.Lock()
	ch := t.notifyCh
	t.mu.Unlock()
	return ch
}

// beginTrack prepares the tracker for a new `play {uri}` request and returns
// the number of that request.
func (t *soloistTrackTracker) beginTrack(uri string, knownDuration time.Duration) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.request++
	t.abandonedUntil = time.Time{}
	t.active = true
	t.targetURI = uri
	t.playingURI = ""
	t.decoderURI = ""
	t.format = soloistFormat{}
	t.playAcked = false
	t.awaitingStart = true
	t.started = false
	t.startedAt = time.Time{}
	t.userPaused = false
	t.finished = false
	t.status = "buffering"
	t.durationMs = knownDuration.Milliseconds()
	t.maxPosMs = 0
	t.posAnchorMs = 0
	t.posAnchorAt = time.Now()
	t.posSpeed = 0
	t.lastErr = nil
	t.signalLocked()
	return t.request
}

// clearTrack detaches tracking on Stop or Close.
func (t *soloistTrackTracker) clearTrack() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.clearLocked()
}

// dropTrack detaches the track of request. It returns false when the request
// has no track, because a stop or a newer request took it away.
func (t *soloistTrackTracker) dropTrack(request uint64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.active || t.request != request {
		return false
	}
	t.clearLocked()
	return true
}

func (t *soloistTrackTracker) clearLocked() {
	if t.awaitingStart {
		t.abandonedUntil = time.Now().Add(soloistTrackStartWait)
	}
	t.active = false
	t.targetURI = ""
	t.playingURI = ""
	t.playAcked = false
	t.awaitingStart = false
	t.started = false
	t.userPaused = false
	t.finished = false
	t.posSpeed = 0
	t.signalLocked()
}

func (t *soloistTrackTracker) setUserPaused(paused bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.active {
		return
	}
	now := time.Now()
	posMs := t.positionMsLocked(now)
	t.userPaused = paused
	t.posAnchorMs = posMs
	t.posAnchorAt = now
	if paused {
		t.posSpeed = 0
	} else {
		t.posSpeed = 1.0
	}
	t.signalLocked()
}

func (t *soloistTrackTracker) setOptimisticSeek(posMs int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.active {
		return
	}
	if posMs < 0 {
		posMs = 0
	}
	if t.durationMs > 0 && posMs > t.durationMs {
		posMs = t.durationMs
	}
	t.posAnchorMs = posMs
	t.posAnchorAt = time.Now()
	if posMs <= 1000 {
		// Rewound near the beginning: reset maxPosMs so a transient state
		// does not look like a completed track that rewound to 0.
		t.maxPosMs = posMs
	} else if posMs > t.maxPosMs {
		t.maxPosMs = posMs
	}
	t.signalLocked()
}

func (t *soloistTrackTracker) positionMsLocked(now time.Time) int64 {
	pos := t.posAnchorMs
	if !t.posAnchorAt.IsZero() && t.posSpeed > 0 && !t.userPaused && !t.finished {
		elapsed := now.Sub(t.posAnchorAt).Seconds() * 1000.0 * t.posSpeed
		if elapsed > 0 {
			pos += int64(elapsed)
		}
	}
	if pos < 0 {
		pos = 0
	}
	if t.durationMs > 0 && pos > t.durationMs {
		pos = t.durationMs
	}
	return pos
}

// stopClockLocked stops the clock at the position that it shows.
func (t *soloistTrackTracker) stopClockLocked(now time.Time) {
	t.posAnchorMs, t.posAnchorAt = t.positionMsLocked(now), now
	t.posSpeed = 0
}

func (t *soloistTrackTracker) positionAndDuration() (pos, dur time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.active {
		return 0, 0
	}
	posMs := t.positionMsLocked(time.Now())
	return time.Duration(posMs) * time.Millisecond, time.Duration(t.durationMs) * time.Millisecond
}

func (t *soloistTrackTracker) isFinished() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.finished
}

// hasTrack reports whether cliamp loads or plays a track on Soloist.
func (t *soloistTrackTracker) hasTrack() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.active && !t.finished
}

// hasStarted reports whether Soloist confirmed the start of the track.
func (t *soloistTrackTracker) hasStarted() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.started
}

func (t *soloistTrackTracker) err() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastErr
}

func (t *soloistTrackTracker) fail(err error) {
	if err == nil {
		return
	}
	t.mu.Lock()
	if t.lastErr == nil {
		t.lastErr = err
	}
	t.stopClockLocked(time.Now())
	t.signalLocked()
	t.mu.Unlock()
}

func (t *soloistTrackTracker) handleEvent(ev soloistEvent) {
	var stopAutoplay bool

	t.mu.Lock()
	now := time.Now()

	switch ev.Type {
	case "auth_state":
		t.authSeen = true
		t.loggedIn = ev.LoggedIn
		if !ev.LoggedIn && t.active {
			t.lastErr = ErrSoloistNotPaired
			t.stopClockLocked(now)
		}
		t.signalLocked()

	case "playback_state":
		t.applyStatusLocked(ev.Status, ev.Item, ev.Context, ev.Position, now, &stopAutoplay)
		t.signalLocked()

	case "playback_changed":
		t.applyStatusLocked(ev.Status, nil, nil, nil, now, &stopAutoplay)
		t.signalLocked()

	case "track_changed":
		t.applyItemLocked(ev.Item, nil, &stopAutoplay)
		t.signalLocked()

	case "position_sync":
		t.applyPositionLocked(ev.Position, now)
		t.signalLocked()

	case "command_result":
		if t.active && ev.Command == "play" {
			t.playAcked = true
			t.signalLocked()
		}

	case "error":
		if t.active && t.awaitingStart && ev.Message != "" {
			t.lastErr = fmt.Errorf("spotify: Soloist error: %s", ev.Message)
			t.signalLocked()
		}

	case "ws_closed":
		if t.active && !t.finished && t.lastErr == nil {
			t.lastErr = fmt.Errorf("spotify: Soloist connection closed (%s)", ev.Message)
			t.stopClockLocked(now)
			t.signalLocked()
		}
	}

	hook := t.onAutoplay
	t.mu.Unlock()

	if stopAutoplay && hook != nil {
		hook()
	}
}

func (t *soloistTrackTracker) matchesCurrentTrackLocked(uri string) bool {
	if uri == "" {
		return true
	}
	if uri == t.targetURI {
		return true
	}
	return t.playingURI != "" && uri == t.playingURI
}

func (t *soloistTrackTracker) applyItemLocked(item, ctxEntity *soloistEntity, stopAutoplay *bool) {
	if !t.active || item == nil || item.URI == "" {
		return
	}
	// Adopt a Spotify-relinked track URI when the playback context matches our
	// requested track or while we are waiting for our play request to land.
	contextMatches := ctxEntity != nil && ctxEntity.URI == t.targetURI
	if item.URI == t.targetURI || contextMatches || (t.awaitingStart && t.playAcked && t.playingURI == "") {
		t.playingURI = item.URI
		if item.Decorations.Playback.DurationMs > 0 {
			t.durationMs = item.Decorations.Playback.DurationMs
		}
		return
	}
	if t.matchesCurrentTrackLocked(item.URI) {
		if item.Decorations.Playback.DurationMs > 0 {
			t.durationMs = item.Decorations.Playback.DurationMs
		}
		return
	}
	// Soloist moved on to a different track (e.g. Spotify Autoplay) after our
	// requested track started playing.
	if t.started && !t.finished {
		t.finished = true
		t.posSpeed = 0
		*stopAutoplay = true
	}
}

func (t *soloistTrackTracker) applyPositionLocked(pos *soloistPosition, now time.Time) {
	if !t.active || pos == nil {
		return
	}
	posMs := pos.PositionMs
	if pos.TimestampMs > 0 && pos.Speed > 0 {
		if skew := now.UnixMilli() - pos.TimestampMs; skew > 0 && skew < 2000 {
			posMs += int64(float64(skew) * pos.Speed)
		}
	}
	if posMs < 0 {
		posMs = 0
	}
	t.posAnchorMs = posMs
	t.posAnchorAt = now
	t.posSpeed = pos.Speed
	if posMs > t.maxPosMs {
		t.maxPosMs = posMs
	}
	if t.awaitingStart && pos.Speed > 0 {
		t.awaitingStart = false
		t.started = true
		t.startedAt = now
		t.status = "playing"
	}
	// Soloist can send position_sync{position_ms: 0, speed: 0} right after
	// playback_changed{status: "paused"} when a single item finishes.
	if t.started && !t.userPaused && !t.finished && t.status == "paused" && pos.Speed == 0 {
		if t.reachedTrackEndLocked(posMs, now) {
			t.finished = true
		}
	}
}

func (t *soloistTrackTracker) applyStatusLocked(status string, item, ctxEntity *soloistEntity, pos *soloistPosition, now time.Time, stopAutoplay *bool) {
	if !t.active {
		if status == "playing" && now.Before(t.abandonedUntil) {
			*stopAutoplay = true
		}
		return
	}
	if item != nil {
		t.applyItemLocked(item, ctxEntity, stopAutoplay)
		if t.finished {
			return
		}
	}
	if status != "" {
		t.status = status
	}
	if pos != nil {
		t.applyPositionLocked(pos, now)
	}
	switch status {
	case "playing":
		// Confirm start when item/context matches our track, or after Soloist
		// acknowledged our play command.
		itemOK := item == nil || item.URI == "" || t.matchesCurrentTrackLocked(item.URI) || (ctxEntity != nil && ctxEntity.URI == t.targetURI)
		if t.awaitingStart && itemOK {
			t.awaitingStart = false
			t.started = true
			t.startedAt = now
		}
		if t.started && !t.userPaused && t.posSpeed == 0 {
			t.posAnchorAt = now
			t.posSpeed = 1.0
		}
	case "paused":
		curMs := t.positionMsLocked(now)
		t.posAnchorMs = curMs
		t.posAnchorAt = now
		t.posSpeed = 0
		if t.started && !t.userPaused && !t.finished {
			if t.reachedTrackEndLocked(curMs, now) {
				t.finished = true
			}
		}
	case "idle":
		t.posSpeed = 0
		if t.started && !t.userPaused && !t.finished {
			t.finished = true
		}
	}
}

func (t *soloistTrackTracker) reachedTrackEndLocked(posMs int64, now time.Time) bool {
	// Past the last item it was given, Soloist pauses rewound to 0:00.
	if posMs <= 1000 && (t.maxPosMs >= 2000 || (!t.startedAt.IsZero() && now.Sub(t.startedAt) >= 2*time.Second)) {
		return true
	}
	// Or Soloist paused right at the end of the track.
	if t.durationMs > 0 && posMs >= t.durationMs-2000 {
		return true
	}
	return false
}

// soloistDaemon supervises one running `soloist` subprocess and its local
// WebSocket connection.
type soloistDaemon struct {
	cmd      *exec.Cmd
	ws       *soloistClient
	tracker  *soloistTrackTracker
	dataDir  string
	done     chan struct{}
	exitErr  error
	exitCode int

	binaryPath string // the soloist_path setting

	// playMu keeps the pause of an old track before the play command of the
	// next one.
	playMu sync.Mutex

	stderrMu     sync.Mutex
	busyDir      bool
	unpairedHint bool

	closeOnce sync.Once
}

// soloistEnv returns base with PIPEWIRE_NODE and PULSE_SINK both set to sink.
// cliamp sets PIPEWIRE_NODE to audio_device for its own output, and
// libpipewire lets that variable replace the target that Soloist gives its
// stream. Soloist then plays past the capture sink, and the visualizer gets
// silence.
func soloistEnv(base []string, sink string) []string {
	env := make([]string, 0, len(base)+2)
	for _, kv := range base {
		if strings.HasPrefix(kv, "PIPEWIRE_NODE=") || strings.HasPrefix(kv, "PULSE_SINK=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "PIPEWIRE_NODE="+sink, "PULSE_SINK="+sink)
}

func startSoloistDaemon(ctx context.Context, opts SoloistOptions, pipewireSink string) (*soloistDaemon, error) {
	apiKey, _ := ResolveSoloistAPIKey(opts.APIKey)
	if apiKey == "" {
		return nil, ErrSoloistNoAPIKey
	}
	binPath, err := ResolveSoloistBinary(opts.BinaryPath)
	if err != nil {
		return nil, err
	}
	// Best-effort version check warns about upcoming 90-day expiry early.
	if info, vErr := CheckSoloistVersion(ctx, binPath); vErr != nil {
		if errors.Is(vErr, ErrSoloistExpired) {
			return nil, soloistExpiredError(opts.BinaryPath)
		}
	} else if info.ExpiringSoon {
		applog.UserWarn("spotify: Soloist build expires in %d day(s). %s", info.DaysLeft, SoloistUpdateAdvice(opts.BinaryPath))
	}

	dataDir := opts.DataDir
	if dataDir == "" {
		dataDir, err = SoloistDataDir()
		if err != nil {
			return nil, err
		}
	}
	cacheDir := opts.CacheDir
	if cacheDir == "" {
		cacheDir, err = SoloistCacheDir()
		if err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("spotify: create Soloist data dir: %w", err)
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return nil, fmt.Errorf("spotify: create Soloist cache dir: %w", err)
	}
	if err := WriteSoloistAudioPrefs(dataDir, opts.Quality); err != nil {
		return nil, err
	}

	// Remove stale runtime endpoint files so we only connect to the daemon we spawn.
	_ = os.Remove(filepath.Join(dataDir, "ws.addr"))
	_ = os.Remove(filepath.Join(dataDir, "ws.port"))

	device := strings.TrimSpace(opts.DeviceName)
	if device == "" {
		device = SoloistDefaultDeviceName
	}

	args := []string{
		"--device-name", device,
		"--api-key", apiKey,
		"--data-dir", dataDir,
		"--cache-dir", cacheDir,
		"--cache-size", strconv.Itoa(soloistCacheSizeMB),
		"--ws", "127.0.0.1:0",
		"--verbose", // Only the decoder diagnostics identify the source codec.
	}
	if pipewireSink != "" {
		args = append(args, "--pipewire-device", pipewireSink, "--initial-volume", "100")
	} else if runtime.GOOS == "linux" && strings.TrimSpace(opts.AudioDevice) != "" {
		args = append(args, "--pipewire-device", strings.TrimSpace(opts.AudioDevice))
	}

	// SECURITY: never log cmd.Args because it carries the user's API key.
	cmd := exec.Command(binPath, args...)
	if pipewireSink != "" {
		cmd.Env = soloistEnv(os.Environ(), pipewireSink)
	} else if runtime.GOOS == "linux" && strings.TrimSpace(opts.AudioDevice) != "" {
		cmd.Env = soloistEnv(os.Environ(), strings.TrimSpace(opts.AudioDevice))
	}

	output, outputW := io.Pipe()
	cmd.Stdout, cmd.Stderr = outputW, outputW
	cmd.WaitDelay = soloistOutputWait
	endWithParent(cmd)

	d := &soloistDaemon{
		cmd:        cmd,
		tracker:    newSoloistTrackTracker(),
		dataDir:    dataDir,
		binaryPath: opts.BinaryPath,
		done:       make(chan struct{}),
	}
	started := make(chan error)
	go func() {
		// Linux sees the end of this thread as the end of the parent, so the
		// thread stays until Soloist ends.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		err := cmd.Start()
		started <- err
		if err == nil {
			d.waitProcess(output, outputW)
		}
	}()
	if err := <-started; err != nil {
		return nil, fmt.Errorf("spotify: start Soloist: %w", err)
	}

	wsURL, err := d.waitWSEndpoint(ctx)
	if err != nil {
		d.Close()
		return nil, err
	}

	if err := d.connect(ctx, wsURL); err != nil {
		d.Close()
		return nil, err
	}

	if err := d.waitLoggedIn(ctx); err != nil {
		d.Close()
		return nil, err
	}

	// Cliamp owns shuffle and repeat for the queue.
	optCtx, optCancel := context.WithTimeout(ctx, 3*time.Second)
	defer optCancel()
	_ = d.ws.SetShuffle(optCtx, false)
	_ = d.ws.SetRepeatTrack(optCtx, false)
	_ = d.ws.SetRepeatContext(optCtx, false)

	applog.Info("spotify: Soloist daemon ready (device=%q pipewire_sink=%q)", device, pipewireSink)
	return d, nil
}

// connect opens the WebSocket of Soloist.
func (d *soloistDaemon) connect(ctx context.Context, wsURL string) error {
	ws, err := dialSoloistWS(ctx, wsURL, d.tracker.handleEvent)
	if err != nil {
		return err
	}
	d.ws = ws
	// The WebSocket read goroutine already calls handleEvent, which reads
	// onAutoplay under mu.
	d.tracker.mu.Lock()
	d.tracker.onAutoplay = d.pauseStray
	d.tracker.mu.Unlock()
	return nil
}

// Discard raw diagnostics. They can contain account data. Drain even oversized
// lines so a full pipe cannot block playback.
func (d *soloistDaemon) scanDiagnostics(r io.Reader) {
	reader := bufio.NewReader(r)
	for {
		buf, more, err := reader.ReadLine()
		if err != nil {
			return
		}
		if more {
			for more {
				_, more, _ = reader.ReadLine()
			}
			continue
		}
		line := strings.TrimSpace(string(buf))
		if strings.Contains(line, "\x1b") {
			line = strings.TrimSpace(ansi.Strip(line))
		}
		if _, msg, ok := strings.Cut(line, "] "); ok && strings.Contains(line, "[f:") {
			line = strings.TrimSpace(msg)
		}
		if key, value, ok := strings.Cut(line, ": "); ok {
			switch key {
			case "track_uri", "codec", "sample rate":
				d.tracker.decoderField(key, strings.TrimSpace(value))
				continue
			}
		}
		lower := strings.ToLower(line)
		d.stderrMu.Lock()
		if strings.Contains(lower, "another session is running") {
			d.busyDir = true
		}
		if strings.Contains(lower, "waiting for login") {
			d.unpairedHint = true
		}
		d.stderrMu.Unlock()
	}
}

// waitProcess waits for the end of Soloist and for the scan of its output. The
// last lines can hold the reason of a failed start.
func (d *soloistDaemon) waitProcess(output *io.PipeReader, outputW *io.PipeWriter) {
	scanned := make(chan struct{})
	go func() {
		defer close(scanned)
		d.scanDiagnostics(output)
	}()
	err := d.cmd.Wait()
	_ = outputW.Close()
	<-scanned
	d.exitErr = err
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			d.exitCode = exitErr.ExitCode()
		}
	}
	close(d.done)
	if d.exitCode == SoloistExitExpired {
		d.tracker.fail(soloistExpiredError(d.binaryPath))
	} else if err != nil {
		d.tracker.fail(fmt.Errorf("spotify: Soloist exited (%v)", err))
	}
}

func (d *soloistDaemon) waitWSEndpoint(ctx context.Context) (string, error) {
	deadline := time.NewTimer(soloistWSReadyTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	addrPath := filepath.Join(d.dataDir, "ws.addr")
	portPath := filepath.Join(d.dataDir, "ws.port")

	for {
		addrBytes, addrErr := os.ReadFile(addrPath)
		portBytes, portErr := os.ReadFile(portPath)
		if addrErr == nil && portErr == nil {
			addr := strings.TrimSpace(string(addrBytes))
			port := strings.TrimSpace(string(portBytes))
			if addr != "" && port != "" {
				return "ws://" + net.JoinHostPort(addr, port), nil
			}
		}
		select {
		case <-d.done:
			return "", d.startupFailureError()
		case <-ctx.Done():
			return "", ctx.Err()
		case <-deadline.C:
			return "", fmt.Errorf("spotify: timed out waiting for Soloist WebSocket endpoint")
		case <-ticker.C:
		}
	}
}

func (d *soloistDaemon) waitLoggedIn(ctx context.Context) error {
	deadline := time.NewTimer(soloistLoginWaitTimeout)
	defer deadline.Stop()
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()

	for {
		d.tracker.mu.Lock()
		loggedIn := d.tracker.loggedIn
		authSeen := d.tracker.authSeen
		ch := d.tracker.notifyCh
		d.tracker.mu.Unlock()

		if loggedIn {
			return nil
		}
		d.stderrMu.Lock()
		unpaired := d.unpairedHint
		d.stderrMu.Unlock()
		if unpaired || (authSeen && !HasSoloistSession(d.dataDir)) {
			return ErrSoloistNotPaired
		}

		select {
		case <-ch:
		case <-d.done:
			return d.startupFailureError()
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			if HasSoloistSession(d.dataDir) {
				return fmt.Errorf("spotify: Soloist did not log in to Spotify within %v. Check the network connection and play the track again", soloistLoginWaitTimeout)
			}
			return ErrSoloistNotPaired
		case <-poll.C:
		}
	}
}

func (d *soloistDaemon) startupFailureError() error {
	if d.exitCode == SoloistExitExpired {
		return soloistExpiredError(d.binaryPath)
	}
	d.stderrMu.Lock()
	busy := d.busyDir
	unpaired := d.unpairedHint
	d.stderrMu.Unlock()
	if busy {
		return ErrSoloistBusy
	}
	if unpaired {
		return ErrSoloistNotPaired
	}
	return fmt.Errorf("spotify: Soloist exited during startup (%v)", d.exitErr)
}

func (d *soloistDaemon) alive() bool {
	if d == nil {
		return false
	}
	select {
	case <-d.done:
		return false
	default:
	}
	return d.ws != nil && !d.ws.Closed()
}

// trackErr returns why the track of cliamp stopped before its end. The end of
// Soloist, or of the connection to it, stops each track that did not finish.
func (d *soloistDaemon) trackErr() error {
	if err := d.tracker.err(); err != nil || !d.tracker.hasTrack() || d.alive() {
		return err
	}
	return errors.New("spotify: Soloist ended")
}

// playTrack starts uri on Soloist and waits for playback confirmation. A
// takeOver that is not nil runs together with the play command. When it returns
// false, a newer track has Soloist, and playTrack sends no command.
func (d *soloistDaemon) playTrack(ctx context.Context, uri string, knownDuration, offset time.Duration, takeOver func() bool) error {
	d.playMu.Lock()
	if takeOver != nil && !takeOver() {
		d.playMu.Unlock()
		return errors.New("spotify: a newer track replaced this one")
	}
	request := d.tracker.beginTrack(uri, knownDuration)
	err := d.ws.Play(ctx, uri)
	d.playMu.Unlock()
	if err != nil {
		err = fmt.Errorf("spotify: Soloist play: %w", err)
	} else {
		err = d.waitStart(ctx, uri)
	}
	if err != nil {
		d.abandonTrack(request)
		return err
	}
	if offset > 0 {
		ms := offset.Milliseconds()
		d.tracker.setOptimisticSeek(ms)
		_ = d.ws.Seek(ctx, ms)
	}
	return nil
}

// abandonTrack gives up the track of request. Soloist still has its play
// command and can start the track later, so Soloist gets a pause. A newer
// request needs none, because its play command replaces the track.
func (d *soloistDaemon) abandonTrack(request uint64) {
	d.playMu.Lock()
	defer d.playMu.Unlock()
	if d.tracker.dropTrack(request) {
		d.pause()
	}
}

// pauseStray pauses a track that Soloist plays by itself: the next track of
// Spotify Autoplay, or a track that cliamp gave up.
func (d *soloistDaemon) pauseStray() {
	d.playMu.Lock()
	defer d.playMu.Unlock()
	if !d.tracker.hasTrack() {
		d.pause()
	}
}

// pause uses its own context, because the context of a caller can be over.
func (d *soloistDaemon) pause() {
	if !d.alive() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_ = d.ws.Pause(ctx)
}

// waitStart waits until Soloist confirms that uri plays.
func (d *soloistDaemon) waitStart(ctx context.Context, uri string) error {
	deadline := time.NewTimer(soloistTrackStartWait)
	defer deadline.Stop()
	poll := time.NewTicker(time.Second)
	defer poll.Stop()

	for {
		d.tracker.mu.Lock()
		started := d.tracker.started
		err := d.tracker.lastErr
		ch := d.tracker.notifyCh
		d.tracker.mu.Unlock()

		if err != nil {
			return err
		}
		if started {
			return nil
		}

		select {
		case <-ch:
		case <-poll.C:
			_ = d.ws.GetState(ctx)
		case <-d.done:
			return d.startupFailureError()
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return fmt.Errorf("spotify: timed out waiting for Soloist to start %s", uri)
		}
	}
}

func (d *soloistDaemon) Close() {
	if d == nil {
		return
	}
	d.closeOnce.Do(func() {
		d.tracker.clearTrack()
		if d.ws != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			_ = d.ws.Pause(ctx)
			_ = d.ws.Deactivate(ctx)
			cancel()
			d.ws.Close()
		}
		stopSoloistProcess(d.cmd, d.done)
	})
}
