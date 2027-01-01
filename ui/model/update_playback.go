package model

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/tracksave"
)

func (m *Model) reconnectLabel() string {
	if m.feedRowLoads() {
		return "Loading feed..."
	}
	if m.startPaused {
		return "Reconnects on resume"
	}
	left := max(0, time.Until(m.reconnect.at))
	return fmt.Sprintf("Retry %d/%d in %ds", m.reconnect.attempts, m.reconnect.limit(), (left+time.Second-1)/time.Second)
}

// scheduleReconnect plans the next restart of a stream that broke. It returns
// false when the stream has no restart left.
func (m *Model) scheduleReconnect(now time.Time) bool {
	if !m.reconnect.at.IsZero() {
		return true
	}
	// A failed restart stops the engine, so it says nothing new about the
	// position.
	if m.player.IsPlaying() {
		pos, length := m.player.PositionAndDuration()
		m.ensureRuntime().failedLength = length
		if pos >= m.reconnect.failedAt+streamRecovery {
			m.reconnect.attempts = 0
			m.failedRun = failedRun{}
		}
		track, _ := m.currentPlaybackTrack()
		m.reconnect.live = m.currentPlaybackIsLive(track)
		// The clock of a station starts at 0 with each connection, so each
		// connection counts on its own.
		if !m.reconnect.live && !m.lengthUnknown(track) {
			m.reconnect.failedAt = pos
			if pos = m.savedPosition(pos); m.player.Seekable() && pos > 0 {
				m.reconnect.position = int(pos.Seconds())
			}
		}
	}
	if m.reconnect.attempts >= m.reconnect.limit() {
		return false
	}
	delay := time.Second << m.reconnect.attempts
	m.reconnect.at = now.Add(delay)
	m.reconnect.attempts++
	m.reconnect.notice = fmt.Errorf("reconnecting in %s", delay)
	cause := m.restartCause()
	if cause != nil {
		m.reconnect.notice = fmt.Errorf("reconnecting in %s (cause: %w)", delay, cause)
	}
	m.err = m.reconnect.notice
	track, _ := m.currentPlaybackTrack()
	applog.Warn("play %q: %v", playlist.WithoutLogin(track.Path), m.reconnect.notice)
	return true
}

// restartCause returns why the stream broke, or why its last restart failed.
func (m *Model) restartCause() error {
	if err := m.player.StreamErr(); err != nil {
		return err
	}
	return m.startErr
}

// lengthUnknown reports a stream that can be a station without a live flag. The
// engine cannot seek in it, and nothing gives its length or its size.
func (m *Model) lengthUnknown(track playlist.Track) bool {
	_, size := m.player.StreamBytes()
	return size <= 0 && !m.player.Seekable() && m.player.Duration() <= 0 && track.Duration() <= 0
}

// streamLost ends the restarts of a stream that gives no more audio. A live
// station stays, so that Space can retry it. A video also stays when it fails
// to start with an error that the next video can hit too. The queue moves past
// any other track, and past a yt-dlp live stream that drained. While a feed row
// loads, it does none of this, because a stop and a skip drop the feed.
func (m *Model) streamLost(track playlist.Track, cause error) tea.Cmd {
	if m.feedRowLoads() {
		return nil
	}
	err := errors.New("stream lost")
	if cause != nil {
		err = fmt.Errorf("stream lost: %w", cause)
	}
	applog.Warn("play %q: %v", playlist.WithoutLogin(track.Path), err)
	// A restart that fails to start leaves the engine stopped.
	startFailed := !m.player.IsPlaying()
	stay := m.reconnect.live || startFailed && failsEachVideo(track.Path, cause)
	if stay && !m.reconnect.ytdlLiveDrain {
		m.stopFailedTrack(err)
		return nil
	}
	return m.skipFailedTrack(track, err)
}

// skipFailedTrack moves the queue past a track that does not play. When
// nothing else in the queue plays, playback stops and the queue goes back to
// the track that failed first. The queue stays while a feed row loads, because
// it already moved to the feed.
func (m *Model) skipFailedTrack(track playlist.Track, err error) tea.Cmd {
	if m.feedRowLoads() {
		return nil
	}
	run := m.failedRun
	run.auto = true
	if run.err == nil || run.revision != m.playlist.Revision() {
		before := m.playlist.Snapshot()
		run.err, run.before = err, &before
	}
	var next playlist.Track
	var ok bool
	// Only a row of the list can come up again. A play-next entry and a track
	// that a replace detached play once.
	if m.playbackDetached || m.playlist.CurrentIsQueued() {
		next, ok = m.advanceToNext(false)
	} else if run.count++; !m.queueRepeats(run.count) {
		next, ok = m.advanceToNext(false)
	}
	if !ok {
		m.playlist.Rewind(*run.before)
		m.normalizeQueueOverlay()
		m.plCursor = m.playlist.Index()
		m.adjustScroll()
		m.stopFailedTrack(run.err)
		return nil
	}
	m.status.Warning(m.failureText("Skipped %s: %s", track, streamFailure(err)), statusTTLDefault)
	m.leaveAtClock()
	m.player.Stop()
	m.clockFresh = false
	run.revision = m.playlist.Revision()
	m.failedRun = run
	return m.startTrack(next)
}

// queueRepeats reports whether the queue would only play tracks again that
// failed already, after failed rows in a row did not play.
func (m *Model) queueRepeats(failed int) bool {
	switch m.playlist.Repeat() {
	case playlist.RepeatOne:
		return m.playlist.QueueLen() == 0
	case playlist.RepeatAll:
		rows := m.playlist.Len()
		if m.playlist.Shuffled() {
			// The order changes at the wrap, so a pass can span 2 orders.
			rows *= 2
		}
		return failed >= rows
	}
	return false
}

// stopFailedTrack stops playback on a track that does not play and shows why.
func (m *Model) stopFailedTrack(err error) {
	m.stopPlayback()
	m.startErr = err
	m.err = fmt.Errorf("press Space to retry: %w", err)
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
	if msg.err == nil && !msg.resume {
		m.noteJump(msg.jump)
	}
	if msg.resume {
		// The hint is spent. A failed resume must not run again each time the
		// track is opened, and a newer target must not go back to it.
		m.resume.path = ""
		m.resume.secs = 0
	}
	if m.seek.timer > 0 {
		// A key replaced the target, so the player dropped this seek. The timer
		// starts the next one.
		m.seek.pending = false
		return nil
	}
	if m.seek.pending {
		// A newer target arrived while this seek was running. Land on it, also
		// when this seek failed: the failure belongs to a position the user has
		// already moved on from.
		return m.commitPendingSeek()
	}
	m.seek.active = false
	// Grace period: suppress reconnect for a few ticks after seek completes.
	m.seek.grace = 10
	m.seek.graceFor = 0
	// A failed seek leaves the old stream in place, and that plays on.
	m.finishUnpause()
	if msg.err != nil {
		// A failed rewind plays on as the same play.
		m.finishIPCSeek(msg.err)
		m.seek.rewind = false
		if errors.Is(msg.err, context.Canceled) {
			return m.preloadNext()
		}
		if msg.resume {
			track, _ := m.currentPlaybackTrack()
			applog.Warn("resume %q at %s: %v", playlist.WithoutLogin(track.Path), formatClock(msg.target), msg.err)
			m.status.Warningf(statusTTLLong, "Couldn't resume this track; playing from the previous position: %s", msg.err)
		} else {
			m.warnSeekFailed(msg.err)
		}
		return m.preloadNext()
	}
	if msg.resume {
		m.status.Showf(statusTTLDefault, "Resumed at %s", formatClock(msg.target))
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
		m.seek.unpause = false
		m.err = msg.err
		return
	}
	m.err = nil
	m.finishUnpause()
}

// finishUnpause ends the pause of a track whose stream had to restart first. A
// pause that came after the unpause stays.
func (m *Model) finishUnpause() {
	if !m.seek.unpause {
		return
	}
	m.seek.unpause = false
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
	if msg.err == nil && m.reconnect.attempts > 0 {
		// A restart that plays from the beginning is not a reconnect.
		_, msg.err = m.player.MissedStart()
	}
	m.startErr = msg.err
	if msg.err != nil {
		// The engine plays the track before this one until a start succeeds.
		// That audio must not play on under the name of the failed track.
		m.player.Stop()
	}
	if msg.err != nil && m.reconnect.attempts > 0 && !errors.Is(msg.err, playlist.ErrNeedsAuth) {
		// The stream did not restart. The cause may be a network outage or
		// the end of a live broadcast, so retry with backoff before giving
		// up on it.
		if m.scheduleReconnect(time.Now()) {
			return nil
		}
		return m.streamLost(track, msg.err)
	}
	if errors.Is(msg.err, playlist.ErrNeedsAuth) {
		// The provider session went stale, for example after Spotify
		// revoked the refresh token. Ask for sign-in, not a raw error.
		applog.Warn("play %q: %v", playlist.WithoutLogin(msg.path), msg.err)
		m.err = nil
		need := "Sign-in required"
		if source := m.uriSource(track.Path); m.isActiveProvider(source) {
			m.provPane.signIn = true
		} else if source != "" {
			// The pane shows another source, which keeps its list.
			need = "Sign in to " + source
		}
		m.status.Warningf(statusTTLLong, "%s to play %s.", need, track.DisplayName())
		return nil
	}
	if msg.err != nil {
		if cmd, ok := m.refreshStationCmd(track, msg.err); ok {
			// The start goes on with the URL that the directory returns.
			m.buffering = true
			return cmd
		}
		applog.Warn("play %q: %v", playlist.WithoutLogin(msg.path), msg.err)
		// An unavailable YouTube video must not stall the queue. A live
		// station stays put so its reconnect can run.
		gone := playlist.IsYTDL(msg.path) && !m.currentPlaybackIsLive(track) && ytdlUnavailable(msg.err)
		if gone || m.failedRun.auto && !failsEachVideo(msg.path, msg.err) {
			return m.skipFailedTrack(track, msg.err)
		}
		m.err = msg.err
		// For a file of the user, also one on an SSH host, m.err alone reports
		// the failure.
		ownFile := plainLocalPath(msg.path) && !m.isCustomStreamURI(msg.path) || strings.HasPrefix(msg.path, "ssh://")
		if idx >= 0 && !ownFile {
			m.status.Error(m.failureText("Couldn't play %s — %s.", track, streamFailure(msg.err)), statusTTLLong)
		}
		return nil
	}
	// The engine can start before this message, so a pause or a resume in that
	// time already changed it.
	if m.startPaused != m.player.IsPaused() {
		m.togglePlayerPause()
	}
	m.startPaused = false
	m.err = nil
	// The restarts still count, because a server can accept a start and then
	// send no audio. scheduleReconnect resets them after streamRecovery.
	m.reconnect.ytdlLiveDrain = false
	resumeCmd := m.applyResume()
	if resumeCmd == nil {
		m.noteStart(track, msg.start)
	}
	historyCmd := m.nowPlaying(track)
	// A local ffmpeg format starts here too, and its decoded duration can
	// fill the loaded playlist.
	backfillCmd := m.backfillLoadedPlaylistDuration(track)
	return tea.Batch(resumeCmd, historyCmd, m.preloadNext(), backfillCmd)
}

// failureText fills format with the name of track and the reason why it does
// not play. The status line has 1 row, so a long name makes room for the reason.
func (m *Model) failureText(format string, track playlist.Track, reason string) string {
	const label, shortest = len("WARN: "), 20
	room := m.layout.panelWidth - label - lipgloss.Width(fmt.Sprintf(format, "", reason))
	return fmt.Sprintf(format, truncate(track.DisplayName(), max(room, shortest)), reason)
}

// ytdlErrorPrefix is the part of a yt-dlp error that names the site and the ID.
var ytdlErrorPrefix = regexp.MustCompile(`^yt-dlp: \[[^\]]+\] \S+: `)

// streamFailure returns the reason that the status line gives for a stream that
// does not play. m.err holds the complete error.
func streamFailure(err error) string {
	if e, ok := errors.AsType[net.Error](err); ok && e.Timeout() {
		return "the server did not answer in time"
	}
	if e, ok := errors.AsType[*player.BufferError](err); ok {
		return e.Error() // It names the full disk.
	}
	if e, ok := errors.AsType[*playlist.StepError](err); ok {
		return e.Reason // Only the error line has room for the command.
	}
	return strings.TrimSuffix(ytdlErrorPrefix.ReplaceAllString(rootCause(err), ""), ".")
}

// rootCause returns the text of the innermost error. The errors around it name
// the steps that led to it. The exit status of a process names no cause, so the
// error around it counts.
func rootCause(err error) string {
	for next := err; next != nil; next = errors.Unwrap(next) {
		if _, ok := next.(*exec.ExitError); ok && next != err {
			break
		}
		err = next
	}
	return err.Error()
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
	moved := msg.ok && msg.track.Path != "" && msg.track.Path != msg.path
	if moved {
		m.replacePlaylistTrack(msg.path, msg.track)
	}
	if m.feedRowLoads() {
		m.buffering = false // The feed plays next, and a start drops it.
		return nil
	}
	if moved {
		m.err = nil
		m.status.Activity("Station moved; reconnecting...", statusTTLLong)
		detached := m.playbackDetached
		cmd := m.startTrack(msg.track)
		m.playbackDetached = detached // the same station, also outside the queue
		return cmd
	}
	m.buffering = false
	applog.Warn("play %q: %v", playlist.WithoutLogin(msg.path), msg.err)
	if m.failedRun.auto {
		return m.skipFailedTrack(track, msg.err)
	}
	m.err = msg.err
	m.status.Error(m.failureText("Couldn't play %s — %s.", track, "the station's stream is unavailable"), statusTTLLong)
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

// failsEachVideo reports a yt-dlp start error that says nothing about the
// video, such as a sign-in check or a missing yt-dlp. The queue must not run
// through its videos for it.
func failsEachVideo(path string, err error) bool {
	return playlist.IsYTDL(path) && !ytdlUnavailable(err)
}

// ytdlTrackErrors are parts of the yt-dlp errors that name a fault of this one
// track, in lower case. The other tracks of the queue can still play.
var ytdlTrackErrors = []string{
	"video unavailable",
	"private video",
	"this video has been removed",
	"in your country",
	"geo restriction",
	"members-only",
	"music premium members",
	"requires payment",
	"confirm your age",
	"live event will begin",
	"premieres in",
	"drm protected",
	"track not found",
	"http error 404",
}

// ytdlUnavailable reports a yt-dlp track that will not play. A transient
// yt-dlp failure stays on the track so the user can retry it.
func ytdlUnavailable(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return slices.ContainsFunc(ytdlTrackErrors, func(part string) bool {
		return strings.Contains(msg, part)
	})
}

// handleTrackSaved reports the result of a track save or download.
func (m *Model) handleTrackSaved(msg trackSavedMsg) {
	if msg.download {
		m.save.finishDownload()
	}
	switch {
	case msg.err == nil:
		m.status.Showf(statusTTLMedium, "Saved to %s", msg.path)
	case errors.Is(msg.err, tracksave.ErrSaving):
		m.status.Warning(msg.err.Error(), statusTTLShort)
	case msg.download:
		m.status.Errorf(statusTTLMedium, "Download failed: %s", msg.err)
	default:
		m.status.Errorf(statusTTLShort, "Save failed: %s", msg.err)
	}
}
