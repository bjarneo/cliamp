package spotify

import (
	"context"
	"errors"
	"testing"
	"time"
)

// newFakeSoloist returns a daemon that is connected to a fake Soloist.
func newFakeSoloist(t *testing.T) (*fakeSoloistWSServer, *soloistDaemon) {
	t.Helper()
	srv := newFakeSoloistWSServer(t)
	d := &soloistDaemon{tracker: newSoloistTrackTracker(), done: make(chan struct{})}
	if err := d.connect(t.Context(), srv.wsURL()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.ws.Close)
	waitCondition(t, d.tracker, func() bool { return d.tracker.loggedIn })
	return srv, d
}

// waitCommand returns the next command with this name and skips the others.
func (f *fakeSoloistWSServer) waitCommand(t *testing.T, name string) map[string]any {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case cmd := <-f.cmdCh:
			if cmd["command"] == name {
				return cmd
			}
		case <-deadline:
			t.Fatalf("Soloist got no %s command", name)
		}
	}
}

// noCommand fails when Soloist gets a command. A start that takes longer than a
// second asks for the state, and that does not change the playback.
func (f *fakeSoloistWSServer) noCommand(t *testing.T) {
	t.Helper()
	deadline := time.After(100 * time.Millisecond)
	for {
		select {
		case cmd := <-f.cmdCh:
			if cmd["command"] != "get_state" {
				t.Fatalf("Soloist got %v, want no command", cmd)
			}
		case <-deadline:
			return
		}
	}
}

func (f *fakeSoloistWSServer) playing(t *testing.T, uri string) {
	t.Helper()
	if err := f.sendJSON(map[string]any{
		"type": "playback_state", "status": "playing",
		"item":     map[string]any{"uri": uri, "entity_type": "track"},
		"position": map[string]any{"position_ms": 0, "timestamp_ms": time.Now().UnixMilli(), "speed": 1.0},
	}); err != nil {
		t.Fatal(err)
	}
}

// A start that ends early leaves the play command with Soloist, so Soloist
// needs a pause, or the track plays while cliamp shows that it is stopped.
func TestSoloistAbandonedStartPauses(t *testing.T) {
	tests := []struct {
		name string
		end  func(srv *fakeSoloistWSServer, cancel func())
	}{
		{"stop", func(_ *fakeSoloistWSServer, cancel func()) { cancel() }},
		{"Soloist error", func(srv *fakeSoloistWSServer, _ func()) {
			_ = srv.sendJSON(map[string]any{"type": "error", "message": "no such track"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, d := newFakeSoloist(t)
			dp := newSoloistDirectPlayer(&soloistController{daemon: d})
			defer dp.closeWorker()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			errCh := make(chan error, 1)
			go func() { errCh <- dp.Play(ctx, "spotify:track:a", 0, 0) }()
			srv.waitCommand(t, "play")
			tt.end(srv, cancel)
			srv.waitCommand(t, "pause")
			if err := <-errCh; err == nil {
				t.Error("Play() = nil, want an error")
			}

			// Soloist can finish the load after the pause and start the track.
			srv.playing(t, "spotify:track:a")
			srv.waitCommand(t, "pause")
		})
	}
}

// Without an abandoned start, a track that another Spotify app plays on the
// device is not the business of cliamp.
func TestSoloistLeavesOtherPlaybackAlone(t *testing.T) {
	srv, _ := newFakeSoloist(t)
	srv.playing(t, "spotify:track:phone")
	srv.noCommand(t)
}

// The end of an old start can come after the next start. It must not pause or
// forget the new track.
func TestSoloistOldStartKeepsNewerTrack(t *testing.T) {
	srv, d := newFakeSoloist(t)
	play := func(ctx context.Context, uri string) chan error {
		errCh := make(chan error, 1)
		go func() { errCh <- d.playTrack(ctx, uri, 0, 0, nil) }()
		if cmd := srv.waitCommand(t, "play"); cmd["uri"] != uri {
			t.Fatalf("play command = %v, want %s", cmd, uri)
		}
		return errCh
	}
	oldCtx, endOld := context.WithCancel(t.Context())
	oldErr := play(oldCtx, "spotify:track:old")
	newErr := play(t.Context(), "spotify:track:new")
	endOld()
	if err := <-oldErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("old playTrack() = %v, want context canceled", err)
	}
	srv.playing(t, "spotify:track:new")
	if err := <-newErr; err != nil {
		t.Fatalf("new playTrack() = %v, want nil", err)
	}
	srv.noCommand(t)
}

// A write whose context ends closes the connection, and Soloist then gets no
// pause. So a cancelled request must not reach the connection.
func TestSoloistCancelledCommandKeepsConnection(t *testing.T) {
	srv, d := newFakeSoloist(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for range 100 {
		if err := d.ws.Play(ctx, "spotify:track:a"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Play() with a cancelled context = %v, want context canceled", err)
		}
	}
	if err := d.ws.Pause(t.Context()); err != nil {
		t.Fatalf("Pause() after the cancelled commands = %v, want nil", err)
	}
	srv.waitCommand(t, "pause")
}

// The player still controls the old streamer while the next track loads. All
// streamers share one Soloist, so a command of the old one hits the new track.
func TestSoloistOldStreamerLeavesLoadingTrackAlone(t *testing.T) {
	srv, d := newFakeSoloist(t)
	ctrl := &soloistController{}
	ring := newPCMRing(1024)
	ring.SetActive(true)
	old := newSoloistCaptureStreamer(ctrl, d, ring, ctrl.activeStreamer.Add(1), soloistCaptureSampleRate)
	defer old.Close()

	ctrl.activeStreamer.Add(1)
	d.tracker.beginTrack("spotify:track:next", time.Minute)

	old.SetPaused(true)
	if err := old.Seek(30 * soloistCaptureSampleRate); err != nil {
		t.Fatalf("Seek() = %v, want nil", err)
	}
	srv.noCommand(t)
	if pos, _ := d.tracker.positionAndDuration(); pos != 0 {
		t.Errorf("position of the loading track = %v, want 0", pos)
	}
	srv.playing(t, "spotify:track:next")
	waitCondition(t, d.tracker, func() bool { return d.tracker.started && !d.tracker.userPaused })
}

// The next track can take over Soloist while the old streamer sends a command.
// Soloist must not get that command after the play command of the next track.
func TestSoloistOldStreamerWaitsForTakeover(t *testing.T) {
	for _, tt := range []struct {
		name string
		act  func(*soloistCaptureStreamer)
	}{
		{"pause", func(s *soloistCaptureStreamer) { s.SetPaused(true) }},
		{"close", func(s *soloistCaptureStreamer) { _ = s.Close() }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv, d := newFakeSoloist(t)
			ctrl := &soloistController{}
			old := newSoloistCaptureStreamer(ctrl, d, newPCMRing(1024), ctrl.activeStreamer.Add(1), soloistCaptureSampleRate)
			defer old.Close()

			d.playMu.Lock() // the start of the next track sends its play command
			done := make(chan struct{})
			go func() {
				defer close(done)
				tt.act(old)
			}()
			time.Sleep(20 * time.Millisecond)
			ctrl.activeStreamer.Add(1)
			d.playMu.Unlock()
			<-done
			srv.noCommand(t)
		})
	}
}

// Soloist can end during a track, for example after a crash. The queue must then
// go on in both modes, and the track must not count as played to its end.
func TestSoloistTrackEndsWithSoloist(t *testing.T) {
	_, d := newFakeSoloist(t)
	ctrl := &soloistController{}
	direct := newSoloistDirectPlayer(ctrl)
	defer direct.closeWorker()
	direct.daemon, direct.active = d, true
	capture := newSoloistCaptureStreamer(ctrl, d, newPCMRing(1024), ctrl.activeStreamer.Add(1), soloistCaptureSampleRate)
	defer capture.Close()
	d.tracker.beginTrack("spotify:track:1", 3*time.Minute)
	if direct.Drained() || direct.Err() != nil || capture.Err() != nil {
		t.Fatal("the track ended while Soloist runs")
	}

	close(d.done)
	if !direct.Drained() || direct.Err() == nil {
		t.Errorf("direct mode: Drained() = %v, Err() = %v after the end of Soloist", direct.Drained(), direct.Err())
	}
	if _, ok := capture.Stream(make([][2]float64, 8)); ok || capture.Err() == nil {
		t.Errorf("capture mode: ok = %v, Err() = %v after the end of Soloist", ok, capture.Err())
	}

	d.tracker.clearTrack()
	if err := direct.Err(); err != nil {
		t.Errorf("Err() = %v without a track", err)
	}
}

// The clock runs between 2 events of Soloist. A failure keeps the time that it
// shows, because the queue decides with it what to do. When Soloist ends, its
// connection closes first.
func TestSoloistFailureKeepsThePosition(t *testing.T) {
	for _, tt := range []struct {
		name string
		end  func(*soloistTrackTracker)
	}{
		{"Soloist fails", func(tr *soloistTrackTracker) { tr.fail(errors.New("exit status 1")) }},
		{"the connection closes", func(tr *soloistTrackTracker) {
			tr.handleEvent(soloistEvent{Type: "ws_closed", Message: "EOF"})
			tr.fail(errors.New("exit status 1"))
		}},
		{"the sign-in ends", func(tr *soloistTrackTracker) { tr.handleEvent(soloistEvent{Type: "auth_state"}) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tr := newSoloistTrackTracker()
			tr.beginTrack("spotify:track:1", 3*time.Minute)
			tr.posSpeed, tr.posAnchorAt = 1, time.Now().Add(-time.Minute)
			tt.end(tr)
			if pos, _ := tr.positionAndDuration(); tr.err() == nil || pos < time.Minute || pos > 2*time.Minute {
				t.Fatalf("position = %v and error = %v after a failure at 1 minute", pos, tr.err())
			}
		})
	}
}

// A worker sends the pause, the resume and the seek of the direct player. Such a
// command must not reach Soloist after a stop or while the next track loads.
func TestSoloistDirectPlayerDropsLateCommands(t *testing.T) {
	for _, tt := range []struct {
		name   string
		follow func(*soloistTrackTracker)
	}{
		{"stop", (*soloistTrackTracker).clearTrack},
		{"next track", func(tr *soloistTrackTracker) { tr.beginTrack("spotify:track:next", 0) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv, d := newFakeSoloist(t)
			dp := newSoloistDirectPlayer(&soloistController{})
			defer dp.closeWorker()
			dp.daemon, dp.active = d, true
			d.tracker.beginTrack("spotify:track:old", 0)
			srv.playing(t, "spotify:track:old")
			waitCondition(t, d.tracker, func() bool { return d.tracker.started })
			dp.SetPaused(true)
			srv.waitCommand(t, "pause")

			d.playMu.Lock() // the stop or the next track comes before the worker
			dp.SetPaused(false)
			tt.follow(d.tracker)
			d.playMu.Unlock()
			srv.noCommand(t)
		})
	}
}

// The worker can send a resume at the moment of a stop. The pause of the stop
// must come last, or the track plays while cliamp shows that it is stopped.
func TestSoloistDirectStopWaitsForCommand(t *testing.T) {
	srv, d := newFakeSoloist(t)
	dp := newSoloistDirectPlayer(&soloistController{})
	defer dp.closeWorker()
	dp.daemon, dp.active = d, true

	d.playMu.Lock() // the worker sends the resume
	done := make(chan struct{})
	go func() {
		defer close(done)
		dp.Stop()
	}()
	srv.noCommand(t)
	d.playMu.Unlock()
	<-done
	srv.waitCommand(t, "pause")
}

// The capture delivers silence after the track. A ring that holds a backlog,
// for example after a stall of cliamp, then never runs empty.
func TestSoloistCaptureStreamerEndsWithBacklog(t *testing.T) {
	_, d := newFakeSoloist(t)
	ctrl := &soloistController{}
	ring := newPCMRing(soloistCaptureSampleRate)
	ring.SetActive(true)
	s := newSoloistCaptureStreamer(ctrl, d, ring, ctrl.activeStreamer.Add(1), soloistCaptureSampleRate)
	defer s.Close()

	const backlog = 5000
	ring.WriteFloat32LE(make([]byte, backlog*8))
	d.tracker.beginTrack("spotify:track:a", time.Minute)
	d.tracker.mu.Lock()
	d.tracker.started, d.tracker.awaitingStart = true, false
	d.tracker.mu.Unlock()

	buf := make([][2]float64, 512)
	read := func() (int, bool) {
		n, ok := s.Stream(buf)
		ring.WriteFloat32LE(make([]byte, n*8)) // the capture goes on in real time
		return n, ok
	}
	for range 20 {
		if n, ok := read(); !ok || n != len(buf) {
			t.Fatalf("Stream() during the track = (%d, %v), want (%d, true)", n, ok, len(buf))
		}
	}

	d.tracker.mu.Lock()
	d.tracker.finished = true
	d.tracker.mu.Unlock()
	want := backlog + s.Format().SampleRate.N(soloistCaptureTailGrace)
	got := 0
	for got <= 2*want {
		n, ok := read()
		got += n
		if !ok {
			break
		}
	}
	if got != want {
		t.Fatalf("frames after the end of the track = %d, want %d", got, want)
	}
}
