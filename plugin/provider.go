package plugin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/pluginservice"
	"github.com/bjarneo/cliamp/internal/plugintrust"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/lyrics"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// InstalledProvider validates a dynamic flag. It reads the manifest of the
// approved file and does not compile the module.
func InstalledProvider(id string) bool {
	if !wasm.ID.MatchString(id) {
		return false
	}
	dir, err := appdir.PluginDir()
	if err != nil {
		return false
	}
	manifest, err := plugintrust.Load(dir)
	if err != nil {
		return false
	}
	fileID := id
	if id == "yt" || id == "youtube" {
		if _, ok := manifest.Plugins[id]; !ok {
			fileID = "ytmusic"
		}
	}
	data, err := pluginservice.ReadRegular(filepath.Join(dir, fileID+".wasm"), wasm.MaxFile)
	if err != nil || plugintrust.VerifyBytes(manifest, fileID, data) != nil {
		return false
	}
	m, ok := wasm.ApprovedManifest(data)
	if !ok || m.ID != fileID || m.Provider == nil || !slices.Equal(m.Permissions, manifest.Permissions[fileID]) {
		return false
	}
	return id == fileID || slices.ContainsFunc(m.Provider.Views, func(v wasm.View) bool { return v.ID == id })
}

// Source implements only the base playlist interface. The capability map
// describes the optional operations that the module actually offers.
type Source struct {
	guest           *guest
	view            wasm.View
	caps            map[reflect.Type]any
	artMu           sync.Mutex
	artPath, artURL string
	artRetry        time.Time     // start of the next lookup, zero while a lookup runs and after a cover
	artWait         time.Duration // the wait before that lookup
}

type features struct {
	*Source
	ctx context.Context // ends the lists of the UI
}

// WithContext returns f with these lists bound to ctx. A list holds the worker,
// so the caller ends a list that nobody waits for.
func (f features) WithContext(ctx context.Context) any {
	f.ctx = ctx
	return f
}

func (m *Manager) Providers() []provider.Entry {
	var entries []provider.Entry
	for _, g := range m.plugins {
		if g.Provider == nil {
			continue
		}
		for _, v := range append([]wasm.View{{ID: g.ID, Name: g.Name}}, g.Provider.Views...) {
			s := &Source{guest: g, view: v, caps: make(map[reflect.Type]any)}
			f := features{s, context.Background()}
			if len(g.Provider.Labels) == 2 {
				expose[provider.BrowseLabeler](f)
			}
			for _, op := range g.Provider.Features {
				switch op {
				case "search":
					expose[provider.Searcher](f)
				case "artists":
					expose[provider.ArtistBrowser](f)
					expose[provider.TrackArtistResolver](f)
					expose[provider.AlbumTrackLoader](f)
				case "albums":
					expose[provider.AlbumBrowser](f)
					expose[provider.AlbumTrackLoader](f)
				case "genres":
					expose[provider.GenreBrowser](f)
				case "related":
					expose[provider.Relater](f)
				case "artwork":
					expose[provider.ArtworkProvider](f)
				case "favorite":
					expose[provider.TrackFavoriter](f)
				case "rating":
					expose[provider.TrackRater](f)
				case "report":
					expose[provider.PlaybackReporter](f)
				case "progress":
					expose[provider.PlaybackReporter](f)
					expose[provider.ProgressReporter](f)
				case "position":
					expose[provider.TrackPosition](f)
				case "resume":
					expose[provider.ResumeTarget](f)
				case "write":
					expose[provider.PlaylistWriter](f)
				case "create":
					expose[provider.PlaylistCreator](f)
				case "delete":
					expose[provider.PlaylistDeleter](f)
				case "rename":
					expose[provider.PlaylistRenamer](f)
				case "save":
					expose[provider.PlaylistSaver](f)
				case "refresh":
					expose[playlist.Refresher](f)
				case "auth":
					if g.Provider.CodePrompt != "" {
						s.caps[reflect.TypeFor[provider.CodeAuthenticator]()] = codeAuth{s}
					} else {
						expose[playlist.Authenticator](f)
					}
				case "page":
					expose[provider.TrackPager](f)
				case "window":
					expose[provider.TrackWindow](f)
				case "chats":
					expose[provider.ChatFilter](f)
				case "genre_search":
					expose[provider.GenreSearcher](f)
				case "genre_favorite":
					expose[provider.GenreFavoriteToggler](f)
				}
			}
			entries = append(entries, provider.Entry{Key: v.ID, Name: v.Name, Provider: s})
		}
	}
	return entries
}

func expose[T any](f features) {
	// All optional operations use the same source, including secondary
	// lookups such as ProgressReporter on a PlaybackReporter.
	f.caps[reflect.TypeFor[T]()] = any(f).(T)
}
func (s *Source) Capability(t reflect.Type) any { return s.caps[t] }
func (s *Source) Name() string {
	if s.view.Name != "" {
		return s.view.Name
	}
	return s.guest.Name
}
func (s *Source) prefix() string { return "plugin://" + s.guest.ID + "/" }

// Owns reports whether t comes from the plugin of s.
func (s *Source) Owns(t playlist.Track) bool {
	return strings.HasPrefix(t.Path, s.prefix()) || t.ProviderMeta["plugin.id"] == s.guest.ID || t.ProviderMeta[s.guest.ID+".id"] != ""
}
func (s *Source) has(feature string) bool { return slices.Contains(s.guest.Provider.Features, feature) }

type args = map[string]any

func (s *Source) call(ctx context.Context, op string, in args, out any) error {
	// A browser sign-in holds the worker until the user finishes it. Do not
	// wait for it, because the user may have closed the page.
	if op != "authenticate" && s.guest.signIn.Load() != nil {
		return playlist.ErrNeedsAuth
	}
	if in == nil {
		in = args{}
	}
	if s.view.ID != "" {
		in["view"] = s.view.ID
	}
	l := providerLimit
	if op == "authenticate" {
		l = commandLimit
	}
	data, err := s.guest.request(ctx, l, "provider."+op, in)
	if err != nil {
		if err.Error() == "auth_required" {
			return playlist.ErrNeedsAuth
		}
		return fmt.Errorf("%s %s: %w", s.Name(), op, err)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("decode %s %s: %w", s.Name(), op, err)
		}
	}
	return nil
}

// CodeAuthenticator and Authenticator have different Authenticate signatures.
type codeAuth struct{ *Source }

func (a codeAuth) Prompt() string { return a.guest.Provider.CodePrompt }
func (a codeAuth) Authenticate(code string) error {
	return a.call(context.Background(), "authenticate", args{"code": code}, nil)
}

func fetch[T any](s *Source, op string, in args) (T, error) {
	return fetchContext[T](context.Background(), s, op, in)
}
func fetchContext[T any](ctx context.Context, s *Source, op string, in args) (T, error) {
	var out T
	err := s.call(ctx, op, in, &out)
	return out, err
}
func (s *Source) Playlists() ([]playlist.PlaylistInfo, error) {
	return s.PlaylistsContext(context.Background())
}

// PlaylistsContext is Playlists bound to ctx, as TracksContext is Tracks.
func (s *Source) PlaylistsContext(ctx context.Context) ([]playlist.PlaylistInfo, error) {
	return fetchContext[[]playlist.PlaylistInfo](ctx, s, "playlists", nil)
}
func (s *Source) Tracks(id string) ([]playlist.Track, error) {
	return s.TracksContext(context.Background(), id)
}

// TracksContext is Tracks bound to ctx. A long list can load for minutes and
// holds the worker, so the caller ends a load that nobody waits for.
func (s *Source) TracksContext(ctx context.Context, id string) ([]playlist.Track, error) {
	return s.tracks(ctx, "tracks", args{"id": id})
}

// The host owns identity and provider metadata. A guest can supply an opaque
// ID instead of a URL so saved playlists never contain expiring URLs.
type item struct {
	Track
	Meta       map[string]string `json:"meta"`
	Unplayable bool              `json:"unplayable"`
	Restricted bool              `json:"restricted"`
	ID         string            `json:"id"`
	Rating     int               `json:"rating"`
	Favorite   bool              `json:"favorite"`
	fault      error             // the row had a value of a wrong type
}

// rows decodes each row alone, so a value of a wrong type costs that value and
// not the list.
type rows []item

func (r *rows) UnmarshalJSON(data []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*r = make(rows, len(raw))
	for i, row := range raw {
		v := &(*r)[i]
		v.fault = json.Unmarshal(row, v)
	}
	return nil
}

// convert makes a track of each row. It leaves out a duration and a rating that
// are out of range. A row that cannot play stays as unplayable, because a
// plugin counts the rows, for example to remove one. The plugin log names the
// first bad row. A list where no row can play returns an error.
func (s *Source) convert(items []item) ([]playlist.Track, error) {
	tracks := make([]playlist.Track, 0, len(items))
	bad, blocked := 0, 0
	var first error
	for i, v := range items {
		path := v.Path
		isAlbum := v.Meta[playlist.MetaKind] == playlist.MetaKindAlbum && v.Meta[playlist.MetaAlbumID] != ""
		switch {
		case isAlbum && (s.has("albums") || s.has("artists")):
			if !webURL(path) {
				path = ""
			}
		case path == "" && v.ID != "" && s.has("resolve"):
			path = s.prefix() + url.PathEscape(v.ID)
		case strings.HasPrefix(path, s.prefix()) && s.has("resolve"):
		case webURL(path):
		default:
			path, v.Unplayable = s.prefix()+url.PathEscape(v.ID), true
			delete(v.Meta, playlist.MetaKind) // Enter must not open an album.
			v.fault = cmp.Or(v.fault, errors.New("invalid track path or missing resolver"))
			blocked++
		}
		if v.Duration < 0 || v.Duration > 1<<31-1 {
			v.Duration, v.fault = 0, cmp.Or(v.fault, errors.New("invalid duration"))
		}
		if v.Rating < 0 || v.Rating > 5 {
			v.Rating, v.fault = 0, cmp.Or(v.fault, errors.New("invalid rating"))
		}
		if v.fault != nil {
			bad++
			first = cmp.Or(first, fmt.Errorf("track %d: %w", i+1, v.fault))
		}
		meta := map[string]string{"plugin.id": s.guest.ID, "plugin.track": v.ID}
		for k, value := range v.Meta {
			if strings.HasPrefix(k, s.guest.ID+".") || k == playlist.MetaKind || k == playlist.MetaAlbumID {
				meta[k] = value
			}
		}
		tracks = append(tracks, playlist.Track{Path: path, Title: v.Title, Artist: v.Artist, Album: v.Album, Genre: v.Genre, TrackNumber: v.Number, DurationSecs: v.Duration, Year: v.Year, Stream: path != "", Realtime: v.Live, UserRating: v.Rating, Bookmark: v.Favorite, AlbumArtURL: v.ArtURL, ProviderMeta: meta, Unplayable: v.Unplayable, Restricted: v.Restricted})
	}
	if blocked > 0 && blocked == len(items) {
		return nil, fmt.Errorf("%s: %w", s.Name(), first)
	}
	if bad > 0 {
		s.guest.manager.logger.log(s.guest.ID, "warn", "%d of %d tracks have bad values. The first is %v", bad, len(items), first)
	}
	return tracks, nil
}
func (s *Source) tracks(ctx context.Context, op string, in args) ([]playlist.Track, error) {
	var items rows
	if err := s.call(ctx, op, in, &items); err != nil {
		return nil, err
	}
	return s.convert(items)
}
func webURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Hostname() != "" && (u.Scheme == "http" || u.Scheme == "https")
}
func (s *Source) Register(p *player.Player) {
	if !s.has("resolve") {
		return
	}
	p.RegisterSourceResolver(s.prefix(), s.Resolve)
	if legacy := s.guest.Provider.LegacyPrefix; legacy != "" {
		p.RegisterSourceResolver(legacy, s.Resolve)
	}
	for _, scheme := range s.guest.Provider.Schemes {
		p.RegisterSourceResolver("plugin+"+scheme+"://"+s.guest.ID+"/", s.Resolve)
	}
}

// Resolve ends with ctx, because each skipped track holds the worker.
func (s *Source) Resolve(ctx context.Context, uri string) (player.ResolvedSource, error) {
	_, raw, ok := strings.Cut(uri, "://"+s.guest.ID+"/")
	if !ok && s.guest.Provider != nil && s.guest.Provider.LegacyPrefix != "" {
		raw, ok = strings.CutPrefix(uri, s.guest.Provider.LegacyPrefix)
	}
	if !ok {
		return player.ResolvedSource{}, errors.New("wrong plugin URI")
	}
	id, err := url.PathUnescape(raw)
	if err != nil {
		return player.ResolvedSource{}, err
	}
	var resolved struct {
		player.ResolvedSource
		Stream string
		Size   int64
	}
	if err := s.call(ctx, "resolve", args{"id": id, "uri": uri}, &resolved); err != nil {
		return player.ResolvedSource{}, err
	}
	src := resolved.ResolvedSource
	if resolved.Stream != "" {
		if resolved.Size <= 0 || resolved.Size > 16<<30 || len(resolved.Stream) > 1024 || src.URL != "" || len(src.Segments) > 0 {
			return player.ResolvedSource{}, errors.New("invalid provider byte stream")
		}
		src.Open = func(ctx context.Context) (io.ReadCloser, int64, error) {
			return &byteStream{ctx: ctx, source: s, token: resolved.Stream, size: resolved.Size}, resolved.Size, nil
		}
		return src, nil
	}
	if len(src.Segments) == 0 && !webURL(src.URL) {
		return player.ResolvedSource{}, errors.New("expected an HTTP audio source")
	}
	for _, segment := range src.Segments {
		if !webURL(segment) {
			return player.ResolvedSource{}, errors.New("invalid segment URL")
		}
	}
	return src, nil
}

// closeLate closes the byte stream of a resolve whose caller left. A provider
// can limit the number of its open streams.
func (p *guest) closeLate(resolved json.RawMessage) {
	var late struct{ Stream string }
	if json.Unmarshal(resolved, &late) == nil && late.Stream != "" {
		p.emit("provider.close", args{"stream": late.Stream})
	}
}

type byteStream struct {
	ctx          context.Context
	source       *Source
	token        string
	offset, size int64
}

func (b *byteStream) Read(dst []byte) (int, error) {
	if b.offset == b.size {
		return 0, io.EOF
	}
	if len(dst) == 0 {
		return 0, nil
	}
	limit := min(int64(len(dst)), b.size-b.offset, 256<<10)
	var chunk []byte
	if err := b.source.call(b.ctx, "read", args{"stream": b.token, "offset": b.offset, "limit": limit}, &chunk); err != nil {
		return 0, err
	}
	if len(chunk) == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	if int64(len(chunk)) > limit {
		return 0, errors.New("provider chunk exceeds requested size")
	}
	b.offset += int64(len(chunk))
	return copy(dst, chunk), nil
}

func (b *byteStream) Close() error {
	b.source.guest.emit("provider.close", args{"stream": b.token})
	return nil
}

func (f features) SearchTracks(ctx context.Context, q string, limit int) ([]playlist.Track, error) {
	return f.tracks(ctx, "search", args{"query": q, "limit": limit})
}
func (f features) BrowseLabels() (string, string) {
	labels := f.guest.Provider.Labels
	return labels[0], labels[1]
}
func (f features) TracksWindow(ctx context.Context, id string, offset, limit int) ([]playlist.Track, bool, error) {
	var page struct {
		Tracks rows
		More   bool
	}
	if err := f.call(ctx, "window", args{"id": id, "offset": offset, "limit": limit}, &page); err != nil {
		return nil, false, err
	}
	tracks, err := f.convert(page.Tracks)
	return tracks, page.More, err
}
func (f features) Artists() ([]provider.ArtistInfo, error) {
	return fetchContext[[]provider.ArtistInfo](f.ctx, f.Source, "artists", nil)
}
func (f features) ArtistAlbums(id string) ([]provider.AlbumInfo, error) {
	return fetchContext[[]provider.AlbumInfo](f.ctx, f.Source, "artist_albums", args{"id": id})
}

// ArtistForTrack reads the artist that the plugin named in the track metadata.
// Implements provider.TrackArtistResolver.
func (f features) ArtistForTrack(t playlist.Track) (provider.ArtistInfo, bool) {
	id := t.Meta(f.guest.ID + ".artist_id")
	if id == "" || !f.Owns(t) {
		return provider.ArtistInfo{}, false
	}
	return provider.ArtistInfo{ID: id, Name: cmp.Or(t.Meta(f.guest.ID+".artist_name"), t.Artist)}, true
}
func (f features) AlbumList(sort string, offset, size int) ([]provider.AlbumInfo, error) {
	return fetchContext[[]provider.AlbumInfo](f.ctx, f.Source, "albums", args{"sort": sort, "offset": offset, "limit": size})
}
func (f features) DefaultAlbumSort() string {
	if values := f.guest.Provider.AlbumSort; len(values) > 0 {
		return values[0].ID
	}
	return "name"
}
func sortOptions(views []wasm.View) []provider.SortType {
	options := make([]provider.SortType, len(views))
	for j, v := range views {
		options[j] = provider.SortType{ID: v.ID, Label: v.Name}
	}
	return options
}
func (f features) AlbumSortTypes() []provider.SortType {
	if len(f.guest.Provider.AlbumSort) > 0 {
		return sortOptions(f.guest.Provider.AlbumSort)
	}
	return []provider.SortType{{ID: "name", Label: "Name"}, {ID: "newest", Label: "Newest"}}
}
func (f features) AlbumTracks(id string) ([]playlist.Track, error) {
	return f.AlbumTracksContext(f.ctx, id)
}
func (f features) AlbumTracksContext(ctx context.Context, id string) ([]playlist.Track, error) {
	return f.tracks(ctx, "album_tracks", args{"id": id})
}
func (f features) Genres() ([]provider.GenreInfo, error) {
	return fetchContext[[]provider.GenreInfo](f.ctx, f.Source, "genres", nil)
}
func (f features) GenreSortTypes() []provider.SortType {
	if len(f.guest.Provider.GenreSort) > 0 {
		return sortOptions(f.guest.Provider.GenreSort)
	}
	return []provider.SortType{{ID: "name", Label: "Name"}}
}
func (f features) SearchGenres(ctx context.Context, query string, limit int) ([]provider.GenreInfo, error) {
	var out []provider.GenreInfo
	err := f.call(ctx, "genre_search", args{"query": query, "limit": limit}, &out)
	return out, err
}

func (f features) ToggleGenreFavorite(id string) (bool, error) {
	return fetch[bool](f.Source, "genre_favorite", args{"id": id})
}
func (f features) Dialogs() ([]playlist.PlaylistInfo, error) {
	return fetchContext[[]playlist.PlaylistInfo](f.ctx, f.Source, "dialogs", nil)
}
func (f features) Chats() ([]string, error) {
	return fetchContext[[]string](f.ctx, f.Source, "chats", nil)
}
func (f features) SetChats(ids []string) error {
	return f.call(context.Background(), "set_chats", args{"ids": ids}, nil)
}
func (f features) GenreTracks(id, sort string) ([]playlist.Track, error) {
	return f.tracks(f.ctx, "genre_tracks", args{"id": id, "sort": sort})
}
func (f features) CanRelate(t playlist.Track) bool { return f.Owns(t) }
func (f features) RelatedTracks(ctx context.Context, t playlist.Track, n int) ([]playlist.Track, error) {
	return f.tracks(ctx, "related", args{"track": t, "limit": n})
}
func (f features) TracksPage(id string, offset int) ([]playlist.Track, int, error) {
	var page struct {
		Tracks rows
		Next   int
	}
	if err := f.call(f.ctx, "page", args{"id": id, "offset": offset}, &page); err != nil {
		return nil, 0, err
	}
	if page.Next < 0 || page.Next != 0 && page.Next == offset {
		return nil, 0, errors.New("invalid next page offset")
	}
	tracks, err := f.convert(page.Tracks)
	return tracks, page.Next, err
}
func (f features) Refresh() { f.guest.emit("provider.refresh", args{}) }

// Authenticate waits for a sign-in in the browser. It ends an earlier sign-in
// of the plugin that still waits.
func (f features) Authenticate() error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if old := f.guest.signIn.Swap(&cancel); old != nil {
		(*old)()
	}
	defer f.guest.signIn.CompareAndSwap(&cancel, nil)
	return f.call(ctx, "authenticate", nil, nil)
}
func (f features) CanFavoriteTrack(t playlist.Track) bool { return f.Owns(t) }
func (f features) SetTrackFavorite(ctx context.Context, t playlist.Track, on bool) error {
	return f.call(ctx, "favorite", args{"track": t, "favorite": on}, nil)
}
func (f features) CanRateTrack(t playlist.Track) bool { return f.Owns(t) }
func (f features) SetTrackRating(ctx context.Context, t playlist.Track, n int) error {
	return f.call(ctx, "rating", args{"track": t, "rating": n}, nil)
}
func (f features) CanReportPlayback(t playlist.Track) bool { return f.Owns(t) }
func (f features) ReportNowPlaying(t playlist.Track, pos time.Duration, seek bool) error {
	return f.call(context.Background(), "now_playing", args{"track": t, "position": pos.Seconds(), "seekable": seek}, nil)
}
func (f features) ReportScrobble(t playlist.Track, elapsed, dur time.Duration, seek bool) error {
	return f.call(context.Background(), "scrobble", args{"track": t, "elapsed": elapsed.Seconds(), "duration": dur.Seconds(), "seekable": seek}, nil)
}
func (f features) ReportProgress(t playlist.Track, pos time.Duration) error {
	return f.call(context.Background(), "progress", args{"track": t, "position": pos.Seconds()}, nil)
}
func (f features) CanTrackPosition(t playlist.Track) bool { return f.Owns(t) }
func (f features) TrackPosition(t playlist.Track) time.Duration {
	pos, _ := fetch[float64](f.Source, "position", args{"track": t})
	return time.Duration(pos * 1e9)
}
func (f features) ResumeTarget(id string, tracks []playlist.Track) (int, time.Duration) {
	v, _ := fetch[struct {
		Index    int
		Position float64
	}](f.Source, "resume", args{"id": id, "tracks": tracks})
	return v.Index, time.Duration(v.Position * 1e9)
}
func (f features) AddTrackToPlaylist(ctx context.Context, id string, t playlist.Track) error {
	return f.call(ctx, "add", args{"id": id, "track": t}, nil)
}
func (f features) CreatePlaylist(ctx context.Context, name string) (string, error) {
	var id string
	err := f.call(ctx, "create", args{"name": name}, &id)
	return id, err
}

// The next 4 edits end with f.ctx too. An edit that waits for a long list then
// never runs after its client reported a failure.
func (f features) DeletePlaylist(id string) error {
	return f.call(f.ctx, "delete", args{"id": id}, nil)
}
func (f features) RemoveTrack(id string, idx int) error {
	return f.call(f.ctx, "remove", args{"id": id, "index": idx}, nil)
}
func (f features) RenamePlaylist(old, name string) error {
	return f.call(f.ctx, "rename", args{"id": old, "name": name}, nil)
}
func (f features) SavePlaylist(id string, tracks []playlist.Track) error {
	return f.call(f.ctx, "save", args{"id": id, "tracks": tracks}, nil)
}

func (s *Source) TrackLyrics(ctx context.Context, t playlist.Track) ([]lyrics.Line, error) {
	if !s.has("lyrics") || !s.Owns(t) {
		return nil, lyrics.ErrNotFound
	}
	var text string
	if err := s.call(ctx, "lyrics", args{"track": t}, &text); err != nil {
		return nil, err
	}
	return lyrics.ParseEmbedded(text), nil
}

// artworkRetry is the wait after the first lookup without a cover. Each wait is
// twice as long as the one before it, because the worker of the plugin may also
// read the audio.
const artworkRetry = 10 * time.Second

// The Model requests artwork on its UI goroutine. Return a cached result and
// schedule one lookup at a time. A later state tick picks up the result. A
// plugin can fail or load its library first, so a lookup without a cover
// repeats while the track plays.
func (f features) ArtworkFor(t playlist.Track) (string, bool) {
	if !f.Owns(t) {
		return "", false
	}
	f.artMu.Lock()
	defer f.artMu.Unlock()
	lookup := !f.artRetry.IsZero() && !time.Now().Before(f.artRetry)
	if f.artPath != t.Path {
		f.artPath, f.artURL, f.artWait = t.Path, "", artworkRetry
		lookup = true
	}
	if lookup {
		f.artRetry = time.Time{}
		go func() {
			art, _ := fetch[string](f.Source, "artwork", args{"track": t})
			f.artMu.Lock()
			defer f.artMu.Unlock()
			if f.artPath != t.Path {
				return
			}
			f.artURL = art
			if art == "" {
				f.artRetry = time.Now().Add(f.artWait)
				f.artWait *= 2
			}
		}()
	}
	return f.artURL, f.artURL != ""
}
