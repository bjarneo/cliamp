package model

import (
	"cmp"
	"errors"
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/lyrics"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/theme"
)

// Inline overlays render in the playlist region while the now-playing,
// visualizer, and controls chrome stays live above them. Each overlay supplies
// three pieces, all the same vertical size as the normal playlist chrome so
// opening an overlay never shifts the layout height:
//
//   - a header line   (used by renderPlaylistHeader)
//   - a body          (fills effectivePlaylistVisible rows)
//   - a help line     (the hints of its command mode, used by renderHelp)
//
// overlayStack in overlays_table.go holds these pieces for each overlay, so the
// header, body, and help always describe the same overlay.

// — shared header/body helpers —

// sepHeader renders a labeled separator width cells wide. The label is
// embedded before the "─" fill, so separatorLine truncates it: it never wraps.
func sepHeader(label string, width int) string {
	return sectionHeader(label, "", width, true)
}

// sepHeaderN keeps the position visible even on a long breadcrumb.
func sepHeaderN(label string, pos, total, width int) string {
	if total <= 0 {
		return sepHeader(label, width)
	}
	count := fmt.Sprintf("%d/%d", pos, total)
	return positionRule(sectionHeader(label, count, width, true), pos, total)
}

// The heavy segment tracks the cursor without taking a column from the list.
func positionRule(header string, pos, total int) string {
	if total <= 10 || pos < 1 || pos > total {
		return header
	}
	start := strings.LastIndex(header, "────────")
	if start < 0 {
		return header
	}
	end := start + len("────────")
	for start >= len("─") && header[start-len("─"):start] == "─" {
		start -= len("─")
	}
	length := (end - start) / len("─")
	thumb := min(4, max(2, length/total))
	offset := start + (length-thumb)*(pos-1)/(total-1)*len("─")
	return header[:offset] + strings.Repeat("━", thumb) + header[offset+thumb*len("─"):]
}

// sectionHeader renders a label, a rule and a count. The label must be clean
// text: a caller passes a name of a file or a server through fieldText.
func sectionHeader(label, count string, width int, focused bool) string {
	style := labelStyle
	if focused {
		style = activeToggle
	}
	if width < len(count)+10 {
		return dimStyle.Render(separatorLine("── "+label+" ", width))
	}
	label = truncate(label, width-len(count)-6)
	left := dimStyle.Render("── ") + style.Render(label) + " "
	if count == "" {
		return fillSeparator(left, width)
	}
	return fillSeparator(left, width-len(count)-1) + dimStyle.Render(" "+count)
}

// promptHeader renders an editable input with the shared editor cursor at its
// actual insertion point, then clips it to the panel width. The label must be
// clean text. The label and the input are fields, so neither sets the direction
// of the other.
func (m Model) promptHeader(field, label, value string) string {
	prefix := "  " + truncate(label, m.helpWidth()-12) + ": "
	return playlistSelectedStyle.Render(prefix + bidi.Field(m.textWithCursor(field, value, max(1, m.layout.panelWidth-lipgloss.Width(prefix)))))
}

// filterHeader renders the line of an open search or filter input. Every
// input uses it, so each one shows the same mode badge, such as
// "[Search: Spotify]", then the query with the editor cursor, an optional
// count, and the key that exits the mode. The line stays one panel wide. On a
// narrow panel it drops the count first and then the exit hint. The help line
// still shows Esc. The label must be clean text.
func (m Model) filterHeader(label, field, query, count string) string {
	const minInput, minLabel = 8, 12
	exit := "  " + helpKey("Esc", "Exit")
	tail := exit
	if count != "" {
		tail = dimStyle.Render("  "+count) + exit
	}
	if m.layout.panelWidth <= 0 {
		return activeToggle.Render("  ["+label+"]") + " " + playlistSelectedStyle.Render(bidi.Field(m.textWithCursor(field, query, 0))) + tail
	}
	// The badge adds five columns: two spaces, two brackets, and one space.
	labelRoom := func() int {
		return m.layout.panelWidth - lipgloss.Width(tail) - 5 - min(lipgloss.Width(query)+1, minInput)
	}
	for _, shorter := range []string{exit, ""} {
		if labelRoom() >= min(lipgloss.Width(label), minLabel) {
			break
		}
		tail = shorter
	}
	label = truncate(label, max(1, labelRoom()))
	inputRoom := m.layout.panelWidth - lipgloss.Width(tail) - 5 - lipgloss.Width(label)
	input := m.textWithCursor(field, query, max(1, inputRoom))
	return activeToggle.Render("  ["+label+"]") + " " + playlistSelectedStyle.Render(bidi.Field(input)) + tail
}

// windowList renders items[scroll:] into at most budget rows, applying the
// cursor highlight via cursorLine.
func (m Model) windowList(items []string, cursor, scroll, budget int) string {
	return m.windowListFunc(len(items), cursor, scroll, budget, func(i int) string {
		return items[i]
	})
}

// windowListFunc formats and renders only the visible rows starting at scroll.
func (m Model) windowListFunc(count, cursor, scroll, budget int, label func(int) string) string {
	if budget <= 0 {
		return ""
	}
	if scroll < 0 {
		scroll = 0
	}
	lines := make([]string, 0, budget)
	for i := scroll; i < count && len(lines) < budget; i++ {
		lines = append(lines, m.cursorLine(label(i), i == cursor))
	}
	return strings.Join(padLines(lines, budget, len(lines)), "\n")
}

// bodyLines fits pre-built lines into the budget (truncate + pad to budget).
func bodyLines(lines []string, budget int) string {
	if budget <= 0 {
		return ""
	}
	return strings.Join(fitLines(lines, budget), "\n")
}

// bodyMessage renders a single dim message line into the budget. msg is clean
// text, and a name in it is a field.
func bodyMessage(msg string, budget int) string {
	return bodyLines([]string{dimStyle.Render("  " + msg)}, budget)
}

// renderSearchOverlayResults renders the search results grouped into labeled
// sections, so albums are visibly a different kind of result than the tracks
// below them rather than one long undifferentiated list.
func (m Model) renderSearchOverlayResults(budget int) string {
	lines := make([]string, 0, budget)
	for row := range searchOverlayRows(m.searchOverlay.results, m.searchOverlay.scroll) {
		if len(lines) >= budget {
			break
		}
		if row.Index < 0 {
			if budget == 1 {
				continue
			}
			lines = append(lines, dimStyle.Render(labeledSeparator("", row.Section, m.layout.panelWidth)))
			continue
		}
		lines = append(lines, m.trackLine(row.Track, trackRow{selected: row.Index == m.searchOverlay.cursor}))
	}
	return strings.Join(padLines(lines, budget, len(lines)), "\n")
}

// renderTrackRowsBody renders a track list with optional album headers into
// the playlist region budget and highlights the row at cursor.
func (m Model) renderTrackRowsBody(tracks []playlist.Track, cursor, scroll, budget int, showHeaders bool) string {
	lines := make([]string, 0, budget)
	digits := len(fmt.Sprint(len(tracks)))
	for row := range m.playlistRows(tracks, scroll, showHeaders) {
		if len(lines) >= budget {
			break
		}
		if row.Index < 0 {
			lines = append(lines, m.albumSeparator(row.Album, row.Year))
			continue
		}
		lines = append(lines, m.trackLine(row.Track, trackRow{
			number: row.Index + 1, digits: digits, selected: row.Index == cursor, albumHeader: showHeaders,
		}))
	}
	return bodyLines(lines, budget)
}

// — dispatch —

// overlayView bundles the render pieces of an inline overlay: the header line
// (shown where the playlist header is) and the body that fills the playlist
// region. The help line comes from the command mode of the overlay. The pieces
// are method expressions (func(*Model)), not bound method values, so building
// an overlayView does not copy the Model onto the heap on the render hot path.
type overlayView struct {
	header func(*Model) string
	body   func(*Model) string
}

// activeOverlay returns the render pieces of the top overlay. It returns
// ok=false when no overlay is open, and for the full-screen visualizer, which
// replaces the whole frame. renderPlaylistHeader and renderMainBody each call
// this and invoke the piece they need with &m.
func (m Model) activeOverlay() (overlayView, bool) {
	spec, ok := m.topOverlay()
	if !ok || spec.view.body == nil {
		return overlayView{}, false
	}
	return spec.view, true
}

// renderMainBody returns the active overlay's body, or the playlist when no
// overlay is open.
func (m Model) renderMainBody() string {
	if name := m.listening.restoreName; name != "" && !m.keymap.visible {
		b := m.listening.bookmarks[name]
		lines := []string{labelStyle.Render("  Restore " + fieldText(name) + "?"), dimStyle.Render("  This replaces the playlist.")}
		if b.index >= 0 && b.index < len(b.tracks) {
			lines = append(lines, "  "+truncate(trackViewName(b.tracks[b.index]), m.layout.panelWidth-2))
		}
		if m.hideHelpBar {
			lines = append(lines, m.renderHelp())
		}
		return bodyLines(lines, m.effectivePlaylistVisible())
	}
	if ov, ok := m.activeOverlay(); ok {
		return ov.body(&m)
	}
	return m.renderPlaylist()
}

// — search —

func (m Model) searchHeaderLine() string {
	return m.filterHeader("Filter: Playlist", "playlist-search", m.search.query, m.formatListMatchCount(len(m.search.results), m.playlist.Len()))
}

// — theme picker —

func (m Model) themeCount() int { return len(m.themes) + 1 }

func (m Model) themePickerHeaderLine() string {
	if m.themePicker.isFiltered() {
		return m.filterHeader("Filter: Themes", "theme-picker-filter", m.themePicker.filter, fmt.Sprintf("%d/%d", m.themePickerViewCount(), m.themeCount()))
	}
	return sepHeaderN("Themes", m.themePicker.cursor+1, m.themePickerViewCount(), m.layout.panelWidth)
}

func (m Model) renderThemeBody() string {
	budget := m.effectivePlaylistVisible()
	total := m.themeCount()
	count := m.themePicker.viewCount(total)
	if count == 0 {
		return bodyMessage("No matches.", budget)
	}
	return m.windowListFunc(count, m.themePicker.cursor, m.themePicker.scroll, budget, func(i int) string {
		raw, ok := m.themePicker.rawIndex(i, total)
		if !ok || raw == 0 {
			return theme.DefaultName
		}
		return fieldText(m.themes[raw-1].Name)
	})
}

// — device picker —

func (m Model) deviceHeaderLine() string {
	if m.devicePicker.loading {
		return sepHeader("Audio Devices", m.layout.panelWidth)
	}
	return sepHeaderN("Audio Devices", m.devicePicker.cursor+1, len(m.devicePicker.devices), m.layout.panelWidth)
}

func (m Model) renderDeviceBody() string {
	budget := m.effectivePlaylistVisible()
	if m.devicePicker.loading {
		return bodyLines([]string{loadingLine("Loading devices…")}, budget)
	}
	if len(m.devicePicker.devices) == 0 {
		return bodyMessage("No audio output devices found.", budget)
	}
	return m.windowListFunc(len(m.devicePicker.devices), m.devicePicker.cursor, m.devicePicker.scroll, budget, func(i int) string {
		d := m.devicePicker.devices[i]
		label := fieldText(cmp.Or(d.Description, d.Name))
		if d.Active {
			label += " " + activeToggle.Render("●")
		}
		return label
	})
}

// — queue —

// renderQueueBody lists the queued tracks the way the playlist pane lists its
// own: grouped under a show or album header, with played markers and durations.
// The queue holds the same tracks, so reading it should not feel like reading a
// different kind of list.
func (m Model) renderQueueBody() string {
	budget := m.effectivePlaylistVisible()
	if budget <= 0 {
		return ""
	}
	total := m.playlist.QueueLen()
	if total == 0 {
		if m.helpWidth() < 48 {
			return bodyLines([]string{
				dimStyle.Render("  The queue is empty."),
				m.pressKeyHint(commandModeMain, "a", "on a playlist track"),
				dimStyle.Render("  to play it next."),
			}, budget)
		}
		return bodyLines([]string{
			dimStyle.Render("  The queue is empty."),
			m.pressKeyHint(commandModeMain, "a", "on a playlist track to play it next."),
		}, budget)
	}
	if m.queue.confirmClear {
		lines := []string{dimStyle.Render(fmt.Sprintf("  Remove all tracks (%d)?", total))}
		if m.hideHelpBar {
			lines = append(lines, "  "+m.renderHelp())
		}
		return bodyLines(lines, budget)
	}

	stateReporters := m.playbackStateReporters()
	if !hasPlaybackStateFrom(stateReporters) {
		stateReporters = nil
	}
	numWidth := len(fmt.Sprintf("%d", total))
	scroll := clampedScroll(m.queue.scroll, m.queue.cursor, total, budget)
	// The window only needs the tracks around the cursor, so a long queue is
	// not cloned on every frame.
	windowStart := max(0, scroll-1)
	tracks := m.playlist.QueueWindow(windowStart, 2*budget+2)
	// clampedScroll counts tracks, but album headers take rows too.
	localScroll := m.fitHeaderScroll(tracks, scroll-windowStart, m.queue.cursor-windowStart, budget, m.showAlbumHeaders)

	lines := make([]string, 0, budget)
	for row := range m.playlistRows(tracks, localScroll, m.showAlbumHeaders) {
		if len(lines) >= budget {
			break
		}
		if row.Index < 0 {
			// A header on the last row would hide the track under it, and the
			// track is what the row is for.
			if len(lines)+1 < budget {
				lines = append(lines, m.albumSeparator(row.Album, row.Year))
			}
			continue
		}
		lines = append(lines, m.queueRow(row.Track, windowStart+row.Index, numWidth, stateReporters))
	}
	return strings.Join(padLines(lines, budget, len(lines)), "\n")
}

// queueRow renders one queued track: cursor, played marker, position, title,
// and a right-aligned duration.
func (m Model) queueRow(t playlist.Track, idx, numWidth int, reporters []provider.PlaybackStateReporter) string {
	selected := idx == m.queue.cursor
	stateMarker, stateStyle := " ", playlistActiveStyle
	if t.Unplayable {
		stateMarker, stateStyle = "!", playlistUnavailableStyle
	} else if state, ok := playbackStateFrom(reporters, t); ok {
		switch {
		case state.Played:
			stateMarker, stateStyle = playedMarker, activeToggle
		case state.Position > 0:
			stateMarker, stateStyle = partialMarker, dimStyle
		}
	}
	return m.trackLine(t, trackRow{
		markers: stateStyle.Render(stateMarker), number: idx + 1, digits: numWidth, selected: selected, albumHeader: m.showAlbumHeaders,
	})
}

// clampedScroll keeps the cursor inside the visible window without mutating
// the overlay's stored scroll, which the key handler owns.
func clampedScroll(scroll, cursor, count, budget int) int {
	if count <= budget {
		return 0
	}
	scroll = min(max(0, scroll), max(0, count-budget))
	if cursor < scroll {
		return cursor
	}
	if cursor >= scroll+budget {
		return min(cursor-budget+1, count-budget)
	}
	return scroll
}

// — track info —

func (m Model) renderInfoBody() string {
	budget := m.effectivePlaylistVisible()
	lines := m.infoLines()
	start := min(m.info.scroll, max(0, len(lines)-budget))
	end := min(start+budget, len(lines))
	return bodyLines(lines[start:end], budget)
}

func (m Model) infoLines() []string {
	var lines []string
	add := func(label, value string) {
		prefix := "  " + label + ": "
		width := m.layout.panelWidth - lipgloss.Width(prefix)
		if m.bidi {
			// The rows of a right-to-left value need its complete text for
			// their order, so it breaks as one field.
			value = bidi.Wrap(bidi.Field(value), width)
		}
		if width > 0 {
			value = ansi.Hardwrap(value, width, true)
		}
		for part := range strings.SplitSeq(value, "\n") {
			lines = append(lines, dimStyle.Render(prefix)+trackStyle.Render(part))
			prefix = repeatSpaces(lipgloss.Width(prefix))
		}
	}
	for _, field := range m.metadataFields() {
		add(field.label, field.value)
	}
	if path := metadataText(m.selectedMetadataTrack().Path); path != "" {
		add("Path", path)
	}
	if len(lines) == 0 {
		lines = append(lines, dimStyle.Render("  No track metadata available."))
	}
	return lines
}

func (m *Model) infoMaybeAdjustScroll() {
	m.info.scroll = min(m.info.scroll, max(0, len(m.infoLines())-m.effectivePlaylistVisible()))
}

// — URL input —

func (m Model) renderURLBody() string {
	budget := m.effectivePlaylistVisible()
	lines := []string{dimStyle.Render("  Paste a track or playlist URL.")}
	if m.urlInput.err != "" {
		lines = []string{errorStyle.Render("  " + m.urlInput.err)}
	}
	return bodyLines(lines, budget)
}

// — provider sign-in code —

func (m Model) renderAuthCodeBody() string {
	budget := m.effectivePlaylistVisible()
	lines := []string{dimStyle.Render("  Type the code and press enter; esc closes.")}
	if m.authCode.hint != "" {
		lines = append(lines, dimStyle.Render("  "+m.authCode.hint))
	}
	if m.authCode.err != "" {
		lines = append(lines, errorStyle.Render("  "+m.authCode.err))
	}
	return bodyLines(lines, budget)
}

// — jump to time —

func (m Model) renderJumpBody() string {
	budget := m.effectivePlaylistVisible()
	pos, dur := m.cachedClock()
	dur = playlist.KnownDuration(dur)
	inputLine := dimStyle.Render("  " + formatJumpPlaceholder(dur))
	if m.jump.input != "" {
		inputLine = playlistSelectedStyle.Render("  " + m.textWithCursor("jump", m.jump.input, m.layout.panelWidth-2))
	}
	lines := []string{
		dimStyle.Render(fmt.Sprintf("  %s / %s", formatClock(pos), formatClock(dur))),
		inputLine,
	}
	if m.jump.err != "" {
		lines = append(lines, errorStyle.Render("  "+m.jump.err))
	}
	return bodyLines(lines, budget)
}

// — lyrics —

func (m Model) renderLyricsBody() string {
	visible := m.effectivePlaylistVisible()
	if visible <= 0 {
		return ""
	}

	var lines []string
	switch {
	case m.lyrics.loading:
		lines = append(lines, loadingLine("Searching for lyrics..."))
	case m.lyrics.err != nil:
		if errors.Is(m.lyrics.err, lyrics.ErrNotFound) {
			lines = append(lines, dimStyle.Render("  No lyrics found for this track."))
		} else {
			text := "Lyrics fetch failed: " + terminalText(m.lyrics.err.Error())
			lines = append(lines, errorStyle.Render("  "+truncate(text, m.layout.panelWidth-2)))
		}
	case len(m.lyrics.lines) == 0:
		artist, title := m.lyricsArtistTitle()
		if artist == "" && title == "" {
			lines = append(lines, dimStyle.Render("  No artist/title metadata available."))
			if track, idx := m.currentPlaybackTrack(); idx >= 0 && track.Stream {
				lines = append(lines, dimStyle.Render("  Waiting for stream metadata..."))
			}
		} else {
			lines = append(lines, dimStyle.Render("  No lyrics loaded. Press r to retry."))
		}
	case m.lyricsSyncable() && m.lyricsHaveTimestamps():
		pos := m.lyricsPlaybackPosition()
		activeIdx := -1
		for i, line := range m.lyrics.lines {
			if line.Start <= pos {
				activeIdx = i
			} else {
				break
			}
		}
		half := visible / 2
		startIdx := max(activeIdx-half, 0)
		endIdx := startIdx + visible
		if endIdx > len(m.lyrics.lines) {
			endIdx = len(m.lyrics.lines)
			startIdx = max(endIdx-visible, 0)
		}
		for i := startIdx; i < endIdx; i++ {
			style := dimStyle
			if i == activeIdx {
				style = playlistSelectedStyle
			}
			lines = append(lines, style.Render(m.lyricRow(i)))
		}
	default:
		endIdx := min(m.lyrics.scroll+visible, len(m.lyrics.lines))
		for i := m.lyrics.scroll; i < endIdx; i++ {
			lines = append(lines, dimStyle.Render(m.lyricRow(i)))
		}
	}
	return bodyLines(lines, visible)
}

// lyricRow returns the text of lyric line i, cut to the panel width.
func (m Model) lyricRow(i int) string {
	text := terminalText(m.lyrics.lines[i].Text)
	if text == "" {
		text = "♪"
	}
	return "  " + bidi.Field(truncate(text, m.layout.panelWidth-2))
}

// — online (net) search —

// providerName returns the name of prov, or "" when prov is nil.
func providerName(prov playlist.Provider) string {
	if prov == nil {
		return ""
	}
	return prov.Name()
}

func (m Model) netSearchHeaderLine() string {
	if m.netSearch.screen == netSearchResults {
		return sepHeaderN("YouTube Results", m.netSearch.cursor+1, len(m.netSearch.results), m.layout.panelWidth)
	}
	return m.filterHeader("Search: YouTube", "net-search", m.netSearch.query, "")
}

func (m Model) renderNetSearchBody() string {
	budget := m.effectivePlaylistVisible()
	if m.netSearch.screen == netSearchInput {
		var lines []string
		if m.netSearch.err != "" {
			lines = append(lines, errorStyle.Render("  "+terminalText(m.netSearch.err)))
		} else if m.netSearch.from != "" {
			hint := fmt.Sprintf("%s has no Ctrl+F search. This searches YouTube. To filter a list, press /.", m.netSearch.from)
			lines = append(lines, dimWrapped(hint, m.helpWidth())...)
		}
		if m.netSearch.loading {
			lines = append(lines, loadingLine("Searching YouTube..."))
		} else {
			lines = append(lines, dimStyle.Render("  Press Enter to search."))
		}
		return bodyLines(lines, budget)
	}

	if len(m.netSearch.results) == 0 {
		return bodyMessage("No results", budget)
	}
	return m.renderTrackRowsBody(m.netSearch.results, m.netSearch.cursor, m.netSearch.scroll, budget, false)
}

// — provider (Spotify) search —

func (m Model) searchOverlayHeaderLine() string {
	switch m.searchOverlay.screen {
	case searchOverlayResults:
		if m.searchOverlay.confirmReplace {
			return sepHeader("Replace playlist?", m.layout.panelWidth)
		}
		return sepHeaderN("Results", m.searchOverlay.cursor+1, len(m.searchOverlay.results), m.layout.panelWidth)
	case searchOverlayPlaylist:
		return sepHeaderN("Add to Playlist", m.searchOverlay.cursor+1, len(m.searchOverlay.playlists)+1, m.layout.panelWidth)
	case searchOverlayNewName:
		return m.promptHeader("search-overlay-playlist-name", "New Playlist", m.searchOverlay.newName)
	default:
		return m.filterHeader("Search: "+fieldText(providerName(m.searchOverlay.prov)), "search-overlay", m.searchOverlay.query, "")
	}
}

// localSearchScope explains that the search of the Local provider covers only
// the saved playlists, and not the loaded list.
func (m Model) localSearchScope() []string {
	if m.localProvider == nil || m.searchOverlay.prov == nil || m.searchOverlay.prov.Name() != m.localProvider.Name() {
		return nil
	}
	return dimWrapped("Local searches your saved playlists. To filter the loaded list, press Esc and then /.", m.helpWidth())
}

func (m Model) renderSearchOverlayBody() string {
	budget := m.effectivePlaylistVisible()
	errorMessage := m.searchOverlay.visibleError()
	showError := errorMessage != ""
	bodyBudget := budget
	if showError {
		bodyBudget = max(0, bodyBudget-1)
	}
	var body string
	switch m.searchOverlay.screen {
	case searchOverlayResults:
		switch {
		case m.searchOverlay.confirmReplace:
			body = m.replacePrompt("the selected result", bodyBudget)
		case m.searchOverlay.albumLoading:
			noun := "album"
			if i := m.searchOverlay.cursor; i >= 0 && i < len(m.searchOverlay.results) {
				noun = albumNoun(m.searchOverlay.results[i])
			}
			body = bodyLines([]string{loadingLine("Loading " + noun + "…")}, bodyBudget)
		case len(m.searchOverlay.results) == 0:
			body = bodyLines(append([]string{dimStyle.Render("  No results")}, m.localSearchScope()...), bodyBudget)
		default:
			body = m.renderSearchOverlayResults(bodyBudget)
		}
	case searchOverlayPlaylist:
		if m.searchOverlay.loading {
			body = bodyLines([]string{loadingLine("Loading playlists…")}, bodyBudget)
			break
		}
		if bodyBudget <= 0 {
			break
		}
		var track playlist.Track
		if m.searchOverlay.selTrack != nil {
			track = *m.searchOverlay.selTrack
		}
		head := playlistItemStyle.Render("  " + titleField(truncate(trackViewName(track), m.layout.panelWidth-2)))
		count := len(m.searchOverlay.playlists) + 1
		list := m.windowListFunc(count, m.searchOverlay.cursor, m.searchOverlay.scroll, max(0, bodyBudget-1), func(i int) string {
			if i < len(m.searchOverlay.playlists) {
				return fieldText(m.searchOverlay.playlists[i].Name)
			}
			return "+ New Playlist..."
		})
		if list == "" {
			body = head
		} else {
			body = strings.Join([]string{head, list}, "\n")
		}
	case searchOverlayNewName:
		body = bodyMessage("Enter a name for the new playlist above.", bodyBudget)
	default:
		var lines []string
		if m.searchOverlay.loading {
			lines = append(lines, loadingLine("Searching "+providerName(m.searchOverlay.prov)+"..."))
		} else {
			lines = append(lines, dimStyle.Render("  Type a query and press Enter to search."))
			lines = append(lines, m.localSearchScope()...)
		}
		body = bodyLines(lines, bodyBudget)
	}
	if showError {
		errLine := errorStyle.Render("  " + terminalText(errorMessage))
		if body == "" {
			return errLine
		}
		return strings.Join([]string{body, errLine}, "\n")
	}
	return body
}
