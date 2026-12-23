package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/resolve"
)

const (
	// maxIPCAddedItems bounds the tracks that queue.add and queue.load list
	// in their result, so a large folder stays inside the frame limit.
	maxIPCAddedItems = 200
	defaultPageLimit = 100
	// feedResolveTimeout bounds the expansion of a feed track. A deadline
	// after the first episodes still returns them.
	feedResolveTimeout = 30 * time.Second
)

// makePage returns a page of items that starts at offset. total is the
// length of the whole list, or -1 when the source does not know it. Then
// more tells whether a next page exists.
func makePage[T any](items []T, offset, total int, more bool) ipc.Page[T] {
	page := ipc.Page[T]{Items: items, Offset: offset}
	if page.Items == nil {
		page.Items = []T{}
	}
	if total >= 0 {
		page.Total = &total
		more = offset+len(items) < total
	}
	if more && len(items) > 0 {
		next := offset + len(items)
		page.NextOffset = &next
	}
	return page
}

// pageWindow returns the slice bounds of a page of a list of total items.
func pageWindow(total, offset, limit, fallback int) (start, end int) {
	if limit <= 0 {
		limit = fallback
	}
	start = min(max(offset, 0), total)
	return start, min(total, start+limit)
}

// pageSlice returns a page of a list that the Model holds in full.
func pageSlice[T, U any](items []T, offset, limit, fallback int, convert func(int, T) U) ipc.Page[U] {
	start, end := pageWindow(len(items), offset, limit, fallback)
	out := make([]U, 0, end-start)
	for i := start; i < end; i++ {
		out = append(out, convert(i, items[i]))
	}
	return makePage(out, start, len(items), false)
}

func (m *Model) ipcQueue(j ipcJob, method string, p ipc.Params) tea.Cmd {
	var cmd tea.Cmd
	switch method {
	case "queue.list":
		// Only the page is copied. A copy of a long queue would hold up
		// the Update loop on each page.
		total := m.playlist.Len()
		start, end := pageWindow(total, p.Offset, p.Limit, defaultPageLimit)
		tracks, playNext := m.playlist.TrackWindow(start, end-start)
		favorite := m.trackFavoriteLookup(true)
		items := make([]ipc.Track, len(tracks))
		for i, track := range tracks {
			items[i] = ipcTrack(track, start+i, playNext[i], favorite(track))
		}
		page := makePage(items, start, total, false)
		j.finish(ipc.QueuePage{Page: page, Index: m.playlist.Index(), Revision: m.playlist.Revision()}, nil)
		return nil
	case "queue.add":
		return m.ipcQueueAdd(j, p)
	case "queue.load":
		return m.ipcQueueLoad(j, p)
	case "queue.play":
		if *p.Index >= m.playlist.Len() {
			j.fail(indexError(*p.Index, m.playlist.Len(), "the queue"))
			return nil
		}
		cmd = m.playIndex(*p.Index)
	case "queue.remove":
		if *p.Index >= m.playlist.Len() {
			j.fail(indexError(*p.Index, m.playlist.Len(), "the queue"))
			return nil
		}
		var err error
		if cmd, err = m.removeTrack(*p.Index, false); err != nil {
			j.fail(queueEditError(err))
			return nil
		}
	case "queue.move":
		if length := m.playlist.Len(); *p.From >= length || *p.To >= length {
			j.fail(indexError(max(*p.From, *p.To), length, "the queue"))
			return nil
		}
		var err error
		if cmd, err = m.moveTrack(*p.From, *p.To); err != nil {
			j.fail(queueEditError(err))
			return nil
		}
	case "queue.reverse":
		var err error
		if cmd, err = m.reverseTracks(); err != nil {
			j.fail(queueEditError(err))
			return nil
		}
	case "queue.clear":
		m.stopPlayback()
		m.retireTracksPaging()
		m.replacePlaylist(nil)
		m.clearLoadedPlaylist()
		m.setHeaderStateFromTracks(nil)
		m.plCursor, m.plScroll = 0, 0
	case "queue.shuffle":
		cmd = m.setShuffle(switchTo(p.Enabled, m.playlist.Shuffled()))
	case "queue.repeat":
		mode := (m.playlist.Repeat() + 1) % (playlist.RepeatOne + 1)
		switch strings.ToLower(p.Mode) {
		case "off":
			mode = playlist.RepeatOff
		case "all":
			mode = playlist.RepeatAll
		case "one":
			mode = playlist.RepeatOne
		}
		cmd = m.setRepeat(mode)
	default:
		j.fail(unserved(method))
		return nil
	}
	m.succeedWithState(j)
	return cmd
}

func (m *Model) ipcPlayNext(j ipcJob, method string, p ipc.Params) tea.Cmd {
	switch method {
	case "playnext.list":
		favorite := m.trackFavoriteLookup(true)
		page := pageSlice(m.playlist.QueueEntries(), p.Offset, p.Limit, defaultPageLimit, func(i int, entry playlist.QueueEntry) ipc.Track {
			return ipcTrack(entry.Track, entry.TrackIndex, i+1, favorite(entry.Track))
		})
		j.finish(page, nil)
		return nil
	case "playnext.add":
		if *p.Index >= m.playlist.Len() {
			j.fail(indexError(*p.Index, m.playlist.Len(), "the queue"))
			return nil
		}
		m.playlist.Queue(*p.Index)
	case "playnext.remove":
		if *p.Index >= m.playlist.QueueLen() {
			j.fail(indexError(*p.Index, m.playlist.QueueLen(), "the play-next order"))
			return nil
		}
		m.playlist.RemoveQueueAt(*p.Index)
	case "playnext.move":
		length := m.playlist.QueueLen()
		if *p.From >= length || *p.To >= length {
			j.fail(indexError(max(*p.From, *p.To), length, "the play-next order"))
			return nil
		}
		m.playlist.MoveQueue(*p.From, *p.To)
	case "playnext.clear":
		m.playlist.ClearQueue()
	}
	m.normalizeQueueOverlay()
	cmd := m.rearmStalePreload()
	m.succeedWithState(j)
	return cmd
}

// checkQueuePath refuses a local path that is not absolute, because the
// server does not share the working directory of the client. A URL and a URI
// such as ssh://host/music or spotify:track:id are not local paths.
func checkQueuePath(path string) *ipc.Error {
	if playlist.IsURL(path) || resolve.URIScheme(path) != "" || filepath.IsAbs(path) {
		return nil
	}
	return ipc.Errorf(ipc.CodeInvalidParams, "path %q is not absolute: give an absolute path or a URL", path)
}

// ipcQueueAdd resolves paths as the command line does, or takes tracks as
// described, and adds them to the queue. A feed track expands to its
// episodes first, because a feed placeholder in the queue would make the
// player replace the queue when it plays.
func (m *Model) ipcQueueAdd(j ipcJob, p ipc.Params) tea.Cmd {
	// Links resolve in parallel. Commit them in request order, even if a
	// faster URL resolves first or the user cancels a link in the middle.
	var earlier []<-chan struct{}
	if p.Next && p.PlayIfStopped && !p.Play {
		for _, done := range m.ipcQueueLinks {
			select {
			case <-done:
			default:
				earlier = append(earlier, done)
			}
		}
		m.ipcQueueLinks = append(earlier, j.ctx.Done())
	}
	apply := func(m *Model, tracks []playlist.Track, err error) tea.Cmd {
		if err != nil {
			j.fail(failed(err))
			return nil
		}
		if len(earlier) == 0 {
			return m.ipcInsert(j, tracks, p)
		}
		return func() tea.Msg {
			for _, done := range earlier {
				select {
				case <-done:
				case <-j.ctx.Done():
					return nil
				}
			}
			return ipcDoneMsg{apply: func(m *Model) tea.Cmd { return m.ipcInsert(j, tracks, p) }}
		}
	}
	if len(p.Tracks) > 0 {
		tracks := make([]playlist.Track, len(p.Tracks))
		feeds := false
		for i, info := range p.Tracks {
			tracks[i] = ipcTrackToPlaylist(info)
			feeds = feeds || tracks[i].Feed
		}
		if !feeds {
			return apply(m, tracks, nil)
		}
		return ipcApply(j, func(ctx context.Context) ([]playlist.Track, error) {
			return expandFeeds(ctx, tracks)
		}, apply)
	}
	for _, path := range p.Paths {
		if failure := checkQueuePath(path); failure != nil {
			j.fail(failure)
			return nil
		}
	}
	return ipcApply(j, func(ctx context.Context) ([]playlist.Track, error) {
		return resolvePaths(ctx, p.Paths)
	}, apply)
}

// resolvePaths resolves paths as the command line arguments resolve: files,
// folders, globs, playlist files, feeds, remote playlists and video pages.
func resolvePaths(ctx context.Context, paths []string) ([]playlist.Track, error) {
	return resolve.PathsContext(ctx, paths)
}

// expandFeeds replaces each feed track with the episodes of its feed.
func expandFeeds(ctx context.Context, tracks []playlist.Track) ([]playlist.Track, error) {
	var out []playlist.Track
	for _, track := range tracks {
		if !track.Feed {
			out = append(out, track)
			continue
		}
		feedCtx, cancel := context.WithTimeout(ctx, feedResolveTimeout)
		episodes, err := resolve.Feed(feedCtx, track.Path)
		cancel()
		if len(episodes) == 0 {
			if err == nil {
				err = errors.New("no playable episodes found in feed")
			}
			return nil, fmt.Errorf("resolve the feed %s: %w", track.Path, err)
		}
		out = append(out, episodes...)
	}
	return out, ctx.Err()
}

// ipcInsert checks playback and the queue revision after the paths resolve.
func (m *Model) ipcInsert(j ipcJob, tracks []playlist.Track, p ipc.Params) tea.Cmd {
	if !j.active() {
		return nil
	}
	if len(tracks) == 0 {
		failure := ipc.Errorf(ipc.CodeFailed, "found no playable tracks")
		failure.Data = json.RawMessage(`{"added":0}`)
		j.fail(failure)
		return nil
	}
	if p.IfRevision != nil && m.playlist.ChangedSince(*p.IfRevision) {
		j.fail(revisionConflict(m.playlist.Revision()))
		return nil
	}
	play := p.Play || (p.PlayIfStopped && m.idleForNewTrack())
	first := m.appendTracks(tracks...)
	if p.Next {
		// The first track of a play call starts now, so only the rest go
		// in the play-next order.
		start := first
		if play {
			start++
		}
		for i := start; i < first+len(tracks); i++ {
			m.playlist.Queue(i)
		}
		m.normalizeQueueOverlay()
	}
	var cmd tea.Cmd
	if play {
		if p.Play {
			m.stopPlayback()
		}
		m.playlist.SelectAdded(first)
		cmd = m.playCurrentTrack()
	} else {
		cmd = m.rearmStalePreload()
	}
	j.finish(m.ipcAddResult(tracks, first), nil)
	return cmd
}

// ipcAddResult returns the result of queue.add and queue.load for tracks
// that the queue holds from index first. It lists at most maxIPCAddedItems
// of them.
func (m *Model) ipcAddResult(tracks []playlist.Track, first int) ipc.AddResult {
	favorite := m.trackFavoriteLookup(true)
	items := make([]ipc.Track, min(len(tracks), maxIPCAddedItems))
	for i := range items {
		items[i] = ipcTrack(tracks[i], first+i, m.playlist.QueuePosition(first+i), favorite(tracks[i]))
	}
	return ipc.AddResult{Added: len(tracks), Index: first, Items: items, State: m.ipcState()}
}

// ipcQueueLoad replaces the queue with a playlist or an album of a provider
// and plays it. Without an index, a playlist continues at the position that
// the provider stored. A newer load makes an older one fail with conflict.
func (m *Model) ipcQueueLoad(j ipcJob, p ipc.Params) tea.Cmd {
	entry, failure := m.ipcProvider(p.Provider)
	if failure != nil {
		j.fail(failure)
		return nil
	}
	start := 0
	if p.Index != nil {
		start = *p.Index
	}
	gen := nextRequest(&m.ipcProviderLoadGen)
	name := entry.Provider.Name()
	loaded, source := p.Playlist, entry.Key+":"+p.Playlist
	fetch := func(ctx context.Context) ([]playlist.Track, error) {
		return loadTracks(ctx, entry.Provider, p.Playlist)
	}
	if p.Album != "" {
		loader, ok := provider.As[provider.AlbumTrackLoader](entry.Provider)
		if !ok {
			j.fail(unsupported(entry, "albums"))
			return nil
		}
		loaded, source = "album:"+p.Album, entry.Key+":album:"+p.Album
		fetch = func(ctx context.Context) ([]playlist.Track, error) { return loadAlbumTracks(ctx, loader, p.Album) }
	}
	expanded, resumeAt := false, time.Duration(0)
	return ipcApply(j, func(ctx context.Context) ([]playlist.Track, error) {
		tracks, err := fetch(ctx)
		// A station is a list of 1 track. When its URL is a list of channels,
		// the queue gets each channel. A list with 1 stream keeps its row.
		if len(tracks) == 1 {
			if channels, _ := resolveWrapperURLs(tracks); len(channels) > 1 {
				tracks, expanded = channels, true
			}
		}
		if err == nil && p.Index == nil && p.Album == "" {
			start, resumeAt = resumeTarget(entry.Provider, p.Playlist, tracks)
		}
		return tracks, err
	}, func(m *Model, tracks []playlist.Track, err error) tea.Cmd {
		switch {
		case !j.active():
			// The client canceled the load, so the queue stays.
			return nil
		case gen != m.ipcProviderLoadGen:
			j.fail(ipc.Errorf(ipc.CodeConflict, "a newer queue.load replaced this one"))
			return nil
		case err != nil:
			j.fail(refused(err))
			return nil
		case start > 0 && start >= len(tracks):
			j.fail(indexError(start, len(tracks), "the list"))
			return nil
		}
		// The load replaces the queue, so a paged load in flight must
		// stop. Its later pages would otherwise add to the new list.
		m.retireTracksPaging()
		if len(tracks) == 0 {
			m.stopPlayback()
		}
		m.replacePlaylistAt(tracks, start)
		m.clearLoadedPlaylist()
		if !expanded {
			m.setLoadedLocalPlaylist(name, loaded)
		}
		if m.loadedPlaylist == "" {
			m.playlistSource = source
		}
		m.setHeaderStateFromTracks(tracks)
		m.plCursor = start
		if resumeAt > 0 {
			m.SetResume(tracks[start].Path, int(resumeAt.Seconds()))
		}
		cmd := m.playCurrentTrack()
		j.finish(m.ipcAddResult(tracks, 0), nil)
		return cmd
	})
}
