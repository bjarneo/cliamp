package model

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// maybeLoadCatalogBatch triggers a catalog batch fetch when the cursor is near the
// bottom of the provider list and more entries are available.
func (m *Model) maybeLoadCatalogBatch() tea.Cmd {
	loader, ok := provider.As[provider.CatalogLoader](m.provider)
	if !ok {
		return nil
	}
	if m.catalogBatch.loading || m.catalogBatch.done || m.provSearch.active || m.provSearch.loading {
		return nil
	}
	if cs, ok := provider.As[provider.CatalogSearcher](m.provider); ok && cs.IsSearching() {
		return nil
	}
	if m.provPane.cursor >= len(m.provPane.lists)-10 {
		m.catalogBatch.loading = true
		return m.fetchCatalogBatch(loader)
	}
	return nil
}

// answerLocationPrompt records the listener's answer to the location question
// and refreshes the pane, where the offer row is replaced by their country.
func (m *Model) answerLocationPrompt(allowed bool) tea.Cmd {
	m.provPane.askLoc = false
	consenter, ok := provider.As[provider.LocationConsenter](m.provider)
	if !ok {
		return nil
	}

	place, err := consenter.SetLocationConsent(allowed)
	if err != nil {
		// The answer holds for this run even when it could not be written.
		m.status.Errorf(statusTTLDefault, "Could not save the choice: %s", err)
	}
	switch {
	case !allowed:
		m.status.Show("Location off. Pin countries with f in Countries.", statusTTLLong)
	case place == "":
		m.status.Warning("Could not tell which country you are in. Pin countries with f in Countries.", statusTTLLong)
	default:
		m.status.Showf(statusTTLMedium, "Nearby radio: %s", place)
	}

	// The offer row is gone and, on a yes, a country row has taken its place.
	m.provPane.loading = true
	return m.fetchProviderPlaylists()
}

// toggleProviderFavorite toggles favorite status for the current entry in the
// provider list when the provider supports it.
func (m *Model) toggleProviderFavorite() tea.Cmd {
	if m.provPane.loading || m.provPane.cursor < 0 || m.provPane.cursor >= len(m.provPane.lists) || m.selectedProviderListIsBrowseEntry() {
		return nil
	}
	id := m.provPane.lists[m.provPane.cursor].ID
	if sl, ok := provider.As[provider.SectionedList](m.provider); ok {
		if !sl.IsFavoritableID(id) {
			return nil
		}
	}
	if !m.toggleFavorite(m.provider, id) {
		return nil
	}

	m.refreshProviderListsAfterMutation()
	return nil
}

// toggleFavorite shares persistence feedback without decorating item metadata.
// A provider with subscriptions keeps the shows that the user subscribes to.
func (m *Model) toggleFavorite(prov playlist.Provider, id string) bool {
	ft, ok := provider.As[provider.FavoriteToggler](prov)
	if !ok || id == "" {
		return false
	}
	kind, on, off := "Favorite", "Favorited", "Removed"
	if _, ok := provider.As[provider.SubscriptionLister](prov); ok {
		kind, on, off = "Subscription", "Subscribed", "Unsubscribed"
	}
	var restore func() error
	if r, ok := provider.As[provider.FavoriteRestorer](prov); ok {
		restore = r.RestoreFavorite(id)
	}
	added, name, err := ft.ToggleFavorite(id)
	if err != nil {
		m.status.Errorf(statusTTLDefault, "%s save failed: %s", kind, err)
		return false
	}
	switch {
	case added:
		m.status.Showf(statusTTLMedium, "%s: %s", on, name)
	case restore == nil:
		m.status.Showf(statusTTLMedium, "%s: %s", off, name)
	default:
		m.favoriteUndo = &favoriteUndo{prov, id, name, restore, m.favoriteUndo}
		m.status.Showf(statusTTLMedium, undoKeyHint+" %s: %s", off, name)
	}
	return true
}

// favoriteLabel names the f key for the item id of prov. label is its name for
// a favorite. A provider with subscriptions has a name for each state of a show.
func favoriteLabel(prov playlist.Provider, id, label string) string {
	sl, ok := provider.As[provider.SubscriptionLister](prov)
	if !ok {
		return label
	}
	for _, show := range sl.Subscriptions() {
		// A row of the provider list has its section before the show ID.
		if id == show.ID || strings.HasSuffix(id, ":"+show.ID) {
			return "Unsubscribe"
		}
	}
	return "Subscribe"
}

// undoFavorite brings back the favorite that f removed last from the list of a
// source.
func (m *Model) undoFavorite() tea.Cmd {
	undo := m.favoriteUndo
	if err := undo.restore(); err != nil {
		m.status.Errorf(statusTTLDefault, "Undo failed: %s", err)
		return nil
	}
	m.favoriteUndo = undo.previous
	m.status.Showf(statusTTLMedium, "Restored: %s", undo.name)
	if m.isActiveProvider(undo.prov.Name()) {
		m.provPane.returnID = undo.id
		m.refreshProviderListsAfterMutation()
	}
	return nil
}

// playlistStarAction keeps the key handler and its help scoped to the same
// selection. A directory radio station outside saved playlists keeps its
// station favorite. Every other track toggles the ♥ favorite.
type playlistStarAction uint8

const (
	starUnavailable playlistStarAction = iota
	starFavorite
	starRadioFavorite
)

func (m Model) selectedPlaylistStarAction() playlistStarAction {
	if m.playlist == nil || m.focus != focusPlaylist || m.plCursor < 0 || m.plCursor >= m.playlist.Len() {
		return starUnavailable
	}
	track, _ := m.playlist.Track(m.plCursor)
	if m.isFavoriteStationTrack(track, m.loadedPlaylist != "") {
		return starRadioFavorite
	}
	if m.favStore != nil {
		return starFavorite
	}
	return starUnavailable
}

// isFavoriteStationTrack reports whether track uses the local station
// favorites store. savedPlaylist is true for a row of a loaded saved playlist.
// It is the rule of trackFavorited.
func (m Model) isFavoriteStationTrack(track playlist.Track, savedPlaylist bool) bool {
	if savedPlaylist || m.radioFavorites == nil {
		return false
	}
	return m.radioFavorites.IsStationTrack(track)
}

// savedPlaylistRow reports whether track is a row of a loaded saved playlist.
// It matches rows by path. IPC clients send a track that can come from the
// queue or from a provider list, and only a queue row uses the saved rule.
func (m Model) savedPlaylistRow(track playlist.Track) bool {
	if m.loadedPlaylist == "" || m.playlist == nil {
		return false
	}
	for _, row := range m.playlist.Tracks() {
		if row.Path == track.Path {
			return true
		}
	}
	return false
}

func (m *Model) togglePlaylistStar() tea.Cmd {
	if m.selectedPlaylistStarAction() == starUnavailable {
		return nil
	}
	track, _ := m.playlist.Track(m.plCursor)
	cmd, err := m.togglePlaylistTrackFavorite(track, m.loadedPlaylist != "")
	if err != nil {
		m.status.Errorf(statusTTLDefault, "Favorite failed: %s", err)
		return nil
	}
	return cmd
}

// togglePlaylistTrackFavorite toggles the ♥ of track in the store that the ♥
// marker reads. savedPlaylist is true for a row of a loaded saved playlist. A
// directory radio station outside a saved playlist toggles its station
// favorite. Every other track toggles the favorites store. The f key and the
// IPC method track.favorite use it.
func (m *Model) togglePlaylistTrackFavorite(track playlist.Track, savedPlaylist bool) (tea.Cmd, error) {
	if !m.isFavoriteStationTrack(track, savedPlaylist) {
		return m.toggleTrackFavorite(track)
	}
	added, name, err := m.radioFavorites.ToggleTrack(track)
	if err != nil {
		return nil, err
	}
	m.favGen++
	if added {
		m.status.Showf(statusTTLMedium, "Favorited station: %s", name)
	} else {
		m.status.Showf(statusTTLMedium, "Removed station: %s", name)
	}
	// Only the displayed Radio pane needs refreshing. Switching back from
	// another provider fetches its list normally; never replace that provider's
	// list with Radio's results.
	if m.activeProviderKey() == providerKeyRadio {
		m.refreshProviderListsAfterMutation()
	}
	return nil, nil
}

// playlistTrackFavorited reports whether a playback row shows the ♥ marker.
// It uses the same rule as selectedPlaylistStarAction, so the marker always
// shows the state that f toggles. The render path calls it, so it must not do
// I/O.
func (m Model) playlistTrackFavorited(track playlist.Track) bool {
	return trackFavorited(track, m.favSet, m.radioFavorites, m.loadedPlaylist != "")
}

// trackFavoriteLookup returns the ♥ rule as a function that is safe to call
// from a tea.Cmd. It captures the current favSet, which refreshFavSet
// replaces and never changes in place. Set playback for rows of the playback
// playlist, so a saved playlist uses track favorites as its rows do.
func (m Model) trackFavoriteLookup(playback bool) func(playlist.Track) bool {
	favSet, stations := m.favSet, m.radioFavorites
	saved := playback && m.loadedPlaylist != ""
	return func(track playlist.Track) bool {
		return trackFavorited(track, favSet, stations, saved)
	}
}

// trackFavorited reports the ♥ state of track. A directory radio station
// outside a saved playlist uses its station favorite. Every other track uses
// the favorites store.
func trackFavorited(track playlist.Track, favSet map[string]struct{}, stations provider.StationFavoriteStore, savedPlaylist bool) bool {
	if !savedPlaylist && stations != nil && stations.IsStationTrack(track) {
		return stations.ContainsTrack(track)
	}
	_, ok := favSet[track.Path]
	return ok
}
