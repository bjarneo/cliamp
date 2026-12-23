package model

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// handlePlaylistManagerKey dispatches keys to the active manager screen.
func (m *Model) handlePlaylistManagerKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.plManager.loading != "" {
		if msg.String() == "esc" || msg.String() == "q" {
			m.plManager.loading = ""
		}
		return nil
	}
	// Quick-switch (Shift+letter) jumps to another provider. Only honored when
	// the manager isn't currently capturing text input (filter, new-name) or
	// waiting for a y/n answer, where Y confirms and other keys cancel.
	if m.plManager.screen != plMgrScreenNewName && m.plManager.screen != plMgrScreenRename && !m.plManager.filtering && !m.plManager.confirmDel {
		if msg.String() == "alt+r" && m.localManagerInline() {
			return m.requestSourceResume()
		}
		if cmd, ok := m.quickSwitchProvider(msg.String()); ok {
			return cmd
		}
	}
	switch m.plManager.screen {
	case plMgrScreenList:
		return m.handlePlMgrListKey(msg)
	case plMgrScreenTracks:
		return m.handlePlMgrTracksKey(msg)
	case plMgrScreenDirs:
		return m.handlePlMgrDirsKey(msg)
	case plMgrScreenNewName:
		return m.handlePlMgrNewNameKey(msg)
	case plMgrScreenRename:
		return m.handlePlMgrRenameKey(msg)
	}
	return nil
}

// plMgrVirtualPlaylistName reports the provider-synthesized playlist name
// (Favorites, Recently Played) when name refers to one; regular playlists
// return "". Virtual playlists cannot be renamed, deleted, or given
// directory sources.
func plMgrVirtualPlaylistName(name string) string {
	switch name {
	case favorites.PlaylistName, history.PlaylistName:
		return name
	}
	return ""
}

func (m *Model) plMgrEditableTracks() bool {
	return m.plManager.visible && m.plManager.screen == plMgrScreenTracks && plMgrVirtualPlaylistName(m.plManager.selPlaylist) == ""
}

// handlePlMgrListKey handles keys on screen 0 (playlist list).
func (m *Model) handlePlMgrListKey(msg tea.KeyPressMsg) tea.Cmd {
	// Filter input mode swallows most keys.
	if m.plManager.filtering {
		return m.handlePlMgrFilterKey(msg)
	}

	// If waiting for delete confirmation, only accept y/n.
	if m.plManager.confirmDel {
		switch msg.String() {
		case "y", "Y":
			var refresh tea.Cmd
			realIdx := m.plMgrPlaylistRealIndex(m.plManager.cursor)
			if realIdx >= 0 && plMgrVirtualPlaylistName(m.plManager.playlists[realIdx].Name) != "" {
				m.plManager.confirmDel = false
				return nil
			}
			if realIdx >= 0 {
				name := m.plManager.playlists[realIdx].Name
				undo := plManagerUndo{kind: plUndoPlaylist, name: name}
				var err error
				if editor, ok := m.localProvider.(playlistRowEditor); ok {
					undo.restore, err = editor.DeletePlaylistWithUndo(name)
				} else if d, ok := provider.As[provider.PlaylistDeleter](m.localProvider); ok {
					if docs, ok := provider.As[provider.PlaylistDocumenter](m.localProvider); ok {
						undo.doc, _ = docs.PlaylistDocument(name)
					}
					if undo.doc == nil {
						undo.tracks, err = m.localProvider.Tracks(name)
					}
					if err == nil {
						err = d.DeletePlaylist(name)
					}
				} else {
					err = fmt.Errorf("playlist deletion is unavailable")
				}
				if err != nil {
					m.status.Errorf(statusTTLDefault, "Delete failed: %s", err)
				} else {
					m.plManager.undo = &undo
					m.detachSavedPlaylist(name)
					m.status.Showf(statusTTLDefault, undoKeyHint+" Deleted %q", name)
				}
				m.plMgrRefreshList()
				// The provider pane lists playlists too; re-pull so the
				// deleted row disappears there without a pill switch.
				refresh = m.refreshPaneAfterLocalWrite()
			}
			m.plManager.confirmDel = false
			return refresh
		default:
			m.plManager.confirmDel = false
			m.status.Show("Delete cancelled.", statusTTLShort)
		}
		return nil
	}

	count := m.plMgrListViewCount()
	if stepListCursor(msg.String(), &m.plManager.cursor, count, m.effectivePlaylistVisible()) {
		m.plMgrListMaybeAdjustScroll(m.effectivePlaylistVisible())
		return nil
	}
	switch msg.String() {
	case "/":
		m.plMgrBeginFilter()
	case "ctrl+x":
		m.toggleExpandedView()
		m.plMgrListMaybeAdjustScroll(m.effectivePlaylistVisible())
	case "enter", "l", "right":
		realIdx := m.plMgrPlaylistRealIndex(m.plManager.cursor)
		if realIdx >= 0 {
			return m.requestLocalTracks(m.plManager.playlists[realIdx].Name, false)
		} else {
			// "+ New Playlist..." selected. Pre-fill the input with the
			// active filter so a no-match search doubles as "create this".
			m.plManager.screen = plMgrScreenNewName
			m.plManager.newName = m.plManager.filter
			m.plManager.inputErr = ""
		}
	case "a":
		// New playlist: open the name input. After naming, the file browser
		// opens targeted at it so folders can be added as [[dir]] sources.
		m.plManager.screen = plMgrScreenNewName
		m.plManager.newName = ""
		m.plManager.inputErr = ""
	case "A":
		return m.plMgrAppendPlaylist()
	case "D":
		// Choose directories for the highlighted playlist: the file browser
		// opens targeted at it, where D/Enter adds folders as [[dir]] sources.
		realIdx := m.plMgrPlaylistRealIndex(m.plManager.cursor)
		if realIdx < 0 {
			return nil
		}
		name := m.plManager.playlists[realIdx].Name
		if plMgrVirtualPlaylistName(name) != "" {
			m.status.Showf(statusTTLDefault, "%q is a virtual playlist with no directory sources", name)
			return nil
		}
		return m.openFileBrowserForPlaylist(name)
	case "w":
		tracks := m.playlist.Tracks()
		if len(tracks) == 0 {
			m.status.Warning("The playlist is empty.", statusTTLShort)
			return nil
		}
		m.openPlaylistPicker(tracks, "Save "+countOf(len(tracks), "loaded track"))
	case "r":
		realIdx := m.plMgrPlaylistRealIndex(m.plManager.cursor)
		if realIdx < 0 {
			return nil
		}
		name := m.plManager.playlists[realIdx].Name
		if plMgrVirtualPlaylistName(name) != "" {
			m.status.Warningf(statusTTLDefault, "%s cannot be renamed", name)
			return nil
		}
		m.plManager.renameOldName = name
		m.plManager.renameName = name
		m.plManager.inputErr = ""
		m.plManager.screen = plMgrScreenRename
	case "d":
		return m.openDevicePicker()
	case "x":
		idx := m.plMgrPlaylistRealIndex(m.plManager.cursor)
		if idx < 0 {
			break
		}
		if name := m.plManager.playlists[idx].Name; plMgrVirtualPlaylistName(name) != "" {
			m.status.Warningf(statusTTLDefault, "%s cannot be deleted", name)
			return nil
		}
		m.plManager.confirmDel = true
	case "u":
		return m.plMgrUndoLast()
	case "esc", "p", "q":
		if m.plManager.filter != "" {
			m.plMgrCancelFilter()
			return nil
		}
		if m.localManagerInline() {
			m.closePlManagerListInline()
			return nil
		}
		m.plManager.visible = false
	}
	return nil
}

func (m *Model) plMgrBeginFilter() {
	if m.plManager.filter == "" {
		m.plManager.savedCursor, m.plManager.savedScroll = m.plManager.cursor, m.plManager.scroll
		m.plManager.cursor, m.plManager.scroll = 0, 0
	}
	m.plManager.filtering = true
}

func (m *Model) plMgrCancelFilter() {
	cursor, scroll := m.plManager.savedCursor, m.plManager.savedScroll
	m.plMgrResetFilter()
	m.plManager.cursor, m.plManager.scroll = cursor, scroll
	if m.plManager.screen == plMgrScreenTracks {
		m.plMgrTracksMaybeAdjustScroll(m.effectivePlaylistVisible())
	} else {
		m.plMgrListMaybeAdjustScroll(m.effectivePlaylistVisible())
	}
}

// handlePlMgrFilterKey handles keys while typing into the `/` filter on either
// the list or tracks screen.
func (m *Model) handlePlMgrFilterKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.plMgrCancelFilter()
		return nil
	case "enter":
		// Commit filter; leave query in place but stop intercepting keys.
		m.plManager.filtering = false
		if m.plManager.filter == "" {
			m.plManager.cursor = m.plManager.savedCursor
			m.plManager.scroll = m.plManager.savedScroll
		}
		return nil
	case "down":
		// Drop into result navigation immediately.
		m.plManager.filtering = false
		count := m.plMgrListViewCount()
		if m.plManager.screen == plMgrScreenTracks {
			count = m.plMgrTracksViewCount()
		}
		if count > 0 {
			m.plManager.cursor = 0
			if m.plManager.screen == plMgrScreenList {
				m.plMgrListMaybeAdjustScroll(m.effectivePlaylistVisible())
			} else {
				m.plMgrTracksMaybeAdjustScroll(m.effectivePlaylistVisible())
			}
		}
		return nil
	case "backspace":
		if m.plManager.filter != "" {
			m.editText("playlist-manager-filter", &m.plManager.filter, msg)
			m.plManager.cursor = 0
			m.plMgrRecomputeFilter()
		} else {
			m.plManager.filtering = false
			m.plManager.cursor = m.plManager.savedCursor
			m.plManager.scroll = m.plManager.savedScroll
		}
		return nil
	}

	if msg.Code == tea.KeySpace && msg.Text == "" {
		m.insertText("playlist-manager-filter", &m.plManager.filter, " ")
		m.plManager.cursor = 0
		m.plMgrRecomputeFilter()
		return nil
	}
	if m.editText("playlist-manager-filter", &m.plManager.filter, msg) {
		m.plManager.cursor = 0
		m.plMgrRecomputeFilter()
	}
	return nil
}

// handlePlMgrTracksKey handles keys on screen 1 (track list inside a playlist).
func (m *Model) handlePlMgrTracksKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.plManager.filtering {
		return m.handlePlMgrFilterKey(msg)
	}

	count := m.plMgrTracksViewCount()
	if stepListCursor(msg.String(), &m.plManager.cursor, count, m.effectivePlaylistVisible()) {
		m.plMgrTracksMaybeAdjustScroll(m.effectivePlaylistVisible())
		return nil
	}
	switch msg.String() {
	case "ctrl+h":
		m.plManager.showAlbumHeaders = !m.plManager.showAlbumHeaders
		m.plMgrTracksMaybeAdjustScroll(m.effectivePlaylistVisible())
		return nil
	case "/":
		m.plMgrBeginFilter()
	case "[", "shift+up":
		m.plMgrMoveTrack(-1)
	case "]", "shift+down":
		m.plMgrMoveTrack(1)
	case "ctrl+x":
		m.toggleExpandedView()
		m.plMgrTracksMaybeAdjustScroll(m.effectivePlaylistVisible())
	case "enter", "right", "l":
		// Play the highlighted track; the rest of the playlist follows.
		if startIdx := m.plMgrTrackRealIndex(m.plManager.cursor); startIdx >= 0 {
			return m.plMgrLoadAndPlay(startIdx)
		}
	case "p":
		// Play all from the top, regardless of cursor.
		if len(m.plManager.tracks) > 0 {
			return m.plMgrLoadAndPlay(0)
		}
	case "space":
		realIdx := m.plMgrTrackRealIndex(m.plManager.cursor)
		wasMarked := m.plManager.marked[realIdx]
		m.plMgrToggleMark(realIdx)
		// Advance only when checking: the walk-down rhythm keeps going while
		// marking, and unchecking stays on the row under review.
		if !wasMarked && m.plManager.cursor < count-1 {
			m.plManager.cursor++
			m.plMgrTracksMaybeAdjustScroll(m.effectivePlaylistVisible())
		}
	case "a":
		m.plMgrToggleMarkAll()
	case "A":
		return m.plMgrAppendSelectedTracks()
	case "s":
		m.plMgrSortTracks()
	case "w":
		tracks := m.plMgrSelectedTracks()
		if len(tracks) > 0 {
			title := "Track: " + tracks[0].DisplayName()
			if len(tracks) > 1 {
				title = fmt.Sprintf("%d tracks selected", len(tracks))
			}
			m.openPlaylistPicker(tracks, title)
		}
	case "o":
		if name := plMgrVirtualPlaylistName(m.plManager.selPlaylist); name != "" {
			m.status.Showf(statusTTLDefault, "%q is a virtual playlist", name)
			return nil
		}
		return m.openFileBrowserForPlaylist(m.plManager.selPlaylist)
	case "D":
		m.plMgrOpenDirs()
	case "f":
		if m.favStore != nil {
			realIdx := m.plMgrTrackRealIndex(m.plManager.cursor)
			if realIdx >= 0 && realIdx < len(m.plManager.tracks) {
				track := m.plManager.tracks[realIdx]
				restore := m.favStore.RestoreFunc(track.Path)
				// f removes each row of the Favorites screen, also when another
				// cliamp process added or removed the favorite.
				_, shown := m.favSet[track.Path]
				inFavorites := m.plManager.selPlaylist == favorites.PlaylistName
				cmd, err := m.setTrackFavorite(track, !shown && !inFavorites)
				if err != nil {
					m.status.Errorf(statusTTLDefault, "Favorite failed: %s", err)
					return nil
				}
				// Inside the Favorites screen an unfavorite drops the row at
				// once, so the next f gets the next track. The rows then
				// mirror the store.
				if inFavorites {
					if !m.favStore.IsFavorited(track.Path) {
						m.plMgrDropRows([]int{realIdx})
						if restore != nil {
							m.plManager.undo = &plManagerUndo{
								restore:  func(string) error { return restore() },
								kind:     plUndoFavorite,
								name:     favorites.PlaylistName,
								tracks:   []playlist.Track{track},
								sortMode: m.plManager.sortMode,
								previous: m.plManager.undo,
							}
							m.status.Showf(statusTTLMedium, undoKeyHint+" Unfavorited: %s", track.DisplayName())
						}
					}
					m.plManager.reload = true
				}
				if m.plManager.visible {
					m.plMgrRefreshList()
				}
				return cmd
			}
		}
	case "d":
		return m.openDevicePicker()
	case "x":
		m.plMgrRemoveSelectedTracks()
	case "u":
		return m.plMgrUndoLast()
	case "esc", "backspace", "h", "left", "q":
		if m.plManager.filter != "" {
			m.plMgrCancelFilter()
			return nil
		}
		// Go back to playlist list.
		m.plMgrRefreshList()
		m.plManager.screen = plMgrScreenList
		m.plMgrResetFilter()
		// Try to position cursor on the playlist we just left.
		m.plMgrCursorTo(m.plManager.selPlaylist)
		m.plManager.confirmDel = false
	}
	return nil
}

// plMgrLoadAndPlay replaces the live playlist with the manager's tracks and
// starts playback at startIdx.
func (m *Model) plMgrLoadAndPlay(startIdx int) tea.Cmd {
	if startIdx < 0 || startIdx >= len(m.plManager.tracks) {
		startIdx = 0
	}
	undo := m.replaceUndo()
	m.stopPlayback()
	m.player.ClearPreload()
	m.retireTracksPaging()
	m.replacePlaylistAt(m.plManager.tracks, startIdx)
	m.setHeaderStateFromTracks(m.plManager.tracks)
	// The manager lists the playlists of the local provider.
	localName := ""
	if m.localProvider != nil {
		localName = m.localProvider.Name()
	}
	m.setLoadedLocalPlaylist(localName, m.plManager.selPlaylist)
	m.offerReplaceUndo(undo)
	m.plCursor = startIdx
	m.adjustScroll()
	m.plManager.visible = false
	m.plMgrResetFilter()
	m.focus = focusPlaylist
	return m.playCurrentTrack()
}

// handlePlMgrDirsKey handles keys on the directory-sources screen. The screen
// lists [[dir]] sources and supports add (via the file browser), remove
// (y/n confirm), and toggle-recursive. Navigation mirrors the other screens.
func (m *Model) handlePlMgrDirsKey(msg tea.KeyPressMsg) tea.Cmd {
	count := len(m.plManager.dirs)

	// Remove-confirmation flow takes priority once armed.
	if m.plManager.confirmDel {
		switch msg.String() {
		case "y", "Y":
			i := m.plManager.cursor
			if i >= 0 && i < count {
				src := m.plManager.dirs[i]
				if dm, ok := provider.As[provider.PlaylistDirSourceManager](m.localProvider); ok {
					restore, err := dm.RemoveDirSource(m.plManager.selPlaylist, src.Path)
					if err != nil {
						m.status.Errorf(statusTTLDefault, "Remove failed: %s", err)
					} else {
						undoHint := ""
						if restore != nil {
							m.plManager.undo = &plManagerUndo{kind: plUndoTracks, name: m.plManager.selPlaylist, restore: restore}
							undoHint = undoKeyHint + " "
						}
						m.detachSavedPlaylist(m.plManager.selPlaylist)
						m.plMgrReloadDirs()
						m.plMgrRefreshList()
						m.status.Showf(statusTTLDefault, "%sRemoved %q from %q", undoHint, src.Path, m.plManager.selPlaylist)
					}
				}
			}
			m.plManager.confirmDel = false
			return nil
		default:
			m.plManager.confirmDel = false
			m.status.Show("Removal cancelled.", statusTTLShort)
			return nil
		}
	}

	if stepListCursor(msg.String(), &m.plManager.cursor, count, m.effectivePlaylistVisible()) {
		m.plMgrDirsMaybeAdjustScroll(m.effectivePlaylistVisible())
		return nil
	}
	switch msg.String() {
	case "a":
		// Open the file browser to pick a directory; the browser's D action
		// adds the picked directory as a [[dir]] source to this playlist.
		return m.openFileBrowserForPlaylist(m.plManager.selPlaylist)
	case "d":
		return m.openDevicePicker()
	case "x":
		if count == 0 {
			return nil
		}
		m.plManager.confirmDel = true
	case "r":
		if count == 0 {
			return nil
		}
		src := m.plManager.dirs[m.plManager.cursor]
		if dm, ok := provider.As[provider.PlaylistDirSourceManager](m.localProvider); ok {
			next := !src.Recursive
			if err := dm.SetDirRecursive(m.plManager.selPlaylist, src.Path, next); err != nil {
				m.status.Errorf(statusTTLDefault, "Toggle recursive: %s", err)
			} else {
				m.detachSavedPlaylist(m.plManager.selPlaylist)
				mode := "recursive"
				if !next {
					mode = "flat"
				}
				m.plMgrReloadDirs()
				m.plMgrRefreshList()
				m.status.Showf(statusTTLDefault, "Set %q %s", src.Path, mode)
			}
		}
	case "u":
		return m.plMgrUndoLast()
	case "esc", "backspace", "h", "left", "q":
		// Back to the tracks screen; reload tracks so dir changes are shown.
		return m.requestLocalTracks(m.plManager.selPlaylist, false)
	}
	return nil
}

// handlePlMgrNewNameKey handles keys on screen 2 (new playlist name input).
func (m *Model) handlePlMgrNewNameKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.Code {
	case tea.KeyEscape:
		m.plManager.screen = plMgrScreenList
	case tea.KeyEnter:
		name := strings.TrimSpace(m.plManager.newName)
		if name == "" {
			m.plManager.inputErr = "Playlist name is required."
			return nil
		}
		if !m.createPlaylistFromManager(name) {
			return nil
		}
		m.plMgrRefreshList()
		m.plManager.screen = plMgrScreenList
		// Surface the new playlist in the provider pane right away.
		cmd := m.refreshPaneAfterLocalWrite()
		// Drop straight into the file browser targeted at the new
		// playlist, starting from home: select folders and/or files
		// with Space, descend with Enter, finish with Esc.
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			m.fileBrowser.dir = home
		}
		cmd = tea.Batch(cmd, m.openFileBrowserForPlaylist(name))
		m.status.Showf(statusTTLDefault, "Created %q — Space to select, Esc when done", name)
		return cmd
	default:
		if msg.Code == tea.KeySpace && msg.Text == "" {
			m.insertText("playlist-manager-new-name", &m.plManager.newName, " ")
			m.plManager.inputErr = ""
		} else if m.editText("playlist-manager-new-name", &m.plManager.newName, msg) {
			m.plManager.inputErr = ""
		}
	}
	return nil
}

// handlePlMgrRenameKey handles keys on screen 3 (rename playlist input).
func (m *Model) handlePlMgrRenameKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.Code {
	case tea.KeyEscape:
		m.plManager.screen = plMgrScreenList
	case tea.KeyEnter:
		if m.plMgrCommitRename() {
			m.plManager.screen = plMgrScreenList
		}
	default:
		if msg.Code == tea.KeySpace && msg.Text == "" {
			m.insertText("playlist-manager-rename", &m.plManager.renameName, " ")
			m.plManager.inputErr = ""
		} else if m.editText("playlist-manager-rename", &m.plManager.renameName, msg) {
			m.plManager.inputErr = ""
		}
	}
	return nil
}

// plMgrCommitRename applies the pending rename. No-op when the name is
// empty, unchanged, or the local provider doesn't support renaming.
func (m *Model) plMgrCommitRename() bool {
	newName := strings.TrimSpace(m.plManager.renameName)
	oldName := m.plManager.renameOldName
	if newName == "" {
		m.plManager.inputErr = "Playlist name is required."
		return false
	}
	if newName == oldName {
		return true
	}
	r, ok := provider.As[provider.PlaylistRenamer](m.localProvider)
	if !ok {
		m.plManager.inputErr = "Playlist renaming is not supported."
		return false
	}
	if err := r.RenamePlaylist(oldName, newName); err != nil {
		m.plManager.inputErr = "Rename failed: " + err.Error()
		return false
	}
	m.status.Showf(statusTTLDefault, "Renamed %q to %q", oldName, newName)
	m.followPlaylistRename(oldName, newName)
	return true
}

// followPlaylistRename lets the queue, the undo records and an open playlist
// manager follow a rename of the local playlist oldName.
func (m *Model) followPlaylistRename(oldName, newName string) {
	m.renameLoadedPlaylist(oldName, newName)
	pm := &m.plManager
	for undo := pm.undo; undo != nil; undo = undo.previous {
		if undo.name == oldName {
			undo.name = newName
		}
	}
	if !pm.visible {
		return
	}
	if pm.selPlaylist == oldName {
		pm.selPlaylist = newName
	}
	for i := range pm.playlists {
		if pm.playlists[i].Name == oldName {
			pm.playlists[i].Name = newName
		}
	}
	m.plMgrRefreshList()
}

func (m *Model) localSaver() provider.PlaylistSaver {
	s, _ := provider.As[provider.PlaylistSaver](m.localProvider)
	return s
}

func cloneTracks(tracks []playlist.Track) []playlist.Track {
	cloned := append([]playlist.Track(nil), tracks...)
	for i := range cloned {
		cloned[i].ProviderMeta = maps.Clone(cloned[i].ProviderMeta)
	}
	return cloned
}

func (m *Model) plMgrTrackUndo() plManagerUndo {
	m.plMgrEnsureMissingLocal()
	return plManagerUndo{
		kind:         plUndoTracks,
		name:         m.plManager.selPlaylist,
		tracks:       cloneTracks(m.plManager.tracks),
		missingLocal: append([]bool(nil), m.plManager.missingLocal...),
		sortMode:     m.plManager.sortMode,
	}
}

// plMgrUndoLast restores the last deleted playlist or removed tracks and
// returns a provider-pane refresh command when a playlist came back, so the
// pane lists it without a pill switch.
func (m *Model) plMgrUndoLast() tea.Cmd {
	if m.plManager.undo == nil || m.plManager.undo.kind == plUndoNone || m.plManager.undo.name == "" {
		m.status.Warning("Nothing to undo", statusTTLShort)
		return nil
	}
	undo := *m.plManager.undo
	if undo.restore != nil {
		if err := undo.restore(undo.name); err != nil {
			m.status.Errorf(statusTTLDefault, "Undo failed: %s", err)
			return nil
		}
		m.plMgrFinishUndo(undo)
		return m.undoRefreshCmd(undo)
	}
	saver := m.localSaver()
	if saver == nil {
		m.status.Warning("Undo unavailable", statusTTLDefault)
		return nil
	}
	if len(undo.doc) > 0 {
		if r, ok := provider.As[provider.PlaylistDocumenter](saver); ok {
			if err := r.RestorePlaylistDocument(undo.name, undo.doc); err != nil {
				m.status.Errorf(statusTTLDefault, "Undo failed: %s", err)
				return nil
			}
			m.plMgrFinishUndo(undo)
			return m.undoRefreshCmd(undo)
		}
	}
	if err := saver.SavePlaylist(undo.name, cloneTracks(undo.tracks)); err != nil {
		m.status.Errorf(statusTTLDefault, "Undo failed: %s", err)
		return nil
	}
	m.plMgrFinishUndo(undo)
	return m.undoRefreshCmd(undo)
}

// undoRefreshCmd schedules a provider-pane refresh after a deleted playlist
// comes back, so the pane lists it without a pill switch. A favorite that comes
// back also gets its marker, and its service gets it too. Tracks that load now
// come from before the undo, so they load again.
func (m *Model) undoRefreshCmd(undo plManagerUndo) tea.Cmd {
	switch undo.kind {
	case plUndoPlaylist:
		return m.refreshPaneAfterLocalWrite()
	case plUndoFavorite:
		track := undo.tracks[0]
		m.refreshFavSet()
		m.status.Showf(statusTTLDefault, "Restored: %s", track.DisplayName())
		return tea.Batch(m.syncTrackFavoriteCmd(track, true), m.refreshPaneAfterLocalWrite())
	}
	if m.plManager.loading == undo.name {
		return m.requestLocalTracks(undo.name, m.plManager.loadAppend)
	}
	return nil
}

// plMgrFinishUndo clears the undo slot and refreshes the manager list plus the
// open screen of the playlist after a successful restore.
func (m *Model) plMgrFinishUndo(undo plManagerUndo) {
	m.detachSavedPlaylist(undo.name)
	m.plManager.undo = undo.previous
	m.plMgrRefreshList()
	if undo.kind == plUndoPlaylist && m.plManager.screen == plMgrScreenList {
		m.plMgrCursorTo(undo.name)
	}
	if m.plManager.screen == plMgrScreenTracks && m.plManager.selPlaylist == undo.name {
		if undo.restore != nil {
			m.plManager.reload, m.plManager.undone = true, true
		} else {
			m.plMgrRestoreTracks(undo.tracks, undo.missingLocal)
		}
		m.plManager.sortMode = undo.sortMode
		m.plManager.marked = make(map[int]bool)
		m.plMgrRecomputeFilter()
		m.plMgrTracksMaybeAdjustScroll(m.effectivePlaylistVisible())
	}
	if m.plManager.screen == plMgrScreenDirs && m.plManager.selPlaylist == undo.name {
		m.plMgrReloadDirs()
	}
	m.status.Showf(statusTTLDefault, "Restored %q", undo.name)
}

func (m *Model) plMgrSelectedTrackIndices() []int {
	if len(m.plManager.marked) > 0 {
		indices := make([]int, 0, len(m.plManager.marked))
		for idx := range m.plManager.marked {
			if idx >= 0 && idx < len(m.plManager.tracks) {
				indices = append(indices, idx)
			}
		}
		sort.Ints(indices)
		return indices
	}
	realIdx := m.plMgrTrackRealIndex(m.plManager.cursor)
	if realIdx < 0 {
		return nil
	}
	return []int{realIdx}
}

func (m *Model) plMgrSelectedTracks() []playlist.Track {
	indices := m.plMgrSelectedTrackIndices()
	tracks := make([]playlist.Track, 0, len(indices))
	for _, idx := range indices {
		tracks = append(tracks, m.plManager.tracks[idx])
	}
	return tracks
}

func (m *Model) plMgrToggleMark(realIdx int) {
	if realIdx < 0 || realIdx >= len(m.plManager.tracks) {
		return
	}
	if m.plManager.marked == nil {
		m.plManager.marked = make(map[int]bool)
	}
	if m.plManager.marked[realIdx] {
		delete(m.plManager.marked, realIdx)
		return
	}
	m.plManager.marked[realIdx] = true
}

func (m *Model) plMgrToggleMarkAll() {
	count := m.plMgrTracksViewCount()
	if count == 0 {
		return
	}
	if m.plManager.marked == nil {
		m.plManager.marked = make(map[int]bool)
	}
	allMarked := true
	for i := 0; i < count; i++ {
		realIdx := m.plMgrTrackRealIndex(i)
		if realIdx >= 0 && !m.plManager.marked[realIdx] {
			allMarked = false
			break
		}
	}
	for i := 0; i < count; i++ {
		realIdx := m.plMgrTrackRealIndex(i)
		if realIdx < 0 {
			continue
		}
		if allMarked {
			delete(m.plManager.marked, realIdx)
		} else {
			m.plManager.marked[realIdx] = true
		}
	}
}

// A separate edit of a saved playlist leaves playback on a temporary copy.
func (m *Model) detachSavedPlaylist(name string) {
	if name != "" && m.writableLoadedPlaylist() == name {
		m.clearLoadedPlaylist()
	}
}

func (m *Model) plMgrUpdateRows(undo plManagerUndo, status string, edit func([]playlist.Track) ([]int, error)) bool {
	var err error
	if editor, ok := m.localProvider.(playlistRowEditor); ok {
		undo.restore, err = editor.EditPlaylistRows(undo.name, edit)
	} else if updater, ok := m.localProvider.(playlistUpdater); ok {
		err = updater.UpdatePlaylist(undo.name, func(saved []playlist.Track) ([]playlist.Track, error) {
			rows, err := edit(saved)
			if err != nil {
				return nil, err
			}
			return tracksAt(saved, rows), nil
		})
	} else {
		err = fmt.Errorf("playlist edits are unavailable")
	}
	if err != nil {
		m.status.Errorf(statusTTLDefault, "Save failed: %s", err)
		return false
	}
	if undo.restore != nil {
		undo.tracks, undo.missingLocal = nil, nil
	}
	m.plManager.undo = &undo
	if m.plManager.reloading {
		m.plManager.reload = true // The read can hold the rows from before the edit.
	}
	m.detachSavedPlaylist(undo.name)
	m.status.Show(status, statusTTLDefault)
	return true
}

// plMgrSaveOrder writes the row order of the manager to the open playlist.
func (m *Model) plMgrSaveOrder(undo plManagerUndo, rows []pathRow, status string) bool {
	order := m.plManager.tracks
	return m.plMgrUpdateRows(undo, status, func(tracks []playlist.Track) ([]int, error) {
		return savedRowOrder(tracks, order, rows), nil
	})
}

// plMgrRemoveSelectedTracks removes the selected tracks from the open playlist.
func (m *Model) plMgrRemoveSelectedTracks() {
	indices := m.plMgrSelectedTrackIndices()
	if len(indices) == 0 {
		return
	}
	if m.plManager.selPlaylist == favorites.PlaylistName {
		m.status.Warning("Use f to remove tracks from Favorites", statusTTLDefault)
		return
	}
	if m.plManager.selPlaylist == history.PlaylistName {
		m.status.Warning("Recently Played tracks cannot be removed", statusTTLDefault)
		return
	}
	for _, i := range indices {
		if m.plManager.tracks[i].DirSourced {
			m.status.Warningf(statusTTLDefault, "Can't remove %q: it's supplied by the playlist's directory source", m.plManager.tracks[i].DisplayName())
			return
		}
	}
	undo := m.plMgrTrackUndo()
	status := fmt.Sprintf("Removed %s from %q", countOf(len(indices), "track"), undo.name)
	if !m.plMgrUpdateRows(undo, status, removeRows(m.plManager.tracks, indices)) {
		return
	}
	m.plMgrDropRows(indices)
}

// plMgrDropRows takes the rows of removed tracks off the tracks screen. indices
// are real track indices in ascending order.
func (m *Model) plMgrDropRows(indices []int) {
	m.plMgrEnsureMissingLocal()
	marked := make(map[int]bool)
	for i := range m.plManager.marked {
		if above, dropped := slices.BinarySearch(indices, i); !dropped {
			marked[i-above] = true
		}
	}
	above, _ := slices.BinarySearch(indices, m.plManager.savedCursor)
	m.plManager.savedCursor -= above
	for i := len(indices) - 1; i >= 0; i-- {
		idx := indices[i]
		m.plManager.tracks = append(m.plManager.tracks[:idx], m.plManager.tracks[idx+1:]...)
		m.plManager.missingLocal = append(m.plManager.missingLocal[:idx], m.plManager.missingLocal[idx+1:]...)
	}
	m.plManager.marked = marked
	if m.plManager.filter != "" {
		m.plMgrRecomputeFilter()
	}
	m.plMgrClampTrackCursor()
}

func (m *Model) plMgrMoveTrack(delta int) {
	if plMgrVirtualPlaylistName(m.plManager.selPlaylist) != "" {
		m.status.Warning("This playlist has a fixed order", statusTTLDefault)
		return
	}
	if m.plManager.filter != "" {
		m.status.Warning("Clear filter before moving tracks", statusTTLDefault)
		return
	}
	from := m.plManager.cursor
	to := from + delta
	if from < 0 || from >= len(m.plManager.tracks) || to < 0 || to >= len(m.plManager.tracks) {
		return
	}
	if m.plManager.tracks[from].DirSourced || m.plManager.tracks[to].DirSourced {
		m.status.Warning("Directory tracks keep their scan order", statusTTLDefault)
		return
	}
	undo := m.plMgrTrackUndo()
	rows := pathRowsOf(m.plManager.tracks)
	rows[from], rows[to] = rows[to], rows[from]
	m.plManager.tracks[from], m.plManager.tracks[to] = m.plManager.tracks[to], m.plManager.tracks[from]
	if m.plMgrSaveOrder(undo, rows, fmt.Sprintf("Reordered %q", undo.name)) {
		m.plManager.missingLocal[from], m.plManager.missingLocal[to] = m.plManager.missingLocal[to], m.plManager.missingLocal[from]
		m.plManager.sortMode = 0
		m.plManager.cursor = to
		m.plManager.marked = make(map[int]bool)
		m.plMgrTracksMaybeAdjustScroll(m.effectivePlaylistVisible())
	} else {
		m.plManager.tracks = undo.tracks
	}
}

var plMgrSortModes = []string{"track", "title", "artist", "album", "artist+album", "path"}

func (m *Model) plMgrSortTracks() {
	if len(m.plManager.tracks) < 2 {
		return
	}
	if plMgrVirtualPlaylistName(m.plManager.selPlaylist) != "" {
		m.status.Warning("This playlist has a fixed order", statusTTLDefault)
		return
	}
	var order []int
	for i, t := range m.plManager.tracks {
		if !t.DirSourced {
			order = append(order, i)
		}
	}
	if len(order) < 2 {
		m.status.Warning("Directory tracks keep their scan order", statusTTLDefault)
		return
	}
	previous := m.plManager.undo
	undo := m.plMgrTrackUndo()
	mode := plMgrSortModes[m.plManager.sortMode%len(plMgrSortModes)]
	sort.SliceStable(order, func(i, j int) bool {
		return playlist.CompareTracks(m.plManager.tracks[order[i]], m.plManager.tracks[order[j]], mode) < 0
	})
	original := pathRowsOf(undo.tracks)
	rows := make([]pathRow, len(original))
	j := 0
	for i, track := range undo.tracks {
		idx := i
		if !track.DirSourced {
			idx = order[j]
			j++
		}
		rows[i] = original[idx]
		m.plManager.tracks[i] = undo.tracks[idx]
		m.plManager.missingLocal[i] = undo.missingLocal[idx]
	}
	if m.plMgrSaveOrder(undo, rows, fmt.Sprintf("Sorted %q by %s", undo.name, mode)) {
		m.plMgrJoinSorts(previous)
		m.plManager.sortMode++
		m.plManager.marked = make(map[int]bool)
		m.plManager.cursor = 0
		m.plManager.scroll = 0
		m.plMgrRecomputeFilter()
	} else {
		m.plMgrRestoreTracks(undo.tracks, undo.missingLocal)
	}
}

// plMgrJoinSorts makes the sorts of one playlist in a row a single edit. The
// undo of the sort that just ran then also undoes the sorts in previous, so it
// returns to the order that the user made.
func (m *Model) plMgrJoinSorts(previous *plManagerUndo) {
	undo := m.plManager.undo
	undo.sorted = true
	if previous == nil || !previous.sorted || previous.name != undo.name {
		return
	}
	undo.tracks, undo.missingLocal, undo.sortMode = previous.tracks, previous.missingLocal, previous.sortMode
	if last, first := undo.restore, previous.restore; last != nil && first != nil {
		undo.restore = func(name string) error {
			if err := last(name); err != nil {
				return err
			}
			// After another change to the file between the sorts, the undo
			// ends at the order before the last sort.
			if err := first(name); err != nil {
				applog.Warn("undo an earlier sort of %q: %v", name, err)
			}
			return nil
		}
	}
}

func (m *Model) createPlaylistFromManager(name string) bool {
	c, ok := provider.As[provider.PlaylistCreator](m.localProvider)
	if !ok {
		m.plManager.inputErr = "Playlist creation is not supported."
		return false
	}
	if _, err := c.CreatePlaylist(context.Background(), name); err != nil {
		m.plManager.inputErr = "Create failed: " + err.Error()
		return false
	}
	return true
}
