package player

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"
)

type gatedLiveStreamer struct {
	mu      sync.Mutex
	samples [][2]float64
	pos     int
	gate    <-chan struct{}
	err     error
}

type closeUnblocksStreamer struct {
	started   chan struct{}
	release   chan struct{}
	startOnce sync.Once
	closeOnce sync.Once
}

func newCloseUnblocksStreamer() *closeUnblocksStreamer {
	return &closeUnblocksStreamer{started: make(chan struct{}), release: make(chan struct{})}
}

func (s *closeUnblocksStreamer) Stream([][2]float64) (int, bool) {
	s.startOnce.Do(func() { close(s.started) })
	<-s.release
	return 0, false
}

func (*closeUnblocksStreamer) Err() error     { return nil }
func (*closeUnblocksStreamer) Len() int       { return 0 }
func (*closeUnblocksStreamer) Position() int  { return 0 }
func (*closeUnblocksStreamer) Seek(int) error { return nil }
func (s *closeUnblocksStreamer) Close() error {
	s.closeOnce.Do(func() { close(s.release) })
	return nil
}

func (s *gatedLiveStreamer) Stream(samples [][2]float64) (int, bool) {
	if s.gate != nil {
		<-s.gate
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pos >= len(s.samples) {
		return 0, false
	}
	n := copy(samples, s.samples[s.pos:])
	s.pos += n
	return n, true
}

func (s *gatedLiveStreamer) Err() error { return s.err }

func waitForLiveSamples(t *testing.T, p *livePrefetchStreamer, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		p.mu.Lock()
		available := p.play.queued()
		p.mu.Unlock()
		if available >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("prefetch available samples = %d, want at least %d", available, want)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestLivePrefetchNeverBlocksOnSource(t *testing.T) {
	gate := make(chan struct{})
	src := &gatedLiveStreamer{samples: make([][2]float64, 1), gate: gate}
	p := newLivePrefetchStreamer(src, 1000, 0)

	done := make(chan struct{})
	go func() {
		defer close(done)
		out := make([][2]float64, 128)
		n, ok := p.Stream(out)
		if !ok || n != len(out) {
			t.Errorf("Stream() = (%d, %v), want (%d, true)", n, ok, len(out))
		}
	}()

	select {
	case <-done:
	case <-time.After(250 * time.Millisecond):
		t.Fatal("Stream blocked on a stalled source")
	}
	p.Close()
	close(gate)
	select {
	case <-p.fillDone:
	case <-time.After(time.Second):
		t.Fatal("fill goroutine did not stop after source was released")
	}
}

func TestLivePrefetchBuffersBeforeResuming(t *testing.T) {
	gate := make(chan struct{}, 1)
	samples := make([][2]float64, 600)
	for i := range samples {
		samples[i] = [2]float64{1, 1}
	}
	src := &gatedLiveStreamer{samples: samples, gate: gate}
	p := newLivePrefetchStreamer(src, 1000, 0)
	defer func() {
		p.Close()
		close(gate)
	}()

	initial := make([][2]float64, 100)
	if n, ok := p.Stream(initial); !ok || n != len(initial) {
		t.Fatalf("initial Stream() = (%d, %v), want (%d, true)", n, ok, len(initial))
	}
	for i, sample := range initial {
		if sample != ([2]float64{}) {
			t.Fatalf("initial sample %d = %v, want silence while buffering", i, sample)
		}
	}

	gate <- struct{}{}
	waitForLiveSamples(t, p, 500)
	out := make([][2]float64, 100)
	if n, ok := p.Stream(out); !ok || n != len(out) {
		t.Fatalf("buffered Stream() = (%d, %v), want (%d, true)", n, ok, len(out))
	}
	if out[0] != ([2]float64{}) {
		t.Fatalf("first resumed sample = %v, want fade from silence", out[0])
	}
	if out[len(out)-1] == ([2]float64{}) {
		t.Fatal("buffered audio remained silent after refill threshold")
	}
}

func waitForLiveDone(t *testing.T, p *livePrefetchStreamer) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		p.mu.Lock()
		done := p.play.done
		p.mu.Unlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("source did not complete")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestLivePrefetchReportsSourceErrorAfterDrain(t *testing.T) {
	wantErr := errors.New("stream failed")
	src := &gatedLiveStreamer{samples: [][2]float64{{1, 1}}, err: wantErr}
	p := newLivePrefetchStreamer(src, 1000, 0)
	defer p.Close()
	waitForLiveDone(t, p)

	if _, ok := p.Stream(make([][2]float64, 4)); !ok {
		t.Fatal("Stream reported completion before draining buffered samples")
	}
	if err := p.Err(); err != nil {
		t.Fatalf("Err() = %v while Stream still succeeds, want nil", err)
	}
	if _, ok := p.Stream(make([][2]float64, 4)); ok {
		t.Fatal("Stream still succeeds after buffered samples drained")
	}
	if err := p.Err(); !errors.Is(err, wantErr) {
		t.Fatalf("Err() = %v, want %v", err, wantErr)
	}
}

// A source that ends cleanly hands the rest of the last read to the gapless
// next track, so the track boundary has no gap and no fade. A failed source
// still fades out into silence before the next read moves on.
func TestLivePrefetchEndOfSource(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantNext int // samples of the read that the next track fills
	}{
		{name: "clean end", wantNext: 6},
		{name: "failed source", err: errors.New("stream failed")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			samples := make([][2]float64, 10)
			for i := range samples {
				samples[i] = [2]float64{1, 1}
			}
			p := newLivePrefetchStreamer(&gatedLiveStreamer{samples: samples, err: tt.err}, 1000, 0)
			defer p.Close()
			waitForLiveDone(t, p)

			next := [2]float64{0.5, 0.5}
			g := &gaplessStreamer{}
			g.Replace(p)
			g.SetNext(beep.StreamerFunc(func(s [][2]float64) (int, bool) {
				for i := range s {
					s[i] = next
				}
				return len(s), true
			}))
			out := make([][2]float64, 16)
			g.Stream(out)

			gotNext := 0
			for _, sample := range out[len(samples):] {
				if sample == next {
					gotNext++
				}
			}
			if gotNext != tt.wantNext {
				t.Fatalf("next track filled %d samples of the read, want %d: %v", gotNext, tt.wantNext, out)
			}
			last := out[len(samples)-1]
			if faded := last != samples[0]; faded != (tt.err != nil) {
				t.Fatalf("last sample of the source = %v, faded = %v, want faded = %v", last, faded, tt.err != nil)
			}
		})
	}
}

func TestLivePrefetchPositionTracksConsumedAudio(t *testing.T) {
	src := &gatedLiveStreamer{samples: make([][2]float64, 600)}
	p := newLivePrefetchStreamer(src, 1000, 0)
	defer p.Close()
	waitForLiveSamples(t, p, 500)

	if _, ok := p.Stream(make([][2]float64, 100)); !ok {
		t.Fatal("Stream returned false with buffered audio")
	}
	if got := p.Position(); got != 100*time.Millisecond {
		t.Fatalf("Position() = %v, want 100ms", got)
	}
}

func TestLivePrefetchCloseStopsBufferedWriter(t *testing.T) {
	src := &gatedLiveStreamer{samples: make([][2]float64, 5000)}
	p := newLivePrefetchStreamer(src, 1000, 0)
	waitForLiveSamples(t, p, len(p.play.buf))
	p.Close()

	select {
	case <-p.fillDone:
	case <-time.After(time.Second):
		t.Fatal("fill goroutine did not stop after Close")
	}
}

func TestTrackPipelineCloseUnblocksPrefetchDecoder(t *testing.T) {
	decoder := newCloseUnblocksStreamer()
	prefetch := newLivePrefetchStreamer(decoder, 1000, 0)
	tp := &trackPipeline{decoder: decoder, stream: prefetch, livePrefetch: prefetch}
	<-decoder.started

	done := make(chan struct{})
	go func() {
		tp.close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("trackPipeline.close did not unblock and join the prefetch decoder")
	}
}

func TestLivePrefetchEmptySliceAndWraparoundCopy(t *testing.T) {
	// Empty destination must return 0 and true even before any data arrives.
	gate := make(chan struct{})
	p := newLivePrefetchStreamer(&gatedLiveStreamer{samples: [][2]float64{{1, 1}}, gate: gate}, 1000, 0)
	if n, ok := p.Stream(nil); n != 0 || !ok {
		t.Fatalf("Stream(nil) = (%d, %v), want (0, true)", n, ok)
	}
	if n, ok := p.Stream([][2]float64{}); n != 0 || !ok {
		t.Fatalf("Stream(empty) = (%d, %v), want (0, true)", n, ok)
	}
	p.Close()
	close(gate)
	<-p.fillDone

	// Exercise multi-wraparound ring reads, writes, and waking a blocked writer.
	const total = 12000
	srcSamples := make([][2]float64, total)
	for i := range srcSamples {
		v := float64(i + 1)
		srcSamples[i] = [2]float64{v, -v}
	}
	p2 := newLivePrefetchStreamer(&gatedLiveStreamer{samples: srcSamples}, 1000, 0)
	defer p2.Close()
	// Wait until the ring buffer fills so the writer parks on p.cond.Wait.
	waitForLiveSamples(t, p2, len(p2.play.buf))

	got := make([][2]float64, 0, total)
	buf := make([][2]float64, 333)
	for len(got) < total {
		wantAvail := min(len(buf), total-len(got))
		waitForLiveSamples(t, p2, wantAvail)
		n, ok := p2.Stream(buf[:wantAvail])
		if n > 0 {
			got = append(got, buf[:n]...)
		}
		if !ok {
			break
		}
	}
	if len(got) != total {
		t.Fatalf("streamed %d samples across wraparound, want %d", len(got), total)
	}
	for i := range total {
		if got[i] != srcSamples[i] {
			t.Fatalf("sample[%d] = %v, want %v", i, got[i], srcSamples[i])
		}
	}

	// Verify Position does not overflow for multi-day sample counts.
	p2.mu.Lock()
	p2.sampleRate = 192000
	p2.play.consumed = 100 * 3600 * 192000
	p2.mu.Unlock()
	if pos := p2.Position(); pos != 100*time.Hour {
		t.Fatalf("Position() = %v, want 100h", pos)
	}
}

// rampFile is a source that can seek. Its sample i has the value i+1. While it
// hangs, each call waits, as for a file on a network share whose server is
// gone.
type rampFile struct {
	length  int
	seekOff int   // a seek lands this many samples after its target
	seekErr error // error of each seek
	endErr  error // error at the end

	mu     sync.Mutex
	pos    int
	answer chan struct{} // closes when the source answers again
	waits  chan struct{} // gets a value when a call waits
	closed chan struct{}
}

func newRampFile(length int) *rampFile {
	answer := make(chan struct{})
	close(answer)
	return &rampFile{length: length, answer: answer, waits: make(chan struct{}, 100), closed: make(chan struct{})}
}

// hang makes each call wait until release.
func (f *rampFile) hang() (release func()) {
	answer := make(chan struct{})
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answer = answer
	return func() { close(answer) }
}

func (f *rampFile) lock() {
	f.mu.Lock()
	answer := f.answer
	f.mu.Unlock()
	select {
	case <-answer:
	default:
		f.waits <- struct{}{}
		<-answer
	}
	f.mu.Lock()
}

func (f *rampFile) Stream(samples [][2]float64) (int, bool) {
	f.lock()
	defer f.mu.Unlock()
	n := min(len(samples), f.length-f.pos)
	for i := range n {
		f.pos++
		samples[i] = [2]float64{float64(f.pos), float64(f.pos)}
	}
	return n, n > 0
}

func (f *rampFile) Seek(p int) error {
	f.lock()
	defer f.mu.Unlock()
	if f.seekErr != nil {
		return f.seekErr
	}
	f.pos = min(p+f.seekOff, f.length)
	return nil
}

func (f *rampFile) Position() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pos
}

func (f *rampFile) Len() int   { return f.length }
func (f *rampFile) Err() error { return f.endErr }
func (f *rampFile) Close() error {
	f.lock()
	defer f.mu.Unlock()
	close(f.closed)
	return nil
}

// playRampFile returns a Player that plays file at 1000 samples in a second.
func playRampFile(t *testing.T, file *rampFile) *Player {
	t.Helper()
	p := newTestPlayer()
	p.sr = 1000
	p.gapless = &gaplessStreamer{onSwap: p.handleGaplessSwap}
	p.speeder = newAtempoStreamer(p.gapless, &p.speed, int(p.sr))
	p.suspended = true // no real speaker
	p.current = rampPipeline(p, file)
	p.gapless.Replace(p.current.stream)
	return p
}

func rampPipeline(p *Player, file *rampFile) *trackPipeline {
	tp := &trackPipeline{
		decoder:  file,
		stream:   file,
		format:   beep.Format{SampleRate: 1000, NumChannels: 2, Precision: 2},
		seekable: true,
	}
	p.prefetchFile(tp)
	return tp
}

// within runs f and fails when it does not return in the time limit.
func within(t *testing.T, limit time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatalf("%s did not return within %v", what, limit)
	}
}

// speakerRead reads n samples as the audio callback does.
func speakerRead(t *testing.T, p *Player, n int) []float64 {
	t.Helper()
	buf := make([][2]float64, n)
	within(t, time.Second, "the audio callback", func() {
		speaker.Lock()
		defer speaker.Unlock()
		p.gapless.Stream(buf)
	})
	out := make([]float64, n)
	for i, sample := range buf {
		out[i] = sample[0]
	}
	return out
}

// checkRamp checks that samples follow the sample at position from.
func checkRamp(t *testing.T, samples []float64, from int) {
	t.Helper()
	for i, got := range samples {
		if want := float64(from + i + 1); got != want {
			t.Fatalf("sample %d after position %d = %v, want %v", i, from, got, want)
		}
	}
}

func setPrefetchWait(t *testing.T, wait time.Duration) {
	old := prefetchWait
	prefetchWait = wait
	t.Cleanup(func() { prefetchWait = old })
}

// A file on a network share can stop to answer. The audio callback, the clock,
// a seek and a stop must not wait for it. When the share answers again, the
// track goes on at the target of the last seek.
func TestHungFileKeepsThePlayerResponsive(t *testing.T) {
	setPrefetchWait(t, 50*time.Millisecond)
	file := newRampFile(100_000)
	p := playRampFile(t, file)
	checkRamp(t, speakerRead(t, p, 1000), 0)

	release := file.hang()
	// A decode already in flight can finish after hang. Wait until the
	// decoder actually stalls, then empty the ring. Silent read attempts do
	// not count as drained audio.
	timeout := time.After(5 * time.Second)
draining:
	for {
		select {
		case <-file.waits:
			break draining
		case <-timeout:
			t.Fatal("the file decoder did not reach the stall")
		default:
			speakerRead(t, p, 100)
			runtime.Gosched()
		}
	}
	speakerRead(t, p, len(p.current.livePrefetch.play.buf))
	if got := speakerRead(t, p, 100); slices.Max(got) != 0 {
		t.Fatalf("a hung file gave the samples %v, want silence", got)
	}
	position := p.Position()
	for i := range 3 {
		position += 10 * time.Second
		start := time.Now()
		within(t, time.Second, "Seek", func() {
			if err := p.Seek(10 * time.Second); err != nil {
				t.Errorf("Seek() error = %v", err)
			}
		})
		// Only the first seek waits, because the file did not answer it.
		if took := time.Since(start); i > 0 && took > prefetchWait {
			t.Errorf("seek %d took %v", i+1, took)
		}
		if got := p.Position(); got != position {
			t.Fatalf("Position() after seek %d = %v, want %v", i+1, got, position)
		}
	}

	release()
	<-p.current.livePrefetch.play.ready
	target := int(position / time.Millisecond)
	checkRamp(t, speakerRead(t, p, 500)[livePrefetchFadeSamples:], target+livePrefetchFadeSamples)

	// A stop closes the next track too. Both files hang, and it waits once.
	nextFile := newRampFile(100_000)
	if err := p.preloadPipelineForGeneration(rampPipeline(p, nextFile), 0); err != nil {
		t.Fatal(err)
	}
	release, releaseNext := file.hang(), nextFile.hang()
	for range 100 {
		speakerRead(t, p, 100)
	}
	within(t, 3*prefetchCloseWait/2, "Stop", p.Stop)
	release()
	releaseNext()
	for _, f := range []*rampFile{file, nextFile} {
		select {
		case <-f.closed:
		case <-time.After(2 * time.Second):
			t.Fatal("the file stays open after the stop")
		}
	}
}

// pacedRampFile decodes at 50 times the playback rate.
type pacedRampFile struct {
	*rampFile
	rate beep.SampleRate
}

func (f pacedRampFile) Stream(samples [][2]float64) (int, bool) {
	n, ok := f.rampFile.Stream(samples)
	time.Sleep(f.rate.D(n) / 50)
	return n, ok
}

// The speaker takes half of buffer_ms in 1 read, and 2 times that at double
// speed. At the start it fills its buffer at once. No read gets silence while
// the source is faster than the playback.
func TestPrefetchServesEachSpeakerRead(t *testing.T) {
	setPrefetchWait(t, time.Minute)
	const rate = beep.SampleRate(44100)
	tests := []struct {
		bufferMs, speed int
		live            bool
	}{
		{bufferMs: 250, speed: 1},
		{bufferMs: 250, speed: 2},
		{bufferMs: 2000, speed: 1},
		{bufferMs: 2000, speed: 2},
		{bufferMs: 5000, speed: 1},
		{bufferMs: 5000, speed: 2},
		{bufferMs: 250, speed: 1, live: true},
		{bufferMs: 5000, speed: 1, live: true},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("buffer_ms=%d speed=%d live=%v", tt.bufferMs, tt.speed, tt.live), func(t *testing.T) {
			p := newTestPlayer()
			p.sr = rate
			p.speakerBufferFrames = rate.N(time.Duration(tt.bufferMs) * time.Millisecond)
			file := pacedRampFile{newRampFile(rate.N(time.Minute)), rate}
			tp := &trackPipeline{decoder: file, stream: file, format: beep.Format{SampleRate: rate, NumChannels: 2, Precision: 2}, seekable: !tt.live, live: tt.live}
			if tt.live {
				p.prefetchNetworkPipeline(tp)
				<-tp.livePrefetch.play.ready
			} else {
				p.prefetchFile(tp)
			}
			defer tp.close()
			p.current = tp
			p.gapless = &gaplessStreamer{onSwap: p.handleGaplessSwap}
			p.gapless.Replace(tp.stream)

			read := p.speakerBufferFrames / 2 * tt.speed
			for i := range 6 {
				if i >= 2/tt.speed {
					// The speaker plays the audio of the last read now.
					waitForLiveSamples(t, tp.livePrefetch, read)
				}
				checkRamp(t, speakerRead(t, p, read), i*read)
			}
		})
	}
}

// The old audio plays until the audio at the new position is there, and no
// sample is lost or silent.
func TestFileSeek(t *testing.T) {
	setPrefetchWait(t, time.Minute)
	damaged := errors.New("damaged file")
	tests := []struct {
		name    string
		seekOff int
		seekErr error
		want    int // position after the seek
	}{
		{name: "exact", want: 11_300},
		{name: "source lands on a later sample", seekOff: 7, want: 11_307},
		{name: "source refuses the seek", seekErr: damaged, want: 1500},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := newRampFile(100_000)
			file.seekOff, file.seekErr = tt.seekOff, tt.seekErr
			p := playRampFile(t, file)
			defer p.Stop()
			checkRamp(t, speakerRead(t, p, 1000), 0)
			checkRamp(t, speakerRead(t, p, 300), 1000)

			release := file.hang()
			done := make(chan error, 1)
			go func() { done <- p.Seek(10 * time.Second) }()
			<-file.waits
			checkRamp(t, speakerRead(t, p, 200), 1300)
			release()
			if err := <-done; !errors.Is(err, tt.seekErr) {
				t.Fatalf("Seek() error = %v, want %v", err, tt.seekErr)
			}
			if got, want := p.Position(), time.Duration(tt.want)*time.Millisecond; got != want {
				t.Fatalf("Position() = %v, want %v", got, want)
			}
			for from := tt.want; from < tt.want+5000; from += 500 {
				waitForLiveSamples(t, p.current.livePrefetch, 500)
				checkRamp(t, speakerRead(t, p, 500), from)
			}
		})
	}
}

// The error of a seek can come after Seek returned. The old audio is gone then,
// so the track ends with that error.
func TestLateFailedFileSeekEndsTheTrack(t *testing.T) {
	setPrefetchWait(t, time.Millisecond)
	file := newRampFile(100_000)
	file.seekErr = errors.New("damaged file")
	p := playRampFile(t, file)
	defer p.Stop()

	release := file.hang()
	if err := p.Seek(10 * time.Second); err != nil {
		t.Fatalf("Seek() error = %v", err)
	}
	if speakerRead(t, p, 100); p.Drained() || p.StreamErr() != nil {
		t.Fatalf("Drained() = %v, StreamErr() = %v while the file hangs", p.Drained(), p.StreamErr())
	}
	release()
	<-p.current.livePrefetch.play.ready
	if speakerRead(t, p, 100); !p.Drained() || !errors.Is(p.StreamErr(), file.seekErr) {
		t.Fatalf("Drained() = %v, StreamErr() = %v, want the end with the error of the seek", p.Drained(), p.StreamErr())
	}
}

// A seek near the end must not lose the race against the next track. After the
// end, a seek back plays the track again.
func TestFileSeekAtTheEnd(t *testing.T) {
	setPrefetchWait(t, time.Minute)
	file, nextFile := newRampFile(3000), newRampFile(3000)
	p := playRampFile(t, file)
	defer p.Stop()
	next := rampPipeline(p, nextFile)
	if err := p.preloadPipelineForGeneration(next, 0); err != nil {
		t.Fatal(err)
	}
	checkRamp(t, speakerRead(t, p, 1000), 0)
	waitForLiveDone(t, p.current.livePrefetch)

	release := file.hang()
	done := make(chan error, 1)
	go func() { done <- p.Seek(-500 * time.Millisecond) }()
	<-file.waits
	checkRamp(t, speakerRead(t, p, 2000), 1000)
	if got := speakerRead(t, p, 500); slices.Max(got) != 0 || !p.HasPreload() {
		t.Fatalf("samples after the end = %v, HasPreload() = %v, want silence and the same track", got, p.HasPreload())
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if p.HasPreload() {
		t.Fatal("the seek kept the preload")
	}
	checkRamp(t, speakerRead(t, p, 500)[livePrefetchFadeSamples:], 500+livePrefetchFadeSamples)

	for from := 1000; from < 3000; from += 500 {
		waitForLiveSamples(t, p.current.livePrefetch, 500)
		checkRamp(t, speakerRead(t, p, 500), from)
	}
	waitForLiveDone(t, p.current.livePrefetch)
	if speakerRead(t, p, 1000); !p.Drained() {
		t.Fatal("the track did not end")
	}
	if err := p.Seek(-time.Second); err != nil {
		t.Fatal(err)
	}
	if p.Drained() {
		t.Fatal("Drained() = true after a seek back")
	}
	checkRamp(t, speakerRead(t, p, 500), 2000)
}

// A seek past the end lands on the last frame of the track.
func TestSeekTargetPastTheEnd(t *testing.T) {
	for _, frames := range []int{1, 2, 3, 22049, 44099, 44100, 132301} {
		tp := &trackPipeline{decoder: newRampFile(frames), format: beep.Format{SampleRate: 44100, NumChannels: 2, Precision: 2}}
		if got := relativeSeekSample(tp, time.Hour); got != frames-1 {
			t.Errorf("target in a track of %d frames = %d, want %d", frames, got, frames-1)
		}
	}
}

// 2 files play after each other without a sample between them, also when the end
// of the first one is damaged.
func TestFilePrefetchIsGapless(t *testing.T) {
	setPrefetchWait(t, time.Minute)
	for _, endErr := range []error{nil, errors.New("damaged file")} {
		file := newRampFile(1234)
		file.endErr = endErr
		p := playRampFile(t, file)
		defer p.Stop()
		if err := p.preloadPipelineForGeneration(rampPipeline(p, newRampFile(5000)), 0); err != nil {
			t.Fatal(err)
		}
		checkRamp(t, speakerRead(t, p, 1000), 0)
		got := speakerRead(t, p, 1000)
		checkRamp(t, got[:234], 1000)
		checkRamp(t, got[234:], 0)
		if !p.GaplessAdvanced() || p.LastPlayedDuration() != 1234*time.Millisecond {
			t.Fatalf("LastPlayedDuration() = %v", p.LastPlayedDuration())
		}
	}
}

// A seek can come after a gapless switch and before the Model follows it. The
// Model must still learn of the switch.
func TestSeekKeepsTheNoticeOfAGaplessSwitch(t *testing.T) {
	setPrefetchWait(t, time.Minute)
	p := playRampFile(t, newRampFile(1234))
	defer p.Stop()
	if err := p.preloadPipelineForGeneration(rampPipeline(p, newRampFile(5000)), 0); err != nil {
		t.Fatal(err)
	}
	checkRamp(t, speakerRead(t, p, 1234), 0)
	checkRamp(t, speakerRead(t, p, 100), 0)
	if err := p.Seek(time.Second); err != nil {
		t.Fatal(err)
	}
	checkRamp(t, speakerRead(t, p, 100), 1100)
	if !p.GaplessAdvanced() {
		t.Fatal("the seek dropped the notice of the switch")
	}
}

// The error of a damaged file is there with its last samples, because the player
// then decides if the next track starts.
func TestDamagedFileReportsItsError(t *testing.T) {
	setPrefetchWait(t, time.Minute)
	file := newRampFile(1234)
	file.endErr = errors.New("damaged file")
	p := playRampFile(t, file)
	defer p.Stop()
	checkRamp(t, speakerRead(t, p, 1000), 0)
	if err := p.StreamErr(); err != nil {
		t.Fatalf("StreamErr() before the damage = %v", err)
	}
	checkRamp(t, speakerRead(t, p, 1000)[:234], 1000)
	if err := p.StreamErr(); !errors.Is(err, file.endErr) || !p.Drained() {
		t.Fatalf("StreamErr() = %v, Drained() = %v, want the error at the end", err, p.Drained())
	}
}

var _ beep.Streamer = (*gatedLiveStreamer)(nil)
var _ beep.StreamSeekCloser = (*closeUnblocksStreamer)(nil)
var _ beep.StreamSeekCloser = (*rampFile)(nil)
