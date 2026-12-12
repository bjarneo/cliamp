package model

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/lyrics"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/resolve"
	"github.com/bjarneo/cliamp/tracksave"
)

// maxIPCResponseTracks caps the number of rows returned in one IPC response
// so large playlists stay inside the frame size limit.
const maxIPCResponseTracks = 200

func capIPCItems[T any](items []T) []T {
	if len(items) > maxIPCResponseTracks {
		return items[:maxIPCResponseTracks]
	}
	return items
}

// ipcLibraryRequest carries a provider or saved-playlist operation to
// handleIPCLibrary. Reply receives the result of the job.
type ipcLibraryRequest struct {
	Op       string
	Provider string
	Playlist string
	Query    string
	Artist   string
	Album    string
	Sort     string
	Offset   int
	Limit    int
	Index    int
	NewName  string
	Track    *ipc.TrackInfo
	Tracks   []ipc.TrackInfo
	Context  context.Context
	Reply    chan ipc.Response
	Jobs     *ipc.JobStore
	JobID    string
}

// ipcURLRequest carries url.load to handleIPCURL. Play starts the first
// added track even when something already plays. Without it the URL is
// appended and plays only when the player was idle.
type ipcURLRequest struct {
	URL     string
	Play    bool
	Context context.Context
	Reply   chan ipc.Response
	Jobs    *ipc.JobStore
	JobID   string
}

// ipcSaveRequest, ipcLyricsRequest and ipcHistoryRequest carry the save,
// lyrics, history and history.clear operations.
type ipcSaveRequest struct {
	Context context.Context
	Reply   chan ipc.Response
}

type ipcLyricsRequest struct {
	Context context.Context
	Reply   chan ipc.Response
}

type ipcHistoryRequest struct {
	Op    string
	Limit int
	Reply chan ipc.Response
}

type ipcProviderLoadResult struct {
	request  ipcLibraryRequest
	gen      uint64
	tracks   []playlist.Track
	provider string // Name of the provider that served the tracks
	loaded   string
	source   string // Provider key and ID for the runtime snapshot
	start    int    // Index of the track that playback starts on
	err      error
}

// ipcPlaylistRenamedMsg tells Update that an IPC rename of a playlist of the
// named provider succeeded. Update follows the rename, then replies.
type ipcPlaylistRenamedMsg struct {
	provider         string
	oldName, newName string
	reply            chan ipc.Response
}

// ipcHistoryClearedMsg tells Update that IPC history.clear emptied the
// history. Update refreshes the views of it, then replies.
type ipcHistoryClearedMsg struct {
	reply chan ipc.Response
}

type ipcURLLoadResult struct {
	request ipcURLRequest
	tracks  []playlist.Track
	err     error
}

type ipcFeedLoadResult struct {
	op       string
	feed     playlist.Track
	jobs     *ipc.JobStore
	jobID    string
	revision *uint64
	tracks   []playlist.Track
	err      error
}

// handleIPCURL resolves the URL of request in a command. A job.cancel request
// or an IPC server shutdown cancels the request context, which stops the
// resolve.
func (m *Model) handleIPCURL(request ipcURLRequest) tea.Cmd {
	return func() tea.Msg {
		tracks, err := resolve.URLContext(requestContext(request.Context), request.URL)
		return ipcURLLoadResult{request: request, tracks: tracks, err: err}
	}
}

func (m *Model) finishIPCJob(jobs *ipc.JobStore, jobID string, reply chan ipc.Response, resp ipc.Response) {
	if jobs != nil && jobID != "" {
		m.completeV2Job(jobs, jobID, resp)
		return
	}
	if reply != nil {
		reply <- resp
	}
}

func (m *Model) failIPCJob(jobs *ipc.JobStore, jobID string, reply chan ipc.Response, v2Err *ipc.V2Error, detail string) {
	if jobs != nil && jobID != "" {
		v2Err.Detail = detail
		m.failV2Job(jobs, jobID, v2Err)
		return
	}
	if reply != nil {
		reply <- ipc.Response{OK: false, Error: detail}
	}
}

func (m *Model) handleIPCURLResult(result ipcURLLoadResult) tea.Cmd {
	if result.request.Jobs != nil && result.request.JobID != "" {
		ctx, ok := result.request.Jobs.Context(result.request.JobID)
		if !ok || ctx.Err() != nil {
			return nil
		}
	} else if result.request.Context != nil && result.request.Context.Err() != nil {
		return nil
	}
	if result.err != nil {
		m.failIPCJob(result.request.Jobs, result.request.JobID, result.request.Reply, v2InternalError(), result.err.Error())
		return nil
	}
	if len(result.tracks) == 0 {
		m.failIPCJob(result.request.Jobs, result.request.JobID, result.request.Reply, v2InternalError(), "no tracks found at URL")
		return nil
	}
	// A Play request jumps to the first newly added track, so a caller that
	// asked to play a URL hears it even when something is already playing.
	// Without it the tracks are appended and only start when the player is
	// idle, which is the right default for a plain append.
	wasIdle := m.idleForNewTrack()
	start := m.appendTracks(result.tracks...)
	var cmd tea.Cmd
	if result.request.Play {
		m.stopPlayback()
		m.clearPreload()
		m.playlist.SetIndex(start)
		m.plCursor = start
		m.adjustScroll()
		cmd = m.playCurrentTrack()
	} else if wasIdle {
		m.playlist.SetIndex(start)
		m.plCursor = start
		m.adjustScroll()
		cmd = m.playCurrentTrack()
	}
	resp := ipc.Response{
		OK:     true,
		Tracks: ipcTrackInfos(capIPCItems(result.tracks), 0, m.trackFavoriteLookup(true)),
		Total:  len(result.tracks),
	}
	m.finishIPCJob(result.request.Jobs, result.request.JobID, result.request.Reply, resp)
	return cmd
}

func (m *Model) handleIPCSave(request ipcSaveRequest) tea.Cmd {
	track, index := m.currentPlaybackTrack()
	if index < 0 {
		request.Reply <- ipc.Response{OK: false, Error: "nothing to save"}
		return nil
	}
	directory := m.downloadsDirectory
	return func() tea.Msg {
		path, err := tracksave.SaveTo(requestContext(request.Context), track, directory)
		if err != nil {
			request.Reply <- ipc.Response{OK: false, Error: err.Error()}
		} else {
			request.Reply <- ipc.Response{OK: true, Output: path}
		}
		return nil
	}
}

func ipcFeedLoadCmd(ctx context.Context, op string, feed playlist.Track, jobs *ipc.JobStore, jobID string, revision *uint64) tea.Cmd {
	return func() tea.Msg {
		resolveCtx, cancel := context.WithTimeout(requestContext(ctx), 30*time.Second)
		defer cancel()
		tracks, err := resolve.Feed(resolveCtx, feed.Path)
		// A deadline past the first episodes still returns them; only a cancellation drops them.
		if err == nil && errors.Is(resolveCtx.Err(), context.Canceled) {
			err = resolveCtx.Err()
		}
		return ipcFeedLoadResult{
			op: op, feed: feed, jobs: jobs, jobID: jobID, revision: revision,
			tracks: tracks, err: err,
		}
	}
}

func (m *Model) handleIPCFeedLoad(result ipcFeedLoadResult) tea.Cmd {
	ctx, ok := result.jobs.Context(result.jobID)
	if !ok || ctx.Err() != nil {
		return nil
	}
	if result.err == nil && len(result.tracks) == 0 {
		result.err = fmt.Errorf("no playable episodes found in feed")
	}
	if result.err != nil {
		err := v2InternalError()
		err.Detail = result.err.Error()
		m.failV2Job(result.jobs, result.jobID, err)
		return nil
	}
	if result.revision != nil && *result.revision != m.playlist.Revision() {
		m.failV2Job(result.jobs, result.jobID, v2ConflictError())
		return nil
	}
	// Expand before touching the playlist: playing a feed placeholder would
	// invoke the legacy feed resolver, which replaces the entire playlist.
	var cmd tea.Cmd
	if result.op == "track.play" {
		cmd = m.playAlbumImmediate(result.feed, result.tracks)
	} else {
		cmd = m.queueAlbumNext(result.feed, result.tracks)
	}
	// Capture completion with this mutation, not in a later waiter update.
	m.completeV2Job(result.jobs, result.jobID, m.v2PlaylistResponse())
	return cmd
}

func (m *Model) handleIPCLibrary(request ipcLibraryRequest) tea.Cmd {
	if request.Context != nil && request.Context.Err() != nil {
		return nil
	}
	if request.Op == "provider.list" {
		items := make([]ipc.ProviderInfo, 0, len(m.providers))
		for _, entry := range m.providers {
			_, searchable := provider.As[provider.Searcher](entry.Provider)
			if _, ok := entry.Provider.(stationSearcher); ok {
				searchable = true
			}
			_, browseArtists := provider.As[provider.ArtistBrowser](entry.Provider)
			_, browseAlbums := provider.As[provider.AlbumBrowser](entry.Provider)
			_, catalog := entry.Provider.(provider.CatalogLoader)
			items = append(items, ipc.ProviderInfo{Key: entry.Key, Name: entry.Name, Searchable: searchable, BrowseArtists: browseArtists, BrowseAlbums: browseAlbums, Catalog: catalog})
		}
		request.Reply <- ipc.Response{OK: true, Providers: items}
		return nil
	}

	entry, ok := m.ipcProvider(request.Provider)
	if !ok {
		m.failIPCJob(request.Jobs, request.JobID, request.Reply, v2InternalError(), fmt.Sprintf("unknown provider %q", request.Provider))
		return nil
	}

	switch request.Op {
	case "playlist.create":
		creator, ok := provider.As[provider.PlaylistCreator](entry.Provider)
		if !ok {
			request.Reply <- ipc.Response{OK: false, Error: "provider does not support playlist creation"}
			return nil
		}
		return func() tea.Msg {
			if request.Context != nil && request.Context.Err() != nil {
				return nil
			}
			_, err := creator.CreatePlaylist(requestContext(request.Context), request.Playlist)
			request.Reply <- ipcResponseError(err)
			return nil
		}
	case "playlist.rename":
		renamer, ok := provider.As[provider.PlaylistRenamer](entry.Provider)
		if !ok {
			request.Reply <- ipc.Response{OK: false, Error: "provider does not support playlist renaming"}
			return nil
		}
		return func() tea.Msg {
			if request.Context != nil && request.Context.Err() != nil {
				return nil
			}
			if err := renamer.RenamePlaylist(request.Playlist, request.NewName); err != nil {
				request.Reply <- ipcResponseError(err)
				return nil
			}
			return ipcPlaylistRenamedMsg{provider: entry.Provider.Name(), oldName: request.Playlist, newName: request.NewName, reply: request.Reply}
		}
	case "playlist.delete":
		deleter, ok := provider.As[provider.PlaylistDeleter](entry.Provider)
		if !ok {
			request.Reply <- ipc.Response{OK: false, Error: "provider does not support playlist deletion"}
			return nil
		}
		return ipcMutationCmd(request.Context, request.Reply, func() error { return deleter.DeletePlaylist(request.Playlist) })
	case "playlist.remove":
		deleter, ok := provider.As[provider.PlaylistDeleter](entry.Provider)
		if !ok {
			request.Reply <- ipc.Response{OK: false, Error: "provider does not support removing tracks"}
			return nil
		}
		return ipcMutationCmd(request.Context, request.Reply, func() error { return deleter.RemoveTrack(request.Playlist, request.Index) })
	case "playlist.add":
		writer, ok := provider.As[provider.PlaylistWriter](entry.Provider)
		if !ok || request.Track == nil {
			request.Reply <- ipc.Response{OK: false, Error: "provider does not support adding this track"}
			return nil
		}
		track := ipcTrackFromInfo(*request.Track)
		return ipcMutationCmd(request.Context, request.Reply, func() error {
			return writer.AddTrackToPlaylist(requestContext(request.Context), request.Playlist, track)
		})
	case "playlist.add_many":
		if len(request.Tracks) == 0 {
			request.Reply <- ipc.Response{OK: false, Error: "tracks are required"}
			return nil
		}
		tracks := make([]playlist.Track, len(request.Tracks))
		for i, info := range request.Tracks {
			tracks[i] = ipcTrackFromInfo(info)
		}
		return func() tea.Msg {
			if request.Context != nil && request.Context.Err() != nil {
				return nil
			}
			added, skipped, err := provider.AddTracks(requestContext(request.Context), entry.Provider, request.Playlist, tracks)
			if err != nil {
				request.Reply <- ipcResponseError(err)
			} else {
				request.Reply <- ipc.Response{OK: true, Total: added, Items: []string{fmt.Sprintf("skipped:%d", skipped)}}
			}
			return nil
		}
	case "playlist.replace":
		if len(request.Tracks) == 0 {
			request.Reply <- ipc.Response{OK: false, Error: "tracks are required"}
			return nil
		}
		saver, ok := provider.As[provider.PlaylistSaver](entry.Provider)
		if !ok {
			request.Reply <- ipc.Response{OK: false, Error: "provider does not support replacing playlists"}
			return nil
		}
		tracks := make([]playlist.Track, len(request.Tracks))
		for i, info := range request.Tracks {
			tracks[i] = ipcTrackFromInfo(info)
		}
		return ipcMutationCmd(request.Context, request.Reply, func() error { return saver.SavePlaylist(request.Playlist, tracks) })
	case "playlist.bookmark":
		// playlist.bookmark keeps its name for old scripts. It toggles the ♥
		// favorite of the track, as f does. The track can come from the queue
		// or from a provider list, so the saved rule applies only to a queue row.
		if request.Track == nil {
			request.Reply <- ipc.Response{OK: false, Error: "track is required"}
			return nil
		}
		track := ipcTrackFromInfo(*request.Track)
		cmd, err := m.togglePlaylistTrackFavorite(track, m.savedPlaylistRow(track))
		request.Reply <- ipcResponseError(err)
		return cmd
	case "provider.playlists":
		return func() tea.Msg {
			items, err := ipcProviderPlaylistInfos(entry)
			if err != nil && len(items) == 0 {
				request.Reply <- ipc.Response{OK: false, Error: err.Error()}
				return nil
			}
			page, total := ipcPage(items, request.Offset, request.Limit, 200)
			// Rows with an error means a partial list: send the rows, and
			// carry the reason so a client can tell it is not the whole set.
			resp := ipc.Response{OK: true, Playlists: page, Total: total}
			if err != nil {
				resp.Error = err.Error()
			}
			request.Reply <- resp
			return nil
		}
	case "provider.catalog":
		loader, ok := entry.Provider.(provider.CatalogLoader)
		if !ok {
			request.Reply <- ipc.Response{OK: false, Error: "provider does not support catalog paging"}
			return nil
		}
		return func() tea.Msg {
			limit := request.Limit
			if limit <= 0 || limit > 200 {
				limit = 50
			}
			added, err := loader.LoadCatalogPage(request.Offset, limit)
			if err != nil {
				request.Reply <- ipcResponseError(err)
				return nil
			}
			items, err := ipcProviderPlaylistInfos(entry)
			if err != nil {
				request.Reply <- ipcResponseError(err)
				return nil
			}
			request.Reply <- ipc.Response{OK: true, Playlists: capIPCItems(items), Total: added}
			return nil
		}
	case "provider.tracks":
		favorite := m.trackFavoriteLookup(false)
		if window, ok := provider.As[provider.TrackWindow](entry.Provider); ok {
			return func() tea.Msg {
				limit := request.Limit
				if limit <= 0 || limit > 200 {
					limit = 100
				}
				tracks, more, err := window.TracksWindow(request.Playlist, request.Offset, limit)
				if err != nil {
					request.Reply <- ipc.Response{OK: false, Error: err.Error()}
					return nil
				}
				total := request.Offset + len(tracks)
				if more {
					total++
				}
				request.Reply <- trackPage(ipc.Response{OK: true, Tracks: ipcTrackInfos(tracks, request.Offset, favorite), Playlist: request.Playlist, Total: total}, request.Offset)
				return nil
			}
		}
		return func() tea.Msg {
			tracks, err := entry.Provider.Tracks(request.Playlist)
			if err != nil {
				request.Reply <- ipc.Response{OK: false, Error: err.Error()}
			} else {
				page, total := ipcPage(tracks, request.Offset, request.Limit, 200)
				request.Reply <- trackPage(ipc.Response{OK: true, Tracks: ipcTrackInfos(page, request.Offset, favorite), Playlist: request.Playlist, Total: total}, request.Offset)
			}
			return nil
		}
	case "provider.load":
		name := entry.Provider.Name()
		gen := nextRequest(&m.ipcProviderLoadGen)
		return func() tea.Msg {
			tracks, err := entry.Provider.Tracks(request.Playlist)
			return ipcProviderLoadResult{request: request, gen: gen, tracks: tracks, provider: name, loaded: request.Playlist, source: entry.Key + ":" + request.Playlist, start: request.Index, err: err}
		}
	case "provider.search":
		favorite := m.trackFavoriteLookup(false)
		return func() tea.Msg {
			limit := request.Limit
			if limit <= 0 || limit > 100 {
				limit = 25
			}
			fetchLimit := 100
			if request.Offset < 100 && request.Offset+limit < 100 {
				// Request one extra match so the client can tell if another page exists.
				fetchLimit = request.Offset + limit + 1
			}
			tracks, err := ipcSearchProvider(requestContext(request.Context), entry.Provider, request.Query, fetchLimit)
			if err != nil {
				request.Reply <- ipc.Response{OK: false, Error: err.Error()}
			} else {
				page, total := ipcPage(tracks, request.Offset, limit, 100)
				request.Reply <- trackPage(ipc.Response{OK: true, Tracks: ipcTrackInfos(page, request.Offset, favorite), Total: total}, request.Offset)
			}
			return nil
		}
	case "provider.artists":
		browser, ok := provider.As[provider.ArtistBrowser](entry.Provider)
		if !ok {
			request.Reply <- ipc.Response{OK: false, Error: "provider does not support artist browsing"}
			return nil
		}
		return func() tea.Msg {
			artists, err := browser.Artists()
			if err != nil {
				request.Reply <- ipcResponseError(err)
				return nil
			}
			items := make([]ipc.ArtistInfo, len(artists))
			for i, artist := range artists {
				items[i] = ipc.ArtistInfo{ID: artist.ID, Name: artist.Name, AlbumCount: artist.AlbumCount}
			}
			page, total := ipcPage(items, request.Offset, request.Limit, 200)
			request.Reply <- ipc.Response{OK: true, Artists: page, Total: total}
			return nil
		}
	case "provider.artist_albums":
		browser, ok := provider.As[provider.ArtistBrowser](entry.Provider)
		if !ok {
			request.Reply <- ipc.Response{OK: false, Error: "provider does not support artist browsing"}
			return nil
		}
		return func() tea.Msg {
			albums, err := browser.ArtistAlbums(request.Artist)
			if err != nil {
				request.Reply <- ipcResponseError(err)
			} else {
				page, total := ipcPage(albums, request.Offset, request.Limit, 200)
				request.Reply <- ipc.Response{OK: true, Albums: ipcAlbumInfos(page), Total: total}
			}
			return nil
		}
	case "provider.albums":
		browser, ok := provider.As[provider.AlbumBrowser](entry.Provider)
		if !ok {
			request.Reply <- ipc.Response{OK: false, Error: "provider does not support album browsing"}
			return nil
		}
		return func() tea.Msg {
			sortType := request.Sort
			if sortType == "" {
				sortType = browser.DefaultAlbumSort()
			}
			limit := request.Limit
			if limit <= 0 || limit > 200 {
				limit = 100
			}
			albums, err := browser.AlbumList(sortType, request.Offset, limit)
			if err != nil {
				request.Reply <- ipcResponseError(err)
				return nil
			}
			sorts := browser.AlbumSortTypes()
			sortItems := make([]ipc.SortInfo, len(sorts))
			for i, item := range sorts {
				sortItems[i] = ipc.SortInfo{ID: item.ID, Label: item.Label}
			}
			request.Reply <- ipc.Response{OK: true, Albums: ipcAlbumInfos(albums), Sorts: sortItems, Total: len(albums)}
			return nil
		}
	case "provider.album_tracks", "provider.load_album":
		loader, ok := provider.As[provider.AlbumTrackLoader](entry.Provider)
		if !ok {
			m.failIPCJob(request.Jobs, request.JobID, request.Reply, v2InternalError(), "provider does not support album tracks")
			return nil
		}
		favorite := m.trackFavoriteLookup(false)
		name := entry.Provider.Name()
		var gen uint64
		if request.Op == "provider.load_album" {
			gen = nextRequest(&m.ipcProviderLoadGen)
		}
		return func() tea.Msg {
			tracks, err := loader.AlbumTracks(request.Album)
			if request.Op == "provider.load_album" {
				return ipcProviderLoadResult{request: request, gen: gen, tracks: tracks, provider: name, loaded: "album:" + request.Album, source: entry.Key + ":album:" + request.Album, err: err}
			}
			if err != nil {
				request.Reply <- ipcResponseError(err)
			} else {
				page, total := ipcPage(tracks, request.Offset, request.Limit, maxIPCResponseTracks)
				request.Reply <- trackPage(ipc.Response{OK: true, Tracks: ipcTrackInfos(page, request.Offset, favorite), Total: total}, request.Offset)
			}
			return nil
		}
	case "provider.favorite":
		favorites, ok := entry.Provider.(provider.FavoriteToggler)
		if !ok {
			request.Reply <- ipc.Response{OK: false, Error: "provider does not support favorites"}
			return nil
		}
		return func() tea.Msg {
			_, _, err := favorites.ToggleFavorite(request.Playlist)
			request.Reply <- ipcResponseError(err)
			return nil
		}
	default:
		request.Reply <- ipc.Response{OK: false, Error: "unknown provider operation"}
		return nil
	}
}

// ipcProviderPlaylistInfos lists a provider's playlists in IPC form.
func ipcProviderPlaylistInfos(entry provider.Entry) ([]ipc.PlaylistInfo, error) {
	lists, err := entry.Provider.Playlists()
	// A provider may degrade to a usable subset (Bandcamp's Library rows
	// when the playlist endpoint is down) by returning rows and an error
	// together. Hand back both: callers give the rows to the client and
	// report the error as a warning, the way the TUI renders them.
	if err != nil && len(lists) == 0 {
		return nil, err
	}
	items := make([]ipc.PlaylistInfo, len(lists))
	for i, list := range lists {
		items[i] = ipc.PlaylistInfo{ID: list.ID, Name: list.Name, Provider: entry.Key, Section: list.Section, TrackCount: list.TrackCount, DurationSecs: list.DurationSecs, Favorite: list.Favorite}
		if sectioned, ok := entry.Provider.(provider.SectionedList); ok {
			items[i].Favoritable = sectioned.IsFavoritableID(list.ID)
		}
	}
	return items, err
}

func ipcMutationCmd(ctx context.Context, reply chan ipc.Response, mutate func() error) tea.Cmd {
	return func() tea.Msg {
		if ctx != nil && ctx.Err() != nil {
			return nil
		}
		reply <- ipcResponseError(mutate())
		return nil
	}
}

func ipcResponseError(err error) ipc.Response {
	if err != nil {
		return ipc.Response{OK: false, Error: err.Error()}
	}
	return ipc.Response{OK: true}
}

// stationSearcher is a station catalog that can search without the search
// state of its pane, as the radio provider does with SearchStations.
type stationSearcher interface {
	SearchStations(ctx context.Context, query string, limit int) ([]playlist.Track, error)
}

// ipcSearchProvider runs an IPC search on source with SearchTracks or
// SearchStations. Neither one changes the search of the pane. A provider with
// only a catalog search gets an error, because that search replaces the pane
// search.
func ipcSearchProvider(ctx context.Context, source playlist.Provider, query string, limit int) ([]playlist.Track, error) {
	ctx, cancel := context.WithTimeout(requestContext(ctx), 30*time.Second)
	defer cancel()
	if searcher, ok := provider.As[provider.Searcher](source); ok {
		return searcher.SearchTracks(ctx, query, limit)
	}
	if stations, ok := source.(stationSearcher); ok {
		return stations.SearchStations(ctx, query, limit)
	}
	return nil, fmt.Errorf("provider does not support search")
}

func (m *Model) handleIPCProviderLoad(result ipcProviderLoadResult) tea.Cmd {
	if result.request.Jobs != nil && result.request.JobID != "" {
		ctx, ok := result.request.Jobs.Context(result.request.JobID)
		if !ok || ctx.Err() != nil {
			return nil
		}
	} else if result.request.Context != nil && result.request.Context.Err() != nil {
		return nil
	}
	if result.gen != m.ipcProviderLoadGen {
		m.failIPCJob(result.request.Jobs, result.request.JobID, result.request.Reply, v2ConflictError(), "superseded by newer load")
		return nil
	}
	if result.err != nil {
		m.failIPCJob(result.request.Jobs, result.request.JobID, result.request.Reply, v2InternalError(), result.err.Error())
		return nil
	}
	// Index 0 still loads an empty list.
	if result.start > 0 && result.start >= len(result.tracks) {
		m.failIPCJob(result.request.Jobs, result.request.JobID, result.request.Reply, v2InternalError(), "track index out of range")
		return nil
	}
	// This replaces the queue wholesale, so retire any in-flight paged load:
	// its later pages would otherwise still pass the generation guard and
	// append onto the list loaded here.
	m.retireTracksPaging()
	if len(result.tracks) == 0 {
		m.stopPlayback()
	}
	m.replacePlaylistAt(result.tracks, result.start)
	m.setLoadedLocalPlaylist(result.provider, result.loaded)
	if m.loadedPlaylist == "" {
		m.playlistSource = result.source
	}
	m.setHeaderStateFromTracks(result.tracks)
	m.plCursor = result.start
	cmd := m.playCurrentTrack()
	resp := ipc.Response{
		OK:       true,
		Tracks:   ipcTrackInfos(capIPCItems(result.tracks), 0, m.trackFavoriteLookup(true)),
		Playlist: result.request.Playlist,
		Total:    len(result.tracks),
	}
	m.finishIPCJob(result.request.Jobs, result.request.JobID, result.request.Reply, resp)
	return cmd
}

// handleIPCPlaylistRenamed moves the loaded playlist to the new name when
// the local provider renamed it, as the manager rename key does.
func (m *Model) handleIPCPlaylistRenamed(msg ipcPlaylistRenamedMsg) {
	if m.localProvider != nil && msg.provider == m.localProvider.Name() {
		m.renameLoadedPlaylist(msg.oldName, msg.newName)
	}
	msg.reply <- ipc.Response{OK: true}
}

func requestContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func ipcPage[T any](items []T, offset, limit, max int) ([]T, int) {
	total := len(items)
	if offset < 0 || offset >= total {
		return nil, total
	}
	if limit <= 0 || limit > max {
		limit = max
	}
	end := min(total, offset+limit)
	return items[offset:end], total
}

// handleIPCLyrics looks up the lyrics of the track that plays in the same
// order and with the same artist and title as the lyrics overlay.
func (m *Model) handleIPCLyrics(request ipcLyricsRequest) tea.Cmd {
	track, idx := m.currentPlaybackTrack()
	if idx < 0 {
		request.Reply <- ipc.Response{OK: false, Error: "no current track"}
		return nil
	}
	artist, title := lyricsSearch(m.lyricsArtistTitle())
	lookups := lyricsLookups(track, m.trackLyricsSources())
	ctx := requestContext(request.Context)
	return func() tea.Msg {
		lines, err := lyrics.Lookup(ctx, track.EmbeddedLyrics, artist, title, lookups...)
		if err != nil {
			request.Reply <- ipc.Response{OK: false, Error: err.Error()}
			return nil
		}
		items := make([]ipc.LyricLine, len(lines))
		for i, line := range lines {
			items[i] = ipc.LyricLine{Start: line.Start.Seconds(), Text: line.Text}
		}
		request.Reply <- ipc.Response{OK: true, Lyrics: items}
		return nil
	}
}

func (m *Model) handleIPCHistory(request ipcHistoryRequest) tea.Cmd {
	favorite := m.trackFavoriteLookup(false)
	store := m.historyStore
	return func() tea.Msg {
		if store == nil {
			request.Reply <- ipc.Response{OK: true}
			return nil
		}
		if request.Op == "history.clear" {
			if err := store.Clear(); err != nil {
				request.Reply <- ipcResponseError(err)
				return nil
			}
			return ipcHistoryClearedMsg{reply: request.Reply}
		}
		entries, err := store.Recent(request.Limit)
		if err != nil {
			request.Reply <- ipc.Response{OK: false, Error: err.Error()}
			return nil
		}
		items := make([]ipc.HistoryInfo, len(entries))
		for i, entry := range entries {
			items[i] = ipc.HistoryInfo{Track: ipcTrackInfo(entry.Track, i, 0, favorite(entry.Track)), PlayedAt: entry.PlayedAt.Format(time.RFC3339)}
		}
		request.Reply <- ipc.Response{OK: true, History: items}
		return nil
	}
}

// handleIPCHistoryCleared refreshes the views of the emptied history, as a
// history write does, then replies to history.clear.
func (m *Model) handleIPCHistoryCleared(msg ipcHistoryClearedMsg) tea.Cmd {
	cmd := m.refreshHistoryViews()
	msg.reply <- ipc.Response{OK: true}
	return cmd
}

func (m *Model) ipcProvider(key string) (provider.Entry, bool) {
	for _, entry := range m.providers {
		if strings.EqualFold(entry.Key, key) {
			return entry, true
		}
	}
	return provider.Entry{}, false
}

func trackPage(response ipc.Response, offset int) ipc.Response {
	next := offset + len(response.Tracks)
	more := len(response.Tracks) > 0 && next < response.Total
	response.HasMore = &more
	if more {
		response.NextOffset = next
	}
	return response
}

// ipcTrackInfos converts tracks for IPC. favorite reports the ♥ state of a
// track, see trackFavoriteLookup.
func ipcTrackInfos(tracks []playlist.Track, offset int, favorite func(playlist.Track) bool) []ipc.TrackInfo {
	items := make([]ipc.TrackInfo, len(tracks))
	for i, track := range tracks {
		items[i] = ipcTrackInfo(track, offset+i, 0, favorite(track))
	}
	return items
}

func ipcAlbumInfos(albums []provider.AlbumInfo) []ipc.AlbumInfo {
	items := make([]ipc.AlbumInfo, len(albums))
	for i, album := range albums {
		items[i] = ipc.AlbumInfo{ID: album.ID, Name: album.Name, Artist: album.Artist, ArtistID: album.ArtistID, Year: album.Year, TrackCount: album.TrackCount, Genre: album.Genre}
	}
	return items
}

// ipcTrackInfo converts a track for IPC. The bookmark field keeps its JSON
// name for old scripts and reports the ♥ favorite state.
func ipcTrackInfo(track playlist.Track, index, queuePosition int, favorite bool) ipc.TrackInfo {
	return ipc.TrackInfo{
		Title: track.Title, Artist: track.Artist, Album: track.Album, Genre: track.Genre,
		Path: track.Path, AlbumArtURL: track.AlbumArtURL, Year: track.Year,
		TrackNumber: track.TrackNumber, DurationSecs: track.DurationSecs, Index: index,
		QueuePosition: queuePosition, Stream: track.Stream, Realtime: track.Realtime,
		Restricted: track.Restricted, Feed: track.Feed, Bookmark: favorite, Unplayable: track.Unplayable,
		DirSourced: track.DirSourced, ProviderMeta: maps.Clone(track.ProviderMeta),
	}
}

func ipcTrackFromInfo(info ipc.TrackInfo) playlist.Track {
	return playlist.Track{
		Title: info.Title, Artist: info.Artist, Album: info.Album, Genre: info.Genre,
		Path: info.Path, AlbumArtURL: info.AlbumArtURL, Year: info.Year,
		TrackNumber: info.TrackNumber, DurationSecs: info.DurationSecs,
		Stream: info.Stream || playlist.IsURL(info.Path), Realtime: info.Realtime,
		Restricted: info.Restricted, Feed: info.Feed, Unplayable: info.Unplayable,
		DirSourced: info.DirSourced, ProviderMeta: maps.Clone(info.ProviderMeta),
	}
}
