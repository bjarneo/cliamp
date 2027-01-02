package model

import (
	"errors"
	"fmt"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
)

// The queue edits in this file follow one rule, whether a key, IPC or a Plugin
// plugin starts them:
//   - A move is refused while shuffle is on, because the rows then list the
//     play order and not the track order.
//   - When the queue mirrors a writable saved playlist, the edit is saved to
//     that playlist in one locked update.
//   - The gapless preload is re-armed when the edit changes the next track.

var (
	errQueueIndex    = errors.New("no track at that index")
	errQueueShuffled = errors.New("turn off shuffle to move tracks")
	errQueueDirTrack = errors.New("a directory source supplies the track")
	errQueuePaging   = errors.New("the playlist is still loading")
)

// appendTracks adds tracks to the end of the queue and returns the index of
// the first one. The queue then mirrors no saved playlist, and the album
// header counters include the new tracks. The caller starts playback or
// re-arms the preload, because that depends on why the tracks came.
func (m *Model) appendTracks(tracks ...playlist.Track) int {
	first := m.playlist.Len()
	m.playlist.Add(tracks...)
	m.listening.newTracks = true
	m.clearLoadedPlaylist()
	m.addToHeaderState(tracks)
	return first
}

// moveTrack moves the track at from to the index to and saves the new order
// to the loaded playlist. The tracks between them move by one. When the save
// fails, the queue keeps its order. The playlist cursor stays on its track.
func (m *Model) moveTrack(from, to int) (tea.Cmd, error) {
	if m.playlist.Shuffled() {
		m.status.Warning(shuffleMoveWarning, statusTTLShort)
		return nil, errQueueShuffled
	}
	tracks := m.playlist.Tracks()
	if from < 0 || from >= len(tracks) || to < 0 || to >= len(tracks) {
		return nil, errQueueIndex
	}
	if from == to {
		return nil, nil
	}
	if m.writableLoadedPlaylist() != "" && slices.ContainsFunc(tracks[min(from, to):max(from, to)+1], func(t playlist.Track) bool { return t.DirSourced }) {
		m.status.Warning("Directory tracks keep their scan order", statusTTLDefault)
		return nil, errQueueDirTrack
	}
	rows := pathRowsOf(tracks)
	row, track := rows[from], tracks[from]
	rows = slices.Insert(slices.Delete(rows, from, from+1), to, row)
	tracks = slices.Insert(slices.Delete(tracks, from, from+1), to, track)
	if err := m.persistLoadedPlaylistOrder(tracks, rows); err != nil {
		return nil, err
	}
	m.playlist.Move(from, to)
	switch {
	case m.plCursor == from:
		m.plCursor = to
	case from < to && m.plCursor > from && m.plCursor <= to:
		m.plCursor--
	case to < from && m.plCursor >= to && m.plCursor < from:
		m.plCursor++
	}
	m.recountHeaderState(tracks)
	m.normalizeQueueOverlay()
	m.adjustScroll()
	return m.rearmStalePreload(), nil
}

// cycleSort steps the view order of the loaded tracks. It only changes the
// queue: saved playlists are sorted with s in the playlist manager.
func (m *Model) cycleSort(step int) {
	if m.writableLoadedPlaylist() != "" {
		m.status.Warning("Sort saved playlists with s in the playlist manager", statusTTLDefault)
		return
	}
	if m.feedLoading || m.tracksPaging || m.ytdlBatch.loading || m.provPane.opening != "" {
		m.status.Warning("Wait for the list to finish loading", statusTTLShort)
		return
	}
	n := len(playlist.SortKeys)
	i := max(0, slices.Index(playlist.SortKeys, m.playlist.SortKey()))
	// The cursor follows its track.
	var selected string
	if tracks := m.playlist.Tracks(); m.plCursor >= 0 && m.plCursor < len(tracks) {
		selected = tracks[m.plCursor].Path
	}
	m.playlist.SortBy(playlist.SortKeys[(i+step+n)%n])
	tracks := m.playlist.Tracks()
	if at := slices.IndexFunc(tracks, func(t playlist.Track) bool { return t.Path == selected }); at >= 0 {
		m.plCursor = at
	}
	m.recountHeaderState(tracks)
	m.normalizeQueueOverlay()
	m.adjustScroll()
}

// reverseTracks flips the queue order and saves it to the loaded playlist.
// When the save fails, the queue keeps its order. The playlist cursor stays
// on its track.
func (m *Model) reverseTracks() (tea.Cmd, error) {
	if m.playlist.Shuffled() {
		m.status.Warning(shuffleReverseWarning, statusTTLShort)
		return nil, errQueueShuffled
	}
	if m.feedLoading || m.tracksPaging || m.ytdlBatch.loading || m.provPane.opening != "" {
		// Provider pages and yt-dlp batches that arrive later append in
		// source order. A provider playlist or a feed still loading
		// replaces the queue, so reversing now would save the previous
		// playlist.
		m.status.Warning(pagingReverseWarning, statusTTLShort)
		return nil, errQueuePaging
	}
	tracks := m.playlist.Tracks()
	n := len(tracks)
	if n < 2 {
		return nil, nil
	}
	// The rows are named before the reverse, so two rows of one path keep
	// the saved rows they were loaded from.
	rows := pathRowsOf(tracks)
	keepDirs := m.writableLoadedPlaylist() != ""
	positions := playlist.ReversePositions(tracks, keepDirs)
	swapped := false
	for i, j := range positions {
		if j > i {
			tracks[i], tracks[j] = tracks[j], tracks[i]
			rows[i], rows[j] = rows[j], rows[i]
			swapped = true
		}
	}
	if !swapped {
		m.status.Warning("Directory tracks keep their scan order", statusTTLDefault)
		return nil, errQueueDirTrack
	}
	if err := m.persistLoadedPlaylistOrder(tracks, rows); err != nil {
		return nil, err
	}
	if keepDirs {
		m.playlist.ReverseExplicit()
	} else {
		m.playlist.Reverse()
		m.status.Show("Reversed playlist order", statusTTLDefault)
	}
	if m.plCursor >= 0 && m.plCursor < n {
		m.plCursor = positions[m.plCursor]
	}
	m.recountHeaderState(tracks)
	m.normalizeQueueOverlay()
	m.adjustScroll()
	return m.rearmStalePreload(), nil
}

// removeTrack removes the track at idx. When the queue mirrors a writable
// saved playlist, the track leaves that file too. With recordUndo, Ctrl+Z
// restores both. Only the x key records an undo. A remote or plugin edit
// that follows makes that undo stale. While the queue mirrors a
// writable saved playlist, a track from its directory source is refused,
// because the file cannot drop it. Removing the track that plays stops
// playback. A track that plays detached from the list keeps playing.
func (m *Model) removeTrack(idx int, recordUndo bool) (tea.Cmd, error) {
	track, ok := m.playlist.Track(idx)
	if !ok {
		return nil, errQueueIndex
	}
	loaded := m.writableLoadedPlaylist()
	if loaded != "" && track.DirSourced {
		m.status.Warningf(statusTTLDefault, "Can't remove %q: it's supplied by the playlist's directory source", track.DisplayName())
		return nil, errQueueDirTrack
	}
	snapshot := m.playlist.Snapshot()
	var restore func(string) error
	if loaded != "" {
		if editor, ok := m.localProvider.(playlistRowEditor); ok {
			var err error
			restore, err = editor.EditPlaylistRows(loaded, removeRows(m.playlist.Tracks(), []int{idx}))
			if err != nil {
				m.status.Errorf(statusTTLDefault, "Remove failed: %s", err)
				return nil, err
			}
			m.refreshPlaylistManagerAfterWrite(loaded)
		}
	}
	current := idx == m.playlist.Index()
	// A detached track plays outside the list, so the selected row of the
	// list is not the playing track.
	wasActive := !m.playbackDetached && current
	if !m.playlist.Remove(idx) {
		return nil, errQueueIndex
	}
	m.normalizeQueueOverlay()
	note := ""
	if recordUndo {
		m.recordPlaylistUndo(playlistUndo{snapshot: snapshot, removed: idx, current: current, restore: restore})
		note = undoKeyHint + " "
	}
	if wasActive {
		if m.startPending() || m.isPlaying() {
			note += "Playback stopped. "
		}
		m.stopPlayback()
		m.player.ClearPreload()
	}
	if idx < m.plCursor {
		m.plCursor--
	}
	if newLen := m.playlist.Len(); newLen == 0 {
		m.plCursor = 0
	} else if m.plCursor >= newLen {
		m.plCursor = newLen - 1
	}
	m.recountHeaderState(m.playlist.Tracks())
	m.adjustScroll()
	if restore != nil {
		m.status.Showf(statusTTLDefault, "%sRemoved from %q: %s", note, loaded, track.DisplayName())
	} else {
		m.status.Showf(statusTTLDefault, "%sRemoved: %s", note, track.DisplayName())
	}
	return m.rearmStalePreload(), nil
}

// replaceUndo captures the queue before a replace that asks no question. A
// saved playlist can load again, so its queue needs no undo.
func (m *Model) replaceUndo() playlistUndo {
	if m.playlist.Len() == 0 || m.loadedPlaylist != "" {
		return playlistUndo{}
	}
	return playlistUndo{snapshot: m.playlist.Snapshot(), replaced: &replacedQueue{
		cursor:   m.plCursor,
		origin:   queueOrigin{list: m.playlistSource, provider: m.listening.queueSource},
		detached: m.playbackDetached,
		loading:  m.tracksPaging || m.ytdlBatch.loading,
	}}
}

// offerReplaceUndo lets Ctrl+Z take back the replace that just ran, and says
// so in the status line. It returns the hint for a caller that says more about
// the new list. Without a captured queue it does nothing.
func (m *Model) offerReplaceUndo(undo playlistUndo) string {
	if undo.replaced == nil {
		return ""
	}
	m.recordPlaylistUndo(undo)
	m.status.Success(undoKeyHint+" Replaced the queue", statusTTLDefault)
	return undoKeyHint + " "
}

// undoReplace brings the queue back that a replace took away. The track that
// plays goes on. Shuffle and repeat keep their present values.
func (m *Model) undoReplace(undo playlistUndo) tea.Cmd {
	old := undo.replaced
	detached, shuffled, repeat := m.playbackDetached, m.playlist.Shuffled(), m.playlist.Repeat()
	m.replacePlayerPlaylist(nil, old.origin)
	m.playlist.Restore(undo.snapshot)
	if m.playlist.Shuffled() != shuffled {
		m.playlist.ToggleShuffle()
	}
	m.playlist.SetRepeat(repeat)
	if track, _ := m.playlist.Current(); track.Feed || playlist.IsFeed(track.Path) {
		// The feed row played its episodes. To select it again would load
		// the feed and replace the queue once more.
		m.playbackDetached = false
	} else if detached && m.playbackDetached {
		// The track from before the replace still plays.
		m.playbackDetached = old.detached
	}
	m.setHeaderStateFromTracks(m.playlist.Tracks())
	m.plCursor = old.cursor
	m.adjustScroll()
	if old.loading {
		m.status.Warning("Restored only the tracks that had loaded", statusTTLDefault)
	} else {
		m.status.Show("Restored previous playlist state", statusTTLDefault)
	}
	return m.rearmStalePreload()
}

type playlistRowEditor interface {
	EditPlaylistRows(string, func([]playlist.Track) ([]int, error)) (func(string) error, error)
	DeletePlaylistWithUndo(string) (func(string) error, error)
}

// removeRows matches each selected occurrence against the current file.
func removeRows(tracks []playlist.Track, indices []int) func([]playlist.Track) ([]int, error) {
	rows := pathRowsOf(tracks)
	drop := make(map[pathRow]bool, len(indices))
	for _, i := range indices {
		drop[rows[i]] = true
	}
	return func(saved []playlist.Track) ([]int, error) {
		kept := make([]int, 0, len(saved))
		for i, row := range pathRowsOf(saved) {
			if !drop[row] {
				kept = append(kept, i)
			}
		}
		if len(saved)-len(kept) != len(drop) {
			return nil, fmt.Errorf("the selection changed. Reload the playlist")
		}
		return kept, nil
	}
}

// pathRow names a row of a track list by its path and by the count of
// earlier rows with that path, so two rows of one path stay apart.
type pathRow struct {
	path string
	nth  int
}

// pathRowsOf returns the pathRow of each track, in order.
func pathRowsOf(tracks []playlist.Track) []pathRow {
	seen := make(map[string]int, len(tracks))
	rows := make([]pathRow, len(tracks))
	for i, t := range tracks {
		rows[i] = pathRow{path: t.Path, nth: seen[t.Path]}
		seen[t.Path]++
	}
	return rows
}

// orderByRowKeys keeps each saved row's fields and any new rows at the end.
func orderByRowKeys(saved, order []playlist.Track, rows []pathRow) []playlist.Track {
	indices := savedRowOrder(saved, order, rows)
	return tracksAt(saved, indices)
}

func tracksAt(saved []playlist.Track, indices []int) []playlist.Track {
	tracks := make([]playlist.Track, len(indices))
	for i, j := range indices {
		tracks[i] = saved[j]
	}
	return tracks
}

func savedRowOrder(saved, order []playlist.Track, rows []pathRow) []int {
	at := make(map[pathRow]int, len(saved))
	for i, row := range pathRowsOf(saved) {
		at[row] = i
	}
	used := make([]bool, len(saved))
	out := make([]int, 0, len(saved))
	for i, row := range rows {
		j, ok := at[row]
		if !ok {
			continue
		}
		used[j] = true
		if saved[j].KnownDurationSecs() == 0 {
			saved[j].DurationSecs = order[i].DurationSecs
		}
		out = append(out, j)
	}
	for j := range saved {
		if !used[j] {
			out = append(out, j)
		}
	}
	return out
}

// persistLoadedPlaylistOrder writes the order of queue to the loaded
// playlist file in one locked update, so a track or a tag that another
// writer added after the load is kept. rows names the saved row of each
// track of queue. It returns the error of a failed save.
func (m *Model) persistLoadedPlaylistOrder(queue []playlist.Track, rows []pathRow) error {
	name := m.writableLoadedPlaylist()
	if name == "" {
		return nil
	}
	updater, ok := m.localProvider.(playlistUpdater)
	if !ok {
		return nil
	}
	hasDirTracks := false
	for _, t := range queue {
		if t.DirSourced {
			hasDirTracks = true
			break
		}
	}
	err := updater.UpdatePlaylist(name, func(tracks []playlist.Track) ([]playlist.Track, error) {
		return orderByRowKeys(tracks, queue, rows), nil
	})
	if err != nil {
		m.status.Errorf(statusTTLDefault, "Save failed: %s", err)
		return err
	}
	m.plMgrDropSortKey(name)
	m.refreshPlaylistManagerAfterWrite(name)
	if hasDirTracks {
		m.status.Warningf(statusTTLDefault, "Reordered %q (directory-sourced tracks keep scan order)", name)
		return nil
	}
	m.status.Showf(statusTTLDefault, "Reordered %q", name)
	return nil
}
