package model

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/internal/fuzzy"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

func (m *Model) openPlaylistPicker(tracks []playlist.Track, title string) {
	if m.localProvider == nil {
		m.status.Warning("Local playlists are unavailable", statusTTLDefault)
		return
	}
	lists, err := localSummaries(m.localProvider)
	if err != nil {
		m.status.Errorf(statusTTLDefault, "Playlist list failed: %s", err)
		return
	}
	m.plPicker = playlistPickerState{
		visible:   true,
		screen:    plPickerChoose,
		playlists: playlistTargets(m.localProvider, lists),
		tracks:    append([]playlist.Track(nil), tracks...),
		title:     title,
	}
	m.refreshChrome()
	m.applyHeightMode()
	m.plPickerMaybeAdjustScroll(m.plPickerVisible())
}

// playlistTargets returns the lists of prov that can take new tracks. A
// provider whose list holds entries that reject adds reports them through
// provider.PlaylistTargetFilter. The local provider rejects its virtual
// Favorites and Recently Played lists this way.
func playlistTargets(prov playlist.Provider, lists []playlist.PlaylistInfo) []playlist.PlaylistInfo {
	targets, ok := provider.As[provider.PlaylistTargetFilter](prov)
	if !ok {
		return lists
	}
	filtered := make([]playlist.PlaylistInfo, 0, len(lists))
	for _, pl := range lists {
		if targets.CanAddToPlaylist(pl) {
			filtered = append(filtered, pl)
		}
	}
	return filtered
}

func (m *Model) closePlaylistPicker() {
	m.plPicker = playlistPickerState{}
	m.refreshChrome()
	m.applyHeightMode()
}

func (m *Model) plPickerCount() int {
	return m.plPicker.viewCount(len(m.plPicker.playlists)) + 1
}

func (m *Model) plPickerRecomputeFilter() {
	p := &m.plPicker
	query := fuzzy.Fold(p.filter)
	p.recompute(len(p.playlists), func(i int) bool {
		return strings.Contains(fuzzy.Fold(p.playlists[i].Name), query)
	})
}

func (m *Model) plPickerVisible() int {
	if m.plPicker.screen == plPickerChoose {
		reserved := 1
		if m.plPicker.inputErr != "" {
			reserved++
		}
		return max(1, m.effectivePlaylistVisible()-reserved)
	}
	return m.effectivePlaylistVisible()
}

func (m *Model) plPickerMaybeAdjustScroll(visible int) {
	clampScroll(&m.plPicker.cursor, &m.plPicker.scroll, m.plPickerCount(), visible)
}

func (m Model) plPickerHeaderLine() string {
	if m.plPicker.filtering {
		return m.filterHeader("Filter: Playlists", "playlist-picker-filter", m.plPicker.filter, "")
	}
	if m.plPicker.screen == plPickerNewName {
		return m.promptHeader("playlist-picker-name", "New Playlist", m.plPicker.newName)
	}
	return sepHeaderN("Write to Playlist", m.plPicker.cursor+1, m.plPickerCount(), m.layout.panelWidth)
}

func (m Model) renderPlaylistPickerBody() string {
	budget := m.effectivePlaylistVisible()
	if m.plPicker.screen == plPickerNewName {
		msg := "Create an empty playlist."
		if n := len(m.plPicker.tracks); n == 1 {
			msg = "Create and add: " + truncate(terminalText(m.plPicker.tracks[0].DisplayName()), max(1, m.layout.panelWidth-18))
		} else if n > 1 {
			msg = fmt.Sprintf("Create and add %d tracks.", n)
		}
		lines := []string{dimStyle.Render("  " + msg)}
		if m.plPicker.inputErr != "" {
			lines = append(lines, errorStyle.Render("  "+m.plPicker.inputErr))
		}
		return bodyLines(lines, budget)
	}

	if budget <= 0 {
		return ""
	}
	showErr := m.plPicker.inputErr != ""
	bodyBudget := budget
	if showErr {
		bodyBudget = max(0, bodyBudget-1)
	}
	var body string
	if bodyBudget > 0 {
		var head string
		switch n := len(m.plPicker.tracks); {
		case m.plPicker.title != "":
			head = m.plPicker.title
		case n == 0:
			head = "No tracks selected. Choose + New Playlist to create an empty one."
		case n == 1:
			head = "Track: " + terminalText(m.plPicker.tracks[0].DisplayName())
		default:
			head = fmt.Sprintf("%d tracks selected", n)
		}
		head = playlistItemStyle.Render("  " + truncate(terminalText(head), max(1, m.layout.panelWidth-2)))
		count := m.plPickerCount()
		list := m.windowListFunc(count, m.plPicker.cursor, m.plPicker.scroll, max(0, bodyBudget-1), func(i int) string {
			if idx, ok := m.plPicker.rawIndex(i, len(m.plPicker.playlists)); ok {
				return playlistLabel("", m.plPicker.playlists[idx])
			}
			if m.plPicker.filter != "" {
				return "+ New Playlist: " + terminalText(m.plPicker.filter)
			}
			return "+ New Playlist..."
		})
		if list == "" {
			body = head
		} else {
			body = strings.Join([]string{head, list}, "\n")
		}
	}
	if showErr {
		errLine := errorStyle.Render("  " + terminalText(m.plPicker.inputErr))
		if body == "" {
			return errLine
		}
		return strings.Join([]string{body, errLine}, "\n")
	}
	return body
}

func (m *Model) handlePlaylistPickerKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.plPicker.screen == plPickerNewName {
		return m.handlePlaylistPickerNewNameKey(msg)
	}
	if m.plPicker.filtering {
		m.filterKey(&m.plPicker.filterList, "playlist-picker-filter", msg, len(m.plPicker.playlists), m.plPickerRecomputeFilter)
		m.plPickerMaybeAdjustScroll(m.plPickerVisible())
		return nil
	}
	if msg.String() == "esc" && m.plPicker.filter != "" {
		m.plPicker.cancelFilter()
		m.plPickerMaybeAdjustScroll(m.plPickerVisible())
		return nil
	}

	count := m.plPickerCount()
	if stepListCursor(msg.String(), &m.plPicker.cursor, count, m.plPickerVisible()) {
		m.plPickerMaybeAdjustScroll(m.plPickerVisible())
		return nil
	}
	switch msg.String() {
	case "/":
		m.plPicker.beginFilter()
		m.plPickerRecomputeFilter()
	case "esc", "backspace", "q":
		m.closePlaylistPicker()
	case "ctrl+x":
		m.toggleExpandedView()
		m.plPickerMaybeAdjustScroll(m.plPickerVisible())
	case "p", "enter":
		if idx, ok := m.plPicker.rawIndex(m.plPicker.cursor, len(m.plPicker.playlists)); ok {
			write := m.writePickerTracks
			if msg.String() == "p" {
				write = m.prependPickerTracks
			}
			if write(m.plPicker.playlists[idx].Name) {
				m.closePlaylistPicker()
			}
			return nil
		}
		m.plPicker.screen = plPickerNewName
		m.plPicker.newName = m.plPicker.filter
		m.plPicker.inputErr = ""
		m.plPicker.cursor = 0
		m.plPicker.scroll = 0
	}
	return nil
}

func (m *Model) handlePlaylistPickerNewNameKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.Code {
	case tea.KeyEscape:
		m.plPicker.screen = plPickerChoose
		m.plPicker.cursor = m.plPickerCount() - 1
		m.plPickerMaybeAdjustScroll(m.plPickerVisible())
	case tea.KeyEnter:
		name := strings.TrimSpace(m.plPicker.newName)
		if name == "" {
			m.plPicker.inputErr = "Playlist name is required."
			return nil
		}
		if m.createPickerPlaylist(name) {
			m.closePlaylistPicker()
		}
	default:
		if msg.Code == tea.KeySpace && msg.Text == "" {
			m.insertText("playlist-picker-name", &m.plPicker.newName, " ")
			m.plPicker.inputErr = ""
		} else if m.editText("playlist-picker-name", &m.plPicker.newName, msg) {
			m.plPicker.inputErr = ""
		}
	}
	return nil
}

func (m *Model) createPickerPlaylist(name string) bool {
	c, ok := provider.As[provider.PlaylistCreator](m.localProvider)
	if !ok {
		m.plPicker.inputErr = "Playlist creation is not supported."
		return false
	}
	id, err := c.CreatePlaylist(context.Background(), name)
	if err != nil {
		m.plPicker.inputErr = "Create failed: " + err.Error()
		return false
	}
	if len(m.plPicker.tracks) == 0 {
		m.status.Showf(statusTTLDefault, "Created %q", name)
		m.refreshPlaylistManagerAfterWrite(id)
		return true
	}
	return m.writePickerTracks(id)
}

func (m *Model) writePickerTracks(name string) bool {
	added, skipped, err := m.writeTracksToPlaylist(name, m.plPicker.tracks)
	if err != nil {
		m.plPicker.inputErr = "Write failed: " + err.Error()
		return false
	}
	switch {
	case added > 0 && skipped > 0:
		m.status.Warningf(statusTTLBatch, "Added %d to %q, skipped %d duplicates", added, name, skipped)
	case added > 0:
		m.status.Showf(statusTTLDefault, "Added %d to %q", added, name)
	case skipped > 0:
		m.status.Warningf(statusTTLDefault, "Skipped %d duplicates in %q", skipped, name)
	default:
		m.status.Warningf(statusTTLDefault, "Nothing added to %q", name)
	}
	m.refreshPlaylistManagerAfterWrite(name)
	return true
}

// prependPickerTracks writes the picker's tracks to the front of a playlist.
func (m *Model) prependPickerTracks(name string) bool {
	pr, ok := provider.As[provider.PlaylistPrepender](m.localProvider)
	if !ok {
		m.plPicker.inputErr = "Adding to the start is not supported here"
		return false
	}
	added, moved, skipped, err := pr.PrependTracksToPlaylist(context.Background(), name, m.plPicker.tracks)
	if err != nil {
		m.plPicker.inputErr = "Write failed: " + err.Error()
		return false
	}
	if added+moved > 0 {
		m.detachSavedPlaylist(name)
	}
	switch {
	case added+moved == 0 && skipped > 0:
		m.status.Warningf(statusTTLDefault, "Nothing added to the start of %q, skipped %d", name, skipped)
	case added+moved == 0:
		m.status.Warningf(statusTTLDefault, "Nothing added to the start of %q", name)
	case moved > 0 && skipped > 0:
		m.status.Warningf(statusTTLBatch, "Put %d at the start of %q, moved %d up, skipped %d", added, name, moved, skipped)
	case moved > 0:
		m.status.Showf(statusTTLBatch, "Put %d at the start of %q, moved %d up", added, name, moved)
	case skipped > 0:
		m.status.Warningf(statusTTLBatch, "Put %d at the start of %q, skipped %d", added, name, skipped)
	default:
		m.status.Showf(statusTTLDefault, "Put %d at the start of %q", added, name)
	}
	m.refreshPlaylistManagerAfterWrite(name)
	return true
}

func (m *Model) writeTracksToPlaylist(name string, tracks []playlist.Track) (added, skipped int, err error) {
	if len(tracks) == 0 {
		return 0, 0, nil
	}
	added, skipped, err = provider.AddTracks(context.Background(), m.localProvider, name, tracks)
	if added > 0 {
		m.detachSavedPlaylist(name)
	}
	return added, skipped, err
}

func (m *Model) refreshPlaylistManagerAfterWrite(name string) {
	if !m.plManager.visible {
		return
	}
	m.plMgrRefreshList()
	if m.plManager.screen == plMgrScreenTracks && m.plManager.selPlaylist == name {
		// A prepend changes row numbers. Follow the marked tracks instead.
		marked := make(map[pathRow]bool)
		for i, row := range pathRowsOf(m.plManager.tracks) {
			if m.plManager.marked[i] {
				marked[row] = true
			}
		}
		m.plMgrReloadTracks(name)
		for i, row := range pathRowsOf(m.plManager.tracks) {
			if marked[row] {
				m.plManager.marked[i] = true
			}
		}
	}
}
