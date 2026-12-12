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

// providerEmptyStateHint, keyed by lowercase provider Name(), returns the
// remediation hint shown under the generic "No playlists in X" message.
var providerEmptyStateHint = map[string]string{
	"cliamp radio":        "Press Ctrl+R to reload, or pick another provider with Tab + Source.",
	"local playlists":     "Add .toml playlists to ~/.config/cliamp/playlists/.",
	"local":               "Add .toml playlists to ~/.config/cliamp/playlists/.",
	"spotify":             "Press Ctrl+R to reload, or run `cliamp spotify reset` to sign in again.",
	"navidrome":           "Verify [navidrome] url/username/password in config.toml.",
	"jellyfin":            "Verify [jellyfin] url and token in config.toml.",
	"emby":                "Verify [emby] url and token or username/password in config.toml.",
	"audiobookshelf":      "Verify [audiobookshelf] url and token or username/password in config.toml.",
	"plex":                "Verify [plex] server URL and token or library filter in config.toml.",
	"youtube":             "Install yt-dlp for video audio, then press Ctrl+R to reload.",
	"youtube (all)":       "Install yt-dlp for video audio, then press Ctrl+R to reload.",
	"youtube music":       "Press Ctrl+R to reload, or run `cliamp setup` to set up YouTube Music.",
	"ytmusic":             "Press Ctrl+R to reload, or run `cliamp setup` to set up YouTube Music.",
	"soundcloud":          "Set [soundcloud] user in config.toml to browse a profile.",
	"netease":             "Run `cliamp setup` and configure NetEase browser cookies.",
	"netease cloud music": "Run `cliamp setup` and configure NetEase browser cookies.",
	"qobuz":               "Press Ctrl+R to retry, or run `cliamp qobuz reset`.",
	"tidal":               "Press Ctrl+R to retry, or run `cliamp tidal reset`.",
	"ibroadcast":          "Press Ctrl+R to retry, or run `cliamp ibroadcast reset`.",
	"mixcloud":            "Set [mixcloud] username in config.toml for account views.",
	"lyrion":              "Only saved server playlists show here. Press N to browse.",
	"yandex music":        "Verify [yandex] token in config.toml.",
	"radio":               "Press Ctrl+R to reload the station directory.",
	"podcasts":            "Press Ctrl+R to reload the top shows.",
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
		lines := []string{dimStyle.Render(found), "", m.pressKeyHint(commandModeProvider, "esc", "to clear the search.")}
		return strings.Join(fitLines(lines, budget), "\n")
	}
	if err := m.provPane.listErr; err != nil {
		lines := []string{
			errorStyle.Render(truncate("  Cannot load "+name+".", m.helpWidth())),
			"  " + helpKey("Ctrl+R", "Retry") + " " + helpKey("o", "Files"),
			"  " + helpKey("L", "Local") + " " + helpKey("u", "URL"),
			"",
		}
		lines = append(lines, dimWrapped(terminalText(err.Error()), m.helpWidth())...)
		return bodyLines(lines, budget)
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
	if m.provider != nil {
		if hint, ok := providerEmptyStateHint[strings.ToLower(m.provider.Name())]; ok {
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
	if p.TrackCount > 0 || p.ID == favorites.PlaylistName {
		count := fmt.Sprintf("%d tracks", p.TrackCount)
		if p.TrackCount == 1 {
			count = "1 track"
		}
		parts = append(parts, count)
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

	screen := m.activeScreen()
	contentFirst := m.usesContentFirstLayout()
	if m.visualizerVisible() {
		m.refreshVisualizerIfPending()
	}

	var content string
	switch screen {
	case screenFullVisualizer:
		content = m.renderFullVisualizer()
	default:
		// Overlays render in the playlist region (renderMainBody), with their
		// header/help supplied by renderPlaylistHeader / renderHelp. List-heavy
		// tasks collapse to a compact now-playing summary so they can use the
		// reclaimed rows for browsing.
		body := m.renderBodyRegion()
		content = strings.Join(m.mainSections(body, true, contentFirst), "\n")
	}

	// Fast path for pure fullscreen visualizer: the visualizer produces exact
	// frameWidth x height output with zero padding.
	var rendered string
	if screen == screenFullVisualizer && m.pureVis && m.layout.paddingH == 0 && m.layout.paddingV == 0 && m.width == m.layout.frameWidth && m.height > 0 && m.isSingleBuiltinVisPane() {
		rendered = content
	} else {
		rendered = m.renderFramed(content)
	}

	if box := m.renderLuaSelect(); box != "" {
		rendered = overlayCentered(rendered, box, m.layout.frameWidth, m.height)
	}
	view := tea.NewView(rendered)
	view.BackgroundColor = ui.ColorBackground
	if ui.ColorBackground != nil {
		view.ForegroundColor = ui.ColorText
	}
	view.AltScreen = true
	view.KeyboardEnhancements = m.keyboardEnhancements()
	view.WindowTitle = m.cachedWindowTitle()
	return view
}

func trimTrailingEmpty(sections []string) []string {
	for len(sections) > 0 && sections[len(sections)-1] == "" {
		sections = sections[:len(sections)-1]
	}
	return sections
}

// frameHasSlackForTransient reports whether an empty transient row still fits
// in the terminal after rows content rows plus frame padding. Reserving the
// row only when it fits keeps a message from shifting the frame, without
// hiding the message on exactly-full screens (where appearing and idle states
// already share the same top padding).
func (m Model) frameHasSlackForTransient(rows int) bool {
	if m.height <= 0 {
		return true
	}
	return rows+1+2*m.layout.paddingV <= m.height
}

// renderedRows counts the terminal rows that sections paint, including the
// embedded newlines of multi-line sections such as the spectrum and the
// playlist body.
func renderedRows(sections []string) int {
	rows := 0
	for _, s := range sections {
		rows += strings.Count(s, "\n") + 1
	}
	return rows
}

// mainSections builds the stacked rows of the playback screen for the active
// layout tier, ending with the status line and, unless it is hidden, the hint
// bar above it.
func (m Model) mainSections(playlist string, includeTransient, contentFirst bool) []string {
	if m.focus == focusProvider && m.provPane.askLoc && m.activeScreen() == screenMain && m.layout.bodyRows < 7 {
		return []string{m.renderPlaylistHeader(), m.renderLocationPrompt(m.height - 2*m.layout.paddingV - 1)}
	}
	if m.usesSimplifiedLayout() {
		sections := []string{
			m.renderSimplifiedTrackInfo(),
			m.renderTimeStatus(),
			m.renderSeekBar(),
		}
		sections = trimTrailingEmpty(sections)
		if includeTransient {
			if line := m.renderTransient(); line != "" || m.frameHasSlackForTransient(renderedRows(sections)) {
				sections = append(sections, line)
			}
		}
		return sections
	}

	var sections []string
	if contentFirst {
		if m.layout.tier == layoutMinimal {
			sections = []string{
				m.renderTrackInfo(),
				m.renderTimeStatus(),
				m.renderSeekBar(),
				m.renderPlaylistHeader(),
			}
		} else {
			sections = []string{
				m.renderTitle(),
				m.renderTrackInfo(),
				m.renderTimeStatus(),
				m.renderSeekBar(),
				m.renderPlaylistHeader(),
			}
		}
	} else {
		switch m.layout.tier {
		case layoutCompact:
			sections = []string{
				m.renderTitle(),
				m.renderTrackInfo(),
				m.renderTimeStatus(),
			}
			if !m.visualizerDisabled() {
				sections = append(sections, m.renderSpectrum())
			}
			sections = append(sections,
				m.renderSeekBar(),
				m.renderCompactControls(),
				m.renderCompactSource(),
				m.renderPlaylistHeader(),
			)
		case layoutMinimal:
			sections = []string{
				m.renderTrackInfo(),
				m.renderTimeStatus(),
				m.renderSeekBar(),
				m.renderPlaylistHeader(),
			}
		default:
			sections = []string{
				m.renderTitle(),
				m.renderTrackInfo(),
				m.renderTimeStatus(),
			}
			if !m.visualizerDisabled() {
				sections = append(sections, "", m.renderSpectrum())
			}
			sections = append(sections, m.renderSeekBar())
			switch {
			case m.layout.twoColumn:
				// EQ, volume, source, and speed move into the settings pane
				// beside the playlist, so only the shared header row is left.
				sections = append(sections, m.renderColumnHeaders())
			case m.layout.closedSettings:
				// Closing the pane keeps the two readouts worth a row of their
				// own and drops the rest; "e" still cycles the EQ preset and
				// "[" / "]" still change speed. With no pane to stop at, the
				// playlist header rule runs the whole frame width.
				sections = append(sections,
					m.renderSourceVolume(),
					fillSeparator(m.renderPlaylistHeader(), m.layout.panelWidth))
			default:
				sections = append(sections, m.renderControls())
				if source := m.renderProviderPill(); source != "" {
					sections = append(sections, source)
				}
				sections = append(sections, m.renderPlaylistHeader())
			}
		}
	}
	if playlist != "" {
		sections = append(sections, playlist)
	}
	if !contentFirst && !m.layout.twoColumn && m.layout.tier == layoutFull {
		sections = append(sections, "")
	}
	if !m.hideHelpBar {
		sections = append(sections, m.renderHelp())
	}
	// The two-column pane carries speed and the download counters, and the
	// closed layout deliberately shows neither.
	if !m.layout.twoColumn && !m.layout.closedSettings {
		sections = append(sections, m.renderBottomStatus())
	}

	sections = trimTrailingEmpty(sections)
	if includeTransient {
		if line := m.renderTransient(); line != "" || m.frameHasSlackForTransient(renderedRows(sections)) {
			sections = append(sections, line)
		}
	}

	return sections
}

func (m Model) renderSimplifiedTrackInfo() string {
	track, _ := m.currentPlaybackTrack()
	name := trackInfoName(track, m.effectiveStreamTitle())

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

	var name string
	if track.Meta(provider.MetaPodcastFeed) != "" {
		name = track.DisplayName()
		if track.Restricted {
			name = strings.TrimSpace(name) + restrictedViewSuffix
		}
		name = terminalText(name)
	} else {
		name = trackViewName(track)
	}
	if name == "" {
		name = "No track loaded"
	}
	if track.Album != "" {
		name += " · " + terminalText(track.Album)
	}
	return name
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
		return ui.FitRect(errorStyle.Render(truncate(terminalText(fmt.Sprintf("ERR: %s", m.err)), m.layout.panelWidth)), m.layout.panelWidth, 1)
	}
	if m.focus == focusProvider && m.provPane.listErr != nil && len(m.provPane.lists) > 0 && !m.provPane.loading {
		return errorStyle.Render(truncate("Ctrl+R to retry: "+terminalText(m.provPane.listErr.Error()), m.layout.panelWidth))
	}
	if n := len(m.logLines); n > 0 {
		return ui.FitRect(dimStyle.Render(terminalText(m.logLines[n-1].text)), m.layout.panelWidth, 1)
	}
	return ""
}

func (m Model) renderCompactControls() string {
	mono := ""
	if m.player.Mono() {
		mono = " [M]"
	}
	eqLabel := labelStyle.Render("EQ ")
	eqValue := activeToggle.Render("[" + m.EQPresetName() + "]")
	if m.focus == focusEQ {
		eqLabel = activeToggle.Render("EQ ▸ ")
		bands := m.player.EQBands()
		eqValue += " " + eqActiveStyle.Render(fmt.Sprintf("%s %+.0fdB", eqBandLabels[m.eqCursor], bands[m.eqCursor]))
	}
	volLabel := labelStyle.Render("VOL ")
	if m.focus == focusVolume {
		volLabel = activeToggle.Render("VOL ▸ ")
	}
	return eqLabel + eqValue + " " + volLabel + fmt.Sprintf("%+.0fdB", m.player.Volume()) + mono
}

func (m Model) renderCompactSource() string {
	return m.settingsSource(m.layout.panelWidth)
}

// renderFramed pads, centers, and clips content in one pass.
func (m Model) renderFramed(content string) string {
	frameW := m.layout.frameWidth
	maxH := max(1, m.height)
	if frameW <= 0 {
		return ""
	}
	padH := m.layout.paddingH
	padV := m.layout.paddingV
	panelW := m.layout.panelWidth
	if panelW <= 0 {
		panelW = max(1, frameW-2*padH)
	}

	contentLines := strings.Count(content, "\n") + 1
	frameH := contentLines + 2*padV
	padTop := max(0, (m.height-frameH)/2)
	padLeft := 0
	if m.width > frameW {
		padLeft = (m.width - frameW) / 2
	}
	leftIndent := padLeft + padH
	maxContentW := min(panelW, max(0, frameW-leftIndent))

	var b strings.Builder
	b.Grow(len(content) + (contentLines+2*padV)*(leftIndent+1) + padTop)

	written := 0
	writeLine := func(s string) bool {
		if written >= maxH {
			return false
		}
		if written > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(s)
		written++
		return true
	}

	for range padTop {
		if !writeLine("") {
			return b.String()
		}
	}

	// Non-empty frame padding rows separate the frame from centering blanks above it.
	vPadRow := " "
	if leftIndent > 0 && leftIndent <= frameW {
		vPadRow = repeatSpaces(leftIndent)
	}
	for range padV {
		if !writeLine(vPadRow) {
			return b.String()
		}
	}

	leftPad := ""
	if leftIndent > 0 {
		leftPad = repeatSpaces(min(leftIndent, frameW))
	}

	rest := content
	for written < maxH {
		line, after, hasNL := strings.Cut(rest, "\n")
		if written > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(leftPad)
		if maxContentW > 0 {
			if len(line) > maxContentW && singleLineWidth(line) > maxContentW {
				line = ansi.Truncate(line, maxContentW, "")
			}
			b.WriteString(line)
		}
		written++
		if !hasNL {
			break
		}
		rest = after
	}

	for range padV {
		if !writeLine(vPadRow) {
			break
		}
	}

	return b.String()
}

func (m Model) renderTitle() string {
	title := titleStyle.Render("C L I A M P")
	label := m.focus.label()
	if screen := m.activeScreen(); screen != screenMain {
		label = screen.label()
	}
	if label == "" {
		return title
	}
	indicator := dimStyle.Render("[" + label + "]")
	gap := max(m.layout.panelWidth-lipgloss.Width(title)-lipgloss.Width(indicator), 1)
	return title + strings.Repeat(" ", gap) + indicator
}

func (m Model) renderTrackInfo() string {
	track, _ := m.currentPlaybackTrack()
	name := trackInfoName(track, m.effectiveStreamTitle())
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
	if track.Stream && !m.playerSeekable() {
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

func (m Model) isSingleBuiltinVisPane() bool {
	if m.panes == nil || m.panes.IsBuiltinOnly(ui.RegionVisualizer) {
		return true
	}
	panes := m.panes.RegionPanes(ui.RegionVisualizer)
	return len(panes) == 1 && panes[0].Pane == ui.PaneBuiltin && panes[0].Vis == ""
}

func (m Model) renderSpectrum() string {
	if m.visualizerDisabled() {
		return ""
	}
	if m.panes == nil || m.panes.IsBuiltinOnly(ui.RegionVisualizer) {
		return m.vis.Render()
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
			blocks[i] = m.renderPaneVis(pane.Region, pane.Pane, pane.Vis, m.vis.Rows, widths[i])
			continue
		}
		if pane.Pane == ui.PaneBuiltin {
			if m.vis.Cols == widths[i] {
				blocks[i] = m.vis.Render()
			} else {
				blocks[i] = m.vis.RenderAt(widths[i])
			}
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
		hints := m.commandHelp(commandModeFullVis)
		mode := dimStyle.Render(m.vis.ModeName())
		if gap := m.layout.panelWidth - lipgloss.Width(mode) - lipgloss.Width(hints); gap >= 2 {
			hints += repeatSpaces(gap) + mode
		}
		sections = append(sections, "", hints)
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
	if !m.playerSeekable() && m.player.IsPlaying() && m.cachedDur == 0 {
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
	b.WriteString(seekFillStyle.Render(strings.Repeat(seekFillGlyph, filled) + seekHeadGlyph))
	if empty := w - filled - 1; empty > 0 {
		b.WriteString(seekDimStyle.Render(strings.Repeat(seekEmptyGlyph, empty)))
	}
	return b.String()
}

func (m Model) renderControls() string {
	// ── EQ [Preset] (left)  ·····  VOL bar dB [Mono] (right) ──

	bands := m.player.EQBands()
	presetName := m.EQPresetName()

	eqParts := make([]string, len(eqBandLabels))
	for i, label := range eqBandLabels {
		style := eqInactiveStyle
		if bands[i] != 0 {
			label = fmt.Sprintf("%+.0f", bands[i])
		}
		if m.focus == focusEQ && i == m.eqCursor {
			style = eqActiveStyle
		}
		eqParts[i] = style.Render(label)
	}

	eqLabel := labelStyle.Render("EQ ")
	if m.focus == focusEQ {
		eqLabel = activeToggle.Render("EQ ▸ ")
	}
	left := eqLabel + dimStyle.Render("[") + activeToggle.Render(presetName) + dimStyle.Render("] ") + strings.Join(eqParts, " ")

	vol := m.player.Volume()
	volMin := m.player.VolumeMin()
	frac := max(0, min(1, (vol-volMin)/(6-volMin)))
	dbStr := fmt.Sprintf(" %+.0fdB", vol)
	monoStr := ""
	if m.player.Mono() {
		monoStr = " " + activeToggle.Render("[M]")
	}

	leftW := lipgloss.Width(left)
	volLabel := labelStyle.Render("VOL ")
	if m.focus == focusVolume {
		volLabel = activeToggle.Render("VOL ▸ ")
	}
	volSuffix := dimStyle.Render(dbStr) + monoStr
	volLabelW := lipgloss.Width(volLabel)
	volSuffixW := lipgloss.Width(volSuffix)
	barW := max(6, (m.layout.panelWidth-leftW-2-volLabelW-volSuffixW)*3/4)
	filled := int(frac * float64(barW))

	bar := volBarStyle.Render(strings.Repeat("█", filled)) +
		dimStyle.Render(strings.Repeat("░", barW-filled))

	right := volLabel + bar + volSuffix
	rightW := lipgloss.Width(right)
	gap := max(1, m.layout.panelWidth-leftW-rightW)

	return left + strings.Repeat(" ", gap) + right
}

// renderSourceVolume is the single chrome row of the closed-pane layout: the
// active source on the left and the volume meter on the right. It is the same
// pair the pane's SRC and VOL rows show, folded onto one row because a closed
// pane is a request for playlist space.
func (m Model) renderSourceVolume() string {
	left := m.renderProviderPill()
	if left == "" {
		left = labelStyle.Render("SRC ") + dimStyle.Render("[") +
			trackStyle.Render(m.providerName()) + dimStyle.Render("]")
	}

	vol := m.player.Volume()
	volMin := m.player.VolumeMin()
	frac := max(0, min(1, (vol-volMin)/(6-volMin)))

	dbStr := fmt.Sprintf(" %+.0fdB", vol)
	mono := ""
	if m.player.Mono() {
		mono = " " + activeToggle.Render("[M]")
	}
	label := labelStyle.Render("VOL ")
	if m.focus == focusVolume {
		label = activeToggle.Render("VOL ▸ ")
	}

	leftW := lipgloss.Width(left)
	fixedW := lipgloss.Width(label) + lipgloss.Width(dbStr) + lipgloss.Width(mono)
	barW := max(6, (m.layout.panelWidth-leftW-2-fixedW)*3/4)
	filled := int(frac * float64(barW))

	right := label + volBarStyle.Render(strings.Repeat("█", filled)) +
		dimStyle.Render(strings.Repeat("░", barW-filled)) + dimStyle.Render(dbStr) + mono

	gap := max(1, m.layout.panelWidth-leftW-lipgloss.Width(right))
	return left + strings.Repeat(" ", gap) + right
}

// providerName names the active provider for chrome that always shows a source
// row, even when there is only one provider to name.
func (m Model) providerName() string {
	if m.provider != nil {
		return m.provider.Name()
	}
	return "Unknown"
}

func (m Model) renderProviderPill() string {
	if len(m.providers) <= 1 {
		return ""
	}

	srcLabel := labelStyle.Render("SRC ")
	if m.focus == focusProvPill {
		srcLabel = activeToggle.Render("SRC ▸ ")
	}
	current := m.providers[m.provPillIdx].Name
	indicator := dimStyle.Render("[") + trackStyle.Render(current) + dimStyle.Render("]") +
		dimStyle.Render(fmt.Sprintf(" %d/%d", m.provPillIdx+1, len(m.providers)))
	if m.focus == focusProvPill {
		indicator = activeToggle.Render("["+current+"]") + dimStyle.Render(fmt.Sprintf(" %d/%d", m.provPillIdx+1, len(m.providers)))
	}
	if m.layout.panelWidth < 110 {
		return srcLabel + indicator
	}

	var neighbors []string
	if m.provPillIdx > 0 {
		neighbors = append(neighbors, dimStyle.Render("["+m.providers[m.provPillIdx-1].Name+"]"))
	}
	if m.provPillIdx+1 < len(m.providers) {
		neighbors = append(neighbors, dimStyle.Render("["+m.providers[m.provPillIdx+1].Name+"]"))
	}
	return srcLabel + strings.Join(append([]string{indicator}, neighbors...), " ")
}

func (m Model) renderPlaylistHeader() string {
	if ov, ok := m.activeOverlay(); ok {
		if query := m.appliedFilter(); query != "" {
			prefix := activeToggle.Render("  [Filter] ")
			tail := "  " + helpKey("Esc", "Clear")
			room := m.helpWidth() - lipgloss.Width(prefix) - lipgloss.Width(tail)
			return prefix + trackStyle.Render(truncate(terminalText(query), room)) + tail
		}
		return ov.header(&m)
	}
	if m.focus == focusProvider {
		label := m.provider.Name() + " / Playlists"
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

// An applied filter owns Esc, but the list now owns printable keys. Do not
// draw a text cursor after the user leaves the field.
func (m Model) appliedFilter() string {
	mode, _ := m.commandContext()
	switch mode {
	case commandModeKeymap:
		return m.keymap.filter
	case commandModeThemePicker:
		return m.themePicker.filter
	case commandModeVisPicker:
		return m.visPicker.filter
	case commandModeFileBrowser:
		if !m.fileBrowser.confirmReplace {
			return m.fileBrowser.filter
		}
	case commandModeNavBrowser:
		if !m.navBrowser.confirmReplace {
			return m.navBrowser.search
		}
	case commandModePlaylistManager:
		if !m.plManager.confirmDel {
			return m.plManager.filter
		}
	case commandModeSubs:
		return m.subs.filter
	}
	return ""
}

const (
	playbackHeaderLabel        = "── Playlist ── "
	playbackHeaderFocusedLabel = "▸─ Playlist ── "
	playbackHeaderTrailer      = " ──"
	playbackHeaderBaseWidth    = 15 + 3
	shuffleBadgeWidth          = len("[Shuffle]")
)

// playbackHeaderBadgeFits reports whether area fits in renderPlaybackHeader when
// focused. It matches renderPlaybackHeader widths with no ANSI styles.
func (m Model) playbackHeaderBadgeFits(area focusArea) bool {
	if m.layout.twoColumn || m.playlist == nil {
		return false
	}
	switch area {
	case focusShuffle:
		valueLen := len("Off")
		if m.playlist.Shuffled() {
			valueLen = len("On")
		}
		// "[Shuffle ▸ " has 11 cells, plus value and "]".
		return playbackHeaderBaseWidth+12+valueLen <= m.layout.panelWidth
	case focusRepeat:
		// Unfocused "[Shuffle]", one space, then "[Repeat ▸ <mode>]".
		repeatLen := len(m.playlist.Repeat().String())
		// "[Repeat ▸ " has 10 cells, plus value and "]".
		return playbackHeaderBaseWidth+shuffleBadgeWidth+1+11+repeatLen <= m.layout.panelWidth
	default:
		return false
	}
}

// renderPlaybackHeader renders the playback header and its status badges.
func (m Model) renderPlaybackHeader() string {
	// Badges in display order. A narrow pane drops whole badges off the tail
	// rather than letting the separator slice one mid-token.
	badges := make([]string, 0, 6)

	// The two-column body carries shuffle and repeat in its settings pane, so
	// the header only shows them when there is no pane to hold them.
	if !m.layout.twoColumn && m.layout.tier != layoutMinimal {
		if m.focus == focusShuffle {
			value := "Off"
			if m.playlist.Shuffled() {
				value = "On"
			}
			badges = append(badges, activeToggle.Render("[Shuffle ▸ "+value+"]"))
		} else if m.playlist.Shuffled() {
			badges = append(badges, activeToggle.Render("[Shuffle]"))
		} else {
			badges = append(badges, dimStyle.Render("[")+trackStyle.Render("Shuffle")+dimStyle.Render("]"))
		}

		repeatVal := m.playlist.Repeat().String()
		if m.focus == focusRepeat {
			badges = append(badges, activeToggle.Render(fmt.Sprintf("[Repeat ▸ %s]", repeatVal)))
		} else if m.playlist.Repeat() != 0 {
			badges = append(badges, activeToggle.Render(fmt.Sprintf("[Repeat: %s]", repeatVal)))
		} else {
			badges = append(badges, dimStyle.Render("[")+trackStyle.Render("Repeat")+dimStyle.Render(": ")+dimStyle.Render(repeatVal)+dimStyle.Render("]"))
		}
	}

	if m.layout.tier == layoutMinimal {
		if m.playlist.Shuffled() {
			badges = append(badges, activeToggle.Render("[Shuffle]"))
		}
		if mode := m.playlist.Repeat(); mode != 0 {
			badges = append(badges, activeToggle.Render("[Repeat: "+mode.String()+"]"))
		}
	}
	if qLen := m.playlist.QueueLen(); qLen > 0 {
		badges = append(badges, activeToggle.Render(fmt.Sprintf("[Queue: %d]", qLen)))
	}
	// Render from the cached favSet: the render path must not hit disk.
	if count := len(m.favSet); count > 0 {
		badges = append(badges, activeToggle.Render(fmt.Sprintf("[%s %d]", favHeart, count)))
	}
	if total := m.playlist.Len(); total > 0 {
		badges = append(badges, dimStyle.Render(fmt.Sprintf("[%d/%d]", m.playlist.Index()+1, total)))
	}

	headerStyle := dimStyle
	headerLabel := playbackHeaderLabel
	if m.focus == focusPlaylist {
		headerStyle = activeToggle
		headerLabel = playbackHeaderFocusedLabel
	}

	out := headerStyle.Render(headerLabel)
	width := lipgloss.Width(headerLabel) + lipgloss.Width(playbackHeaderTrailer)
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
	return out + dimStyle.Render(playbackHeaderTrailer)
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
					if idx < 0 || idx >= len(m.provPane.lists) {
						continue
					}
					p := m.provPane.lists[idx]
					prefix, style := m.providerRowStyle(p, j == m.provSearch.cursor)
					lines = append(lines, style.Render(m.providerRowLabel(prefix, p)))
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

			prefix, style := m.providerRowStyle(p, j == m.provPane.cursor)
			lines = append(lines, style.Render(m.providerRowLabel(prefix, p)))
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

	var lines []string
	for _, line := range wrapText(question, m.layout.panelWidth-2) {
		lines = append(lines, "  "+line)
	}
	if m.hideHelpBar || m.layout.bodyRows < 7 {
		lines = append(lines, "", "  "+m.renderHelp())
	}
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

func (m Model) renderPlaylist() string {
	budget := m.effectivePlaylistVisible()
	if budget <= 0 {
		return ""
	}

	if m.focus == focusProvider {
		return m.renderProviderList()
	}

	trackCount := m.playlist.Len()
	if trackCount == 0 {
		var lines []string
		if m.feedLoading || (m.provPane.loading && m.activeProviderPlaylistID != "") {
			lines = append(lines, loadingLine("Loading feed…"))
		} else if budget < 7 {
			lines = []string{
				dimStyle.Render("  No tracks loaded."),
				"  " + helpKey("o", "Files") + " " + helpKey("u", "URL"),
				"  " + helpKey("Esc", "Source") + " " + helpKey("Ctrl+F", "Search"),
			}
		} else {
			lines = append(lines, dimStyle.Render("  No tracks loaded."), dimStyle.Render("  To add music, press one of these keys:"), "")
			for _, key := range []string{"esc", "o", "u", "ctrl+f"} {
				if hint := m.commandHint(commandModeMain, key); hint != "" {
					lines = append(lines, hint)
				}
			}
		}
		return strings.Join(fitLines(lines, budget), "\n")
	}

	stateReporters := m.playbackStateReporters()
	hasPlayed := hasPlaybackStateFrom(stateReporters)
	currentIdx := m.playlist.Index()
	isPlaying := m.isPlaying()
	showHeaders := m.plShowsAlbumHeaders()
	queueLen := m.playlist.QueueLen()

	var cacheKey playlistCacheKey
	cacheable := m.playlistCache != nil && !hasPlayed
	if cacheable {
		var radioFavRev uint64
		if m.radioFavorites != nil {
			radioFavRev = m.radioFavorites.Revision()
		}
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
	indices, tracks := m.playlist.OrderWindowShallow(windowStart, budget+1)
	localScroll := scroll - windowStart

	lines := make([]string, 0, budget)
	numWidth := 1
	for n := trackCount; n >= 10; n /= 10 {
		numWidth++
	}
	cols := markerColumns{
		queue:    queueLen > 0,
		favorite: true,
		played:   hasPlayed,
	}
	markersWidth := 3 // cursor, playback state, and trailing space
	if cols.queue {
		markersWidth++
	}
	if cols.favorite {
		markersWidth++
	}
	if cols.played {
		markersWidth++
	}
	linePrefixWidth := markersWidth + numWidth + 2 // 2 for ". "

	for row := range m.playlistRows(tracks, localScroll, showHeaders) {
		if row.Index < 0 {
			if len(lines)+1 >= budget {
				continue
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

		var rowBuf strings.Builder
		if selected {
			rowBuf.WriteString(dimStyle.Render(">"))
		} else {
			rowBuf.WriteByte(' ')
		}
		// An unplayable track is never the playing one, so both share a cell.
		switch {
		case t.Unplayable:
			rowBuf.WriteString(playlistUnavailableStyle.Render("!"))
		case playing:
			rowBuf.WriteString(playlistActiveStyle.Render("▶"))
		default:
			rowBuf.WriteByte(' ')
		}

		queuePosition := 0
		if cols.queue {
			queuePosition = m.playlist.QueuePosition(i)
			if queuePosition > 0 {
				rowBuf.WriteString(activeToggle.Render("Q"))
			} else {
				rowBuf.WriteByte(' ')
			}
		}
		if cols.favorite {
			if m.playlistTrackFavorited(t) {
				rowBuf.WriteString(favMarkerStyle.Render(favHeart))
			} else {
				rowBuf.WriteByte(' ')
			}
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
			if mark != " " {
				rowBuf.WriteString(markStyle.Render(mark))
			} else {
				rowBuf.WriteByte(' ')
			}
		}
		rowBuf.WriteByte(' ')

		name := trackViewName(t)
		queueSuffix := ""
		if queuePosition > 0 && m.layout.panelWidth >= 64 {
			queueSuffix = fmt.Sprintf(" [Q%d]", queuePosition)
		}
		queueSuffixW := len(queueSuffix)
		duration := formatTrackTime(t.DurationSecs)
		durationLen := len(duration)
		durationGap := 0
		if duration != "" {
			durationGap = durationLen + 1
		}

		// State markers always occupy the same cells; low-priority queue position,
		// album, and unavailable labels appear only when the terminal has room.
		name = truncate(name, m.layout.panelWidth-linePrefixWidth-queueSuffixW-durationGap)
		// Truncate the album to fit whatever space remains after the track name.
		albumSuffix := ""
		nameLen := lipgloss.Width(name)
		if t.Unplayable && m.layout.panelWidth >= 68 {
			remaining := m.layout.panelWidth - linePrefixWidth - nameLen - queueSuffixW - durationGap
			if remaining >= len(" (unavailable)") {
				albumSuffix = " (unavailable)"
			}
		} else if album := terminalText(t.Album); album != "" && !showHeaders && m.layout.panelWidth >= 56 {
			remaining := m.layout.panelWidth - linePrefixWidth - nameLen - queueSuffixW - durationGap - 3 // 3 = " · "
			if remaining >= 4 {
				albumSuffix = " · " + truncate(album, remaining)
			}
		}

		numStr := fmt.Sprintf("%*d. ", numWidth, i+1)
		rowBuf.WriteString(style.Render(numStr + name))
		albumLen := 0
		if albumSuffix != "" {
			albumLen = lipgloss.Width(albumSuffix)
			rowBuf.WriteString(dimStyle.Render(albumSuffix))
		}
		if queueSuffix != "" {
			rowBuf.WriteString(activeToggle.Render(queueSuffix))
		}
		if duration != "" {
			lineWidth := linePrefixWidth + nameLen + albumLen + queueSuffixW
			padding := max(1, m.layout.panelWidth-lineWidth-durationLen)
			rowBuf.WriteString(repeatSpaces(padding))
			rowBuf.WriteString(dimStyle.Render(duration))
		}
		lines = append(lines, rowBuf.String())
	}

	out := strings.Join(padLines(lines, budget, len(lines)), "\n")
	if cacheable {
		m.playlistCache.key = cacheKey
		m.playlistCache.value = out
		m.playlistCache.valid = true
	}
	return out
}

// renderHelp renders the key hints of what owns the keys.
func (m Model) renderHelp() string {
	if prompt := m.promptCommands(); prompt != nil {
		return renderCommandHelp(prompt, m.helpWidth(), &m)
	}
	mode, _ := m.commandContext()
	return m.commandHelp(mode)
}

// renderBottomStatus renders the bottom status line: speed (left) and
// network stats (right) on the same row.
func (m Model) renderBottomStatus() string {
	// Left: speed indicator.
	speed := m.player.Speed()
	if speed == 0 {
		speed = 1.0
	}
	speedVal := fmt.Sprintf("%.2gx", speed)

	var left string
	speedLabel := labelStyle.Render("SPD ")
	if m.focus == focusSpeed {
		speedLabel = activeToggle.Render("SPD ▸ ")
		left = speedLabel + activeToggle.Render("["+speedVal+"]")
	} else if speed != 1.0 {
		left = speedLabel + activeToggle.Render("["+speedVal+"]")
	} else {
		left = speedLabel + dimStyle.Render("[") + trackStyle.Render(speedVal) + dimStyle.Render("]")
	}

	// Right: network stream stats (empty for local files).
	var right string
	if stats := m.networkStatsText(); stats != "" {
		right = dimStyle.Render(stats)
	}

	leftW := lipgloss.Width(left)
	rightW := lipgloss.Width(right)
	gap := max(1, m.layout.panelWidth-leftW-rightW)

	if right == "" {
		return left
	}
	return left + strings.Repeat(" ", gap) + right
}

// hasNetworkStats reports whether the active engine has stream byte counters.
func (m Model) hasNetworkStats() bool {
	if m.player == nil {
		return false
	}
	downloaded, total := m.player.StreamBytes()
	return downloaded > 0 || total > 0
}

// networkStatsText formats the live stream download counters, or "" for local
// playback where there is nothing to report. Shared by the bottom status line
// and the two-column settings pane.
func (m Model) networkStatsText() string {
	downloaded, total := m.player.StreamBytes()
	if downloaded <= 0 && total <= 0 {
		return ""
	}

	mb := float64(downloaded) / (1024 * 1024)
	text := fmt.Sprintf("↓ %.1f MB", mb)
	if total > 0 {
		totalMB := float64(total) / (1024 * 1024)
		pct := float64(downloaded) / float64(total) * 100
		text = fmt.Sprintf("↓ %.1f / %.1f MB (%.0f%%)", mb, totalMB, pct)
	}
	if m.network.speed > 0 {
		kbs := m.network.speed / 1024
		if kbs >= 1024 {
			text += fmt.Sprintf("  %.1f MB/s", kbs/1024)
		} else {
			text += fmt.Sprintf("  %.0f KB/s", kbs)
		}
	}
	return text
}
