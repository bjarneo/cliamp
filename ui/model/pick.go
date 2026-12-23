package model

import (
	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// providerPickLoadedMsg carries every dialog of the provider and the rows of
// the current filter, so the picker can mark the latter.
type providerPickLoadedMsg struct {
	dialogs  []playlist.PlaylistInfo
	selected []playlist.PlaylistInfo
	gen      uint64
	err      error
}

// providerPickSavedMsg says that the provider saved the checked chats, or why it
// did not.
type providerPickSavedMsg struct {
	prov  playlist.Provider
	rows  []playlist.PlaylistInfo // the rows of the new filter
	chats int                     // 0 means every chat
	gen   uint64
	err   error
}

// startChatPicker swaps the provider pane into selection mode. The pane shows
// every dialog with a checkbox and keeps the current filter marked; enter
// writes the checked ids through provider.ChatFilter.
func (m *Model) startChatPicker() tea.Cmd {
	cf, ok := provider.As[provider.ChatFilter](m.provider)
	if !ok {
		return nil
	}
	m.provPane.pickPrev = m.provPane.lists
	m.provPane.pickCur = m.provPane.cursor
	m.provPane.pickScr = m.provPane.scroll
	m.provPane.setLists(nil)
	m.provPane.cursor, m.provPane.scroll = 0, 0
	m.provPane.picking = true
	m.provPane.pickLoad = true
	m.provPane.loading = true
	m.provPane.picked = map[string]bool{}
	m.status.Show("Pick chats: space marks, enter saves, esc cancels.", statusTTLShort)

	p := m.provider
	ctx := m.ensureRuntime().pickCancel.newContext()
	cf = bound(ctx, cf)
	gen := nextRequest(&m.requests.pick)
	return func() tea.Msg {
		dialogs, err := cf.Dialogs()
		if err != nil {
			return providerPickLoadedMsg{gen: gen, err: err}
		}
		// Without the marks of the current filter, enter would delete it.
		var selected []playlist.PlaylistInfo
		chats, err := cf.Chats()
		if err == nil && len(chats) > 0 {
			selected, err = loadPlaylists(ctx, p)
		}
		return providerPickLoadedMsg{dialogs: dialogs, selected: selected, gen: gen, err: err}
	}
}

// handleChatPickerLoaded fills the pane with the dialogs and marks the current
// filter. A failure puts the pane back and reports the error.
func (m *Model) handleChatPickerLoaded(msg providerPickLoadedMsg) {
	if !m.provPane.picking || (msg.gen != 0 && msg.gen != m.requests.pick) {
		return
	}
	m.provPane.pickLoad = false
	m.provPane.loading = false
	if msg.err != nil {
		m.err = msg.err
		m.cancelChatPicker()
		return
	}
	m.provPane.setLists(msg.dialogs)
	m.provPane.cursor, m.provPane.scroll = 0, 0
	for _, info := range msg.selected {
		m.provPane.picked[info.ID] = true
	}
}

// handleChatPickerKey owns the keys while the picker is open.
func (m *Model) handleChatPickerKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.provPane.pickLoad {
		if msg.String() == "esc" {
			m.cancelChatPicker()
		}
		return nil
	}
	switch msg.String() {
	case "esc", "q":
		m.cancelChatPicker()
	case "up", "k":
		if m.provPane.cursor > 0 {
			m.provPane.cursor--
		} else if len(m.provPane.lists) > 0 {
			m.provPane.cursor = len(m.provPane.lists) - 1
		}
		m.providerMaybeAdjustScroll()
	case "down", "j":
		if m.provPane.cursor < len(m.provPane.lists)-1 {
			m.provPane.cursor++
		} else {
			m.provPane.cursor = 0
		}
		m.providerMaybeAdjustScroll()
	case "home", "g":
		m.provPane.cursor = 0
		m.providerMaybeAdjustScroll()
	case "end", "G":
		if len(m.provPane.lists) > 0 {
			m.provPane.cursor = len(m.provPane.lists) - 1
		}
		m.providerMaybeAdjustScroll()
	case "space", " ":
		if len(m.provPane.lists) > 0 {
			id := m.provPane.lists[m.provPane.cursor].ID
			m.provPane.picked[id] = !m.provPane.picked[id]
		}
	case "a":
		for _, info := range m.provPane.lists {
			m.provPane.picked[info.ID] = true
		}
	case "n":
		m.provPane.picked = map[string]bool{}
	case "enter":
		return m.applyChatPicker()
	}
	return nil
}

// cancelChatPicker restores the rows the pane had before picking.
func (m *Model) cancelChatPicker() {
	m.provPane.setLists(m.provPane.pickPrev)
	m.provPane.cursor = m.provPane.pickCur
	m.provPane.scroll = m.provPane.pickScr
	m.closeChatPicker()
}

// closeChatPicker ends the picker and the load of its chats. That load holds up
// the next call of a plugin.
func (m *Model) closeChatPicker() {
	m.ensureRuntime().pickCancel.cancelActive()
	m.provPane.picking = false
	m.provPane.pickLoad = false
	m.provPane.loading = false
	m.provPane.picked = nil
	m.provPane.pickPrev = nil
}

// applyChatPicker writes the checked ids and keeps those rows. Checking every
// chat, or none, means no filter: the pane keeps the full list and new
// dialogs show up later.
func (m *Model) applyChatPicker() tea.Cmd {
	cf, ok := provider.As[provider.ChatFilter](m.provider)
	if !ok {
		m.cancelChatPicker()
		return nil
	}
	rows := make([]playlist.PlaylistInfo, 0, len(m.provPane.picked))
	ids := make([]string, 0, len(m.provPane.picked))
	for _, info := range m.provPane.lists {
		if m.provPane.picked[info.ID] {
			ids = append(ids, info.ID)
			rows = append(rows, info)
		}
	}
	everything := len(ids) == 0 || len(ids) == len(m.provPane.lists)
	if everything {
		ids = nil
		rows = m.provPane.lists
	}
	m.provPane.pickLoad = true
	m.provPane.loading = true
	m.status.Activityf(statusTTLShort, "Saving the chats…")
	saved := providerPickSavedMsg{prov: m.provider, rows: rows, chats: len(ids), gen: m.requests.pick}
	return func() tea.Msg {
		saved.err = cf.SetChats(ids)
		return saved
	}
}

// handleChatPickerSaved closes the picker and shows the rows of the new filter.
// After esc the provider still has that filter, so the pane shows it too. An
// error puts back the rows from before the picker.
func (m *Model) handleChatPickerSaved(msg providerPickSavedMsg) {
	current := msg.gen == m.requests.pick && msg.prov == m.provider
	if msg.err != nil {
		m.status.Errorf(statusTTLDefault, "Chats not saved: %v", msg.err)
		if current && m.provPane.picking {
			m.cancelChatPicker()
		}
		return
	}
	if !current {
		return
	}
	if m.provPane.picking {
		m.closeChatPicker()
	}
	m.replaceProviderLists(msg.rows)
	if msg.chats == 0 {
		m.status.Show("Showing every chat.", statusTTLShort)
	} else {
		m.status.Showf(statusTTLShort, "Showing %s.", countOf(msg.chats, "chat"))
	}
}
