package model

import (
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/lyrics"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/tracksave"
)

const (
	defaultSearchLimit  = 25
	maxSearchLimit      = 100
	defaultHistoryLimit = 50
	providerCallTimeout = 30 * time.Second
)

// unserved is the error of a method that this runtime does not serve.
func unserved(method string) *ipc.Error {
	return ipc.Errorf(ipc.CodeUnavailable, "this runtime does not serve %s", method)
}

func unsupported(entry provider.Entry, what string) *ipc.Error {
	return ipc.Errorf(ipc.CodeUnsupported, "%s does not support %s", entry.Name, what)
}

func failed(err error) *ipc.Error {
	return ipc.Errorf(ipc.CodeFailed, "%v", err)
}

// refused returns the error of a call that names a playlist, an album, an
// artist or a station of a provider. An error that is no refusal, such as a
// network error, is failed.
func refused(err error) *ipc.Error {
	if index, ok := errors.AsType[*playlist.IndexError](err); ok {
		return indexError(index.Index, index.Length, "the playlist")
	}
	code := ipc.CodeFailed
	switch {
	case errors.Is(err, playlist.ErrNotFound):
		code = ipc.CodeNotFound
	case errors.Is(err, playlist.ErrInvalidName):
		code = ipc.CodeInvalidParams
	case errors.Is(err, playlist.ErrReadOnly), errors.Is(err, errors.ErrUnsupported):
		code = ipc.CodeUnsupported
	case errors.Is(err, playlist.ErrExists), errors.Is(err, playlist.ErrDirTrack):
		code = ipc.CodeConflict
	}
	return ipc.Errorf(code, "%v", err)
}

// ipcProvider returns the provider with key. An empty key names the local
// provider.
func (m *Model) ipcProvider(key string) (provider.Entry, *ipc.Error) {
	if key == "" {
		key = providerKeyLocal
	}
	for _, entry := range m.providers {
		if strings.EqualFold(entry.Key, key) {
			return entry, nil
		}
	}
	return provider.Entry{}, ipc.Errorf(ipc.CodeNotFound, "no provider %q", key)
}

// ipcLibrary runs the provider and saved playlist methods.
func (m *Model) ipcLibrary(j ipcJob, method string, p ipc.Params) tea.Cmd {
	if method == "provider.list" {
		items := make([]ipc.Provider, 0, len(m.providers))
		for _, entry := range m.providers {
			items = append(items, providerInfo(entry))
		}
		j.finish(ipc.Page[ipc.Provider]{Items: items, Total: new(len(items))}, nil)
		return nil
	}
	entry, failure := m.ipcProvider(p.Provider)
	if failure != nil {
		j.fail(failure)
		return nil
	}
	if strings.HasPrefix(method, "playlist.") {
		return m.ipcSavedPlaylist(j, method, p, entry)
	}
	favorite := m.trackFavoriteLookup(false)
	switch method {
	case "provider.playlists":
		return ipcWork(j, func(ctx context.Context) (any, *ipc.Error) {
			items, err := providerPlaylists(ctx, entry)
			if err != nil && len(items) == 0 {
				return nil, failed(err)
			}
			result := ipc.PlaylistPage{Page: pageSlice(items, p.Offset, p.Limit, defaultPageLimit, keep[ipc.Playlist])}
			// Rows with an error are a part of the list. Send the rows and
			// the reason, so a client knows that the list is not whole.
			if err != nil {
				result.Warning = err.Error()
			}
			return result, nil
		})
	case "provider.refresh":
		return m.ipcRefreshProvider(j, entry)
	case "provider.catalog":
		loader, ok := provider.As[provider.CatalogLoader](entry.Provider)
		if !ok {
			j.fail(unsupported(entry, "a catalog"))
			return nil
		}
		return ipcWork(j, func(ctx context.Context) (any, *ipc.Error) {
			limit := p.Limit
			if limit <= 0 {
				limit = 50
			}
			added, err := loader.LoadCatalogPage(p.Offset, limit)
			if err != nil {
				return nil, failed(err)
			}
			items, err := providerPlaylists(ctx, entry)
			if err != nil && len(items) == 0 {
				return nil, failed(err)
			}
			return ipc.CatalogResult{Added: added, Total: len(items)}, nil
		})
	case "provider.tracks":
		if window, ok := provider.As[provider.TrackWindow](entry.Provider); ok {
			return ipcWork(j, func(ctx context.Context) (any, *ipc.Error) {
				limit := p.Limit
				if limit <= 0 {
					limit = defaultPageLimit
				}
				tracks, more, err := window.TracksWindow(ctx, p.Playlist, p.Offset, limit)
				if err != nil {
					return nil, refused(err)
				}
				return makePage(ipcTracks(tracks, p.Offset, favorite), p.Offset, -1, more), nil
			})
		}
		return ipcWork(j, func(ctx context.Context) (any, *ipc.Error) {
			tracks, err := loadTracks(ctx, entry.Provider, p.Playlist)
			if err != nil {
				return nil, refused(err)
			}
			return pageSlice(tracks, p.Offset, p.Limit, defaultPageLimit, trackConverter(favorite)), nil
		})
	case "provider.search":
		return ipcWork(j, func(ctx context.Context) (any, *ipc.Error) {
			limit := p.Limit
			if limit <= 0 {
				limit = defaultSearchLimit
			}
			// One more match than the page tells whether a next page exists.
			// The cap on the offset stops an overflow of the sum.
			fetch := min(min(p.Offset, maxSearchLimit)+limit+1, maxSearchLimit)
			tracks, err := searchProvider(ctx, entry, p.Query, fetch)
			if err != nil {
				return nil, err
			}
			start, end := pageWindow(len(tracks), p.Offset, limit, limit)
			page := makePage(ipcTracks(tracks[start:end], start, favorite), start, -1, end < len(tracks))
			return page, nil
		})
	case "provider.related":
		relater, ok := provider.As[provider.Relater](entry.Provider)
		seed := ipcTrackToPlaylist(*p.Track)
		if !ok || !relater.CanRelate(seed) {
			j.fail(unsupported(entry, "related tracks for this track"))
			return nil
		}
		limit := p.Limit
		if limit <= 0 {
			limit = defaultSearchLimit
		}
		return ipcWork(j, func(ctx context.Context) (any, *ipc.Error) {
			ctx, cancel := context.WithTimeout(ctx, providerCallTimeout)
			defer cancel()
			tracks, err := relater.RelatedTracks(ctx, seed, limit)
			if err != nil {
				return nil, failed(err)
			}
			tracks = tracks[:min(len(tracks), limit)]
			return makePage(ipcTracks(tracks, 0, favorite), 0, len(tracks), false), nil
		})
	case "provider.artists", "provider.artist_albums":
		browser, ok := provider.As[provider.ArtistBrowser](entry.Provider)
		if !ok {
			j.fail(unsupported(entry, "artists"))
			return nil
		}
		if method == "provider.artist_albums" {
			return ipcWork(j, func(ctx context.Context) (any, *ipc.Error) {
				albums, err := bound(ctx, browser).ArtistAlbums(p.Artist)
				if err != nil {
					return nil, refused(err)
				}
				return pageSlice(albums, p.Offset, p.Limit, defaultPageLimit, albumInfo), nil
			})
		}
		return ipcWork(j, func(ctx context.Context) (any, *ipc.Error) {
			artists, err := bound(ctx, browser).Artists()
			if err != nil {
				return nil, failed(err)
			}
			return pageSlice(artists, p.Offset, p.Limit, defaultPageLimit, func(_ int, a provider.ArtistInfo) ipc.Artist {
				return ipc.Artist{ID: a.ID, Name: a.Name, AlbumCount: a.AlbumCount}
			}), nil
		})
	case "provider.albums":
		browser, ok := provider.As[provider.AlbumBrowser](entry.Provider)
		if !ok {
			j.fail(unsupported(entry, "albums"))
			return nil
		}
		return ipcWork(j, func(ctx context.Context) (any, *ipc.Error) {
			browser := bound(ctx, browser)
			sort := p.Sort
			if sort == "" {
				sort = browser.DefaultAlbumSort()
			}
			limit := p.Limit
			if limit <= 0 {
				limit = defaultPageLimit
			}
			// Subsonic caps each request at 500. Probe the next offset when
			// the extra album does not fit in the same request.
			const maxAlbums = 500
			size := min(limit+1, maxAlbums)
			albums, err := browser.AlbumList(sort, p.Offset, size)
			if err != nil {
				return nil, failed(err)
			}
			if len(albums) > size {
				// The provider has no pages and returned all its albums.
				albums = albums[min(p.Offset, len(albums)):]
			}
			more := len(albums) > limit
			if limit == maxAlbums && len(albums) == limit && p.Offset <= math.MaxInt-limit {
				next, err := browser.AlbumList(sort, p.Offset+limit, 1)
				if err != nil {
					return nil, failed(err)
				}
				more = len(next) != 0
			}
			albums = albums[:min(len(albums), limit)]
			items := make([]ipc.Album, len(albums))
			for i, album := range albums {
				items[i] = albumInfo(i, album)
			}
			sorts := browser.AlbumSortTypes()
			sortItems := make([]ipc.Sort, len(sorts))
			for i, s := range sorts {
				sortItems[i] = ipc.Sort{ID: s.ID, Label: s.Label}
			}
			return ipc.AlbumPage{Page: makePage(items, p.Offset, -1, more), Sort: sort, Sorts: sortItems}, nil
		})
	case "provider.album_tracks":
		loader, ok := provider.As[provider.AlbumTrackLoader](entry.Provider)
		if !ok {
			j.fail(unsupported(entry, "albums"))
			return nil
		}
		return ipcWork(j, func(ctx context.Context) (any, *ipc.Error) {
			tracks, err := loadAlbumTracks(ctx, loader, p.Album)
			if err != nil {
				return nil, refused(err)
			}
			return pageSlice(tracks, p.Offset, p.Limit, defaultPageLimit, trackConverter(favorite)), nil
		})
	case "provider.favorite":
		toggler, ok := provider.As[provider.FavoriteToggler](entry.Provider)
		if !ok {
			j.fail(unsupported(entry, "favorites"))
			return nil
		}
		return ipcWork(j, func(context.Context) (any, *ipc.Error) {
			added, _, err := toggler.ToggleFavorite(p.Playlist)
			if err != nil {
				return nil, refused(err)
			}
			return ipc.FavoriteResult{Favorite: added}, nil
		})
	}
	j.fail(unserved(method))
	return nil
}

func keep[T any](_ int, item T) T { return item }

func trackConverter(favorite func(playlist.Track) bool) func(int, playlist.Track) ipc.Track {
	return func(i int, track playlist.Track) ipc.Track {
		return ipcTrack(track, i, 0, favorite(track))
	}
}

func providerInfo(entry provider.Entry) ipc.Provider {
	_, search := provider.As[provider.Searcher](entry.Provider)
	if _, ok := entry.Provider.(stationSearcher); ok {
		search = true
	}
	_, artists := provider.As[provider.ArtistBrowser](entry.Provider)
	_, albums := provider.As[provider.AlbumBrowser](entry.Provider)
	_, catalog := provider.As[provider.CatalogLoader](entry.Provider)
	_, favorites := provider.As[provider.FavoriteToggler](entry.Provider)
	_, creator := provider.As[provider.PlaylistCreator](entry.Provider)
	_, writer := provider.As[provider.PlaylistWriter](entry.Provider)
	_, saver := provider.As[provider.PlaylistSaver](entry.Provider)
	return ipc.Provider{
		Key: entry.Key, Name: entry.Name, Search: search, Artists: artists, Albums: albums,
		Catalog: catalog, Favorites: favorites, Writable: creator || writer || saver,
	}
}

// providerPlaylists lists the playlists of a provider. A provider can return
// part of its list and an error, as Bandcamp does when only its library
// loads. Then both come back, and the caller sends the rows with a warning.
func providerPlaylists(ctx context.Context, entry provider.Entry) ([]ipc.Playlist, error) {
	lists, err := loadPlaylists(ctx, entry.Provider)
	if err != nil && len(lists) == 0 {
		return nil, err
	}
	sectioned, _ := provider.As[provider.SectionedList](entry.Provider)
	items := make([]ipc.Playlist, len(lists))
	for i, list := range lists {
		items[i] = ipc.Playlist{ID: list.ID, Name: list.Name, Provider: entry.Key, Section: list.Section, TrackCount: list.TrackCount, Duration: playlist.KnownSecs(list.DurationSecs), Favorite: list.Favorite}
		if sectioned != nil {
			items[i].Favoritable = sectioned.IsFavoritableID(list.ID)
		}
	}
	return items, err
}

// stationSearcher is a station catalog that can search without the search
// state of its pane, as the radio provider does with SearchStations.
type stationSearcher interface {
	SearchStations(ctx context.Context, query string, limit int) ([]playlist.Track, error)
}

// searchProvider searches with SearchTracks or SearchStations. Neither one
// changes the search of the pane. A provider with only a catalog search is
// unsupported, because that search replaces the search of the pane.
func searchProvider(ctx context.Context, entry provider.Entry, query string, limit int) ([]playlist.Track, *ipc.Error) {
	ctx, cancel := context.WithTimeout(ctx, providerCallTimeout)
	defer cancel()
	var tracks []playlist.Track
	var err error
	if searcher, ok := provider.As[provider.Searcher](entry.Provider); ok {
		tracks, err = searcher.SearchTracks(ctx, query, limit)
	} else if stations, ok := entry.Provider.(stationSearcher); ok {
		tracks, err = stations.SearchStations(ctx, query, limit)
	} else {
		return nil, unsupported(entry, "search")
	}
	if err != nil {
		return nil, failed(err)
	}
	// Exclude shows before paging because CLI actions and deep links queue the first match.
	if slices.ContainsFunc(tracks, playlist.Track.IsPodcastShow) {
		tracks = slices.DeleteFunc(slices.Clone(tracks), playlist.Track.IsPodcastShow)
	}
	return tracks, nil
}

func albumInfo(_ int, album provider.AlbumInfo) ipc.Album {
	return ipc.Album{ID: album.ID, Name: album.Name, Artist: album.Artist, ArtistID: album.ArtistID, Year: album.Year, TrackCount: album.TrackCount, Genre: album.Genre}
}

// ipcSavedPlaylist runs the playlist methods. An edit of the loaded local
// playlist comes back to Update, which detaches the queue from the changed
// file and refreshes the playlist manager.
func (m *Model) ipcSavedPlaylist(j ipcJob, method string, p ipc.Params, entry provider.Entry) tea.Cmd {
	local := entry.Key == providerKeyLocal
	// written ends the job of a write with result, after the queue has
	// left the changed local file.
	written := func(m *Model, result any, err error) tea.Cmd {
		if err != nil {
			j.fail(refused(err))
			return nil
		}
		if local {
			m.afterPlaylistWrite(p.Playlist, method == "playlist.delete")
		}
		j.finish(result, nil)
		return nil
	}
	tracks := make([]playlist.Track, len(p.Tracks))
	for i, info := range p.Tracks {
		tracks[i] = ipcTrackToPlaylist(info)
	}
	switch method {
	case "playlist.create":
		creator, ok := provider.As[provider.PlaylistCreator](entry.Provider)
		if !ok {
			j.fail(unsupported(entry, "new playlists"))
			return nil
		}
		return ipcApply(j, func(ctx context.Context) (any, error) {
			id, err := creator.CreatePlaylist(ctx, p.Name)
			return ipc.Playlist{ID: id, Name: p.Name, Provider: entry.Key}, err
		}, written)
	case "playlist.rename":
		renamer, ok := provider.As[provider.PlaylistRenamer](entry.Provider)
		if !ok {
			j.fail(unsupported(entry, "renaming playlists"))
			return nil
		}
		name := entry.Provider.Name()
		return ipcApply(j, func(ctx context.Context) (struct{}, error) {
			return struct{}{}, bound(ctx, renamer).RenamePlaylist(p.Playlist, p.Name)
		}, func(m *Model, _ struct{}, err error) tea.Cmd {
			if err != nil {
				j.fail(refused(err))
				return nil
			}
			if m.localProvider != nil && name == m.localProvider.Name() {
				m.followPlaylistRename(p.Playlist, p.Name)
			}
			j.finish(struct{}{}, nil)
			return nil
		})
	case "playlist.delete", "playlist.remove":
		deleter, ok := provider.As[provider.PlaylistDeleter](entry.Provider)
		if !ok {
			j.fail(unsupported(entry, "deleting playlists and tracks"))
			return nil
		}
		return ipcApply(j, func(ctx context.Context) (any, error) {
			deleter := bound(ctx, deleter)
			if method == "playlist.delete" {
				return struct{}{}, deleter.DeletePlaylist(p.Playlist)
			}
			return struct{}{}, deleter.RemoveTrack(p.Playlist, *p.Index)
		}, written)
	case "playlist.add":
		_, batch := provider.As[provider.PlaylistBatchWriter](entry.Provider)
		if _, ok := provider.As[provider.PlaylistWriter](entry.Provider); !ok && !batch {
			j.fail(unsupported(entry, "adding tracks"))
			return nil
		}
		return ipcApply(j, func(ctx context.Context) (any, error) {
			added, skipped, err := provider.AddTracks(ctx, entry.Provider, p.Playlist, tracks)
			return ipc.PlaylistAddResult{Added: added, Skipped: skipped}, err
		}, written)
	case "playlist.replace":
		saver, ok := provider.As[provider.PlaylistSaver](entry.Provider)
		if !ok {
			j.fail(unsupported(entry, "replacing playlists"))
			return nil
		}
		updater, local := entry.Provider.(playlistUpdater)
		return ipcApply(j, func(ctx context.Context) (any, error) {
			if local {
				err := updater.UpdatePlaylist(p.Playlist, func(saved []playlist.Track) ([]playlist.Track, error) {
					return withSavedFields(tracks, saved), nil
				})
				if !errors.Is(err, playlist.ErrNotFound) {
					return struct{}{}, err
				}
			}
			return struct{}{}, bound(ctx, saver).SavePlaylist(p.Playlist, tracks)
		}, written)
	}
	j.fail(unserved(method))
	return nil
}

// withSavedFields gives tracks the fields of their saved rows that the protocol
// does not have: the rating, the lyrics and the old bookmark.
func withSavedFields(tracks, saved []playlist.Track) []playlist.Track {
	rows := make(map[string]playlist.Track, len(saved))
	for _, t := range saved {
		rows[t.Path] = t
	}
	for i := range tracks {
		t := rows[tracks[i].Path]
		tracks[i].UserRating, tracks[i].EmbeddedLyrics, tracks[i].Bookmark = t.UserRating, t.EmbeddedLyrics, t.Bookmark
	}
	return tracks
}

// ipcTrackCall runs the methods on one track: favorite, rate, save and
// lyrics. Without a track in the call, they use the track that plays.
func (m *Model) ipcTrackCall(j ipcJob, method string, p ipc.Params) tea.Cmd {
	track := m.trackThatPlays()
	if p.Track != nil {
		track = ipcTrackToPlaylist(*p.Track)
	}
	if track.Path == "" {
		j.fail(ipc.Errorf(ipc.CodeConflict, "no track plays"))
		return nil
	}
	switch method {
	case "track.favorite":
		if p.Enabled != nil {
			// The call names a state, so compare it with the file. Another
			// cliamp process can have changed the file.
			m.refreshFavSet()
		}
		saved := m.savedPlaylistRow(track)
		favorite := trackFavorited(track, m.favSet, m.radioFavorites, saved)
		var cmd tea.Cmd
		if want := switchTo(p.Enabled, favorite); want != favorite {
			var err error
			if cmd, err = m.togglePlaylistTrackFavorite(track, saved); err != nil {
				j.fail(failed(err))
				return nil
			}
			favorite = trackFavorited(track, m.favSet, m.radioFavorites, saved)
		}
		state := m.ipcState()
		j.finish(ipc.FavoriteResult{Favorite: favorite, State: &state}, nil)
		return cmd
	case "track.rate":
		return m.rateTrack(track, *p.Rating, &j)
	case "track.save":
		directory := m.downloadsDirectory
		saves := &m.ensureRuntime().saves
		return ipcWork(j, func(ctx context.Context) (any, *ipc.Error) {
			path, err := saves.Save(ctx, track, directory)
			if errors.Is(err, tracksave.ErrSaving) {
				return nil, ipc.Errorf(ipc.CodeConflict, "%v", err)
			}
			if err != nil {
				return nil, failed(err)
			}
			return ipc.SaveResult{Path: path}, nil
		})
	case "lyrics.get":
		artist, title := m.lyricsArtistTitle()
		q := m.lyricsQuery(track, artist, title)
		lookups := lyricsLookups(track, m.trackLyricsSources())
		return ipcWork(j, func(ctx context.Context) (any, *ipc.Error) {
			lines, err := lyrics.Lookup(ctx, track.EmbeddedLyrics, q, lookups...)
			if errors.Is(err, lyrics.ErrNotFound) {
				return nil, ipc.Errorf(ipc.CodeNotFound, "%v", err)
			}
			if err != nil {
				return nil, failed(err)
			}
			result := ipc.Lyrics{Lines: make([]ipc.LyricLine, len(lines))}
			for i, line := range lines {
				result.Lines[i] = ipc.LyricLine{Start: line.Start.Seconds(), Text: line.Text}
				result.Synced = result.Synced || line.Start > 0
			}
			return result, nil
		})
	}
	j.fail(unserved(method))
	return nil
}

// ipcHistory lists or clears the history.
func (m *Model) ipcHistory(j ipcJob, method string, p ipc.Params) tea.Cmd {
	store := m.historyStore
	if store == nil {
		if method == "history.list" {
			j.finish(makePage([]ipc.HistoryEntry{}, 0, 0, false), nil)
		} else {
			j.finish(struct{}{}, nil)
		}
		return nil
	}
	if method == "history.clear" {
		return ipcApply(j, func(context.Context) (struct{}, error) {
			return struct{}{}, store.Clear()
		}, func(m *Model, _ struct{}, err error) tea.Cmd {
			if err != nil {
				j.fail(failed(err))
				return nil
			}
			cmd := m.refreshHistoryViews()
			j.finish(struct{}{}, nil)
			return cmd
		})
	}
	favorite := m.trackFavoriteLookup(false)
	limit := p.Limit
	if limit <= 0 {
		limit = defaultHistoryLimit
	}
	return ipcWork(j, func(context.Context) (any, *ipc.Error) {
		entries, err := store.Recent(limit)
		if err != nil {
			return nil, failed(err)
		}
		items := make([]ipc.HistoryEntry, len(entries))
		for i, entry := range entries {
			items[i] = ipc.HistoryEntry{Track: ipcTrack(entry.Track, i, 0, favorite(entry.Track)), PlayedAt: entry.PlayedAt.UTC().Format(time.RFC3339)}
		}
		return makePage(items, 0, -1, false), nil
	})
}

// ipcTracks converts tracks for IPC. favorite reports the ♥ state of a
// track, see trackFavoriteLookup.
func ipcTracks(tracks []playlist.Track, offset int, favorite func(playlist.Track) bool) []ipc.Track {
	items := make([]ipc.Track, len(tracks))
	for i, track := range tracks {
		items[i] = ipcTrack(track, offset+i, 0, favorite(track))
	}
	return items
}

// ipcTrack converts a track for IPC.
func ipcTrack(track playlist.Track, index, playNext int, favorite bool) ipc.Track {
	return ipc.Track{
		Path: track.Path, Title: track.Title, Artist: track.Artist, Album: track.Album, Genre: track.Genre,
		Year: track.Year, TrackNumber: track.TrackNumber, DiscNumber: track.DiscNumber, Duration: track.KnownDurationSecs(),
		AlbumArtURL: track.AlbumArtURL, Index: index, PlayNext: playNext,
		Stream: track.Stream, Live: track.Realtime, Feed: track.Feed, Favorite: favorite,
		Restricted: track.Restricted, Unplayable: track.Unplayable, DirSourced: track.DirSourced,
		ProviderMeta: maps.Clone(track.ProviderMeta),
	}
}

// ipcTrackToPlaylist converts a track of a call. A URL path is a stream. A
// client can keep a track, so an old one gets its StableTrack form.
func ipcTrackToPlaylist(info ipc.Track) playlist.Track {
	return playlist.StableTrack(playlist.Track{
		Path: info.Path, Title: info.Title, Artist: info.Artist, Album: info.Album, Genre: info.Genre,
		Year: info.Year, TrackNumber: info.TrackNumber, DiscNumber: info.DiscNumber, DurationSecs: info.Duration,
		AlbumArtURL: info.AlbumArtURL,
		Stream:      info.Stream || playlist.IsURL(info.Path),
		Realtime:    info.Live, Feed: info.Feed, Restricted: info.Restricted,
		Unplayable: info.Unplayable, DirSourced: info.DirSourced,
		ProviderMeta: maps.Clone(info.ProviderMeta),
	})
}

// afterPlaylistWrite detaches the queue from a local playlist that a call
// changed, and refreshes the playlist manager when it shows the playlist.
func (m *Model) afterPlaylistWrite(name string, deleted bool) {
	m.detachSavedPlaylist(name)
	if !m.plManager.visible {
		return
	}
	if deleted && m.plManager.screen != plMgrScreenList && m.plManager.selPlaylist == name {
		m.openPlaylistManager()
		return
	}
	m.refreshPlaylistManagerAfterWrite(name)
}
