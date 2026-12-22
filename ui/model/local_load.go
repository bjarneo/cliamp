package model

import (
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
)

type playlistSummaryProvider interface {
	PlaylistSummaries() ([]playlist.PlaylistInfo, error)
}

func localSummaries(p playlist.Provider) ([]playlist.PlaylistInfo, error) {
	if source, ok := p.(playlistSummaryProvider); ok {
		return source.PlaylistSummaries()
	}
	return p.Playlists()
}

type localCountsMsg struct {
	gen   uint64
	lists []playlist.PlaylistInfo
}

// A refresh changes only counts. It must not move a selection or a pending
// delete prompt if another process creates or renames a playlist.
func (m *Model) refreshLocalCounts() tea.Cmd {
	pm := &m.plManager
	if !pm.refreshCounts || !pm.visible || pm.screen != plMgrScreenList {
		return nil
	}
	pm.refreshCounts = false
	if m.localManagerInline() && m.provPane.loading {
		return nil // The provider request already counts the same directories.
	}
	if !slices.ContainsFunc(pm.playlists, func(info playlist.PlaylistInfo) bool { return info.DirSourceCount > 0 }) {
		return nil
	}
	p, gen := m.localProvider, pm.countGen
	return func() tea.Msg {
		lists, _ := p.Playlists()
		return localCountsMsg{gen: gen, lists: lists}
	}
}

func (m *Model) applyLocalCounts(lists []playlist.PlaylistInfo) {
	counts := make(map[string]int)
	for _, info := range lists {
		if info.DirSourceCount > 0 {
			counts[info.ID] = info.TrackCount
		}
	}
	for i, info := range m.plManager.playlists {
		if count, ok := counts[info.ID]; ok && info.DirSourceCount > 0 {
			m.plManager.playlists[i].TrackCount = count
		}
	}
}

type localTracksMsg struct {
	gen        uint64
	name       string
	appendOnly bool
	tracks     []playlist.Track
	missing    []bool
	err        error
}

// Read tags and check local paths in the command, outside the update loop.
func (m *Model) requestLocalTracks(name string, appendOnly bool) tea.Cmd {
	p := m.localProvider
	gen := nextRequest(&m.plManager.loadGen)
	m.plManager.loading = name
	return func() tea.Msg {
		tracks, err := p.Tracks(name)
		msg := localTracksMsg{gen: gen, name: name, appendOnly: appendOnly, tracks: tracks, err: err}
		if err == nil && !appendOnly {
			msg.missing = missingLocalTracks(tracks)
		}
		return msg
	}
}

func (m *Model) finishLocalTracks(msg localTracksMsg) tea.Cmd {
	pm := &m.plManager
	if !pm.visible || msg.gen != pm.loadGen || msg.name != pm.loading {
		return nil
	}
	pm.loading = ""
	if msg.err != nil {
		m.status.Errorf(statusTTLDefault, "Load failed: %s", msg.err)
		return nil
	}
	if msg.appendOnly {
		return m.appendLocalPlaylist(msg.name, msg.tracks)
	}
	m.plMgrShowTracks(msg.name, msg.tracks, msg.missing)
	return nil
}

// localReloadMsg carries the tracks of the playlist that the manager shows.
type localReloadMsg struct {
	gen     uint64
	tracks  []playlist.Track
	missing []bool
	err     error
}

// reloadLocalTracks returns a command that reads the open tracks again after a
// write. The old rows stay and the keys work until the new rows arrive. Only
// one read runs at a time. A write during a read keeps reload set, and the next
// read starts when that one ends.
func (m *Model) reloadLocalTracks() tea.Cmd {
	pm := &m.plManager
	if !pm.visible || pm.screen != plMgrScreenTracks {
		pm.reload = false // Each way back to the tracks reads them.
	}
	if !pm.reload || pm.reloading {
		return nil
	}
	pm.reload, pm.reloading = false, true
	p, name, gen := m.localProvider, pm.selPlaylist, nextRequest(&pm.reloadGen)
	return func() tea.Msg {
		tracks, err := p.Tracks(name)
		return localReloadMsg{gen: gen, tracks: tracks, missing: missingLocalTracks(tracks), err: err}
	}
}

// finishLocalReload puts the new rows in place. The cursor keeps its row
// number, and the marks follow their tracks. An active filter runs again.
func (m *Model) finishLocalReload(msg localReloadMsg) {
	pm := &m.plManager
	if msg.gen != pm.reloadGen {
		return
	}
	pm.reloading = false
	if pm.reload || msg.err != nil || !pm.visible || pm.screen != plMgrScreenTracks {
		return
	}
	marked := make(map[pathRow]bool)
	for i, row := range pathRowsOf(pm.tracks) {
		if pm.marked[i] {
			marked[row] = true
		}
	}
	pm.tracks, pm.missingLocal = msg.tracks, msg.missing
	pm.showAlbumHeaders = m.headersFor(msg.tracks)
	pm.marked = make(map[int]bool)
	for i, row := range pathRowsOf(pm.tracks) {
		if marked[row] {
			pm.marked[i] = true
		}
	}
	if pm.filter != "" {
		m.plMgrRecomputeFilter()
	}
	m.plMgrClampTrackCursor()
}
