package player

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"
)

type fakeExternalPlayer struct {
	mu       sync.Mutex
	uri      string
	dur      time.Duration
	pos      time.Duration
	offset   time.Duration
	paused   bool
	stopped  int
	drained  bool
	seekable bool
	volDB    float64
	volMinDB float64
	seeked   []time.Duration
	err      error
	playHook func(ctx context.Context, uri string) error
}

func (f *fakeExternalPlayer) Play(ctx context.Context, uri string, knownDuration, offset time.Duration) error {
	if f.playHook != nil {
		if err := f.playHook(ctx, uri); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.uri = uri
	f.dur = knownDuration
	f.offset = offset
	f.pos = offset
	f.paused = false
	f.drained = false
	return nil
}

func (f *fakeExternalPlayer) Stop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped++
}

func (f *fakeExternalPlayer) SetPaused(paused bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paused = paused
}

func (f *fakeExternalPlayer) Seek(d time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seeked = append(f.seeked, d)
	f.pos += d
	return nil
}

func (f *fakeExternalPlayer) SetVolume(db, minDB float64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.volDB = db
	f.volMinDB = minDB
}

func (f *fakeExternalPlayer) PositionAndDuration() (time.Duration, time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pos, f.dur
}

func (f *fakeExternalPlayer) Drained() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.drained
}

func (f *fakeExternalPlayer) Seekable() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seekable
}

func (f *fakeExternalPlayer) Err() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}

type pauseNotifyDecoder struct {
	*playbackTestDecoder
	mu     sync.Mutex
	states []bool
}

func (d *pauseNotifyDecoder) SetPaused(paused bool) {
	d.mu.Lock()
	d.states = append(d.states, paused)
	d.mu.Unlock()
}

func TestExternalPlayerLifecycle(t *testing.T) {
	p := newTestPlayer()
	p.gapless = &gaplessStreamer{}
	p.suspended = true

	ext := &fakeExternalPlayer{seekable: true}
	p.RegisterExternalPlayer("spotify:", ext)
	p.SetVolume(-12)

	if err := p.PlayAt("spotify:track:abc", 3*time.Minute, 15*time.Second); err != nil {
		t.Fatalf("PlayAt() error = %v", err)
	}
	if !p.IsPlaying() || p.IsPaused() {
		t.Fatalf("playing=%v paused=%v, want true/false", p.IsPlaying(), p.IsPaused())
	}
	if ext.volDB != -12 || ext.volMinDB != -50 {
		t.Fatalf("volume = (%v, %v), want (-12, -50)", ext.volDB, ext.volMinDB)
	}
	pos, dur := p.PositionAndDuration()
	if pos != 15*time.Second || dur != 3*time.Minute {
		t.Fatalf("PositionAndDuration() = (%v, %v), want (15s, 3m)", pos, dur)
	}
	if !p.Seekable() {
		t.Fatal("Seekable() = false, want true")
	}

	// Pause and resume delegate to ExternalPlayer.
	p.TogglePause()
	if !p.IsPaused() || !ext.paused {
		t.Fatalf("after pause: player=%v ext=%v, want true/true", p.IsPaused(), ext.paused)
	}
	p.TogglePause()
	if p.IsPaused() || ext.paused {
		t.Fatalf("after resume: player=%v ext=%v, want false/false", p.IsPaused(), ext.paused)
	}

	// Seek and volume updates forward to ExternalPlayer.
	if err := p.Seek(10 * time.Second); err != nil {
		t.Fatalf("Seek() error = %v", err)
	}
	if pos := p.Position(); pos != 25*time.Second {
		t.Fatalf("Position() after Seek = %v, want 25s", pos)
	}
	p.SetVolume(-6)
	if ext.volDB != -6 {
		t.Fatalf("ext.volDB = %v, want -6", ext.volDB)
	}

	// Drain and stream errors delegate to ExternalPlayer.
	ext.mu.Lock()
	ext.drained = true
	ext.err = errors.New("disconnected")
	ext.mu.Unlock()
	if !p.Drained() {
		t.Fatal("Drained() = false, want true")
	}
	if err := p.StreamErr(); err == nil || err.Error() != "disconnected" {
		t.Fatalf("StreamErr() = %v, want disconnected", err)
	}

	// Preload is unsupported while an external player is active or targeted.
	if err := p.PreloadForGeneration("local.mp3", 0, 1); !errors.Is(err, ErrPreloadUnsupported) {
		t.Fatalf("PreloadForGeneration() = %v, want ErrPreloadUnsupported", err)
	}

	// External playback gives no PCM, so the visualizer readers return the
	// demo signal while it plays and nothing while it is paused.
	mono, stereo := make([]float64, 64), make([][2]float64, 64)
	if n := p.SamplesInto(mono); n != len(mono) {
		t.Fatalf("SamplesInto() = %d, want %d", n, len(mono))
	}
	if n := p.WaveformSamplesInto(mono); n != len(mono) {
		t.Fatalf("WaveformSamplesInto() = %d, want %d", n, len(mono))
	}
	if n := p.StereoSamplesInto(stereo); n != len(stereo) {
		t.Fatalf("StereoSamplesInto() = %d, want %d", n, len(stereo))
	}
	p.TogglePause()
	if a, b, c := p.SamplesInto(mono), p.WaveformSamplesInto(mono), p.StereoSamplesInto(stereo); a+b+c != 0 {
		t.Fatalf("paused sample reads = %d, %d, %d, want 0", a, b, c)
	}
	p.TogglePause()

	p.Stop()
	if p.IsPlaying() || p.IsPaused() {
		t.Fatalf("after Stop: playing=%v paused=%v, want false/false", p.IsPlaying(), p.IsPaused())
	}
	if ext.stopped != 1 {
		t.Fatalf("ext.stopped = %d, want 1", ext.stopped)
	}
}

// The first start of an external player can take seconds. The player is not
// active in that time, so a volume or mute change must reach it after the start.
func TestExternalPlayerGetsAVolumeChangeDuringItsStart(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(p *Player)
		want   float64
	}{
		{"volume", func(p *Player) { p.SetVolume(-30) }, -30},
		{"mute", func(p *Player) { p.SetMuted(true) }, -50},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := newTestPlayer()
			p.gapless = &gaplessStreamer{}
			p.suspended = true
			ext := &fakeExternalPlayer{playHook: func(context.Context, string) error {
				tt.change(p)
				return nil
			}}
			p.RegisterExternalPlayer("spotify:", ext)

			if err := p.PlayAt("spotify:track:abc", 3*time.Minute, 0); err != nil {
				t.Fatalf("PlayAt() error = %v", err)
			}
			if ext.volDB != tt.want {
				t.Errorf("volume = %v, want %v", ext.volDB, tt.want)
			}
		})
	}
}

func TestExternalPlayerCancelledByNewGeneration(t *testing.T) {
	p := newTestPlayer()
	p.gapless = &gaplessStreamer{}
	p.suspended = true

	started := make(chan struct{})
	cancelled := make(chan struct{})
	ext := &fakeExternalPlayer{
		playHook: func(ctx context.Context, _ string) error {
			close(started)
			<-ctx.Done()
			close(cancelled)
			return ctx.Err()
		},
	}
	p.RegisterExternalPlayer("spotify:", ext)
	p.SetPlaybackGeneration(1)

	errCh := make(chan error, 1)
	go func() {
		errCh <- p.PlayAtForGeneration("spotify:track:slow", 0, 0, 1)
	}()

	<-started
	p.SetPlaybackGeneration(2)

	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("SetPlaybackGeneration did not cancel in-flight ExternalPlayer.Play")
	}
	if err := <-errCh; err != nil {
		t.Fatalf("stale PlayAtForGeneration() = %v, want nil", err)
	}
	if p.IsPlaying() {
		t.Fatal("stale PlayAtForGeneration left player playing")
	}
}

// A start can succeed after a newer start cancelled it. The player then stops
// it, and that stop must not reach the track of the newer start.
func TestExternalPlayerStopsLateStartBeforeNewerOne(t *testing.T) {
	p := newTestPlayer()
	p.gapless = &gaplessStreamer{}
	p.suspended = true

	ext := &fakeExternalPlayer{}
	started := make(chan struct{})
	newer := make(chan struct{})
	var stopsAtNewer int
	ext.playHook = func(ctx context.Context, uri string) error {
		if uri == "spotify:track:new" {
			ext.mu.Lock()
			stopsAtNewer = ext.stopped
			ext.mu.Unlock()
			close(newer)
			return nil
		}
		close(started)
		<-ctx.Done()
		select {
		case <-newer:
		case <-time.After(50 * time.Millisecond):
		}
		return nil
	}
	p.RegisterExternalPlayer("spotify:", ext)

	p.SetPlaybackGeneration(1)
	errCh := make(chan error, 2)
	go func() { errCh <- p.PlayAtForGeneration("spotify:track:old", 0, 0, 1) }()
	<-started
	p.SetPlaybackGeneration(2)
	go func() { errCh <- p.PlayAtForGeneration("spotify:track:new", 0, 0, 2) }()
	for range 2 {
		if err := <-errCh; err != nil {
			t.Fatalf("PlayAtForGeneration() = %v, want nil", err)
		}
	}
	if stopsAtNewer != 1 || ext.stopped != 1 {
		t.Fatalf("stops before the newer start = %d, in total = %d, want 1 and 1", stopsAtNewer, ext.stopped)
	}
	if !p.IsPlaying() {
		t.Fatal("the newer start does not play")
	}
}

func TestNoPreloadSchemeSkipsPreload(t *testing.T) {
	p := newTestPlayer()
	p.RegisterNoPreloadScheme("spotify:")
	if err := p.PreloadForGeneration("spotify:track:next", 0, 1); !errors.Is(err, ErrPreloadUnsupported) {
		t.Fatalf("PreloadForGeneration(spotify:) = %v, want ErrPreloadUnsupported", err)
	}
}

func TestTogglePauseNotifiesPauseNotifier(t *testing.T) {
	p := newTestPlayer()
	p.gapless = &gaplessStreamer{}
	p.suspended = true

	dec := &pauseNotifyDecoder{playbackTestDecoder: newPlaybackTestDecoder()}
	p.ctrl = &beep.Ctrl{Streamer: dec}
	p.current = &trackPipeline{decoder: dec, stream: dec}
	p.playing.Store(true)

	p.TogglePause()
	p.TogglePause()

	dec.mu.Lock()
	got := append([]bool(nil), dec.states...)
	dec.mu.Unlock()
	if len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("PauseNotifier calls = %v, want [true false]", got)
	}
}
