package model

import (
	"math"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/ui"
)

// seekDebounceTicks is how many ticks to wait after the last seek keypress
// before actually executing the yt-dlp seek (restart).
const seekDebounceTicks = 8 // 400 ms, in units of ui.TickFast

// seekTickMsg fires when an async seek completes.
type seekTickMsg struct {
	err    error
	resume bool
	target time.Duration
	jump   time.Duration // how far the seek moved the position
	gen    uint64
}

// ytdlUnpauseReconnectMsg reports a yt-dlp reconnect on unpause. gen holds
// the stream generation and seekGen holds the seek generation at its start.
type ytdlUnpauseReconnectMsg struct {
	err          error
	gen          uint64
	seekGen      uint64
	reconnectGen uint64
}

// doSeek handles a seek keypress. Seeks that wait for a decoder accumulate into
// one target. Those of a stream also debounce.
func (m *Model) doSeek(d time.Duration) tea.Cmd {
	if !m.seeksStream() {
		// A local file answers fast, so the first press seeks at once. The
		// presses of a held key add up while that seek runs.
		return m.seekRelative(d, 0)
	}
	return m.seekRelative(d, seekDebounceTicks)
}

func (m *Model) seekRelative(d time.Duration, debounceTicks int) tea.Cmd {
	cmd, err := m.trySeekRelative(d, debounceTicks)
	m.warnSeekFailed(err)
	return cmd
}

func (m *Model) trySeekRelative(d time.Duration, debounceTicks int) (tea.Cmd, error) {
	if m.buffering {
		return nil, nil // The player still holds the track before this one.
	}
	if !m.needsDebouncedSeek() {
		return nil, m.seekInPlace(d)
	}

	// A pending or running seek has not moved Position yet, so build on its
	// target or back-to-back relative seeks overwrite each other.
	target := m.player.Position()
	if m.seek.active {
		target = m.seek.targetPos
	}
	if d > 0 && target > math.MaxInt64-d {
		return m.queueSeekTarget(math.MaxInt64, debounceTicks), nil
	}
	return m.queueSeekTarget(target+d, debounceTicks), nil
}

// needsDebouncedSeek reports whether a seek waits for a decoder, making a burst
// of keypresses worth summing into one. Such a seek is too slow for the event
// loop, also in a local file: ffmpeg decodes some of them, and a disk or a
// network share can be slow.
func (m *Model) needsDebouncedSeek() bool {
	return m.seeksStream() || m.player.SeekWaits()
}

// seeksStream reports whether a stream plays that can seek. A provider URI that
// the player resolves at play time is a stream, also when an older favorites,
// history or playlist file reloaded it without the stream flag.
func (m *Model) seeksStream() bool {
	if m.player.IsYTDLSeek() {
		return true
	}
	track, _ := m.currentPlaybackTrack()
	return (track.Stream || m.hasSourceResolver(track.Path)) && m.player.Seekable()
}

func (m *Model) seekAbsolute(target time.Duration) tea.Cmd {
	cmd, err := m.trySeekAbsolute(target)
	m.warnSeekFailed(err)
	return cmd
}

// warnSeekFailed shows why a seek failed. A nil err shows nothing.
func (m *Model) warnSeekFailed(err error) {
	if err != nil {
		m.status.Warningf(statusTTLMedium, "Seek failed; playback continues from the previous position: %s", err)
	}
}

// trySeekAbsolute is seekAbsolute that also returns the error of an in-place
// seek. A seek that restarts a decoder runs in the returned Cmd and reports
// its error through seekTickMsg.
func (m *Model) trySeekAbsolute(target time.Duration) (tea.Cmd, error) {
	if m.buffering {
		return nil, nil // The player still holds the track before this one.
	}
	if !m.needsDebouncedSeek() {
		return nil, m.seekInPlace(target - m.player.Position())
	}
	return m.queueSeekTarget(target, 0), nil
}

// maxSeekOffset is 146 years. A player can add it to each position without an
// overflow, which would move to the start of the track.
const maxSeekOffset = math.MaxInt64 / 2

func (m *Model) seekInPlace(delta time.Duration) error {
	from := m.player.Position()
	if err := m.player.Seek(min(delta, maxSeekOffset)); err != nil {
		return err
	}
	m.noteJump(m.player.Position() - from)
	if m.preloading || m.player.HasPreload() {
		m.clearPreload()
	}
	m.finishSeek()
	return nil
}

func (m *Model) queueSeekTarget(target time.Duration, debounceTicks int) tea.Cmd {
	m.seek.active = true
	m.seek.reconnectGen++
	m.seek.targetPos = m.clampPosition(target)

	if m.player.IsYTDLSeek() {
		m.player.CancelSeekYTDL()
	} else if m.seek.inFlight {
		m.player.CancelSeek()
	}

	if debounceTicks > 0 {
		m.seek.timer = debounceTicks
		m.seek.timerFor = 0
		return nil
	}

	m.seek.timer = 0
	m.seek.timerFor = 0
	return m.commitPendingSeek()
}

// noteJump notes that a seek of the listener moved the track by d, so that
// maybeScrobble counts only what played. A rewind with previous ends the play at
// rewindAt, so a seek that lands after it does not count for that play.
func (m *Model) noteJump(d time.Duration) {
	if !m.seek.rewind {
		m.ensureRuntime().jumped += d
	}
}

// finishSeek tells the media controls and plugins that a seek landed. The
// media controls get the new state before the MPRIS Seeked signal, also for
// a seek within the same second, so a client that reads Position on the
// signal sees the new value. A rewind with previous that lands reports the
// play before it and starts a replay, which can scrobble again.
func (m *Model) finishSeek() {
	m.seek.revision++
	m.missedStart = 0
	if m.seek.rewind {
		m.seek.rewind = false
		m.leaveTrack(m.seek.rewindAt, m.seek.rewindDur)
		m.playingTrackLeft = false
		// The replay starts at 0:00. A newer seek can replace the target of the
		// rewind, and it then skips the part before its own target.
		m.ensureRuntime().jumped = m.player.Position()
	}
	m.ensureRuntime().rewound = m.player.Position() <= 0
	if m.notice != nil {
		m.notice.sent = false
	}
	m.notifyPlaybackChange()
	if m.notifier != nil {
		m.notifier.Seeked(m.player.Position())
	}
	m.emitPlugin(plugin.EventPlayerSeek, map[string]any{
		"position": m.player.Position().Seconds(),
		"duration": playlist.KnownDuration(m.player.Duration()).Seconds(),
	})
}

// commitPendingSeek starts the seek to the pending target. Only one such seek
// runs at a time: overlapping decoder restarts prepare their replacements
// against the same pipeline state, so the first to commit makes the others
// no-ops and the newest target would be silently lost. A target that arrives
// while a seek runs is committed when that seek reports back.
func (m *Model) commitPendingSeek() tea.Cmd {
	if m.seek.inFlight {
		m.seek.pending = true
		return nil
	}
	m.seek.inFlight = true
	m.seek.pending = false
	return m.seekCmd(m.seek.targetPos, false)
}

// seekCmd performs the decoder-restarting seek to target asynchronously.
// Position and pipeline kind are read inside the command so playback progress
// and track changes between queueing and execution are respected.
func (m *Model) seekCmd(target time.Duration, resume bool) tea.Cmd {
	p := m.player
	gen := m.seek.gen
	return func() tea.Msg {
		from := p.Position()
		var err error
		if p.IsYTDLSeek() {
			err = p.SeekYTDL(target - from)
		} else {
			err = p.Seek(target - from)
		}
		return seekTickMsg{err: err, resume: resume, target: target, jump: p.Position() - from, gen: gen}
	}
}

// resetSeek drops a seek that waits for its debounce or still runs, for a
// new track or a stop. The seek generation moves on, so a seek that lands
// later is ignored.
func (m *Model) resetSeek() {
	if m.seek.inFlight {
		m.player.CancelSeek()
	}
	m.abandonIPCSeek()
	m.seek.active = false
	m.seek.inFlight = false
	m.seek.pending = false
	m.seek.unpause = false
	m.seek.gen++
	m.seek.reconnectGen++
	m.seek.timer = 0
	m.seek.timerFor = 0
	m.seek.grace = 0
	m.seek.graceFor = 0
	m.seek.rewind = false
}

func (m *Model) clampPosition(pos time.Duration) time.Duration {
	if pos < 0 {
		return 0
	}
	dur := m.player.Duration()
	if dur > 0 && pos >= dur {
		return max(0, dur-time.Second)
	}
	return min(pos, maxSeekOffset)
}

// tickSeek is called from the main tick loop. It advances the debounce timer with elapsed
// time and runs the yt-dlp seek when the countdown reaches zero.
func (m *Model) tickSeek(dt time.Duration) tea.Cmd {
	if !m.seek.active || m.seek.timer <= 0 {
		m.seek.timerFor = 0
		return nil
	}
	if advanceTickUnits(&m.seek.timer, &m.seek.timerFor, dt, ui.TickFast) == 0 || m.seek.timer > 0 {
		return nil
	}

	// Timer expired — fire the seek to the target position.
	return m.commitPendingSeek()
}
