package model

import (
	tea "charm.land/bubbletea/v2"
	"github.com/bjarneo/cliamp/plugin"

	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/ui"
)

// Update handles messages: key presses, ticks, and window resizes. After each
// message it lays out the frame for View, drops a gapless preload that no
// longer matches the next track, and it tells the media controls and plugins
// when the playback state changed.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(spinnerTickMsg); ok {
		m.spinnerTicking = m.spinnerVisible()
		if !m.spinnerTicking {
			return m, nil
		}
		return m, spinnerTickCmd()
	}
	if req, ok := msg.(V2RequestMsg); ok && req.JobID == "" {
		if m.ipcRuntime == nil || m.ipcRuntime.initialized {
			if m.handleReadOnlyV2Request(req) {
				return m, nil
			}
		}
	}
	wasScreen := m.activeScreen()
	wasTerminalColors := m.usesTerminalColors()
	wasVisualizerVisible := m.visualizerVisible()
	wasMode := ui.VisNone
	if m.vis != nil {
		wasMode = m.vis.Mode
	}
	wasPlaying := false
	wasPaused := false
	if m.player != nil {
		wasPlaying = m.player.IsPlaying()
		wasPaused = m.player.IsPaused()
	}
	spinning := m.spinnerVisible()
	m.clockFresh = false
	if m.artworkCache == nil {
		m.artworkCache = &artworkCache{}
	}
	next, cmd := m.update(msg)
	if nm, ok := next.(Model); ok {
		if !nm.headless {
			if nm.plManager.refreshCounts {
				cmd = tea.Batch(cmd, nm.refreshLocalCounts())
			}
			if nm.listening.showDetails && nm.listening.lengths == nil && !nm.quitting && !nm.tracksPaging {
				cmd = tea.Batch(cmd, nm.probeLengths())
			}
			if !wasTerminalColors && nm.usesTerminalColors() {
				// The renderer first resets the colors that the last theme set.
				cmd = tea.Batch(cmd, terminalColorsLaterCmd(ui.TerminalColorsResetDelay))
			}
			nm.recomputeLayout()
			nm.maybeRequestVisualizerRefresh(msg, wasScreen, wasVisualizerVisible, wasMode, wasPlaying, wasPaused)
		}
		nm.dropStalePreload()
		nm.notifyPlaybackChange()
		// A load that starts now gets its own redraws at once. The main tick
		// can still wait up to ui.TickIdle before it runs at the spinner rate.
		if !spinning && !nm.spinnerTicking && nm.spinnerVisible() {
			nm.spinnerTicking = true
			cmd = tea.Batch(cmd, spinnerTickCmd())
		}
		next = nm
	}
	return next, cmd
}

// update handles one message. Update then lays out the frame, drops a stale
// preload, tells the media controls and plugins about a playback change and
// starts the spinner tick.
func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	defer func() {
		m.emitPluginEvents()
		m.publishIPCRuntimeState()
		m.publishPluginState()
	}()

	switch msg := msg.(type) {
	case localCountsMsg:
		if m.plManager.visible && msg.gen == m.plManager.countGen {
			m.applyLocalCounts(msg.lists)
		}
		return m, nil
	case localTracksMsg:
		cmd := m.finishLocalTracks(msg)
		return m, cmd
	case lengthsMsg:
		if msg.gen == m.listening.probeGen && m.listening.showDetails {
			m.listening.lengths = msg.lengths
			if m.listening.probeCancel != nil {
				m.listening.probeCancel()
			}
			m.listening.probeCancel = nil
			if m.previewCache != nil {
				m.previewCache.list = nil
			}
			if m.playlistCache != nil {
				m.playlistCache.valid = false
			}
		}
		return m, nil
	case providerPickLoadedMsg:
		m.handleChatPickerLoaded(msg)
		return m, nil

	case tea.PasteMsg:
		cmd := m.handlePaste(msg.Content)
		return m, cmd

	case tea.ForegroundColorMsg:
		m.terminalColorReported(msg.Color, ui.SetTerminalForeground)
		return m, nil

	case tea.BackgroundColorMsg:
		m.terminalColorReported(msg.Color, ui.SetTerminalBackground)
		return m, nil

	case tea.FocusMsg:
		// The terminal can change its color scheme while another window has
		// the focus.
		if !m.usesTerminalColors() {
			return m, nil
		}
		return m, tea.Batch(m.askTerminalColors(), terminalColorsLaterCmd(terminalColorsFocusDelay))

	case terminalColorsDueMsg:
		return m, m.askTerminalColors()

	case tea.KeyboardEnhancementsMsg:
		m.handleKeyboardEnhancements(msg)
		return m, nil

	case tea.KeyPressMsg:
		cmd := m.handleKey(msg)
		if m.quitting {
			return m, tea.Quit
		}
		m.applyHeightMode()
		m.adjustScroll()
		return m, cmd

	case autoPlayMsg:
		if m.playlist.Len() > 0 && !m.player.IsPlaying() {
			cmd := m.playCurrentTrack()
			return m, cmd
		}
		return m, nil

	case SetVisMsg:
		if msg.Name != "" {
			m.SetVisualizer(msg.Name)
		}
		return m, nil

	case plugin.Screen:
		if m.pluginScreen != nil {
			m.closePluginScreen(false)
		}
		if prev := m.pluginSelect; prev != nil {
			m.pluginSelect = nil
			if prev.onCancel != nil {
				prev.onCancel()
			} else if prev.onDone != nil {
				prev.onDone(-1)
			}
		}
		m.pluginScreen = newPluginScreen(msg)
		return m, nil
	case PluginSelectMsg:
		if m.pluginScreen != nil {
			m.closePluginScreen(false)
		}
		if len(msg.Options) == 0 {
			if msg.OnCancel != nil {
				msg.OnCancel()
			} else if msg.OnDone != nil {
				msg.OnDone(-1)
			}
			return m, nil
		}
		if prev := m.pluginSelect; prev != nil {
			// A second request replaces the first: cancel it so its plugin gets
			// a result instead of losing both callbacks.
			if prev.onCancel != nil {
				prev.onCancel()
			} else if prev.onDone != nil {
				prev.onDone(-1)
			}
		}
		cursor := msg.Cursor - 1
		if cursor < 0 || cursor >= len(msg.Options) {
			cursor = 0
		}
		m.pluginSelect = newPluginSelectState(msg, cursor)
		return m, nil

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.recomputeLayout()
		m.normalizeMainFocus()
		m.clampActiveScrollState()
		return m, nil

	case seekTickMsg:
		cmd := m.handleSeekTick(msg)
		return m, cmd

	case ytdlUnpauseReconnectMsg:
		m.handleYTDLUnpauseReconnect(msg)
		return m, nil

	case tickMsg:
		cmd := m.handleTick(msg)
		return m, cmd

	case openDefaultProviderBrowserMsg:
		if !m.openDefaultProviderOnce {
			return m, nil
		}
		m.openDefaultProviderOnce = false
		cmd := m.openDefaultProviderBrowser()
		return m, cmd

	case radioListsRefreshMsg:
		if msg.gen != m.requests.provider || m.activeProviderKey() != providerKeyRadio {
			return m, nil
		}
		cmd := m.refreshRadioLists()
		return m, cmd

	case playlistsLoadedMsg:
		cmd := m.handlePlaylistsLoaded(msg)
		return m, cmd

	case radioListenersLoadedMsg:
		m.handleRadioListenersLoaded(msg)
		return m, nil

	case tracksLoadedMsg:
		cmd := m.handleTracksLoaded(msg)
		return m, cmd

	case navArtistsLoadedMsg:
		m.handleNavArtistsLoaded(msg)
		return m, nil

	case navAlbumsLoadedMsg:
		m.handleNavAlbumsLoaded(msg)
		return m, nil

	case navGenresLoadedMsg:
		m.handleNavGenresLoaded(msg)
		return m, nil

	case navTracksLoadedMsg:
		m.handleNavTracksLoaded(msg)
		return m, nil

	case catalogBatchMsg:
		m.handleCatalogBatch(msg)
		return m, nil

	case catalogSearchMsg:
		m.handleCatalogSearch(msg)
		return m, nil

	case ytdlBatchMsg:
		cmd := m.handleYTDLBatch(msg)
		return m, cmd

	case feedTrackResolvedMsg:
		cmd := m.handleFeedTrackResolved(msg)
		return m, cmd

	case subsEpisodesMsg:
		cmd := m.handleSubsEpisodes(msg)
		return m, cmd

	case subsLatestAllMsg:
		cmd := m.handleSubsLatestAll(msg)
		return m, cmd

	case feedsLoadedMsg:
		cmd := m.handleFeedsLoaded(msg)
		return m, cmd

	case netSearchResultsMsg:
		m.handleNetSearchResults(msg)
		return m, nil

	case lyricsLoadedMsg:
		if msg.gen != m.requests.lyrics || !m.lyrics.visible || msg.query != m.lyrics.query {
			return m, nil
		}
		m.lyrics.loading = false
		m.lyrics.err = msg.err
		m.lyrics.scroll = 0
		if msg.err == nil {
			m.lyrics.lines = msg.lines
		}
		return m, nil

	case ytdlArtistMsg:
		return m, m.handleYTDLArtist(msg)

	case embeddedMetaRefreshedMsg:
		return m, m.handleEmbeddedMetaRefreshed(msg)

	case fbTracksResolvedMsg:
		cmd := m.handleFBTracksResolved(msg)
		return m, cmd

	case stationRefreshedMsg:
		cmd := m.handleStationRefreshed(msg)
		return m, cmd

	case streamPlayedMsg:
		cmd := m.handleStreamPlayed(msg)
		return m, cmd

	case streamPreloadedMsg:
		if msg.gen != m.requests.preload {
			return m, nil
		}
		m.preloading = false
		if msg.err != nil {
			// Playback falls back to a non-gapless start for this track.
			// Retrying on the next tick would rebuild the failing pipeline.
			m.preloadFailed = msg.path
		}
		return m, nil

	case trackSavedMsg:
		m.handleTrackSaved(msg)
		return m, nil

	case searchOverlayResultsMsg:
		m.handleSearchOverlayResults(msg)
		return m, nil

	case searchOverlayAlbumTracksMsg:
		cmd := m.handleSearchOverlayAlbumTracks(msg)
		return m, cmd

	case searchOverlayPlaylistsMsg:
		m.handleSearchOverlayPlaylists(msg)
		return m, nil

	case searchOverlayAddedMsg:
		m.handleSearchOverlayAdded(msg)
		return m, nil

	case searchOverlayCreatedMsg:
		m.handleSearchOverlayCreated(msg)
		return m, nil

	case provAuthDoneMsg:
		cmd := m.handleProvAuthDone(msg)
		return m, cmd

	case ProvAuthURLMsg:
		if !m.provPane.loading || !m.isActiveProvider(msg.ProviderName) {
			return m, nil
		}
		m.provPane.authURL = msg.URL
		return m, nil

	case devicesListedMsg:
		if (msg.gen != 0 && msg.gen != m.requests.devices) || !m.devicePicker.visible {
			return m, nil
		}
		m.devicePicker.loading = false
		if msg.err != nil {
			m.status.Errorf(statusTTLDefault, "Device list failed: %s", msg.err)
			m.devicePicker.visible = false
		} else {
			m.devicePicker.devices = msg.devices
		}
		return m, nil

	case deviceSwitchedMsg:
		if msg.err != nil {
			m.status.Errorf(statusTTLDefault, "Switch failed: %s", msg.err)
		} else {
			m.status.Showf(statusTTLDefault, "Audio output: %s", msg.name)
			m.audioDevice = msg.name
			_ = m.saveConfigString("audio_device", msg.name)
		}
		// Invalidate cached list so the next open refreshes Active markers.
		m.devicePicker.devices = nil
		return m, nil

	case attachNotifierMsg:
		m.attachNotifier(msg.notifier)
		return m, nil

	case playback.PlayPauseMsg:
		cmd := m.togglePlayPause()
		return m, cmd

	case playback.PlayMsg:
		if !m.player.IsPlaying() || m.player.IsPaused() {
			cmd := m.togglePlayPause()
			return m, cmd
		}
		return m, nil

	case playback.PauseMsg:
		if m.player.IsPlaying() && !m.player.IsPaused() {
			m.togglePlayerPause()
		}
		return m, nil

	case playback.NextMsg:
		cmd := m.skipNext()
		return m, cmd

	case playback.PrevMsg:
		cmd := m.skipPrev()
		return m, cmd

	case playback.SeekMsg:
		cmd := m.seekRelative(msg.Offset, 0)
		return m, cmd

	case playback.SetPositionMsg:
		cmd := m.seekAbsolute(msg.Position)
		return m, cmd

	case playback.SetVolumeMsg:
		m.setVolume(msg.VolumeDB)
		return m, nil

	case playback.SetSpeedMsg:
		m.setSpeed(msg.Ratio)
		return m, nil

	case playback.ToggleMonoMsg:
		m.player.ToggleMono()
		return m, nil

	case playback.StopMsg:
		m.stopByUser()
		return m, nil

	case playback.QuitMsg:
		// Media controls and the signals of headless mode quit like the q
		// key, so the resume position is kept too.
		cmd := m.quit()
		return m, cmd

	case SetEQPresetMsg:
		m.SetEQPreset(msg.Name, msg.Bands)
		m.scheduleEQSave()
		return m, nil

	case SetEQBandMsg:
		m.setCustomEQBand(msg.Band, msg.Gain)
		return m, nil

	case PluginQueueMsg:
		cmd := m.handlePluginQueue(msg)
		return m, cmd

	case PluginStreamTitleMsg:
		cmd := m.handlePluginStreamTitle(msg)
		return m, cmd

	case PluginStreamFormatMsg:
		m.handlePluginStreamFormat(msg)
		return m, nil

	case pluginQueueAddedMsg:
		cmd := m.appendPluginTracks(msg.tracks...)
		return m, cmd

	case trackFavoriteSyncedMsg:
		m.handleTrackFavoriteSynced(msg)
		return m, nil

	case trackRatingSyncedMsg:
		m.handleTrackRatingSynced(msg)
		return m, nil

	case ShowStatusMsg:
		ttl := statusTTLDefault
		if msg.Duration > 0 {
			ttl = statusTTL(msg.Duration)
		}
		m.status.Show(msg.Text, ttl)
		return m, nil

	case ipcProviderLoadResult:
		cmd := m.handleIPCProviderLoad(msg)
		return m, cmd

	case ipcPlaylistRenamedMsg:
		m.handleIPCPlaylistRenamed(msg)
		return m, nil

	case ipcHistoryClearedMsg:
		cmd := m.handleIPCHistoryCleared(msg)
		return m, cmd

	case ipcFeedLoadResult:
		cmd := m.handleIPCFeedLoad(msg)
		return m, cmd

	case ipcURLLoadResult:
		cmd := m.handleIPCURLResult(msg)
		return m, cmd

	case V2RequestMsg:
		cmd := m.handleV2Request(msg)
		return m, cmd

	case ipcV2ResponseMsg:
		m.handleV2Response(msg)
		return m, nil

	}

	return m, nil
}
