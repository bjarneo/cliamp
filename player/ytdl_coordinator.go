package player

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// ytdlCoordinator owns yt-dlp URL matching, direct-media fallback tracking,
// and seek-by-restart generation/cancellation state for Player.
//
// Lock order: mu is a leaf lock (never held while acquiring speaker.Lock or
// Player.mu). seekGen is lock-free so CancelSeekYTDL never contends.
type ytdlCoordinator struct {
	seekGen      atomic.Int64
	mu           sync.Mutex
	directFailed string
	urlMatch     func(string) bool
}

func (c *ytdlCoordinator) cancelSeek() int64 {
	return c.seekGen.Add(1)
}

func (c *ytdlCoordinator) seekGeneration() int64 {
	return c.seekGen.Load()
}

func (c *ytdlCoordinator) setMatcher(match func(string) bool) {
	c.mu.Lock()
	c.urlMatch = match
	c.mu.Unlock()
}

func (c *ytdlCoordinator) matches(path string) bool {
	c.mu.Lock()
	match := c.urlMatch
	c.mu.Unlock()
	return match != nil && match(path)
}

// noteDirectFailure records the page of tp when tp read its direct media URL
// and the read failed, so the next start of that page uses the pipe. The page
// stays recorded until the direct read of another page fails: a page that
// failed once plays as it did before the direct reads existed.
func (c *ytdlCoordinator) noteDirectFailure(tp *trackPipeline) {
	if tp == nil || tp.ytdlMedia == nil || tp.streamErr() == nil {
		return
	}
	c.mu.Lock()
	c.directFailed = tp.path
	c.mu.Unlock()
}

// directFailedFor reports whether the direct read of pageURL failed mid-track.
func (c *ytdlCoordinator) directFailedFor(pageURL string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.directFailed == pageURL
}

// RegisterYTDLMatcher registers a function that identifies page URLs, such
// as YouTube or SoundCloud pages, that play through the yt-dlp | ffmpeg
// pipe chain.
func (p *Player) RegisterYTDLMatcher(match func(string) bool) {
	p.ytdl.setMatcher(match)
}

// isYTDLURL reports whether a registered matcher sends path to the yt-dlp
// pipe chain.
func (p *Player) isYTDLURL(path string) bool {
	return p.ytdl.matches(path)
}

func (p *Player) noteYTDLDirectFailure(tp *trackPipeline) {
	p.ytdl.noteDirectFailure(tp)
}

func (p *Player) ytdlDirectFailedFor(pageURL string) bool {
	return p.ytdl.directFailedFor(pageURL)
}

// CancelSeekYTDL increments the seek generation, causing any in-flight
// SeekYTDL to discard its result instead of swapping streams.
func (p *Player) CancelSeekYTDL() {
	p.ytdl.cancelSeek()
}

// SeekYTDL seeks a yt-dlp stream by restarting the pipeline at the target
// position. Must NOT be called with the speaker lock held.
// If a newer seek is requested (via CancelSeekYTDL) while this one is
// building, the result is discarded.
func (p *Player) SeekYTDL(d time.Duration) error {
	// Close waits for the build. Count it before the check of the track, so
	// that a quit at the same time either waits or ends the seek here.
	p.building.Add(1)
	defer p.building.Add(-1)
	gen := p.ytdl.seekGeneration()

	// Snapshot current state without speaker lock.
	p.mu.Lock()
	cur := p.current
	p.mu.Unlock()
	if cur == nil || !cur.ytdlSeek {
		return nil
	}

	// Read position, then mute the current stream so the speaker outputs
	// silence while the new pipeline is being built (which blocks on Peek
	// waiting for yt-dlp data). Without this, the old audio keeps playing
	// at the pre-seek position during the rebuild.
	curPos, ok := p.muteYTDLSeekSource(cur, gen)
	if !ok {
		// Another track or a newer seek replaced cur after the snapshot.
		return nil
	}

	newPos := max(curPos+d, 0)
	if cur.knownDuration > 0 && newPos >= cur.knownDuration {
		newPos = max(0, cur.knownDuration-time.Second)
	}
	startSec := int(newPos.Seconds())

	// Build pipeline WITHOUT speaker lock (this is the slow part — it may
	// spawn yt-dlp). A newer seek, another track or a quit ends the build.
	ctx, cancel := staleContext(func() bool { return p.ytdlSeekStale(cur, gen) })
	defer cancel()
	tp, err := p.buildYTDLSeekPipeline(ctx, cur, startSec)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		p.restoreYTDLSeekSource(cur, gen)
		return fmt.Errorf("yt-dlp seek: %w", err)
	}
	tp.knownDuration = cur.knownDuration
	tp.ytdlSeek = true

	if !p.commitYTDLSeek(cur, tp, gen) {
		// The seek was cancelled or another track started while the new pipeline
		// was being built.
		p.closeAsync(tp)
	}
	return nil
}

// ytdlSeekStale reports whether a newer seek, another track or a stop replaced
// the seek of generation gen in cur.
func (p *Player) ytdlSeekStale(cur *trackPipeline, gen int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.current != cur || p.ytdl.seekGeneration() != gen
}

// muteYTDLSeekSource reads the position of cur and silences it while SeekYTDL
// builds the replacement. It returns false and leaves the source alone when
// another track or a newer seek replaced cur after the snapshot. It checks
// under the same locks that commitYTDLSeek uses.
func (p *Player) muteYTDLSeekSource(cur *trackPipeline, gen int64) (time.Duration, bool) {
	speaker.Lock()
	p.mu.Lock()
	if p.current != cur || p.ytdl.seekGeneration() != gen {
		p.mu.Unlock()
		speaker.Unlock()
		return 0, false
	}
	p.preloadGen.Add(1)
	oldNext := p.nextPipeline
	p.nextPipeline = nil
	p.gapless.Replace(nil)
	p.speeder.Reset()
	p.gaplessAdvance.Store(false)
	// The decoder of a prefetched pipeline reads ahead of the speaker. Seek
	// from the audio that played, as the Position that the caller read does.
	pos, _ := cur.positionAndDuration()
	p.mu.Unlock()
	speaker.Unlock()
	p.closeAsync(oldNext)
	return pos, true
}

// commitYTDLSeek swaps in a rebuilt seek pipeline only when it still belongs
// to the active track. It must validate under the same locks used for the swap
// because playback can change while yt-dlp is starting.
func (p *Player) commitYTDLSeek(cur, replacement *trackPipeline, gen int64) bool {
	speaker.Lock()
	p.mu.Lock()
	if p.ytdl.seekGeneration() != gen || p.current != cur {
		p.mu.Unlock()
		speaker.Unlock()
		return false
	}
	p.preloadGen.Add(1)
	p.gapless.Replace(replacement.stream)
	p.speeder.Reset()
	p.gapless.SetNext(nil)
	p.gaplessAdvance.Store(false)
	old := p.current
	oldNext := p.nextPipeline
	p.setCurrentLocked(replacement)
	p.nextPipeline = nil
	p.mu.Unlock()
	speaker.Unlock()
	p.dropOnResume()
	p.closeAsync(old, oldNext)
	return true
}

// restoreYTDLSeekSource puts the original stream back after a replacement
// pipeline fails to start. The generation and current-pipeline checks prevent
// an obsolete seek from overwriting a newer seek or track change.
func (p *Player) restoreYTDLSeekSource(cur *trackPipeline, gen int64) {
	if cur == nil || p.ytdl.seekGeneration() != gen {
		return
	}
	speaker.Lock()
	p.mu.Lock()
	var oldNext *trackPipeline
	if p.current == cur && p.ytdl.seekGeneration() == gen {
		p.preloadGen.Add(1)
		oldNext = p.nextPipeline
		p.nextPipeline = nil
		p.gapless.Replace(cur.stream)
		p.speeder.Reset()
		p.gaplessAdvance.Store(false)
	}
	p.mu.Unlock()
	speaker.Unlock()
	p.closeAsync(oldNext)
}

// IsYTDLSeek reports whether the current track uses yt-dlp seek-by-restart.
func (p *Player) IsYTDLSeek() bool {
	p.mu.Lock()
	cur := p.current
	p.mu.Unlock()
	return cur != nil && cur.ytdlSeek
}
