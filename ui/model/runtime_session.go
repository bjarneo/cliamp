package model

import (
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/internal/audioinfo"
	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/tracksave"
	"github.com/bjarneo/cliamp/ui"
)

// runtimeServices holds the pointer-owned session runtime services that must
// survive Bubbletea value copies of Model (IPC broker/revision state, plugin
// event diffing & published snapshot, ordered provider report/favorite/rating
// queues, track saves, and in-flight request cancel slots).
type runtimeServices struct {
	ipc                 *ipcRuntimeState
	pluginEmit          *pluginEmitState
	pluginState         *atomic.Pointer[PluginState]
	reports             *reportQueue
	localReports        *reportQueue // for the providers that keep the listening state on this computer
	saves               tracksave.Saver
	favSync             map[string]*favorites.SyncQueue // by provider
	ratingSync          map[string]*favorites.SyncQueue // by provider
	lengths             audioinfo.Cache
	radioListenersCache string
	providerLists       providerListCache
	lyricsCancel        *cancelSlot
	navCancel           *cancelSlot
	tracksCancel        *cancelSlot
	listsCancel         *cancelSlot
	pagesCancel         *cancelSlot
	pickCancel          *cancelSlot
	quitGuard           time.Time // q in the player asks before it quits until this time
	resumeSaved         resumePoint
	drainedAt           time.Time            // when the queue began to wait for a preload after the end of a track
	jumped              time.Duration        // how far the seeks of the listener moved the track in this play
	rewound             bool                 // the last seek of the listener in this play landed at 0:00
	genreToggles        map[genreToggle]bool // the genre favorites that a provider still toggles
	openList            string               // activeProviderPlaylistID before the load of the list that opens
	feedRow             feedLoad             // the last load of a feed row
	failedLength        time.Duration        // the length of the stream that broke last
	radioReturn         int                  // 1-based pill index before the Radio provider, 0 when none
}

// resumePoint is the track and the position that the resume saver got last.
type resumePoint struct {
	path string
	secs int
}

// genreToggle is a genre whose favorite the provider still toggles.
type genreToggle struct {
	prov playlist.Provider
	id   string
}

// feedLoad is the stream request and the queue request at the start of a load.
type feedLoad struct {
	stream, queue uint64
}

func newRuntimeServices() *runtimeServices {
	return &runtimeServices{
		genreToggles: map[genreToggle]bool{},
		reports:      &reportQueue{},
		localReports: &reportQueue{},
		favSync:      map[string]*favorites.SyncQueue{},
		ratingSync:   map[string]*favorites.SyncQueue{},
		lyricsCancel: &cancelSlot{},
		navCancel:    &cancelSlot{},
		tracksCancel: &cancelSlot{},
		listsCancel:  &cancelSlot{},
		pagesCancel:  &cancelSlot{},
		pickCancel:   &cancelSlot{},
	}
}

func (m *Model) ensureRuntime() *runtimeServices {
	if m.rt == nil {
		m.rt = newRuntimeServices()
	}
	return m.rt
}

// publishRuntimeState emits plugin delta events and publishes the updated IPC
// and Wasm plugin snapshots at the end of a state transition.
func (m *Model) publishRuntimeState() {
	m.emitPluginEvents()
	m.publishIPCRuntimeState()
	m.publishPluginState()
}

// reconcileRuntimeAfterUpdate drops any stale gapless preload and notifies
// media controls / playback.state hooks after an Update completes.
func (m *Model) reconcileRuntimeAfterUpdate() {
	m.dropStalePreload()
	m.notifyPlaybackChange()
}

// handleRuntimeMsg dispatches session-level messages that belong to the
// playback, queue, IPC, media-control, and plugin runtime. Both TUI and
// headless mode process these messages identically.
func (m *Model) handleRuntimeMsg(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case autoPlayMsg:
		if m.playlist.Len() > 0 && !m.player.IsPlaying() {
			return m.playCurrentTrack(), true
		}
		return nil, true

	case seekTickMsg:
		return m.handleSeekTick(msg), true

	case ytdlUnpauseReconnectMsg:
		m.handleYTDLUnpauseReconnect(msg)
		return nil, true

	case tickMsg:
		return m.handleTick(msg), true

	case tracksLoadedMsg:
		return m.handleTracksLoaded(msg), true

	case queueContinuedMsg:
		return m.handleQueueContinued(msg), true

	case ytdlBatchMsg:
		return m.handleYTDLBatch(msg), true

	case feedTrackResolvedMsg:
		return m.handleFeedTrackResolved(msg), true

	case feedsLoadedMsg:
		return m.handleFeedsLoaded(msg), true

	case ytdlArtistMsg:
		return m.handleYTDLArtist(msg), true

	case embeddedMetaRefreshedMsg:
		return m.handleEmbeddedMetaRefreshed(msg), true

	case stationRefreshedMsg:
		return m.handleStationRefreshed(msg), true

	case streamPlayedMsg:
		return m.handleStreamPlayed(msg), true

	case streamPreloadedMsg:
		if msg.gen != m.requests.preload {
			return nil, true
		}
		m.preloading = false
		if msg.err != nil || msg.stored {
			// Playback falls back to a non-gapless start for this track.
			// Retrying on the next tick would rebuild the failing pipeline,
			// or ask for the stored position again.
			m.preloadFailed = msg.path
		}
		return nil, true

	case trackSavedMsg:
		m.handleTrackSaved(msg)
		return nil, true

	case deviceSwitchedMsg:
		return m.finishDeviceSwitch(msg), true

	case attachNotifierMsg:
		m.attachNotifier(msg.notifier)
		return nil, true

	case playback.PlayPauseMsg:
		return m.togglePlayPause(), true

	case playback.PlayMsg:
		return m.play(), true

	case playback.PauseMsg:
		m.pause()
		return nil, true

	case playback.NextMsg:
		return m.skipNext(), true

	case playback.PrevMsg:
		return m.skipPrev(), true

	case playback.SeekMsg:
		return m.seekRelative(msg.Offset, 0), true

	case playback.SetPositionMsg:
		return m.seekAbsolute(msg.Position), true

	case playback.SetVolumeMsg:
		m.setVolume(msg.VolumeDB)
		return nil, true

	case playback.SetSpeedMsg:
		m.setSpeed(msg.Ratio)
		return nil, true

	case playback.ToggleMonoMsg:
		m.setMono(!m.player.Mono())
		return nil, true

	case playback.StopMsg:
		m.stopByUser()
		return nil, true

	case playback.QuitMsg:
		// Media controls and the signals of headless mode quit like the q
		// key, so the resume position is kept too.
		return m.quit(), true

	case SetEQPresetMsg:
		m.SetEQPreset(msg.Name, msg.Bands)
		m.scheduleEQSave()
		return nil, true

	case SetEQBandMsg:
		m.setCustomEQBand(msg.Band, msg.Gain)
		return nil, true

	case PluginQueueMsg:
		return m.handlePluginQueue(msg), true

	case PluginStreamTitleMsg:
		return m.handlePluginStreamTitle(msg), true

	case PluginStreamFormatMsg:
		m.handlePluginStreamFormat(msg)
		return nil, true

	case pluginQueueAddedMsg:
		return m.appendPluginTracks(msg.tracks...), true

	case trackFavoriteSyncedMsg:
		m.handleTrackFavoriteSynced(msg)
		return nil, true

	case trackRatingSyncedMsg:
		m.handleTrackRatingSynced(msg)
		return nil, true

	case ShowStatusMsg:
		ttl := statusTTLDefault
		if msg.Duration > 0 {
			ttl = statusTTL(msg.Duration)
		}
		m.status.Show(msg.Text, ttl)
		return nil, true

	case IPCCallMsg:
		return m.handleIPCCall(msg), true

	case ipcDoneMsg:
		return msg.apply(m), true
	}

	return nil, false
}

// uiUpdateSnapshot captures pre-Update TUI state needed by postUpdateUI to
// detect visualizer, theme-color, spinner, and undo-hint transitions.
type uiUpdateSnapshot struct {
	focus             focusArea
	screen            topLevelScreen
	managerScreen     plMgrScreenType
	undoScope         undoScope
	status            statusMsg
	terminalColors    bool
	visualizerVisible bool
	visMode           ui.VisMode
	playing           bool
	paused            bool
	spinning          bool
	listRows          int
}

func (m Model) captureUISnapshot() uiUpdateSnapshot {
	snap := uiUpdateSnapshot{
		focus:             m.focus,
		screen:            m.activeScreen(),
		managerScreen:     m.plManager.screen,
		undoScope:         m.undoScope(),
		status:            m.status,
		terminalColors:    m.usesTerminalColors(),
		visualizerVisible: m.visualizerVisible(),
		visMode:           ui.VisNone,
		spinning:          m.spinnerVisible(),
		listRows:          m.effectivePlaylistVisible(),
	}
	if m.vis != nil {
		snap.visMode = m.vis.Mode
	}
	if m.player != nil {
		snap.playing = m.player.IsPlaying()
		snap.paused = m.player.IsPaused()
	}
	return snap
}

// postUpdateUI reconciles TUI-only state (layout, visualizer refresh, deferred
// probes, terminal color queries, and spinner ticks) after a message runs.
func (m *Model) postUpdateUI(msg tea.Msg, snap uiUpdateSnapshot, cmd tea.Cmd) tea.Cmd {
	m.refreshSearch()
	if snap.focus == focusProvPill && m.focus != focusProvPill {
		m.resetSourceControl()
	}
	if m.plManager.refreshCounts {
		cmd = tea.Batch(cmd, m.refreshLocalCounts())
	}
	if m.plManager.reload {
		cmd = tea.Batch(cmd, m.reloadLocalTracks())
	}
	// A hint for Ctrl+Z no longer applies when the key now undoes another edit.
	if m.undoScope() != snap.undoScope && m.status == snap.status {
		m.status.dropUndoHint()
	}
	// New tracks wait for the probe that runs. The next one asks ffprobe only
	// for the files that are new.
	if m.listening.showDetails && !m.quitting && !m.tracksPaging &&
		(m.listening.lengths == nil || m.listening.newTracks && m.listening.probeCancel == nil) {
		cmd = tea.Batch(cmd, m.probeLengths())
	}
	if !snap.terminalColors && m.usesTerminalColors() {
		// The renderer first resets the colors that the last theme set.
		cmd = tea.Batch(cmd, terminalColorsLaterCmd(ui.TerminalColorsResetDelay))
	}
	m.recomputeLayout()
	// The status line takes a row of the list while it shows a stream or a
	// changed speed. The window can also get smaller while another screen covers
	// the list. The selected row must stay on the screen.
	if m.effectivePlaylistVisible() != snap.listRows || m.activeScreen() != snap.screen || m.plManager.screen != snap.managerScreen {
		m.clampActiveScrollState()
	}
	m.maybeRequestVisualizerRefresh(msg, snap.screen, snap.visualizerVisible, snap.visMode, snap.playing, snap.paused)
	// A load that starts now gets its own redraws at once. The main tick
	// can still wait up to ui.TickIdle before it runs at the spinner rate.
	if !snap.spinning && !m.spinnerTicking && m.spinnerVisible() {
		m.spinnerTicking = true
		cmd = tea.Batch(cmd, spinnerTickCmd())
	}
	return cmd
}
