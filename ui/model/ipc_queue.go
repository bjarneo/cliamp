package model

import (
	"context"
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
		favorite := m.trackFavoriteLookup(true)
		page := pageSlice(m.playlist.Tracks(), p.Offset, p.Limit, defaultPageLimit, func(i int, track playlist.Track) ipc.Track {
			return ipcTrack(track, i, m.playlist.QueuePosition(i), favorite(track))
		})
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
		j.fail(ipc.Errorf(ipc.CodeUnavailable, "this runtime does not serve %s", method))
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
	next, play, revision := p.Next, p.Play, p.IfRevision
	apply := func(m *Model, tracks []playlist.Track, err error) tea.Cmd {
		if err != nil {
			j.fail(ipc.Errorf(ipc.CodeFailed, "%v", err))
			return nil
		}
		return m.ipcInsert(j, tracks, next, play, revision)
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
	paths := p.Paths
	return ipcApply(j, func(ctx context.Context) ([]playlist.Track, error) {
		return resolvePaths(ctx, paths)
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

// ipcInsert adds resolved tracks to the queue. next puts them in the
// play-next order. play starts the first one now.
func (m *Model) ipcInsert(j ipcJob, tracks []playlist.Track, next, play bool, revision *uint64) tea.Cmd {
	if !j.active() {
		return nil
	}
	if len(tracks) == 0 {
		j.fail(ipc.Errorf(ipc.CodeFailed, "found no playable tracks"))
		return nil
	}
	// The paths can take seconds to resolve, so the revision is checked
	// again before the edit.
	if revision != nil && *revision != m.playlist.Revision() {
		j.fail(revisionConflict(m.playlist.Revision()))
		return nil
	}
	first := m.appendTracks(tracks...)
	if next {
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
		m.stopPlayback()
		m.clearPreload()
		m.playlist.SetIndex(first)
		m.plCursor = first
		m.adjustScroll()
		cmd = m.playCurrentTrack()
	} else {
		cmd = m.rearmStalePreload()
	}
	favorite := m.trackFavoriteLookup(true)
	shown := tracks[:min(len(tracks), maxIPCAddedItems)]
	items := make([]ipc.Track, len(shown))
	for i, track := range shown {
		items[i] = ipcTrack(track, first+i, m.playlist.QueuePosition(first+i), favorite(track))
	}
	j.finish(ipc.AddResult{Added: len(tracks), Index: first, Items: items, State: m.ipcState()}, nil)
	return cmd
}

// ipcQueueLoad replaces the queue with a playlist or an album of a provider
// and plays it. A newer load makes an older one fail with conflict.
func (m *Model) ipcQueueLoad(j ipcJob, p ipc.Params) tea.Cmd {
	key := p.Provider
	if key == "" {
		key = providerKeyLocal
	}
	entry, ok := m.ipcProvider(key)
	if !ok {
		j.fail(unknownProvider(key))
		return nil
	}
	start := 0
	if p.Index != nil {
		start = *p.Index
	}
	gen := nextRequest(&m.ipcProviderLoadGen)
	name := entry.Provider.Name()
	loaded, source := p.Playlist, entry.Key+":"+p.Playlist
	fetch := func(context.Context) ([]playlist.Track, error) { return entry.Provider.Tracks(p.Playlist) }
	if p.Album != "" {
		loader, ok := provider.As[provider.AlbumTrackLoader](entry.Provider)
		if !ok {
			j.fail(unsupported(entry, "albums"))
			return nil
		}
		album := p.Album
		loaded, source = "album:"+album, entry.Key+":album:"+album
		fetch = func(context.Context) ([]playlist.Track, error) { return loader.AlbumTracks(album) }
	}
	return ipcApply(j, fetch, func(m *Model, tracks []playlist.Track, err error) tea.Cmd {
		switch {
		case !j.active():
			// The client canceled the load, so the queue stays.
			return nil
		case gen != m.ipcProviderLoadGen:
			j.fail(ipc.Errorf(ipc.CodeConflict, "a newer queue.load replaced this one"))
			return nil
		case err != nil:
			j.fail(ipc.Errorf(ipc.CodeFailed, "%v", err))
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
		m.setLoadedLocalPlaylist(name, loaded)
		if m.loadedPlaylist == "" {
			m.playlistSource = source
		}
		m.setHeaderStateFromTracks(tracks)
		m.plCursor = start
		cmd := m.playCurrentTrack()
		favorite := m.trackFavoriteLookup(true)
		shown := tracks[:min(len(tracks), maxIPCAddedItems)]
		items := make([]ipc.Track, len(shown))
		for i, track := range shown {
			items[i] = ipcTrack(track, i, 0, favorite(track))
		}
		j.finish(ipc.AddResult{Added: len(tracks), Index: 0, Items: items, State: m.ipcState()}, nil)
		return cmd
	})
}
