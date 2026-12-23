package model

import (
	"errors"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/ui"
)

type tickMsg time.Time
type autoPlayMsg struct{}

// spinnerTickMsg redraws the view so that a loading spinner advances. It runs
// beside the main tick, which can still wait up to ui.TickIdle when a load
// starts.
type spinnerTickMsg struct{}

func spinnerTickCmd() tea.Cmd {
	return teaTick(spinnerInterval, func(time.Time) tea.Msg { return spinnerTickMsg{} })
}

var teaTick = tea.Tick

func tickCmd() tea.Cmd {
	return tickCmdAt(ui.TickFast)
}

func tickCmdAt(d time.Duration) tea.Cmd {
	return teaTick(d, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func (m Model) visualizerVisible() bool {
	if m.simplified || m.vis == nil || m.vis.Mode == ui.VisNone || m.vis.Rows <= 0 || m.vis.Cols <= 0 || m.layout.tooSmall() {
		return false
	}
	if m.fullVis {
		return true
	}
	return m.layout.visualizerRows > 0 && !m.usesContentFirstLayout()
}

func (m *Model) visualizerPlaying() bool {
	return m.player != nil && m.visualizerVisible() &&
		m.player.IsPlaying() && !m.player.IsPaused()
}

// visualizerPaused reports whether the visible visualizer gets no sound,
// because playback is paused or stopped. It then eases to rest.
func (m *Model) visualizerPaused() bool {
	return m.player != nil && m.visualizerVisible() && !m.visualizerPlaying()
}

// visualizerSettlingPaused reports whether playback is paused or stopped and
// the visualizer still has spectrum content easing to zero. While true the tick
// stays above the idle cadence so the bars fall; once settled the model can
// return to the fully-idle cadence.
func (m *Model) visualizerSettlingPaused() bool {
	return !m.headless && m.visualizerPaused() && m.vis.PausedDecayPending(m.visualizerMetaContext())
}

// visualizerMetaContext builds a zero-allocation tick context for cadence and
// decay checks that do not run FFT analysis or sample reads.
func (m *Model) visualizerMetaContext() ui.VisTickContext {
	return ui.VisTickContext{
		Playing: m.visualizerPlaying(),
		Paused:  m.visualizerPaused(),
	}
}

func (m *Model) visualizerTickContext(now time.Time) ui.VisTickContext {
	sampled := false
	samplesRead := 0
	sampledSize := 0
	var scratch *visTickScratch
	if m.caches != nil {
		scratch = &m.caches.visTick
	}
	if scratch == nil {
		scratch = &visTickScratch{}
	} else {
		scratch.reset()
	}

	return ui.VisTickContext{
		Now:     now,
		Playing: m.visualizerPlaying(),
		Paused:  m.visualizerPaused(),
		StereoSamplesInto: func(dst [][2]float64) int {
			if m.player == nil || m.vis == nil || m.vis.Mode == ui.VisNone {
				return 0
			}
			n := m.player.StereoSamplesInto(dst)
			gain := 1.0
			if m.visVolumeLinked && m.player.Muted() {
				clear(dst[:n])
				return n
			}
			if m.visVolumeLinked {
				gain = math.Pow(10, m.player.Volume()/20)
			}
			mono := m.player.Mono()
			if gain == 1.0 && !mono {
				return n
			}
			for i := range n {
				if mono {
					mixed := (dst[i][0] + dst[i][1]) / 2
					dst[i] = [2]float64{mixed, mixed}
				}
				dst[i][0] *= gain
				dst[i][1] *= gain
			}
			return n
		},
		Analyze: func(spec ui.VisAnalysisSpec) []float64 {
			spec = ui.NormalizeAnalysisSpec(spec)
			if m.player == nil || m.vis == nil || m.vis.Mode == ui.VisNone {
				return nil
			}
			if bands, ok := scratch.get(spec); ok {
				return bands
			}
			if !m.visualizerPlaying() || (m.visVolumeLinked && m.player.Muted()) {
				// Paused or stopped playback yields no new samples; feed
				// silence so spectrum content eases down to rest instead of
				// freezing on the last played frame held in the audio tap.
				bands := m.vis.Analyze(nil, spec)
				scratch.put(spec, bands)
				return bands
			}
			buf := m.vis.EnsureSampleBuf(spec.FFTSize)
			if !sampled || spec.FFTSize > sampledSize {
				if spec.Tap == ui.VisTapAudible {
					samplesRead = m.player.WaveformSamplesInto(buf)
				} else {
					samplesRead = m.player.SamplesInto(buf)
				}
				if m.visVolumeLinked {
					gain := math.Pow(10, m.player.Volume()/20)
					if gain != 1.0 {
						for i := range samplesRead {
							buf[i] *= gain
						}
					}
				}
				sampled = true
				sampledSize = spec.FFTSize
			}
			start := max(0, samplesRead-spec.FFTSize)
			bands := m.vis.Analyze(buf[start:samplesRead], spec)
			scratch.put(spec, bands)
			return bands
		},
	}
}

func (m *Model) tickDelta(now time.Time) time.Duration {
	dt := m.tickInterval()
	if !now.IsZero() && !m.lastTickAt.IsZero() {
		dt = now.Sub(m.lastTickAt)
	}
	if dt <= 0 {
		dt = ui.TickFast
	}
	if !now.IsZero() {
		m.lastTickAt = now
	}
	return dt
}

func advanceTickUnits(counter *int, elapsed *time.Duration, dt, quantum time.Duration) int {
	if *counter <= 0 {
		*elapsed = 0
		return 0
	}
	*elapsed += dt
	if *elapsed < quantum {
		return 0
	}
	steps := min(int(*elapsed/quantum), *counter)
	*counter -= steps
	if *counter == 0 {
		*elapsed = 0
		return steps
	}
	*elapsed -= time.Duration(steps) * quantum
	return steps
}

func (m *Model) tickInterval() time.Duration {
	if m.termTitle.introActive {
		return ui.TickFast
	}
	// Fully idle: stopped or paused with nothing self-animating. Drop to the
	// idle cadence so the CPU can sit in a low P-state between user actions.
	// Bubbletea still wakes immediately on key / IPC / MPRIS / plugin events.
	if m.isFullyIdle() {
		return ui.TickIdle
	}
	d := ui.TickSlow
	if m.visualizerVisible() {
		d = m.vis.TickInterval(m.visualizerMetaContext())
	}
	if m.spinnerVisible() {
		d = min(d, spinnerInterval)
	}
	// Keep the seek bar / time counter smooth while audio is playing, even
	// when the visualizer driver wants a slow cadence (VisNone, classic peak
	// idle, etc.). Paused and stopped playback keep the slower cadence to
	// save CPU.
	if !m.buffering && m.player != nil &&
		m.player.IsPlaying() && !m.player.IsPaused() {
		if m.lowPower {
			return ui.TickLowPowerPlaying
		}
		if m.visualizerVisible() && m.vis.UsesRawSamples() {
			return ui.TickRawSample
		}
		if m.visualizerVisible() && m.vis.DriverOwnsCadence() {
			return min(d, ui.TickFast)
		}
		return ui.TickFast
	}
	// Visualizer content still easing to rest: run at the fast cadence
	// so the bars fall smoothly instead of in ~5 fps steps, then drop to idle
	// once the content has settled.
	if m.visualizerSettlingPaused() {
		return ui.TickFast
	}
	return max(d, ui.TickFast)
}

// isFullyIdle reports whether the model has nothing changing on its own.
// When true, the tick can run at ui.TickIdle since any state change will
// arrive as an explicit message (key press, IPC, MPRIS, plugin send).
func (m *Model) isFullyIdle() bool {
	if m.player == nil {
		return false
	}
	if m.player.IsPlaying() && !m.player.IsPaused() {
		return false
	}
	if m.visualizerSettlingPaused() {
		return false
	}
	if m.buffering || m.termTitle.introActive || m.spinnerVisible() {
		return false
	}
	if !m.status.expiresAt.IsZero() || len(m.logLines) > 0 {
		return false
	}
	if !m.reconnect.at.IsZero() && !m.startPaused {
		return false
	}
	if m.seek.active || m.seek.timer > 0 || m.seek.grace > 0 || m.speedSaveAfter > 0 || m.eqSaveAfter > 0 {
		return false
	}
	return true
}

// spinnerVisible reports whether a loading spinner is on the screen. The tick
// then redraws at least every spinnerInterval so that the frames advance.
func (m *Model) spinnerVisible() bool {
	if m.headless {
		return false
	}
	return m.provPane.loading || m.provSearch.loading || m.catalogBatch.loading || m.feedLoading ||
		(m.lyrics.visible && m.lyrics.loading) ||
		(m.netSearch.active && m.netSearch.loading) ||
		(m.searchOverlay.visible && (m.searchOverlay.loading || m.searchOverlay.albumLoading)) ||
		(m.navBrowser.visible && (m.navBrowser.loading || m.navBrowser.albumLoading)) ||
		(m.devicePicker.visible && m.devicePicker.loading) ||
		(m.fileBrowser.visible && m.fileBrowser.loading != "") ||
		(m.subs.visible && m.subs.loading)
}

func (m *Model) tickVisualizer(now time.Time) {
	if m.vis == nil {
		return
	}
	if !m.visualizerVisible() {
		m.vis.Suspend()
		return
	}
	ctx := m.visualizerTickContext(now)
	m.vis.Tick(ctx)
	if m.pluginMgr != nil {
		m.pluginMgr.Analyze(ctx, m.vis.ModeName())
	}
	var slotVis *slotVisualizers
	var pc *paneCache
	if m.caches != nil {
		slotVis = m.caches.slotVis
		pc = m.caches.pane
	}
	if m.panes != nil {
		gen := m.panes.Generation()
		if !m.panePruned || m.lastPrunedPaneGen != gen {
			active := m.panes.List()
			if slotVis != nil {
				slotVis.prune(active)
			}
			if pc != nil {
				pc.prune(active)
			}
			m.lastPrunedPaneGen = gen
			m.panePruned = true
		}
		if slotVis != nil {
			slotVis.tickAll(ctx, m.vis.WaveSamples())
		}
	} else if slotVis != nil {
		slotVis.tickAll(ctx, m.vis.WaveSamples())
	}
}

func (m Model) refreshVisualizerIfPending() {
	if m.vis == nil {
		return
	}
	if !m.visualizerVisible() {
		m.vis.Suspend()
		return
	}
	if !m.vis.ConsumeRefresh() {
		return
	}
	m.tickVisualizer(time.Now())
}

func (m Model) maybeRequestVisualizerRefresh(msg tea.Msg, wasScreen topLevelScreen, wasVisible bool, wasMode ui.VisMode, wasPlaying, wasPaused bool) {
	if m.vis == nil {
		return
	}
	if _, ok := msg.(tickMsg); ok {
		return
	}
	screen := m.activeScreen()
	if !m.visualizerVisible() {
		m.vis.Suspend()
		return
	}

	playing := false
	paused := false
	if m.player != nil {
		playing = m.player.IsPlaying()
		paused = m.player.IsPaused()
	}
	if paused {
		m.vis.Suspend()
		return
	}

	if !wasVisible ||
		wasScreen != screen ||
		wasMode != m.vis.Mode ||
		(!wasPlaying && playing) ||
		(wasPaused && !paused) {
		m.vis.RequestRefresh()
	}
}

// handleTick samples the player, runs the timed jobs, advances past a
// finished track and schedules the next tick.
func (m *Model) handleTick(msg tickMsg) tea.Cmd {
	now := time.Time(msg)
	dt := m.tickDelta(now)
	gaplessCmd, gaplessAdvanced := m.followGapless()
	if m.expireSleep(now) {
		return tea.Batch(gaplessCmd, tickCmdAt(m.tickInterval()))
	}

	m.tickSampleClock()
	if !m.headless {
		m.tickVisualizer(now)
	}
	var cmds []tea.Cmd
	if gaplessCmd != nil {
		cmds = append(cmds, gaplessCmd)
	}
	// Process debounced yt-dlp seek.
	if cmd := m.tickSeek(dt); cmd != nil {
		cmds = append(cmds, cmd)
	}
	m.tickExpire(now, dt)
	if cmd := m.tickStreamHealth(now); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := m.tickStreamTitle(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if !m.headless {
		m.tickNetwork(dt)
	}
	if playCmd, restarted := m.tickReconnect(now); restarted {
		// Preserve any seek/lyric commands already queued this tick
		// rather than dropping them on the early return.
		return tea.Batch(append(cmds, playCmd, tickCmdAt(ui.TickFast))...)
	}
	m.tickProgressReport(now)
	m.tickResumeSave(now)
	if !gaplessAdvanced {
		if cmd := m.tickDrain(now); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	if !m.headless {
		m.advanceTitleScroll(now)
	}
	if cmd := m.tickPreloadRetry(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if !m.headless {
		m.advanceTerminalTitle()
	}
	nextTick := tickCmdAt(m.tickInterval())
	if len(cmds) == 0 {
		return nextTick
	}
	cmds = append(cmds, nextTick)
	return tea.Batch(cmds...)
}

// playbackClock returns the position and duration of the track that plays.
// While a track buffers, the engine still holds the old pipeline, so the
// position is 0 and the duration comes from the track metadata. The TUI
// clock, the media controls and the runtime state all use this rule.
func (m *Model) playbackClock() (time.Duration, time.Duration) {
	if m.buffering {
		track, _ := m.currentPlaybackTrack()
		return 0, track.Duration()
	}
	return m.player.PositionAndDuration()
}

func (m *Model) cachedClock() (time.Duration, time.Duration) {
	if m.clockFresh && !m.buffering && !m.seek.active {
		return m.cachedPos, m.cachedDur
	}
	pos, dur := m.playbackClock()
	if !m.buffering && !m.seek.active {
		m.cachedPos = pos
		m.cachedDur = dur
		if m.player != nil {
			m.cachedSeekable = m.player.Seekable()
			m.cachedStreamErr = m.player.StreamErr()
		} else {
			m.cachedSeekable = false
			m.cachedStreamErr = nil
		}
		m.clockFresh = true
	}
	return pos, dur
}

func (m Model) playerSeekable() bool {
	if m.clockFresh {
		return m.cachedSeekable
	}
	return m.player != nil && m.player.Seekable()
}

func (m Model) playerStreamErr() error {
	if m.clockFresh {
		return m.cachedStreamErr
	}
	if m.player == nil {
		return nil
	}
	return m.player.StreamErr()
}

// tickSampleClock caches the position, duration, seekable flag, and stream
// error once per tick so View and post-update checks avoid extra player locks.
func (m *Model) tickSampleClock() {
	if m.player == nil {
		m.cachedPos, m.cachedDur = 0, 0
		m.cachedSeekable = false
		m.cachedStreamErr = nil
		m.clockFresh = true
		return
	}
	m.cachedSeekable = m.player.Seekable()
	m.cachedStreamErr = m.player.StreamErr()
	if m.buffering {
		m.cachedPos, m.cachedDur = m.playbackClock()
		m.clockFresh = true
		return
	}
	if m.seek.active {
		m.cachedPos = m.seek.targetPos
		m.cachedDur = m.player.Duration()
		m.clockFresh = true
		return
	}
	m.cachedPos, m.cachedDur = m.player.PositionAndDuration()
	// Piped SSH streams report 0 duration. Use the metadata duration instead.
	if m.cachedDur == 0 {
		if track, _ := m.currentPlaybackTrack(); track.KnownDurationSecs() > 0 && strings.HasPrefix(track.Path, "ssh://") {
			m.cachedDur = track.Duration()
		}
	}
	m.clockFresh = true
}

// tickExpire ends the timed states: the status message, old log lines, the
// debounced speed and EQ saves, a pending jump seek and the seek grace.
func (m *Model) tickExpire(now time.Time, dt time.Duration) {
	// Expire temporary status messages.
	wasStatus := m.status.text != ""
	if !m.status.expiresAt.IsZero() && !now.Before(m.status.expiresAt) {
		m.status.Clear()
	}
	// Drain app log buffer and expire old entries.
	wasLogs := len(m.logLines)
	m.tickLogLines(now)
	if (wasStatus && m.status.text == "") || len(m.logLines) != wasLogs {
		m.applyHeightMode()
		m.adjustScroll()
	}
	m.tickPendingSpeedSave(dt)
	m.tickPendingEQSave(dt)
	if m.pendingSeekActive && !m.pendingSeekExpiresAt.IsZero() && !now.Before(m.pendingSeekExpiresAt) {
		m.pendingSeekActive = false
		m.pendingSeekExpiresAt = time.Time{}
	}
	if m.pendingRatingActive && !m.pendingRatingExpiresAt.IsZero() && !now.Before(m.pendingRatingExpiresAt) {
		m.pendingRatingActive = false
		m.pendingRatingExpiresAt = time.Time{}
	}
	// Decrement seek grace period.
	advanceTickUnits(&m.seek.grace, &m.seek.graceFor, dt, ui.TickFast)
}

// tickStreamHealth surfaces stream errors, such as a dropped connection, and
// schedules a reconnect for streams. When no restart is left, it returns the
// command that starts the next track. It stays quiet during a yt-dlp seek and
// its grace period, because killing the old pipeline triggers a transient
// error that can persist for a few ticks. It also stays quiet in a pause,
// because a restart plays, and while a feed row loads, because its episode plays
// next. A lost audio output stops playback, and a stream that does not fit on
// the disk gets no restart.
func (m *Model) tickStreamHealth(now time.Time) tea.Cmd {
	err := m.playerStreamErr()
	if errors.Is(err, player.ErrOutputLost) {
		// The player refuses a start that still runs, and handleStreamPlayed
		// then reports the loss.
		if m.player.IsPlaying() && !m.buffering {
			m.stopOnLostOutput(err)
		}
		return nil
	}
	if err == nil || m.player.IsPaused() || m.seek.active || m.seek.grace != 0 || m.startPending() || m.feedRowLoads() {
		return nil
	}
	track, idx := m.currentPlaybackTrack()
	if idx < 0 || !reconnects(track) {
		m.err = err
		return nil
	}
	if _, ok := errors.AsType[*player.BufferError](err); ok {
		applog.Warn("play %q: %v", playlist.WithoutLogin(track.Path), err)
		if m.player.Position() >= m.reconnect.failedAt+streamRecovery {
			// The track played, so the tracks that failed before it do not count.
			m.failedRun = failedRun{}
		}
		return m.skipFailedTrack(track, err)
	}
	if m.brokeAtItsEnd(track) || m.scheduleReconnect(now) {
		return nil
	}
	return m.streamLost(track, err)
}

// brokeAtItsEnd reports whether a stream that broke gave all but its last
// moment. It then counts as played, and tickDrain goes on with the queue.
func (m *Model) brokeAtItsEnd(track playlist.Track) bool {
	if !m.player.Drained() || m.currentPlaybackIsLive(track) {
		return false
	}
	pos, dur := m.player.PositionAndDuration()
	if dur <= 0 {
		dur = track.Duration()
	}
	if dur <= 0 && playlist.IsYTDL(track.Path) {
		// As in the player: yt-dlp can also exit with an error after it sent
		// all the audio. A restart would play the page from 0:00.
		return pos > 0
	}
	return player.FailedAtEnd(pos, dur)
}

// reconnects reports whether a track that fails while it plays connects again.
// A local file fails at the same place each time, so it does not.
func reconnects(track playlist.Track) bool {
	return track.Stream || playlist.IsYouTubeURL(track.Path) || playlist.IsYTDL(track.Path)
}

// tickStreamTitle polls the stream title for live radio display and drops a
// plugin override once inline ICY metadata arrives. When the shown song
// changes while the lyrics overlay is open, it returns the command that
// fetches the new lyrics.
func (m *Model) tickStreamTitle() tea.Cmd {
	// While a new track buffers, the engine still plays the previous one, so
	// its title must not land on the new track.
	if m.buffering {
		return nil
	}
	before := m.effectiveStreamTitle()
	if title := m.player.StreamTitle(); title != "" {
		m.streamTitle = title
	}
	// Inline ICY metadata replaces a plugin override. A resolver title does not.
	if m.player.StreamTitleICY() {
		m.pluginStreamTitle = ""
	}
	title := m.effectiveStreamTitle()
	if title == before {
		return nil
	}
	m.refreshStreamTitleUI()
	// A lookup still loading is for the old title. The new lookup below takes
	// a new query and request generation, so the old result is dropped.
	if !m.lyrics.visible {
		return nil
	}
	artist, song, ok := splitStreamTitle(title)
	if !ok {
		return nil
	}
	track, _ := m.currentPlaybackTrack()
	q := lyricsLookupKey(track, artist, song)
	if q == m.lyrics.query {
		return nil
	}
	m.lyrics.query = q
	m.lyrics.loading = true
	m.lyrics.lines = nil
	m.lyrics.err = nil
	m.lyrics.scroll = 0
	return m.fetchLyricsForTrack(track, artist, song)
}

// minNetworkSpeed is the lowest download rate that the display rounds to 1 KB/s.
const minNetworkSpeed = 512

// tickNetwork updates the average download rate once per second. The rate falls
// while no bytes arrive, and it is 0 when the download is complete.
func (m *Model) tickNetwork(dt time.Duration) {
	m.network.sampleFor += dt
	if m.network.sampleFor < time.Second {
		return
	}
	downloaded, total := m.player.StreamBytes()
	if downloaded < m.network.lastBytes { // another stream
		m.network.speed, m.network.lastBytes = 0, 0
	}
	instant := float64(downloaded-m.network.lastBytes) / m.network.sampleFor.Seconds() // bytes/sec
	if m.network.speed > 0 {
		// Exponential moving average for smooth display.
		instant = m.network.speed*0.6 + instant*0.4
	}
	if instant < minNetworkSpeed || total > 0 && downloaded >= total {
		instant = 0
	}
	m.network.speed = instant
	m.network.lastBytes = downloaded
	m.network.sampleFor = 0
}

// tickReconnect restarts the current track when the scheduled reconnect is
// due and the user did not pause. It returns true when it restarted a track,
// and the tick then ends.
func (m *Model) tickReconnect(now time.Time) (tea.Cmd, bool) {
	if m.reconnect.at.IsZero() || m.startPaused || !now.After(m.reconnect.at) {
		return nil, false
	}
	return m.restartStream()
}

// restartStream runs the scheduled reconnect. It returns true when it
// restarted a track. While a feed row loads, the reconnect waits, because a
// start drops the feed.
func (m *Model) restartStream() (tea.Cmd, bool) {
	if m.feedRowLoads() {
		return nil, false
	}
	track, idx := m.currentPlaybackTrack()
	m.reconnect.at = time.Time{}
	m.player.Stop()
	m.clockFresh = false
	if idx < 0 {
		return nil, false
	}
	// A failed restart must continue the backoff instead of starting at one.
	retry, detached := m.reconnect, m.playbackDetached
	if retry.position > 0 {
		m.SetResume(track.Path, retry.position)
	}
	// The same play goes on, so its seeks still count, and the listener does not
	// leave the track here.
	rt := m.ensureRuntime()
	jumped, missed, started := rt.jumped, m.missedStart, m.playingTrackStarted
	m.playingTrackStarted = false
	// A provider knows only the position of its last report, so the restart
	// does not ask it.
	playCmd := m.startTrackAt(track, time.Duration(retry.position)*time.Second)
	rt.jumped, m.missedStart = jumped, missed
	if m.buffering {
		m.reconnect, m.playbackDetached, m.playingTrackStarted = retry, detached, started
	}
	return playCmd, true
}

// followGapless follows a gapless switch that the player already made to the
// preloaded track. It reports the finished track, moves the playlist on and
// arms the preload after the new track. Each message runs it first, so that a
// skip, a seek or a queue edit starts from the track that sounds. It returns
// false when the player did not switch.
func (m *Model) followGapless() (tea.Cmd, bool) {
	if m.player == nil || !m.player.GaplessAdvanced() {
		return nil, false
	}
	if m.buffering {
		// The player switched just as another track began to load. That track
		// replaces the audio, so the playlist stays on it.
		return nil, true
	}
	// Leave the track that just finished before advancing the playlist.
	m.leaveAtEnd()

	newTrack, ok := m.advanceToNext(false)
	if !ok {
		return nil, true
	}
	m.startPaused = false
	m.failedRun = failedRun{}
	newTrack, startCmd := m.beginPlaybackTrack(newTrack)
	// The preload that just fired is consumed — clear the in-flight flag
	// so the next track can be preloaded.
	m.preloading = false
	// A stream decoder error at the track boundary (e.g., server closing
	// the connection when the preload HTTP request opens) is expected and
	// not a user-visible problem. Clear any pending error so the red
	// message doesn't flash at every track transition.
	m.err = nil
	// Gapless advances without calling playTrack(), so emit now-playing here.
	historyCmd := m.nowPlaying(newTrack)
	preloadCmd := m.preloadNext()
	durationCmd := m.backfillLoadedPlaylistDuration(newTrack)
	// The message that follows can move the position.
	m.clockFresh = false
	return tea.Batch(startCmd, historyCmd, preloadCmd, durationCmd), true
}

// tickDrain handles a track that played to its end with no preloaded next
// track. A live stream reconnects, and any other track advances. It skips
// while a yt-dlp download still buffers, so that the playlist does not
// advance on every tick while the resolve runs. It also skips while a feed row
// loads, because the start of another track drops the feed.
func (m *Model) tickDrain(now time.Time) tea.Cmd {
	if !m.player.IsPlaying() || m.player.IsPaused() || !m.player.Drained() || m.startPending() || m.feedRowLoads() {
		m.ensureRuntime().drainedAt = time.Time{}
		return nil
	}
	finishedTrack, idx := m.currentPlaybackTrack()
	if idx >= 0 && m.currentPlaybackIsLive(finishedTrack) {
		// A live stream has no natural end. A clean decoder EOF is a
		// disconnect, so retry this station instead of advancing.
		m.reconnect.ytdlLiveDrain = playlist.IsYTDL(finishedTrack.Path)
		if m.scheduleReconnect(now) {
			return nil
		}
		return m.streamLost(finishedTrack, nil)
	}
	// Track drained to end. The player is still on the finished track
	// here, so its live duration is authoritative even when playlist
	// metadata (DurationSecs) is unknown.
	pos, drainDur := m.player.PositionAndDuration()
	err := m.player.StreamErr()
	// The player starts no late preload after a track that failed early.
	if (err == nil || !player.FailedEarly(pos, drainDur)) && m.awaitPreload(now) {
		return nil
	}
	if drainDur <= 0 {
		drainDur = finishedTrack.Duration()
	}
	elapsed := drainDur
	if err != nil && player.FailedEarly(pos, drainDur) {
		if idx >= 0 && reconnects(finishedTrack) && !m.brokeAtItsEnd(finishedTrack) {
			// The error is newer than tickStreamHealth in this tick, or it
			// falls in the grace period of a seek. A later tick reconnects.
			return nil
		}
		applog.Warn("play %q: stopped at %s: %v", playlist.WithoutLogin(finishedTrack.Path), formatClock(pos), err)
		if pos < streamRecovery {
			// The file has almost no audio. Repeat must not start it again and
			// again.
			return m.skipFailedTrack(finishedTrack, err)
		}
		elapsed = pos
		m.status.Warning(m.failureText("Skipped the rest of %s: %s", finishedTrack, streamFailure(err)), statusTTLLong)
	}
	m.leaveTrack(elapsed, drainDur)

	if m.welcomePath != "" && finishedTrack.Path == m.welcomePath {
		// The welcome track plays once, so it ends the queue instead of
		// following repeat, which would loop a single-track queue.
		m.welcomePath = ""
		m.endQueue()
		return nil
	}

	next, ok := m.advanceToNext(false)
	if !ok {
		return nil
	}
	// Stop the player before dispatching the async playTrack command.
	// This clears the gapless streamer so the finished track cannot
	// replay while waiting for a yt-dlp pipe chain to spin up.
	m.player.Stop()
	return m.playFollowing(next)
}

// awaitPreload reports whether the next track is still on its way when the
// track before it ends. The player starts a preload as soon as it arrives, so
// a start here would ask the server for the same track a second time. A
// preload that takes too long loses its turn to a normal start.
func (m *Model) awaitPreload(now time.Time) bool {
	if !m.preloading && !m.player.HasPreload() {
		// The player can start the preload just before the question above.
		return !m.player.Drained()
	}
	rt := m.ensureRuntime()
	if rt.drainedAt.IsZero() {
		rt.drainedAt = now
	}
	return now.Sub(rt.drainedAt) < preloadWait
}

// tickPreloadRetry retries a deferred stream preload. preloadNext() returns
// nil (defers) when the current stream has >streamPreloadLeadTime remaining,
// so the tick polls until we're within the window and the preload gets armed.
// It waits while m.preloading is set, so that a second concurrent HTTP
// connection does not start while the first preloadStreamCmd goroutine is
// still running. It also waits while m.tracksPaging is set, because each
// page of a paged load remixes the upcoming order, so anything armed now
// would be stale by the next one.
func (m *Model) tickPreloadRetry() tea.Cmd {
	if !m.player.IsPlaying() || m.player.IsPaused() || m.buffering || m.preloading || m.tracksPaging || m.player.HasPreload() {
		return nil
	}
	return m.preloadNext()
}
