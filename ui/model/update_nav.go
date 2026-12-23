package model

import (
	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// handleNavArtistsLoaded shows the artist list in the nav browser.
func (m *Model) handleNavArtistsLoaded(msg navArtistsLoadedMsg) {
	if !m.isCurrentNavRequest(msg.gen) {
		return
	}
	m.navBrowser.loading = false
	if msg.err != nil {
		m.status.Errorf(statusTTLDefault, "%s load failed: %s", m.navLabels().artist, msg.err)
		return
	}
	m.navBrowser.artists = msg.artists
	m.navBrowser.cursor = 0
	m.navBrowser.scroll = 0
	if m.navBrowser.search != "" {
		m.navUpdateSearch()
	}
}

// handleNavAlbumsLoaded shows a fresh album list in the nav browser, or
// appends the next page of it.
func (m *Model) handleNavAlbumsLoaded(msg navAlbumsLoadedMsg) {
	if !m.isCurrentNavRequest(msg.gen) {
		return
	}
	m.navBrowser.albumLoading = false
	m.navBrowser.loading = false
	if msg.err != nil {
		m.status.Errorf(statusTTLDefault, "%s load failed: %s", m.navLabels().album, msg.err)
		return
	}
	if msg.offset == 0 {
		// Fresh load (new sort or drill-in): replace the list.
		m.navBrowser.albums = msg.albums
		m.navBrowser.albumDone = false
	} else {
		// Lazy-load page: append.
		m.navBrowser.albums = append(m.navBrowser.albums, msg.albums...)
	}
	if msg.isLast {
		m.navBrowser.albumDone = true
	}
	if msg.offset == 0 {
		m.navBrowser.cursor = 0
		m.navBrowser.scroll = 0
	}
	if m.navBrowser.search != "" {
		m.navUpdateSearch()
	}
}

// handleNavGenresLoaded shows the genre list in the nav browser.
func (m *Model) handleNavGenresLoaded(msg navGenresLoadedMsg) {
	if !m.isCurrentNavRequest(msg.gen) {
		return
	}
	m.navBrowser.loading = false
	if msg.err != nil {
		m.status.Errorf(statusTTLDefault, "Genre load failed: %s", msg.err)
		return
	}
	m.navBrowser.genres = msg.genres
	m.navBrowser.cursor = 0
	m.navBrowser.scroll = 0
	if m.navBrowser.search != "" {
		m.navUpdateSearch()
	}
}

// handleGenreFavorite shows the result of a genre favorite toggle. The list can
// change while the toggle runs, so the ID finds the row.
func (m *Model) handleGenreFavorite(msg genreFavoriteMsg) tea.Cmd {
	delete(m.ensureRuntime().genreToggles, genreToggle{msg.prov, msg.genre.ID})
	if msg.err != nil {
		m.status.Errorf(statusTTLDefault, "%s failed: %s", msg.labels.genreFavoriteAction(msg.genre.Favorite), msg.err)
		return nil
	}
	if m.navBrowser.prov == msg.prov {
		for i := range m.navBrowser.genres {
			if m.navBrowser.genres[i].ID == msg.genre.ID {
				m.navBrowser.genres[i].Favorite = msg.favorite
			}
		}
	}
	name, providerName := genreCount.ReplaceAllString(msg.genre.Name, ""), msg.prov.Name()
	pins := msg.labels.genre != defaultGenreLabel
	switch {
	case msg.favorite && pins:
		m.status.Showf(statusTTLDefault, "★ Pinned %s in %s", name, providerName)
	case pins:
		m.status.Showf(statusTTLDefault, "☆ Unpinned %s in %s", name, providerName)
	case msg.favorite:
		m.status.Showf(statusTTLDefault, "★ Added %s to %s favorites", name, providerName)
	default:
		m.status.Showf(statusTTLDefault, "☆ Removed %s from %s favorites", name, providerName)
	}
	if m.provider != nil && m.provider == msg.prov {
		return m.fetchProviderPlaylists()
	}
	return nil
}

// handleNavTracksLoaded shows the tracks in the nav browser. When the
// browser opened for the playlist, the tracks replace the queue.
func (m *Model) handleNavTracksLoaded(msg navTracksLoadedMsg) {
	if !m.isCurrentNavRequest(msg.gen) {
		return
	}
	m.navBrowser.loading = false
	if msg.err != nil {
		m.status.Errorf(statusTTLDefault, "Track load failed: %s", msg.err)
		return
	}
	if m.navBrowser.openInPlaylist {
		if len(msg.tracks) == 0 {
			m.status.Warning("No tracks found", statusTTLDefault)
			return
		}
		m.cancelNavContext()
		m.navBrowser.visible = false
		undo := m.replaceUndo()
		from := queueOrigin{provider: providerName(m.provider)}
		if pr, ok := provider.As[playlist.RefreshablePlaylist](m.navBrowser.prov); ok &&
			m.isActiveProvider(m.navBrowser.prov.Name()) && pr.CanRefreshPlaylist(m.navBrowser.selAlbum.ID) {
			from.paneList = m.navBrowser.selAlbum.ID
		}
		m.replacePlayerPlaylist(msg.tracks, from)
		loaded := trackCount(msg.tracks, m.navBrowser.selAlbum.TrackCount)
		m.status.Successf(statusTTLDefault, "%sReplaced queue with %s", m.offerReplaceUndo(undo), loaded)
		return
	}
	m.navClearSearch()
	m.navBrowser.tracks = msg.tracks
	m.navBrowser.showAlbumHeaders = m.headersFor(m.navBrowser.tracks)
	m.navBrowser.cursor = 0
	m.navBrowser.scroll = 0
	m.navBrowser.screen = navBrowseScreenTracks
}
