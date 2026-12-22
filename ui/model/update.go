package model

import (
	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/ui"
)

// Update handles messages: session runtime events (playback, IPC, plugins,
// media controls, async loaders) and, when not headless, TUI presentation
// events (keys, paste, resize, overlays). After each message it reconciles
// TUI layout (when interactive), drops any stale gapless preload, and notifies
// media controls and plugins when playback state changed.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if !m.headless {
		if key, ok := textFreeKey(msg); ok {
			msg = key
		}
	}
	if _, ok := msg.(spinnerTickMsg); ok {
		if m.headless {
			return m, nil
		}
		m.spinnerTicking = m.spinnerVisible()
		if !m.spinnerTicking {
			return m, nil
		}
		return m, spinnerTickCmd()
	}
	// A call that only reads gets its answer before the layout and the
	// events run, because it changes nothing.
	if call, ok := msg.(IPCCallMsg); ok && ipcReadOnly[call.Call.Method] {
		if m.rt == nil || m.rt.ipc == nil || m.rt.ipc.initialized {
			return m, m.handleIPCCall(call)
		}
	}
	var snap uiUpdateSnapshot
	if !m.headless {
		snap = m.captureUISnapshot()
	}
	m.clockFresh = false
	m.ensureCaches()
	next, cmd := m.update(msg)
	if nm, ok := next.(Model); ok {
		if !nm.headless {
			cmd = nm.postUpdateUI(msg, snap, cmd)
		}
		nm.reconcileRuntimeAfterUpdate()
		next = nm
	}
	return next, cmd
}

// update handles one message. Runtime messages run in both TUI and headless
// mode; TUI-only presentation messages are skipped when headless.
func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	defer m.publishRuntimeState()

	var gapless tea.Cmd
	switch msg.(type) {
	case tickMsg:
		// handleTick follows a gapless switch itself.
	case tea.KeyPressMsg:
		// The key is for the row that the user sees, so the cursor stays.
		cursor, scroll := m.plCursor, m.plScroll
		gapless, _ = m.followGapless()
		m.plCursor, m.plScroll = cursor, scroll
	default:
		gapless, _ = m.followGapless()
	}
	cmd, handled := m.handleRuntimeMsg(msg)
	if !handled && !m.headless {
		cmd = m.handleUIMsg(msg)
	}
	if gapless != nil {
		cmd = tea.Batch(gapless, cmd)
	}
	return m, cmd
}

// handleUIMsg dispatches TUI-only presentation messages (keyboard/paste input,
// terminal resize/colors, overlays, and provider pane browsing).
func (m *Model) handleUIMsg(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case localCountsMsg:
		if m.plManager.visible && msg.gen == m.plManager.countGen {
			m.applyLocalCounts(msg.lists)
		}
		return nil

	case localTracksMsg:
		return m.finishLocalTracks(msg)

	case localReloadMsg:
		m.finishLocalReload(msg)
		return nil

	case lengthsMsg:
		if msg.gen == m.listening.probeGen && m.listening.showDetails {
			m.listening.lengths = msg.lengths
			if m.listening.probeCancel != nil {
				m.listening.probeCancel()
			}
			m.listening.probeCancel = nil
			if m.caches != nil {
				m.caches.preview.list = nil
				m.caches.playlist.valid = false
			}
		}
		return nil

	case providerPickLoadedMsg:
		m.handleChatPickerLoaded(msg)
		return nil

	case providerPickSavedMsg:
		m.handleChatPickerSaved(msg)
		return nil

	case tea.PasteMsg:
		return m.handlePaste(msg.Content)

	case tea.ForegroundColorMsg:
		m.terminalColorReported(msg.Color, ui.SetTerminalForeground)
		return nil

	case tea.BackgroundColorMsg:
		m.terminalColorReported(msg.Color, ui.SetTerminalBackground)
		return nil

	case tea.FocusMsg:
		// The terminal can change its color scheme while another window has
		// the focus.
		if !m.usesTerminalColors() {
			return nil
		}
		return tea.Batch(m.askTerminalColors(), terminalColorsLaterCmd(terminalColorsFocusDelay))

	case terminalColorsDueMsg:
		return m.askTerminalColors()

	case tea.KeyboardEnhancementsMsg:
		m.handleKeyboardEnhancements(msg)
		return nil

	case tea.KeyPressMsg:
		cmd := m.handleKey(msg)
		if m.quitting {
			return tea.Quit
		}
		m.applyHeightMode()
		m.adjustScroll()
		return cmd

	case SetVisMsg:
		if msg.Name != "" {
			m.SetVisualizer(msg.Name)
		}
		return nil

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
		return nil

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
			return nil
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
		return nil

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.recomputeLayout()
		m.normalizeMainFocus()
		m.clampActiveScrollState()
		return nil

	case openDefaultProviderBrowserMsg:
		if !m.openDefaultProviderOnce {
			return nil
		}
		m.openDefaultProviderOnce = false
		return m.openDefaultProviderBrowser()

	case radioListsRefreshMsg:
		if msg.gen != m.requests.provider || m.activeProviderKey() != providerKeyRadio {
			return nil
		}
		return m.refreshRadioLists()

	case playlistsLoadedMsg:
		return m.handlePlaylistsLoaded(msg)

	case radioListenersLoadedMsg:
		m.handleRadioListenersLoaded(msg)
		return nil

	case navArtistsLoadedMsg:
		m.handleNavArtistsLoaded(msg)
		return nil

	case navAlbumsLoadedMsg:
		m.handleNavAlbumsLoaded(msg)
		return nil

	case navGenresLoadedMsg:
		m.handleNavGenresLoaded(msg)
		return nil

	case genreFavoriteMsg:
		return m.handleGenreFavorite(msg)

	case navTracksLoadedMsg:
		m.handleNavTracksLoaded(msg)
		return nil

	case catalogBatchMsg:
		m.handleCatalogBatch(msg)
		return nil

	case catalogSearchMsg:
		m.handleCatalogSearch(msg)
		return nil

	case subsEpisodesMsg:
		return m.handleSubsEpisodes(msg)

	case subsLatestAllMsg:
		return m.handleSubsLatestAll(msg)

	case netSearchResultsMsg:
		m.handleNetSearchResults(msg)
		return nil

	case lyricsLoadedMsg:
		if msg.gen != m.requests.lyrics || !m.lyrics.visible || msg.query != m.lyrics.query {
			return nil
		}
		m.lyrics.loading = false
		m.lyrics.err = msg.err
		m.lyrics.scroll = 0
		if msg.err == nil {
			m.lyrics.lines = msg.lines
		}
		return nil

	case fbDirLoadedMsg:
		m.handleFBDirLoaded(msg)
		return nil

	case fbTracksResolvedMsg:
		return m.handleFBTracksResolved(msg)

	case searchOverlayResultsMsg:
		m.handleSearchOverlayResults(msg)
		return nil

	case searchOverlayAlbumTracksMsg:
		return m.handleSearchOverlayAlbumTracks(msg)

	case searchOverlayPlaylistsMsg:
		m.handleSearchOverlayPlaylists(msg)
		return nil

	case searchOverlayAddedMsg:
		m.handleSearchOverlayAdded(msg)
		return nil

	case searchOverlayCreatedMsg:
		m.handleSearchOverlayCreated(msg)
		return nil

	case provAuthDoneMsg:
		return m.handleProvAuthDone(msg)

	case ProvAuthURLMsg:
		if !m.provPane.loading || !m.isActiveProvider(msg.ProviderName) {
			return nil
		}
		m.provPane.authURL = msg.URL
		return nil

	case devicesListedMsg:
		if (msg.gen != 0 && msg.gen != m.requests.devices) || !m.devicePicker.visible {
			return nil
		}
		m.devicePicker.loading = false
		if msg.err != nil {
			m.status.Errorf(statusTTLDefault, "Device list failed: %s", msg.err)
			m.devicePicker.visible = false
		} else {
			m.showDevices(msg.devices)
		}
		return nil
	}

	return nil
}
