package model

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// handleNavBrowserKey processes key presses while the provider browser is open.
func (m *Model) handleNavBrowserKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.navBrowser.prov == nil {
		m.cancelNavRequests()
		m.navBrowser.visible = false
		return nil
	}
	// The replace prompt owns the keys until it is answered, like the delete
	// prompt of the playlist manager.
	if m.navBrowser.confirmReplace {
		return m.handleNavReplacePromptKey(msg)
	}

	key := msg.String()

	// Providers with a preferred route use N as the mode chooser while their
	// hierarchy is open. Other providers retain N as the Navidrome quick-switch.
	if !m.navBrowser.searching && key == "N" {
		if _, ok := provider.As[provider.DefaultBrowseModeProvider](m.navBrowser.prov); ok {
			m.openNavBrowserWith(m.navBrowser.prov)
			return nil
		}
	}

	if !m.navBrowser.searching && key == "ctrl+f" {
		m.openProviderSearchWith(m.navBrowser.prov)
		return nil
	}

	// Shift+letter quick-switch to another provider — only when not typing
	// into the filter, so users can still type capital letters in queries.
	if !m.navBrowser.searching && (key != "R" || m.navBrowser.screen != navBrowseScreenTracks) {
		if cmd, ok := m.quickSwitchProvider(key); ok {
			return cmd
		}
	}

	// Search bar: active on any list/track screen (not the mode menu).
	if m.navBrowser.mode != navBrowseModeMenu {
		if m.navBrowser.searching {
			return m.handleNavSearchKey(msg)
		}

		if key == "ctrl+x" {
			m.toggleExpandedView()
			m.navMaybeAdjustScroll()
			return nil
		}

		if key == "esc" && m.navBrowser.search != "" {
			m.navClearSearch()
			return nil
		}
		if key == "/" {
			m.navBrowser.searching = true
			if m.navBrowser.mode == navBrowseModeByAlbum &&
				m.navBrowser.screen == navBrowseScreenList && !m.navBrowser.albumDone {
				if ab, ok := provider.As[provider.AlbumBrowser](m.navBrowser.prov); ok {
					m.navBrowser.albumLoading = true
					gen := m.nextNavRequest()
					ctx, cancel := m.newNavContext()
					return fetchNavRemainingAlbumsCmd(ctx, cancel, ab, m.navBrowser.sortType, len(m.navBrowser.albums), gen)
				}
			}
			return nil
		}
	}

	switch m.navBrowser.mode {
	case navBrowseModeMenu:
		return m.handleNavMenuKey(msg)
	case navBrowseModeByAlbum:
		return m.handleNavByAlbumKey(msg)
	case navBrowseModeByArtist:
		return m.handleNavByArtistKey(msg)
	case navBrowseModeByArtistAlbum:
		return m.handleNavByArtistAlbumKey(msg)
	case navBrowseModeByGenre:
		return m.handleNavByGenreKey(msg)
	}
	return nil
}

type navMenuItem struct {
	label string
	mode  provider.BrowseMode
}

// navMenuItems lists only the routes the browsed provider can actually serve.
// Offering a level the provider does not implement is not a harmless extra
// row: selecting it closes the browser with no explanation.
func (m Model) navMenuItems() []navMenuItem {
	labels := m.navLabels()
	var items []navMenuItem
	if _, ok := provider.As[provider.AlbumBrowser](m.navBrowser.prov); ok {
		items = append(items, navMenuItem{label: "By " + labels.album, mode: provider.BrowseAlbums})
	}
	if _, ok := provider.As[provider.ArtistBrowser](m.navBrowser.prov); ok {
		items = append(items,
			navMenuItem{label: "By " + labels.artist, mode: provider.BrowseArtists},
			navMenuItem{label: "By " + labels.artist + " / " + labels.album, mode: provider.BrowseArtistAlbums},
		)
	}
	if _, ok := provider.As[provider.GenreBrowser](m.navBrowser.prov); ok {
		items = append(items, navMenuItem{label: labels.genresTitle(), mode: provider.BrowseGenres})
	}
	if restricted, ok := provider.As[provider.BrowseModeProvider](m.navBrowser.prov); ok {
		modes := restricted.BrowseModes()
		items = slices.DeleteFunc(items, func(item navMenuItem) bool { return !slices.Contains(modes, item.mode) })
	}
	return items
}

func (m *Model) handleNavMenuKey(msg tea.KeyPressMsg) tea.Cmd {
	menuItems := m.navMenuItems()
	menuLen := len(menuItems)
	if m.stepNavCursor(msg.String(), menuLen) {
		return nil
	}
	switch msg.String() {
	case "ctrl+x":
		m.toggleExpandedView()
		return nil
	case "enter", "l", "right":
		if m.navBrowser.cursor >= 0 && m.navBrowser.cursor < menuLen {
			place := navPlace{cursor: m.navBrowser.cursor, scroll: m.navBrowser.scroll}
			cmd := m.openNavBrowserAt(m.navBrowser.prov, menuItems[m.navBrowser.cursor].mode)
			m.navBrowser.menuPlace = place
			return cmd
		}
	case "esc", "N", "backspace", "b", "h", "left":
		m.cancelNavRequests()
		m.navBrowser.visible = false
	}
	return nil
}

func (m *Model) handleNavByAlbumKey(msg tea.KeyPressMsg) tea.Cmd {
	switch m.navBrowser.screen {
	case navBrowseScreenList:
		return m.handleNavAlbumListKey(msg, false)
	case navBrowseScreenTracks:
		return m.handleNavTrackListKey(msg)
	}
	return nil
}

func (m *Model) handleNavByArtistKey(msg tea.KeyPressMsg) tea.Cmd {
	switch m.navBrowser.screen {
	case navBrowseScreenList:
		return m.handleNavArtistListKey(msg)
	case navBrowseScreenTracks:
		return m.handleNavTrackListKey(msg)
	}
	return nil
}

func (m *Model) handleNavByArtistAlbumKey(msg tea.KeyPressMsg) tea.Cmd {
	switch m.navBrowser.screen {
	case navBrowseScreenList:
		return m.handleNavArtistListKey(msg)
	case navBrowseScreenAlbums:
		return m.handleNavAlbumListKey(msg, true)
	case navBrowseScreenTracks:
		return m.handleNavTrackListKey(msg)
	}
	return nil
}

func (m *Model) handleNavByGenreKey(msg tea.KeyPressMsg) tea.Cmd {
	switch m.navBrowser.screen {
	case navBrowseScreenList:
		return m.handleNavGenreListKey(msg)
	case navBrowseScreenAlbums:
		return m.handleNavGenreSortKey(msg)
	case navBrowseScreenTracks:
		return m.handleNavTrackListKey(msg)
	}
	return nil
}

func (m *Model) handleNavGenreListKey(msg tea.KeyPressMsg) tea.Cmd {
	listLen := len(m.navBrowser.genres)
	if m.navBrowser.search != "" {
		listLen = len(m.navBrowser.searchIdx)
	}

	if m.stepNavCursor(msg.String(), listLen) {
		return nil
	}
	switch msg.String() {
	case "enter", "l", "right":
		genre, ok := m.selectedNavGenre()
		if m.navBrowser.loading || !ok {
			return nil
		}
		browser := m.navGenreBrowser()
		if browser == nil {
			return nil
		}
		m.saveNavPlace()
		m.navBrowser.selGenre = genre
		m.navBrowser.genreSorts = browser.GenreSortTypes()
		m.navBrowser.screen = navBrowseScreenAlbums
		m.navClearSearch()
	case "f":
		genre, ok := m.selectedNavGenre()
		if m.navBrowser.loading || !ok {
			return nil
		}
		browser, ok := provider.As[provider.GenreFavoriteToggler](m.navGenreBrowser())
		if !ok {
			return nil
		}
		favorite, err := browser.ToggleGenreFavorite(genre.ID)
		if err != nil {
			m.status.Errorf(statusTTLDefault, "%s failed: %s", m.navLabels().genreFavoriteAction(genre.Favorite), err)
			return nil
		}
		rawIdx := m.selectedNavRawIndex(len(m.navBrowser.genres))
		m.navBrowser.genres[rawIdx].Favorite = favorite
		name, providerName := genreCount.ReplaceAllString(genre.Name, ""), m.navBrowser.prov.Name()
		pins := m.navLabels().genre != defaultGenreLabel
		switch {
		case favorite && pins:
			m.status.Showf(statusTTLDefault, "★ Pinned %s in %s", name, providerName)
		case pins:
			m.status.Showf(statusTTLDefault, "☆ Unpinned %s in %s", name, providerName)
		case favorite:
			m.status.Showf(statusTTLDefault, "★ Added %s to %s favorites", name, providerName)
		default:
			m.status.Showf(statusTTLDefault, "☆ Removed %s from %s favorites", name, providerName)
		}
		if m.provider != nil && m.provider == m.navBrowser.prov {
			return m.fetchProviderPlaylists()
		}
	case "esc", "b", "h", "left", "backspace":
		m.navBackFromRoot()
	}
	return nil
}

func (m *Model) handleNavGenreSortKey(msg tea.KeyPressMsg) tea.Cmd {
	listLen := len(m.navBrowser.genreSorts)
	if m.navBrowser.search != "" {
		listLen = len(m.navBrowser.searchIdx)
	}
	if m.stepNavCursor(msg.String(), listLen) {
		return nil
	}
	switch msg.String() {
	case "enter", "l", "right":
		if listLen == 0 {
			return nil
		}
		rawIdx := m.selectedNavRawIndex(len(m.navBrowser.genreSorts))
		if rawIdx < 0 {
			return nil
		}
		browser := m.navGenreBrowser()
		if browser == nil {
			return nil
		}
		m.saveNavPlace()
		m.navBrowser.selGenreSort = m.navBrowser.genreSorts[rawIdx]
		m.navBrowser.loading = true
		m.navClearSearchKeepingCursor(rawIdx)
		return fetchNavGenreTracksCmd(browser, m.navBrowser.selGenre.ID, m.navBrowser.selGenreSort.ID, m.nextNavRequest())
	case "esc", "b", "h", "left", "backspace":
		m.cancelNavRequests()
		m.restoreNavPlace(navBrowseScreenList)
	}
	return nil
}

func (m Model) selectedNavRawIndex(rawLen int) int {
	idx := m.navBrowser.cursor
	if m.navBrowser.search != "" {
		if idx < 0 || idx >= len(m.navBrowser.searchIdx) {
			return -1
		}
		idx = m.navBrowser.searchIdx[idx]
	}
	if idx < 0 || idx >= rawLen {
		return -1
	}
	return idx
}

func (m Model) selectedNavGenre() (provider.GenreInfo, bool) {
	idx := m.selectedNavRawIndex(len(m.navBrowser.genres))
	if idx < 0 {
		return provider.GenreInfo{}, false
	}
	return m.navBrowser.genres[idx], true
}

// handleNavArtistListKey handles the artist list screen.
func (m *Model) handleNavArtistListKey(msg tea.KeyPressMsg) tea.Cmd {
	// Determine effective list length (filtered or full).
	listLen := len(m.navBrowser.artists)
	if m.navBrowser.search != "" {
		listLen = len(m.navBrowser.searchIdx)
	}

	if m.stepNavCursor(msg.String(), listLen) {
		return nil
	}
	switch msg.String() {
	case "enter", "l", "right":
		if m.navBrowser.loading || listLen == 0 {
			return nil
		}
		ab, ok := provider.As[provider.ArtistBrowser](m.navBrowser.prov)
		if !ok {
			return nil
		}
		// Resolve raw index (filtered or direct).
		rawIdx := m.navBrowser.cursor
		if m.navBrowser.search != "" && m.navBrowser.cursor < len(m.navBrowser.searchIdx) {
			rawIdx = m.navBrowser.searchIdx[m.navBrowser.cursor]
		}
		artist := m.navBrowser.artists[rawIdx]
		m.saveNavPlace()
		m.navBrowser.selArtist = artist
		m.navBrowser.loading = true
		if m.navBrowser.mode == navBrowseModeByArtistAlbum {
			// Drill into album list for this artist.
			m.navBrowser.albums = nil
			m.navBrowser.albumLoading = false
			m.navBrowser.screen = navBrowseScreenAlbums
			m.navBrowser.cursor = 0
			m.navBrowser.scroll = 0
			m.navClearSearch()
			return fetchNavArtistAlbumsCmd(ab, artist.ID, m.nextNavRequest())
		}
		m.navClearSearchKeepingCursor(rawIdx)
		return m.fetchNavArtistAllTracksCmd(ab, artist.ID)
	case "esc", "b", "h", "left", "backspace":
		m.navBackFromRoot()
	}
	return nil
}

// handleNavAlbumListKey handles the album list screen.
// artistAlbums=true means this is the artist's album sub-screen (ArtistAlbum mode), not the global list.
func (m *Model) handleNavAlbumListKey(msg tea.KeyPressMsg, artistAlbums bool) tea.Cmd {
	// Determine effective list length (filtered or full).
	listLen := len(m.navBrowser.albums)
	if m.navBrowser.search != "" {
		listLen = len(m.navBrowser.searchIdx)
	}

	before := m.navBrowser.cursor
	if m.stepNavCursor(msg.String(), listLen) {
		// Page jumps near the end fetch more albums just as Down does.
		if m.navBrowser.cursor > before && m.navBrowser.cursor >= listLen-10 && !artistAlbums &&
			m.navBrowser.search == "" && !m.navBrowser.albumLoading && !m.navBrowser.albumDone {
			if ab, ok := provider.As[provider.AlbumBrowser](m.navBrowser.prov); ok {
				m.navBrowser.albumLoading = true
				return fetchNavAlbumListCmd(ab, m.navBrowser.sortType, listLen, m.nextNavRequest())
			}
		}
		return nil
	}
	switch msg.String() {
	case "enter", "l", "right":
		if (m.navBrowser.loading && !artistAlbums) || listLen == 0 {
			return nil
		}
		// Resolve raw index (filtered or direct).
		rawIdx := m.navBrowser.cursor
		if m.navBrowser.search != "" && m.navBrowser.cursor < len(m.navBrowser.searchIdx) {
			rawIdx = m.navBrowser.searchIdx[m.navBrowser.cursor]
		}
		album := m.navBrowser.albums[rawIdx]
		l, ok := provider.As[provider.AlbumTrackLoader](m.navBrowser.prov)
		if !ok {
			return nil
		}
		m.saveNavPlace()
		m.navBrowser.selAlbum = album
		m.navBrowser.loading = true
		m.navClearSearchKeepingCursor(rawIdx)
		return fetchNavAlbumTracksCmd(l, album.ID, m.nextNavRequest())
	case "f":
		if m.navBrowser.loading || m.navBrowser.albumLoading {
			return nil
		}
		idx := m.selectedNavRawIndex(len(m.navBrowser.albums))
		if idx >= 0 && m.toggleFavorite(m.navBrowser.prov, m.navBrowser.albums[idx].ID) && m.isActiveProvider(m.navBrowser.prov.Name()) {
			return m.fetchProviderPlaylists()
		}
	case "s":
		if artistAlbums {
			return nil // Sort only applies to global album list.
		}
		ab, ok := provider.As[provider.AlbumBrowser](m.navBrowser.prov)
		if !ok {
			return nil
		}
		m.navBrowser.sortType = navNextSort(m.navBrowser.sortType, ab.AlbumSortTypes())
		m.navBrowser.albums = nil
		m.navBrowser.cursor = 0
		m.navBrowser.scroll = 0
		m.navBrowser.albumLoading = true
		m.navBrowser.albumDone = false
		m.navClearSearch()
		if saver, ok := provider.As[provider.AlbumSortSaver](m.navBrowser.prov); ok {
			if err := saver.SaveAlbumSort(m.navBrowser.sortType); err != nil {
				m.status.Errorf(statusTTLDefault, "Sort save failed: %s", err)
			}
		}
		return fetchNavAlbumListCmd(ab, m.navBrowser.sortType, 0, m.nextNavRequest())
	case "esc", "b", "h", "left", "backspace":
		if artistAlbums {
			m.cancelNavRequests()
			m.navClearSearch()
			if m.navBrowser.directTrackJump {
				m.navBrowser.directTrackJump = false
				m.navBrowser.visible = false
				return nil
			}
			// Back to artist list.
			m.restoreNavPlace(navBrowseScreenList)
		} else {
			m.navBackFromRoot()
		}
	}
	return nil
}

// handleNavReplacePromptKey answers the "Replace playlist?" prompt.
// Enter replaces the playlist, Esc or R cancels, and other keys do nothing.
func (m *Model) handleNavReplacePromptKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "enter":
		m.navBrowser.confirmReplace = false
		return m.replacePlaylistFromNav()
	case "esc", "R":
		m.navBrowser.confirmReplace = false
	default:
		m.status.Show("Enter confirms replace, Esc cancels.", statusTTLShort)
	}
	return nil
}

// handleNavTrackListKey handles the final track-list screen (used by all modes).
func (m *Model) handleNavTrackListKey(msg tea.KeyPressMsg) tea.Cmd {
	// Determine effective list length (filtered or full).
	listLen := len(m.navBrowser.tracks)
	if m.navBrowser.search != "" {
		listLen = len(m.navBrowser.searchIdx)
	}

	if m.stepNavCursor(msg.String(), listLen) {
		return nil
	}
	switch msg.String() {
	case "ctrl+h":
		m.navBrowser.showAlbumHeaders = !m.navBrowser.showAlbumHeaders
		m.navMaybeAdjustScroll()
		return nil
	case "enter", "l", "right":
		// Play the highlighted track immediately, then enqueue everything from
		// that position to the end of the list (capped at 500 total tracks).
		if listLen == 0 {
			return nil
		}
		tracks := m.navPlaybackTracks()
		if index := m.navBrowser.cursor; index >= 0 && index < len(tracks) {
			const maxAdd = 500
			m.stopPlayback()
			m.player.ClearPreload()

			toAdd := tracks[index:min(index+maxAdd, len(tracks))]

			newIdx := m.appendTracks(toAdd...)
			m.playlist.SelectAdded(newIdx)
			m.plCursor = newIdx
			m.adjustScroll()
			if len(toAdd) > 1 {
				m.status.Showf(statusTTLMedium, "Playing: %s (+%d queued)", toAdd[0].DisplayName(), len(toAdd)-1)
			} else {
				m.status.Showf(statusTTLMedium, "Playing: %s", toAdd[0].DisplayName())
			}
			return m.playCurrentTrack()
		}
	case "R":
		if m.playlist.Len() > 0 {
			m.navBrowser.confirmReplace = true
			return nil
		}
		return m.replacePlaylistFromNav()
	case "a":
		// Append all displayed tracks to the playlist (keep current playback).
		tracks := m.navPlaybackTracks()
		if len(tracks) > 0 {
			start := m.appendTracks(tracks...)
			m.status.Showf(statusTTLMedium, "Added %s", countOf(len(tracks), "track"))
			if m.idleForNewTrack() {
				m.playlist.SelectAdded(start)
				m.plCursor = start
				m.adjustScroll()
				return m.playCurrentTrack()
			}
		}
	case "q":
		// Add the highlighted track and queue it to play next.
		if listLen == 0 {
			return nil
		}
		tracks := m.navPlaybackTracks()
		if index := m.navBrowser.cursor; index >= 0 && index < len(tracks) {
			t := tracks[index]
			newIdx := m.appendTracks(t)
			m.playlist.Queue(newIdx)
			m.normalizeQueueOverlay()
			m.status.Showf(statusTTLMedium, "Queued: %s", t.DisplayName())
			if m.idleForNewTrack() {
				return m.nextTrack()
			}
			return m.rearmStalePreload()
		}
	case "f":
		if idx := m.selectedNavRawIndex(len(m.navBrowser.tracks)); idx >= 0 {
			return m.favoriteTrackKey(m.navBrowser.tracks[idx])
		}
	case "esc", "b", "h", "left", "backspace":
		switch m.navBrowser.mode {
		case navBrowseModeByAlbum, navBrowseModeByArtist:
			m.restoreNavPlace(navBrowseScreenList)
		case navBrowseModeByArtistAlbum, navBrowseModeByGenre:
			m.restoreNavPlace(navBrowseScreenAlbums)
		}
	}
	return nil
}

func (m *Model) saveNavPlace() {
	n := &m.navBrowser
	n.parents[n.screen] = navPlace{cursor: n.cursor, scroll: n.scroll, query: n.search}
}

func (m *Model) restoreNavPlace(screen navBrowseScreenType) {
	n := &m.navBrowser
	place := n.parents[screen]
	n.screen, n.cursor, n.scroll = screen, place.cursor, place.scroll
	n.search, n.searching = place.query, false
	m.navUpdateSearch()
	m.navMaybeAdjustScroll()
}

func (m *Model) navDisplayedTracks() []playlist.Track {
	if m.navBrowser.search == "" {
		return m.navBrowser.tracks
	}
	tracks := make([]playlist.Track, 0, len(m.navBrowser.searchIdx))
	for _, i := range m.navBrowser.searchIdx {
		if i < 0 || i >= len(m.navBrowser.tracks) {
			continue
		}
		tracks = append(tracks, m.navBrowser.tracks[i])
	}
	return tracks
}

func (m *Model) navPlaybackTracks() []playlist.Track {
	tracks := m.navDisplayedTracks()
	if m.resumeSaver != nil {
		tracks = playlist.WithPlaybackContext(tracks)
	}
	return tracks
}

// replacePlaylistFromNav discards the live queue. Its caller confirms whenever
// that queue is non-empty because this browser replacement has no undo snapshot.
func (m *Model) replacePlaylistFromNav() tea.Cmd {
	tracks := m.navDisplayedTracks()
	if len(tracks) == 0 {
		return nil
	}
	m.cancelNavRequests()
	m.navBrowser.visible = false
	m.replaceQueue(tracks)
	m.status.Successf(statusTTLDefault, "Replaced queue with %s", countOf(len(tracks), "track"))
	return m.playCurrentTrack()
}

// handleNavSearchKey handles key input while the nav search bar is open.
func (m *Model) handleNavSearchKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.Code {
	case tea.KeyEscape:
		m.navClearSearch()
		return nil
	case tea.KeyDown:
		m.navBrowser.searching = false
		m.navMaybeAdjustScroll()
		return nil
	case tea.KeyEnter:
		m.navBrowser.searching = false
		if m.navBrowser.mode == navBrowseModeByGenre && m.navBrowser.screen == navBrowseScreenList {
			query := strings.TrimSpace(m.navBrowser.search)
			searcher, ok := provider.As[provider.GenreSearcher](m.navGenreBrowser())
			if ok && query != "" {
				m.navBrowser.genreQuery = query
				m.navBrowser.search = ""
				m.navBrowser.searchIdx = nil
				m.navBrowser.genres = nil
				m.navBrowser.cursor = 0
				m.navBrowser.scroll = 0
				m.navBrowser.loading = true
				gen := m.nextNavRequest()
				ctx, cancel := m.newNavContext()
				return fetchNavGenreSearchCmd(ctx, cancel, searcher, query, gen)
			}
		}
		return nil
	}
	if msg.Code == tea.KeySpace && msg.Text == "" {
		m.insertText("nav-search", &m.navBrowser.search, " ")
	} else if !m.editText("nav-search", &m.navBrowser.search, msg) {
		return nil
	}
	m.navBrowser.cursor = 0
	m.navBrowser.scroll = 0
	m.navUpdateSearch()
	return nil
}

// navNextSort returns the next sort option, wrapping around the list.
func navNextSort(s string, types []provider.SortType) string {
	for i, t := range types {
		if t.ID == s {
			return types[(i+1)%len(types)].ID
		}
	}
	if len(types) > 0 {
		return types[0].ID
	}
	return s
}

func (m *Model) stepNavCursor(key string, count int) bool {
	if !stepListCursor(key, &m.navBrowser.cursor, count, m.effectivePlaylistVisible()) {
		return false
	}
	m.navMaybeAdjustScroll()
	return true
}

// navMaybeAdjustScroll keeps navCursor visible within the rendered list window.
func (m *Model) navMaybeAdjustScroll() {
	visible := m.effectivePlaylistVisible()
	if m.navView() == navViewTracks && m.navBrowser.search == "" && m.navBrowser.showAlbumHeaders {
		clampScroll(&m.navBrowser.cursor, &m.navBrowser.scroll, len(m.navBrowser.tracks), visible)
		m.navBrowser.scroll = m.fitHeaderScroll(m.navBrowser.tracks, m.navBrowser.scroll, m.navBrowser.cursor, visible, true)
		return
	}
	count := len(m.navMenuItems())
	switch m.navView() {
	case navViewArtists:
		count = len(m.navBrowser.artists)
	case navViewAlbums:
		count = len(m.navBrowser.albums)
	case navViewTracks:
		count = len(m.navBrowser.tracks)
	case navViewGenres:
		count = len(m.navBrowser.genres)
	case navViewGenreSorts:
		count = len(m.navBrowser.genreSorts)
	}
	if m.navBrowser.search != "" {
		count = len(m.navBrowser.searchIdx)
	}
	clampScroll(&m.navBrowser.cursor, &m.navBrowser.scroll, count, visible)
}
