package model

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
)

func TestCanceledSearchOverlayAlbumResponseIsIgnored(t *testing.T) {
	tests := []struct {
		name   string
		cancel func(*Model)
	}{
		{
			name: "close overlay",
			cancel: func(m *Model) {
				m.closeSearchOverlay()
			},
		},
		{
			name: "back to input",
			cancel: func(m *Model) {
				m.handleSearchOverlayResultsKey(tea.KeyPressMsg{Code: tea.KeyEscape})
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			canceled := make(chan struct{})
			m := Model{
				playlist: playlist.New(),
				searchOverlay: searchOverlayState{
					visible:      true,
					screen:       searchOverlayResults,
					albumLoading: true,
					cancel:       func() { close(canceled) },
				},
			}
			const gen = 7
			m.requests.searchOverlayAlbum = gen

			tt.cancel(&m)
			select {
			case <-canceled:
			default:
				t.Fatal("album request context was not canceled")
			}
			if m.requests.searchOverlayAlbum == gen {
				t.Fatal("album request generation was not invalidated")
			}

			updated, cmd := m.Update(searchOverlayAlbumTracksMsg{
				gen:    gen,
				action: searchOverlayAlbumPlay,
				album:  albumResult("Late Album"),
				tracks: []playlist.Track{{Title: "Late Track"}},
			})
			m = updated.(Model)
			if cmd != nil {
				t.Fatal("stale album response returned a command")
			}
			if m.playlist.Len() != 0 {
				t.Fatalf("playlist length = %d after stale response, want 0", m.playlist.Len())
			}
		})
	}
}

type contextAlbumLoader struct{}

func (contextAlbumLoader) AlbumTracks(string) ([]playlist.Track, error) {
	return nil, errors.New("legacy album loader called")
}

func (contextAlbumLoader) AlbumTracksContext(ctx context.Context, _ string) ([]playlist.Track, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestFetchSearchOverlayAlbumTracksCmdUsesContextLoader(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	msg := fetchSearchOverlayAlbumTracksCmd(ctx, contextAlbumLoader{}, albumResult("Album"), searchOverlayAlbumPlay, 1)().(searchOverlayAlbumTracksMsg)
	if !errors.Is(msg.err, context.Canceled) {
		t.Fatalf("album load error = %v, want context.Canceled", msg.err)
	}
}

// The playlists of a plugin can load for minutes. Esc in the results ends the
// load, and a late answer changes nothing.
func TestLeavingSearchOverlayResultsCancelsPlaylistLookup(t *testing.T) {
	prov := longEditor{newLongListProvider(), context.Background()}
	m := keybindingTestModel()
	m.searchOverlay = searchOverlayState{
		visible: true,
		screen:  searchOverlayResults,
		prov:    prov,
		results: []playlist.Track{{Path: "https://example.org/1.mp3", Title: "One"}},
	}
	load := press(t, &m, "p")
	if load == nil {
		t.Fatal("p did not load the playlists")
	}
	gen := m.requests.searchOverlayLists
	loaded := make(chan []tea.Msg, 1)
	go func() { loaded <- runCmd(load) }()
	waitClosed(t, prov.started, "the provider call did not start")

	press(t, &m, "esc")
	waitClosed(t, prov.stopped, "the playlists still load")
	if m.requests.searchOverlayLists == gen {
		t.Fatal("playlist request generation was not invalidated")
	}
	if m.searchOverlay.loading {
		t.Fatal("playlist lookup remained loading")
	}

	late := searchOverlayPlaylistsMsg{gen: gen, providerName: prov.Name(), playlists: []playlist.PlaylistInfo{{ID: "late", Name: "Late"}}}
	for _, msg := range append(<-loaded, late) {
		sendMsg(&m, msg)
	}
	if m.searchOverlay.screen != searchOverlayInput || m.searchOverlay.playlists != nil || m.searchOverlay.err != "" {
		t.Fatalf("stale playlist response changed search state: %+v", m.searchOverlay)
	}
}

// R in the search results replaces the queue with the selected album or track
// and plays its first track, where Enter adds to the queue.
func TestSearchOverlayReplaceQueue(t *testing.T) {
	tests := []struct {
		name   string
		action searchOverlayAlbumAction
		want   []string
		index  int
	}{
		{name: "replace", action: searchOverlayAlbumReplace, want: []string{"d.mp3", "e.mp3"}, index: 0},
		{name: "play keeps the queue", action: searchOverlayAlbumPlay, want: []string{"a.mp3", "b.mp3", "c.mp3", "d.mp3", "e.mp3"}, index: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newPlaybackChange()
			c.m.requests.searchOverlayAlbum = 1
			updated, _ := c.m.Update(searchOverlayAlbumTracksMsg{
				gen:    1,
				action: tt.action,
				album:  albumResult("Album"),
				tracks: []playlist.Track{{Title: "D", Path: "d.mp3"}, {Title: "E", Path: "e.mp3"}},
			})
			m := updated.(Model)
			var got []string
			for _, track := range m.playlist.Tracks() {
				got = append(got, track.Path)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("queue = %v, want %v", got, tt.want)
			}
			if idx := m.playlist.Index(); idx != tt.index {
				t.Fatalf("playlist index = %d, want %d", idx, tt.index)
			}
		})
	}
}

// R replaces the queue at once only when it is empty. A non-empty queue is
// confirmed first, because the replace has no undo snapshot.
func TestSearchOverlayReplaceKey(t *testing.T) {
	trackResult := playlist.Track{Title: "D", Path: "d.mp3"}
	tests := []struct {
		name        string
		result      playlist.Track
		emptyQueue  bool
		keys        []string
		want        []string
		wantPlay    string // the track that starts, or "" when none does
		wantConfirm bool
		expanding   bool
	}{
		{name: "track on empty queue", result: trackResult, emptyQueue: true, keys: []string{"R"}, want: []string{"d.mp3"}, wantPlay: "d.mp3"},
		{name: "track asks first", result: trackResult, keys: []string{"R"}, want: []string{"a.mp3", "b.mp3", "c.mp3"}, wantConfirm: true},
		{name: "track confirmed", result: trackResult, keys: []string{"R", "enter"}, want: []string{"d.mp3"}, wantPlay: "d.mp3"},
		{name: "esc cancels", result: trackResult, keys: []string{"R", "esc"}, want: []string{"a.mp3", "b.mp3", "c.mp3"}},
		{name: "R cancels", result: trackResult, keys: []string{"R", "R"}, want: []string{"a.mp3", "b.mp3", "c.mp3"}},
		{name: "other keys wait", result: trackResult, keys: []string{"R", "a", "q"}, want: []string{"a.mp3", "b.mp3", "c.mp3"}, wantConfirm: true},
		{name: "album on empty queue", result: albumResult("Album"), emptyQueue: true, keys: []string{"R"}, expanding: true},
		{name: "album asks first", result: albumResult("Album"), keys: []string{"R"}, want: []string{"a.mp3", "b.mp3", "c.mp3"}, wantConfirm: true},
		{name: "album confirmed", result: albumResult("Album"), keys: []string{"R", "enter"}, want: []string{"a.mp3", "b.mp3", "c.mp3"}, expanding: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newPlaybackChange()
			if tt.emptyQueue {
				c.m.playlist.Replace(nil)
			}
			c.m.searchOverlay = searchOverlayState{
				visible: true,
				screen:  searchOverlayResults,
				prov:    contextAlbumLoaderProvider{},
				results: []playlist.Track{tt.result},
			}
			for _, key := range tt.keys {
				code := rune(key[0])
				if key == "enter" {
					code = tea.KeyEnter
				} else if key == "esc" {
					code = tea.KeyEscape
				}
				text := key
				if len(key) > 1 {
					text = ""
				}
				c.m.handleSearchOverlayResultsKey(tea.KeyPressMsg{Code: code, Text: text})
			}
			if c.m.searchOverlay.confirmReplace != tt.wantConfirm {
				t.Fatalf("confirmReplace = %v, want %v", c.m.searchOverlay.confirmReplace, tt.wantConfirm)
			}
			if c.m.searchOverlay.albumLoading != tt.expanding {
				t.Fatalf("albumLoading = %v, want %v", c.m.searchOverlay.albumLoading, tt.expanding)
			}
			var got []string
			for _, track := range c.m.playlist.Tracks() {
				got = append(got, track.Path)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("queue = %v, want %v", got, tt.want)
			}
			if tt.wantPlay == "" {
				return
			}
			if c.m.playingTrack.Path != tt.wantPlay {
				t.Fatalf("playing %q, want %q", c.m.playingTrack.Path, tt.wantPlay)
			}
			if c.m.playlist.Index() != 0 || c.m.focus != focusPlaylist {
				t.Fatalf("index = %d, focus = %v; want 0 and the playlist", c.m.playlist.Index(), c.m.focus)
			}
			if !strings.HasPrefix(c.m.status.text, "Replaced queue with") {
				t.Fatalf("status = %q", c.m.status.text)
			}
		})
	}
}

// A warning from starting the new queue is not replaced by the success line.
func TestSearchOverlayReplaceKeepsStartWarning(t *testing.T) {
	c := newPlaybackChange()
	c.m.focus = focusProvider
	c.m.requests.searchOverlayAlbum = 1
	updated, _ := c.m.Update(searchOverlayAlbumTracksMsg{
		gen:    1,
		action: searchOverlayAlbumReplace,
		album:  albumResult("Album"),
		tracks: []playlist.Track{{Title: "D", Path: "d.mp3", Unplayable: true}},
	})
	m := updated.(Model)
	if m.status.text != "No available tracks" {
		t.Fatalf("status = %q, want the start warning", m.status.text)
	}
	if m.focus != focusPlaylist {
		t.Fatalf("focus = %v, want the playlist", m.focus)
	}
}

// R closes the search overlay on album replace even when keep_search_open is true.
func TestSearchOverlayAlbumReplaceClosesWhenKeepSearchOpen(t *testing.T) {
	c := newPlaybackChange()
	c.m.SetKeepSearchOpen(true)
	c.m.searchOverlay.visible = true
	c.m.searchOverlay.screen = searchOverlayResults
	c.m.requests.searchOverlayAlbum = 1
	updated, _ := c.m.Update(searchOverlayAlbumTracksMsg{
		gen:    1,
		action: searchOverlayAlbumReplace,
		album:  albumResult("Album"),
		tracks: []playlist.Track{{Title: "D", Path: "d.mp3"}},
	})
	m := updated.(Model)
	if m.searchOverlay.visible {
		t.Fatal("searchOverlay remained visible after album replace with keep_search_open=true")
	}
}

// contextAlbumLoaderProvider is a provider that can expand albums.
type contextAlbumLoaderProvider struct {
	commandsTestProvider
	contextAlbumLoader
}

type showTestProvider struct{ commandsTestProvider }

func (showTestProvider) ShowEpisodes(context.Context, playlist.Track, int) ([]playlist.Track, int, error) {
	return []playlist.Track{{Title: "Episode"}}, 0, nil
}

func TestBrowseShowAndBack(t *testing.T) {
	show := playlist.Track{Title: "Example Show", Path: "example:show:abc", ProviderMeta: map[string]string{playlist.MetaKind: playlist.MetaKindPodcastShow}}
	m := Model{playlist: playlist.New(), showFilenames: true, searchOverlay: searchOverlayState{
		prov: showTestProvider{}, visible: true, screen: searchOverlayResults, results: []playlist.Track{{}, show}, cursor: 1,
	}}
	m.layout.panelWidth = 120
	if got := searchOverlaySection(show); got != "Podcasts" {
		t.Fatal(got)
	}
	if line := m.trackLine(show, trackRow{}); !strings.Contains(line, show.Title) || strings.Contains(line, show.Path) {
		t.Fatalf("show row = %q", line)
	}
	if hasSearchSelection(&m) {
		t.Fatal("show offered queue actions")
	}
	for _, key := range "aqRwpf" {
		m.searchOverlay.err = ""
		if cmd := m.handleSearchOverlayResultsKey(tea.KeyPressMsg{Code: key, Text: string(key)}); cmd != nil || m.searchOverlay.err == "" {
			t.Fatalf("expected %q to be blocked on a show", key)
		}
	}
	cmd := m.handleSearchOverlayResultsKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("Enter did not request episodes")
	}
	m.handleSearchOverlayResultsKey(tea.KeyPressMsg{Code: 'a', Text: "a"})
	if m.searchOverlay.err != "" {
		t.Fatal("busy show should ignore queue actions")
	}
	m.handleSearchOverlayAlbumTracks(cmd().(searchOverlayAlbumTracksMsg))
	m.layout.panelWidth = 120
	if body := m.renderSearchOverlayResults(3); !strings.Contains(body, "Episode") {
		t.Fatal(body)
	}
	if m.playlist.Len() != 0 || m.searchOverlay.results[0].Title != "Episode" || m.searchOverlay.cursor != 0 {
		t.Fatal("expected episode list without playback or title changes")
	}
	m.handleSearchOverlayResultsKey(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if m.searchOverlay.cursor != 1 || len(m.searchOverlay.results) != 2 || m.searchOverlay.screen != searchOverlayResults {
		t.Fatal("show selection lost")
	}
}

type pagedShowProvider struct{ commandsTestProvider }

func (pagedShowProvider) ShowEpisodes(ctx context.Context, show playlist.Track, offset int) ([]playlist.Track, int, error) {
	if offset == 0 {
		return make([]playlist.Track, 50), 50, nil
	}
	if offset != 50 {
		return nil, 0, errors.New("wrong offset")
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if show.Title == "Empty" {
		return nil, 0, nil
	}
	return []playlist.Track{{Title: "Last"}}, 0, nil
}

func TestShowPagesLoadOnScroll(t *testing.T) {
	for _, name := range []string{"Show", "Empty", "Cancel"} {
		t.Run(name, func(t *testing.T) {
			show := playlist.Track{Title: name, ProviderMeta: map[string]string{playlist.MetaKind: playlist.MetaKindPodcastShow}}
			m := Model{playlist: playlist.New(), searchOverlay: searchOverlayState{prov: pagedShowProvider{}, visible: true, screen: searchOverlayResults, results: []playlist.Track{{}, show}, cursor: 1}}
			s := &m.searchOverlay
			key := func(code rune) tea.Cmd { return m.handleSearchOverlayResultsKey(tea.KeyPressMsg{Code: code}) }
			load := func(cmd tea.Cmd) {
				t.Helper()
				if cmd == nil {
					t.Fatal("missing page request")
				}
				m.handleSearchOverlayAlbumTracks(cmd().(searchOverlayAlbumTracksMsg))
			}
			load(key(tea.KeyEnter))
			if len(s.results) != 50 {
				t.Fatal("expected 50 episodes")
			}
			s.cursor = 38
			if key(tea.KeyDown) != nil {
				t.Fatal("page requested too early")
			}
			cmd := key(tea.KeyDown)
			if key(tea.KeyEnd) != nil || key(tea.KeyDown) != nil || s.cursor != 49 || m.searchOverlayBusy() {
				t.Fatal("duplicate request, wrapped cursor or blocked playback")
			}
			if name == "Cancel" {
				key(tea.KeyBackspace)
				msg := cmd().(searchOverlayAlbumTracksMsg)
				if !errors.Is(msg.err, context.Canceled) {
					t.Fatalf("page request was not canceled: %v", msg.err)
				}
				m.handleSearchOverlayAlbumTracks(msg)
			} else {
				load(cmd)
				want := 51
				if name == "Empty" {
					want = 50
				}
				if s.err != "" || s.cursor != 49 || len(s.results) != want || key(tea.KeyEnd) != nil {
					t.Fatalf("unexpected final page: %d rows, %s", len(s.results), s.err)
				}
				key(tea.KeyBackspace)
			}
			if s.parent != nil || len(s.results) != 2 || s.cursor != 1 {
				t.Fatal("original selection lost")
			}
		})
	}
}

func TestEmptyShowPage(t *testing.T) {
	show := playlist.Track{ProviderMeta: map[string]string{playlist.MetaKind: playlist.MetaKindPodcastShow}}
	m := Model{playlist: playlist.New(), searchOverlay: searchOverlayState{visible: true, screen: searchOverlayResults, results: []playlist.Track{show}}}
	m.handleSearchOverlayAlbumTracks(searchOverlayAlbumTracksMsg{album: show})
	if m.searchOverlay.err == "" || m.searchOverlay.parent != nil {
		t.Fatal("expected empty show error")
	}
}

func TestShowPageFailure(t *testing.T) {
	show := playlist.Track{ProviderMeta: map[string]string{playlist.MetaKind: playlist.MetaKindPodcastShow}}
	for _, tc := range []struct {
		name    string
		screen  searchOverlayScreenType
		loading bool
		confirm bool
	}{
		{"results", searchOverlayResults, false, false},
		{"replace prompt", searchOverlayResults, false, true},
		{"opening picker", searchOverlayResults, true, false},
		{"open picker", searchOverlayPlaylist, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newLayoutTestModel(80, 24)
			m.searchOverlay = searchOverlayState{
				confirmReplace: tc.confirm,
				prov:           showTestProvider{},
				visible:        true,
				screen:         tc.screen,
				loading:        tc.loading,
				results:        []playlist.Track{{Title: "Episode"}},
				parent:         &searchParent{results: []playlist.Track{show}, nextOffset: 50, cancelPage: func() {}},
			}
			m.recomputeLayout()
			m.handleSearchOverlayAlbumTracks(searchOverlayAlbumTracksMsg{album: show, err: errors.New("page failed")})
			s := &m.searchOverlay
			if tc.loading || tc.confirm || tc.screen == searchOverlayPlaylist {
				if strings.Contains(m.renderSearchOverlayBody(), "page failed") {
					t.Fatal("page error visible during save or replace")
				}
				esc := tea.KeyPressMsg{Code: tea.KeyEsc}
				if tc.confirm {
					m.handleSearchOverlayResultsKey(esc)
				} else {
					if tc.loading {
						m.handleSearchOverlayPlaylists(searchOverlayPlaylistsMsg{providerName: s.prov.Name()})
					}
					m.handleSearchOverlayPlaylistKey(esc)
				}
			}
			if !strings.Contains(m.renderSearchOverlayBody(), "page failed") || len(s.results) != 1 || s.parent.nextOffset != 0 {
				t.Fatalf("error %q, rows %d, next %d", s.visibleError(), len(s.results), s.parent.nextOffset)
			}
			if m.handleSearchOverlayResultsKey(tea.KeyPressMsg{Code: tea.KeyEnd}) != nil {
				t.Fatal("navigation retried failed page")
			}
		})
	}
}
