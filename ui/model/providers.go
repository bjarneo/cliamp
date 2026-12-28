package model

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/provider"
)

// radioListenersTTL is how long fetched listener counts stay fresh. A failed
// fetch stamps the same time, so an offline start does not retry on every
// pane load; Ctrl+R forces a refresh through refreshActiveProvider.
const radioListenersTTL = 5 * time.Minute

// resetProviderNav resets provider navigation and search state to the top.
func (m *Model) resetProviderNav() {
	nextRequest(&m.requests.provider)
	m.closeChatPicker()
	m.nextTracksRequest()
	nextRequest(&m.requests.auth)
	nextRequest(&m.requests.catalog)
	m.provPane.cursor = 0
	m.provPane.scroll = 0
	m.provPane.loading = true
	m.provSearch.active = false
	m.provSearch.loading = false
	m.provSearch.query = ""
	m.provSearch.results = nil
	m.provSearch.cursor = 0
	m.provSearch.scroll = 0
}

// StartInProvider configures the model to begin in the provider browse view.
// Call this from main when no CLI tracks or pending URLs were given.
func (m *Model) StartInProvider() {
	if m.provider != nil {
		m.focus = focusProvider
		m.resetProviderNav()
		_, m.openDefaultProviderOnce = provider.As[provider.DefaultBrowseModeProvider](m.provider)
		m.ensureLocalManager()
		m.showCachedProviderLists()
		m.recomputeLayout()
	}
}

// switchProvider sets the active provider by pill index and fetches its playlists.
func (m *Model) switchProvider(idx int) tea.Cmd {
	if idx < 0 || idx >= len(m.providers) {
		return nil
	}
	if m.providers[idx].Key == providerKeyRadio {
		// Keep the source that Radio was opened from, for the R toggle.
		if m.provider != nil && m.provPillIdx >= 0 && m.provPillIdx < len(m.providers) &&
			m.provPillIdx != idx && m.providers[m.provPillIdx].Key != providerKeyRadio {
			m.ensureRuntime().radioReturn = m.provPillIdx + 1
		}
	} else if m.rt != nil {
		m.rt.radioReturn = 0
	}
	pane := &m.provPane
	if !pane.picking && !m.providerCatalogSearching() && pane.cursor >= 0 && pane.cursor < len(pane.lists) {
		if pane.places == nil {
			pane.places = make(map[string]string)
		}
		pane.places[providerName(m.provider)] = pane.lists[pane.cursor].ID
	}
	m.provPillIdx = idx
	m.provider = m.providers[idx].Provider
	if failed, ok := m.err.(*loadError); ok && failed.provider != "" {
		m.err = nil // The list that did not open is not on screen now.
	}
	pane.returnID = pane.places[providerName(m.provider)]
	m.provPane.setLists(nil)
	m.provPane.signIn = false
	m.provPane.authURL = ""
	m.catalogBatch = catalogBatchState{}
	m.activeProviderPlaylistID = ""
	m.resetProviderNav()
	m.focus = focusProvider
	// The Local source shows the playlist manager instead of the old
	// read-only provider pane list.
	m.ensureLocalManager()
	m.showCachedProviderLists()
	listsCmd := m.fetchProviderPlaylists()
	if _, ok := provider.As[provider.DefaultBrowseModeProvider](m.provider); ok {
		return tea.Batch(listsCmd, m.openDefaultProviderBrowser())
	}
	return listsCmd
}

// fetchProviderPlaylists reloads the rows of the provider pane. A headless
// Model has no pane, so it skips the provider call.
func (m *Model) fetchProviderPlaylists() tea.Cmd {
	if m.provider == nil || m.headless {
		return nil
	}
	gen, ctx := nextRequest(&m.requests.provider), m.listsContext()
	if _, ok := provider.As[provider.LocalPlaylistProjector](m.provider); ok {
		return m.refreshRadioLists()
	}
	return fetchPlaylistsCmd(ctx, m.provider, gen)
}

// listsContext returns the context for a load of the rows of the pane. It ends
// the load before it, because a list of a plugin holds up the next track.
func (m *Model) listsContext() context.Context {
	return m.ensureRuntime().listsCancel.newContext()
}

// SetRadioListenersCachePath makes the last fetched listener counts persist
// at path, so the next start can paint them before the live refresh arrives.
// The cache carries counts only: radioListenersAt stays zero, so the channel
// list still refreshes them in the background.
func (m *Model) SetRadioListenersCachePath(path string) {
	m.ensureRuntime().radioListenersCache = path
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var cache radioListenersCache
	if json.Unmarshal(data, &cache) != nil || len(cache.Counts) == 0 {
		return
	}
	counts := make(map[string]int, len(cache.Counts))
	for id, n := range cache.Counts {
		if id != "" && n >= 0 {
			counts[id] = n
		}
	}
	if len(counts) > 0 {
		m.radioListeners = counts
	}
}

type radioListenersCache struct {
	Counts map[string]int `json:"counts"`
}

func (m *Model) saveRadioListeners() {
	if m.rt == nil || m.rt.radioListenersCache == "" || m.radioListeners == nil {
		return
	}
	data, err := json.Marshal(radioListenersCache{Counts: m.radioListeners})
	if err != nil {
		return
	}
	_ = fileutil.WriteFileAtomic(m.rt.radioListenersCache, data, 0o600)
}

// maybeFetchRadioListeners starts one listener-counts fetch for the cliamp
// radio channel rows when the cache is missing or stale. It returns nil for
// every other provider, in headless mode, and while fresh, so failures stay
// silent and rows simply show no counts.
func (m *Model) maybeFetchRadioListeners() tea.Cmd {
	if m.headless {
		return nil
	}
	lc, ok := provider.As[provider.ListenerCounter](m.provider)
	if !ok {
		return nil
	}
	if time.Since(m.radioListenersAt) < radioListenersTTL {
		return nil
	}
	return fetchRadioListenersCmd(lc, nextRequest(&m.requests.radioListeners))
}

// refreshRadioLists projects local Radio state on the Update owner. Only
// directory loading is asynchronous; row snapshots never cross that boundary.
func (m *Model) refreshRadioLists() tea.Cmd {
	m.provPane.loading = m.provSearch.loading
	if err := m.refreshProviderListsNow(); err != nil {
		m.err = err
		return nil
	}
	return m.startCatalogLoading()
}

// refreshProviderListsNow is only used for providers whose current rows are
// already available locally (or after an asynchronous load has completed).
func (m *Model) refreshProviderListsNow() error {
	lists, err := m.provider.Playlists()
	if err != nil {
		return err
	}
	m.replaceProviderLists(lists)
	return nil
}

// refreshProviderListsAfterMutation updates local rows without starting directory
// work or disturbing an in-flight track load. Pending list refreshes are stale.
func (m *Model) refreshProviderListsAfterMutation() {
	nextRequest(&m.requests.provider)
	if err := m.refreshProviderListsNow(); err != nil {
		m.err = err
	}
}

func (m *Model) startCatalogLoading() tea.Cmd {
	if cs, ok := provider.As[provider.CatalogSearcher](m.provider); ok && cs.IsSearching() {
		return nil
	}
	if loader, ok := provider.As[provider.CatalogLoader](m.provider); ok && !m.catalogBatch.loading && !m.catalogBatch.done && !m.provSearch.active && !m.provSearch.loading {
		m.catalogBatch.loading = true
		return m.fetchCatalogBatch(loader)
	}
	return nil
}

// replaceProviderLists keeps the selected entry across list refreshes, where
// inserting favorites or other rows can change its numeric position.
func (m *Model) replaceProviderLists(lists []playlist.PlaylistInfo) {
	selectedID := ""
	if m.provPane.cursor >= 0 && m.provPane.cursor < len(m.provPane.lists) {
		selectedID = m.provPane.lists[m.provPane.cursor].ID
	}
	m.provPane.setLists(providerListsWithBrowse(m.provider, lists))
	if m.provPane.returnID != "" && len(m.provPane.lists) > 0 {
		selectedID = m.provPane.returnID
		m.provPane.returnID = ""
	}
	m.provPane.cursor = max(0, min(m.provPane.cursor, len(m.provPane.lists)-1))
	if selectedID != "" {
		for i, item := range m.provPane.lists {
			if item.ID == selectedID {
				m.provPane.cursor = i
				break
			}
		}
	}
	m.providerMaybeAdjustScroll()
	if m.provSearch.active {
		if _, searchable := provider.As[provider.CatalogSearcher](m.provider); !searchable {
			m.updateProvSearch()
			m.provSearchMaybeAdjustScroll()
		}
	}
}

// refreshPaneAfterLocalWrite re-pulls Playlists() into the provider pane after
// a local playlist mutation, but only when Local is the active provider: a
// remote provider's pane must not receive an unrelated fetch (or surface an
// unrelated fetch error) because of a local write.
func (m *Model) refreshPaneAfterLocalWrite() tea.Cmd {
	if m.activeProviderKey() != providerKeyLocal {
		return nil
	}
	return m.fetchProviderPlaylists()
}

// retireTracksPaging drops any in-flight paged load. A wholesale playlist
// replacement makes its later pages stale: they would otherwise still pass
// the generation guard and append onto the list loaded here. A paged list
// that still opens goes too, and the pane is free for the next list. The error
// of a failed load belongs to the replaced queue.
func (m *Model) retireTracksPaging() {
	nextRequest(&m.requests.pages)
	m.ensureRuntime().pagesCancel.cancelActive()
	m.tracksPaging = false
	m.clearLoadError()
	if _, paged := provider.As[provider.TrackPager](m.provider); paged && m.provPane.opening != "" {
		m.nextTracksRequest()
		m.provPane.loading = false
	}
}

// nextTracksRequest makes the list that opens in the pane stale and cancels
// it. A long list of a plugin can load for minutes, and it holds up the next
// call. The later pages of the list in the queue still arrive.
func (m *Model) nextTracksRequest() uint64 {
	m.ensureRuntime().tracksCancel.cancelActive()
	m.provPane.opening = ""
	return nextRequest(&m.requests.tracks)
}

// leaveOpeningList ends the load of the list that opens in the pane. The queue
// keeps the list that it has.
func (m *Model) leaveOpeningList() {
	opened := m.provPane.opening
	if opened == "" {
		return
	}
	m.nextTracksRequest()
	m.provPane.loading = false
	m.keepOpenList(opened)
	m.status.Show("Stopped the playlist load.", statusTTLShort)
}

// keepOpenList marks the list that the queue still has, because the tracks of
// the list opened did not load.
func (m *Model) keepOpenList(opened string) {
	if m.activeProviderPlaylistID == opened {
		m.activeProviderPlaylistID = m.ensureRuntime().openList
	}
}

func (m *Model) fetchProviderTracks(playlistID string) tea.Cmd {
	if m.provider == nil {
		return nil
	}
	m.clearLoadError()
	if m.provPane.opening == "" || m.provPane.opening != m.activeProviderPlaylistID {
		// No list opens, or a new queue replaced the old list since then.
		m.ensureRuntime().openList = m.activeProviderPlaylistID
	}
	gen := m.nextTracksRequest()
	m.provPane.opening, m.activeProviderPlaylistID = playlistID, playlistID
	ctx := m.ensureRuntime().tracksCancel.newContext()
	if pager, ok := provider.As[provider.TrackPager](m.provider); ok {
		return fetchTracksPageCmd(ctx, pager, m.provider.Name(), playlistID, 0, gen)
	}
	return fetchTracksCmd(ctx, m.provider, playlistID, gen)
}

// canOpenProviderList reports whether Enter can open the list at index. While
// the tracks of a list load, another list can take its place.
func (m *Model) canOpenProviderList(index int) bool {
	pane := &m.provPane
	return index >= 0 && index < len(pane.lists) &&
		(!pane.loading || pane.opening != "" && pane.opening != pane.lists[index].ID)
}

// refreshesInPlace reports whether the active provider keeps the ID of the
// open provider playlist valid across Refresh, such as the Yandex "Моя волна"
// session. A radio catalog ID does not stay valid: Refresh drops the catalog.
func (m *Model) refreshesInPlace() bool {
	id := m.activeProviderPlaylistID
	pr, ok := provider.As[playlist.RefreshablePlaylist](m.provider)
	return ok && id != "" && pr.CanRefreshPlaylist(id)
}

// refreshActiveProvider drops the cached data of the active provider and
// reloads it. It reopens the open provider playlist when refreshesInPlace
// allows it. Otherwise it reloads the playlist list, or with tracksOnly it
// reloads nothing. It does nothing while the provider loads.
func (m *Model) refreshActiveProvider(tracksOnly bool) tea.Cmd {
	if m.provider == nil || m.provPane.loading {
		return nil
	}
	inPlace := m.refreshesInPlace()
	if tracksOnly && !inPlace {
		return nil
	}
	if m.retryableLoad() != nil {
		m.err = nil
	}
	if r, ok := provider.As[playlist.Refresher](m.provider); ok {
		r.Refresh()
	}
	m.resetPaneCaches()
	m.status.Activityf(statusTTLShort, "Refreshing %s…", m.provider.Name())
	if inPlace {
		return m.fetchProviderTracks(m.activeProviderPlaylistID)
	}
	m.activeProviderPlaylistID = ""
	return m.fetchProviderPlaylists()
}

// resetPaneCaches forgets what the pane loaded from the active provider,
// before the pane loads again.
func (m *Model) resetPaneCaches() {
	m.clearArtworkCache()
	nextRequest(&m.requests.catalog)
	m.catalogBatch = catalogBatchState{}
	m.provPane.loading = true
	// A manual refresh also refreshes the listener counts: the next lists
	// arrival finds a stale cache and refetches.
	m.radioListenersAt = time.Time{}
}

// ipcRefreshProvider drops the cached data of a provider, as Ctrl+R does, and
// reads its playlists again. The call fails with the error of the server, so
// the caller learns that the server still refuses the password. The queue
// stays as it is.
func (m *Model) ipcRefreshProvider(j ipcJob, entry provider.Entry) tea.Cmd {
	refresher, ok := provider.As[playlist.Refresher](entry.Provider)
	if !ok {
		j.fail(unsupported(entry, "a refresh"))
		return nil
	}
	return ipcApply(j, func(ctx context.Context) (int, error) {
		refresher.Refresh()
		lists, err := loadPlaylists(ctx, entry.Provider)
		if len(lists) > 0 {
			// The provider listed a part of its playlists. The warning of
			// provider.playlists has the reason.
			err = nil
		}
		return len(lists), err
	}, func(m *Model, total int, err error) tea.Cmd {
		var cmd tea.Cmd
		// The pane shows the new rows. As with Ctrl+R, a pane that loads, waits
		// for a sign-in or shows the chat picker goes on.
		if !m.headless && !m.provPane.loading && !m.provPane.picking && m.isActiveProvider(entry.Provider.Name()) {
			m.resetPaneCaches()
			cmd = m.fetchProviderPlaylists()
		}
		if err != nil {
			j.fail(failed(err))
			return cmd
		}
		j.finish(ipc.RefreshResult{Total: total}, nil)
		return cmd
	})
}

// applyTracksResume positions the cursor on the in-progress track and arms the
// seek when the provider reported a stored listening position.
func (m *Model) applyTracksResume(msg tracksLoadedMsg) {
	if msg.resumeOffset <= 0 || msg.resumeIdx < 0 || msg.resumeIdx >= len(msg.tracks) {
		if m.resume.path != "" && !tracksContainPath(msg.tracks, m.resume.path) {
			m.resume.path = ""
			m.resume.secs = 0
		}
		return
	}
	m.plCursor = msg.resumeIdx
	m.resume.path = msg.tracks[msg.resumeIdx].Path
	m.resume.secs = int(msg.resumeOffset.Seconds())
}

// tracksContainPath reports whether any track in tracks has the given path.
func tracksContainPath(tracks []playlist.Track, path string) bool {
	for _, t := range tracks {
		if t.Path == path {
			return true
		}
	}
	return false
}

// replacePlayerPlaylist installs a provider result in the main playlist while
// preserving detached playback semantics used by provider-list selection.
func (m *Model) replacePlayerPlaylist(tracks []playlist.Track, from queueOrigin) {
	m.replacePlayerPlaylistAt(tracks, 0, from)
}

// replacePlayerPlaylistAt is replacePlayerPlaylist with the queue positioned on
// track start.
func (m *Model) replacePlayerPlaylistAt(tracks []playlist.Track, start int, from queueOrigin) {
	if m.player.IsPlaying() || m.playingTrackActive && m.startPending() {
		m.detachPlaybackTrack()
		m.clearPreload()
	} else {
		m.stopPlayback()
		m.clearPreload()
	}
	m.replacePlaylistAt(tracks, start, from)
	m.plCursor = start
	m.plScroll = 0
	m.focus = focusPlaylist
	m.applyHeightMode()
	m.adjustScroll()
}

func (m Model) isActiveProvider(name string) bool {
	return m.provider != nil && m.provider.Name() == name
}

// resetSourceControl makes the source control name the active provider again,
// after the user chose another one but did not open it.
func (m *Model) resetSourceControl() {
	active := func(e provider.Entry) bool { return m.isActiveProvider(providerName(e.Provider)) }
	if i := slices.IndexFunc(m.providers, active); i >= 0 && !active(m.providers[m.provPillIdx]) {
		m.provPillIdx = i
	}
}

// uriSource returns the name of the source that a track URI names, or "". The
// URI starts with the key of its source, as spotify:track:1 does. A plugin URI
// holds the key as its host, as plugin://qobuz/1 does. Unlike trackSource, it
// makes no guess for other tracks.
func (m *Model) uriSource(uri string) string {
	key, rest, _ := strings.Cut(uri, ":")
	if key == "plugin" || strings.HasPrefix(key, "plugin+") {
		key, _, _ = strings.Cut(strings.TrimPrefix(rest, "//"), "/")
	}
	for _, e := range m.providers {
		if e.Key == key {
			return providerName(e.Provider)
		}
	}
	return ""
}

// Provider keys of the sources that have their own UI rules. buildProviders
// in the main package registers the providers under these keys.
const (
	providerKeyLocal = "local"
	providerKeyRadio = "radio"
)

// activeProviderKey returns the config key of the active provider pill, such
// as providerKeyLocal. A display name can change, so the special rules for a
// source check this key. It returns "" when no provider is active.
func (m Model) activeProviderKey() string {
	if m.provider == nil || m.provPillIdx < 0 || m.provPillIdx >= len(m.providers) {
		return ""
	}
	return m.providers[m.provPillIdx].Key
}

func (m Model) isCurrentNavRequest(gen uint64) bool {
	return m.navBrowser.visible && gen == m.requests.nav
}

func (m Model) isCurrentSearchOverlayProvider(providerName string) bool {
	return m.searchOverlay.visible &&
		m.searchOverlay.prov != nil &&
		m.searchOverlay.prov.Name() == providerName
}

func (m Model) isCurrentSearchOverlayRequest(gen uint64, providerName string) bool {
	return m.isCurrentSearchOverlayProvider(providerName) && gen == m.requests.searchOverlay
}

func (m Model) isCurrentSearchOverlayListRequest(gen uint64, providerName string) bool {
	return m.searchOverlay.screen == searchOverlayResults &&
		m.isCurrentSearchOverlayProvider(providerName) &&
		gen == m.requests.searchOverlayLists
}

func (m Model) isCurrentSearchOverlayMutation(gen uint64, providerName string) bool {
	return m.isCurrentSearchOverlayProvider(providerName) && gen == m.requests.searchOverlayMutation
}

func (m *Model) fetchCatalogBatch(loader provider.CatalogLoader) tea.Cmd {
	if m.provider == nil {
		return nil
	}
	return fetchCatalogBatchCmd(loader, m.catalogBatch.offset, catalogBatchSize, m.provider.Name(), nextRequest(&m.requests.catalog))
}

// quickSwitchProvider closes any browser overlays and jumps to the provider
// matched by key. It takes every key of providerKeyForShortcut, N included.
// ok is false when key is no shortcut. A shortcut of a provider that is not
// configured leaves the overlays alone: there is nowhere to land, so only
// the setup hint applies.
func (m *Model) quickSwitchProvider(key string) (cmd tea.Cmd, ok bool) {
	provKey := m.shortcutProviderKey(key)
	if provKey == "" {
		return nil, false
	}
	if !m.hasProvider(provKey) {
		return m.switchToProvider(provKey), true
	}
	// Close any open overlays so the user lands on the provider pane.
	m.cancelNavRequests()
	m.navBrowser.visible = false
	m.plManager.visible = false
	m.fileBrowser.visible = false
	return m.switchToProvider(provKey), true
}

// providerShortcut switches to the provider that a Shift+letter shortcut
// names. The playlist and the provider pane use N to browse, so N is no
// shortcut there. ok is false when key is no shortcut.
func (m *Model) providerShortcut(key string) (cmd tea.Cmd, ok bool) {
	if key == "N" {
		return nil, false
	}
	provKey := m.shortcutProviderKey(key)
	if provKey == "" {
		return nil, false
	}
	return m.switchToProvider(provKey), true
}

// youTubeProviderKeys lists the YouTube providers in the order that Y opens
// them.
var youTubeProviderKeys = []string{"yt", "youtube", "ytmusic"}

// shortcutProviderKey returns the config key of the provider that the
// Shift+letter key opens, or "" when key is no shortcut. Y opens the next
// registered YouTube provider when a YouTube provider is active, and the
// first one otherwise. With no YouTube provider registered, Y names yt, so
// the setup hint shows.
func (m Model) shortcutProviderKey(key string) string {
	provKey := providerKeyForShortcut(key)
	if provKey != youTubeProviderKeys[0] {
		return provKey
	}
	var registered []string
	for _, k := range youTubeProviderKeys {
		if m.hasProvider(k) {
			registered = append(registered, k)
		}
	}
	if len(registered) == 0 {
		return provKey
	}
	// Index is -1 when no YouTube provider is active: Y opens the first.
	i := slices.Index(registered, m.activeProviderKey())
	return registered[(i+1)%len(registered)]
}

// providerKeyForShortcut maps the Shift+letter provider shortcuts to the
// config key used by switchToProvider, or "" when the key is unrelated.
func providerKeyForShortcut(key string) string {
	switch key {
	case "S":
		return "spotify"
	case "N":
		return "navidrome"
	case "P":
		return "plex"
	case "J":
		return "jellyfin"
	case "E":
		return "emby"
	case "B":
		return "audiobookshelf"
	case "Y":
		return "yt"
	case "C":
		return "soundcloud"
	case "X":
		return "mixcloud"
	case "M":
		return "netease"
	case "Q":
		return "qobuz"
	case "T":
		return "tidal"
	case "I":
		return "ibroadcast"
	case "K":
		return "bandcamp"
	case "U":
		return "telegram"
	case "L":
		return "local"
	case "R":
		return "radio"
	case "O":
		return "podcast"
	}
	return ""
}

// switchToProvider finds a provider by config key and switches to it.
// R toggles: while Radio is active it returns to the source Radio was opened
// from. Returns nil if the provider is not configured, leaving a status hint
// so a Shift+letter shortcut never dies silently on a fresh config.
func (m *Model) switchToProvider(key string) tea.Cmd {
	if key == providerKeyRadio && m.activeProviderKey() == providerKeyRadio {
		if i := m.radioReturnIdx() - 1; i >= 0 && i < len(m.providers) && m.providers[i].Key != providerKeyRadio {
			return m.switchProvider(i)
		}
		if m.rt != nil {
			m.rt.radioReturn = 0
		}
		return nil
	}
	for i, pe := range m.providers {
		if pe.Key == key {
			return m.switchProvider(i)
		}
	}
	m.warnMissingProvider(key)
	return nil
}

// radioReturnIdx returns the 1-based pill index to return to from Radio, or 0.
func (m Model) radioReturnIdx() int {
	if m.rt == nil {
		return 0
	}
	return m.rt.radioReturn
}

// hasProvider reports whether a provider with the config key registered.
func (m Model) hasProvider(key string) bool {
	for _, pe := range m.providers {
		if pe.Key == key {
			return true
		}
	}
	return false
}

// warnMissingProvider shows the next step for a provider that did not register.
// The status line clears after a few seconds, so cliamp.log keeps the text.
func (m *Model) warnMissingProvider(key string) {
	hint := m.missingProviderHint(key)
	applog.Warn("provider %q: %s", key, hint)
	m.status.Warning(hint, statusTTLLong)
}

// missingProviderHint names the next step for a provider that did not
// register. A provider shortcut and a default provider that name it show the
// hint. An installed plugin that does not run needs no install.
func (m Model) missingProviderHint(key string) string {
	hint := m.pluginMgr.StartHint(key)
	if hint == "" && slices.Contains(youTubeProviderKeys, key) {
		hint = m.pluginMgr.StartHint("ytmusic") // the module of the 3 views
	}
	if hint != "" {
		return hint
	}
	return unconfiguredProviderHint(key)
}

// unconfiguredProviderHint names the setup step for a provider with no plugin
// or with no account, for example on a fresh config. The install command comes
// first, because a narrow terminal cuts the end of the text.
func unconfiguredProviderHint(key string) string {
	if p, ok := plugin.FindProviderPlugin(key); ok {
		if p.ID == "ytmusic" {
			return p.InstallHint() + " YouTube not configured. It also needs yt-dlp."
		}
		return p.InstallHint() + " " + p.Name + " not configured."
	}
	switch key {
	case "spotify":
		return "Spotify not configured — run `cliamp setup` to sign in"
	case "local":
		return "Local source unavailable"
	default:
		return "Provider not configured — run `cliamp setup`"
	}
}

type browseEntryGroup struct {
	afterID       string
	afterSection  string
	beforeSection string
	section       string
	lists         []playlist.PlaylistInfo
}

// providerListsWithBrowse adds UI-only hierarchical browse routes to a
// provider's playable playlist list. Keeping these routes out of Playlists()
// means IPC and other playlist consumers never mistake them for audio lists.
func providerListsWithBrowse(prov playlist.Provider, lists []playlist.PlaylistInfo) []playlist.PlaylistInfo {
	if cs, ok := provider.As[provider.CatalogSearcher](prov); ok && cs.IsSearching() {
		return lists
	}
	entries, ok := provider.As[provider.BrowseEntryProvider](prov)
	if !ok {
		return lists
	}
	groups := groupBrowseEntries(entries.BrowseEntries(), lists)
	if len(groups) == 0 {
		return lists
	}
	return spliceBrowseGroups(lists, groups)
}

// groupBrowseEntries removes invalid and duplicate shortcuts, then combines
// adjacent entries that share placement and section metadata.
func groupBrowseEntries(entries []provider.BrowseEntry, lists []playlist.PlaylistInfo) []browseEntryGroup {
	existing := make(map[string]struct{}, len(lists))
	for _, item := range lists {
		existing[item.ID] = struct{}{}
	}
	groups := make([]browseEntryGroup, 0, len(entries))
	for _, entry := range entries {
		if entry.ID == "" || entry.Name == "" {
			continue
		}
		if _, duplicate := existing[entry.ID]; duplicate {
			continue
		}
		existing[entry.ID] = struct{}{}
		item := playlist.PlaylistInfo{ID: entry.ID, Name: entry.Name, Section: entry.Section}
		last := len(groups) - 1
		if last >= 0 &&
			groups[last].afterID == entry.AfterID &&
			groups[last].afterSection == entry.AfterSection &&
			groups[last].beforeSection == entry.BeforeSection &&
			groups[last].section == entry.Section {
			groups[last].lists = append(groups[last].lists, item)
		} else {
			groups = append(groups, browseEntryGroup{
				afterID:       entry.AfterID,
				afterSection:  entry.AfterSection,
				beforeSection: entry.BeforeSection,
				section:       entry.Section,
				lists:         []playlist.PlaylistInfo{item},
			})
		}
	}
	return groups
}

// spliceBrowseGroups resolves exact-item and section fallback anchors, omits
// extensions of missing sections, and prepends otherwise unanchored groups.
func spliceBrowseGroups(lists []playlist.PlaylistInfo, groups []browseEntryGroup) []playlist.PlaylistInfo {
	itemIndex := make(map[string]int, len(lists))
	firstSectionIndex := make(map[string]int, len(lists))
	lastSectionIndex := make(map[string]int, len(lists))
	for i, item := range lists {
		itemIndex[item.ID] = i
		if _, seen := firstSectionIndex[item.Section]; !seen {
			firstSectionIndex[item.Section] = i
		}
		lastSectionIndex[item.Section] = i
	}
	entryCount := 0
	for _, group := range groups {
		entryCount += len(group.lists)
	}
	prepend := make([]playlist.PlaylistInfo, 0, entryCount)
	groupsBefore := make(map[int][]browseEntryGroup, len(groups))
	groupsAfter := make(map[int][]browseEntryGroup, len(groups))
	for _, group := range groups {
		anchor := -1
		if group.afterID != "" {
			if index, found := itemIndex[group.afterID]; found {
				anchor = index
			}
		}
		if anchor < 0 && group.afterSection != "" {
			if index, found := lastSectionIndex[group.afterSection]; found {
				anchor = index
			}
		}
		if anchor >= 0 {
			groupsAfter[anchor] = append(groupsAfter[anchor], group)
			continue
		}
		if group.beforeSection != "" {
			if index, found := firstSectionIndex[group.beforeSection]; found {
				groupsBefore[index] = append(groupsBefore[index], group)
				continue
			}
		}
		if group.afterSection != "" && group.section == group.afterSection {
			continue
		}
		if group.beforeSection != "" && group.section == group.beforeSection {
			continue
		}
		prepend = append(prepend, group.lists...)
	}
	out := make([]playlist.PlaylistInfo, 0, len(lists)+entryCount)
	out = append(out, prepend...)
	for i, item := range lists {
		for _, group := range groupsBefore[i] {
			out = append(out, group.lists...)
		}
		out = append(out, item)
		for _, group := range groupsAfter[i] {
			out = append(out, group.lists...)
		}
	}
	return out
}

func providerBrowseEntryForID(prov playlist.Provider, id string) (provider.BrowseEntry, bool) {
	entries, ok := provider.As[provider.BrowseEntryProvider](prov)
	if !ok {
		return provider.BrowseEntry{}, false
	}
	for _, entry := range entries.BrowseEntries() {
		if entry.ID == id {
			return entry, true
		}
	}
	return provider.BrowseEntry{}, false
}

func providerBrowseEntryForMode(prov playlist.Provider, mode provider.BrowseMode) (provider.BrowseEntry, bool) {
	entries, ok := provider.As[provider.BrowseEntryProvider](prov)
	if !ok {
		return provider.BrowseEntry{}, false
	}
	for _, entry := range entries.BrowseEntries() {
		if entry.Mode == mode {
			return entry, true
		}
	}
	return provider.BrowseEntry{}, false
}

func (m Model) selectedProviderListIsBrowseEntry() bool {
	if m.provPane.cursor < 0 || m.provPane.cursor >= len(m.provPane.lists) {
		return false
	}
	_, ok := providerBrowseEntryForID(m.provider, m.provPane.lists[m.provPane.cursor].ID)
	return ok
}

// openProviderList activates either a playable provider list or a UI-only
// hierarchical browse entry contributed by the provider.
func (m *Model) openProviderList(index int) tea.Cmd {
	if index < 0 || index >= len(m.provPane.lists) || m.provider == nil {
		return nil
	}
	item := m.provPane.lists[index]
	// The location offer is a question, not a list. Selecting it raises the
	// question; nothing about the listener's location is worked out until they
	// answer it.
	if consenter, ok := provider.As[provider.LocationConsenter](m.provider); ok {
		if id := consenter.LocationConsentID(); id != "" && id == item.ID {
			m.provPane.askLoc = true
			return nil
		}
	}
	if entry, ok := providerBrowseEntryForID(m.provider, item.ID); ok {
		if m.provPane.opening != "" {
			// The browser takes the place of the list that loads.
			m.nextTracksRequest()
			m.tracksPaging = false
			m.provPane.loading = false
		}
		m.activeProviderPlaylistID = ""
		cmd := m.openNavBrowserEntry(m.provider, entry)
		if m.navBrowser.visible {
			m.navBrowser.fromProvList = true
		}
		return cmd
	}
	m.provPane.loading = true
	cmd := m.fetchProviderTracks(item.ID)
	if opener, ok := provider.As[provider.ImmediateListOpener](m.provider); ok && opener.OpenListImmediately() {
		// Jump to the playlist immediately and render the feed loading
		// state there, instead of waiting on the channel list for the
		// song list to arrive.
		m.focus = focusPlaylist
		m.applyHeightMode()
		m.adjustScroll()
		m.recomputeLayout()
		m.status.Activityf(statusTTLShort, "Loading %s…", item.Name)
	}
	return cmd
}

// SetPendingURLs stores remote URLs (feeds, M3U) for async resolution after Init.
func (m *Model) SetPendingURLs(urls []string) {
	m.pendingURLs = urls
	m.feedLoading = len(urls) > 0
}

// SetLoadedPlaylist records that the live queue exactly mirrors a local saved
// playlist, allowing path-based write-backs such as bookmarks and removals.
func (m *Model) SetLoadedPlaylist(name string) {
	m.loadedPlaylist = name
	m.playlistSource = ""
}

// renameLoadedPlaylist follows a rename of the local playlist oldName to
// newName, so queue edits and their undo write to the renamed file.
func (m *Model) renameLoadedPlaylist(oldName, newName string) {
	if m.loadedPlaylist != oldName {
		return
	}
	m.loadedPlaylist = newName
	if m.playlistUndo != nil && m.playlistUndo.loaded == oldName {
		m.playlistUndo.loaded = newName
	}
}

// clearLoadedPlaylist records that the queue mirrors no list. The undo of
// the last queue edit goes, because it can write to the list.
func (m *Model) clearLoadedPlaylist() {
	m.loadedPlaylist = ""
	m.playlistSource = ""
	m.playlistUndo = nil
}

// localList returns the name of the saved list that the queue mirrors after a
// load of the list id. Only a list of the local provider counts, so the name is
// never a remote ID. History does not count either, because it is not a file.
func (m *Model) localList(providerName, id string) string {
	if m.localProvider == nil || providerName != m.localProvider.Name() || id == history.PlaylistName {
		return ""
	}
	return id
}

// writableLoadedPlaylist returns the local playlist file that queue edits and
// duration backfills write to, or "" when there is none. loadedPlaylist can
// also name Favorites, which the ♥ rule reads as a saved list. Favorites and
// History are virtual lists with their own stores, so they are never written.
func (m Model) writableLoadedPlaylist() string {
	switch m.loadedPlaylist {
	case favorites.PlaylistName, history.PlaylistName:
		return ""
	}
	return m.loadedPlaylist
}

func (m *Model) openDefaultProviderBrowser() tea.Cmd {
	preferred, ok := provider.As[provider.DefaultBrowseModeProvider](m.provider)
	if !ok {
		return nil
	}
	return m.openNavBrowserAt(m.provider, preferred.DefaultBrowseMode())
}

func providerSupportsBrowse(prov playlist.Provider) bool {
	if prov == nil {
		return false
	}
	if _, ok := provider.As[provider.ArtistBrowser](prov); ok {
		return true
	}
	if _, ok := provider.As[provider.AlbumBrowser](prov); ok {
		return true
	}
	_, ok := provider.As[provider.GenreBrowser](prov)
	return ok
}

// navGenreBrowser returns the route-specific category catalogue when one was
// selected, otherwise the provider's default catalogue. The fallback also
// keeps directly constructed navigation state useful in tests and integrations.
func (m Model) navGenreBrowser() provider.GenreBrowser {
	if m.navBrowser.genreBrowser != nil {
		return m.navBrowser.genreBrowser
	}
	browser, _ := provider.As[provider.GenreBrowser](m.navBrowser.prov)
	return browser
}

// canOpenProviderBrowser keeps help scoped to the active provider or a
// highlighted track with a provider-specific creator jump. Merely registering
// another browsable provider must not advertise its browser in this context.
func (m Model) canOpenProviderBrowser() bool {
	if _, ok := m.selectedTrackArtistBrowserTarget(); ok {
		return true
	}
	return providerSupportsBrowse(m.provider)
}

// openNavBrowser opens the browse menu of prov. A provider with 1 browse mode,
// such as Radio, opens that mode at once, and Esc there closes the browser.
func (m *Model) openNavBrowser(prov playlist.Provider) tea.Cmd {
	m.openNavBrowserWith(prov)
	items := m.navMenuItems()
	if len(items) != 1 {
		return nil
	}
	cmd := m.openNavBrowserAt(prov, items[0].mode)
	m.navBrowser.fromProvList = m.navBrowser.visible
	return cmd
}

// openNavBrowserWith resets and opens the hierarchy for prov at its root menu.
func (m *Model) openNavBrowserWith(prov playlist.Provider) {
	m.cancelNavRequests()
	m.navBrowser.parents = [2]navPlace{}
	m.navBrowser.menuPlace = navPlace{}
	m.navBrowser.prov = prov
	m.navBrowser.genreBrowser, _ = provider.As[provider.GenreBrowser](prov)
	m.navBrowser.visible = true
	m.navBrowser.mode = navBrowseModeMenu
	m.navBrowser.screen = navBrowseScreenList
	m.navBrowser.cursor = 0
	m.navBrowser.scroll = 0
	m.navBrowser.artists = nil
	m.navBrowser.albums = nil
	m.navBrowser.tracks = nil
	m.navBrowser.genres = nil
	m.navBrowser.genreSorts = nil
	m.navBrowser.loading = false
	m.navBrowser.albumLoading = false
	m.navBrowser.albumDone = false
	m.navBrowser.searching = false
	m.navBrowser.search = ""
	m.navBrowser.searchIdx = nil
	m.navBrowser.confirmReplace = false
	m.navBrowser.directTrackJump = false
	m.navBrowser.fromProvList = false
	m.navBrowser.openInPlaylist = false
	m.navBrowser.showAlbumHeaders = false
	m.navBrowser.selArtist = provider.ArtistInfo{}
	m.navBrowser.selAlbum = provider.AlbumInfo{}
	m.navBrowser.selGenre = provider.GenreInfo{}
	m.navBrowser.selGenreSort = provider.SortType{}
	m.navBrowser.genreQuery = ""
	if ab, ok := provider.As[provider.AlbumBrowser](prov); ok {
		m.navBrowser.sortType = ab.DefaultAlbumSort()
	} else {
		m.navBrowser.sortType = ""
	}
}

func (m *Model) navBackFromRoot() {
	m.cancelNavRequests()
	m.navClearSearch()
	if m.navBrowser.fromProvList {
		m.navBrowser.fromProvList = false
		m.navBrowser.visible = false
		return
	}
	m.navBrowser.mode = navBrowseModeMenu
	m.navBrowser.screen = navBrowseScreenList
	m.navBrowser.cursor = m.navBrowser.menuPlace.cursor
	m.navBrowser.scroll = m.navBrowser.menuPlace.scroll
	m.navMaybeAdjustScroll()
}

// openNavBrowserAt opens a provider's hierarchy at a concrete route instead
// of making the user pass through the generic browse-mode menu first.
func (m *Model) openNavBrowserAt(prov playlist.Provider, mode provider.BrowseMode) tea.Cmd {
	openInPlaylist := false
	entryID := ""
	if entry, ok := providerBrowseEntryForMode(prov, mode); ok {
		openInPlaylist = entry.OpenInPlaylist
		entryID = entry.ID
	}
	return m.openNavBrowserRoute(prov, mode, entryID, openInPlaylist)
}

// openNavBrowserEntry opens the exact provider-pane route selected by ID. It
// must not re-resolve by mode because providers may expose multiple entries
// with the same hierarchy and different leaf behavior.
func (m *Model) openNavBrowserEntry(prov playlist.Provider, entry provider.BrowseEntry) tea.Cmd {
	return m.openNavBrowserRoute(prov, entry.Mode, entry.ID, entry.OpenInPlaylist)
}

// openNavBrowserRoute resolves and loads one concrete provider browse route.
func (m *Model) openNavBrowserRoute(prov playlist.Provider, mode provider.BrowseMode, entryID string, openInPlaylist bool) tea.Cmd {
	if restricted, ok := provider.As[provider.BrowseModeProvider](prov); ok && !slices.Contains(restricted.BrowseModes(), mode) {
		return nil
	}
	m.openNavBrowserWith(prov)
	m.navBrowser.openInPlaylist = openInPlaylist
	switch mode {
	case provider.BrowseAlbums:
		browser, ok := provider.As[provider.AlbumBrowser](prov)
		if !ok {
			m.navBrowser.visible = false
			return nil
		}
		m.navBrowser.mode = navBrowseModeByAlbum
		m.navBrowser.albumLoading = true
		b, gen := navRequest(m, browser)
		return fetchNavAlbumListCmd(b, m.navBrowser.sortType, 0, gen)
	case provider.BrowseArtists, provider.BrowseArtistAlbums:
		browser, ok := provider.As[provider.ArtistBrowser](prov)
		if !ok {
			m.navBrowser.visible = false
			return nil
		}
		if mode == provider.BrowseArtistAlbums {
			m.navBrowser.mode = navBrowseModeByArtistAlbum
		} else {
			m.navBrowser.mode = navBrowseModeByArtist
		}
		m.navBrowser.loading = true
		return fetchNavArtistsCmd(navRequest(m, browser))
	case provider.BrowseGenres:
		browser := m.navBrowser.genreBrowser
		if router, ok := provider.As[provider.GenreBrowseRouter](prov); ok && entryID != "" {
			browser = router.GenreBrowserFor(entryID)
		}
		if browser == nil {
			m.navBrowser.visible = false
			return nil
		}
		m.navBrowser.genreBrowser = browser
		m.navBrowser.mode = navBrowseModeByGenre
		m.navBrowser.loading = true
		return fetchNavGenresCmd(navRequest(m, browser))
	default:
		m.navBrowser.visible = false
		return nil
	}
}

type selectedTrackArtistTarget struct {
	prov    playlist.Provider
	browser provider.ArtistBrowser
	artist  provider.ArtistInfo
}

func (m Model) selectedTrackArtistBrowserTarget() (selectedTrackArtistTarget, bool) {
	if m.focus != focusPlaylist || m.playlist == nil {
		return selectedTrackArtistTarget{}, false
	}
	track, ok := m.playlist.Track(m.plCursor)
	if !ok {
		return selectedTrackArtistTarget{}, false
	}
	candidates := make([]playlist.Provider, 0, len(m.providers)+1)
	if m.provider != nil {
		candidates = append(candidates, m.provider)
	}
	for _, entry := range m.providers {
		if entry.Provider != nil {
			candidates = append(candidates, entry.Provider)
		}
	}
	for _, candidate := range candidates {
		resolver, ok := provider.As[provider.TrackArtistResolver](candidate)
		if !ok {
			continue
		}
		artist, ok := resolver.ArtistForTrack(track)
		if !ok {
			continue
		}
		browser, ok := provider.As[provider.ArtistBrowser](candidate)
		if ok {
			return selectedTrackArtistTarget{prov: candidate, browser: browser, artist: artist}, true
		}
	}
	return selectedTrackArtistTarget{}, false
}

// openSelectedTrackArtistBrowser jumps from the highlighted track to its
// artist's album/show categories when one registered provider recognizes it.
func (m *Model) openSelectedTrackArtistBrowser() (tea.Cmd, bool) {
	target, ok := m.selectedTrackArtistBrowserTarget()
	if !ok {
		return nil, false
	}
	m.openNavBrowserWith(target.prov)
	m.navBrowser.mode = navBrowseModeByArtistAlbum
	m.navBrowser.screen = navBrowseScreenAlbums
	m.navBrowser.selArtist = target.artist
	m.navBrowser.directTrackJump = true
	if entry, found := providerBrowseEntryForMode(target.prov, provider.BrowseArtistAlbums); found {
		m.navBrowser.openInPlaylist = entry.OpenInPlaylist
	}
	m.navBrowser.loading = true
	b, gen := navRequest(m, target.browser)
	return fetchNavArtistAlbumsCmd(b, target.artist.ID, gen), true
}

func (m *Model) newNavContext() (context.Context, context.CancelFunc) {
	rt := m.ensureRuntime()
	if rt.navCancel == nil {
		rt.navCancel = &cancelSlot{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	rt.navCancel.replace(cancel)
	return ctx, cancel
}

func (m *Model) cancelNavContext() {
	if m.rt != nil && m.rt.navCancel != nil {
		m.rt.navCancel.cancelActive()
	}
}

func (m *Model) nextNavRequest() uint64 {
	m.cancelNavContext()
	return nextRequest(&m.requests.nav)
}

// navRequest starts a request of the browser that calls b. The next request and
// the end of the browser cancel the call, because a list of a plugin holds up
// the next track.
func navRequest[T any](m *Model, b T) (T, uint64) {
	gen := m.nextNavRequest()
	ctx, _ := m.newNavContext()
	return bound(ctx, b), gen
}

func (m *Model) cancelNavRequests() {
	m.cancelNavContext()
	nextRequest(&m.requests.nav)
	m.navBrowser.loading = false
	m.navBrowser.albumLoading = false
}

// navUpdateSearch rebuilds searchIdx from the filter of the browser against the
// list of the current screen, best match first.
func (m *Model) navUpdateSearch() {
	nav, query := &m.navBrowser, m.navBrowser.search
	nav.searchIdx = nil
	if query == "" {
		return
	}
	switch {
	case nav.mode == navBrowseModeByArtist && nav.screen == navBrowseScreenList,
		nav.mode == navBrowseModeByArtistAlbum && nav.screen == navBrowseScreenList:
		nav.searchIdx = fuzzyRank(query, len(nav.artists), func(i int) string { return nav.artists[i].Name })
	case nav.mode == navBrowseModeByAlbum && nav.screen == navBrowseScreenList,
		nav.mode == navBrowseModeByArtistAlbum && nav.screen == navBrowseScreenAlbums:
		nav.searchIdx = rankMatches(len(nav.albums), func(i int) (int, bool) {
			a := nav.albums[i]
			return bestMatch(query, a.Name, a.Artist+" - "+a.Name)
		})
	case nav.mode == navBrowseModeByGenre && nav.screen == navBrowseScreenList:
		nav.searchIdx = rankMatches(len(nav.genres), func(i int) (int, bool) {
			return bestMatch(query, nav.genres[i].Name, nav.genres[i].Group)
		})
	case nav.mode == navBrowseModeByGenre && nav.screen == navBrowseScreenAlbums:
		nav.searchIdx = fuzzyRank(query, len(nav.genreSorts), func(i int) string { return nav.genreSorts[i].Label })
	case nav.screen == navBrowseScreenTracks:
		nav.searchIdx = rankMatches(len(nav.tracks), func(i int) (int, bool) {
			t := nav.tracks[i]
			return bestMatch(query, t.Title, t.DisplayName(), t.Album, m.trackRowName(t))
		})
	}
}

// navClearSearch resets the nav search state.
func (m *Model) navClearSearch() {
	m.navBrowser.searching = false
	m.navBrowser.search = ""
	m.navBrowser.searchIdx = nil
	m.navBrowser.cursor = 0
	m.navBrowser.scroll = 0
}

// navClearSearchKeepingCursor removes a filter while keeping the selected raw
// item highlighted during an in-flight leaf request.
func (m *Model) navClearSearchKeepingCursor(cursor int) {
	m.navClearSearch()
	m.navBrowser.cursor = cursor
	m.navMaybeAdjustScroll()
}

// fetchNavArtistAllTracksCmd first fetches the artist's album list, then fetches
// all tracks across every album. This is used by the "By Artist" browse mode.
// The provider must implement both ArtistBrowser and AlbumTrackLoader.
func (m *Model) fetchNavArtistAllTracksCmd(ab provider.ArtistBrowser, artistID string) tea.Cmd {
	gen := m.nextNavRequest()
	ctx, cancel := m.newNavContext()
	loader, _ := provider.As[provider.AlbumTrackLoader](m.navBrowser.prov)
	ab, loader = bound(ctx, ab), bound(ctx, loader)
	return func() tea.Msg {
		defer cancel()
		if err := ctx.Err(); err != nil {
			return navTracksLoadedMsg{gen: gen, err: err}
		}
		albums, err := ab.ArtistAlbums(artistID)
		if err != nil {
			return navTracksLoadedMsg{gen: gen, err: err}
		}
		if loader == nil {
			return navTracksLoadedMsg{gen: gen}
		}
		var all []playlist.Track
		for _, album := range albums {
			if err := ctx.Err(); err != nil {
				return navTracksLoadedMsg{gen: gen, err: err}
			}
			tracks, err := loader.AlbumTracks(album.ID)
			if err != nil {
				return navTracksLoadedMsg{gen: gen, err: err}
			}
			all = append(all, tracks...)
		}
		return navTracksLoadedMsg{tracks: all, gen: gen}
	}
}
