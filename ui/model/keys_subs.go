package model

import (
	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/internal/fuzzy"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// subscriptionProvider returns the first provider that lists subscriptions
// locally, preferring the active one.
func (m Model) subscriptionProvider() provider.SubscriptionLister {
	if sl, ok := provider.As[provider.SubscriptionLister](m.provider); ok {
		return sl
	}
	for _, pe := range m.providers {
		if pe.Provider == nil {
			continue
		}
		if sl, ok := provider.As[provider.SubscriptionLister](pe.Provider); ok {
			return sl
		}
	}
	return nil
}

// hasSubscriptions reports whether any provider has shows to list.
func (m Model) hasSubscriptions() bool {
	sl := m.subscriptionProvider()
	return sl != nil && len(sl.Subscriptions()) > 0
}

// openSubsOverlay loads the subscription list and shows the overlay. With no
// subscribed shows, it shows a warning instead.
func (m *Model) openSubsOverlay() {
	sl := m.subscriptionProvider()
	if sl == nil {
		m.status.Warning("No provider keeps subscriptions.", statusTTLDefault)
		return
	}
	shows := sl.Subscriptions()
	if len(shows) == 0 {
		m.status.Warning("No subscribed shows. Press f on a show to subscribe.", statusTTLDefault)
		return
	}
	// A load started before the overlay was closed is still running; keep
	// its state so the guards refuse a second request until it lands.
	m.subs = subsOverlay{
		visible: true,
		shows:   shows,
		loader:  subscriptionLoader(sl),
		loading: m.subs.loading,
		status:  m.subs.status,
	}
}

// subscriptionLoader returns the provider that owns a subscription list as an
// episode loader, when it is one. Subscription IDs are that provider's, so
// another provider's AlbumTracks would not know what to do with them.
func subscriptionLoader(sl provider.SubscriptionLister) provider.AlbumTrackLoader {
	loader, _ := provider.As[provider.AlbumTrackLoader](sl)
	return loader
}

// subsVisibleShows returns the show indices the filter admits, in display order.
func (m Model) subsVisibleShows() []int {
	if m.subs.filter == "" {
		idx := make([]int, len(m.subs.shows))
		for i := range idx {
			idx[i] = i
		}
		return idx
	}
	return m.subs.filtered
}

// updateSubsFilter rebuilds the filtered index set from the current query,
// best match of the title or the author first.
func (m *Model) updateSubsFilter() {
	m.subs.filtered = nil
	m.subs.cursor, m.subs.scroll = 0, 0
	if m.subs.filter == "" {
		return
	}
	query, shows := m.subs.filter, m.subs.shows
	m.subs.filtered = rankMatches(len(shows), func(i int) (int, bool) {
		score, ok := fuzzy.Match(query, shows[i].Name)
		if shows[i].Author == "" {
			return score, ok
		}
		if s, aok := fuzzy.Match(query, shows[i].Author); aok && (!ok || s > score) {
			return s, true
		}
		return score, ok
	})
}

// selectedSubscription returns the highlighted show.
func (m Model) selectedSubscription() (provider.SubscriptionInfo, bool) {
	visible := m.subsVisibleShows()
	if m.subs.cursor < 0 || m.subs.cursor >= len(visible) {
		return provider.SubscriptionInfo{}, false
	}
	return m.subs.shows[visible[m.subs.cursor]], true
}

func (m *Model) subsMaybeAdjustScroll() {
	clampScroll(&m.subs.cursor, &m.subs.scroll, len(m.subsVisibleShows()), m.effectivePlaylistVisible())
}

// handleSubsKey processes key presses while the subscriptions overlay is open.
func (m *Model) handleSubsKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.subs.filtering {
		return m.handleSubsFilterKey(msg)
	}

	if stepListCursor(msg.String(), &m.subs.cursor, len(m.subsVisibleShows()), m.effectivePlaylistVisible()) {
		m.subsMaybeAdjustScroll()
		return nil
	}
	switch msg.String() {
	case "ctrl+x":
		m.toggleExpandedView()
		m.subsMaybeAdjustScroll()
	case "/":
		m.subs.filtering = true
		m.updateSubsFilter()
	case "enter":
		return m.loadSubscription(subsLoadPlay)
	case "a":
		return m.loadSubscription(subsLoadAppend)
	case "q":
		return m.loadSubscription(subsLoadQueue)
	case "l":
		return m.loadSubscription(subsLoadLatest)
	case "L":
		return m.loadLatestFromAllSubscriptions()
	case "esc", "F":
		if msg.String() == "esc" && m.subs.filter != "" {
			m.subs.filter = ""
			m.updateSubsFilter()
			return nil
		}
		m.subs.visible = false
	}
	return nil
}

// handleSubsFilterKey edits the filter query.
func (m *Model) handleSubsFilterKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.Code {
	case tea.KeyEscape:
		m.subs.filtering = false
		m.subs.filter = ""
		m.updateSubsFilter()
	case tea.KeyEnter, tea.KeyDown:
		m.subs.filtering = false
	default:
		if msg.Code == tea.KeySpace && msg.Text == "" {
			m.insertText("subs-filter", &m.subs.filter, " ")
			m.updateSubsFilter()
		} else if m.editText("subs-filter", &m.subs.filter, msg) {
			m.updateSubsFilter()
		}
	}
	return nil
}

// addSubscriptionEpisodes appends episodes to the playlist and applies the
// queueing the mode asks for. It returns the playlist index the batch starts
// at, or -1 when there was nothing to add.
func (m *Model) addSubscriptionEpisodes(tracks []playlist.Track, mode subsLoadMode, showName string) int {
	if len(tracks) == 0 {
		m.subs.err = "No playable episodes in " + showName
		// The provider list can ask for episodes with the overlay closed, so
		// report the empty show on the status line too.
		if !m.subs.visible {
			m.status.Warning(m.subs.err, statusTTLDefault)
		}
		return -1
	}
	start := m.appendTracks(tracks...)

	switch mode {
	case subsLoadQueue:
		for i := range tracks {
			m.playlist.Queue(start + i)
		}
		m.status.Showf(statusTTLDefault, "Queued %s from %s", episodeCount(tracks, 0), showName)
	case subsLoadLatest:
		m.playlist.Queue(start)
		m.status.Showf(statusTTLDefault, "Queued %s", tracks[0].DisplayName())
	default:
		m.status.Showf(statusTTLDefault, "Added %s from %s", episodeCount(tracks, 0), showName)
	}
	return start
}

// appendSubscriptionTracks adds fetched episodes to the playlist and returns
// the command the caller must run.
func (m *Model) appendSubscriptionTracks(tracks []playlist.Track, mode subsLoadMode, showName string) tea.Cmd {
	start := m.addSubscriptionEpisodes(tracks, mode, showName)
	if start < 0 {
		return nil
	}
	if mode == subsLoadPlay {
		m.subs.visible = false
		m.playlist.SelectAdded(start)
		m.plCursor = start
		m.adjustScroll()
		return m.playCurrentTrack()
	}
	m.normalizeQueueOverlay()
	return m.rearmStalePreload()
}

// selectedProviderShow returns the ID and name of the show highlighted in the
// provider list, and false when the row is a section entry, a browse entry, or
// the provider lists albums rather than shows.
func (m Model) selectedProviderShow() (id, name string, ok bool) {
	if m.provPane.loading || m.provPane.cursor < 0 || m.provPane.cursor >= len(m.provPane.lists) {
		return "", "", false
	}
	if m.selectedProviderListIsBrowseEntry() {
		return "", "", false
	}
	sl, ok := provider.As[provider.ShowLister](m.provider)
	if !ok {
		return "", "", false
	}
	entry := m.provPane.lists[m.provPane.cursor]
	if !sl.IsShowID(entry.ID) {
		return "", "", false
	}
	return entry.ID, entry.Name, true
}

// loadLatestFromProviderList queues the newest episode of the show highlighted
// in the provider list.
func (m *Model) loadLatestFromProviderList() tea.Cmd {
	id, name, ok := m.selectedProviderShow()
	if !ok {
		return nil
	}
	return m.loadShowEpisodes(id, name, subsLoadLatest)
}

// appendShowFromProviderList adds every episode of the highlighted show to the
// playlist. Unlike Enter on the same row, it appends instead of replacing, so
// the playlist and the queue survive.
func (m *Model) appendShowFromProviderList() tea.Cmd {
	id, name, ok := m.selectedProviderShow()
	if !ok {
		return nil
	}
	return m.loadShowEpisodes(id, name, subsLoadAppend)
}
