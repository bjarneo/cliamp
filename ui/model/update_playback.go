package model

import (
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

func (m *Model) reconnectLabel() string {
	limit := streamRestarts
	if m.reconnect.ytdlLiveDrain {
		limit = ytdlLiveDrainRestarts
	}
	left := max(0, time.Until(m.reconnect.at))
	return fmt.Sprintf("Retry %d/%d in %ds", m.reconnect.attempts, limit, (left+time.Second-1)/time.Second)
}

func (m *Model) scheduleReconnect(now time.Time) {
	if !m.reconnect.at.IsZero() || m.reconnect.attempts >= streamRestarts {
		return
	}
	if m.reconnect.attempts == 0 && m.player.Seekable() {
		if t, _ := m.currentPlaybackTrack(); !m.currentPlaybackIsLive(t) {
			m.reconnect.position = max(0, int(m.player.Position().Seconds()))
		}
	}
	delay := time.Second << m.reconnect.attempts
	m.reconnect.at = now.Add(delay)
	m.reconnect.attempts++
	if err := m.player.StreamErr(); err != nil {
		m.reconnect.notice = fmt.Errorf("reconnecting in %s (cause: %v)", delay, err)
	} else {
		m.reconnect.notice = fmt.Errorf("reconnecting in %s", delay)
	}
	m.err = m.reconnect.notice
}

// handleSeekTick finishes an async seek. A newer target that arrived while
// the seek ran is committed next.
func (m *Model) handleSeekTick(msg seekTickMsg) tea.Cmd {
	// Async seek completed. A completion from a previous track says nothing
	// about the current one, so it must not clear its state or report on it.
	if msg.gen != m.seek.gen {
		return nil
	}
	m.seek.inFlight = false
	if m.seek.timer > 0 && len(m.seek.ipcJobs) > 0 {
		// A key replaced the in-flight target. Its timer starts the next
		// decoder, so this completion cannot settle the waiting calls.
		m.seek.pending = false
		return nil
	}
	if m.seek.pending {
		// Commit the newer target even when this seek failed: the failure
		// belongs to a position the user has already moved on from.
		if msg.resume {
			// The chained seek carries no resume marker, so spend it here
			// or a later restart seeks back to the resume position.
			m.resume.path = ""
			m.resume.secs = 0
		}
		// A newer target arrived while this seek was running; land on it
		// rather than reporting this now-stale position as final.
		return m.commitPendingSeek()
	}
	m.seek.pending = false
	// Only clear seekActive if no new seek keypresses arrived during loading.
	if m.seek.timer <= 0 {
		m.seek.active = false
	}
	// Grace period: suppress reconnect for a few ticks after seek completes.
	m.seek.grace = 10
	m.seek.graceFor = 0
	if msg.resume {
		// A failed resume must not be retried every time the track is opened
		// during this session. The original pipeline remains playable.
		m.resume.path = ""
		m.resume.secs = 0
	}
	if msg.err != nil {
		// A failed rewind plays on as the same play.
		m.finishIPCSeek(msg.err)
		m.seek.rewind = false
		if msg.resume {
			m.status.Warningf(statusTTLLong, "Couldn't resume this track; playing from the previous position: %s", msg.err)
		} else {
			m.status.Warningf(statusTTLMedium, "Seek failed; playback continues from the previous position: %s", msg.err)
		}
		return m.preloadNext()
	}
	if msg.resume {
		m.status.Showf(statusTTLDefault, "Resumed at %s", formatJumpClock(msg.target))
	}
	m.finishSeek()
	m.finishIPCSeek(nil)
	return m.preloadNext()
}

// handleYTDLUnpauseReconnect ends the seek state after a yt-dlp stream
// reconnects on unpause, and unpauses the track. A track that started since
// then owns the seek state, and a stop keeps the engine stopped.
func (m *Model) handleYTDLUnpauseReconnect(msg ytdlUnpauseReconnectMsg) {
	if msg.seekGen != m.seek.gen || msg.reconnectGen != m.seek.reconnectGen {
		return
	}
	m.seek.active = false
	m.seek.timer = 0
	m.seek.timerFor = 0
	m.seek.grace = 10
	m.seek.graceFor = 0
	if msg.gen != m.requests.stream {
		return
	}
	if msg.err != nil {
		m.err = msg.err
		return
	}
	m.err = nil
	if m.player.IsPaused() {
		m.togglePlayerPause()
	}
	m.pausedAt = time.Time{}
}

// handleStreamPlayed finishes the start of a stream. It retries a drained
// live stream, reports a failure or applies the resume position.
func (m *Model) handleStreamPlayed(msg streamPlayedMsg) tea.Cmd {
	track, idx := m.currentPlaybackTrack()
	if msg.gen != m.requests.stream || msg.path != track.Path {
		return nil
	}
	m.buffering = false
	if errors.Is(msg.err, player.ErrOutputLost) {
		m.stopOnLostOutput(msg.err)
		return nil
	}
	ytdlLiveDrain := m.reconnect.ytdlLiveDrain
	m.reconnect.ytdlLiveDrain = false
	if msg.err != nil {
		// The engine plays the track before this one until a start succeeds.
		// That audio must not play on under the name of the failed track.
		m.player.Stop()
	}
	if msg.err != nil && ytdlLiveDrain {
		// The drained live stream did not restart. The cause may be a
		// network outage or the end of the broadcast, so retry with
		// backoff before giving up on it and advancing.
		if m.reconnect.attempts < ytdlLiveDrainRestarts {
			m.scheduleReconnect(time.Now())
			m.reconnect.ytdlLiveDrain = true
			return nil
		}
		m.reconnect.attempts = 0
		return m.nextTrack()
	}
	if msg.err != nil && m.reconnect.attempts > 0 && !errors.Is(msg.err, playlist.ErrNeedsAuth) {
		if m.reconnect.attempts < streamRestarts {
			m.scheduleReconnect(time.Now())
			return nil
		}
		m.err = fmt.Errorf("stream lost. Press Space to retry: %w", msg.err)
		return nil
	}
	if errors.Is(msg.err, playlist.ErrNeedsAuth) {
		// The provider session went stale, for example after Spotify
		// revoked the refresh token. Ask for sign-in, not a raw error.
		m.provPane.signIn = true
		m.err = nil
		m.status.Warningf(statusTTLLong, "Sign-in required to play %s.", track.DisplayName())
		return nil
	}
	if msg.err != nil {
		if cmd, ok := m.refreshStationCmd(track, msg.err); ok {
			// The start goes on with the URL that the directory returns.
			m.buffering = true
			return cmd
		}
		applog.Warn("play %q: %v", msg.path, msg.err)
		// An unavailable YouTube video must not stall the queue. A live
		// station stays put so its reconnect can run.
		if playlist.IsYTDL(msg.path) && !m.currentPlaybackIsLive(track) && ytdlUnavailable(msg.err) {
			if _, ok := m.playlist.PeekNext(); ok {
				m.err = nil
				m.status.Warningf(statusTTLDefault, "Skipped %s", track.DisplayName())
				return m.nextTrack()
			}
		}
		m.err = msg.err
		// A local file is never gated, so m.err alone reports its failure.
		if idx >= 0 && !plainLocalPath(msg.path) {
			m.status.Errorf(statusTTLLong, "Couldn't play %s — track is gated, restricted, or unavailable.", track.DisplayName())
		}
		return nil
	}
	m.err = nil
	m.reconnect = reconnectState{}
	resumeCmd := m.applyResume()
	historyCmd := m.nowPlaying(track)
	// A local ffmpeg format starts here too, and its decoded duration can
	// fill the loaded playlist.
	backfillCmd := m.backfillLoadedPlaylistDuration(track)
	return tea.Batch(resumeCmd, historyCmd, m.preloadNext(), backfillCmd)
}

// refreshStationCmd starts a directory lookup for a radio station whose saved
// URL failed. It returns false when no provider can refresh the track, so the
// normal error path runs.
func (m *Model) refreshStationCmd(track playlist.Track, playErr error) (tea.Cmd, bool) {
	refresher, _ := findCapable(m, func(r provider.StationRefresher) bool {
		return r.CanRefreshStation(track)
	})
	if refresher == nil {
		return nil, false
	}
	path, gen := track.Path, m.requests.stream
	m.err = nil
	m.status.Activity("Station unavailable; checking the directory...", statusTTLLong)
	return func() tea.Msg {
		next, ok := refresher.RefreshStation(track)
		return stationRefreshedMsg{path: path, gen: gen, track: next, ok: ok, err: playErr}
	}, true
}

// handleStationRefreshed retries a failed radio favorite with the URL the
// directory now reports, or shows the original failure when it did not move.
func (m *Model) handleStationRefreshed(msg stationRefreshedMsg) tea.Cmd {
	track, _ := m.currentPlaybackTrack()
	if msg.gen != m.requests.stream || msg.path != track.Path {
		return nil
	}
	if msg.ok && msg.track.Path != "" && msg.track.Path != msg.path {
		m.replacePlaylistTrack(msg.path, msg.track)
		m.err = nil
		m.status.Activity("Station moved; reconnecting...", statusTTLLong)
		return m.playTrack(msg.track)
	}
	m.buffering = false
	m.err = msg.err
	applog.Warn("play %q: %v", msg.path, msg.err)
	m.status.Errorf(statusTTLLong, "Couldn't play %s — the station's stream is unavailable.", track.DisplayName())
	return nil
}

// replacePlaylistTrack swaps a failed favorite row for the refreshed station so
// next and previous use the new URL too. A detached playback context has no
// row to replace.
func (m *Model) replacePlaylistTrack(oldPath string, next playlist.Track) {
	if m.playlist == nil || oldPath == "" || oldPath == next.Path {
		return
	}
	for i, track := range m.playlist.Tracks() {
		if track.Path == oldPath {
			m.playlist.SetTrack(i, next)
		}
	}
}

// ytdlUnavailable reports a YouTube video that will not play. A transient
// yt-dlp failure stays on the track so the user can retry it.
func ytdlUnavailable(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "video unavailable") ||
		strings.Contains(msg, "private video") ||
		strings.Contains(msg, "this video has been removed")
}

// handleTrackSaved reports the result of a track save or download.
func (m *Model) handleTrackSaved(msg trackSavedMsg) {
	if msg.download {
		m.save.finishDownload()
	}
	switch {
	case msg.err == nil:
		m.status.Showf(statusTTLMedium, "Saved to %s", msg.path)
	case msg.download:
		m.status.Errorf(statusTTLMedium, "Download failed: %s", msg.err)
	default:
		m.status.Errorf(statusTTLShort, "Save failed: %s", msg.err)
	}
}
