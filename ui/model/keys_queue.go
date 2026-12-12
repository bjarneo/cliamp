package model

import tea "charm.land/bubbletea/v2"

// toggleQueuedTrack serves both the playlist and its filtered results.
func (m *Model) toggleQueuedTrack(index int) tea.Cmd {
	if index < 0 || index >= m.playlist.Len() {
		m.status.Warning("Select a track first.", statusTTLShort)
		return nil
	}
	before := m.playlist.QueueSnapshot()
	if m.playlist.Dequeue(index) {
		m.status.Show("Dequeued. Ctrl+Z to undo.", statusTTLShort)
	} else {
		m.playlist.Queue(index)
		m.status.Showf(statusTTLShort, "Queued at %d. Ctrl+Z to undo.", m.playlist.QueueLen())
	}
	m.recordPlaylistUndo(playlistUndo{snapshot: before})
	m.normalizeQueueOverlay()
	return m.rearmStalePreload()
}

// normalizeQueueOverlay keeps the selected queue row and scroll window valid
// after queue mutations, including mutations made while the overlay is hidden.
func (m *Model) normalizeQueueOverlay() {
	if m.playlist == nil {
		m.queue.cursor = 0
		m.queue.scroll = 0
		return
	}
	count := m.playlist.QueueLen()
	if count < 2 {
		m.queue.confirmClear = false
	}
	if count == 0 {
		m.queue.cursor = 0
		m.queue.scroll = 0
		return
	}
	m.queue.cursor = min(max(0, m.queue.cursor), count-1)
	visible := m.effectivePlaylistVisible()
	if visible <= 0 {
		m.queue.scroll = min(max(0, m.queue.scroll), count-1)
		if m.queue.cursor < m.queue.scroll {
			m.queue.scroll = m.queue.cursor
		}
		return
	}
	clampScroll(&m.queue.cursor, &m.queue.scroll, count, visible)
}

// handleQueueKey processes key presses while the queue manager overlay is open.
func (m *Model) handleQueueKey(msg tea.KeyPressMsg) tea.Cmd {
	qLen := m.playlist.QueueLen()
	if m.queue.confirmClear && msg.String() != "c" {
		m.queue.confirmClear = false
		switch msg.String() {
		case "A", "q":
			m.queue.visible = false
		}
		return nil
	}

	if stepListCursor(msg.String(), &m.queue.cursor, qLen, m.effectivePlaylistVisible()) {
		m.normalizeQueueOverlay()
		return nil
	}
	switch msg.String() {
	case "ctrl+x":
		m.toggleExpandedView()
		m.normalizeQueueOverlay()
	case "shift+up", "shift+down":
		to := m.queue.cursor + 1
		if msg.String() == "shift+up" {
			to = m.queue.cursor - 1
		}
		before := m.playlist.QueueSnapshot()
		if m.playlist.MoveQueue(m.queue.cursor, to) {
			m.recordPlaylistUndo(playlistUndo{snapshot: before})
			m.queue.cursor = to
			m.normalizeQueueOverlay()
			m.status.Show("Queue reordered. Ctrl+Z to undo.", statusTTLShort)
			return m.rearmStalePreload()
		}
	case "d":
		return m.openDevicePicker()
	case "x":
		removed := false
		if qLen > 0 {
			snapshot := m.playlist.QueueSnapshot()
			m.playlist.RemoveQueueAt(m.queue.cursor)
			m.recordPlaylistUndo(playlistUndo{snapshot: snapshot})
			removed = true
			m.status.Show("Dequeued. Ctrl+Z to undo.", statusTTLDefault)
		} else {
			m.status.Warning("The queue is empty.", statusTTLDefault)
		}
		m.queue.confirmClear = false
		m.normalizeQueueOverlay()
		if removed {
			return m.rearmStalePreload()
		}
	case "c":
		if qLen == 0 {
			m.status.Warning("The queue is empty.", statusTTLDefault)
			return nil
		}
		if qLen == 1 || m.queue.confirmClear {
			snapshot := m.playlist.QueueSnapshot()
			m.playlist.ClearQueue()
			m.recordPlaylistUndo(playlistUndo{snapshot: snapshot})
			m.queue.confirmClear = false
			m.normalizeQueueOverlay()
			m.status.Show("Queue cleared. Ctrl+Z to undo.", statusTTLDefault)
			return m.rearmStalePreload()
		}
		m.queue.confirmClear = true
		m.status.Clear()
	case "esc", "A", "q":
		m.queue.confirmClear = false
		m.queue.visible = false
	}
	return nil
}
