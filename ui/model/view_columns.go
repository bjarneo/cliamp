package model

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/ui"
)

// The two-column body puts the playlist on the left and the focusable playback
// settings on the right, separated by blank space rather than a drawn rule.
// The stacked EQ/volume, source, and bottom status rows move into the settings
// pane, so the rows they used go to the playlist.

// eqBandLabels names the ten EQ bands. A band sitting at 0 dB shows its
// frequency instead of a gain, so the row doubles as the band legend.
var eqBandLabels = [10]string{"70", "180", "320", "600", "1k", "3k", "6k", "12k", "14k", "16k"}

// renderBodyRegion renders the playlist region: the playlist beside the
// settings pane in the two-column layout, or the full-width body otherwise.
func (m Model) renderBodyRegion() string {
	if !m.layout.twoColumn {
		return ui.FitRect(m.renderMainBody(), m.layout.panelWidth, m.layout.bodyRows)
	}

	rows := m.effectivePlaylistVisible()
	if rows <= 0 {
		return ""
	}

	leftBlock := m.renderPlaylistColumn()
	rightBlock := m.renderSettingsPane(rows)
	if m.caches != nil {
		key := bodyCacheKey{
			left:          leftBlock,
			right:         rightBlock,
			playlistWidth: m.layout.playlistWidth,
			settingsWidth: m.layout.settingsWidth,
			rows:          rows,
		}
		if m.caches.body.valid && m.caches.body.key == key {
			return m.caches.body.value
		}
		out := joinTwoColumns(leftBlock, rightBlock, m.layout.playlistWidth, m.layout.settingsWidth, rows)
		m.caches.body.key = key
		m.caches.body.value = out
		m.caches.body.valid = true
		return out
	}
	return joinTwoColumns(leftBlock, rightBlock, m.layout.playlistWidth, m.layout.settingsWidth, rows)
}

func joinTwoColumns(leftBlock, rightBlock string, leftW, rightW, rows int) string {
	left := columnLines(leftBlock, leftW, rows)
	right := columnLines(rightBlock, rightW, rows)

	joined := make([]string, rows)
	for i := range joined {
		joined[i] = left[i] + columnGutter + right[i]
	}
	return strings.Join(joined, "\n")
}

// renderPlaylistColumn renders the body against the playlist column width
// rather than the full frame. The render helpers draw to m.layout.panelWidth,
// so it narrows that width on its own copy of the Model.
func (m Model) renderPlaylistColumn() string {
	m.layout.panelWidth = m.layout.playlistWidth
	return m.renderMainBody()
}

// renderColumnHeaders renders the single header row above the two columns: the
// playlist header on the left and the settings label on the right, each
// separator running to its own column edge so the blank gutter between them
// stays open from the header down.
func (m Model) renderColumnHeaders() string {
	m.layout.panelWidth = m.layout.playlistWidth
	settingsFocus := m.focus != focusPlaylist && m.activeScreen() == screenMain
	return m.renderPlaylistHeader() +
		columnGutter +
		sectionHeader("Settings", "", m.layout.settingsWidth, settingsFocus)
}

// settingsPaneMaxRows is the pane's full height: source, volume, EQ preset,
// two band rows, shuffle, repeat, speed, network.
const settingsPaneMaxRows = 10

// paneRow is one settings-pane line together with how readily it is given up
// when the body cannot hold every row. Lower ranks are kept longer.
type paneRow struct {
	line  string
	rank  int
	focus focusArea // focusPlaylist marks non-focusable detail/info rows
}

const (
	rankControl = iota // a setting the listener reaches for directly
	rankMode           // shuffle and repeat
	rankSort           // view order
	rankDetail         // the EQ band gains behind the preset name
	rankInfo           // read-only network counters
)

// renderSettingsPane renders the right-hand column, ordered as a signal chain:
// where the audio comes from (SRC), how loud it is and how it is shaped (VOL,
// EQ), how the list plays (SHF, RPT, SPD), and last what the stream is doing
// (NET).
//
// A short body — a tall vis_rows can leave it only a few rows — sheds rows by
// rank rather than by position, so the read-only counters and the band detail
// go before anything the listener can change. Ranks are dropped whole: half an
// EQ curve, or shuffle without repeat, would read as a rendering bug rather
// than a compromise, so the pane can end up a row shorter than it was given.
func (m Model) renderSettingsPane(rows int) string {
	if m.panes == nil || m.panes.IsBuiltinOnly(ui.RegionSettings) {
		return m.renderSettingsBuiltin(rows)
	}
	panes := m.regionPanes(ui.RegionSettings)
	if len(panes) == 1 && panes[0].Pane == ui.PaneBuiltin {
		// Same shortcut rule as the visualizer band: a lone plugin pane is not
		// the settings column.
		return m.renderSettingsBuiltin(rows)
	}
	heights := ui.SplitWeights(rows, paneWeights(panes))
	var out []string
	for i, pane := range panes {
		block := ""
		switch {
		case pane.Vis != "":
			// A pane can show any visualizer, in either region. In a narrow
			// column the frame is tall instead of wide, so the built-in modes
			// that assume a band look cramped, but they render.
			block = m.renderPaneVis(pane.Region, pane.Pane, pane.Vis, heights[i], m.layout.settingsWidth)
		case pane.Pane == ui.PaneBuiltin:
			block = m.renderSettingsBuiltin(heights[i])
		default:
			block = m.renderPluginPane(pane.Pane, heights[i], m.layout.settingsWidth)
		}
		lines := strings.Split(block, "\n")
		for row := 0; row < heights[i]; row++ {
			if row < len(lines) {
				out = append(out, lines[row])
			} else {
				out = append(out, "")
			}
		}
	}
	return strings.Join(out, "\n")
}

func (m Model) renderSettingsBuiltin(rows int) string {
	if m.caches != nil && m.player != nil && m.playlist != nil {
		provName := ""
		if len(m.providers) > 1 && m.provPillIdx >= 0 && m.provPillIdx < len(m.providers) {
			provName = m.providers[m.provPillIdx].Name
		}
		key := settingsCacheKey{
			muted:         m.player.Muted(),
			detached:      m.playbackDetached,
			queueOpen:     m.queue.visible,
			details:       m.listening.showDetails,
			plPtr:         m.playlist,
			playlistRev:   m.playlist.Revision(),
			rows:          rows,
			width:         m.layout.settingsWidth,
			focus:         m.focus,
			volume:        m.player.Volume(),
			volumeMin:     m.player.VolumeMin(),
			mono:          m.player.Mono(),
			speed:         m.player.TrackSpeed(),
			eqBands:       m.player.EQBands(),
			eqPreset:      m.EQPresetName(),
			eqCursor:      m.eqCursor,
			shuffle:       m.playlist.Shuffled(),
			repeat:        m.playlist.Repeat(),
			provPillIdx:   m.provPillIdx,
			providerCount: len(m.providers),
			providerName:  provName,
			networkText:   m.networkStatsText(),
			showMetadata:  m.showMetadata,
			distinctKeys:  m.distinctKeys,
			themeIdx:      m.themeIdx,
			styleGen:      styleGen.Load(),
		}
		if m.showMetadata {
			// The fields change without an edit of the playlist, for example when
			// the player reports the ReplayGain of a track that starts.
			key.metadata = fmt.Sprint(m.metadataFields())
		}
		if m.caches.settings.valid && m.caches.settings.key == key {
			return m.caches.settings.value
		}
		out := m.renderSettingsBuiltinUncached(rows)
		m.caches.settings.key = key
		m.caches.settings.value = out
		m.caches.settings.valid = true
		return out
	}
	return m.renderSettingsBuiltinUncached(rows)
}

func (m Model) renderSettingsBuiltinUncached(rows int) string {
	metadataRows := m.metadataPaneRows(rows)
	pane := m.settingsPaneRows(rows - metadataRows)
	lines := make([]string, 0, len(pane))
	for _, r := range pane {
		lines = append(lines, r.line)
	}
	lines = append(lines, m.renderMetadataPane(metadataRows)...)
	if room := rows - len(lines); room >= 2 && !m.queue.visible && !m.showMetadata {
		next, _ := m.preview()
		if len(next) > 0 {
			if room >= 5 {
				lines = append(lines, "")
			}
			lines = append(lines, sectionHeader("Up next", "", m.layout.settingsWidth, false))
			for i, track := range next[:min(len(next), rows-len(lines))] {
				name := trackViewName(track)
				if track.Title != "" && (track.Artist == m.headerArtist || lipgloss.Width(name) > m.layout.settingsWidth-4) {
					name = terminalText(track.Title)
				}
				lines = append(lines, dimStyle.Render(fmt.Sprintf("%02d  ", i+1))+playlistItemStyle.Render(titleField(truncate(name, m.layout.settingsWidth-4))))
			}
		}
	}
	return bodyLines(lines, rows)
}

// settingsPaneRows returns the visible settings rows in display/Tab order,
// without padding. Rendering and focus must use the same row budget.
func (m Model) settingsPaneRows(rows int) []paneRow {
	w := m.layout.settingsWidth

	pane := make([]paneRow, 0, settingsPaneMaxRows)
	add := func(rank int, focus focusArea, lines ...string) {
		for _, line := range lines {
			if line != "" {
				pane = append(pane, paneRow{line: line, rank: rank, focus: focus})
			}
		}
	}

	add(rankControl, focusProvPill, m.settingsSource(w))
	add(rankControl, focusVolume, m.settingsVolume(w))
	add(rankControl, focusEQ, m.settingsEQPreset())
	add(rankDetail, focusPlaylist, m.settingsEQBands()...)
	add(rankMode, focusShuffle, m.settingsShuffle())
	add(rankMode, focusRepeat, m.settingsRepeat())
	add(rankSort, focusSort, m.settingsSort())
	add(rankControl, focusSpeed, m.settingsSpeed())
	add(rankInfo, focusPlaylist, m.settingsNetwork(w))

	for rank := rankInfo; rank > rankControl && len(pane) > rows; rank-- {
		pane = slices.DeleteFunc(pane, func(r paneRow) bool { return r.rank == rank })
	}

	return pane[:min(len(pane), max(0, rows))]
}

// settingsPaneFocusAreas returns the focusable controls that fit in budget rows.
// It uses the same rank rules as settingsPaneRows with no text render.
func (m Model) settingsPaneFocusAreas(budget int) []focusArea {
	if budget <= 0 {
		return nil
	}
	type rowSpec struct {
		rank  int
		focus focusArea
	}
	var buf [settingsPaneMaxRows]rowSpec
	rows := buf[:0]
	if len(m.providers) > 1 {
		rows = append(rows, rowSpec{rank: rankControl, focus: focusProvPill})
	}
	rows = append(rows,
		rowSpec{rank: rankControl, focus: focusVolume},
		rowSpec{rank: rankControl, focus: focusEQ},
	)
	for range eqBandRows {
		rows = append(rows, rowSpec{rank: rankDetail, focus: focusPlaylist})
	}
	rows = append(rows,
		rowSpec{rank: rankMode, focus: focusShuffle},
		rowSpec{rank: rankMode, focus: focusRepeat},
		rowSpec{rank: rankSort, focus: focusSort},
		rowSpec{rank: rankControl, focus: focusSpeed},
	)
	if m.hasNetworkStats() {
		rows = append(rows, rowSpec{rank: rankInfo, focus: focusPlaylist})
	}
	for rank := rankInfo; rank > rankControl && len(rows) > budget; rank-- {
		rows = slices.DeleteFunc(rows, func(r rowSpec) bool { return r.rank == rank })
	}
	rows = rows[:min(len(rows), budget)]
	areas := make([]focusArea, 0, len(rows))
	for _, r := range rows {
		if r.focus != focusPlaylist {
			areas = append(areas, r.focus)
		}
	}
	return areas
}

// settingsNetwork renders the live stream counters, or "" for local playback
// where there is nothing to report.
func (m Model) settingsNetwork(w int) string {
	stats := m.networkStatsText()
	if stats == "" {
		return ""
	}
	label := settingLabel("NET", false)
	return label + dimStyle.Render(truncate(stats, max(1, w-lipgloss.Width(label))))
}

// Reserve the cursor cell so that Tab never moves a value.
func settingLabel(label string, focused bool) string {
	label += repeatSpaces(max(0, 4-len(label)))
	if focused {
		return activeToggle.Render(label + cursorMarker + " ")
	}
	return dimStyle.Render(label + "  ")
}

func (m Model) settingsEQPreset() string {
	label := settingLabel("EQ", m.focus == focusEQ)
	if m.focus == focusEQ {
		// The band rows may be shed for space; editing must still show which
		// band changes and its gain before the lower-priority preset name.
		bands := m.player.EQBands()
		label += eqActiveStyle.Render(eqBandLabels[m.eqCursor] + " " + gainText(bands[m.eqCursor]) + " dB ")
	}
	preset := m.EQPresetName()
	if w := m.layout.settingsWidth; w > 0 {
		preset = truncate(preset, w-lipgloss.Width(label))
	}
	return label + playlistItemStyle.Render(preset)
}

// Keep the band values under the preset. Tight columns use a shorter indent.
const (
	eqBandIndent = "      "
	eqBandRows   = 2
)

// Show all ten gains around the midpoint at 0 dB. The preset line reports
// the exact frequency and gain of the focused band.
func (m Model) settingsEQBands() []string {
	const scale = "70  320 1k  6k  16k"
	indent := eqBandIndent[:min(len(eqBandIndent), max(0, m.layout.settingsWidth-len(scale)))]
	bands := m.player.EQBands()
	var cells [eqBandCount]string
	for i, gain := range bands {
		level := max(0, min(7, int(math.Round((gain+12)*7/24))))
		style := eqInactiveStyle
		if gain != 0 {
			style = trackStyle
		}
		if m.focus == focusEQ && i == m.eqCursor {
			style = eqActiveStyle.Reverse(true)
		}
		cells[i] = style.Render(string(rune('▁') + rune(level)))
	}
	return []string{indent + strings.Join(cells[:], " "), indent + dimStyle.Render(scale)}
}

// gainText returns a gain without decimals. A gain just below 0 is +0 and not -0.
func gainText(db float64) string { return fmt.Sprintf("%+.0f", math.Round(db)+0) }

// settingsVolume renders the volume bar sized to the column width.
func (m Model) settingsVolume(w int) string {
	if m.player.Muted() {
		return settingLabel("VOL", m.focus == focusVolume) + feedbackWarningStyle.Render("Muted")
	}
	vol := m.player.Volume()
	volMin := m.player.VolumeMin()
	frac := max(0, min(1, (vol-volMin)/(6-volMin)))

	dbStr := " " + gainText(vol) + " dB"
	mono := ""
	if m.player.Mono() {
		mono = " " + activeToggle.Render("M")
	}

	label := settingLabel("VOL", m.focus == focusVolume)
	barW := max(0, w-lipgloss.Width(label)-len(dbStr)-lipgloss.Width(mono))
	filled := int(frac * float64(barW))

	return label + volBarStyle.Render(strings.Repeat("█", filled)) +
		dimStyle.Render(strings.Repeat("░", barW-filled)) + playlistItemStyle.Render(dbStr) + mono
}

// settingsSource renders the active provider, or "" when there is only one
// source to pick from and the row would say nothing.
func (m Model) settingsSource(w int) string {
	if len(m.providers) <= 1 {
		return ""
	}
	label := settingLabel("SRC", m.focus == focusProvPill)
	nameStyle := playlistItemStyle
	if m.focus == focusProvPill {
		nameStyle = activeToggle
	}
	count := fmt.Sprintf("%d/%d", m.provPillIdx+1, len(m.providers))
	room := w - lipgloss.Width(label) - len(count)
	name := bidi.Field(truncate(terminalText(m.providers[m.provPillIdx].Name), room-1))
	return label + nameStyle.Render(name) + repeatSpaces(max(1, room-lipgloss.Width(name))) + dimStyle.Render(count)
}

// settingsSpeed renders the playback-speed row.
func (m Model) settingsSpeed() string {
	speed := m.player.TrackSpeed()
	if speed == 0 {
		speed = 1.0
	}
	val := strings.TrimSuffix(fmt.Sprintf("%.2f", speed), "0") + "x"
	return settingsRow("SPD", val, speed != 1, m.focus == focusSpeed)
}

// settingsShuffle and settingsRepeat render the playlist modes. They live in
// the pane rather than the playlist header here: the header has to fit inside
// the narrower playlist column, and these are settings like the rows above
// them, not counts describing the list.
func (m Model) settingsShuffle() string {
	value := "Off"
	if m.playlist.Shuffled() {
		value = "On"
	}
	return settingsRow("SHF", value, m.playlist.Shuffled(), m.focus == focusShuffle)
}

func (m Model) settingsRepeat() string {
	mode := m.playlist.Repeat()
	return settingsRow("RPT", mode.String(), mode != 0, m.focus == focusRepeat)
}

func settingsRow(label, value string, active, focused bool) string {
	style := dimStyle
	if active || focused {
		style = activeToggle
	}
	return settingLabel(label, focused) + style.Render(value)
}

// settingsSort renders the view order of the loaded tracks.
func (m Model) settingsSort() string {
	key := m.playlist.SortKey()
	value := "Original"
	if key != "" {
		value = strings.ToUpper(key[:1]) + key[1:]
	}
	return settingsRow("SRT", value, key != "", m.focus == focusSort)
}

// columnLines clips each line of a rendered block to w cells and pads it back
// out to exactly w, then pads the block to rows, so the gutter beside it stays
// on the same screen columns from the first row to the last.
func columnLines(block string, w, rows int) []string {
	lines := make([]string, rows)
	empty := repeatSpaces(w)
	rest := block
	i := 0
	for i < rows {
		line, after, hasNL := strings.Cut(rest, "\n")
		if line == "" {
			lines[i] = empty
		} else {
			lw := singleLineWidth(line)
			if lw > w {
				line = bidi.Truncate(line, w, "")
				lw = singleLineWidth(line)
			}
			if pad := w - lw; pad > 0 {
				line += repeatSpaces(pad)
			}
			lines[i] = line
		}
		i++
		if !hasNL {
			break
		}
		rest = after
	}
	for ; i < rows; i++ {
		lines[i] = empty
	}
	return lines
}
