package player

import (
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"
)

type blockingEndStreamer struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *blockingEndStreamer) Stream([][2]float64) (int, bool) {
	s.once.Do(func() { close(s.started) })
	<-s.release
	return 0, false
}

func (*blockingEndStreamer) Err() error { return nil }

func TestGaplessManualReplaceWinsOverExhaustedStream(t *testing.T) {
	old := &blockingEndStreamer{started: make(chan struct{}), release: make(chan struct{})}
	manual := &playbackTestDecoder{}
	g := &gaplessStreamer{}
	g.Replace(old)

	done := make(chan struct{})
	go func() {
		var samples [1][2]float64
		g.Stream(samples[:])
		close(done)
	}()
	<-old.started

	// A manual track switch must not be overwritten when the old Stream call
	// subsequently reports EOF.
	g.Replace(manual)
	close(old.release)
	<-done

	g.mu.Lock()
	current := g.current
	g.mu.Unlock()
	if current != manual {
		t.Fatal("manual replacement was overwritten by stale gapless transition")
	}
}

func TestPlayerIgnoresStaleGaplessCallback(t *testing.T) {
	oldDecoder := newPlaybackTestDecoder()
	manualDecoder := newPlaybackTestDecoder()
	preloadedDecoder := newPlaybackTestDecoder()
	old := &trackPipeline{decoder: oldDecoder, stream: oldDecoder}
	manual := &trackPipeline{decoder: manualDecoder, stream: manualDecoder}
	preloaded := &trackPipeline{decoder: preloadedDecoder, stream: preloadedDecoder, gaplessToken: 2}
	p := &Player{current: manual, nextPipeline: preloaded}

	// Token 1 belonged to the old preloaded track. It must not close or replace
	// the manually selected track after a later replacement has won.
	p.handleGaplessSwap(1)
	if p.current != manual {
		t.Fatal("stale callback replaced the manually selected pipeline")
	}
	select {
	case <-manualDecoder.closed:
		t.Fatal("stale callback closed the manually selected pipeline")
	default:
	}

	p.current = old
	p.handleGaplessSwap(2)
	if p.current != preloaded || p.nextPipeline != nil {
		t.Fatal("matching callback did not promote the preloaded pipeline")
	}
	select {
	case <-oldDecoder.closed:
	case <-time.After(time.Second):
		t.Fatal("matching callback did not close the old pipeline")
	}
}

// endedDecoder is a decoder that has no more samples.
type endedDecoder struct {
	playbackTestDecoder
	pos, n int
	err    error
}

func (*endedDecoder) Stream([][2]float64) (int, bool) { return 0, false }
func (d *endedDecoder) Position() int                 { return d.pos }
func (d *endedDecoder) Len() int                      { return d.n }
func (d *endedDecoder) Err() error                    { return d.err }

// A track that fails in the middle must not count as played to its end, so the
// preloaded track waits. An error at the end does not break the transition.
func TestGaplessKeepsATrackThatFailsEarly(t *testing.T) {
	const second = 1000 // samples
	failure := errors.New("unexpected EOF")
	tests := []struct {
		name     string
		decoder  *endedDecoder
		known    time.Duration // length from the metadata
		ytdl     bool          // a yt-dlp page
		wantSwap bool
	}{
		{name: "error in the middle", decoder: &endedDecoder{pos: 10 * second, n: 60 * second, err: failure}},
		{name: "error in the middle, length from metadata", decoder: &endedDecoder{pos: 10 * second, err: failure}, known: time.Minute},
		{name: "error with an unknown length", decoder: &endedDecoder{pos: 10 * second, err: failure}},
		{name: "yt-dlp error in the middle", decoder: &endedDecoder{pos: 10 * second, err: failure}, known: time.Minute, ytdl: true},
		{name: "yt-dlp error with an unknown length", decoder: &endedDecoder{pos: 10 * second, err: failure}, ytdl: true, wantSwap: true},
		{name: "error in the last seconds", decoder: &endedDecoder{pos: 58 * second, n: 60 * second, err: failure}, wantSwap: true},
		{name: "end without an error", decoder: &endedDecoder{pos: 60 * second, n: 60 * second}, wantSwap: true},
		{name: "end before the length from metadata", decoder: &endedDecoder{pos: 10 * second}, known: time.Minute, wantSwap: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTestOutput(t)
			tt.decoder.closed = make(chan struct{})
			p := &Player{sr: second, gapless: &gaplessStreamer{}, tapBufferFrames: 4096, suspended: true}
			p.gapless.onSwap, p.gapless.failed = p.handleGaplessSwap, p.currentFailed
			p.speed.Store(math.Float64bits(1.0))
			track := &trackPipeline{decoder: tt.decoder, stream: tt.decoder, format: beep.Format{SampleRate: second}, knownDuration: tt.known, ytdlSeek: tt.ytdl}
			next := levelTrack(0.5, -1)
			if err := p.playPipelineForGeneration(track, 0); err != nil {
				t.Fatal(err)
			}
			if err := p.preloadPipelineForGeneration(next, 0); err != nil {
				t.Fatal(err)
			}

			samples := make([][2]float64, 8)
			p.gapless.Stream(samples)

			if swapped := p.current == next && p.GaplessAdvanced() && samples[0][0] == 0.5; swapped != tt.wantSwap {
				t.Errorf("the next track plays: %v, want %v", swapped, tt.wantSwap)
			}
			if got := p.Drained(); got == tt.wantSwap {
				t.Errorf("Drained() = %v, want %v", got, !tt.wantSwap)
			}
		})
	}
}

var _ beep.Streamer = (*blockingEndStreamer)(nil)
