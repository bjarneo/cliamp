package spotify

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/bjarneo/cliamp/playlist"
)

type fakeSoloistWSServer struct {
	srv      *httptest.Server
	mu       sync.Mutex
	conn     *websocket.Conn
	commands []map[string]any
	cmdCh    chan map[string]any
}

func newFakeSoloistWSServer(t *testing.T) *fakeSoloistWSServer {
	t.Helper()
	f := &fakeSoloistWSServer{
		cmdCh: make(chan map[string]any, 32),
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		f.mu.Lock()
		f.conn = conn
		f.mu.Unlock()
		defer conn.Close(websocket.StatusNormalClosure, "")

		// Send initial auth_state like real Soloist.
		_ = f.sendJSON(map[string]any{
			"type":        "auth_state",
			"logged_in":   true,
			"is_active":   true,
			"device_name": "cliamp",
		})

		for {
			_, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var msg map[string]any
			if json.Unmarshal(data, &msg) == nil {
				f.mu.Lock()
				f.commands = append(f.commands, msg)
				f.mu.Unlock()
				select {
				case f.cmdCh <- msg:
				default:
				}
			}
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSoloistWSServer) wsURL() string {
	return "ws" + strings.TrimPrefix(f.srv.URL, "http")
}

func (f *fakeSoloistWSServer) sendJSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f.mu.Lock()
	conn := f.conn
	f.mu.Unlock()
	if conn == nil {
		return errors.New("no client connected")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, data)
}

func TestSoloistWSClientAndTrackerLifecycle(t *testing.T) {
	srv := newFakeSoloistWSServer(t)
	tracker := newSoloistTrackTracker()

	var autoplayStopped atomic.Bool
	tracker.onAutoplay = func() { autoplayStopped.Store(true) }

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ws, err := dialSoloistWS(ctx, srv.wsURL(), tracker.handleEvent)
	if err != nil {
		t.Fatalf("dialSoloistWS() error = %v", err)
	}
	defer ws.Close()

	// Wait for initial auth_state.
	deadline := time.After(10 * time.Second)
	for {
		tracker.mu.Lock()
		ok := tracker.loggedIn
		ch := tracker.notifyCh
		tracker.mu.Unlock()
		if ok {
			break
		}
		select {
		case <-ch:
		case <-deadline:
			t.Fatal("timed out waiting for auth_state")
		}
	}

	// Start track and verify playing state + duration.
	tracker.beginTrack("spotify:track:song1", 0)
	if err := ws.Play(ctx, "spotify:track:song1"); err != nil {
		t.Fatalf("Play() error = %v", err)
	}
	cmd := <-srv.cmdCh
	if cmd["command"] != "play" || cmd["uri"] != "spotify:track:song1" {
		t.Fatalf("received command = %+v, want play song1", cmd)
	}

	_ = srv.sendJSON(map[string]any{
		"type":   "playback_state",
		"status": "playing",
		"item": map[string]any{
			"uri":         "spotify:track:song1",
			"entity_type": "track",
			"decorations": map[string]any{
				"playback": map[string]any{"duration_ms": 180000},
			},
		},
		"position": map[string]any{
			"position_ms":  10000,
			"timestamp_ms": time.Now().UnixMilli(),
			"speed":        1.0,
		},
	})

	waitCondition(t, tracker, func() bool {
		return tracker.started && tracker.durationMs == 180000
	})

	pos, dur := tracker.positionAndDuration()
	if dur != 180*time.Second || pos < 10*time.Second {
		t.Fatalf("PositionAndDuration() = (%v, %v), want >=10s / 180s", pos, dur)
	}

	// User-initiated pause must NOT mark track finished.
	tracker.setUserPaused(true)
	_ = srv.sendJSON(map[string]any{"type": "playback_changed", "status": "paused"})
	time.Sleep(30 * time.Millisecond)
	if tracker.isFinished() {
		t.Fatal("user pause marked track finished")
	}

	// Resume, then simulate natural track end (Soloist pauses rewound to 0:00).
	tracker.setUserPaused(false)
	_ = srv.sendJSON(map[string]any{"type": "playback_changed", "status": "playing"})
	_ = srv.sendJSON(map[string]any{"type": "playback_changed", "status": "paused"})
	_ = srv.sendJSON(map[string]any{
		"type":     "position_sync",
		"position": map[string]any{"position_ms": 0, "timestamp_ms": time.Now().UnixMilli(), "speed": 0.0},
	})
	waitCondition(t, tracker, func() bool { return tracker.finished })

	// Autoplay moving to another URI also marks finished and fires onAutoplay.
	tracker.beginTrack("spotify:track:song2", 120*time.Second)
	_ = srv.sendJSON(map[string]any{"type": "playback_changed", "status": "playing"})
	waitCondition(t, tracker, func() bool { return tracker.started })
	_ = srv.sendJSON(map[string]any{
		"type": "track_changed",
		"item": map[string]any{"uri": "spotify:track:autoplay999", "entity_type": "track"},
	})
	waitCondition(t, tracker, func() bool { return tracker.finished })
	// The hook runs after the tracker releases its lock.
	waitFor(t, "the onAutoplay hook", autoplayStopped.Load)

	// Spotify track relinking: requested URI appears in context while item carries
	// the relinked market URI. It must start cleanly and NOT trigger autoplay EOF.
	autoplayStopped.Store(false)
	tracker.beginTrack("spotify:track:originalID", 180*time.Second)
	_ = srv.sendJSON(map[string]any{
		"type":   "playback_state",
		"status": "playing",
		"context": map[string]any{
			"uri":         "spotify:track:originalID",
			"entity_type": "track",
		},
		"item": map[string]any{
			"uri":         "spotify:track:relinkedID",
			"entity_type": "track",
			"decorations": map[string]any{
				"playback": map[string]any{"duration_ms": 180000},
			},
		},
	})
	waitCondition(t, tracker, func() bool { return tracker.started && tracker.playingURI == "spotify:track:relinkedID" })
	if tracker.isFinished() || autoplayStopped.Load() {
		t.Fatal("relinked track was falsely treated as autoplay/finished")
	}
}

func waitCondition(t *testing.T, tr *soloistTrackTracker, cond func() bool) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		tr.mu.Lock()
		ok := cond()
		ch := tr.notifyCh
		tr.mu.Unlock()
		if ok {
			return
		}
		select {
		case <-ch:
		case <-deadline:
			t.Fatal("timed out waiting for tracker condition")
		}
	}
}

func TestPCMRingReadWriteOverflowAndSanitize(t *testing.T) {
	ring := newPCMRing(1024)
	ring.SetActive(true)

	// Encode 2 stereo float32le frames: (0.5, -0.25) and (NaN, +Inf).
	raw := make([]byte, 16)
	binary.LittleEndian.PutUint32(raw[0:4], math.Float32bits(0.5))
	binary.LittleEndian.PutUint32(raw[4:8], math.Float32bits(-0.25))
	binary.LittleEndian.PutUint32(raw[8:12], math.Float32bits(float32(math.NaN())))
	binary.LittleEndian.PutUint32(raw[12:16], math.Float32bits(float32(math.Inf(1))))
	ring.WriteFloat32LE(raw)

	out := make([][2]float64, 4)
	n := ring.ReadFrames(out)
	if n != 2 {
		t.Fatalf("ReadFrames() = %d, want 2", n)
	}
	if out[0][0] != 0.5 || out[0][1] != -0.25 {
		t.Errorf("frame 0 = %v, want [0.5 -0.25]", out[0])
	}
	if out[1][0] != 0 || out[1][1] != 0 {
		t.Errorf("non-finite frame 1 = %v, want [0 0]", out[1])
	}

	// Inactive ring discards frames.
	ring.SetActive(false)
	ring.WriteFloat32LE(raw)
	if ring.Buffered() != 0 {
		t.Fatalf("inactive ring buffered %d frames, want 0", ring.Buffered())
	}

	// Overflow keeps the newest frames up to capacity.
	ring.SetActive(true)
	big := make([]byte, 1100*8)
	for i := range 1100 {
		binary.LittleEndian.PutUint32(big[i*8:i*8+4], math.Float32bits(float32(i)))
	}
	ring.WriteFloat32LE(big)
	if ring.Buffered() != 1024 {
		t.Fatalf("overflow buffered = %d, want 1024", ring.Buffered())
	}
	first := make([][2]float64, 1)
	ring.ReadFrames(first)
	if first[0][0] != 76 {
		t.Errorf("oldest surviving frame = %v, want 76", first[0][0])
	}
}

func TestSoloistCaptureStreamerStreamsAndRespondsToControls(t *testing.T) {
	srv := newFakeSoloistWSServer(t)
	tracker := newSoloistTrackTracker()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, err := dialSoloistWS(ctx, srv.wsURL(), tracker.handleEvent)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	d := &soloistDaemon{ws: ws, tracker: tracker, done: make(chan struct{})}
	ctrl := &soloistController{}
	token := ctrl.activeStreamer.Add(1)
	ring := newPCMRing(2048)
	ring.SetActive(true)

	tracker.beginTrack("spotify:track:cap1", 60*time.Second)
	tracker.mu.Lock()
	tracker.awaitingStart = false
	tracker.started = true
	tracker.mu.Unlock()

	s := newSoloistCaptureStreamer(ctrl, d, ring, token, soloistCaptureSampleRate)
	defer s.Close()

	// Feed 4 stereo float32 frames in two smaller chunks while Stream requests 8
	// frames. Stream must assemble all chunks without returning a short read
	// (which gaplessStreamer would treat as track EOF).
	chunk := make([]byte, 4*8)
	for i := range 4 {
		binary.LittleEndian.PutUint32(chunk[i*8:i*8+4], math.Float32bits(0.25))
		binary.LittleEndian.PutUint32(chunk[i*8+4:i*8+8], math.Float32bits(-0.5))
	}
	ring.WriteFloat32LE(chunk)
	go func() {
		time.Sleep(10 * time.Millisecond)
		ring.WriteFloat32LE(chunk)
	}()

	dst := make([][2]float64, 8)
	n, ok := s.Stream(dst)
	if !ok || n != 8 || dst[0][0] != 0.25 || dst[0][1] != -0.5 || dst[7][0] != 0.25 {
		t.Fatalf("Stream() = (%d, %v, first=%v, last=%v), want (8, true, [0.25 -0.5])", n, ok, dst[0], dst[7])
	}

	// Seek dispatches WS seek and updates position.
	if err := s.Seek(soloistCaptureSampleRate * 15); err != nil {
		t.Fatalf("Seek() error = %v", err)
	}
	cmd := <-srv.cmdCh
	if cmd["command"] != "seek" || cmd["position_ms"] != float64(15000) {
		t.Fatalf("seek cmd = %+v, want seek 15000", cmd)
	}

	// PauseNotifier sends pause and play commands.
	s.SetPaused(true)
	cmd = <-srv.cmdCh
	if cmd["command"] != "pause" {
		t.Fatalf("pause cmd = %+v, want pause", cmd)
	}
	s.SetPaused(false)
	cmd = <-srv.cmdCh
	if cmd["command"] != "play" {
		t.Fatalf("resume cmd = %+v, want play", cmd)
	}

	// Interrupt ends Stream immediately.
	s.Interrupt()
	if n, ok := s.Stream(dst); ok || n != 0 {
		t.Fatalf("after Interrupt: Stream() = (%d, %v), want (0, false)", n, ok)
	}
}

func TestSoloistCaptureStreamerEndsAfterTrackFinish(t *testing.T) {
	srv := newFakeSoloistWSServer(t)
	tracker := newSoloistTrackTracker()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, err := dialSoloistWS(ctx, srv.wsURL(), tracker.handleEvent)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	d := &soloistDaemon{ws: ws, tracker: tracker, done: make(chan struct{})}
	ctrl := &soloistController{}
	token := ctrl.activeStreamer.Add(1)
	ring := newPCMRing(2048)
	ring.SetActive(true)

	tracker.beginTrack("spotify:track:fin1", 10*time.Second)
	tracker.mu.Lock()
	tracker.awaitingStart = false
	tracker.started = true
	tracker.maxPosMs = 9500
	tracker.finished = true
	tracker.mu.Unlock()

	s := newSoloistCaptureStreamer(ctrl, d, ring, token, soloistCaptureSampleRate)
	defer s.Close()

	// Backdate finishedAt past the tail grace window so EOF triggers immediately.
	s.finishedAt.Store(time.Now().Add(-time.Second).UnixNano())

	dst := make([][2]float64, 16)
	if n, ok := s.Stream(dst); ok || n != 0 {
		t.Fatalf("after track finish: Stream() = (%d, %v), want (0, false)", n, ok)
	}
	if err := s.Err(); err != nil {
		t.Fatalf("Err() = %v, want nil on clean track finish", err)
	}
}

func TestSoloistDirectPlayerControls(t *testing.T) {
	srv := newFakeSoloistWSServer(t)
	tracker := newSoloistTrackTracker()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, err := dialSoloistWS(ctx, srv.wsURL(), tracker.handleEvent)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	d := &soloistDaemon{ws: ws, tracker: tracker, done: make(chan struct{})}
	ctrl := &soloistController{daemon: d}
	dp := newSoloistDirectPlayer(ctrl)
	defer dp.closeWorker()

	dp.SetVolume(-25, -50) // 50%

	// Simulate Soloist confirming playback once Play sends the command.
	go func() {
		for cmd := range srv.cmdCh {
			if cmd["command"] == "play" && cmd["uri"] == "spotify:track:dir1" {
				_ = srv.sendJSON(map[string]any{
					"type":   "playback_state",
					"status": "playing",
					"item": map[string]any{
						"uri":         "spotify:track:dir1",
						"entity_type": "track",
						"decorations": map[string]any{
							"playback": map[string]any{"duration_ms": 200000},
						},
					},
					"position": map[string]any{
						"position_ms":  0,
						"timestamp_ms": time.Now().UnixMilli(),
						"speed":        1.0,
					},
				})
				return
			}
		}
	}()

	if err := dp.Play(ctx, "spotify:track:dir1", 200*time.Second, 30*time.Second); err != nil {
		t.Fatalf("Play() error = %v", err)
	}
	if !dp.Seekable() {
		t.Fatal("Seekable() = false, want true")
	}
	pos, dur := dp.PositionAndDuration()
	if dur != 200*time.Second || pos < 30*time.Second {
		t.Fatalf("PositionAndDuration() = (%v, %v), want >=30s / 200s", pos, dur)
	}

	if err := dp.Seek(10 * time.Second); err != nil {
		t.Fatalf("Seek() error = %v", err)
	}
	pos, _ = dp.PositionAndDuration()
	if pos < 39*time.Second {
		t.Fatalf("Position after Seek(+10s) = %v, want >=39s", pos)
	}

	dp.SetPaused(true)
	dp.SetPaused(false)
	dp.SetVolume(0, -50)

	// Mark track finished and verify Drained() reports true.
	tracker.mu.Lock()
	tracker.finished = true
	tracker.mu.Unlock()
	if !dp.Drained() {
		t.Fatal("Drained() = false after track finish")
	}

	dp.Stop()
	if dp.Seekable() || dp.Drained() {
		t.Fatalf("after Stop: Seekable=%v Drained=%v, want false/false", dp.Seekable(), dp.Drained())
	}
}

func TestDBToSoloistVolume(t *testing.T) {
	tests := []struct {
		db, minDB float64
		want      int
	}{
		{-50, -50, 0},
		{-60, -50, 0},
		{-25, -50, 50},
		{0, -50, 100},
		{6, -50, 100},
		{-30, -60, 50},
		{math.NaN(), -50, 100},
	}
	for _, tt := range tests {
		if got := dbToSoloistVolume(tt.db, tt.minDB); got != tt.want {
			t.Errorf("dbToSoloistVolume(%v, %v) = %d, want %d", tt.db, tt.minDB, got, tt.want)
		}
	}
}

func TestSpotifyProviderSoloistUsesWebAPIAuthOnly(t *testing.T) {
	origWebSilent := newWebAPISessionSilent
	origWebSignIn := signInWebAPI
	origLibrespotSilent := newSessionSilent
	t.Cleanup(func() {
		newWebAPISessionSilent = origWebSilent
		signInWebAPI = origWebSignIn
		newSessionSilent = origLibrespotSilent
	})

	librespotCalled := false
	webSilentCalled := false
	webSignInCalled := false

	newSessionSilent = func(context.Context, string) (*Session, error) {
		librespotCalled = true
		return nil, errors.New("should not call librespot in soloist mode")
	}
	newWebAPISessionSilent = func(context.Context, string) (*Session, error) {
		webSilentCalled = true
		return nil, playlist.ErrNeedsAuth
	}
	signInWebAPI = func(context.Context, string, *Session) (*Session, error) {
		webSignInCalled = true
		return &Session{webOnly: true, clientID: "client"}, nil
	}

	captureOff := false
	p := NewWithOptions(Options{
		ClientID: "client",
		Backend:  "soloist",
		Soloist:  SoloistOptions{Capture: &captureOff},
	})
	defer p.Close()

	if !p.UsesSoloist() {
		t.Fatal("UsesSoloist() = false, want true")
	}
	if p.UsesPCMCapture() {
		t.Fatal("UsesPCMCapture() = true when Capture=false")
	}
	if p.CanRelate(playlist.Track{Path: "spotify:track:abc"}) {
		t.Fatal("CanRelate() = true in Soloist mode, want false")
	}
	if p.ExternalPlayer() == nil {
		t.Fatal("ExternalPlayer() = nil in Soloist mode")
	}

	if err := p.ensureSession(); !errors.Is(err, playlist.ErrNeedsAuth) {
		t.Fatalf("ensureSession() = %v, want ErrNeedsAuth", err)
	}
	if err := p.Authenticate(); err != nil {
		t.Fatalf("Authenticate() = %v, want nil", err)
	}
	if librespotCalled {
		t.Fatal("librespot silent auth was called in Soloist mode")
	}
	if !webSilentCalled || !webSignInCalled {
		t.Fatalf("webSilent=%v webSignIn=%v, want both true", webSilentCalled, webSignInCalled)
	}
}
