package model

import (
	"errors"
	"fmt"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/resolve"
)

// loadError is the error of a failed load. retry starts the same load again.
type loadError struct {
	error
	retry    func(*Model) tea.Cmd
	provider string // the provider whose list did not open, or ""
}

func (e *loadError) Unwrap() error { return e.error }

// retryableLoad returns the failed load that Ctrl+R helps with here, or nil.
// In the playlist, the key starts the load again. In the provider pane, it
// reloads the provider, so there it helps only with a list of that provider.
func (m *Model) retryableLoad() *loadError {
	failed, ok := m.err.(*loadError)
	if !ok || failed.provider != "" && !m.isActiveProvider(failed.provider) {
		return nil
	}
	if m.focus == focusPlaylist || m.focus == focusProvider && failed.provider != "" {
		return failed
	}
	return nil
}

// failLoad shows the error of a load in place of its loading message.
func (m *Model) failLoad(failed *loadError) {
	if m.status.kind == feedbackActivity {
		m.status.Clear()
	}
	m.err = failed
}

// clearLoadError drops the error of a failed load when another load starts.
func (m *Model) clearLoadError() {
	if _, failed := m.err.(*loadError); failed {
		m.err = nil
	}
}

// startFeedLoad marks the start of a URL or feed load and returns its request
// number. The result of an older load is dropped.
func (m *Model) startFeedLoad(text string) uint64 {
	m.clearLoadError()
	m.feedLoading = true
	m.feedRequest = nextRequest(&m.requests.queue)
	m.status.Activity(text, statusTTLLong)
	return m.feedRequest
}

// feedRowLoads reports that a feed row loads and that its first episode plays
// next. A start, a stop and a queue replace drop the answer of the feed, as in
// handleFeedTrackResolved.
func (m *Model) feedRowLoads() bool {
	if !m.feedLoading || m.rt == nil {
		return false
	}
	row := m.rt.feedRow
	return row.queue > 0 && row == feedLoad{stream: m.requests.stream, queue: m.requests.queue}
}

// handleYTDLBatch appends a batch of a YouTube radio playlist to the queue
// and asks for the next batch.
func (m *Model) handleYTDLBatch(msg ytdlBatchMsg) tea.Cmd {
	// Discard stale responses from a previous batch session.
	if msg.gen != m.ytdlBatch.gen {
		return nil
	}
	m.ytdlBatch.loading = false
	if msg.err != nil {
		m.ytdlBatch.done = true
		m.status.Errorf(statusTTLBatch, "Radio batch load failed: %v", msg.err)
		return nil
	}
	if len(msg.tracks) == 0 {
		m.ytdlBatch.done = true
		return nil
	}
	m.appendTracks(msg.tracks...)
	m.ytdlBatch.offset += len(msg.tracks)
	if len(msg.tracks) < ytdlBatchSize {
		m.ytdlBatch.done = true
		return nil
	}
	// Immediately fetch the next batch.
	m.ytdlBatch.loading = true
	return fetchYTDLBatchCmd(m.ytdlBatch.gen, m.ytdlBatch.url, m.ytdlBatch.offset, ytdlBatchSize)
}

// handleFeedTrackResolved replaces the queue with the episodes of a feed
// and plays the first one. It drops the episodes when a track started or
// stopped, or another queue replace started, after the feed resolve began.
func (m *Model) handleFeedTrackResolved(msg feedTrackResolvedMsg) tea.Cmd {
	if msg.queue == m.feedRequest {
		m.feedLoading = false
	}
	if msg.gen != m.requests.stream || msg.queue != m.requests.queue {
		return nil
	}
	track, _ := m.playlist.Current()
	if len(msg.tracks) == 0 {
		err := msg.err
		if err == nil {
			err = errors.New("no episodes found in feed")
		}
		applog.Warn("play %q: %v", playlist.WithoutLogin(track.Path), err)
		if m.failedRun.auto {
			return m.skipFailedTrack(track, err)
		}
		if !m.player.IsPlaying() {
			m.startErr = err
		}
	}
	if msg.err != nil {
		m.failLoad(&loadError{error: msg.err, retry: func(m *Model) tea.Cmd {
			return m.playTrack(playlist.Track{Path: msg.url, Feed: true})
		}})
		if m.startPending() || m.player.IsPlaying() && m.player.Drained() {
			// The song before the feed ended or broke, so a start follows, and it
			// clears the load error.
			m.status.Error(m.failureText("Couldn't play %s — %s.", track, streamFailure(msg.err)), statusTTLLong)
		}
		return nil
	}
	if len(msg.tracks) == 0 {
		m.status.Warning("No episodes found in feed.", statusTTLDefault)
		return nil
	}
	undo := m.replaceUndo()
	m.retireTracksPaging()
	m.replacePlaylist(msg.tracks)
	m.clearLoadedPlaylist()
	m.setHeaderStateFromTracks(msg.tracks)
	m.plCursor = 0
	m.plScroll = 0
	m.applyHeightMode()
	m.adjustScroll()
	m.status.Showf(statusTTLDefault, "%sLoaded %s", m.offerReplaceUndo(undo), episodeCount(msg.tracks, 0))
	auto := m.failedRun.auto
	cmd := m.playCurrentTrack()
	// A queue that reached the feed by itself also moves past an episode that
	// does not start.
	m.failedRun.auto = auto
	return cmd
}

// trackCount names the loaded tracks in a status message. Tracks that all come
// from podcast feeds are episodes, and total is as in episodeCount.
func trackCount(tracks []playlist.Track, total int) string {
	notEpisode := func(t playlist.Track) bool { return t.Meta(provider.MetaPodcastFeed) == "" }
	if len(tracks) == 0 || slices.ContainsFunc(tracks, notEpisode) {
		return countOf(len(tracks), "track")
	}
	return episodeCount(tracks, total)
}

// episodeCount names the loaded episodes in a status message. It says when
// they are only the newest ones of a feed that can hold more. total is the
// episode count in the row of the show, or 0 when the caller has no row.
func episodeCount(tracks []playlist.Track, total int) string {
	switch {
	case !resolve.AtFeedLimit(tracks):
		return countOf(len(tracks), "episode")
	case total > len(tracks):
		return fmt.Sprintf("the newest %d of %d episodes", len(tracks), total)
	}
	return fmt.Sprintf("the newest %d episodes", len(tracks))
}

// handleFeedsLoaded appends the tracks that URLs resolved to. It can start
// playback and the batch load of a YouTube radio playlist.
func (m *Model) handleFeedsLoaded(msg feedsLoadedMsg) tea.Cmd {
	if msg.gen != m.feedRequest {
		return nil
	}
	m.feedLoading = false
	if msg.err != nil {
		m.failLoad(&loadError{error: msg.err, retry: func(m *Model) tea.Cmd {
			return loadFeedsCmd(msg.urls, msg.autoPlay, m.startFeedLoad("Loading URL..."), msg.load)
		}})
		applog.Warn("load URLs: %v", msg.err)
		return nil
	}
	first := m.playlist.Len()
	if len(msg.tracks) > 0 {
		m.appendTracks(msg.tracks...)
		m.status.Showf(statusTTLDefault, "Loaded %s", trackCount(msg.tracks, 0))
	} else {
		m.status.Warning("No tracks found at URL.", statusTTLDefault)
	}
	if len(msg.tracks) > 0 {
		// Set up incremental loading for YouTube Radio playlists.
		// The source URLs are carried in the message so we don't
		// need to re-scan pendingURLs (which misses interactive loads).
		batchCmd := m.initYTDLBatch(msg.urls)
		if msg.autoPlay && m.idleForNewTrack() {
			// The start arguments have generation 0 and play from the first
			// row. A URL that the user enters plays its own first track.
			if msg.gen > 0 {
				m.playlist.SelectAdded(first)
				m.plCursor = first
				m.adjustScroll()
			}
			playCmd := m.playCurrentTrack()
			if batchCmd != nil {
				return tea.Batch(playCmd, batchCmd)
			}
			return playCmd
		}
		if batchCmd != nil {
			return batchCmd
		}
	}
	return nil
}

// handleFBTracksResolved adds the tracks that the file browser picked to a
// playlist file, to the playlist picker or to the queue. It drops a replace
// when another queue replace started after the walk began.
func (m *Model) handleFBTracksResolved(msg fbTracksResolvedMsg) tea.Cmd {
	if msg.replace && msg.queue != m.requests.queue {
		return nil
	}
	if msg.err != nil {
		m.failLoad(&loadError{error: msg.err, retry: func(m *Model) tea.Cmd { return m.resolveFBPaths(msg) }})
		return nil
	}
	if len(msg.tracks) == 0 {
		m.status.Warning("No audio files found", statusTTLDefault)
		return nil
	}
	if msg.targetPlaylist != "" {
		added, skipped, err := m.writeTracksToPlaylist(msg.targetPlaylist, msg.tracks)
		if err != nil {
			m.status.Errorf(statusTTLDefault, "Add failed: %s", err)
		} else if skipped > 0 {
			m.status.Warningf(statusTTLBatch, "Added %d to %q, skipped %s", added, msg.targetPlaylist, countOf(skipped, "duplicate"))
		} else if added > 0 {
			m.status.Showf(statusTTLDefault, "Added %d to %q", added, msg.targetPlaylist)
		} else {
			m.status.Warningf(statusTTLDefault, "Nothing added to %q", msg.targetPlaylist)
		}
		m.refreshPlaylistManagerAfterWrite(msg.targetPlaylist)
		// Track/dir counts in the provider pane come from Playlists();
		// re-pull now that the file write has landed.
		return m.refreshPaneAfterLocalWrite()
	}
	if msg.toPlaylist {
		m.openPlaylistPicker(msg.tracks, countOf(len(msg.tracks), "track")+" selected")
		return nil
	}
	if msg.replace {
		m.replaceQueue(msg.tracks)
		m.status.Successf(statusTTLDefault, "Replaced queue with %s", countOf(len(msg.tracks), "track"))
		return m.playCurrentTrack()
	}
	first := m.appendTracks(msg.tracks...)
	m.focus = focusPlaylist
	m.applyHeightMode()
	m.adjustScroll()
	m.status.Successf(statusTTLDefault, "Added %s", countOf(len(msg.tracks), "track"))
	if m.idleForNewTrack() {
		m.playlist.SelectAdded(first)
		m.plCursor = first
		m.adjustScroll()
		return m.playCurrentTrack()
	}
	return nil
}
