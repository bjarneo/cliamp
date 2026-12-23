package player

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopxl/beep/v2"
)

// trackEndSlack is how long before its end a track can fail and still count as
// played to its end. A server can close a connection a little early, and a
// duration from metadata is not exact.
const trackEndSlack = 3 * time.Second

// FailedEarly reports whether a track of length dur that failed at pos had more
// to play. With an unknown length of 0, each failure counts as early. A failure
// at 0 is always early, because the track gave no audio.
func FailedEarly(pos, dur time.Duration) bool {
	return dur <= 0 || pos <= 0 || pos < dur-trackEndSlack
}

// FailedAtEnd reports whether a track of length dur failed at its end. The
// length from a feed can be too short, so a failure far past it has more to
// play.
func FailedAtEnd(pos, dur time.Duration) bool {
	return !FailedEarly(pos, dur) && pos <= dur+trackEndSlack
}

// gaplessStreamer is a beep.Streamer that sequences tracks with zero-gap
// transitions. It sits at the bottom of the audio pipeline and manages
// track sources while the speed/EQ/tap/volume/ctrl chain above it lives forever.
//
// It always returns (len(samples), true) — it never stops the speaker.
// When no audio is available, it fills silence.
type gaplessStreamer struct {
	mu             sync.Mutex
	current        beep.Streamer // active track (decoded + resampled)
	next           beep.Streamer // preloaded next track
	currentVersion uint64        // increments whenever manual playback replaces current
	nextToken      uint64        // identifies the pipeline represented by next
	nextTokenSeq   uint64
	ended          bool         // current played to its end with no next, so the next track starts when it arrives
	drained        atomic.Bool  // true when current exhausts with no next
	onSwap         func(uint64) // called on the audio goroutine, under the speaker lock, on a valid gapless transition
	failed         func() bool  // called like onSwap when current ends, reports that current failed early
}

// Stream reads samples from the current track. On exhaustion, it seamlessly
// fills remaining samples from the next track (like beep.Seq). If no next
// track is available, or if the current track failed early, it sets drained=true
// and fills silence. A next track that arrives after the end of the current one
// starts at once, but not after a track that failed early.
func (g *gaplessStreamer) Stream(samples [][2]float64) (int, bool) {
	g.mu.Lock()
	late := g.current == nil && g.ended && g.next != nil
	lateToken := g.nextToken
	if late {
		g.current, g.next, g.nextToken = g.next, nil, 0
		g.currentVersion++
		g.ended = false
	}
	cur := g.current
	currentVersion := g.currentVersion
	swapFn := g.onSwap
	g.mu.Unlock()
	if late {
		// The Model starts the next track itself while drained is true, so
		// this comes before the swap.
		g.drained.Store(false)
		if swapFn != nil {
			swapFn(lateToken)
		}
	}

	if cur == nil {
		// No active track — fill silence
		clear(samples)
		return len(samples), true
	}

	n, ok := cur.Stream(samples)

	if !ok || n < len(samples) {
		// Current track exhausted — try to seamlessly continue with next
		failed := g.failed != nil && g.failed()
		g.mu.Lock()
		if currentVersion != g.currentVersion {
			// A manual replacement won while the old streamer was reading. It
			// owns the next callback; never let the stale read clobber it.
			g.mu.Unlock()
			clear(samples[n:])
			return len(samples), true
		}
		next := g.next
		if failed {
			// The Model reconnects this track or reports the error.
			next = nil
		}
		nextToken := g.nextToken
		g.next = nil
		g.nextToken = 0
		g.current = next
		g.currentVersion++
		g.ended = next == nil && !failed
		g.mu.Unlock()

		if next != nil {
			// Fill remaining buffer from next track — zero gap
			if n < len(samples) {
				filled, _ := next.Stream(samples[n:])
				n += filled
			}
			// Publish the transition before the UI can observe the new stream as
			// drained. Resource cleanup is dispatched by the callback.
			if swapFn != nil {
				swapFn(nextToken)
			}
			g.drained.Store(false)
		} else {
			// No next track — we've drained
			g.drained.Store(true)
		}
	}

	// Fill any remaining with silence
	for i := n; i < len(samples); i++ {
		samples[i] = [2]float64{}
	}
	return len(samples), true
}

// Err always returns nil — errors are handled per-track at decode time.
func (g *gaplessStreamer) Err() error { return nil }

// SetNext preloads the next track's resampled streamer for gapless transition.
func (g *gaplessStreamer) SetNext(s beep.Streamer) uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.next = s
	if s == nil {
		g.nextToken = 0
		return 0
	}
	g.nextTokenSeq++
	g.nextToken = g.nextTokenSeq
	return g.nextToken
}

// Replace interrupts the current track and starts a new one immediately.
// Used for manual skip/prev/select operations.
func (g *gaplessStreamer) Replace(s beep.Streamer) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.current = s
	g.next = nil
	g.currentVersion++
	g.nextToken = 0
	g.ended = false
	g.drained.Store(false)
}

// Clear removes both current and next tracks. The streamer will output
// silence until Replace or SetNext is called.
func (g *gaplessStreamer) Clear() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.current = nil
	g.next = nil
	g.currentVersion++
	g.nextToken = 0
	g.ended = false
	g.drained.Store(false)
}

// Drained reports whether the current track ended with no next track queued.
func (g *gaplessStreamer) Drained() bool {
	return g.drained.Load()
}
