package model

import (
	"fmt"
	"strings"

	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/internal/bidi"
)

// renderVisPickerList renders the visualizer mode list for the playlist region
// while the picker is open. The header and help line are supplied by the main
// layout (renderPlaylistHeader / renderHelp).
func (m Model) renderVisPickerList() string {
	budget := m.effectivePlaylistVisible()
	total := len(m.visPicker.modes)
	count := m.visPicker.viewCount(total)
	if count == 0 {
		return bodyMessage("No matches.", budget)
	}
	return m.windowListFunc(count, m.visPicker.cursor, m.visPicker.scroll, budget, func(i int) string {
		raw, ok := m.visPicker.rawIndex(i, total)
		if !ok {
			return ""
		}
		return m.visPicker.modes[raw]
	})
}

func (m Model) visPickerHeaderLine() string {
	if m.visPicker.isFiltered() {
		return m.filterHeader("Filter: Visualizers", "visualizer-picker-filter", m.visPicker.filter, fmt.Sprintf("%d/%d", m.visPickerViewCount(), len(m.visPicker.modes)))
	}
	return sepHeaderN("Visualizers", m.visPicker.cursor+1, m.visPickerViewCount(), m.layout.panelWidth)
}

// — playlist (inline) —

func (m Model) plMgrHeaderLine() string {
	if m.plManager.filtering {
		label := "Filter: Playlist"
		if m.plManager.screen == plMgrScreenTracks {
			label = "Filter: Tracks"
		}
		return m.filterHeader(label, "playlist-manager-filter", m.plManager.filter, "")
	}
	switch m.plManager.screen {
	case plMgrScreenTracks:
		label := "Playlist: " + fieldText(m.plManager.selPlaylist)
		if n := len(m.plManager.marked); n > 0 {
			label += fmt.Sprintf(" · %d marked", n)
		}
		if m.plManager.sortMode > 0 {
			mode := plMgrSortModes[(m.plManager.sortMode-1)%len(plMgrSortModes)]
			label += " · sort: " + mode
		}
		return sepHeaderN(label, m.plManager.cursor+1, len(m.plManager.tracks), m.layout.panelWidth)
	case plMgrScreenDirs:
		label := "Directory sources: " + fieldText(m.plManager.selPlaylist)
		return sepHeaderN(label, m.plManager.cursor+1, len(m.plManager.dirs), m.layout.panelWidth)
	case plMgrScreenNewName:
		return m.promptHeader("playlist-manager-new-name", "New Playlist", m.plManager.newName)
	case plMgrScreenRename:
		return m.promptHeader("playlist-manager-rename", "Rename "+fieldText(m.plManager.renameOldName), m.plManager.renameName)
	default:
		return sepHeaderN("Playlists", m.plManager.cursor+1, m.plMgrListViewCount(), m.layout.panelWidth)
	}
}

func (m Model) renderPlMgrBody() string {
	if m.plManager.loading != "" {
		return bodyMessage("Loading "+fieldText(m.plManager.loading)+"... Esc to cancel", m.effectivePlaylistVisible())
	}
	switch m.plManager.screen {
	case plMgrScreenTracks:
		return m.renderPlMgrTracksBody()
	case plMgrScreenDirs:
		return m.renderPlMgrDirsBody()
	case plMgrScreenNewName, plMgrScreenRename:
		return m.renderPlMgrFormBody()
	default:
		return m.renderPlMgrListBody()
	}
}

func (m Model) renderPlMgrFormBody() string {
	budget := m.effectivePlaylistVisible()
	prompt := "Enter creates an empty playlist, then opens the file browser."
	if m.plManager.screen == plMgrScreenRename {
		prompt = "Enter a new name for the playlist above."
	}
	lines := dimWrapped(prompt, m.helpWidth())
	if m.plManager.inputErr != "" {
		lines = append(lines, errorStyle.Render("  "+m.plManager.inputErr))
	}
	return bodyLines(lines, budget)
}

func (m Model) renderPlMgrListBody() string {
	budget := m.effectivePlaylistVisible()

	visibleN := len(m.plManager.playlists)
	if m.plManager.filter != "" {
		visibleN = len(m.plManager.filtered)
	}

	// Empty state: no playlists at all.
	if len(m.plManager.playlists) == 0 {
		if budget < 5 {
			return bodyLines([]string{m.cursorLine("+ New Playlist...", true), dimStyle.Render("  Press Enter to create one."), dimStyle.Render("  Press w to save loaded tracks.")}, budget)
		}
		return bodyLines([]string{
			dimStyle.Render("  No playlists yet."),
			dimStyle.Render("  Press Enter or a to create one."),
			dimStyle.Render("  Press w to save the loaded tracks to a new playlist."),
			"",
			m.cursorLine("+ New Playlist...", true),
		}, budget)
	}

	// Filtered with no matches: still allow "+ New Playlist..."
	if m.plManager.filter != "" && visibleN == 0 {
		newLabel := "+ New Playlist \"" + fieldText(m.plManager.filter) + "\"..."
		return bodyLines([]string{
			dimStyle.Render(bidi.Sprintf("  No playlists match %q", m.plManager.filter)),
			m.cursorLine(newLabel, m.plManager.cursor == 0),
		}, budget)
	}

	startView := m.plManager.scroll
	if startView < 0 || startView > visibleN {
		startView = 0
	}
	foundUser := false
	for i := range startView {
		if m.plManager.playlists[m.plMgrPlaylistRealIndex(i)].Name != history.PlaylistName {
			foundUser = true
			break
		}
	}

	lines := make([]string, 0, budget)
	for i := startView; i < visibleN && len(lines) < budget; i++ {
		idx := m.plMgrPlaylistRealIndex(i)
		p := m.plManager.playlists[idx]
		if p.Name != history.PlaylistName {
			if !foundUser && i > startView {
				lines = append(lines, "")
				if len(lines) >= budget {
					break
				}
			}
			foundUser = true
		}
		label := playlistLabel("", p)
		if p.DirSourceCount > 0 {
			label += fmt.Sprintf(" · %d dir", p.DirSourceCount)
			if p.DirSourceCount > 1 {
				label += "s"
			}
		}
		if p.Name == m.loadedPlaylist && m.loadedPlaylist != "" {
			label = playlistActiveStyle.Render("● " + label)
		}
		if i == m.plManager.cursor && m.plManager.confirmDel {
			label = "Delete \"" + fieldText(p.Name) + "\"? [y/n]"
		}
		lines = append(lines, m.cursorLine(label, i == m.plManager.cursor))
	}

	if len(lines) < budget {
		if visibleN > 0 && startView < visibleN {
			lines = append(lines, "")
		}
		if len(lines) < budget {
			newLabel := "+ New Playlist..."
			if m.plManager.filter != "" {
				newLabel = "+ New Playlist \"" + fieldText(m.plManager.filter) + "\"..."
			}
			lines = append(lines, m.cursorLine(newLabel, visibleN == m.plManager.cursor))
		}
	}
	return bodyLines(lines, budget)
}

func (m Model) renderPlMgrTracksBody() string {
	budget := m.effectivePlaylistVisible()

	if len(m.plManager.tracks) == 0 && m.plManager.reloading {
		return bodyMessage("Loading "+fieldText(m.plManager.selPlaylist)+"...", budget)
	}
	if len(m.plManager.tracks) == 0 {
		hint := "Press o to add files, or D to add directory sources."
		switch m.plManager.selPlaylist {
		case favorites.PlaylistName:
			hint = "Press f on a track in the playlist to add it here."
		case history.PlaylistName:
			hint = "Tracks show here after you play them."
		}
		lines := []string{dimStyle.Render("  This playlist is empty.")}
		return bodyLines(append(lines, dimWrapped(hint, m.helpWidth())...), budget)
	}

	visibleN := len(m.plManager.tracks)
	if m.plManager.filter != "" {
		visibleN = len(m.plManager.filtered)
		if visibleN == 0 {
			return bodyMessage(bidi.Sprintf("No tracks match %q", m.plManager.filter), budget)
		}
	}

	scroll := m.plManager.scroll

	if m.plManager.filter != "" {
		lines := make([]string, 0, budget)
		for i := scroll; i < visibleN && len(lines) < budget; i++ {
			realIdx := m.plMgrTrackRealIndex(i)
			lines = append(lines, m.plMgrTrackLine(realIdx, i == m.plManager.cursor))
		}
		return bodyLines(lines, budget)
	}

	lines := make([]string, 0, budget)
	for row := range m.playlistRows(m.plManager.tracks, scroll, m.plManager.showAlbumHeaders) {
		if len(lines) >= budget {
			break
		}
		if row.Index < 0 {
			lines = append(lines, m.albumSeparator(row.Album, row.Year))
			continue
		}
		lines = append(lines, m.plMgrTrackLine(row.Index, row.Index == m.plManager.cursor))
	}
	return bodyLines(lines, budget)
}

// renderPlMgrDirsBody renders the [[dir]] directory sources for the open
// playlist. Each row shows the source path and its scan mode (recursive or
// flat). An empty list shows how to add a source.
func (m Model) renderPlMgrDirsBody() string {
	budget := m.effectivePlaylistVisible()

	if len(m.plManager.dirs) == 0 {
		return bodyLines([]string{
			dimStyle.Render("  No directory sources."),
			dimStyle.Render("  Press `a` to pick a directory to scan."),
		}, budget)
	}

	scroll := m.plManager.scroll
	lines := make([]string, 0, budget)
	for i := scroll; i < len(m.plManager.dirs) && len(lines) < budget; i++ {
		src := m.plManager.dirs[i]
		mode := "recursive"
		if !src.Recursive {
			mode = "flat"
		}
		if m.plManager.confirmDel && i == m.plManager.cursor {
			lines = append(lines, m.cursorLine("Remove "+fieldText(src.Path)+"? [y/n]", true))
			continue
		}
		lines = append(lines, m.cursorLine(fieldText(src.Path)+" · "+mode, i == m.plManager.cursor))
	}
	return bodyLines(lines, budget)
}

func (m *Model) plMgrTrackLine(realIdx int, selected bool) string {
	t := m.plManager.tracks[realIdx]
	mark := " "
	if m.plManager.marked[realIdx] {
		mark = activeToggle.Render("✓")
	}
	missing := " "
	if realIdx < len(m.plManager.missingLocal) && m.plManager.missingLocal[realIdx] {
		missing = errorStyle.Render("!")
	} else if t.DirSourced {
		missing = dimStyle.Render("D")
	}
	return m.trackLine(t, trackRow{
		markers: mark + missing, number: realIdx + 1, digits: len(fmt.Sprint(len(m.plManager.tracks))),
		selected: selected, albumHeader: m.plManager.showAlbumHeaders && m.plManager.filter == "", query: m.plManager.filter,
	})
}

// renderSearchList renders the playlist-search results for the playlist region
// while search is active. The query prompt and help line are supplied by the
// main layout (renderPlaylistHeader / renderHelp), mirroring renderVisPickerList.
func (m Model) renderSearchList() string {
	budget := m.effectivePlaylistVisible()
	if budget <= 0 {
		return ""
	}

	if len(m.search.results) == 0 {
		msg := "Type to search…"
		if m.search.query != "" {
			msg = "No matches"
		}
		return strings.Join(fitLines([]string{dimStyle.Render("  " + msg)}, budget), "\n")
	}

	currentIdx := m.playlist.Index()
	isPlaying := m.isPlaying() && !m.playbackDetached
	cols := m.markerColumns()
	scroll := m.search.scroll
	// Pad numbers to the widest one, as the playlist does, so the names line
	// up whatever the results are.
	numWidth := len(fmt.Sprintf("%d", m.playlist.Len()))

	lines := make([]string, 0, budget)
	for j := scroll; j < len(m.search.results) && len(lines) < budget; j++ {
		i := m.search.results[j]
		track, ok := m.playlist.Track(i)
		if !ok {
			continue
		}
		selected, playing := j == m.search.cursor, i == currentIdx && isPlaying
		lines = append(lines, m.trackLine(track, trackRow{
			markers: m.trackMarkers(i, track, cols, playing), number: i + 1, digits: numWidth, selected: selected, playing: playing,
			query: m.search.query, artistColumn: m.hasArtists,
		}))
	}
	return strings.Join(padLines(lines, budget, len(lines)), "\n")
}
