package model

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/external/radio"
	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/ui"
)

// Marquee for the now-playing title. A name that fits its row is drawn as it
// is; a longer one loops through marqueeGap so its end and its restart do not
// run together, and holds at the start of every pass for marqueeHoldTicks so
// the beginning stays readable. titleScrollInterval is how often it advances.
const (
	marqueeGap          = "   ·   "
	marqueeHoldTicks    = 8
	titleScrollInterval = 200 * time.Millisecond
)

// favHeart is the small, text-presentation favorite heart used everywhere the
// UI shows favorite state (track rows, header badge, status messages).
const favHeart = "♥\uFE0E"

// playedMarker and partialMarker flag an episode listened to the end and one
// stopped part-way. Both carry the text variation selector so terminals render
// them one cell wide, as favHeart does.
const (
	playedMarker  = "\u2713\uFE0E"
	partialMarker = "\u25D1\uFE0E"
)

// Seek-bar glyphs. Played cells are heavy and the unplayed remainder light, so
// the two differ in weight and not only in color, and a round head marks the
// position outright instead of leaving it to the boundary between them.
const (
	seekFillGlyph  = "━"
	seekHeadGlyph  = "●"
	seekEmptyGlyph = "─"
)

// Toggle feedback marks for the status bar. Rendered per call, not stored, so
// they pick up favMarkerStyle/favRemovedStyle as rebuildModelStyles leaves
// them after a theme change. Both call sites are key handlers, not the render
// loop.
func favAddedMark() string { return favMarkerStyle.Render(favHeart) }

func favRemovedMark() string { return favRemovedStyle.Render(favHeart) }

// providerEmptyStateHint, keyed by provider config key (activeProviderKey),
// returns the remediation hint under the generic "No playlists in X" message.
var providerEmptyStateHint = map[string]string{
	"cliamp":         "Press Ctrl+R to reload, or pick another provider with Tab + Source.",
	providerKeyLocal: "Add .toml playlists to ~/.config/cliamp/playlists/.",
	providerKeyRadio: "Press Ctrl+R to reload the station directory.",
	"podcast":        "Press Ctrl+R to reload the top shows.",
	"spotify":        "Press Ctrl+R to reload, or run `cliamp spotify reset` to sign in again.",
	"navidrome":      "Verify [navidrome] url/username/password in config.toml.",
	"jellyfin":       "Verify [jellyfin] url and token in config.toml.",
	"emby":           "Verify [emby] url and token or username/password in config.toml.",
	"audiobookshelf": "Verify [audiobookshelf] url and token or username/password in config.toml.",
	"plex":           "Verify [plex] server URL and token or library filter in config.toml.",
	"yt":             "Install yt-dlp for video audio, then press Ctrl+R to reload.",
	"youtube":        "Install yt-dlp for video audio, then press Ctrl+R to reload.",
	"ytmusic":        "Press Ctrl+R to reload, or run `cliamp setup` to set up YouTube Music.",
	"soundcloud":     "Set [soundcloud] user in config.toml to browse a profile.",
	"netease":        "Run `cliamp setup` and configure NetEase browser cookies.",
	"qobuz":          "Press Ctrl+R to retry, or run `cliamp qobuz reset`.",
	"tidal":          "Press Ctrl+R to retry, or run `cliamp tidal reset`.",
	"mixcloud":       "Set [mixcloud] username in config.toml for account views.",
	"lyrion":         "Only saved server playlists show here. Press N to browse.",
	"yandex":         "Verify [yandex] token in config.toml.",
}

// renderProviderEmptyState explains why the playlists pane is empty for the
// current provider and offers a remediation hint. Always pads to budget so the
// pane height stays stable.
func (m Model) renderProviderEmptyState(budget int) string {
	name := "this provider"
	if m.provider != nil {
		name = m.provider.Name()
	}
	if m.providerCatalogSearching() {
		found := "  No results."
		if m.provSearch.query != "" {
			found = fmt.Sprintf("  No results for %q.", m.provSearch.query)
		}
		lines := []string{dimStyle.Render(found), ""}
		if command, ok := m.findCommand(commandModeProvider, "esc"); ok {
			lines = append(lines, fitHelpLine(dimStyle.Render("  Press ")+helpKeyStyle.Render(" "+command.KeyLabel+" ")+dimStyle.Render(" to clear the search."), m.layout.panelWidth))
		}
		return strings.Join(fitLines(lines, budget), "\n")
	}
	lines := []string{
		dimStyle.Render(fmt.Sprintf("  No playlists in %s.", name)),
		"",
	}
	if _, searchable := m.provider.(provider.CatalogSearcher); searchable {
		lines = append(lines,
			dimStyle.Render("  Press ")+helpKeyStyle.Render(" / ")+dimStyle.Render(" to search."))
	} else if _, searchable := m.provider.(provider.Searcher); searchable {
		lines = append(lines,
			dimStyle.Render("  Press ")+helpKeyStyle.Render(" Ctrl+F ")+dimStyle.Render(" to search."))
	}
	if key := m.activeProviderKey(); key != "" {
		if hint, ok := providerEmptyStateHint[key]; ok {
			lines = append(lines, dimStyle.Render("  "+hint))
		} else {
			lines = append(lines, dimStyle.Render("  Press Ctrl+R to reload, or run `cliamp setup` to configure services."))
		}
	}
	return strings.Join(fitLines(lines, budget), "\n")
}

// providerRowStyle picks the prefix and style for a provider-list row.
// Cursor takes precedence; "currently loaded" gets the active-track style and
// the ▶ prefix so users can see at a glance which playlist is in the queue.
func (m Model) providerRowStyle(p playlist.PlaylistInfo, isCursor bool) (string, lipgloss.Style) {
	if isCursor {
		return "> ", playlistSelectedStyle
	}
	if m.isProviderRowActive(p) {
		return "▶ ", playlistActiveStyle
	}
	return "  ", playlistItemStyle
}

// isProviderRowActive reports whether the given playlist is the one whose
// tracks are currently loaded into the player.
func (m Model) isProviderRowActive(p playlist.PlaylistInfo) bool {
	if m.activeProviderPlaylistID != "" && m.activeProviderPlaylistID == p.ID {
		return true
	}
	if m.loadedPlaylist != "" && m.loadedPlaylist == p.Name {
		return true
	}
	return false
}

// providerRowLabel formats a provider-list row, appending live listener
// counts on cliamp radio channel rows. Any other provider renders the plain
// playlist label.
func (m Model) formatProviderRowLine(p playlist.PlaylistInfo, isCursor bool) string {
	prefix, style := m.providerRowStyle(p, isCursor)
	return style.Render(m.providerRowLabel(prefix, p))
}

func (m Model) providerRowLabel(prefix string, p playlist.PlaylistInfo) string {
	if m.provPane.picking && !m.provPane.pickLoad {
		box := "[ ] "
		if m.provPane.picked[p.ID] {
			box = "[x] "
		}
		prefix += box
	}
	if _, ok := m.provider.(*radio.ChannelProvider); !ok {
		return playlistLabel(prefix, p)
	}
	if suffix := m.radioListenerSuffix(p.ID); suffix != "" {
		return playlistLabel(prefix, p) + " · " + suffix
	}
	return playlistLabel(prefix, p)
}

// radioListenerSuffix names the live audience of one cliamp channel: the
// fetched count plus one optimistic listener while that channel plays, since
// the server only learns about this listener on its next poll. Unknown
// counts (never fetched or failed) show nothing, never zero; a known zero
// reads as quiet.
func (m Model) radioListenerSuffix(id string) string {
	count := 0
	known := false
	if m.radioListeners != nil {
		count, known = m.radioListeners[id], true
	}
	if m.radioPlayingHere(id) {
		count++
		known = true
	}
	if !known {
		return ""
	}
	if count > 0 {
		return fmt.Sprintf("● %d listening now", count)
	}
	return "○ quiet right now"
}

// radioPlayingHere reports whether the given cliamp channel is the audible
// one. It guards a nil engine so empty test models can render rows.
func (m Model) radioPlayingHere(id string) bool {
	if m.activeProviderPlaylistID == "" || m.activeProviderPlaylistID != id {
		return false
	}
	if m.player == nil {
		return false
	}
	return m.player.IsPlaying() || m.buffering
}

// playlistLabel formats a playlist entry, omitting fields the provider didn't
// supply. Track count and total duration are appended when available. The
// Favorites virtual playlist always shows its count — it stays listed even
// when empty, and a bare name would look broken. Directory-backed playlists
// hide the duration: their track counts are cheap estimates, so a runtime
// total would be misleading.
func playlistLabel(prefix string, p playlist.PlaylistInfo) string {
	out := prefix + terminalText(p.Name)
	var parts []string
	if p.TrackCount > 0 || p.Name == favorites.PlaylistName && p.ID == favorites.PlaylistName {
		parts = append(parts, fmt.Sprintf("%d tracks", p.TrackCount))
	}
	if p.DirSourceCount == 0 {
		if d := formatPlaylistDuration(p.DurationSecs); d != "" {
			parts = append(parts, d)
		}
	}
	if len(parts) > 0 {
		out += " · " + strings.Join(parts, " · ")
	}
	return out
}

// View renders the full TUI frame from the layout that Update keeps current.
// A headless Model renders nothing.
func (m Model) View() tea.View {
	if m.quitting || m.headless {
		return tea.NewView("")
	}
	if m.layout.tooSmall() {
		content := fmt.Sprintf("Terminal too small. Resize to at least 40x10 (current: %dx%d).", m.width, m.height)
		// Wrap the message, so a narrow terminal still shows both sizes.
		content = ansi.Wrap(content, max(1, m.width), "")
		view := tea.NewView(ui.FitRect(content, max(1, m.width), max(1, m.height)))
		view.BackgroundColor = ui.ColorBackground
		if ui.ColorBackground != nil {
			view.ForegroundColor = ui.ColorText
		}
		view.AltScreen = true
		view.KeyboardEnhancements = m.keyboardEnhancements()
		return view
	}

	if m.visualizerVisible() {
		m.refreshVisualizerIfPending()
	}

	var content string
	switch m.activeScreen() {
	case screenFullVisualizer:
		content = m.renderFullVisualizer()
	default:
		// Overlays render in the body region (renderMainBody), with their
		// header supplied by renderPlaylistHeader.
		content = strings.Join(m.mainSections(m.renderBodyRegion()), "\n")
	}

	// Every screen now renders within the main frame, so frame and center
	// uniformly.
	rendered := m.centerFrame(m.layout.frameStyle().Render(content))
	termW := max(1, m.width)
	rendered = ui.FitRect(rendered, termW, max(1, m.height))

	if box := m.renderLuaSelect(); box != "" {
		rendered = overlayCentered(rendered, box, termW, m.height)
	}
	view := tea.NewView(rendered)
	view.BackgroundColor = ui.ColorBackground
	if ui.ColorBackground != nil {
		view.ForegroundColor = ui.ColorText
	}
	view.AltScreen = true
	view.KeyboardEnhancements = m.keyboardEnhancements()
	view.WindowTitle = currentTerminalTitle(m.termTitle, m.width, m.terminalTitleValues())
	return view
}

// mainSections builds the stacked rows of the frame. Each section has the
// height the layout gave it, so the body ends right above the transient and
// the help bar.
func (m Model) mainSections(body string) []string {
	if m.usesSimplifiedLayout() {
		return []string{
			m.renderSimplifiedTrackInfo(),
			m.renderTimeStatus(),
			m.renderSeekBar(),
			m.renderTransient(),
		}
	}

	l := m.layout
	var sections []string
	if l.titleRows > 0 {
		sections = append(sections, m.renderTitle())
	}
	sections = append(sections, m.renderTrackInfo(), m.renderTimeStatus())
	if l.spectrumRows > 0 {
		sections = append(sections, m.renderSpectrum())
	}
	sections = append(sections, m.renderSeekBar())
	if l.settingsRows > 0 {
		sections = append(sections, m.renderSettingsStacked())
	}
	if l.gapRows > 0 {
		sections = append(sections, "")
	}
	if l.bodyRows > 0 {
		sections = append(sections, body)
	}
	sections = append(sections, m.renderTransient())
	if l.helpRows > 0 {
		sections = append(sections, m.renderHelpBar())
	}
	return sections
}

func (m Model) renderSimplifiedTrackInfo() string {
	track, _ := m.currentPlaybackTrack()
	name := trackInfoName(track, m.streamTitle)

	duration := formatTrackTime(int(m.cachedDur.Seconds()))
	if duration == "" {
		duration = formatTrackTime(track.DurationSecs)
	}
	if duration == "" {
		duration = "LIVE"
		if !track.Stream {
			duration = "--:--"
		}
	}

	suffix := duration
	if rating := trackRatingLabel(track); rating != "" {
		suffix = rating + " " + suffix
	}
	name = scrollTrackName(name, max(1, m.layout.panelWidth-lipgloss.Width(suffix)-1), m.titleOff)
	gap := max(1, m.layout.panelWidth-lipgloss.Width(name)-lipgloss.Width(suffix))
	return trackStyle.Render(name) + strings.Repeat(" ", gap) + dimStyle.Render(suffix)
}

func trackRatingLabel(track playlist.Track) string {
	if track.UserRating <= 0 {
		return ""
	}
	return fmt.Sprintf("★%d", track.UserRating)
}

func trackInfoName(track playlist.Track, streamTitle string) string {
	if streamTitle != "" && track.Stream {
		return terminalText(streamTitle)
	}

	name := trackViewName(track)
	if track.Meta(provider.MetaPodcastFeed) != "" {
		name = track.DisplayName()
		if track.Restricted {
			name = strings.TrimSpace(name) + restrictedViewSuffix
		}
	}
	if name == "" {
		name = "No track loaded"
	}
	if track.Album != "" {
		name += " · " + track.Album
	}
	return terminalText(name)
}

// scrollTrackName returns the width-cell window of name at the given tick.
// Widths are measured in display cells rather than runes, so a title made of
// wide glyphs fills its row exactly instead of overflowing it and wrapping the
// frame onto an extra line.
func scrollTrackName(name string, width, tick int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(name) <= width {
		return name
	}

	source := name + marqueeGap
	cycle := lipgloss.Width(source)
	phase := max(0, tick) % (cycle + marqueeHoldTicks)
	offset := max(0, phase-marqueeHoldTicks)

	// Doubling the source lets a window near the end wrap into the restart
	// without a second case to get wrong.
	return ansi.Truncate(ansi.TruncateLeft(source+source, offset, ""), width, "")
}

func (m *Model) resetTitleScroll() {
	m.titleOff = 0
	m.titleLastScroll = time.Time{}
}

func (m *Model) advanceTitleScroll(now time.Time) {
	if m.player == nil || !m.player.IsPlaying() || m.player.IsPaused() {
		return
	}
	if now.Sub(m.titleLastScroll) < titleScrollInterval {
		return
	}
	m.titleLastScroll = now
	m.titleOff++
}

func (m Model) renderTransient() string {
	// Fresh status wins over a sticky m.err so confirmations are not masked
	// by an older network error; the error reappears once status expires.
	if text := m.save.activityText(); text != "" {
		return ui.FitRect(feedbackActivityStyle.Render(terminalText(text)), m.layout.panelWidth, 1)
	}
	if m.status.text != "" {
		text := terminalText(m.status.text)
		style := feedbackSuccessStyle
		switch m.status.kind {
		case feedbackActivity:
			style = feedbackActivityStyle
		case feedbackWarning:
			style = feedbackWarningStyle
			text = "WARN: " + text
		case feedbackError:
			style = errorStyle
			text = "ERR: " + text
		}
		return ui.FitRect(style.Render(text), m.layout.panelWidth, 1)
	}
	if m.err != nil {
		return ui.FitRect(errorStyle.Render(terminalText(fmt.Sprintf("ERR: %s", m.err))), m.layout.panelWidth, 1)
	}
	if n := len(m.logLines); n > 0 {
		return ui.FitRect(dimStyle.Render(terminalText(m.logLines[n-1].text)), m.layout.panelWidth, 1)
	}
	return ""
}

// centerFrame centers a pre-rendered frame in the terminal.
func (m Model) centerFrame(frame string) string {
	frameW := lipgloss.Width(frame)
	frameH := lipgloss.Height(frame)
	padLeft := max(0, (m.width-frameW)/2)
	padTop := max(0, (m.height-frameH)/2)

	if padLeft == 0 {
		return strings.Repeat("\n", padTop) + frame
	}
	// Indent every line by padLeft spaces.
	prefix := strings.Repeat(" ", padLeft)
	lines := strings.Split(frame, "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Repeat("\n", padTop) + strings.Join(lines, "\n")
}

func (m Model) titleBarContextLabel() string {
	if screen := m.activeScreen(); screen != screenMain {
		return screen.label()
	}
	if m.focus == focusProvider && m.provider != nil {
		return m.provider.Name()
	}
	return m.focus.label()
}

func (m Model) renderTitle() string {
	title := titleStyle.Render("C L I A M P")
	label := m.titleBarContextLabel()
	if label == "" {
		return title
	}
	indicator := dimStyle.Render("[" + label + "]")
	gap := max(m.layout.panelWidth-lipgloss.Width(title)-lipgloss.Width(indicator), 1)
	return title + strings.Repeat(" ", gap) + indicator
}

func (m Model) renderTrackInfo() string {
	track, _ := m.currentPlaybackTrack()
	name := trackInfoName(track, m.streamTitle)
	// The "♫ " prefix takes two cells; the rest of the row is the marquee's,
	// so a name only scrolls once it genuinely cannot fit.
	suffix := ""
	if rating := trackRatingLabel(track); rating != "" {
		suffix = " " + dimStyle.Render(rating)
	}
	return trackStyle.Render("♫ "+scrollTrackName(name, max(1, m.layout.panelWidth-2-lipgloss.Width(suffix)), m.titleOff)) + suffix
}

func (m Model) renderTimeStatus() string {
	// Use per-tick cached values to avoid repeated speaker.Lock() calls.
	pos := m.cachedPos
	dur := m.cachedDur

	posMin := int(pos.Minutes())
	posSec := int(pos.Seconds()) % 60
	durMin := int(dur.Minutes())
	durSec := int(dur.Seconds()) % 60

	timeStr := fmt.Sprintf("%02d:%02d / %02d:%02d", posMin, posSec, durMin, durSec)

	track, _ := m.currentPlaybackTrack()
	if track.Stream && !m.player.Seekable() {
		timeStr = fmt.Sprintf("%02d:%02d / LIVE", posMin, posSec)
	}

	var status string
	switch {
	case m.seek.active:
		status = statusStyle.Render("⟳ Seeking...")
	case m.buffering:
		if elapsed := int(time.Since(m.bufferingAt).Seconds()); elapsed > 0 {
			status = statusStyle.Render(fmt.Sprintf("◌ Buffering... (%ds)", elapsed))
		} else {
			status = statusStyle.Render("◌ Buffering...")
		}
	case m.player.IsPlaying() && m.player.IsPaused():
		status = statusStyle.Render("⏸ Paused")
	case m.player.IsPlaying() && track.Stream:
		status = statusStyle.Render("● Streaming")
	case m.player.IsPlaying():
		status = statusStyle.Render("▶ Playing")
	default:
		status = dimStyle.Render("■ Stopped")
	}

	left := timeStyle.Render(timeStr)
	gap := max(m.layout.panelWidth-lipgloss.Width(left)-lipgloss.Width(status), 1)

	return left + strings.Repeat(" ", gap) + status
}

func (m Model) renderSpectrum() string {
	if m.visualizerDisabled() {
		return ""
	}
	panes := m.regionPanes(ui.RegionVisualizer)
	if len(panes) == 1 && panes[0].Pane == ui.PaneBuiltin {
		// The shortcut only applies when the builtin is the whole region: at
		// 100% the only pane can be a plugin, and it still has to render.
		return m.vis.Render()
	}
	widths := ui.SplitWeights(m.layout.panelWidth, paneWeights(panes))
	blocks := make([]string, len(panes))
	for i, pane := range panes {
		if pane.Vis != "" {
			blocks[i] = m.renderPaneVis(ui.RegionVisualizer, pane.Pane, pane.Vis, m.vis.Rows, widths[i])
			continue
		}
		if pane.Pane == ui.PaneBuiltin {
			blocks[i] = m.vis.RenderAt(widths[i])
			continue
		}
		blocks[i] = m.renderPluginPane(pane.Pane, m.vis.Rows, widths[i])
	}
	return joinPanesRow(blocks, widths, m.vis.Rows)
}

// renderFullVisualizer renders a full-screen view showing only the visualizer
// with minimal track info and a seek bar.
func (m Model) renderFullVisualizer() string {
	if m.pureVis {
		return m.renderSpectrum()
	}
	sections := []string{
		m.fullVisTopLine(),
		m.renderTimeStatus(),
		"",
		m.renderSpectrum(),
		m.renderSeekBar(),
	}
	if !m.hideHelpBar {
		sections = append(
			sections,
			"",
			helpKey("V", "Exit ")+
				helpKey("v", "Mode:"+m.vis.ModeName()+" ")+
				helpKey("Spc", "▶❚❚ ")+
				helpKey("<>", "Trk ")+
				helpKey("+-", "Vol ")+
				helpKey("t", "Title ")+
				helpKey("?", "Keys"),
		)
	}

	return strings.Join(sections, "\n")
}

// fullVisTopLine names what is playing, or just the source when the track has
// been hidden. The full-screen visualizer is the view most likely to be on a
// shared screen, so naming the episode has to be optional.
func (m Model) fullVisTopLine() string {
	if !m.hideTrackInfo {
		return m.renderTrackInfo()
	}
	// The playing track may belong to a provider the listener has since
	// switched away from, so prefer the one recorded when it started.
	name := m.playingProvider
	if name == "" && m.provider != nil {
		name = m.provider.Name()
	}
	if name == "" {
		name = "Playing"
	}
	return dimStyle.Render("[" + name + "]")
}

func (m Model) renderSeekBar() string {
	if m.layout.panelWidth <= 0 {
		return ""
	}
	// During buffering, show a dim bar — avoids speaker.Lock() contention.
	if m.buffering {
		return seekDimStyle.Render(strings.Repeat(seekEmptyGlyph, m.layout.panelWidth))
	}
	// Show a static streaming bar for non-seekable streams with no known duration.
	if !m.player.Seekable() && m.player.IsPlaying() && m.cachedDur == 0 {
		label := " STREAMING "
		pad := m.layout.panelWidth - lipgloss.Width(label)
		if pad < 0 {
			return seekFillStyle.Render(label[:m.layout.panelWidth])
		}
		left := pad / 2
		right := pad - left
		return seekFillStyle.Render(strings.Repeat("━", left) + label + strings.Repeat("━", right))
	}

	pos := m.cachedPos
	dur := m.cachedDur

	var progress float64
	if dur > 0 {
		progress = float64(pos) / float64(dur)
	}
	progress = max(0, min(1, progress))

	w := m.layout.panelWidth
	filled := min(int(progress*float64(w)), w)
	if filled >= w {
		// Finished: there is no cell left to put the head in.
		return seekFillStyle.Render(strings.Repeat(seekFillGlyph, w))
	}

	var b strings.Builder
	b.WriteString(seekFillStyle.Render(strings.Repeat(seekFillGlyph, filled)))
	b.WriteString(seekFillStyle.Render(seekHeadGlyph))
	b.WriteString(seekDimStyle.Render(strings.Repeat(seekEmptyGlyph, w-filled-1)))
	return b.String()
}

func (m Model) renderPlaylistHeader() string {
	if ov, ok := m.activeOverlay(); ok {
		return ov.header(&m)
	}
	if m.focus == focusProvider && m.provider != nil {
		label := m.provider.Name()
		_, catalog := m.provider.(provider.CatalogSearcher)
		switch {
		case m.provSearch.active && catalog:
			label += " / Search"
		case m.provSearch.active:
			label += " / Filter"
		case m.providerCatalogSearching():
			label += " / Search results"
		}
		return dimStyle.Render(labeledSeparator("", label, m.layout.panelWidth))
	}
	return m.renderPlaybackHeader()
}

// renderPlaybackHeader renders the playlist header with its counts. Shuffle
// and repeat live with the other settings.
func (m Model) renderPlaybackHeader() string {
	// Badges in display order. A narrow pane drops whole badges off the tail
	// rather than letting the separator slice one mid-token.
	badges := make([]string, 0, 3)

	if qLen := m.playlist.QueueLen(); qLen > 0 {
		badges = append(badges, activeToggle.Render(fmt.Sprintf("[Next: %d]", qLen)))
	}
	if total := m.playlist.Len(); total > 0 {
		badges = append(badges, dimStyle.Render(fmt.Sprintf("[%d/%d]", m.playlist.Index()+1, total)))
	}

	headerStyle := dimStyle
	headerLabel := "── Queue ── "
	if m.focus == focusPlaylist {
		headerStyle = activeToggle
		headerLabel = "▸─ Queue ── "
	}

	const trailer = " ──"
	out := headerStyle.Render(headerLabel)
	width := lipgloss.Width(headerLabel) + lipgloss.Width(trailer)
	for i, badge := range badges {
		w := lipgloss.Width(badge)
		if i > 0 {
			w++ // separating space
		}
		if width+w > m.layout.panelWidth {
			break
		}
		if i > 0 {
			out += " "
		}
		out += badge
		width += w
	}
	return fillSeparator(out+dimStyle.Render(trailer), m.layout.panelWidth)
}

func (m Model) renderProviderList() string {
	visibleBudget := m.effectivePlaylistVisible()
	if visibleBudget <= 0 {
		return ""
	}
	if m.provPane.signIn {
		return dimStyle.Render(fmt.Sprintf("  Sign in to %s. Press Enter to continue.", m.provider.Name()))
	}
	if m.provPane.loading && (len(m.provPane.lists) == 0 || m.provSearch.loading) && !m.provSearch.active {
		label := fmt.Sprintf("Loading %s…", m.provider.Name())
		if m.provSearch.loading {
			label = fmt.Sprintf("Searching %s…", m.provider.Name())
		}
		lines := []string{loadingLine(label)}
		if m.provPane.authURL != "" {
			lines = append(lines, m.authURLLines(visibleBudget-len(lines))...)
		}
		return strings.Join(fitLines(lines, visibleBudget), "\n")
	}
	if m.provPane.askLoc {
		return m.renderLocationPrompt(visibleBudget)
	}
	if len(m.provPane.lists) == 0 && !m.provSearch.active && !m.catalogBatch.loading {
		return m.renderProviderEmptyState(visibleBudget)
	}

	sl, sectioned := m.provider.(provider.SectionedList)
	var lines []string

	if m.provSearch.active {
		_, searchable := m.provider.(provider.CatalogSearcher)
		mode := "Filter: "
		if searchable {
			mode = "Search: "
		}
		lines = append(lines, m.filterHeader(mode+m.provider.Name(), "provider-search", m.provSearch.query, ""))

		if searchable {
			if m.provSearch.query == "" {
				lines = append(lines, dimStyle.Render("  Type a query, Enter to search..."))
			} else {
				lines = append(lines, dimStyle.Render("  Press Enter to search"))
			}
		} else {
			if m.provSearch.query == "" {
				lines = append(lines, dimStyle.Render("  Type to filter…"))
			} else if len(m.provSearch.results) == 0 {
				lines = append(lines, dimStyle.Render("  No matches"))
			} else {
				visible := max(0, min(visibleBudget-1, len(m.provSearch.results)))
				scroll := m.provSearch.scroll
				for j := scroll; j < scroll+visible && j < len(m.provSearch.results); j++ {
					idx := m.provSearch.results[j]
					p := m.provPane.lists[idx]
					lines = append(lines, m.formatProviderRowLine(p, j == m.provSearch.cursor))
				}
				lines = append(lines, dimStyle.Render(fmt.Sprintf("  %d/%d playlists", len(m.provSearch.results), len(m.provPane.lists))))
			}
		}
	} else {
		scroll := max(0, m.provPane.scroll)
		if scroll >= len(m.provPane.lists) {
			scroll = max(0, len(m.provPane.lists)-1)
		}
		if m.provPane.cursor < scroll {
			scroll = m.provPane.cursor
		}

		hasSections := !sectioned && m.provPane.listHasSections()

		if sectioned || hasSections {
			scroll = max(scroll, m.provPane.cursor-visibleBudget+1)
			for scroll < len(m.provPane.lists)-1 && m.providerRowsFromScroll(scroll, m.provPane.cursor) > visibleBudget {
				scroll++
			}
		} else if m.provPane.cursor >= scroll+visibleBudget {
			scroll = m.provPane.cursor - visibleBudget + 1
		}

		// Headers are deduplicated on the resolved title, not the ID prefix:
		// distinct prefixes can share one heading (the country browse shortcut
		// sits under the same "Countries" heading as the pinned places).
		prevTitle := ""
		if sectioned && scroll > 0 {
			prevTitle = m.providerSectionTitle(sl.IDPrefix(m.provPane.lists[scroll-1].ID))
		}
		prevSection := ""
		if hasSections && scroll > 0 {
			prevSection = m.provPane.lists[scroll-1].Section
		}

		for j := scroll; j < len(m.provPane.lists) && len(lines) < visibleBudget; j++ {
			p := m.provPane.lists[j]

			if m.showingLocalProvider() && !m.provSearch.active {
				for range localProviderBlankLinesBefore(m.provPane.lists, j, scroll) {
					if len(lines) >= visibleBudget {
						break
					}
					lines = append(lines, "")
				}
			}

			if sectioned {
				title := m.providerSectionTitle(sl.IDPrefix(p.ID))
				if title != prevTitle {
					if title != "" && len(lines) < visibleBudget {
						lines = append(lines, dimStyle.Render(labeledSeparator("  ", title, m.layout.panelWidth)))
					}
					prevTitle = title
				}
			} else if hasSections && p.Section != prevSection {
				header := labeledSeparator("  ", p.Section, m.layout.panelWidth)
				if len(lines) < visibleBudget {
					lines = append(lines, dimStyle.Render(header))
				}
				prevSection = p.Section
			}

			if len(lines) >= visibleBudget {
				break
			}

			lines = append(lines, m.formatProviderRowLine(p, j == m.provPane.cursor))
		}
	}

	// Loading indicator for catalog batch (never displace selected row if full).
	if m.catalogBatch.loading && len(lines) < visibleBudget {
		lines = append(lines, loadingLine("Loading more entries..."))
	}

	return strings.Join(fitLines(lines, visibleBudget), "\n")
}

// authURLLines shows the URL of an interactive sign-in in at most budget rows.
// The URL breaks at the panel width with no indent and no added characters,
// so the rows hold the URL and nothing else. Each row is an OSC 8 hyperlink
// to the full URL, so a click on any row opens the whole URL. When the rows
// cannot hold the whole URL, one message points to cliamp.log.
func (m Model) authURLLines(budget int) []string {
	width := m.layout.panelWidth
	url := m.provPane.authURL
	// OSC 8 allows only printable ASCII in the target. A URL with other
	// bytes stays plain text.
	linked := !strings.ContainsFunc(url, func(r rune) bool { return r < 0x20 || r > 0x7e })
	lines := dimWrapped("If your browser didn't open, visit this URL to sign in:", width)
	for row := range strings.SplitSeq(ansi.Hardwrap(url, width, true), "\n") {
		if linked {
			// Each row closes its own link, so a row that is cut or
			// dropped never leaves a link open on the rows after it.
			row = ansi.SetHyperlink(url) + row + ansi.ResetHyperlink()
		}
		lines = append(lines, row)
	}
	// authurl.Notify logs the URL at the info level. This text is true for
	// the default log_level and not for warn or error.
	lines = append(lines, dimWrapped("The full URL is also in cliamp.log.", width)...)
	switch {
	case len(lines) > budget:
		return dimWrapped("The sign-in URL does not fit. Make the terminal larger, or copy the URL from cliamp.log.", width)
	case len(lines) < budget:
		// A blank row separates the sign-in hint from the loading line when
		// the budget has room for it.
		return append([]string{""}, lines...)
	}
	return lines
}

// dimWrapped word-wraps text to width cells, indents each row by two cells and
// renders it dim.
func dimWrapped(text string, width int) []string {
	rows := wrapText(text, width-2)
	for i, row := range rows {
		rows[i] = dimStyle.Render("  " + row)
	}
	return rows
}

// renderLocationPrompt puts the provider's location question to the listener.
// The wording comes from the provider, which is the only thing that knows what
// it would do with the answer and where the location would come from.
func (m Model) renderLocationPrompt(budget int) string {
	question := "Use your location?"
	if consenter, ok := m.provider.(provider.LocationConsenter); ok {
		if prompt := consenter.LocationPrompt(); prompt != "" {
			question = prompt
		}
	}

	lines := []string{""}
	for _, line := range wrapText(question, m.layout.panelWidth-6) {
		lines = append(lines, "  "+line)
	}
	lines = append(lines, "", playlistSelectedStyle.Render("  y  Yes"), dimStyle.Render("  n  No, don't"))
	return strings.Join(fitLines(lines, budget), "\n")
}

// providerSectionTitle names a SectionedList pane section. The provider owns
// the wording: only it knows what its ID prefixes mean, and only it knows the
// live state a heading may need to carry, such as the radio catalog's active
// country filter. A provider that supplies no title gets no heading.
func (m Model) providerSectionTitle(prefix string) string {
	titler, ok := m.provider.(provider.SectionTitler)
	if !ok {
		return ""
	}
	return titler.SectionTitle(prefix)
}

// emptyPlaylistHelpLines lists the add-music shortcuts shown on an empty queue.
func (m Model) emptyPlaylistHelpLines() []string {
	var lines []string
	if command, ok := m.findCommand(commandModeMain, "o"); ok {
		lines = append(lines, fitHelpLine("  "+helpKey(command.KeyLabel, command.label(&m)), m.layout.panelWidth))
	}
	for _, pe := range m.providers {
		if pe.Key == providerKeyLocal {
			continue
		}
		keyLabel, ok := providerShortcutKeyLabel(pe.Key)
		if !ok {
			continue
		}
		lines = append(lines, fitHelpLine("  "+helpKey(keyLabel, pe.Name), m.layout.panelWidth))
	}
	if command, ok := m.findCommand(commandModeMain, "p"); ok {
		lines = append(lines, fitHelpLine("  "+helpKey(command.KeyLabel, command.label(&m)), m.layout.panelWidth))
	}
	return lines
}

func (m Model) emptyPlaylistSettingsHint() string {
	return dimStyle.Render("  Press ") + helpKeyStyle.Render(" Tab ") +
		dimStyle.Render(" to cycle through settings (SRC, VOL, EQ, SHF, RPT, SPD)")
}

func (m Model) renderPlaylist() string {
	budget := m.effectivePlaylistVisible()
	if budget <= 0 {
		return ""
	}

	if m.focus == focusProvider && m.provider != nil {
		return m.renderProviderList()
	}

	trackCount := m.playlist.Len()
	if trackCount == 0 {
		var lines []string
		if m.feedLoading || (m.provPane.loading && m.activeProviderPlaylistID != "") {
			lines = append(lines, loadingLine("Loading feed…"))
		} else {
			lines = append(lines, dimStyle.Render("  To add music, press one of these keys:"), "")
			lines = append(lines, m.emptyPlaylistHelpLines()...)
			lines = append(lines, "", fitHelpLine(m.emptyPlaylistSettingsHint(), m.layout.panelWidth))
		}
		return strings.Join(fitLines(lines, budget), "\n")
	}

	stateReporters := m.playbackStateReporters()
	hasPlayed := hasPlaybackStateFrom(stateReporters)
	currentIdx := m.playlist.Index()
	isPlaying := m.isPlaying()
	queueLen := m.playlist.QueueLen()

	var cacheKey playlistCacheKey
	cacheable := m.playlistCache != nil && !hasPlayed
	if cacheable {
		var radioFavRev uint64
		if m.radioFavorites != nil {
			radioFavRev = m.radioFavorites.Revision()
		}
		showHeaders := m.plShowsAlbumHeaders()
		cacheKey = playlistCacheKey{
			plPtr:            m.playlist,
			playlistRev:      m.playlist.Revision(),
			currentIdx:       currentIdx,
			isPlaying:        isPlaying,
			playbackDetached: m.playbackDetached,
			plCursor:         m.plCursor,
			plScroll:         m.plScroll,
			focus:            m.focus,
			showHeaders:      showHeaders,
			panelWidth:       m.layout.panelWidth,
			budget:           budget,
			themeIdx:         m.themeIdx,
			styleGen:         styleGen.Load(),
			favGen:           m.favGen,
			favSetLen:        len(m.favSet),
			radioFavRev:      radioFavRev,
			hasRadioFavs:     m.radioFavorites != nil,
			savedPlaylist:    m.loadedPlaylist != "",
			hasPlayed:        hasPlayed,
			queueLen:         queueLen,
		}
		if m.playlistCache.valid && m.playlistCache.key == cacheKey {
			return m.playlistCache.value
		}
	}

	scroll := m.playlistScroll(budget)
	windowStart := max(0, scroll-1)
	indices, tracks := m.playlist.OrderWindow(windowStart, budget+1)
	localScroll := scroll - windowStart

	lines := make([]string, 0, budget)
	numWidth := len(fmt.Sprintf("%d", trackCount))
	cols := markerColumns{
		queue:    queueLen > 0,
		favorite: true,
		played:   hasPlayed,
	}

	showHeaders := m.plShowsAlbumHeaders()
	for row := range m.playlistRows(tracks, localScroll, showHeaders) {
		if row.Index < 0 {
			if len(lines)+1 >= budget {
				break
			}
			lines = append(lines, m.albumSeparator(row.Album, row.Year))
			continue
		}

		if len(lines) >= budget {
			break
		}

		i, t := indices[row.Index], row.Track
		style := playlistItemStyle
		selected := m.focus == focusPlaylist && i == m.plCursor
		playing := !m.playbackDetached && i == currentIdx && isPlaying
		if playing {
			style = playlistActiveStyle
		}
		if selected {
			style = playlistSelectedStyle
		}

		if t.Unplayable {
			if selected {
				style = dimStyle
			} else {
				style = playlistUnavailableStyle
			}
		}
		cursorMarker := " "
		if selected {
			cursorMarker = ">"
		}
		// An unplayable track is never the playing one, so both share a cell.
		stateMarker, stateStyle := " ", playlistActiveStyle
		switch {
		case t.Unplayable:
			stateMarker, stateStyle = "!", playlistUnavailableStyle
		case playing:
			stateMarker = "▶"
		}
		markers := cursorMarker + stateMarker
		styledMarkers := dimStyle.Render(cursorMarker) + stateStyle.Render(stateMarker)

		queuePosition := m.playlist.QueuePosition(i)
		if cols.queue {
			mark := " "
			if queuePosition > 0 {
				mark = "N"
			}
			markers += mark
			styledMarkers += activeToggle.Render(mark)
		}
		if cols.favorite {
			mark := " "
			if m.playlistTrackFavorited(t) {
				mark = favHeart
			}
			markers += mark
			styledMarkers += favMarkerStyle.Render(mark)
		}
		if cols.played {
			mark, markStyle := " ", dimStyle
			if state, ok := playbackStateFrom(stateReporters, t); ok {
				switch {
				case state.Played:
					mark, markStyle = playedMarker, activeToggle
				case state.Position > 0:
					mark, markStyle = partialMarker, dimStyle
				}
			}
			markers += mark
			styledMarkers += markStyle.Render(mark)
		}
		markers += " "
		styledMarkers += " "

		name := trackViewName(t)
		queueSuffix := ""
		if queuePosition > 0 && m.layout.panelWidth >= 64 {
			queueSuffix = fmt.Sprintf(" [N%d]", queuePosition)
		}
		queueSuffixW := lipgloss.Width(queueSuffix)
		duration := formatTrackTime(t.DurationSecs)
		durationLen := lipgloss.Width(duration)
		durationGap := 0
		if duration != "" {
			durationGap = durationLen + 1
		}

		linePrefixWidth := lipgloss.Width(markers) + numWidth + 2 // 2 for ". "

		// State markers always occupy the same cells; low-priority queue position,
		// album, and unavailable labels appear only when the terminal has room.
		name = truncate(name, m.layout.panelWidth-linePrefixWidth-queueSuffixW-durationGap)
		// Truncate the album to fit whatever space remains after the track name.
		albumSuffix := ""
		nameLen := lipgloss.Width(name)
		if t.Unplayable && m.layout.panelWidth >= 68 {
			remaining := m.layout.panelWidth - linePrefixWidth - nameLen - queueLen - durationGap
			if remaining >= len(" (unavailable)") {
				albumSuffix = truncate(" (unavailable)", remaining)
			}
		} else if album := terminalText(t.Album); album != "" && !showHeaders && m.layout.panelWidth >= 56 {
			remaining := m.layout.panelWidth - linePrefixWidth - nameLen - queueLen - durationGap - 3 // 3 = " · "
			if remaining >= 4 {
				albumSuffix = " · " + truncate(album, remaining)
			}
		}

		numStr := fmt.Sprintf("%*d. ", numWidth, i+1)
		line := styledMarkers + style.Render(numStr)
		line += style.Render(name)
		if albumSuffix != "" {
			line += dimStyle.Render(albumSuffix)
		}
		if queueSuffix != "" {
			line += activeToggle.Render(queueSuffix)
		}
		if duration != "" {
			padding := max(1, m.layout.panelWidth-lipgloss.Width(line)-durationLen)
			line += strings.Repeat(" ", padding) + dimStyle.Render(duration)
		}
		lines = append(lines, line)
	}

	out := strings.Join(padLines(lines, budget, len(lines)), "\n")
	if cacheable {
		m.playlistCache.key = cacheKey
		m.playlistCache.value = out
		m.playlistCache.valid = true
	}
	return out
}

// renderHelpBar renders the key-binding help bar for what owns the keys.
func (m Model) renderHelpBar() string {
	mode, _ := m.commandContext()
	return m.helpBar(mode)
}

// renderHelp renders the help bar with render caching for the main playback screen.
func (m Model) renderHelp() string {
	mode, _ := m.commandContext()
	width := m.helpBarWidth()
	if m.helpCache != nil && helpModeCacheable(mode) {
		key := m.helpCacheKey(mode, width)
		if m.helpCache.valid && m.helpCache.key == key {
			return m.helpCache.value
		}
		rendered := m.helpBar(mode)
		m.helpCache.key = key
		m.helpCache.value = rendered
		m.helpCache.valid = true
		return rendered
	}
	return m.helpBar(mode)
}

// streamDownloadComplete reports a buffered stream whose bytes are fully local.
func (m Model) streamDownloadComplete() bool {
	downloaded, total := m.player.StreamBytes()
	return total > 0 && downloaded >= total
}

// networkProgressText formats the downloaded bytes, or "" for local playback.
func (m Model) networkProgressText() string {
	downloaded, total := m.player.StreamBytes()
	if downloaded <= 0 && total <= 0 {
		return ""
	}
	mb := float64(downloaded) / (1024 * 1024)
	if total > 0 {
		totalMB := float64(total) / (1024 * 1024)
		return fmt.Sprintf("%.1f/%.1f MB", mb, totalMB)
	}
	return fmt.Sprintf("%.1f MB", mb)
}

// networkSpeedText formats the live download speed, or "" when it is idle or
// the stream is already complete.
func (m Model) networkSpeedText() string {
	if m.streamDownloadComplete() || m.network.speed <= 0 {
		return ""
	}
	kbs := m.network.speed / 1024
	if kbs >= 1024 {
		return fmt.Sprintf("↓%.1f MB/s", kbs/1024)
	}
	return fmt.Sprintf("↓%.0f KB/s", kbs)
}

// networkStatsText formats the live stream download counters, or "" for local
// playback where there is nothing to report.
func (m Model) networkStatsText() string {
	progress := m.networkProgressText()
	if progress == "" {
		return ""
	}
	if speed := m.networkSpeedText(); speed != "" {
		return progress + " " + speed
	}
	return progress
}
