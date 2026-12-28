package model

import (
	"context"
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

const (
	ytdlReconnectPauseThreshold = 45 * time.Second
	resumeSaveInterval          = 2 * time.Second
)

// queueOrigin names the list that a new queue comes from. The zero value is a
// queue that belongs to no list, such as files from the file browser.
type queueOrigin struct {
	local    string // the saved local list that the queue mirrors, see loadedPlaylist
	list     string // the provider list of an IPC load, see playlistSource
	paneList string // the ID of the list that gets the mark in the provider pane
	provider string // the provider that the playlist header names
}

// replacePlaylist replaces the queue with tracks that belong to no list.
func (m *Model) replacePlaylist(tracks []playlist.Track) {
	m.replacePlaylistAt(tracks, 0, queueOrigin{})
}

// replacePlaylistAt replaces the queue and positions it on track start. All
// that belongs to the old queue goes with it: its list, its header, the pages
// and batches that still load for it, a feed or file browser replace that is
// still resolving, and the undo of its last edit.
func (m *Model) replacePlaylistAt(tracks []playlist.Track, start int, from queueOrigin) {
	m.retireTracksPaging()
	m.resetLengthProbe()
	nextRequest(&m.requests.queue)
	if m.feedLoading {
		// A late startup playlist must not append tracks to the new queue.
		m.feedRequest = m.requests.queue
		m.feedLoading = false
	}
	m.loadedPlaylist, m.playlistSource = from.local, from.list
	m.activeProviderPlaylistID, m.listening.queueSource = from.paneList, from.provider
	m.resetYTDLBatch()
	m.playlistUndo = nil
	if m.resumeSaver != nil {
		tracks = playlist.WithPlaybackContext(tracks)
	}
	m.playlist.ReplaceAt(tracks, start)
	m.setHeaderStateFromTracks(tracks)
	m.normalizeQueueOverlay()
}

func trackIndexByPath(tracks []playlist.Track, path string) int {
	for i, track := range tracks {
		if track.Path == path {
			return i
		}
	}
	return -1
}

func (m *Model) setPlaybackContext(tracks []playlist.Track, index int) {
	m.playbackContext = cloneTracks(tracks)
	m.playbackContextIndex = index
}

func (m *Model) playbackContextFor(track playlist.Track) ([]playlist.Track, int) {
	if context, index := track.PlaybackContext(); index >= 0 {
		return context, index
	}
	context := m.playbackContext
	index := m.playbackContextIndex
	if index >= 0 && index < len(context) && context[index].Path == track.Path {
		return context, index
	}
	if m.playlist != nil {
		context = m.playlist.Tracks()
		index = m.playlist.Index()
		if index >= 0 && index < len(context) && context[index].Path == track.Path {
			return context, index
		}
	}
	// Path lookup is only a fallback when the source entry's index is unknown.
	if index := trackIndexByPath(m.playbackContext, track.Path); index >= 0 {
		return m.playbackContext, index
	}
	return context, trackIndexByPath(context, track.Path)
}

func (m *Model) persistPlaybackContext(track playlist.Track, positionSec int, now time.Time) {
	if m.resumeSaver == nil {
		return
	}
	context, index := m.playbackContextFor(track)
	if index < 0 {
		return
	}
	m.resumeSaver(track, positionSec, cloneTracks(context), index)
	m.lastResumeSave = now
	m.ensureRuntime().resumeSaved = resumePoint{track.Path, positionSec}
}

func (m *Model) tickResumeSave(now time.Time) {
	if m.resumeSaver == nil || m.player == nil || !m.player.IsPlaying() {
		return
	}
	if m.buffering || m.seek.active || m.seek.inFlight || m.seek.pending {
		return
	}
	if !m.lastResumeSave.IsZero() && now.Sub(m.lastResumeSave) < resumeSaveInterval {
		return
	}
	track, index := m.currentPlaybackTrack()
	if index < 0 {
		return
	}
	// cachedPos can still contain a seek preview rather than decoder progress.
	positionSec := max(0, int(m.savedPosition(m.player.Position()).Seconds()))
	// A paused track keeps its position, so there is nothing new to save.
	if m.ensureRuntime().resumeSaved == (resumePoint{track.Path, positionSec}) {
		return
	}
	m.persistPlaybackContext(track, positionSec, now)
}

// nextTrack advances to the next playlist track and starts playing it.
// Unplayable tracks are skipped automatically.
func (m *Model) nextTrack() tea.Cmd {
	return m.startNext(false)
}

// startNext is nextTrack. With skip set, the user asked for the next track, so
// repeat One moves on instead of playing the same track again.
func (m *Model) startNext(skip bool) tea.Cmd {
	track, ok := m.advanceToNext(skip)
	if !ok {
		return nil
	}
	return m.playTrack(track)
}

// advanceToNext moves the playlist to the track that plays after the current
// one and returns it. After a replace detached the playing track, that is the
// selected row of the new list, or the first playable row after it. When
// nothing playable follows, it ends the queue and returns false. nextTrack
// then starts the track, and a gapless switch already plays it.
func (m *Model) advanceToNext(skip bool) (playlist.Track, bool) {
	var track playlist.Track
	var ok bool
	if m.playbackDetached {
		m.playbackDetached = false
		var activation playlist.SelectionActivation
		activation, ok = m.playlist.ActivateSelected()
		track = activation.Track
		switch {
		case !ok && m.playlist.Len() > 0:
			m.status.Warning("No available tracks", statusTTLDefault)
		case activation.Skipped:
			m.status.Warning("Track unavailable, skipping...", statusTTLDefault)
		}
	} else if skip {
		track, ok = m.playlist.Skip()
	} else {
		track, ok = m.playlist.Next()
	}
	m.normalizeQueueOverlay()
	if !ok {
		m.queueEndedWhileContinuing()
		m.endQueue()
		return playlist.Track{}, false
	}
	m.plCursor = m.playlist.Index()
	m.adjustScroll()
	return track, true
}

// prevTrack goes to the previous track, or restarts if >3s into the current one.
// Unplayable tracks are skipped automatically.
func (m *Model) prevTrack() tea.Cmd {
	// A pending or running seek has not moved Position yet, so a rewind that
	// is still on its way counts as done. While buffering, playbackClock returns
	// 0 so we do not inspect the outgoing track's position.
	pos, _ := m.playbackClock()
	if m.seek.active {
		pos = m.seek.targetPos
	}
	if pos > 3*time.Second {
		if m.player.Seekable() {
			// Seekable media rewinds in place; non-seekable streams must be restarted.
			// The rewind ends the play so far. finishSeek reports that play
			// and starts the replay, which can scrobble again, when the
			// rewind lands. A failed rewind plays on as the same play.
			m.seek.rewindAt, m.seek.rewindDur = m.player.PositionAndDuration()
			m.seek.rewind = true
			cmd, err := m.trySeekAbsolute(0)
			if err != nil {
				m.seek.rewind = false
				m.warnSeekFailed(err)
			}
			return cmd
		}
		track, idx := m.currentPlaybackTrack()
		if idx < 0 {
			return nil
		}
		return m.playAgain(track)
	}
	track, ok := m.playlist.Prev()
	if !ok {
		return nil
	}
	m.plCursor = m.playlist.Index()
	m.adjustScroll()
	return m.playTrack(track)
}

// playCurrentLogicalTrack starts playback from the playlist's active logical
// track, preserving queued playback state.
func (m *Model) playCurrentLogicalTrack() tea.Cmd {
	track, idx := m.playlist.Current()
	if idx < 0 {
		return nil
	}
	m.resetTitleScroll()
	m.plCursor = idx
	m.adjustScroll()
	return m.playTrack(track)
}

// playCurrentTrack starts playing the selected track, skipping forward in
// playlist order if the selection is unplayable.
func (m *Model) playCurrentTrack() tea.Cmd {
	m.resetTitleScroll()
	if m.playlist.Len() == 0 {
		return nil
	}
	activation, ok := m.playlist.ActivateSelected()
	if !ok {
		m.stopPlayback()
		m.status.Warning("No available tracks", statusTTLDefault)
		return nil
	}
	if activation.Skipped {
		m.status.Warning("Track unavailable, skipping...", statusTTLDefault)
	}
	m.plCursor = activation.Index
	m.adjustScroll()
	return m.playTrack(activation.Track)
}

// playTrackImmediate appends a track to the playlist and starts playing it now,
// stopping any current playback. Used by search-result "Play now" actions.
func (m *Model) playTrackImmediate(track playlist.Track) tea.Cmd {
	m.stopPlayback()
	m.player.ClearPreload()
	idx := m.appendTracks(track)
	m.playlist.SelectAdded(idx)
	m.plCursor = idx
	m.adjustScroll()
	m.status.Showf(statusTTLMedium, "Playing: %s", track.DisplayName())
	return m.playCurrentTrack()
}

// idleForNewTrack reports whether a track that is added now should start
// playing: nothing plays or is paused, no track or feed row loads, and no stream
// waits for a restart. The added track must not replace what the user asked for
// first.
func (m *Model) idleForNewTrack() bool {
	return !m.player.IsPlaying() && !m.startPending() && !m.feedRowLoads()
}

// appendTrack appends a track to the playlist; auto-plays if nothing is playing.
func (m *Model) appendTrack(track playlist.Track) tea.Cmd {
	wasEmpty := m.playlist.Len() == 0
	idx := m.appendTracks(track)
	m.status.Showf(statusTTLMedium, "Added: %s", track.DisplayName())
	if wasEmpty || m.idleForNewTrack() {
		m.playlist.SelectAdded(idx)
		m.plCursor = idx
		m.adjustScroll()
		return m.playCurrentTrack()
	}
	return nil
}

// playAlbumImmediate appends an expanded album to the queue and starts it at
// its first track. Like playTrackImmediate it adds rather than replaces, so a
// queue built up over an evening survives picking an album from search.
func (m *Model) playAlbumImmediate(album playlist.Track, tracks []playlist.Track) tea.Cmd {
	m.stopPlayback()
	m.player.ClearPreload()
	idx := m.appendTracks(tracks...)
	m.playlist.SelectAdded(idx)
	m.plCursor = idx
	m.adjustScroll()
	m.status.Showf(statusTTLMedium, "Playing %s: %s (%s)", albumNoun(album), album.Title, trackCount(tracks, 0))
	return m.playCurrentTrack()
}

// replaceWithAlbum replaces the queue with an expanded album and starts it at
// its first track, for a listener who wants the album alone rather than added
// to the queue that playAlbumImmediate keeps.
func (m *Model) replaceWithAlbum(album playlist.Track, tracks []playlist.Track) tea.Cmd {
	m.replaceQueue(tracks)
	m.status.Successf(statusTTLMedium, "Replaced queue with %s: %s (%s)", albumNoun(album), album.Title, trackCount(tracks, 0))
	return m.playCurrentTrack()
}

// replaceWithTrack replaces the queue with a single track and plays it.
func (m *Model) replaceWithTrack(track playlist.Track) tea.Cmd {
	m.replaceQueue([]playlist.Track{track})
	m.status.Successf(statusTTLMedium, "Replaced queue with: %s", track.DisplayName())
	return m.playCurrentTrack()
}

// replaceQueue stops playback, replaces the queue with tracks positioned on
// the first one and moves focus to the playlist. The replace has no undo
// snapshot, so callers confirm first when the queue is non-empty. It sets no
// status and starts nothing: callers set their status before they start
// playback, so a warning from the start is not overwritten.
func (m *Model) replaceQueue(tracks []playlist.Track) {
	m.replaceQueueAt(tracks, 0, queueOrigin{})
}

// replaceQueueAt is replaceQueue for a list, with the queue positioned on track
// start.
func (m *Model) replaceQueueAt(tracks []playlist.Track, start int, from queueOrigin) {
	m.stopPlayback()
	m.player.ClearPreload()
	m.replacePlaylistAt(tracks, start, from)
	m.plCursor = 0
	m.plScroll = 0 // adjustScroll keeps it when the playlist has no rows yet
	m.focus = focusPlaylist
	m.applyHeightMode()
	m.adjustScroll()
}

// appendAlbum appends an expanded album to the queue; auto-plays from its first
// track if nothing is playing.
func (m *Model) appendAlbum(album playlist.Track, tracks []playlist.Track) tea.Cmd {
	wasEmpty := m.playlist.Len() == 0
	idx := m.appendTracks(tracks...)
	m.status.Showf(statusTTLMedium, "Added %s: %s (%s)", albumNoun(album), album.Title, trackCount(tracks, 0))
	if wasEmpty || m.idleForNewTrack() {
		m.playlist.SelectAdded(idx)
		m.plCursor = idx
		m.adjustScroll()
		return m.playCurrentTrack()
	}
	return nil
}

// queueAlbumNext queues a whole album to play after the current track, keeping
// its running order.
func (m *Model) queueAlbumNext(album playlist.Track, tracks []playlist.Track) tea.Cmd {
	m.guardQuit()
	idx := m.appendTracks(tracks...)
	for i := range tracks {
		m.playlist.Queue(idx + i)
	}
	m.status.Showf(statusTTLMedium, "Queued %s: %s (%s)", albumNoun(album), album.Title, trackCount(tracks, 0))
	if m.idleForNewTrack() {
		return m.nextTrack()
	}
	return m.rearmStalePreload()
}

// closeNetSearch fully resets the net search overlay and restores focus,
// dropping any cached results so they don't linger between sessions.
func (m *Model) closeNetSearch() {
	nextRequest(&m.requests.netSearch)
	m.netSearch = netSearchState{}
	m.focus = m.prevFocus
}

// closeSearchOverlay fully resets the provider search overlay, dropping cached
// results, playlists, and the selected track.
func (m *Model) closeSearchOverlay() {
	m.cancelSearchOverlayRequest()
	nextRequest(&m.requests.searchOverlay)
	m.invalidateSearchOverlayAlbumRequest()
	nextRequest(&m.requests.searchOverlayLists)
	nextRequest(&m.requests.searchOverlayMutation)
	m.searchOverlay = searchOverlayState{}
}

func (m *Model) invalidateSearchOverlayAlbumRequest() {
	if p := m.searchOverlay.parent; p != nil && p.cancelPage != nil {
		p.cancelPage()
		p.cancelPage = nil
	}
	m.cancelSearchOverlayRequest()
	nextRequest(&m.requests.searchOverlayAlbum)
	m.searchOverlay.albumLoading = false
}

func (m *Model) newSearchOverlayRequestContext(timeout time.Duration) context.Context {
	m.cancelSearchOverlayRequest()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	m.searchOverlay.cancel = cancel
	return ctx
}

// newSearchOverlayListsContext returns the context for a load of the playlists.
// It has no time limit, because a plugin can have a long list of them.
func (m *Model) newSearchOverlayListsContext() context.Context {
	m.cancelSearchOverlayRequest()
	ctx, cancel := context.WithCancel(context.Background())
	m.searchOverlay.cancel = cancel
	return ctx
}

func (m *Model) cancelSearchOverlayRequest() {
	if m.searchOverlay.cancel != nil {
		m.searchOverlay.cancel()
		m.searchOverlay.cancel = nil
	}
}

// guardQuit makes the next q in the player ask before it quits, when q in the
// search results closed them.
func (m *Model) guardQuit() {
	if !m.keepSearchOpen {
		m.ensureRuntime().quitGuard = time.Now().Add(quitGuardTime)
	}
}

// queueTrackNext adds a track to the playlist and queues it to play next.
func (m *Model) queueTrackNext(track playlist.Track) tea.Cmd {
	m.guardQuit()
	idx := m.appendTracks(track)
	m.playlist.Queue(idx)
	m.normalizeQueueOverlay()
	m.status.Showf(statusTTLMedium, "Queued: %s", track.DisplayName())
	if m.idleForNewTrack() {
		return m.nextTrack()
	}
	return m.rearmStalePreload()
}

// recordPlaylistUndo lets Ctrl+Z undo the queue edit that just ran. The undo
// holds only until another edit of the queue or another loaded playlist. A
// track change, shuffle and repeat keep it.
func (m *Model) recordPlaylistUndo(undo playlistUndo) {
	undo.active = true
	undo.queue = m.playlist.QueueSnapshot()
	undo.revision = m.playlist.Revision()
	undo.listRevision = m.playlist.ListRevision()
	undo.loaded = m.loadedPlaylist
	undo.favorite = m.favoriteUndo
	m.playlistUndo = &undo
}

// undoLast undoes the newer one of the last queue edit and the last removed
// favorite.
func (m *Model) undoLast() tea.Cmd {
	if m.favoriteUndo != nil && (m.playlistUndo == nil || m.playlistUndo.favorite != m.favoriteUndo) {
		return m.undoFavorite()
	}
	return m.undoPlaylistMutation()
}

func (m *Model) undoPlaylistMutation() tea.Cmd {
	if m.playlistUndo == nil || !m.playlistUndo.active {
		m.status.Warning("Nothing to undo", statusTTLShort)
		return nil
	}
	undo := *m.playlistUndo
	if undo.listRevision != m.playlist.ListRevision() || undo.loaded != m.loadedPlaylist {
		// Restoring the snapshot would drop every change since the edit.
		m.playlistUndo = nil
		m.status.Warning("Can't undo: the playlist changed since the edit", statusTTLDefault)
		return nil
	}
	if undo.replaced != nil {
		return m.undoReplace(undo)
	}
	if undo.restore != nil {
		if err := undo.restore(undo.loaded); err != nil {
			m.status.Errorf(statusTTLDefault, "Undo failed: %s", err)
			return nil
		}
	}
	m.playlistUndo = nil
	rows, row := m.playlist.Len(), m.plCursorRow()
	// The row that moved up to the place of a removed current row is current
	// already, so its start leaves the revision alone.
	started := undo.current && m.playingTrackActive && !m.playbackDetached
	if undo.revision == m.playlist.Revision() && !started {
		m.playlist.Restore(undo.snapshot)
	} else if !m.playlist.Undo(undo.snapshot, undo.queue, undo.removed) {
		m.status.Warning("Can't undo: the track already played", statusTTLDefault)
		return nil
	}
	m.listening.newTracks = true
	m.recountHeaderState(m.playlist.Tracks())
	m.normalizeQueueOverlay()
	// The cursor stays on its view row, which is the restored row right after
	// a removal. A row that returns above the cursor moves the cursor down.
	if m.playlist.Len() > rows && m.playlist.OrderPosition(undo.removed) < row {
		row++
	}
	m.setPlCursorRow(max(0, min(row, m.playlist.Len()-1)))
	m.status.Show("Restored previous playlist state", statusTTLDefault)
	return m.rearmStalePreload()
}

// playTrack plays a track that the user asked for. When it does not start,
// playback stops with the error.
func (m *Model) playTrack(track playlist.Track) tea.Cmd {
	m.startPaused = false
	m.failedRun = failedRun{}
	return m.startTrack(track)
}

// playAgain is playTrack for the track that plays. A track that plays outside the
// queue stays there, because the selected row did not play yet.
func (m *Model) playAgain(track playlist.Track) tea.Cmd {
	detached := m.playbackDetached
	cmd := m.playTrack(track)
	m.playbackDetached = detached
	return cmd
}

// playFollowing plays the track that the queue moved on to by itself. When it
// does not start, the queue moves past it.
func (m *Model) playFollowing(track playlist.Track) tea.Cmd {
	m.failedRun = failedRun{auto: true}
	return m.startTrack(track)
}

// startTrack starts a track. The start runs in a command, so that a slow stream
// or a file on a network share does not freeze the UI. The player picks the
// pipeline, such as the yt-dlp | ffmpeg chain for a yt-dlp page URL.
func (m *Model) startTrack(track playlist.Track) tea.Cmd {
	return m.startTrackAt(track, 0)
}

// startTrackAt starts a track at a position that the caller knows, such as the
// one where its stream broke. 0 starts it at its stored position.
func (m *Model) startTrackAt(track playlist.Track, at time.Duration) tea.Cmd {
	m.pausedAt = time.Time{}
	if track.Feed || playlist.IsFeed(track.Path) {
		// A feed row starts no track until its feed resolves, so
		// continueQueueCmd does not see it. A batch that is still loading
		// must not start another track in the meantime.
		m.cancelQueueResume()
		m.startErr = nil
		load := feedLoad{stream: m.requests.stream, queue: m.startFeedLoad("Loading feed...")}
		m.ensureRuntime().feedRow = load
		return resolveFeedTrackCmd(track.Path, load.stream, load.queue)
	}
	// The track that plays now is left, so it can scrobble before the
	// engine moves on.
	m.leaveAtClock()
	track, fetchCmd := m.beginPlaybackTrack(track)

	m.buffering = true
	m.bufferingAt = time.Now()
	// The next tick is up to 1.5 seconds away while the player is paused.
	m.cachedPos, m.cachedDur = m.playbackClock()
	m.err = nil
	start := m.startPosition(track)
	if at > 0 {
		start = func() time.Duration { return at }
	}
	return tea.Batch(playStreamCmd(m.player, track.Path, track.Duration(), start, m.requests.stream), fetchCmd)
}

// plainLocalPath reports a filesystem path.
func plainLocalPath(path string) bool {
	return path != "" && !playlist.IsURL(path) && !playlist.IsYTDL(path) && !playlist.IsProviderURI(path) && !strings.HasPrefix(path, "ssh://")
}

// isCustomStreamURI reports whether a provider decodes path itself, as the
// Spotify provider does for spotify: URIs, or resolves it at play time.
func (m *Model) isCustomStreamURI(path string) bool {
	if m.hasSourceResolver(path) {
		return true
	}
	for _, pe := range m.providers {
		cs, ok := provider.As[provider.CustomStreamer](pe.Provider)
		if !ok {
			continue
		}
		for _, scheme := range cs.URISchemes() {
			if strings.HasPrefix(path, scheme) {
				return true
			}
		}
	}
	return false
}

// hasSourceResolver reports whether the player resolves path when playback
// starts, as it does for qobuz:// and tidal:// URIs. Files that older
// versions wrote reload such tracks without the stream flag, so this check
// still marks them as network tracks.
func (m *Model) hasSourceResolver(path string) bool {
	r, ok := m.player.(interface{ HasSourceResolver(string) bool })
	return ok && r.HasSourceResolver(path)
}

// playlistUpdater is a provider that can change a saved playlist in one
// read-modify-write that no other writer interleaves with, as the local
// provider does. UpdatePlaylist passes the current tracks of the playlist to
// fn and saves the tracks that fn returns. fn runs while other writers wait,
// so keep slow work, such as network calls, out of it.
type playlistUpdater interface {
	UpdatePlaylist(name string, fn func([]playlist.Track) ([]playlist.Track, error)) error
}

// backfillLoadedPlaylistDuration records the decoded duration of a local
// track that has none. It sets the duration in the queue at once. When the
// queue mirrors a playlist file, the returned command writes it there through
// one locked UpdatePlaylist, so a queue edit that saves at the same time is
// kept. A track from a directory source gets no command, because the playlist
// file never stores those tracks.
func (m *Model) backfillLoadedPlaylistDuration(track playlist.Track) tea.Cmd {
	if track.KnownDurationSecs() > 0 || track.Stream || playlist.IsURL(track.Path) || strings.HasPrefix(track.Path, "ssh://") || m.isCustomStreamURI(track.Path) {
		return nil
	}
	dur := int(playlist.KnownDuration(m.player.Duration()) / time.Second)
	if dur <= 0 {
		return nil
	}
	if idx := m.playlist.Index(); idx >= 0 {
		if current, ok := m.playlist.Track(idx); ok && current.Path == track.Path {
			current.DurationSecs = dur
			m.playlist.SetTrack(idx, current)
		}
	}
	name := m.writableLoadedPlaylist()
	updater, ok := m.localProvider.(playlistUpdater)
	if !ok || name == "" || track.DirSourced {
		return nil
	}
	return func() tea.Msg {
		_ = updater.UpdatePlaylist(name, func(tracks []playlist.Track) ([]playlist.Track, error) {
			for i := range tracks {
				if tracks[i].DirSourced || tracks[i].Path != track.Path || tracks[i].KnownDurationSecs() != 0 {
					continue
				}
				tracks[i].DurationSecs = dur
				return tracks, nil
			}
			return nil, playlist.ErrPlaylistUnchanged
		})
		return nil
	}
}

// needsEmbeddedMetaRefresh reports whether track is a local file with empty
// embedded lyrics or cover art.
func (m *Model) needsEmbeddedMetaRefresh(track playlist.Track) bool {
	return !track.Stream && plainLocalPath(track.Path) && !m.isCustomStreamURI(track.Path) &&
		(track.EmbeddedLyrics == "" || track.AlbumArtURL == "")
}

// handleEmbeddedMetaRefreshed merges local embedded metadata into the active
// playing track when the stream generation and path still match.
func (m *Model) handleEmbeddedMetaRefreshed(msg embeddedMetaRefreshedMsg) tea.Cmd {
	if msg.gen != m.requests.stream || !m.playingTrackActive || m.playingTrack.Path != msg.path {
		return nil
	}
	prevEmbeddedLyrics := m.playingTrack.EmbeddedLyrics
	prevArtist := m.playingTrack.Artist
	prevTitle := m.playingTrack.Title
	if msg.track.EmbeddedLyrics != "" {
		m.playingTrack.EmbeddedLyrics = msg.track.EmbeddedLyrics
	}
	if msg.track.AlbumArtURL != "" {
		m.playingTrack.AlbumArtURL = msg.track.AlbumArtURL
	}
	if m.playingTrack.Title == "" && msg.track.Title != "" {
		m.playingTrack.Title = msg.track.Title
	}
	if m.playingTrack.Artist == "" && msg.track.Artist != "" {
		m.playingTrack.Artist = msg.track.Artist
	}
	if m.playingTrack.Album == "" && msg.track.Album != "" {
		m.playingTrack.Album = msg.track.Album
	}
	if m.playingTrack.Genre == "" && msg.track.Genre != "" {
		m.playingTrack.Genre = msg.track.Genre
	}
	if m.playingTrack.Year == 0 && msg.track.Year != 0 {
		m.playingTrack.Year = msg.track.Year
	}
	if m.playingTrack.TrackNumber == 0 && msg.track.TrackNumber != 0 {
		m.playingTrack.TrackNumber = msg.track.TrackNumber
	}
	if m.playingTrack.DiscNumber == 0 {
		m.playingTrack.DiscNumber = msg.track.DiscNumber
	}

	lyricsUpdated := m.playingTrack.EmbeddedLyrics != prevEmbeddedLyrics ||
		(m.lyrics.query == "" && (m.playingTrack.Artist != prevArtist || m.playingTrack.Title != prevTitle))
	if !m.lyrics.visible || !lyricsUpdated {
		return nil
	}
	if m.lyrics.query != "" && !m.lyrics.loading && len(m.lyrics.lines) > 0 {
		return nil
	}
	q := lyricsLookupKey(m.playingTrack, m.playingTrack.Artist, m.playingTrack.Title)
	if q == "" {
		return nil
	}
	m.lyrics.query = q
	m.lyrics.loading = true
	m.lyrics.lines = nil
	m.lyrics.err = nil
	m.lyrics.scroll = 0
	return m.fetchLyricsForTrack(m.playingTrack, m.playingTrack.Artist, m.playingTrack.Title)
}

func (m *Model) newLyricsContext() (context.Context, context.CancelFunc) {
	rt := m.ensureRuntime()
	if rt.lyricsCancel == nil {
		rt.lyricsCancel = &cancelSlot{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	rt.lyricsCancel.replace(cancel)
	return ctx, cancel
}

func (m *Model) cancelLyricsRequest() {
	if m.rt != nil && m.rt.lyricsCancel != nil {
		m.rt.lyricsCancel.cancelActive()
	}
}

func (m *Model) closeLyrics() {
	nextRequest(&m.requests.lyrics)
	m.cancelLyricsRequest()
	m.lyrics.loading = false
	m.lyrics.query = ""
	m.lyrics.visible = false
}

// beginPlaybackTrack centralizes metadata refresh and model state reset for a
// new active track. It is used both by explicit playback and by gapless
// transitions, which advance audio without calling playTrack.
func (m *Model) beginPlaybackTrack(track playlist.Track) (playlist.Track, tea.Cmd) {
	m.playingProvider = m.trackSource(track)
	m.listening.decodedRate = 0
	m.resetTitleScroll()
	m.clearArtworkCache()
	nextRequest(&m.requests.stream)
	// A stream still starting for the previous track is refused when it
	// reports back, so it cannot clear the flag. A start that runs in a
	// command sets it again.
	m.buffering = false
	if m.player != nil {
		m.player.CancelSeekYTDL()
		m.player.SetPlaybackGeneration(m.requests.stream)
		m.player.ClearPreload()
	}
	nextRequest(&m.requests.preload)
	m.preloading = false
	m.preloadFailed = ""
	nextRequest(&m.requests.lyrics)
	m.cancelLyricsRequest()
	var metaCmd tea.Cmd
	if m.needsEmbeddedMetaRefresh(track) {
		metaCmd = refreshEmbeddedMetaCmd(track, m.requests.stream)
	}
	context, index := track.PlaybackContext()
	if index < 0 && m.playlist != nil {
		context = m.playlist.Tracks()
		index = m.playlist.Index()
		if index < 0 || index >= len(context) || context[index].Path != track.Path {
			index = trackIndexByPath(context, track.Path)
		}
	}
	m.setPlaybackContext(context, index)
	m.setPlaybackTrack(track)
	positionSec := 0
	if m.resume.path == track.Path {
		positionSec = m.resume.secs
	}
	m.persistPlaybackContext(track, positionSec, time.Now())
	m.missedStart = 0
	cmd := tea.Batch(m.ytdlArtistCmd(track), metaCmd, m.continueQueueCmd(track))
	m.startErr = nil
	m.reconnect = reconnectState{}
	m.streamTitle = ""
	m.pluginStreamTitle = ""
	m.pluginFormat = PluginStreamFormatMsg{}
	m.lyrics.lines = nil
	m.lyrics.err = nil
	m.lyrics.query = ""
	m.lyrics.scroll = 0
	m.lyrics.loading = false
	m.resetSeek()
	if m.lyrics.visible {
		artist, title := trackLyricsArtistTitle(track)
		q := lyricsLookupKey(track, artist, title)
		if q == "" {
			return track, cmd
		}
		m.lyrics.loading = true
		m.lyrics.query = q
		return track, tea.Batch(cmd, m.fetchLyricsForTrack(track, artist, title))
	}
	return track, cmd
}

func (m *Model) fetchLyricsForTrack(track playlist.Track, artist, title string) tea.Cmd {
	ctx, cancel := m.newLyricsContext()
	cmd := fetchTrackLyricsCmd(ctx, track, m.lyricsQuery(track, artist, title), m.lyrics.query, nextRequest(&m.requests.lyrics), m.trackLyricsSources())
	return func() tea.Msg {
		defer cancel()
		return cmd()
	}
}

// togglePlayPause starts playback if stopped, or toggles pause if playing. A
// pause while a track loads or waits for a restart holds that start.
// For live streams and long-paused yt-dlp streams, unpausing reconnects instead
// of playing stale data sitting in OS/decoder buffers from before the pause.
func (m *Model) togglePlayPause() tea.Cmd {
	if m.startPending() {
		if m.startPaused {
			return m.releaseStart()
		}
		m.holdStart()
		return nil
	}
	if !m.player.IsPlaying() {
		if m.playlist.CurrentIsQueued() {
			return m.playCurrentLogicalTrack()
		}
		return m.playCurrentTrack()
	}
	if m.player.IsPaused() {
		track, idx := m.currentPlaybackTrack()
		pausedFor := time.Duration(0)
		if !m.pausedAt.IsZero() {
			pausedFor = time.Since(m.pausedAt)
		}
		if m.currentPlaybackIsLive(track) || shouldReconnectOnUnpause(track, idx, pausedFor) {
			if playlist.IsYTDL(track.Path) && m.player.IsYTDLSeek() {
				return m.reconnectYTDLOnUnpause()
			}
			// The first episode of a feed that loads plays next. A start drops
			// the feed.
			if !m.feedRowLoads() {
				m.pausedAt = time.Time{}
				m.player.Stop()
				return m.playAgain(track)
			}
		}
	}
	m.togglePlayerPause()
	return nil
}

func (m *Model) togglePlayerPause() {
	m.player.TogglePause()
	if m.player.IsPaused() {
		m.pausedAt = time.Now()
		return
	}
	m.pausedAt = time.Time{}
}

// reconnectYTDLOnUnpause restarts the yt-dlp stream of a track after a long
// pause, and the pause ends when the stream is back. A seek that waits or runs
// restarts the stream too, so the pause then ends when the seek lands.
func (m *Model) reconnectYTDLOnUnpause() tea.Cmd {
	m.seek.unpause = true
	if m.seek.timer > 0 {
		m.seek.timer, m.seek.timerFor = 0, 0
		return m.commitPendingSeek()
	}
	if m.seek.inFlight {
		return nil
	}
	m.seek.active = true
	m.seek.targetPos = m.player.Position()
	m.seek.timer = 0
	m.seek.timerFor = 0
	m.seek.grace = 0
	m.seek.graceFor = 0
	m.seek.reconnectGen++
	m.player.CancelSeekYTDL()
	m.status.Activity("Reconnecting stream...", statusTTLMedium)

	// The Update loop unpauses after the reconnect, and only when the same
	// track still plays. A skip, stop, newer reconnect, or seek can come first.
	p, gen, seekGen, reconnectGen := m.player, m.requests.stream, m.seek.gen, m.seek.reconnectGen
	return func() tea.Msg {
		return ytdlUnpauseReconnectMsg{err: p.SeekYTDL(0), gen: gen, seekGen: seekGen, reconnectGen: reconnectGen}
	}
}

// shouldReconnectOnUnpause reports whether unpausing should reconnect and
// restart instead of resuming buffered audio.
func shouldReconnectOnUnpause(track playlist.Track, idx int, pausedFor time.Duration) bool {
	if idx < 0 {
		return false
	}
	// Whether a flagged yt-dlp track is still live depends on the player, so
	// the caller decides that through currentPlaybackIsLive.
	if track.IsLive() && !playlist.IsYTDL(track.Path) {
		return true
	}
	return pausedFor >= ytdlReconnectPauseThreshold && playlist.IsYTDL(track.Path)
}

// leftReportWait bounds how long a start waits for the reports before it. The
// disk can be slow.
const leftReportWait = time.Second

// startPosition returns where track should begin. The returned func may make a
// provider HTTP call, so callers run it on their own goroutine.
func (m *Model) startPosition(track playlist.Track) func() time.Duration {
	if stored := m.storedPosition(track); stored != nil {
		return stored
	}
	hint := time.Duration(0)
	if m.resume.path == track.Path && m.resume.secs > 0 {
		hint = time.Duration(m.resume.secs) * time.Second
	}
	return func() time.Duration { return hint }
}

// storedPosition returns a func that asks the provider of track for its stored
// position, or nil when no provider keeps one. The func may make an HTTP call,
// so callers run it on their own goroutine.
func (m *Model) storedPosition(track playlist.Track) func() time.Duration {
	// Only remote tracks have a server-side position, so a local file never
	// reaches the provider.
	if !track.Stream && !playlist.IsURL(track.Path) {
		return nil
	}
	positioner := m.findTrackPosition(track)
	if positioner == nil {
		return nil
	}
	var reports *reportQueue
	if keepsPlaybackState(positioner) {
		reports = m.reportsTo(positioner)
	}
	return func() time.Duration {
		if reports != nil {
			// The report of the last play can still wait. A replay must not
			// start at the position of an older report.
			reports.wait(leftReportWait)
		}
		return positioner.TrackPosition(track)
	}
}

// clearResume drops the startup hint for track.
func (m *Model) clearResume(track playlist.Track) {
	if m.resume.path == track.Path {
		m.resume.path = ""
		m.resume.secs = 0
	}
}

// savedPosition returns the position to save or report for the playing track
// when the engine is at pos. A track that could not start at its saved
// position plays from the beginning. It keeps the saved position until
// playback passes it or the listener seeks.
func (m *Model) savedPosition(pos time.Duration) time.Duration {
	return max(pos, m.missedStart)
}

// noteStart says that the track plays from its saved position start. A stream
// that cannot seek plays from the beginning instead, and noteStart then keeps
// the position that a provider stored. A station has no position, and one
// without a live flag can have a resume hint, so the hint does not count.
func (m *Model) noteStart(track playlist.Track, start time.Duration) {
	switch {
	case start < time.Second:
	case m.player.Position() >= start-time.Second:
		// A restart goes on with the same play.
		if m.reconnect.attempts == 0 {
			m.reconnect.failedAt = start
			m.status.Showf(statusTTLDefault, "Resumed at %s", formatClock(start))
		}
	case !m.player.Seekable() && !track.IsLive() && m.findTrackPosition(track) != nil:
		m.missStart(track, start, errors.New("the stream cannot seek"))
	}
}

// missStart keeps the saved position start of a track that plays from the
// beginning, and tells the listener why.
func (m *Model) missStart(track playlist.Track, start time.Duration, err error) {
	m.missedStart = start
	applog.Warn("resume %q at %s: %v", playlist.WithoutLogin(track.Path), formatClock(start), err)
	m.status.Warningf(statusTTLLong, "Couldn't resume at %s; playing from the start: %s", formatClock(start), err)
}

// applyResume seeks to the saved resume position if the current track matches
// and playback did not already start there. A seek that restarts a decoder, as
// for yt-dlp or a network stream, runs in the returned command so the network
// never blocks Update.
func (m *Model) applyResume() tea.Cmd {
	track, _ := m.currentPlaybackTrack()
	// The engine could not start at the saved position. The same seek would
	// fail again, so spend the hint and tell the listener.
	if start, err := m.player.MissedStart(); err != nil {
		m.clearResume(track)
		m.missStart(track, start, err)
		return nil
	}
	// secs == 0 is indistinguishable from "never played"; skip resume.
	if m.resume.path == "" || m.resume.secs <= 0 {
		return nil
	}
	if track.Path != m.resume.path {
		return nil
	}
	// PlayAt already started at the provider's position, so spend the hint
	// without seeking rather than overriding that with a stale value.
	if m.findTrackPosition(track) != nil {
		m.clearResume(track)
		return nil
	}
	// Only seek if the player reports the stream is seekable; otherwise the
	// seek is a no-op that returns nil, which we must not mistake for success.
	if !m.player.Seekable() {
		return nil
	}
	target := m.clampPosition(time.Duration(m.resume.secs) * time.Second)
	// A seekable decoder already started at the hint and can play on past it
	// before this runs. A second seek would restart a local ffmpeg decoder, so
	// spend the hint here.
	if m.player.Position() >= target-time.Second {
		m.clearResume(track)
		return nil
	}
	if m.needsDebouncedSeek() {
		// The saved position stays until the seek lands, also when it fails.
		m.missedStart = target
		m.seek.active = true
		m.seek.inFlight = true
		m.seek.pending = false
		m.seek.targetPos = target
		m.seek.timer = 0
		m.seek.timerFor = 0
		if m.player.IsYTDLSeek() {
			m.player.CancelSeekYTDL()
		}
		m.status.Activityf(statusTTLLong, "Resuming at %s…", formatClock(target))
		return m.seekCmd(target, true)
	}
	if err := m.player.Seek(target - m.player.Position()); err == nil {
		m.resume.path = ""
		m.resume.secs = 0
	}
	return nil
}
