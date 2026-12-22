package player

import (
	"sync"
	"time"

	"github.com/gopxl/beep/v2"
)

const (
	livePrefetchBufferDuration = 4 * time.Second
	livePrefetchResumeDuration = 500 * time.Millisecond
	livePrefetchFadeSamples    = 64

	// A file or a download decodes much faster than it plays, so it needs less.
	filePrefetchBufferDuration = 2 * time.Second

	// prefetchCloseWait bounds the wait for a source that does not close, such
	// as a file on a network share whose server is gone.
	prefetchCloseWait = time.Second
)

// prefetchWait bounds the wait for the audio of a start or a seek. It is a
// variable so that tests can change it.
var prefetchWait = 250 * time.Millisecond

// livePrefetchStreamer decodes a source away from the speaker callback. Its
// Stream method never waits for the source: it returns buffered samples or
// silence, then waits for a small refill before resuming after an underrun so
// slow chunk delivery does not alternate rapidly between both. When the source
// ends cleanly, the last read returns a short count, as a direct decoder does,
// so a gapless transition has no gap.
type livePrefetchStreamer struct {
	src        beep.Streamer // only fill uses it
	sampleRate beep.SampleRate
	seekable   bool // fill stays after the end of src, because a seek can go back
	resumeAt   int  // samples to buffer before the start and after an underrun
	refillAt   int  // free space that wakes fill, in samples

	mu      sync.Mutex
	cond    *sync.Cond    // wakes fill
	play    *prefetchPart // Stream reads it
	decode  *prefetchPart // fill writes it
	seek    *prefetchSeek // the seek that fill has to run, or nil
	seeking bool          // between startSeek and endSeek
	err     error
	closed  bool

	buffering bool
	wasSilent bool
	fillDone  chan struct{}
}

// prefetchPart is the audio that follows 1 position of the source. A seek
// starts a new part, so the old audio can play until the new audio is there.
// The mutex of the streamer guards it.
type prefetchPart struct {
	start    time.Duration // position of the first sample
	consumed int64         // samples that Stream returned

	buf  [][2]float64
	r    int
	w    int
	full bool

	done    bool          // the source has no more samples
	err     error         // why the source ended, or nil after a clean end
	ready   chan struct{} // closes when the part can play
	isReady bool          // ready is closed
}

func newPrefetchPart(start time.Duration, size int) *prefetchPart {
	return &prefetchPart{start: start, buf: make([][2]float64, size), ready: make(chan struct{})}
}

func (a *prefetchPart) free() int {
	return len(a.buf) - a.queued()
}

func (a *prefetchPart) queued() int {
	if a.full {
		return len(a.buf)
	}
	if a.w >= a.r {
		return a.w - a.r
	}
	return len(a.buf) - (a.r - a.w)
}

// write queues samples while there is free space and returns their number.
func (a *prefetchPart) write(samples [][2]float64) int {
	n := min(len(samples), a.free())
	first := copy(a.buf[a.w:], samples[:n])
	if first < n {
		copy(a.buf, samples[first:n])
		a.w = n - first
	} else {
		a.w += first
		if a.w == len(a.buf) {
			a.w = 0
		}
	}
	if n > 0 && a.w == a.r {
		a.full = true
	}
	return n
}

// read takes queued samples and returns their number.
func (a *prefetchPart) read(samples [][2]float64) int {
	n := min(len(samples), a.queued())
	first := copy(samples[:n], a.buf[a.r:])
	if first < n {
		copy(samples[first:n], a.buf)
		a.r = n - first
	} else {
		a.r += first
		if a.r == len(a.buf) {
			a.r = 0
		}
	}
	a.consumed += int64(n)
	if n > 0 {
		a.full = false
	}
	return n
}

// prefetchSeek is a seek that fill runs, because only fill uses the source.
type prefetchSeek struct {
	move   func() (time.Duration, error) // moves the source and returns its position
	part   *prefetchPart                 // the audio after the seek
	late   bool                          // the source did not answer the seek before this one
	landed chan struct{}                 // closes after move
	err    error                         // error of move, valid after landed closes
}

// newLivePrefetchStreamer returns a prefetch of a stream that cannot seek. It
// keeps its buffer full, because a network stream can stall at any time.
// speakerRead is as in run.
func newLivePrefetchStreamer(src beep.Streamer, sampleRate beep.SampleRate, speakerRead int) *livePrefetchStreamer {
	p := &livePrefetchStreamer{src: src, sampleRate: sampleRate, refillAt: 1}
	p.run(max(sampleRate.N(livePrefetchBufferDuration), 2*speakerRead), speakerRead, 0)
	return p
}

// newFilePrefetchStreamer returns a prefetch of a source that can seek and that
// plays from the position at. It decodes in runs of half its buffer, so it
// wakes the CPU about once in a second. speakerRead is as in run.
func newFilePrefetchStreamer(src beep.Streamer, sampleRate beep.SampleRate, speakerRead int, at time.Duration) *livePrefetchStreamer {
	p := &livePrefetchStreamer{src: src, sampleRate: sampleRate, seekable: true}
	size := max(sampleRate.N(filePrefetchBufferDuration), 2*speakerRead)
	p.refillAt = max(size/2, 1)
	p.run(size, speakerRead, at)
	return p
}

// run starts fill with a buffer of size samples. speakerRead is the most that
// the speaker takes in 1 read. Stream waits for that much audio before it
// starts, because a shorter answer is an underrun.
func (p *livePrefetchStreamer) run(size, speakerRead int, at time.Duration) {
	size = max(size, 1)
	p.resumeAt = min(max(p.sampleRate.N(livePrefetchResumeDuration), speakerRead, 1), size)
	p.play = newPrefetchPart(at, size)
	p.decode = p.play
	p.buffering = true
	p.fillDone = make(chan struct{})
	p.cond = sync.NewCond(&p.mu)
	go p.fill()
}

// fill decodes the source until Close, or until the end of a source that
// cannot seek. Each pass of the loop does 1 step. fill holds the mutex except
// while it uses the source.
func (p *livePrefetchStreamer) fill() {
	defer close(p.fillDone)
	chunk := make([][2]float64, 4096)
	var (
		rest   [][2]float64 // the part of chunk that waits for free space
		ended  bool         // src has no more samples
		srcErr error        // why src ended, or nil after a clean end
	)
	p.mu.Lock()
	defer p.mu.Unlock()
	for !p.closed {
		out := p.decode
		if !out.isReady && (out.done || out.queued() >= p.resumeAt) {
			out.isReady = true
			close(out.ready)
		}
		switch {
		case p.seek != nil:
			seek := p.seek
			p.seek = nil
			p.mu.Unlock()
			at, err := seek.move()
			if r, ok := p.src.(interface{ Reset() }); ok && err == nil {
				r.Reset()
			}
			p.mu.Lock()
			if err == nil {
				seek.part.start = at
				p.decode, rest, ended = seek.part, nil, false
			} else if p.play != p.decode {
				// Stream already left the old audio, so the track ends here.
				p.decode, rest, ended, srcErr = p.play, nil, true, err
			}
			seek.err = err
			close(seek.landed)
		case len(rest) > 0 && out.free() > 0:
			rest = rest[out.write(rest):]
		case len(rest) == 0 && !ended:
			p.mu.Unlock()
			n, ok := p.src.Stream(chunk)
			if !ok {
				ended, srcErr = true, p.src.Err()
			}
			rest = chunk[:n]
			p.mu.Lock()
		case len(rest) == 0 && !out.done:
			out.done, out.err = true, srcErr
			if !p.seekable {
				return
			}
		default:
			p.cond.Wait()
		}
	}
}

// startSeek lets fill call move, which moves the source to about the position
// to. The old audio plays until endSeek, and its end does not end the track.
// interrupt, when set, ends a read of the old position. It runs before move.
func (p *livePrefetchStreamer) startSeek(to time.Duration, interrupt func(), move func() (time.Duration, error)) *prefetchSeek {
	seek := &prefetchSeek{move: move, part: newPrefetchPart(to, len(p.play.buf)), landed: make(chan struct{})}
	p.mu.Lock()
	defer p.mu.Unlock()
	seek.late = p.play != p.decode
	p.seeking = true
	p.seek = seek
	if interrupt != nil {
		// fill needs the mutex to call move, so it cannot be ahead of this.
		interrupt()
	}
	p.cond.Signal()
	return seek
}

// waitSeek waits until the audio of seek can play, at most for prefetchWait.
// It does not wait when the source did not answer the seek before this one.
func (p *livePrefetchStreamer) waitSeek(seek *prefetchSeek) {
	if seek.late {
		return
	}
	timer := time.NewTimer(prefetchWait)
	defer timer.Stop()
	select {
	case <-seek.landed:
	case <-timer.C:
		return
	}
	if seek.err != nil {
		return
	}
	select {
	case <-seek.part.ready:
	case <-timer.C:
	}
}

// endSeek leaves the old audio. When the source did not answer yet, Stream
// returns silence until it does. When the seek failed, endSeek returns the
// error and the old audio goes on.
func (p *livePrefetchStreamer) endSeek(seek *prefetchSeek) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seeking = false
	select {
	case <-seek.landed:
		if seek.err != nil {
			return seek.err
		}
	default:
	}
	p.play = seek.part
	p.err = nil
	p.buffering = true
	return nil
}

// waitReady waits until the first audio can play, at most for prefetchWait.
func (p *livePrefetchStreamer) waitReady() {
	select {
	case <-p.play.ready:
	case <-time.After(prefetchWait):
	}
}

// Stream returns immediately because Beep calls it while holding the global
// speaker mutex. Waiting here would freeze both audio output and UI controls.
func (p *livePrefetchStreamer) Stream(samples [][2]float64) (int, bool) {
	if len(samples) == 0 {
		return 0, true
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	part := p.play
	done := part.done && !p.seeking
	available := part.queued()
	if p.buffering && !part.done && available < p.resumeAt {
		clear(samples)
		p.wasSilent = true
		return len(samples), true
	}
	if available == 0 {
		if done {
			p.err = part.err
			return 0, false
		}
		clear(samples)
		p.buffering = true
		p.wasSilent = true
		return len(samples), true
	}
	p.buffering = false

	n := part.read(samples)
	if !part.done && part.free() >= p.refillAt {
		p.cond.Signal()
	}

	if p.wasSilent {
		fadeLen := min(n, livePrefetchFadeSamples)
		for i := range fadeLen {
			gain := float64(i) / float64(fadeLen)
			samples[i][0] *= gain
			samples[i][1] *= gain
		}
	}

	short := len(samples) - n
	if short > 0 && done && (part.err == nil || p.seekable) {
		// The source ended cleanly, or the rest of a file is damaged. The short
		// count ends the stream, so the gapless next track fills the rest of
		// samples with no gap. A network stream that failed fades out below.
		p.err = part.err
		return n, true
	}
	if short > 0 && n > 0 {
		fadeLen := min(n, livePrefetchFadeSamples)
		for i := range fadeLen {
			gain := float64(fadeLen-1-i) / float64(fadeLen)
			idx := n - fadeLen + i
			samples[idx][0] *= gain
			samples[idx][1] *= gain
		}
	}
	clear(samples[n:])
	p.wasSilent = short > 0
	if short > 0 && !done {
		p.buffering = true
	}
	return len(samples), true
}

func (p *livePrefetchStreamer) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

func (p *livePrefetchStreamer) Position() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.play.start + framesToDuration(p.play.consumed, p.sampleRate)
}

// Close stops buffered writes. The pipeline closes the decoder immediately
// afterward to unblock fill if it is waiting in a network read.
func (p *livePrefetchStreamer) Close() {
	p.mu.Lock()
	p.closed = true
	p.cond.Broadcast()
	p.mu.Unlock()
}

var _ beep.Streamer = (*livePrefetchStreamer)(nil)
