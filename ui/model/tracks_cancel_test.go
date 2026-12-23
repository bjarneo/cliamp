package model

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// longListProvider loads each list until its context ends, as a plugin does
// for a very long list.
type longListProvider struct {
	commandsTestProvider
	started, stopped chan struct{}
}

func newLongListProvider() longListProvider {
	return longListProvider{
		commandsTestProvider: commandsTestProvider{name: "Long"},
		started:              make(chan struct{}), stopped: make(chan struct{}),
	}
}

func (p longListProvider) TracksContext(ctx context.Context, id string) ([]playlist.Track, error) {
	close(p.started)
	<-ctx.Done()
	close(p.stopped)
	return nil, ctx.Err()
}

func (longListProvider) BrowseEntries() []provider.BrowseEntry {
	return []provider.BrowseEntry{{ID: "artists", Name: "Artists", Mode: provider.BrowseArtists}}
}

func (longListProvider) Artists() ([]provider.ArtistInfo, error) { return nil, nil }

func (longListProvider) ArtistAlbums(string) ([]provider.AlbumInfo, error) { return nil, nil }

// openLongList opens the first of 3 rows in the pane and waits for the call of
// the provider. The channel gets the message of the load.
func openLongList(t *testing.T) (Model, longListProvider, <-chan tea.Msg) {
	t.Helper()
	prov := newLongListProvider()
	m := keybindingTestModel()
	m.provider = prov
	m.providers = append(m.providers, provider.Entry{Key: "long", Name: "Long", Provider: prov})
	m.provPillIdx = len(m.providers) - 1
	m.focus = focusProvider
	m.provPane.setLists([]playlist.PlaylistInfo{{ID: "1", Name: "First"}, {ID: "2", Name: "Second"}, {ID: "artists", Name: "Artists"}})
	m.activeProviderPlaylistID = "2"

	load := m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if load == nil {
		t.Fatal("Enter did not start the load")
	}
	loaded := make(chan tea.Msg, 1)
	go func() { loaded <- load() }()
	waitClosed(t, prov.started, "the provider call did not start")
	return m, prov, loaded
}

// Esc leaves the pane. The list must not replace the queue later.
func TestEscStopsTheLoadOfAList(t *testing.T) {
	m, prov, loaded := openLongList(t)
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	waitClosed(t, prov.stopped, "the load did not stop")
	m.handleTracksLoaded((<-loaded).(tracksLoadedMsg))
	if m.focus != focusPlaylist || m.provPane.loading || m.err != nil {
		t.Errorf("after Esc: focus %v, loading %v, error %v", m.focus, m.provPane.loading, m.err)
	}
	if m.activeProviderPlaylistID != "2" {
		t.Errorf("open list = %q, want the list that the queue still has", m.activeProviderPlaylistID)
	}
}

// A new queue can replace the old list while a list loads. No list then has the
// mark after the next load stops.
func TestEscAfterANewQueueSetsNoMark(t *testing.T) {
	m, _, _ := openLongList(t)
	m.replacePlaylist([]playlist.Track{{Path: "/new.mp3"}})
	m.provPane.cursor = 1
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.activeProviderPlaylistID != "" {
		t.Errorf("open list = %q, but the queue holds no list of the pane", m.activeProviderPlaylistID)
	}
}

func TestLeavingAListStopsItsLoad(t *testing.T) {
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	for _, tc := range []struct {
		name    string
		leave   func(m *Model) tea.Cmd
		stops   bool
		browses bool // the browser opens, so the pane loads nothing
	}{
		{"open another list", func(m *Model) tea.Cmd {
			m.provPane.cursor = 1
			return m.handleKey(enter)
		}, true, false},
		{"open another list from the filter", func(m *Model) tea.Cmd {
			for _, key := range "/second" {
				m.handleKey(tea.KeyPressMsg{Code: key, Text: string(key)})
			}
			return m.handleKey(enter)
		}, true, false},
		{"open a browse entry", func(m *Model) tea.Cmd {
			m.provPane.cursor = 2
			return m.handleKey(enter)
		}, true, true},
		{"choose another source", func(m *Model) tea.Cmd { return m.switchProvider(0) }, true, false},
		{"open the same list again", func(m *Model) tea.Cmd { return m.handleKey(enter) }, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, prov, loaded := openLongList(t)
			next := tc.leave(&m)
			if !tc.stops {
				if next != nil {
					t.Fatal("the load of the same list started again")
				}
				select {
				case <-prov.stopped:
					t.Fatal("the load stopped")
				case <-time.After(20 * time.Millisecond):
				}
				m.nextTracksRequest()
				return
			}
			if next == nil {
				t.Fatal("no new load started")
			}
			waitClosed(t, prov.stopped, "the old load did not stop")
			msg, ok := (<-loaded).(tracksLoadedMsg)
			if !ok || !errors.Is(msg.err, context.Canceled) {
				t.Fatalf("old load = %+v, want a cancel", msg)
			}
			m.handleTracksLoaded(msg)
			if m.err != nil || m.navBrowser.visible != tc.browses || m.provPane.loading == tc.browses {
				t.Fatalf("after the old load: error %v, browser %v, loading %v", m.err, m.navBrowser.visible, m.provPane.loading)
			}
		})
	}
}

// longAlbumProvider also loads each album until its context ends.
type longAlbumProvider struct{ longListProvider }

func (p longAlbumProvider) AlbumTracks(string) ([]playlist.Track, error) {
	return nil, errors.New("the load has no context")
}

func (p longAlbumProvider) AlbumTracksContext(ctx context.Context, id string) ([]playlist.Track, error) {
	return p.TracksContext(ctx, id)
}

// longEditor also loads its playlists and runs each edit until its context ends,
// as a plugin does whose worker loads a long list.
type longEditor struct {
	longListProvider
	ctx context.Context
}

func (p longEditor) WithContext(ctx context.Context) any {
	p.ctx = ctx
	return p
}

func (p longEditor) wait(ctx context.Context) error {
	_, err := p.TracksContext(ctx, "")
	return err
}

func (p longEditor) PlaylistsContext(ctx context.Context) ([]playlist.PlaylistInfo, error) {
	return nil, p.wait(ctx)
}

func (longEditor) Refresh() {}

func (p longEditor) RenamePlaylist(string, string) error { return p.wait(p.ctx) }

func (p longEditor) DeletePlaylist(string) error { return p.wait(p.ctx) }

func (p longEditor) RemoveTrack(string, int) error { return p.wait(p.ctx) }

func (p longEditor) SavePlaylist(string, []playlist.Track) error { return p.wait(p.ctx) }

func (p longEditor) AddTrackToPlaylist(ctx context.Context, _ string, _ playlist.Track) error {
	return p.wait(ctx)
}

func (longEditor) CanRateTrack(playlist.Track) bool { return true }

func (p longEditor) SetTrackRating(ctx context.Context, _ playlist.Track, _ int) error {
	return p.wait(ctx)
}

// The lists of a source that the user left hold up the next call of its plugin.
func TestLeavingASourceStopsItsLists(t *testing.T) {
	for _, tc := range []struct {
		name string
		load func(m *Model) tea.Cmd
	}{
		{"first load", func(m *Model) tea.Cmd { return m.Init() }},
		{"load after a switch", func(m *Model) tea.Cmd { return m.switchProvider(m.provPillIdx) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prov := longEditor{newLongListProvider(), context.Background()}
			m := keybindingTestModel()
			m.ensureRuntime() // Init gets a copy of the Model
			m.provider = prov
			m.providers = append(m.providers, provider.Entry{Key: "long", Name: "Long", Provider: prov})
			m.provPillIdx = len(m.providers) - 1
			go runCmd(tc.load(&m))
			waitClosed(t, prov.started, "the provider call did not start")
			m.switchProvider(0)
			waitClosed(t, prov.stopped, "the lists still load")
		})
	}
}

// longChats loads its chats until its context ends. With a filter set, only the
// rows of that filter load until then.
type longChats struct {
	longEditor
	filter []string
}

func (p longChats) WithContext(ctx context.Context) any {
	p.ctx = ctx
	return p
}

func (p longChats) Dialogs() ([]playlist.PlaylistInfo, error) {
	if p.filter != nil {
		return nil, nil
	}
	return nil, p.wait(p.ctx)
}

func (p longChats) Chats() ([]string, error) { return p.filter, nil }

func (longChats) SetChats([]string) error { return nil }

// The chat picker loads each chat of an account, which holds up the next call of
// the plugin.
func TestLeavingTheChatPickerStopsItsLoad(t *testing.T) {
	for _, filter := range [][]string{nil, {"c:1"}} {
		for name, leave := range map[string]func(*testing.T, *Model){
			"esc":            func(t *testing.T, m *Model) { press(t, m, "esc") },
			"another source": func(_ *testing.T, m *Model) { m.switchProvider(0) },
		} {
			t.Run(fmt.Sprintf("%s with filter %v", name, filter), func(t *testing.T) {
				prov := longChats{longEditor{newLongListProvider(), context.Background()}, filter}
				m := keybindingTestModel()
				m.provider = prov
				m.focus = focusProvider
				load := m.startChatPicker()
				loaded := make(chan tea.Msg, 1)
				go func() { loaded <- load() }()
				waitClosed(t, prov.started, "the provider call did not start")
				leave(t, &m)
				waitClosed(t, prov.stopped, "the chats still load")
				sendMsg(&m, <-loaded)
				if m.err != nil || m.provPane.picking {
					t.Fatalf("error = %v, picker open = %v, want neither after the user left", m.err, m.provPane.picking)
				}
			})
		}
	}
}

// longPager loads the page at offset end until its context ends, and each page
// before it at once.
type longPager struct {
	longListProvider
	ctx context.Context
	end int
}

func (p longPager) WithContext(ctx context.Context) any {
	p.ctx = ctx
	return p
}

func (p longPager) TracksPage(_ string, offset int) ([]playlist.Track, int, error) {
	if offset < p.end {
		return []playlist.Track{{Path: "https://example.org/1.mp3", Stream: true}}, offset + 1, nil
	}
	_, err := p.TracksContext(p.ctx, "")
	return nil, 0, err
}

// The first page of a list goes to the pane, and the later pages to the queue.
func TestLeavingAPagedListStopsItsLoad(t *testing.T) {
	replace := func(m *Model) { m.replaceQueue([]playlist.Track{{Path: "/new.mp3"}}) }
	for _, tc := range []struct {
		name  string
		end   int
		leave func(*Model)
	}{
		{"first page", 0, func(m *Model) { m.handleKey(tea.KeyPressMsg{Code: tea.KeyEscape}) }},
		{"later page", 1, replace},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prov := longPager{newLongListProvider(), context.Background(), tc.end}
			m := keybindingTestModel()
			m.provider = prov
			m.focus = focusProvider
			m.provPane.setLists([]playlist.PlaylistInfo{{ID: "1", Name: "First"}})
			load := m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
			for range tc.end {
				load = run(&m, load)
			}
			loaded := make(chan []tea.Msg, 1)
			go func() { loaded <- runCmd(load) }()
			waitClosed(t, prov.started, "the provider call did not start")
			tc.leave(&m)
			waitClosed(t, prov.stopped, "the page still loads")
			for _, msg := range <-loaded {
				sendMsg(&m, msg)
			}
			if m.err != nil || m.tracksPaging {
				t.Fatalf("error = %v, paging = %v, want none after the user left", m.err, m.tracksPaging)
			}
		})
	}
}

// longWindowProvider also loads each window until its context ends.
type longWindowProvider struct{ longListProvider }

func (p longWindowProvider) TracksWindow(ctx context.Context, id string, _, _ int) ([]playlist.Track, bool, error) {
	tracks, err := p.TracksContext(ctx, id)
	return tracks, false, err
}

// longBrowser also loads each list of the browser until its context ends. It
// returns albums at once.
type longBrowser struct {
	longListProvider
	ctx    context.Context
	albums []provider.AlbumInfo
}

func (p longBrowser) WithContext(ctx context.Context) any {
	p.ctx = ctx
	return p
}

func (p longBrowser) wait() error {
	_, err := p.TracksContext(p.ctx, "")
	return err
}

func (p longBrowser) Artists() ([]provider.ArtistInfo, error) { return nil, p.wait() }

func (p longBrowser) ArtistAlbums(string) ([]provider.AlbumInfo, error) {
	if p.albums != nil {
		return p.albums, nil
	}
	return nil, p.wait()
}

func (p longBrowser) AlbumList(string, int, int) ([]provider.AlbumInfo, error) { return nil, p.wait() }

func (longBrowser) AlbumSortTypes() []provider.SortType { return []provider.SortType{{ID: "name"}} }

func (longBrowser) DefaultAlbumSort() string { return "name" }

func (p longBrowser) AlbumTracks(string) ([]playlist.Track, error) { return nil, p.wait() }

func (p longBrowser) Genres() ([]provider.GenreInfo, error) { return nil, p.wait() }

func (longBrowser) GenreSortTypes() []provider.SortType { return []provider.SortType{{ID: "name"}} }

func (p longBrowser) GenreTracks(string, string) ([]playlist.Track, error) { return nil, p.wait() }

// A list that the user leaves in the browser holds up the next track of the
// same plugin, as a list of the source pane does.
func TestLeavingTheBrowserStopsItsLoad(t *testing.T) {
	open := func(mode provider.BrowseMode) func(*Model, longBrowser) tea.Cmd {
		return func(m *Model, p longBrowser) tea.Cmd { return m.openNavBrowserAt(p, mode) }
	}
	at := func(key string, mode navBrowseModeType, screen navBrowseScreenType) func(*Model, longBrowser) tea.Cmd {
		return func(m *Model, p longBrowser) tea.Cmd {
			m.openNavBrowserWith(p)
			nav := &m.navBrowser
			nav.mode, nav.screen = mode, screen
			nav.artists, nav.albums = []provider.ArtistInfo{{ID: "1"}}, []provider.AlbumInfo{{ID: "1"}, {ID: "2"}}
			nav.genreSorts = p.GenreSortTypes()
			return press(t, m, key)
		}
	}
	const list, sorts = navBrowseScreenList, navBrowseScreenAlbums
	for _, tc := range []struct {
		name   string
		albums []provider.AlbumInfo
		load   func(*Model, longBrowser) tea.Cmd
	}{
		{"artists", nil, open(provider.BrowseArtists)},
		{"albums", nil, open(provider.BrowseAlbums)},
		{"genres", nil, open(provider.BrowseGenres)},
		{"albums of an artist", nil, at("enter", navBrowseModeByArtistAlbum, list)},
		{"albums for the tracks of an artist", nil, at("enter", navBrowseModeByArtist, list)},
		{"tracks of an artist", []provider.AlbumInfo{{ID: "1"}}, at("enter", navBrowseModeByArtist, list)},
		{"tracks of an album", nil, at("enter", navBrowseModeByAlbum, list)},
		{"tracks of a genre", nil, at("enter", navBrowseModeByGenre, sorts)},
		{"more albums", nil, at("down", navBrowseModeByAlbum, list)},
		{"albums in another order", nil, at("s", navBrowseModeByAlbum, list)},
		{"all albums for a filter", nil, at("/", navBrowseModeByAlbum, list)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prov := longBrowser{newLongListProvider(), context.Background(), tc.albums}
			m := keybindingTestModel()
			load := tc.load(&m, prov)
			if load == nil {
				t.Fatal("no load started")
			}
			go runCmd(load)
			waitClosed(t, prov.started, "the provider call did not start")
			press(t, &m, "esc", "esc") // the first one can close the filter
			waitClosed(t, prov.stopped, "the load did not stop")
		})
	}
}

func TestIPCCancelStopsATracksLoad(t *testing.T) {
	album := func(p longListProvider) playlist.Provider { return longAlbumProvider{p} }
	browser := func(p longListProvider) playlist.Provider { return longBrowser{p, context.Background(), nil} }
	window := func(p longListProvider) playlist.Provider { return longWindowProvider{p} }
	editor := func(p longListProvider) playlist.Provider { return longEditor{p, context.Background()} }
	track := ipc.Track{Path: "https://example.org/1.mp3"}
	for _, tc := range []struct {
		name, method string
		params       ipc.Params
		provider     func(longListProvider) playlist.Provider
	}{
		{"tracks", "provider.tracks", ipc.Params{Provider: "long", Playlist: "1"}, album},
		{"window of the tracks", "provider.tracks", ipc.Params{Provider: "long", Playlist: "1"}, window},
		{"album tracks", "provider.album_tracks", ipc.Params{Provider: "long", Album: "1"}, album},
		{"artists", "provider.artists", ipc.Params{Provider: "long"}, browser},
		{"albums of an artist", "provider.artist_albums", ipc.Params{Provider: "long", Artist: "1"}, browser},
		{"albums", "provider.albums", ipc.Params{Provider: "long"}, browser},
		{"queue from a list", "queue.load", ipc.Params{Provider: "long", Playlist: "1"}, album},
		{"queue from an album", "queue.load", ipc.Params{Provider: "long", Album: "1"}, album},
		{"playlists", "provider.playlists", ipc.Params{Provider: "long"}, editor},
		{"refresh", "provider.refresh", ipc.Params{Provider: "long"}, editor},
		{"rename", "playlist.rename", ipc.Params{Provider: "long", Playlist: "1", Name: "New"}, editor},
		{"delete", "playlist.delete", ipc.Params{Provider: "long", Playlist: "1"}, editor},
		{"remove a track", "playlist.remove", ipc.Params{Provider: "long", Playlist: "1", Index: new(0)}, editor},
		{"replace the tracks", "playlist.replace", ipc.Params{Provider: "long", Playlist: "1", Tracks: []ipc.Track{track}}, editor},
		{"rating", "track.rate", ipc.Params{Track: &track, Rating: new(3)}, editor},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prov := newLongListProvider()
			m := Model{playlist: playlist.New(), providers: []provider.Entry{{Key: "long", Name: "Long", Provider: tc.provider(prov)}}}
			msg := ipcCall(t, tc.method, tc.params)
			cmd := m.handleIPCCall(msg)
			if cmd == nil {
				t.Fatal("no command started")
			}
			go cmd()
			waitClosed(t, prov.started, "the provider call did not start")
			if err := msg.Call.Jobs.Cancel(msg.Call.JobID); err != nil {
				t.Fatal(err)
			}
			waitClosed(t, prov.stopped, "the cancel did not stop the provider call")
		})
	}
}
