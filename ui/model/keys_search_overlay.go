package model

import (
	"context"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// handleSearchOverlayKey dispatches key presses to the active provider search screen.
func (m *Model) handleSearchOverlayKey(msg tea.KeyPressMsg) tea.Cmd {
	switch m.searchOverlay.screen {
	case searchOverlayInput:
		return m.handleSearchOverlayInputKey(msg)
	case searchOverlayResults:
		return m.handleSearchOverlayResultsKey(msg)
	case searchOverlayPlaylist:
		return m.handleSearchOverlayPlaylistKey(msg)
	case searchOverlayNewName:
		return m.handleSearchOverlayNewNameKey(msg)
	}
	return nil
}

// handleSearchOverlayInputKey handles text input for the search query.
func (m *Model) handleSearchOverlayInputKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.Code {
	case tea.KeyEscape:
		m.closeSearchOverlay()
	case tea.KeyEnter:
		if strings.TrimSpace(m.searchOverlay.query) == "" {
			m.setSearchOverlayError("Enter a search query.")
			return nil
		}
		if !m.searchOverlay.loading {
			s, ok := provider.As[provider.Searcher](m.searchOverlay.prov)
			if !ok {
				return nil
			}
			m.searchOverlay.loading = true
			m.searchOverlay.request = m.searchOverlay.query
			m.searchOverlay.err = ""
			return fetchSearchOverlayCmd(m.newSearchOverlayRequestContext(30*time.Second), s, m.searchOverlay.prov.Name(), m.searchOverlay.request, nextRequest(&m.requests.searchOverlay))
		}
	default:
		if m.editText("search-overlay", &m.searchOverlay.query, msg) {
			m.onSearchOverlayQueryEdited()
		}
	}
	return nil
}

func (m *Model) onSearchOverlayQueryEdited() {
	m.searchOverlay.err = ""
	if m.searchOverlay.loading {
		m.cancelSearchOverlayRequest()
		nextRequest(&m.requests.searchOverlay)
		m.searchOverlay.loading = false
		m.searchOverlay.request = ""
	}
}

func (m *Model) searchOverlayResultsMaybeAdjustScroll(visible int) {
	clampScroll(&m.searchOverlay.cursor, &m.searchOverlay.scroll, len(m.searchOverlay.results), visible)
	// Section separators take rows of their own, so a window sized purely by
	// result count can push the cursor off the bottom.
	for m.searchOverlay.scroll < m.searchOverlay.cursor &&
		searchOverlayRowsToCursor(m.searchOverlay.results, m.searchOverlay.scroll, m.searchOverlay.cursor) > visible {
		m.searchOverlay.scroll++
	}
}

func (s *searchOverlayState) showSelected() bool {
	return s.screen == searchOverlayResults && s.cursor >= 0 && s.cursor < len(s.results) && s.results[s.cursor].IsPodcastShow()
}

func (m *Model) browseShow() tea.Cmd {
	s := &m.searchOverlay
	parent := s.parent
	if parent == nil {
		parent = &searchParent{results: s.results, cursor: s.cursor, scroll: s.scroll}
	}
	show := parent.results[parent.cursor]
	offset := parent.nextOffset
	browser, ok := provider.As[provider.ShowBrowser](m.searchOverlay.prov)
	if !ok {
		m.setSearchOverlayError("This provider cannot open shows.")
		return nil
	}
	s.err = ""
	var ctx context.Context
	if offset == 0 {
		s.albumLoading = true
		ctx = m.newSearchOverlayRequestContext(30 * time.Second)
	} else {
		// Fetch in the background so the current episodes remain playable.
		ctx, parent.cancelPage = context.WithTimeout(context.Background(), 30*time.Second)
	}
	gen := nextRequest(&m.requests.searchOverlayAlbum)
	return func() tea.Msg {
		tracks, next, err := browser.ShowEpisodes(ctx, show, offset)
		return searchOverlayAlbumTracksMsg{tracks: tracks, album: show, parent: parent, next: next, err: err, gen: gen}
	}
}

// handleSearchOverlayResultsKey handles navigation through search results.
func (m *Model) handleSearchOverlayResultsKey(msg tea.KeyPressMsg) tea.Cmd {
	// The replace prompt owns the keys until it is answered, like the prompt
	// of the provider browser.
	if m.searchOverlay.confirmReplace {
		return m.handleSearchOverlayReplacePromptKey(msg)
	}
	count := len(m.searchOverlay.results)
	visible := m.searchOverlayResultsVisible()
	key := msg.String()
	s := &m.searchOverlay
	if s.parent != nil && s.parent.nextOffset > 0 && s.cursor == count-1 && (key == "down" || key == "j" || key == "ctrl+n") {
		// Stay at the end until the next page arrives instead of wrapping.
		key = "end"
	}
	if stepListCursor(key, &s.cursor, count, max(1, visible)) {
		m.searchOverlayResultsMaybeAdjustScroll(visible)
		if p := s.parent; p != nil && p.nextOffset > 0 && p.cancelPage == nil && s.cursor >= count-10 && !m.searchOverlayBusy() {
			return m.browseShow()
		}
		return nil
	}
	if !m.searchOverlayBusy() && m.searchOverlay.showSelected() && slices.Contains([]string{"a", "q", "R", "w", "p", "f"}, key) {
		m.setSearchOverlayError("Press Enter to browse the episodes first.")
		return nil
	}
	switch key {
	case "ctrl+x":
		m.toggleExpandedView()
		m.searchOverlayResultsMaybeAdjustScroll(m.searchOverlayResultsVisible())
	case "enter":
		if count > 0 && !m.searchOverlayBusy() {
			track := m.searchOverlay.results[m.searchOverlay.cursor]
			if track.IsPodcastShow() {
				return m.browseShow()
			}
			if track.IsAlbum() {
				return m.expandSearchOverlayAlbum(track, searchOverlayAlbumPlay)
			}
			m.closeSearchOverlay()
			return m.playTrackImmediate(track)
		}
	case "a":
		if count > 0 && !m.searchOverlayBusy() {
			track := m.searchOverlay.results[m.searchOverlay.cursor]
			if track.IsAlbum() {
				return m.expandSearchOverlayAlbum(track, searchOverlayAlbumAppend)
			}
			if !m.keepSearchOpen {
				m.closeSearchOverlay()
			}
			return m.appendTrack(track)
		}
	case "q":
		if count > 0 && !m.searchOverlayBusy() {
			track := m.searchOverlay.results[m.searchOverlay.cursor]
			if track.IsAlbum() {
				return m.expandSearchOverlayAlbum(track, searchOverlayAlbumQueueNext)
			}
			if !m.keepSearchOpen {
				m.closeSearchOverlay()
			}
			return m.queueTrackNext(track)
		}
	case "R":
		if count > 0 && !m.searchOverlayBusy() {
			// The replace has no undo snapshot, so a non-empty queue is
			// confirmed first.
			if m.playlist.Len() > 0 {
				m.searchOverlay.err = ""
				m.searchOverlay.confirmReplace = true
				return nil
			}
			return m.replaceFromSearchOverlay()
		}
	case "w", "p":
		if count > 0 && !m.searchOverlayBusy() {
			if _, ok := provider.As[provider.PlaylistWriter](m.searchOverlay.prov); !ok {
				m.setSearchOverlayError(providerName(m.searchOverlay.prov) + " cannot save a track to a playlist.")
				return nil
			}
			track := m.searchOverlay.results[m.searchOverlay.cursor]
			// The playlist picker adds one track; an album is many, and Spotify
			// has no single call to add a whole record.
			if track.IsAlbum() {
				m.setSearchOverlayError("You cannot add a whole album to a playlist. Select a track, then press w.")
				return nil
			}
			m.searchOverlay.selTrack = &track
			m.searchOverlay.loading = true
			m.searchOverlay.err = ""
			return fetchSearchOverlayPlaylistsCmd(m.newSearchOverlayListsContext(), m.searchOverlay.prov, nextRequest(&m.requests.searchOverlayLists))
		}
	case "f":
		if !m.searchOverlayBusy() && m.searchOverlay.cursor >= 0 && m.searchOverlay.cursor < count {
			track := m.searchOverlay.results[m.searchOverlay.cursor]
			if !track.IsAlbum() {
				return m.favoriteTrackKey(track)
			}
			if m.toggleFavorite(m.searchOverlay.prov, track.AlbumID()) && m.isActiveProvider(m.searchOverlay.prov.Name()) {
				return m.fetchProviderPlaylists()
			}
		}
	case "esc", "backspace":
		m.invalidateSearchOverlayAlbumRequest()
		nextRequest(&m.requests.searchOverlayLists)
		m.searchOverlay.loading = false
		if parent := m.searchOverlay.parent; parent != nil {
			s := &m.searchOverlay
			s.results, s.cursor, s.scroll = parent.results, parent.cursor, parent.scroll
			s.parent = nil
			s.err = ""
			m.applyHeightMode()
			m.clampActiveScrollState()
			return nil
		}
		m.searchOverlay.screen = searchOverlayInput
		m.searchOverlay.err = ""
	}
	return nil
}

// handleSearchOverlayReplacePromptKey answers the "Replace playlist?"
// prompt. Enter replaces the playlist, Esc or R cancels, and other keys do nothing.
func (m *Model) handleSearchOverlayReplacePromptKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "enter":
		m.searchOverlay.confirmReplace = false
		return m.replaceFromSearchOverlay()
	case "esc", "R":
		m.searchOverlay.confirmReplace = false
		m.searchOverlayResultsMaybeAdjustScroll(m.searchOverlayResultsVisible())
	default:
		m.status.Show("Enter confirms replace, Esc cancels.", statusTTLShort)
	}
	return nil
}

// replaceFromSearchOverlay replaces the queue with the selected result. An
// album is expanded first and replaces the queue when its tracks arrive.
func (m *Model) replaceFromSearchOverlay() tea.Cmd {
	cursor := m.searchOverlay.cursor
	if cursor < 0 || cursor >= len(m.searchOverlay.results) {
		return nil
	}
	track := m.searchOverlay.results[cursor]
	if track.IsAlbum() {
		return m.expandSearchOverlayAlbum(track, searchOverlayAlbumReplace)
	}
	m.closeSearchOverlay()
	return m.replaceWithTrack(track)
}

// searchOverlayBusy reports whether a request for the results screen is in flight,
// covering both the playlist fetch and an album expansion.
func (m *Model) searchOverlayBusy() bool {
	return m.searchOverlay.loading || m.searchOverlay.albumLoading
}

func (m *Model) setSearchOverlayError(message string) {
	m.searchOverlay.err = message
	switch m.searchOverlay.screen {
	case searchOverlayResults:
		m.searchOverlayResultsMaybeAdjustScroll(m.searchOverlayResultsVisible())
	case searchOverlayPlaylist:
		m.searchOverlayPlaylistMaybeAdjustScroll(m.effectivePlaylistVisible())
	}
}

// expandSearchOverlayAlbum fetches the tracks of the selected album placeholder. The
// overlay stays open while it runs: closing it would bump the request
// generation and drop the response.
func (m *Model) expandSearchOverlayAlbum(album playlist.Track, action searchOverlayAlbumAction) tea.Cmd {
	loader, ok := provider.As[provider.AlbumTrackLoader](m.searchOverlay.prov)
	if !ok {
		m.setSearchOverlayError("This provider cannot open albums.")
		return nil
	}
	m.searchOverlay.albumLoading = true
	m.searchOverlay.err = ""
	ctx := m.newSearchOverlayRequestContext(30 * time.Second)
	return fetchSearchOverlayAlbumTracksCmd(ctx, loader, album, action, nextRequest(&m.requests.searchOverlayAlbum))
}

func (m *Model) searchOverlayPlaylistMaybeAdjustScroll(visible int) {
	count := len(m.searchOverlay.playlists) + 1
	rows := visible - 1 // the selected track line
	if m.searchOverlay.err != "" {
		rows-- // the error line
	}
	clampScroll(&m.searchOverlay.cursor, &m.searchOverlay.scroll, count, max(1, rows))
}

// handleSearchOverlayPlaylistKey handles picking a playlist to add to.
func (m *Model) handleSearchOverlayPlaylistKey(msg tea.KeyPressMsg) tea.Cmd {
	count := len(m.searchOverlay.playlists) + 1 // +1 for "+ New Playlist..."
	visible := m.effectivePlaylistVisible()
	if stepListCursor(msg.String(), &m.searchOverlay.cursor, count, max(1, visible-1)) {
		m.searchOverlayPlaylistMaybeAdjustScroll(visible)
		return nil
	}
	switch msg.String() {
	case "ctrl+x":
		m.toggleExpandedView()
		m.searchOverlayPlaylistMaybeAdjustScroll(m.effectivePlaylistVisible())
	case "enter":
		if m.searchOverlay.loading {
			return nil
		}
		w, ok := provider.As[provider.PlaylistWriter](m.searchOverlay.prov)
		if !ok {
			return nil
		}
		if m.searchOverlay.cursor < len(m.searchOverlay.playlists) {
			// Add to existing playlist.
			pl := m.searchOverlay.playlists[m.searchOverlay.cursor]
			m.searchOverlay.loading = true
			m.searchOverlay.err = ""
			if m.searchOverlay.selTrack == nil {
				return nil
			}
			return addToSearchOverlayPlaylistCmd(m.newSearchOverlayRequestContext(15*time.Second), w, pl.ID, *m.searchOverlay.selTrack, m.searchOverlay.prov.Name(), pl.Name, nextRequest(&m.requests.searchOverlayMutation))
		}
		// "+ New Playlist..." selected.
		if _, ok := provider.As[provider.PlaylistCreator](m.searchOverlay.prov); !ok {
			m.setSearchOverlayError(providerName(m.searchOverlay.prov) + " cannot create a playlist. Select one from the list.")
			return nil
		}
		m.searchOverlay.screen = searchOverlayNewName
		m.searchOverlay.newName = ""
		m.searchOverlay.cursor = 0
		m.searchOverlay.scroll = 0
	case "esc", "backspace":
		m.cancelSearchOverlayRequest()
		nextRequest(&m.requests.searchOverlayLists)
		nextRequest(&m.requests.searchOverlayMutation)
		m.searchOverlay.loading = false
		m.searchOverlay.screen = searchOverlayResults
		m.searchOverlay.cursor = 0
		m.searchOverlay.scroll = 0
		m.searchOverlay.err = ""
	}
	return nil
}

// handleSearchOverlayNewNameKey handles text input for new playlist name.
func (m *Model) handleSearchOverlayNewNameKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.Code {
	case tea.KeyEscape:
		m.cancelSearchOverlayRequest()
		nextRequest(&m.requests.searchOverlayMutation)
		m.searchOverlay.loading = false
		m.searchOverlay.screen = searchOverlayPlaylist
		m.searchOverlay.err = ""
		m.searchOverlay.cursor = len(m.searchOverlay.playlists)
		m.searchOverlayPlaylistMaybeAdjustScroll(m.effectivePlaylistVisible())
	case tea.KeyEnter:
		name := strings.TrimSpace(m.searchOverlay.newName)
		if name == "" {
			m.setSearchOverlayError("Playlist name is required.")
			return nil
		}
		if !m.searchOverlay.loading {
			c, cOk := provider.As[provider.PlaylistCreator](m.searchOverlay.prov)
			w, wOk := provider.As[provider.PlaylistWriter](m.searchOverlay.prov)
			if !cOk || !wOk {
				return nil
			}
			m.searchOverlay.loading = true
			m.searchOverlay.err = ""
			if m.searchOverlay.selTrack == nil {
				return nil
			}
			return createSearchOverlayPlaylistCmd(m.newSearchOverlayRequestContext(15*time.Second), c, w, m.searchOverlay.prov.Name(), name, *m.searchOverlay.selTrack, nextRequest(&m.requests.searchOverlayMutation))
		}
	default:
		if m.editText("search-overlay-playlist-name", &m.searchOverlay.newName, msg) {
			m.searchOverlay.err = ""
		}
	}
	return nil
}
