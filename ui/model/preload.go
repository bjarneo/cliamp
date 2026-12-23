package model

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
)

// streamPreloadLeadTime is how far before the end of a stream we arm the
// gapless next pipeline. Opening the preload HTTP connection too early can
// cause the server to close the current stream (e.g., per-user concurrent
// stream limits on Navidrome), which makes the mp3 decoder error out and
// triggers a premature gapless transition. 3 seconds is short enough that
// most servers won't enforce a concurrency limit for such a brief overlap,
// and any resulting early skip is imperceptible (≤3 s from the true end).
const streamPreloadLeadTime = 3 * time.Second

// ytdlPreloadLeadTime is the lead time used for yt-dlp (YouTube/SoundCloud)
// URLs. These need longer because spinning up the yt-dlp | ffmpeg pipe chain
// takes 3-10 seconds, so we start preloading much earlier.
const ytdlPreloadLeadTime = 15 * time.Second

// preloadWait is how long the queue waits after the end of a track for a
// preload that is still on its way.
const preloadWait = 10 * time.Second

// rearmStalePreload drops a preload that no longer holds the next track and
// arms the next track at once. A preload that still holds it stays, so an
// edit below the next track opens no new stream. Nothing is armed while
// playback is stopped, a track still buffers or a paged load runs. Call it
// after any change that can alter which track plays next.
func (m *Model) rearmStalePreload() tea.Cmd {
	m.dropStalePreload()
	if !m.player.IsPlaying() || m.buffering || m.tracksPaging || m.preloading || m.player.HasPreload() {
		return nil
	}
	return m.preloadNext()
}

// preloadNext looks ahead in the playlist and preloads the next track for
// gapless transition. A track that gets no preload, because it failed or
// because the track has a stored position, is not retried until a new track
// starts; playback falls back to non-gapless for it.
//
// For HTTP streams with a known duration, preloading is deferred until the
// current track is within streamPreloadLeadTime of its end. This prevents the
// gapless streamer from having a live HTTP connection armed too early, which
// would cause the player to skip to the next track if the decoder signals EOF
// prematurely (e.g. a mis-estimated Content-Length from a transcoding server).
// When position has not yet reached the threshold, this function returns nil
// and the tick loop will retry on the next pass.
func (m *Model) preloadNext() tea.Cmd {
	// A welcome track plays once. Arming the next pipeline would let repeat
	// wrap a single-track queue into a gapless loop.
	if m.welcomePlaying() {
		return nil
	}
	next, ok := m.preloadTarget()
	if !ok || next.Path == m.preloadFailed || (m.preloading && m.preloadFor == next.Path) {
		return nil
	}
	isYTDL := playlist.IsYTDL(next.Path)
	// Preload yt-dlp tracks with the same lead-time deferral as HTTP streams.
	if isYTDL {
		pos, dur := m.cachedClock()
		if dur > 0 && m.playTime(dur-pos) > ytdlPreloadLeadTime {
			return nil
		}
		return m.armPreload(next)
	}
	if next.Stream || m.hasSourceResolver(next.Path) {
		// For streams, only arm gapless if we're within the lead-time window.
		// Without a known boundary, opening the next connection now can leave it
		// stale for the entire track or pause and turn one EOF into several skips.
		pos, dur := m.cachedClock()
		if dur <= 0 {
			return nil
		}
		if m.playTime(dur-pos) > streamPreloadLeadTime {
			// Too early — caller should retry from the tick loop.
			return nil
		}
	}
	return m.armPreload(next)
}

// armPreload opens next for a gapless switch, unless next has a stored
// position. A repeat of the track that plays starts at 0:00, so it needs no
// question for the position.
func (m *Model) armPreload(next playlist.Track) tea.Cmd {
	var storedAt func() time.Duration
	if current, _ := m.currentPlaybackTrack(); next.Path != current.Path {
		storedAt = m.storedPosition(next)
	}
	// Mark in-flight so the tick loop doesn't dispatch a second concurrent
	// preload before this goroutine has finished arming gapless.SetNext.
	m.preloading, m.preloadFor = true, next.Path
	return preloadStreamCmd(m.player, next.Path, next.Duration(), storedAt, nextRequest(&m.requests.preload), m.player.BeginPreload())
}

// playTime returns how long the active track takes to play d of its audio.
func (m *Model) playTime(d time.Duration) time.Duration {
	if speed := m.player.TrackSpeed(); speed > 0 {
		return time.Duration(float64(d) / speed)
	}
	return d
}

// preloadTarget returns the track the gapless pipeline should hold next. It is
// false when nothing should be armed: a live stream is playing, a feed row
// loads, the queue ends here, the next row is a feed, or the next yt-dlp track
// is the one already playing.
func (m *Model) preloadTarget() (playlist.Track, bool) {
	if m.feedRowLoads() {
		return playlist.Track{}, false // Its first episode plays next.
	}
	// Live streams do not have a track boundary. Preloading another station
	// would turn a transient EOF into a gapless switch instead of reconnecting
	// the station the user selected.
	current, currentIdx := m.currentPlaybackTrack()
	if currentIdx >= 0 && m.currentPlaybackIsLive(current) {
		return playlist.Track{}, false
	}
	// Arm the track that advanceToNext picks.
	var next playlist.Track
	var ok bool
	if m.playbackDetached {
		next, ok = m.playlist.PeekSelected()
	} else {
		next, ok = m.playlist.PeekNext()
	}
	if !ok || (playlist.IsYTDL(next.Path) && currentIdx >= 0 && next.Path == current.Path) {
		return playlist.Track{}, false
	}
	if next.Feed || playlist.IsFeed(next.Path) {
		// A feed has no audio. startTrack loads its episodes.
		return playlist.Track{}, false
	}
	return next, true
}

// welcomePlaying reports whether the one-shot first-launch welcome track is
// the track that plays now.
func (m *Model) welcomePlaying() bool {
	if m.welcomePath == "" {
		return false
	}
	current, idx := m.currentPlaybackTrack()
	return idx >= 0 && current.Path == m.welcomePath
}

// clearPreload discards any armed or in-flight preload and advances the
// preload generation so a cancelled preload cannot mark preloadFailed.
func (m *Model) clearPreload() {
	nextRequest(&m.requests.preload)
	m.preloading = false
	m.preloadFor = ""
	if m.player != nil {
		m.player.ClearPreload()
	}
}

// dropStalePreload discards an armed or in-flight preload that is no longer
// for the track that plays next, so a queue change can never play the old
// one. Update runs it after every message; the tick loop then arms the new
// next track.
func (m *Model) dropStalePreload() {
	if m.player == nil || m.playlist == nil || (!m.preloading && !m.player.HasPreload()) {
		return
	}
	if next, ok := m.preloadTarget(); ok && next.Path == m.preloadFor {
		return
	}
	m.clearPreload()
}
