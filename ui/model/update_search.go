package model

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
)

// handleNetSearchResults shows the results of a net search.
func (m *Model) handleNetSearchResults(msg netSearchResultsMsg) {
	if msg.gen != m.requests.netSearch || !m.netSearch.active || msg.query != m.netSearch.request {
		return
	}
	m.netSearch.loading = false
	m.netSearch.cursor = 0
	m.netSearch.scroll = 0
	if msg.err != nil {
		m.netSearch.err = msg.err.Error()
		return
	}
	m.netSearch.results = msg.tracks
	m.netSearch.cursor = 0
	m.netSearch.screen = netSearchResults
	if len(msg.tracks) == 0 {
		m.netSearch.err = "No results found"
	}
	m.applyHeightMode()
	m.clampActiveScrollState()
}

// handleSearchOverlayResults shows the track results of a provider search.
func (m *Model) handleSearchOverlayResults(msg searchOverlayResultsMsg) {
	if !m.isCurrentSearchOverlayRequest(msg.gen, msg.providerName) || m.searchOverlay.request != msg.query {
		return
	}
	m.cancelSearchOverlayRequest()
	m.searchOverlay.loading = false
	m.searchOverlay.cursor = 0
	m.searchOverlay.scroll = 0
	if msg.err != nil {
		m.setSearchOverlayError(msg.err.Error())
		return
	}
	m.searchOverlay.results = msg.tracks
	m.searchOverlay.cursor = 0
	m.searchOverlay.screen = searchOverlayResults
	m.applyHeightMode()
	m.clampActiveScrollState()
}

// handleSearchOverlayAlbumTracks plays, appends, queues or replaces the queue with
// the tracks of an album that the provider search expanded.
func (m *Model) handleSearchOverlayAlbumTracks(msg searchOverlayAlbumTracksMsg) tea.Cmd {
	if msg.gen != m.requests.searchOverlayAlbum {
		return nil
	}
	s := &m.searchOverlay
	if p := s.parent; msg.album.IsPodcastShow() && p != nil {
		p.cancelPage()
		p.cancelPage = nil
		if msg.err != nil {
			// Reopen the show to retry instead of retrying on every cursor move.
			p.nextOffset = 0
			if s.screen == searchOverlayResults && !s.loading && !s.confirmReplace {
				m.setSearchOverlayError(msg.err.Error())
			}
			return nil
		}
		p.nextOffset = msg.next
		s.results = append(s.results, msg.tracks...)
		m.applyHeightMode()
		m.clampActiveScrollState()
		return nil
	}
	m.cancelSearchOverlayRequest()
	s.albumLoading = false
	if msg.err != nil {
		m.setSearchOverlayError(msg.err.Error())
		return nil
	}
	if len(msg.tracks) == 0 {
		if msg.album.Feed || msg.album.IsPodcastShow() {
			m.setSearchOverlayError("That show has no episodes available here.")
			return nil
		}
		m.setSearchOverlayError("That album has no tracks available here.")
		return nil
	}
	if msg.album.IsPodcastShow() {
		s.parent = msg.parent
		s.parent.nextOffset = msg.next
		s.results, s.cursor, s.scroll = msg.tracks, 0, 0
		m.applyHeightMode()
		m.clampActiveScrollState()
		return nil
	}
	album := msg.album
	tracks := msg.tracks
	if msg.action == searchOverlayAlbumPlay || msg.action == searchOverlayAlbumReplace || !m.keepSearchOpen {
		m.closeSearchOverlay()
	}
	switch msg.action {
	case searchOverlayAlbumAppend:
		return m.appendAlbum(album, tracks)
	case searchOverlayAlbumQueueNext:
		return m.queueAlbumNext(album, tracks)
	case searchOverlayAlbumReplace:
		return m.replaceWithAlbum(album, tracks)
	default:
		return m.playAlbumImmediate(album, tracks)
	}
}

// handleSearchOverlayPlaylists shows the playlists that can take a provider search
// result.
func (m *Model) handleSearchOverlayPlaylists(msg searchOverlayPlaylistsMsg) {
	if !m.isCurrentSearchOverlayListRequest(msg.gen, msg.providerName) {
		return
	}
	m.cancelSearchOverlayRequest()
	m.searchOverlay.loading = false
	m.searchOverlay.cursor = 0
	m.searchOverlay.scroll = 0
	if msg.err != nil {
		m.setSearchOverlayError(msg.err.Error())
		return
	}
	m.searchOverlay.playlists = msg.playlists
	m.searchOverlay.cursor = 0
	m.searchOverlay.screen = searchOverlayPlaylist
	m.applyHeightMode()
	m.clampActiveScrollState()
}

// handleSearchOverlayAdded reports the add of a provider search result to a
// playlist.
func (m *Model) handleSearchOverlayAdded(msg searchOverlayAddedMsg) {
	if !m.isCurrentSearchOverlayMutation(msg.gen, msg.providerName) {
		return
	}
	m.cancelSearchOverlayRequest()
	m.searchOverlay.loading = false
	if msg.err != nil {
		m.setSearchOverlayError("Add failed: " + msg.err.Error())
		return
	}
	m.status.Showf(statusTTLDefault, "Added to %q", msg.name)
	m.closeSearchOverlay()
}

// handleSearchOverlayCreated reports a playlist that the provider search created for
// a track.
func (m *Model) handleSearchOverlayCreated(msg searchOverlayCreatedMsg) {
	if !m.isCurrentSearchOverlayMutation(msg.gen, msg.providerName) {
		return
	}
	m.cancelSearchOverlayRequest()
	m.searchOverlay.loading = false
	if msg.err != nil && msg.id != "" {
		// Enter adds the track again and creates no second playlist.
		m.searchOverlay.playlists = append(m.searchOverlay.playlists, playlist.PlaylistInfo{ID: msg.id, Name: msg.name})
		m.searchOverlay.screen = searchOverlayPlaylist
		m.searchOverlay.cursor = len(m.searchOverlay.playlists) - 1
		m.setSearchOverlayError(fmt.Sprintf("Created %q. Add failed: %s", msg.name, msg.err))
		return
	}
	if msg.err != nil {
		m.setSearchOverlayError("Create failed: " + msg.err.Error())
		return
	}
	m.status.Showf(statusTTLDefault, "Created %q & added track", msg.name)
	m.closeSearchOverlay()
}
