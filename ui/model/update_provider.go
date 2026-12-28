package model

import (
	"errors"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/resolve"
)

// handlePlaylistsLoaded shows the lists of the active provider, or asks for
// sign-in when the provider needs it.
func (m *Model) handlePlaylistsLoaded(msg playlistsLoadedMsg) tea.Cmd {
	if msg.gen != m.requests.provider || !m.isActiveProvider(msg.providerName) {
		return nil
	}
	m.provPane.loading = m.provSearch.loading
	m.provPane.listErr = nil
	if msg.err != nil {
		if errors.Is(msg.err, playlist.ErrNeedsAuth) {
			m.deleteProviderLists(m.provider.Name())
			m.provPane.signIn = true
			m.err = nil
			return nil
		}
		if len(msg.playlists) == 0 {
			// Init also fetches lists during local playback. Keep errors in
			// the pane that owns the request until the next successful fetch.
			m.provPane.listErr = msg.err
			return nil
		}
		m.err = nil
		m.status.Warningf(statusTTLLong, "%s", msg.err)
	}
	m.provPane.signIn = false // The lists loaded, so the provider has a sign-in.
	m.replaceProviderLists(msg.playlists)
	if msg.err == nil {
		m.saveProviderLists(m.provider.Name(), msg.playlists)
	}
	if m.plManager.visible && m.localManagerInline() {
		m.applyLocalCounts(msg.playlists)
	}
	if cmd := m.maybeFetchRadioListeners(); cmd != nil {
		return tea.Batch(cmd, m.startCatalogLoading())
	}
	return m.startCatalogLoading()
}

// handleRadioListenersLoaded stores live listener counts for the cliamp
// radio rows. A stale generation or a provider switch in flight drops the
// message. Failures arrive as a nil map: the previous counts stay on screen
// and only the backoff time is stamped, so rows never go blank on a failed
// refresh.
func (m *Model) handleRadioListenersLoaded(msg radioListenersLoadedMsg) {
	if msg.gen != m.requests.radioListeners {
		return
	}
	if _, ok := provider.As[provider.ListenerCounter](m.provider); !ok {
		return
	}
	if msg.counts != nil {
		m.radioListeners = msg.counts
		m.saveRadioListeners()
	}
	m.radioListenersAt = time.Now()
}

// handleTracksLoaded puts a loaded provider list, or one page of it, in the
// queue. It asks for the next page while more pages exist. The source pane
// owns the first page. The queue owns the later pages, so they arrive after a
// switch to another source too.
func (m *Model) handleTracksLoaded(msg tracksLoadedMsg) tea.Cmd {
	later, active := msg.offset > 0, m.isActiveProvider(msg.providerName)
	if later {
		if msg.gen != m.requests.pages {
			return nil
		}
		m.tracksPaging = false
	} else {
		if msg.gen != m.requests.tracks || !active {
			return nil
		}
		m.provPane.loading = false
		m.provPane.opening = ""
		if msg.err != nil {
			m.keepOpenList(msg.playlistID)
		}
	}
	if msg.err != nil {
		if errors.Is(msg.err, playlist.ErrListChanged) {
			// The list moved under a paged read, so what is on screen is a
			// partial view of a list that no longer exists. Say so and let it
			// expire: reopening starts a clean load, and a persistent error
			// would sit in front of every later status message.
			m.status.Warningf(statusTTLDefault, "Playlist changed while loading — reopen current playlist to reload")
			return nil
		}
		if active && errors.Is(msg.err, playlist.ErrNeedsAuth) {
			m.provPane.signIn = true
			m.err = nil
			return nil
		}
		failed := &loadError{error: msg.err, provider: msg.providerName, retry: func(m *Model) tea.Cmd {
			m.provPane.loading = true
			m.status.Activityf(statusTTLShort, "Loading %s…", msg.providerName)
			return m.fetchProviderTracks(msg.playlistID)
		}}
		if later {
			// The queue holds the pages before this one, so only the rest loads
			// again. It needs no open source.
			failed = &loadError{
				error: fmt.Errorf("%s stopped the playlist load: %w", msg.providerName, msg.err),
				retry: func(m *Model) tea.Cmd {
					m.clearLoadError()
					return m.fetchLaterTracks(msg, msg.offset)
				},
			}
		}
		m.failLoad(failed)
		return nil
	}
	undoHint := ""
	if later {
		m.playlist.Add(msg.tracks...)
		m.listening.newTracks = true
		m.normalizeQueueOverlay()
		m.addToHeaderState(msg.tracks)
		// Add mixes the page into the upcoming shuffle order, so an armed
		// preload may no longer be the next track. The gapless swap runs on
		// the audio thread and the model then names the new track from
		// playlist.Next(), so a stale preload would play one track while the
		// UI, scrobble and now-playing announced another. Drop it and let the
		// tick loop re-arm against the order this page produced.
		if m.player.HasPreload() || m.preloading {
			m.clearPreload()
		}
	} else {
		undo := m.replaceUndo()
		from := queueOrigin{paneList: msg.playlistID, provider: msg.providerName}
		if msg.playlistExact {
			from.local = m.localList(msg.providerName, msg.playlistID)
		}
		m.replacePlayerPlaylistAt(msg.tracks, msg.resumeIdx, from)
		undoHint = m.offerReplaceUndo(undo)
	}
	if msg.next > 0 {
		m.adjustScroll()
		return m.fetchLaterTracks(msg, msg.next)
	}
	if later {
		msg.tracks = m.playlist.Tracks()
	}
	m.applyTracksResume(msg)
	if active {
		m.showFeedLimit(msg, undoHint)
	}
	m.adjustScroll()
	return nil
}

// fetchLaterTracks loads the page at offset of the list that msg belongs to.
// The page goes to the end of the queue.
func (m *Model) fetchLaterTracks(msg tracksLoadedMsg, offset int) tea.Cmd {
	m.tracksPaging = true
	ctx := m.ensureRuntime().pagesCancel.newContext()
	return fetchTracksPageCmd(ctx, msg.pager, msg.providerName, msg.playlistID, offset, m.requests.pages)
}

// showFeedLimit tells the listener why the list of a show ends before the
// number of episodes in the row of the show. undoHint goes first.
func (m *Model) showFeedLimit(msg tracksLoadedMsg, undoHint string) {
	shows, ok := provider.As[provider.ShowLister](m.provider)
	if !ok || !shows.IsShowID(msg.playlistID) || !resolve.AtFeedLimit(msg.tracks) {
		return
	}
	total := 0
	for _, row := range m.provPane.lists {
		if row.ID == msg.playlistID {
			total = row.TrackCount
		}
	}
	m.status.Showf(statusTTLDefault, "%sLoaded %s", undoHint, episodeCount(msg.tracks, total))
}

// handleCatalogBatch adds a batch of catalog entries to the provider pane.
func (m *Model) handleCatalogBatch(msg catalogBatchMsg) {
	if msg.gen != m.requests.catalog || !m.isActiveProvider(msg.providerName) {
		return
	}
	m.catalogBatch.loading = false
	if msg.err != nil {
		m.catalogBatch.done = true
		m.status.Errorf(statusTTLDefault, "Catalog load failed: %s", msg.err)
		return
	}
	if msg.added == 0 {
		m.catalogBatch.done = true
		return
	}
	if err := m.refreshProviderListsNow(); err != nil {
		m.err = err
	}
	m.catalogBatch.offset += msg.added
	if msg.added < catalogBatchSize {
		m.catalogBatch.done = true
	}
}

// handleCatalogSearch shows the result of a provider catalog search.
func (m *Model) handleCatalogSearch(msg catalogSearchMsg) {
	if msg.gen != m.requests.catalog || !m.isActiveProvider(msg.providerName) {
		return
	}
	m.provPane.loading = false
	m.provSearch.loading = false
	if msg.err != nil {
		m.status.Errorf(statusTTLDefault, "Search failed: %s", msg.err)
	} else {
		if err := m.refreshProviderListsNow(); err != nil {
			m.err = err
		}
		m.provPane.cursor = 0
		m.provPane.scroll = 0
		if msg.count == 0 {
			m.status.Warning("No results found", statusTTLDefault)
		}
	}
}

// handleProvAuthDone loads the provider lists after a sign-in, or keeps the
// sign-in prompt after a failure.
func (m *Model) handleProvAuthDone(msg provAuthDoneMsg) tea.Cmd {
	if !m.isActiveProvider(msg.providerName) {
		return nil
	}
	// The user can leave the provider during a sign-in and come back. The pane
	// then shows the prompt again, and a late success answers it.
	if msg.gen != m.requests.auth && (msg.err != nil || !m.provPane.signIn) {
		return nil
	}
	m.provPane.authURL = ""
	if msg.err != nil {
		// Keep the sign-in prompt, so Enter retries without a restart.
		m.err = msg.err
		m.provPane.loading = false
		m.provPane.signIn = true
		return nil
	}
	m.err = nil
	m.provPane.signIn = false
	m.provPane.loading = true
	return m.fetchProviderPlaylists()
}
