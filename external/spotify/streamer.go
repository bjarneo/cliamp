// Package spotify integrates Spotify playback into cliamp via go-librespot.
package spotify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	librespot "github.com/devgianlu/go-librespot"
	"github.com/devgianlu/go-librespot/ap"
	"github.com/devgianlu/go-librespot/audio"
	librespotPlayer "github.com/devgianlu/go-librespot/player"
	"github.com/gopxl/beep/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/playlist"
)

const (
	spotifySampleRate = 44100
	spotifyChannels   = 2

	// spotifyBufferFrames is the decoded audio that a track holds ahead of the
	// speaker.
	spotifyBufferFrames = 4 * spotifySampleRate
	// spotifyRefillFrames is the audio that the buffer holds before the track
	// plays on after a seek or after the buffer ran empty.
	spotifyRefillFrames = spotifySampleRate / 2
	// spotifyReadFrames bounds one read of the decoder.
	spotifyReadFrames = 1024

	// spotifyRecoverAttempts bounds how often one recovery tries to reopen
	// the stream after the connection drops.
	spotifyRecoverAttempts = 5
	// spotifyMaxRecoveries bounds the recoveries that are less than
	// spotifyRecoveryDistance apart in the track. So a stream that fails at
	// the same point every time cannot loop forever.
	spotifyMaxRecoveries    = 3
	spotifyRecoveryDistance = 10 * spotifySampleRate

	// spotifyEndReads is the number of reads in a row without a sample that
	// ends a track. The Vorbis decoder of go-librespot returns io.EOF with the
	// last chunk of the file and again with the last page. Both reads can be
	// empty while the decoder still holds the last samples.
	spotifyEndReads = 3
)

// spotifyRecoverBackoff returns the wait before reopen attempt n+1. Tests
// replace it to run without delays.
var spotifyRecoverBackoff = func(attempt int) time.Duration {
	return time.Second << attempt
}

// spotifyReopenFunc opens a new stream for the same track at positionMs.
type spotifyReopenFunc func(ctx context.Context, positionMs int64) (*librespotPlayer.Stream, context.CancelFunc, error)

// spotifyStreamer bridges a go-librespot AudioSource to beep.StreamSeekCloser.
// go-librespot outputs interleaved stereo float32 at 44100Hz; this converts
// to Beep's [][2]float64 sample format.
//
// A read or a seek of the source waits for the network, and after a network
// loss that takes minutes. Only the fill goroutine uses the source. It decodes
// ahead into a ring buffer, and Stream plays silence while the buffer is
// empty. All other methods use only the buffer and the clock, so they return
// at once, also when the player holds the speaker lock.
//
// When the connection drops mid-track and reopen is set, fill reopens the
// stream at the same position. The silence keeps the gapless streamer from
// treating the drop as the end of the track.
type spotifyStreamer struct {
	durationMs int64
	closing    atomic.Bool
	startOnce  sync.Once
	wake       chan struct{} // tells fill that buf has room or that a seek waits
	primed     chan struct{} // closed when buf is full for the first time or fill ends

	// Only fill uses these fields.
	pageMs     int64 // the PositionMs of source after its last read or seek
	oldMs      int64 // the PositionMs of source before its last seek
	emptyReads int   // reads in a row without a sample
	recoveries int   // recoveries near lostAt
	lostAt     int   // track position of the last loss

	mu        sync.Mutex            // guards the fields below
	source    librespot.AudioSource // nil after Close
	buf       []float32             // ring buffer of interleaved samples
	head      int                   // the first buffered frame in buf
	buffered  int                   // the number of buffered frames
	next      int                   // track position of the frame that fill decodes next
	seeking   bool                  // fill has to move source to next
	buffering bool                  // Stream plays silence until fill has refilled buf
	ended     bool                  // no audio follows the buffered frames
	err       error                 // why the track ended early

	cancelMu sync.Mutex
	cancel   func() // cancels the I/O of the stream that feeds source

	reopen spotifyReopenFunc // nil disables recovery
	life   context.Context
	stop   context.CancelFunc // stops fill when the streamer closes
}

// newSpotifyStreamer wraps a go-librespot Stream as a beep.StreamSeekCloser.
func newSpotifyStreamer(stream *librespotPlayer.Stream, cancel func()) *spotifyStreamer {
	var dur int64
	if stream.Media != nil {
		dur = int64(stream.Media.Duration())
	}
	if cancel == nil {
		cancel = func() {}
	}
	life, stop := context.WithCancel(context.Background())
	return &spotifyStreamer{
		source:     stream.Source,
		durationMs: dur,
		wake:       make(chan struct{}, 1),
		primed:     make(chan struct{}),
		buf:        make([]float32, spotifyBufferFrames*spotifyChannels),
		buffering:  true,
		cancel:     cancel,
		life:       life,
		stop:       stop,
	}
}

// start runs fill. The first Stream or Seek calls it when nothing else did.
func (s *spotifyStreamer) start() {
	s.startOnce.Do(func() { go s.fill() })
}

// signal wakes fill.
func (s *spotifyStreamer) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Stream returns buffered audio, or silence while fill waits for the network.
// The gapless streamer takes a short block as the end of the track, so only
// the last block is short.
func (s *spotifyStreamer) Stream(samples [][2]float64) (n int, ok bool) {
	if s.closing.Load() {
		return 0, false
	}
	s.start()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing.Load() {
		return 0, false
	}
	if s.buffering {
		clear(samples)
		return len(samples), true
	}
	n = min(len(samples), s.buffered)
	for i := range n {
		at := s.head * spotifyChannels
		samples[i] = [2]float64{float64(s.buf[at]), float64(s.buf[at+1])}
		s.head++
		if s.head*spotifyChannels == len(s.buf) {
			s.head = 0
		}
	}
	s.buffered -= n
	s.signal()
	if n < len(samples) && !s.ended {
		s.buffering = true
		clear(samples[n:])
		return len(samples), true
	}
	return n, n > 0 || !s.ended
}

// fill decodes ahead of the speaker and moves the source after a seek. It
// runs until the streamer closes or the track fails.
func (s *spotifyStreamer) fill() {
	primed := sync.OnceFunc(func() { close(s.primed) })
	defer primed()
	for !s.closing.Load() {
		s.mu.Lock()
		source, seeking, target, space := s.source, s.seeking, s.next, s.spaceLocked()
		s.seeking = false
		idle := !seeking && (s.ended || len(space) == 0)
		s.mu.Unlock()

		if source == nil {
			return
		}
		if idle {
			primed()
			select {
			case <-s.wake:
			case <-s.life.Done():
			}
			continue
		}
		var err error
		if seeking {
			err = s.moveSource(source, target)
		} else {
			err = s.read(source, space)
		}
		if err != nil && !s.recover(err) {
			return
		}
	}
}

// spaceLocked returns the free part of buf that the next read fills. s.mu must
// be held.
func (s *spotifyStreamer) spaceLocked() []float32 {
	frames := len(s.buf) / spotifyChannels
	if s.buffered >= frames {
		return nil
	}
	tail := (s.head + s.buffered) % frames
	n := min(frames-tail, frames-s.buffered, spotifyReadFrames)
	return s.buf[tail*spotifyChannels : (tail+n)*spotifyChannels]
}

// read decodes into space, which spaceLocked returned. Stream does not use
// that part of buf until read adds it to the buffered frames.
func (s *spotifyStreamer) read(source librespot.AudioSource, space []float32) error {
	n, err := source.Read(space)
	n /= spotifyChannels // drop a trailing mono sample
	pageMs := source.PositionMs()
	if n == 0 && pageMs == s.oldMs {
		pageMs = s.pageMs // the source decoded no page after the seek
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seeking {
		return nil // Seek dropped the buffer, and fill moves the source next.
	}
	s.buffered += n
	s.next += n
	if err != nil && err != io.EOF {
		// The decoder returned all samples of the pages that it decoded, so
		// the new stream has to start at the end of the last page.
		s.next = msToFrames(pageMs)
		return err
	}
	if pageMs != s.pageMs {
		// PositionMs is the end of the last decoded page, in whole
		// milliseconds. A new value shows that this read passed the end of the
		// page before it, so next is at most n frames after that end. This
		// corrects the clock after a seek, because a seek only lands near its
		// target.
		s.next = min(max(s.next, msToFrames(s.pageMs)), msToFrames(s.pageMs+1)+n)
		s.pageMs = pageMs
	}
	if n > 0 {
		s.emptyReads = 0
	} else {
		s.emptyReads++
		s.ended = s.emptyReads >= spotifyEndReads
	}
	if s.ended || s.buffered >= min(spotifyRefillFrames, len(s.buf)/spotifyChannels) {
		s.buffering = false
	}
	return nil
}

// moveSource seeks the source to the track position target.
func (s *spotifyStreamer) moveSource(source librespot.AudioSource, target int) error {
	oldMs := source.PositionMs()
	if err := source.SetPositionMs(framesToMs(target)); err != nil {
		return err
	}
	s.moved(source, oldMs, target)
	return nil
}

// moved prepares read for a source that moved to the track position target.
// oldMs is the PositionMs that the source had. The Vorbis decoder keeps it
// when it finds no page at the target, and returns no error. That happens
// behind the last page, and when the server closes the connection. Then target
// is the better value.
func (s *spotifyStreamer) moved(source librespot.AudioSource, oldMs int64, target int) {
	s.emptyReads = 0
	s.oldMs = oldMs
	s.pageMs = source.PositionMs()
	if s.pageMs == oldMs {
		s.pageMs = framesToMs(target)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.seeking {
		// The next frame is in the page that the source decoded, not after it.
		s.next = min(s.next, msToFrames(s.pageMs+1))
	}
}

// recover reopens the stream with backoff, while Stream plays the rest of the
// buffer and then silence. When all attempts fail, the streamer ends with an
// error, so playback moves to the next track. It returns false when fill has
// to stop.
func (s *spotifyStreamer) recover(cause error) bool {
	if s.closing.Load() {
		return false
	}
	s.mu.Lock()
	lostAt := s.next
	s.mu.Unlock()
	if max(lostAt-s.lostAt, s.lostAt-lostAt) >= spotifyRecoveryDistance {
		s.recoveries = 0
	}
	s.lostAt = lostAt
	if s.reopen == nil || s.recoveries >= spotifyMaxRecoveries {
		s.fail(cause)
		return false
	}
	s.recoveries++

	applog.UserWarn("spotify: stream connection lost (%v), reconnecting...", cause)
	err := cause
	for attempt := range spotifyRecoverAttempts {
		if attempt > 0 {
			select {
			case <-s.life.Done():
				return false
			case <-time.After(spotifyRecoverBackoff(attempt - 1)):
			}
		}
		s.mu.Lock()
		s.seeking = false // the new stream opens at the target of the seek
		target := s.next
		s.mu.Unlock()

		stream, cancel, openErr := s.reopen(s.life, framesToMs(target))
		if openErr == nil {
			if !s.adopt(stream, cancel, target) {
				return false
			}
			applog.Status("spotify: stream reconnected")
			return true
		}
		if s.life.Err() != nil {
			return false
		}
		err = openErr
	}
	s.fail(fmt.Errorf("spotify: stream reconnect failed: %w", err))
	applog.UserError("spotify: stream reconnect failed, skipping the track: %v", err)
	return false
}

// fail ends the track with err after the buffered audio.
func (s *spotifyStreamer) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing.Load() {
		return
	}
	s.err = err
	s.ended = true
	s.buffering = false
}

// adopt swaps in a stream that was reopened at the track position target. It
// returns false and releases the stream when the streamer closed while the
// stream was opening.
func (s *spotifyStreamer) adopt(stream *librespotPlayer.Stream, cancel context.CancelFunc, target int) bool {
	s.mu.Lock()
	closing := s.closing.Load()
	if !closing {
		s.source = stream.Source
	}
	s.mu.Unlock()
	if closing {
		cancel()
		return false
	}
	s.moved(stream.Source, 0, target)

	s.cancelMu.Lock()
	old := s.cancel
	s.cancel = cancel
	s.cancelMu.Unlock()
	old()
	// Close sets closing before it cancels, so a Close that cancelled the old
	// stream before the swap is visible here.
	if s.closing.Load() {
		cancel()
	}
	return true
}

// cancelStream cancels the I/O of the current stream.
func (s *spotifyStreamer) cancelStream() {
	s.cancelMu.Lock()
	cancel := s.cancel
	s.cancelMu.Unlock()
	cancel()
}

// Err returns why the track ended early, once the buffered audio has played.
func (s *spotifyStreamer) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.buffered > 0 {
		return nil
	}
	return s.err
}

// LockFreeStatus implements player.LockFreeStatus, because Position, Len and
// Err need no speaker lock.
func (*spotifyStreamer) LockFreeStatus() {}

// msToFrames converts a track position to sample pairs.
func msToFrames(ms int64) int { return int(ms * spotifySampleRate / 1000) }

// framesToMs converts sample pairs to a track position.
func framesToMs(frames int) int64 { return int64(frames) * 1000 / spotifySampleRate }

// Len returns the total number of sample pairs (at 44100Hz stereo).
func (s *spotifyStreamer) Len() int { return msToFrames(s.durationMs) }

// Position returns the current playback position in sample pairs: the frame
// that Stream returns next, or the target of a seek that still runs.
func (s *spotifyStreamer) Position() int {
	if s.closing.Load() {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.next - s.buffered
}

// Seek moves to sample position p (in sample pairs at 44100Hz). It returns at
// once, and fill moves the source. When a second seek comes before that, only
// the last one counts.
func (s *spotifyStreamer) Seek(p int) error {
	if s.closing.Load() {
		return net.ErrClosed
	}
	s.start()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.next = p
	s.buffered = 0
	s.seeking, s.buffering, s.ended = true, true, false
	s.signal()
	return nil
}

// Interrupt ends the stream. The fill goroutine can wait on a chunk request.
// Interrupt cancels the request, so the read fails and the track ends without
// a reconnect. The player calls it before Stop or a track change takes the
// speaker lock. Implements player.Interrupter.
func (s *spotifyStreamer) Interrupt() {
	if s.closing.CompareAndSwap(false, true) {
		s.stop()
		s.cancelStream()
	}
}

// Close cancels stream I/O and releases cliamp's references. AudioSource does
// not expose Close intentionally; calling the concrete C-backed decoder Close
// methods during a track handoff can crash go-librespot.
//
// Close does not wait for the read that fill does. When a chunk request has
// failed, go-librespot waits 1 second before it sees the cancel, and Stop
// closes the streamer on the event loop.
func (s *spotifyStreamer) Close() error {
	s.Interrupt()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.source = nil
	s.buf = nil
	return nil
}

// Format returns the Beep audio format for Spotify streams.
func (s *spotifyStreamer) Format() beep.Format {
	return beep.Format{
		SampleRate:  beep.SampleRate(spotifySampleRate),
		NumChannels: spotifyChannels,
		Precision:   4, // float32 = 4 bytes
	}
}

// Duration returns the track duration.
func (s *spotifyStreamer) Duration() time.Duration {
	return time.Duration(s.durationMs) * time.Millisecond
}

// streamError wraps the error of a stream that did not open. Spotify sends a
// KeyProviderError when it refuses the audio key of the track. The session is
// signed in at that time, so a reconnect or a new sign-in gets the same
// refusal. The error therefore does not wrap playlist.ErrNeedsAuth. Soloist
// plays the tracks of such an account.
func streamError(err error) error {
	var keyErr *audio.KeyProviderError
	if errors.As(err, &keyErr) {
		applog.Warn("spotify: %v", err)
		step := "Run `cliamp setup spotify` and choose Soloist."
		if !SoloistSupportedPlatform() {
			step = "Soloist can play it, but Spotify has no Soloist for this computer."
		}
		return &playlist.StepError{Reason: "Spotify refused the audio key for this track", Step: step, Err: err}
	}
	return fmt.Errorf("spotify: new stream: %w", err)
}

// isSessionLost returns true if the librespot access point connection is gone
// for good. go-librespot retries a dropped connection with exponential backoff
// for 15 minutes, then closes the access point permanently; every later audio
// key request fails with ap.ErrAccesspointClosed until the session is rebuilt.
// Long sleeps and network outages end there. Rebuilding from stored
// credentials needs no browser.
func isSessionLost(err error) bool {
	return errors.Is(err, ap.ErrAccesspointClosed)
}

// newSessionStream opens a stream with a session. Tests replace it.
var newSessionStream = (*Session).NewStream

// parseURI is librespot.SpotifyIdFromUri with an error in place of its panic
// for an ID above 128 bits.
func parseURI(uri string) (id *librespot.SpotifyId, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("the ID does not fit in 128 bits")
		}
	}()
	return librespot.SpotifyIdFromUri(uri)
}

// URISchemes returns the URI prefixes handled by this provider.
// Implements provider.CustomStreamer.
func (p *SpotifyProvider) URISchemes() []string { return []string{"spotify:"} }

// NewStreamer creates a SpotifyStreamer for the given spotify: URI (track or
// episode).
// When the access point is closed (see isSessionLost), the streamer rebuilds
// the session from stored credentials and tries the stream once more. It does
// so for a new track and for a track that opens its stream again. A failed
// reconnect returns its own error rather than ErrNeedsAuth, so a network that
// is still down does not ask for sign-in and the next track tries again. Any
// other error, such as an audio key refusal, returns at once through
// streamError.
// This path never opens a browser: rapid track skipping can produce
// transient stream errors, and a browser tab must not open mid-skip.
//
// Implements provider.CustomStreamer.
func (p *SpotifyProvider) NewStreamer(uri string) (beep.StreamSeekCloser, beep.Format, time.Duration, error) {
	if p.soloist != nil {
		return p.soloist.NewCaptureStreamer(uri)
	}
	if err := p.ensureSession(); err != nil {
		return nil, beep.Format{}, 0, err
	}
	// Capture the session once: Close can clear p.session while a stream
	// setup or a later mid-track reconnect still runs.
	p.mu.Lock()
	sess := p.session
	p.mu.Unlock()
	if sess == nil {
		return nil, beep.Format{}, 0, playlist.ErrNeedsAuth
	}
	spotID, err := parseURI(uri)
	if err != nil {
		return nil, beep.Format{}, 0, fmt.Errorf("spotify: invalid URI %q: %w", uri, err)
	}

	openOnce := func(ctx context.Context, positionMs int64) (*librespotPlayer.Stream, context.CancelFunc, error) {
		setupCtx, setupCancel := context.WithTimeout(ctx, 30*time.Second)
		defer setupCancel()
		return newSessionStream(sess, setupCtx, *spotID, p.bitrate, positionMs)
	}
	openStream := func(ctx context.Context, positionMs int64) (*librespotPlayer.Stream, context.CancelFunc, error) {
		stream, streamCancel, err := openOnce(ctx, positionMs)
		if !isSessionLost(err) {
			return stream, streamCancel, err
		}
		// The connection is gone. Rebuild the session from stored credentials.
		// The next track can wait for the same rebuild, so the end of this
		// track does not cancel it.
		applog.UserWarn("spotify: connection to Spotify was closed (%v), reconnecting...", err)
		reconnCtx, reconnCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer reconnCancel()
		if err := sess.Reconnect(reconnCtx); err != nil {
			// Usually the network is still down: report that, and let the next
			// try or the next track retry. A refresh token Spotify rejects
			// (invalid_grant) still surfaces ErrNeedsAuth through err.
			applog.UserWarn("spotify: reconnect failed (%v)", err)
			return nil, nil, fmt.Errorf("reconnect after lost connection: %w", err)
		}
		return openOnce(ctx, positionMs)
	}

	stream, streamCancel, err := openStream(context.Background(), 0)
	if err != nil {
		return nil, beep.Format{}, 0, streamError(err)
	}
	s := newSpotifyStreamer(stream, streamCancel)
	s.reopen = openStream
	// The speaker fills its queue at once when a track starts. The wait for a
	// full buffer prevents silence there.
	s.start()
	<-s.primed
	return s, s.Format(), s.Duration(), nil
}
