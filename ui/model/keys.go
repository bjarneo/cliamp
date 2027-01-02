package model

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/tracksave"
)

// quitGuardTime is how long q asks before it quits, after q in the search
// results queued a track and closed them.
const quitGuardTime = 10 * time.Second

// quitKey runs q in the player. In the search results the same key means Play
// next, so a second q can reach the player by mistake. It then only asks.
func (m *Model) quitKey() tea.Cmd {
	if rt := m.ensureRuntime(); time.Now().Before(rt.quitGuard) {
		rt.quitGuard = time.Time{}
		m.status.Warning("The search results are closed. Press q again to quit.", statusTTLMedium)
		return nil
	}
	return m.quit()
}

// quit shuts down the player and signals the TUI to exit.
func (m *Model) quit() tea.Cmd {
	m.resetLengthProbe()
	// Quit leaves the track that plays, as s does, so it can scrobble. A
	// track that ended has no position to resume.
	if !m.leaveAtClock() {
		m.keepExitResume()
	}
	m.flushPendingSpeedSave()
	m.flushPendingEQSave()
	m.cancelLyricsRequest()
	m.cancelNavContext()
	m.cancelYTDLArtist()
	// Close ends a start in flight. Its report comes too late to act on.
	nextRequest(&m.requests.stream)
	m.player.Close()
	m.clearPlaybackTrack()
	m.quitting = true
	return tea.Quit
}

// keepExitResume keeps the track that plays and its position for the resume
// save at exit. ResumeState and ResumeContext return them.
func (m *Model) keepExitResume() {
	// Only save resume for seekable tracks:
	// - local files (not stream)
	// - HTTP streams with known duration (podcast MP3s)
	// - finite Mixcloud shows (yt-dlp tracks with a counted PCM position)
	// Other yt-dlp sites and live streams remain excluded. The live check
	// is currentPlaybackIsLive, so a stream the player finds live counts.
	track, _ := m.currentPlaybackTrack()
	playing := m.player.IsPlaying() && !m.buffering
	if m.playingTrackActive && m.playingTrackStarted {
		// The engine is stopped while a broken stream restarts.
		track, playing = m.playingTrack, true
	}
	if playing && track.Path != "" &&
		(!playlist.IsYTDL(track.Path) || playlist.IsMixcloudURL(track.Path)) &&
		!m.currentPlaybackIsLive(track) && !m.player.GaplessAdvanced() {
		pos, _ := m.leaveClock()
		if secs := int(m.savedPosition(pos).Seconds()); secs > 0 {
			context, contextIndex := m.playbackContextFor(track)
			m.exitResume = &exitResumeState{
				path:         track.Path,
				secs:         secs,
				context:      cloneTracks(context),
				contextIndex: contextIndex,
			}
			// Save before the slower steps below. A closed terminal or a
			// logout can end cliamp before the last of them.
			if m.exitSaver != nil {
				m.exitSaver(*m)
			}
		}
	}
}

func (m *Model) handleSpeedKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "\\", "Z", "alt+t", "alt+l":
		return m.listeningControl(msg.String())
	case "q":
		return m.quitKey()
	case "]", "right", "l", "up", "k":
		m.changeSpeed(0.25)
	case "[", "left", "h", "down", "j":
		m.changeSpeed(-0.25)
	case "tab":
		m.focus = m.nextMainFocus(focusSpeed)
	case "shift+tab":
		m.focus = m.previousMainFocus(focusSpeed)
	case "esc", "backspace", "b":
		m.focus = focusPlaylist
	default:
		return m.playerKey(msg.String())
	}
	return nil
}

func (m *Model) providerScrollStep() int {
	return max(1, m.effectivePlaylistVisible())
}

func (m *Model) providerMaybeAdjustScroll() {
	visible := m.providerScrollStep()
	total := len(m.provPane.lists)
	if total == 0 {
		m.provPane.scroll = 0
		return
	}

	if m.provPane.cursor < m.provPane.scroll {
		m.provPane.scroll = m.provPane.cursor
	}

	if m.provPane.scroll >= total {
		m.provPane.scroll = max(0, total-1)
	}

	// Provider lists can add radio-prefix or PlaylistInfo.Section headers. Keep
	// the logical cursor visible in their rendered-row viewport.
	if visible > 0 {
		m.provPane.scroll = max(m.provPane.scroll, m.provPane.cursor-visible+1)
	}
	for m.provPane.scroll < total && m.providerRowsFromScroll(m.provPane.scroll, m.provPane.cursor) > visible {
		m.provPane.scroll++
	}
}

func (m *Model) providerRowsFromScroll(scroll, cursor int) int {
	total := len(m.provPane.lists)
	if total == 0 || cursor < scroll || scroll < 0 || cursor >= total {
		return 0
	}

	rows := 0
	sl, isRadio := provider.As[provider.SectionedList](m.provider)
	// Must resolve the same heading the renderer does, or the two disagree on
	// how many rows a window holds and the cursor scrolls out of view.
	headerAt := func(i int) string {
		if isRadio {
			return m.providerSectionTitle(sl.IDPrefix(m.provPane.lists[i].ID))
		}
		return m.provPane.lists[i].Section
	}

	prevHeader := ""
	if scroll > 0 {
		prevHeader = headerAt(scroll - 1)
	}

	for i := scroll; i <= cursor && i < total; i++ {
		header := headerAt(i)
		if header != "" && header != prevHeader {
			rows++ // section header row
		}
		rows++ // item row
		prevHeader = header
	}
	return rows
}

func (m *Model) providerMoveUp() {
	if m.provPane.cursor > 0 {
		m.provPane.cursor--
	} else if len(m.provPane.lists) > 0 {
		m.provPane.cursor = len(m.provPane.lists) - 1
	}
	m.providerMaybeAdjustScroll()
}

func (m *Model) providerMoveDown() {
	if m.provPane.cursor < len(m.provPane.lists)-1 {
		m.provPane.cursor++
	} else if len(m.provPane.lists) > 0 {
		m.provPane.cursor = 0
	}
	m.providerMaybeAdjustScroll()
}

func (m *Model) providerPageUp() {
	step := m.providerScrollStep()
	if m.provPane.cursor > 0 {
		m.provPane.cursor -= min(m.provPane.cursor, step)
	}
	// Top-anchor behavior: place cursor at top of viewport when paging up.
	m.provPane.scroll = m.provPane.cursor
	m.providerMaybeAdjustScroll()
}

func (m *Model) providerPageDown() {
	step := m.providerScrollStep()
	if m.provPane.cursor < len(m.provPane.lists)-1 {
		m.provPane.cursor = min(len(m.provPane.lists)-1, m.provPane.cursor+step)
	}
	// Bottom-anchor behavior: bias viewport so cursor lands near bottom when paging down.
	m.provPane.scroll = max(0, m.provPane.cursor-step+1)
	m.providerMaybeAdjustScroll()
}

func (m *Model) providerToTop() {
	m.provPane.cursor = 0
	m.providerMaybeAdjustScroll()
}

func (m *Model) providerToBottom() {
	if len(m.provPane.lists) > 0 {
		m.provPane.cursor = len(m.provPane.lists) - 1
	}
	m.providerMaybeAdjustScroll()
}

func normalizeShiftedLetter(msg tea.KeyPressMsg) tea.KeyPressMsg {
	if msg.Text != "" || msg.Mod != tea.ModShift ||
		msg.Code < 'a' || msg.Code > 'z' ||
		msg.ShiftedCode < 'A' || msg.ShiftedCode > 'Z' {
		return msg
	}
	msg.Text = string(msg.ShiftedCode)
	return msg
}

// handleKey processes a single key press and returns an optional command.
// The global keys run first. Then the top overlay, the provider filter or
// the focused area owns the key. The provider filter takes keys only while
// the provider pane has the focus, where commandContext shows it.
func (m *Model) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	if isModifierKey(msg.Code) {
		return nil
	}
	msg = dropControlText(msg)
	msg, m.layoutText = physicalKey(msg)
	defer func() { m.layoutText = "" }()
	msg = normalizeShiftedLetter(msg)

	if m.pluginScreen != nil {
		if msg.String() == "ctrl+c" {
			return m.quit()
		}
		m.pluginScreenKey(msg)
		return nil
	}
	if m.pluginSelect != nil {
		if msg.String() == "ctrl+c" {
			return m.quit()
		}
		m.handlePluginSelectKey(msg)
		return nil
	}

	if cmd, ok := m.handleGlobalKey(msg); ok {
		return cmd
	}
	if m.listening.restoreName != "" && !m.keymap.visible {
		return m.finishSourceResume(msg.String() == "enter")
	}
	// The top overlay owns the keys.
	if spec, ok := m.topOverlay(); ok {
		return spec.key(m, msg)
	}

	if m.provSearch.active && m.focus == focusProvider {
		return m.handleProvSearchKey(msg)
	}
	if m.focus != focusProvider {
		switch msg.String() {
		case "ctrl+i":
			m.toggleMetadata()
			return nil
		case "i":
			m.info = infoOverlay{visible: true}
			return nil
		}
	}

	switch m.focus {
	case focusProvider:
		return m.handleProviderPaneKey(msg)
	case focusSpeed:
		return m.handleSpeedKey(msg)
	case focusProvPill:
		return m.handleProvPillKey(msg)
	}
	return m.handleMainKey(msg)
}

// openAuthCodeInput shows the code input. Enter there runs the handshake.
func (m *Model) openAuthCodeInput() tea.Cmd {
	m.authCode = authCodeState{active: true, name: m.provider.Name()}
	if ca, ok := provider.As[provider.CodeAuthenticator](m.provider); ok {
		m.authCode.hint = ca.Prompt()
	}
	return nil
}

// handleAuthCodeKey owns the input of the one-time code overlay.
func (m *Model) handleAuthCodeKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.Code {
	case tea.KeyEscape:
		m.authCode.active = false
	case tea.KeyEnter:
		code := strings.TrimSpace(m.authCode.input)
		ca, ok := provider.As[provider.CodeAuthenticator](m.provider)
		if !ok {
			m.authCode.active = false
			return nil
		}
		if code == "" {
			m.authCode.err = "Enter the code the app received."
			return nil
		}
		m.authCode.active = false
		m.provPane.signIn = false
		m.provPane.loading = true
		m.err = nil
		return authenticateCodeCmd(ca, code, m.authCode.name, nextRequest(&m.requests.auth))
	default:
		if m.editText("auth-code", &m.authCode.input, msg) {
			m.authCode.err = ""
		}
	}
	return nil
}

// undoScope names the edit that Ctrl+Z undoes. Each scope has its own record.
type undoScope uint8

const (
	undoQueueEdit undoScope = iota
	undoManagerEdit
	undoEQCurve
)

func (m *Model) undoScope() undoScope {
	if m.plManager.visible {
		return undoManagerEdit
	}
	if mode, _ := m.commandContext(); mode == commandModeEQ && m.eqUndo != nil {
		return undoEQCurve
	}
	return undoQueueEdit
}

// handleGlobalKey processes the keys that work over every overlay and focus:
// quit, undo and the keymap. While the terminal is too small, it takes every
// key and quits on q or ctrl+c. The screen shows only the too-small notice
// then, so no key may change hidden state. ok is false when the key goes on
// to the overlays and the focused area.
func (m *Model) handleGlobalKey(msg tea.KeyPressMsg) (cmd tea.Cmd, ok bool) {
	if msg.String() == "ctrl+c" {
		return m.quit(), true
	}
	if m.width > 0 && m.layout.tooSmall() {
		if msg.String() == "q" {
			return m.quit(), true
		}
		return nil, true
	}
	switch msg.String() {
	case "ctrl+z":
		if m.promptCommands() != nil {
			return nil, true
		}
		switch m.undoScope() {
		case undoManagerEdit:
			return m.plMgrUndoLast(), true
		case undoEQCurve:
			m.undoEQ()
			return nil, true
		}
		return m.undoLast(), true
	case "?", "ctrl+k":
		if msg.String() == "?" && !m.questionHelpAvailable() {
			return nil, false
		}
		if !m.keymap.visible {
			m.openKeymap()
			return nil, true
		}
	}
	return nil, false
}

// handleProviderPaneKey processes a key press while the provider pane has
// the focus.
func (m *Model) handleProviderPaneKey(msg tea.KeyPressMsg) tea.Cmd {
	// The location question owns the keyboard until it is answered: it is
	// a yes/no about the listener's own data, so it must not be dismissed
	// by a stray key that happens to mean something else in this pane.
	if m.provPane.askLoc {
		switch msg.String() {
		case "y", "Y", "enter":
			return m.answerLocationPrompt(true)
		case "n", "N":
			return m.answerLocationPrompt(false)
		case "esc":
			// An answer is saved for good, so Esc gives none. The row stays.
			m.provPane.askLoc = false
		default:
			m.status.Show("Answer y for yes, n for no. Esc closes the question.", statusTTLShort)
		}
		return nil
	}

	if m.provPane.picking {
		return m.handleChatPickerKey(msg)
	}

	if cmd, ok := m.providerShortcut(msg.String()); ok {
		return cmd
	}
	switch msg.String() {
	case "\\", "Z", "alt+t", "alt+l":
		return m.listeningControl(msg.String())
	case "alt+r":
		return m.requestSourceResume()
	case "u":
		m.urlInput = urlInputState{active: true}
	case "q":
		return m.quitKey()
	case "F":
		m.openSubsOverlay()
	case "l":
		return m.loadLatestFromProviderList()
	case "a":
		return m.appendShowFromProviderList()
	case "p":
		if m.localProvider != nil {
			m.openPlaylistManager()
		}
	case "up", "k":
		m.providerMoveUp()
	case "down", "j":
		m.providerMoveDown()
		// Auto-load next catalog page when scrolling near the bottom.
		return m.maybeLoadCatalogBatch()
	case "enter":
		if m.provPane.signIn {
			if _, ok := provider.As[provider.CodeAuthenticator](m.provider); ok {
				// A typed code needs the input first; the handshake waits
				// for it on the live connection.
				return m.openAuthCodeInput()
			}
			if auth, ok := provider.As[playlist.Authenticator](m.provider); ok {
				m.provPane.signIn = false
				m.provPane.loading = true
				m.err = nil
				return authenticateProviderCmd(auth, m.provider.Name(), nextRequest(&m.requests.auth))
			}
		}
		if m.canOpenProviderList(m.provPane.cursor) {
			return m.openProviderList(m.provPane.cursor)
		}
	case "tab", "shift+tab":
		// Leave the content-first provider layout before choosing a control;
		// the playback pane may be closed or too short to show every setting.
		m.focus = focusPlaylist
		m.recomputeLayout()
		if msg.String() == "shift+tab" {
			m.focus = m.previousMainFocus(focusPlaylist)
		} else {
			m.focus = m.nextMainFocus(focusPlaylist)
		}
	case "esc", "backspace", "b":
		// Clear completed results or cancel a search still in flight.
		if cs, ok := provider.As[provider.CatalogSearcher](m.provider); ok && (m.provSearch.loading || cs.IsSearching()) {
			return m.restoreCatalog(cs)
		}
		m.leaveOpeningList()
		// Leave even with an empty playlist. Starting with nothing to play
		// is what opens this view (StartInProvider), so gating the way out
		// on a loaded playlist made the launch screen inescapable.
		m.focus = focusPlaylist
	case "/":
		m.provSearch.active = true
		m.provSearch.query = ""
		m.updateProvSearch()
	case "ctrl+r":
		return m.refreshActiveProvider(false)
	case "f":
		return m.toggleProviderFavorite()
	case "o":
		return m.openFileBrowser()
	case "N":
		// Provider-pane browsing must stay scoped to the provider being
		// viewed. Falling back to another registered browser can otherwise
		// send (for example) Spotify's pane into Mixcloud.
		if providerSupportsBrowse(m.provider) {
			return m.openNavBrowser(m.provider)
		}
	case "pgup", "ctrl+u":
		m.providerPageUp()
	case "pgdown", "ctrl+d":
		m.providerPageDown()
		return m.maybeLoadCatalogBatch()
	case "g", "home":
		m.providerToTop()
	case "G", "end":
		m.providerToBottom()
		return m.maybeLoadCatalogBatch()
	case "ctrl+j":
		m.openJumpMode()
	case "ctrl+x":
		m.toggleExpandedView()
	case "ctrl+f":
		m.openProviderSearch()
	case "ctrl+p":
		if _, ok := provider.As[provider.ChatFilter](m.provider); ok {
			return m.startChatPicker()
		}
	default:
		return m.playerKey(msg.String())
	}
	return nil
}

// handleProvPillKey processes a key press while the source pills have the
// focus.
func (m *Model) handleProvPillKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "\\", "Z", "alt+t", "alt+l":
		return m.listeningControl(msg.String())
	case "q":
		return m.quitKey()
	case "left", "h":
		if m.provPillIdx > 0 {
			m.provPillIdx--
		}
	case "right", "l":
		if m.provPillIdx < len(m.providers)-1 {
			m.provPillIdx++
		}
	case "enter":
		return m.switchProvider(m.provPillIdx)
	case "tab":
		m.focus = m.nextMainFocus(focusProvPill)
	case "shift+tab":
		m.focus = m.previousMainFocus(focusProvPill)
	case "esc", "backspace", "b":
		m.focus = focusPlaylist
	default:
		return m.playerKey(msg.String())
	}
	return nil
}

// handleMainKey processes a key press for the playlist and the focused
// playback controls. It forwards the keys that it does not handle to plugins.
func (m *Model) handleMainKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.pendingRatingActive {
		m.pendingRatingActive = false
		m.pendingRatingExpiresAt = time.Time{}
		m.status.Clear()
		if s := msg.String(); m.focus == focusPlaylist && len(s) == 1 && s[0] >= '0' && s[0] <= '5' {
			return m.rateSelectedTrack(int(s[0] - '0'))
		}
	}
	if msg.String() == "*" && m.focus == focusPlaylist {
		m.pendingSeekActive = false
		m.pendingSeekExpiresAt = time.Time{}
		m.pendingRatingActive = true
		m.pendingRatingExpiresAt = time.Now().Add(time.Duration(statusTTLMedium))
		m.status.Activityf(statusTTLMedium, "* then 0-5 -> rate selected track")
		return nil
	}

	// Vim-style count prefix: a digit primes a pending percentage; the next `j`
	// jumps there (e.g. `7j` → 70%). Any other key cancels and runs normally.
	if s := msg.String(); m.focus == focusPlaylist && len(s) == 1 && s[0] >= '0' && s[0] <= '9' {
		m.pendingSeekActive = true
		m.pendingSeekPct = int(s[0] - '0')
		m.pendingSeekExpiresAt = time.Now().Add(time.Duration(statusTTLMedium))
		m.status.Activityf(statusTTLMedium, "%dj -> seek to %d%%", m.pendingSeekPct, m.pendingSeekPct*10)
		return nil
	}
	if m.pendingSeekActive {
		pct := m.pendingSeekPct
		m.pendingSeekActive = false
		m.pendingSeekExpiresAt = time.Time{}
		m.status.Clear()
		if msg.String() == "j" && m.focus == focusPlaylist {
			if dur := m.player.Duration(); dur > 0 {
				return m.seekAbsolute(dur * time.Duration(pct) / 10)
			}
			return nil
		}
	}

	// Focused settings reuse the global actions below, including notifications,
	// config persistence, and gapless rearming.
	key := msg.String()
	if m.focus == focusSort {
		switch key {
		case "left", "h", "down", "j":
			m.cycleSort(-1)
			return m.rearmStalePreload()
		case "right", "l", "up", "k", "enter":
			m.cycleSort(1)
			return m.rearmStalePreload()
		}
	}
	switch m.focus {
	case focusVolume:
		switch key {
		case "left", "h", "down", "j":
			key = "-"
		case "right", "l", "up", "k":
			key = "+"
		}
	case focusShuffle:
		switch key {
		case "left", "h", "down", "j", "right", "l", "up", "k", "enter":
			key = "z"
		}
	case focusRepeat:
		switch key {
		case "left", "h", "down", "j":
			return m.stepRepeat(-1)
		case "right", "l", "up", "k", "enter":
			key = "r"
		}
	}

	if cmd, ok := m.providerShortcut(key); ok {
		return cmd
	}
	if cmd, ok := m.settingKey(key); ok {
		return cmd
	}
	switch key {
	case "\\", "Z", "alt+t", "alt+l":
		return m.listeningControl(key)
	case "alt+n":
		m.jumpToPlaying()
	case "alt+r":
		return m.requestSourceResume()
	case "q":
		return m.quitKey()
	case "ctrl+r":
		if failed := m.retryableLoad(); failed != nil {
			return failed.retry(m)
		}
		// The playlist view reloads only an open provider playlist that
		// keeps its ID across Refresh.
		return m.refreshActiveProvider(true)
	case "esc", "backspace", "b":
		if m.focus == focusPlaylist {
			if m.provider != nil {
				// Keep current expanded/collapsed height mode when switching focus.
				m.focus = focusProvider
				// The Local source has no provider pane list; show its manager.
				m.ensureLocalManager()
			}
		} else {
			m.focus = focusPlaylist
		}

	case "space":
		return m.togglePlayPause()

	case ">", ".":
		return m.skipNext()

	case "<", ",":
		return m.skipPrev()

	case "left":
		if m.focus == focusEQ {
			if m.eqCursor > 0 {
				m.eqCursor--
			}
		} else {
			return m.doSeek(-5 * time.Second)
		}

	case "shift+left":
		return m.doSeek(-m.seekStepLarge)

	case "right":
		if m.focus == focusEQ {
			if m.eqCursor < eqBandCount-1 {
				m.eqCursor++
			}
		} else {
			return m.doSeek(5 * time.Second)
		}

	case "shift+right":
		return m.doSeek(m.seekStepLarge)

	case "f":
		return m.togglePlaylistStar()

	case "shift+up", "shift+down":
		if m.focus == focusPlaylist {
			to := m.plCursor + 1
			if key == "shift+up" {
				to = m.plCursor - 1
			}
			cmd, _ := m.moveTrack(m.plCursor, to)
			return cmd
		}

	case "ctrl+o":
		if m.focus == focusPlaylist {
			cmd, _ := m.reverseTracks()
			return cmd
		}

	case "up", "k":
		if m.focus == focusEQ {
			m.eqBandKey(1)
		} else {
			if row := m.plCursorRow(); row > 0 {
				m.setPlCursorRow(row - 1)
			} else if m.playlist.Len() > 0 {
				m.setPlCursorRow(m.playlist.Len() - 1)
			}
		}

	case "down", "j":
		if m.focus == focusEQ {
			m.eqBandKey(-1)
		} else {
			if row := m.plCursorRow(); row < m.playlist.Len()-1 {
				m.setPlCursorRow(row + 1)
			} else if m.playlist.Len() > 0 {
				m.setPlCursorRow(0)
			}
		}

	case "pgup", "ctrl+u":
		if row := m.plCursorRow(); m.focus == focusPlaylist && row > 0 {
			visible := max(1, m.effectivePlaylistVisible())
			m.setPlCursorRow(row - min(row, visible))
		}

	case "pgdown", "ctrl+d":
		if row := m.plCursorRow(); m.focus == focusPlaylist && row < m.playlist.Len()-1 {
			visible := max(1, m.effectivePlaylistVisible())
			m.setPlCursorRow(min(m.playlist.Len()-1, row+visible))
		}

	case "g", "home":
		if m.focus == focusPlaylist && m.plCursorRow() != 0 {
			m.setPlCursorRow(0)
		}

	case "G", "end":
		if m.focus == focusPlaylist && m.playlist.Len() > 0 && m.plCursorRow() != m.playlist.Len()-1 {
			m.setPlCursorRow(m.playlist.Len() - 1)
		}

	case "enter":
		if m.focus == focusPlaylist {
			// While this exact track is still buffering, Enter only ends a
			// pause. A track from before this list is another one.
			if m.buffering && !m.playbackDetached && m.plCursor == m.playlist.Index() {
				return m.play()
			}
			return m.playIndex(m.plCursor)
		}

	case "+", "=":
		m.volumeKey(1)

	case "-":
		m.volumeKey(-1)

	case "tab":
		m.focus = m.nextMainFocus(m.focus)
	case "shift+tab":
		m.focus = m.previousMainFocus(m.focus)

	case "h":
		if m.focus == focusEQ && m.eqCursor > 0 {
			m.eqCursor--
		}

	case "l":
		if m.focus == focusEQ && m.eqCursor < eqBandCount-1 {
			m.eqCursor++
		}

	case "a":
		if m.focus == focusPlaylist {
			return m.toggleQueuedTrack(m.plCursor)
		}

	case "w":
		if m.focus == focusPlaylist && m.plCursor >= 0 && m.plCursor < m.playlist.Len() {
			if track, ok := m.playlist.Track(m.plCursor); ok {
				m.openPlaylistPicker([]playlist.Track{track}, "Track: "+track.DisplayName())
			}
		}

	case "A":
		if m.focus == focusPlaylist {
			m.queue.visible = true
			m.queue.cursor = 0
			m.queue.scroll = 0
			m.queue.confirmClear = false
		}

	case "F":
		m.openSubsOverlay()

	case "ctrl+s":
		return m.saveTrack()

	case "/":
		m.search.active = true
		m.search.query = ""
		m.prevFocus = m.focus
		m.focus = focusSearch
		// Search now renders in the playlist region; recompute chrome so the
		// search header/help are reflected in the visible-row budget.
		m.refreshChrome()
		m.applyHeightMode()
		m.updateSearch()

	case "ctrl+f":
		m.openProviderSearch()

	case "ctrl+j":
		m.openJumpMode()
	case "p":
		if m.localProvider != nil {
			m.openPlaylistManager()
		}

	case "y":
		if m.lyrics.visible {
			m.closeLyrics()
			return nil
		}
		m.lyrics.visible = true
		return m.retryLyrics()

	case "o":
		return m.openFileBrowser()

	case "u":
		m.urlInput = urlInputState{active: true}

	case "N":
		if cmd, ok := m.openSelectedTrackArtistBrowser(); ok {
			return cmd
		}
		if providerSupportsBrowse(m.provider) {
			return m.openNavBrowser(m.provider)
		}

	case "ctrl+h":
		if m.playlist.Shuffled() {
			m.status.Warning(shuffleHeadersWarning, statusTTLShort)
			return nil
		}
		m.toggleAlbumHeadersManual()
		m.adjustScroll()

	case "ctrl+g":
		m.toggleHelpBar()
		m.adjustScroll()

	case "ctrl+b":
		m.toggleSettingsPane()
		m.adjustScroll()

	case "ctrl+x":
		if !m.simplified && m.focus == focusPlaylist {
			m.toggleExpandedView()
		}

	case "x":
		if m.focus == focusPlaylist {
			var cmd tea.Cmd
			m.keepPlCursorRow(func() { cmd, _ = m.removeTrack(m.plCursor, true) })
			return cmd
		}

	case "d":
		return m.openDevicePicker()

	default:
		if m.pluginMgr != nil {
			m.pluginMgr.EmitKey(msg.String())
		}
	}

	return nil
}

// handleInfoKey processes key presses while the track info overlay is open.
func (m *Model) handleInfoKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "i", "q":
		m.info.visible = false
	case "ctrl+i":
		m.info.visible = false
		m.toggleMetadata()
	case "up", "k":
		if m.info.scroll > 0 {
			m.info.scroll--
		}
	case "down", "j":
		m.info.scroll++
		m.infoMaybeAdjustScroll()
	}
	return nil
}

// handleLyricsKey processes key presses while the lyrics overlay is open.
func (m *Model) handleLyricsKey(msg tea.KeyPressMsg) tea.Cmd {
	if cmd, ok := m.playbackKey(msg.String()); ok {
		return cmd
	}
	switch msg.String() {
	case "esc", "y", "q":
		m.closeLyrics()
	case "r":
		return m.retryLyrics()
	case "[":
		if m.lyricsSyncable() && m.lyricsHaveTimestamps() {
			return m.nudgeLyricsOffset(-250 * time.Millisecond)
		}
	case "]":
		if m.lyricsSyncable() && m.lyricsHaveTimestamps() {
			return m.nudgeLyricsOffset(250 * time.Millisecond)
		}
	case "up", "k":
		if !(m.lyricsSyncable() && m.lyricsHaveTimestamps()) && m.lyrics.scroll > 0 {
			m.lyrics.scroll--
		}
	case "down", "j":
		if !(m.lyricsSyncable() && m.lyricsHaveTimestamps()) {
			maxScroll := max(len(m.lyrics.lines)-1, 0)
			if m.lyrics.scroll < maxScroll {
				m.lyrics.scroll++
			}
		}
	case "ctrl+x":
		m.toggleExpandedView()
	}
	return nil
}

// playerKey runs the keys of the player in an area beside the playlist, so
// they work the same there.
func (m *Model) playerKey(key string) tea.Cmd {
	if cmd, ok := m.playbackKey(key); ok {
		return cmd
	}
	cmd, _ := m.settingKey(key)
	return cmd
}

// settingKey runs the stop key and the keys of the settings and the
// visualizer. It reports false for any other key.
func (m *Model) settingKey(key string) (tea.Cmd, bool) {
	switch key {
	case "s":
		m.stopByUser()
	case "z":
		cmd := m.setShuffle(!m.playlist.Shuffled())
		if m.playlist.Shuffled() {
			m.showHiddenMode("Shuffle")
		} else {
			m.showHiddenMode("Shuffle: Off")
		}
		return cmd, true
	case "r":
		return m.stepRepeat(1), true
	case "m":
		on := !m.player.Mono()
		text := "Mono off"
		if on {
			text = "Mono on"
		}
		m.status.Show(text, statusTTLShort)
		m.setMono(on)
	case "]":
		m.speedKey(0.25)
	case "[":
		m.speedKey(-0.25)
	case "e":
		m.eqPresetKey(m.cycleEQPreset)
	case "alt+e":
		m.eqPresetKey(m.previousEQPreset)
	case "t":
		m.openThemePicker()
	case "v":
		if !m.simplified {
			m.visualizerKey()
		}
	case "ctrl+v":
		if !m.simplified {
			m.openVisPicker()
		}
	case "V":
		if !m.simplified {
			m.fullVis = !m.fullVis
			m.recomputeLayout()
		}
	default:
		return nil, false
	}
	return nil, true
}

func (m *Model) stepRepeat(step playlist.RepeatMode) tea.Cmd {
	const modes = playlist.RepeatOne + 1
	cmd := m.setRepeat((m.playlist.Repeat() + step + modes) % modes)
	m.showHiddenMode("Repeat: " + m.playlist.Repeat().String())
	return cmd
}

// playbackKey runs the playback keys that the lyrics overlay, the full-screen
// visualizer and playerKey share. It reports false for any other key.
func (m *Model) playbackKey(key string) (tea.Cmd, bool) {
	switch key {
	case "space":
		return m.togglePlayPause(), true
	case ">", ".":
		return m.skipNext(), true
	case "<", ",":
		return m.skipPrev(), true
	case "left":
		return m.doSeek(-5 * time.Second), true
	case "shift+left":
		return m.doSeek(-m.seekStepLarge), true
	case "right":
		return m.doSeek(5 * time.Second), true
	case "shift+right":
		return m.doSeek(m.seekStepLarge), true
	case "+", "=":
		m.volumeKey(1)
		return nil, true
	case "-":
		m.volumeKey(-1)
		return nil, true
	}
	return nil, false
}

// volumeKey changes the volume by delta dB. A message shows the new value in
// the layouts that have no volume row.
func (m *Model) volumeKey(delta float64) {
	m.adjustVolume(delta)
	if m.fullVis || m.layout.tier == layoutMinimal || m.usesSimplifiedLayout() || m.usesContentFirstLayout() {
		m.status.Showf(statusTTLShort, "Volume %s dB", gainText(m.player.Volume()))
	}
}

// eqKeysOn reports whether e and Alt+E change the EQ preset. They do nothing
// in the layouts that never show the EQ.
func (m *Model) eqKeysOn() bool {
	return !m.simplified && m.layout.tier != layoutMinimal
}

// eqPresetKey switches the EQ preset with change. A message shows the new
// preset while the Settings pane is closed, and in the provider pane.
func (m *Model) eqPresetKey(change func()) {
	if !m.eqKeysOn() {
		return
	}
	change()
	m.scheduleEQSave()
	if m.layout.closedSettings || m.usesContentFirstLayout() {
		m.status.Show("EQ "+m.EQPresetName(), statusTTLShort)
	}
}

// showHiddenMode shows a new shuffle or repeat mode as a message when neither
// the Settings pane nor a header badge shows it.
func (m *Model) showHiddenMode(mode string) {
	if m.layout.twoColumn || m.status.text != "" && m.status.kind == feedbackError {
		return
	}
	if m.usesSimplifiedLayout() || m.usesContentFirstLayout() || !strings.Contains(m.renderPlaybackHeader(), "["+mode+"]") {
		m.status.Show(mode, statusTTLShort)
	}
}

// speedKey changes the speed by delta. A message shows the new value in the
// layouts that have no speed row. The message of setSpeed stays for a track that
// does not play at the new speed.
func (m *Model) speedKey(delta float64) {
	m.changeSpeed(delta)
	speed := m.player.Speed()
	if speed != m.player.TrackSpeed() {
		return
	}
	if m.layout.closedSettings || m.usesSimplifiedLayout() || m.usesContentFirstLayout() {
		m.status.Showf(statusTTLShort, "Speed %gx", speed)
	}
}

// visualizerKey switches to the next visualizer and names it, because the
// choice is saved at once.
func (m *Model) visualizerKey() {
	if m.cycleVisualizer() == nil {
		m.status.Show("Visualizer: "+m.vis.ModeName(), statusTTLShort)
	}
}

func (m *Model) exitFullVisualizer() {
	m.fullVis = false
	m.recomputeLayout()
}

func (m *Model) handleFullVisualizerKey(msg tea.KeyPressMsg) tea.Cmd {
	if cmd, ok := m.playbackKey(msg.String()); ok {
		return cmd
	}
	switch msg.String() {
	case "\\", "Z", "alt+t", "alt+l":
		return m.listeningControl(msg.String())
	case "esc", "backspace", "b", "V", "q":
		m.exitFullVisualizer()
	case "v":
		m.visualizerKey()
	case "f":
		m.pureVis = !m.pureVis
		m.recomputeLayout()
	case "t":
		// Hide the episode name so the full-screen visualizer can be put on a
		// shared screen without naming what is playing.
		m.hideTrackInfo = !m.hideTrackInfo
	default:
		// Plugin bindings are global: a pomodoro or sleep-timer key is about
		// the session, not about which screen happens to be open. Without
		// this, every plugin key is dead in the full-screen visualizer —
		// which is exactly where a plugin visualizer is being watched.
		if m.pluginMgr != nil {
			m.pluginMgr.EmitKey(msg.String())
		}
	}
	return nil
}

// saveTrack saves the current track in the configured downloads directory.
// The save runs in a tea.Cmd, so neither a yt-dlp download nor a file
// copy blocks the Update goroutine. IPC save uses the same routine.
func (m *Model) saveTrack() tea.Cmd {
	track, idx := m.currentPlaybackTrack()
	if idx < 0 {
		m.status.Warning("Nothing to save", statusTTLShort)
		return nil
	}
	download := tracksave.NeedsDownload(track)
	if download {
		m.status.Clear()
		m.save.startDownload()
	}
	directory := m.downloadsDirectory
	saves := &m.ensureRuntime().saves
	return func() tea.Msg {
		path, err := saves.Save(context.Background(), track, directory)
		return trackSavedMsg{path: path, err: err, download: download}
	}
}

// StopSaves cancels the saves that still run and waits up to timeout for their
// end. main calls it after the program ends, so no yt-dlp outlives cliamp.
func (m Model) StopSaves(timeout time.Duration) {
	if m.rt != nil {
		m.rt.saves.Stop(timeout)
	}
}

func (m *Model) openJumpMode() {
	m.jump = jumpState{active: true}
}

func (m *Model) closeJumpMode() {
	m.jump = jumpState{}
}

// handleJumpKey processes key presses while in jump-time mode.
func (m *Model) handleJumpKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.Code {
	case tea.KeyEscape:
		m.closeJumpMode()
		return nil
	case tea.KeyEnter:
		target, err := parseJumpTarget(m.jump.input)
		if err != nil {
			m.jump.err = "Invalid jump: " + err.Error()
			m.status.Warning(m.jump.err, statusTTLDefault)
			return nil
		}
		if m.buffering {
			m.jump.err = "The track still loads."
			m.status.Warning(m.jump.err, statusTTLDefault)
			return nil
		}
		if !m.player.Seekable() {
			m.jump.err = "This track cannot be seeked."
			m.status.Warning(m.jump.err, statusTTLDefault)
			return nil
		}
		if dur := m.player.Duration(); dur > 0 && target > dur {
			m.jump.err = fmt.Sprintf("Jump exceeds track duration (%s).", formatClock(dur))
			m.status.Warning(m.jump.err, statusTTLDefault)
			return nil
		}
		cmd, err := m.trySeekAbsolute(target)
		if err != nil {
			m.jump.err = "Seek failed: " + err.Error()
			m.status.Warning(m.jump.err, statusTTLDefault)
			return nil
		}
		m.closeJumpMode()
		return cmd
	}

	if m.editText("jump", &m.jump.input, msg) {
		m.jump.err = ""
	}
	return nil
}

// toggleExpandedView toggles the UI between default and expanded height.
func (m *Model) toggleExpandedView() {
	m.heightExpanded = !m.heightExpanded
	m.applyHeightMode()
	m.adjustScroll()
}

// handlePaste sends pasted text to the text field of the top overlay, as
// handleKey sends keys. With no overlay open, the provider filter takes it
// while the provider pane has the focus.
func (m *Model) handlePaste(content string) tea.Cmd {
	content = terminalText(content)
	if s := m.pluginScreen; s != nil {
		if f := s.input(); f != nil && len(f.Value)+len(content) <= 8192 {
			m.insertText("plugin:"+f.Key, &f.Value, content)
		}
		return nil
	}
	if m.pluginSelect != nil {
		return nil
	}
	if content == "" || (m.width > 0 && m.layout.tooSmall()) {
		return nil
	}
	if spec, ok := m.topOverlay(); ok {
		if spec.paste != nil {
			spec.paste(m, content)
		}
		return nil
	}

	if m.provSearch.active && m.focus == focusProvider {
		m.insertText("provider-search", &m.provSearch.query, content)
		if _, ok := provider.As[provider.CatalogSearcher](m.provider); !ok {
			m.updateProvSearch()
		}
		return nil
	}

	return nil
}

// handleURLInputKey processes key presses while in URL input mode.
func (m *Model) handleURLInputKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.Code {
	case tea.KeyEscape:
		m.urlInput.active = false
	case tea.KeyEnter:
		input := strings.TrimSpace(m.urlInput.input)
		if input != "" {
			m.urlInput.active = false
			return resolveURLCmdGen(input, true, m.startFeedLoad("Loading URL..."))
		}
		m.urlInput.err = "Enter a URL."
	default:
		if m.editText("url", &m.urlInput.input, msg) {
			m.urlInput.err = ""
		}
	}
	return nil
}

// openDevicePicker shows the audio device picker and lists the devices, because
// a device can connect or disconnect at any time. The picker renders above any
// open overlay.
func (m *Model) openDevicePicker() tea.Cmd {
	m.devicePicker = devicePickerState{visible: true, loading: true}
	return listDevicesCmd(m.audioDevice, nextRequest(&m.requests.devices))
}
