package model

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/plex"
	"github.com/bjarneo/cliamp/external/podcast"
	"github.com/bjarneo/cliamp/playlist"
)

func TestPlexBrowseCollections(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/library/sections":
			w.Write([]byte(`{"MediaContainer":{"Directory":[{"key":"3","type":"artist","title":"Music"}]}}`))
		case "/library/sections/3/collections":
			w.Write([]byte(`{"MediaContainer":{"totalSize":1,"Metadata":[
				{"ratingKey":"7","title":"Jazz","subtype":"album"}
			]}}`))
		case "/library/collections/7/children":
			w.Write([]byte(`{"MediaContainer":{"totalSize":2,"Metadata":[
				{"ratingKey":"101","title":"Kind of Blue","parentTitle":"Miles Davis","type":"album"},
				{"ratingKey":"100","title":"Bitches Brew","type":"album"}
			]}}`))
		case "/identity":
			w.Write([]byte(`{"MediaContainer":{"machineIdentifier":"srv-1"}}`))
		case "/library/metadata/101/children":
			w.Write([]byte(`{"MediaContainer":{"Metadata":[
				{"ratingKey":"200","title":"So What","Media":[{"Part":[{"key":"/library/parts/1/song.flac"}]}]}
			]}}`))
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := plex.NewFromConfig(config.PlexConfig{URL: srv.URL, Token: "token"})
	m := Model{provider: p, playlist: playlist.New(), player: &playbackFakeEngine{}, focus: focusProvider}
	album := playlist.PlaylistInfo{ID: "101", Name: "Kind of Blue", Section: "Albums"}
	list := playlist.PlaylistInfo{ID: "pl:7", Name: "Jazz", Section: "Playlists"}
	m.provPane.lists = providerListsWithBrowse(p, []playlist.PlaylistInfo{list, album})
	if rows := m.provPane.lists; len(rows) != 3 || rows[0].ID != list.ID ||
		rows[1].Name != "Browse collections" || rows[1].Section != "Albums" || rows[2].ID != album.ID {
		t.Fatalf("Plex rows = %+v", rows)
	}
	m.provPane.cursor = 1
	m.playlist.Add(playlist.Track{Title: "Old queue"})

	enter := func() {
		t.Helper()
		cmd := m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
		if cmd == nil {
			t.Fatal("Enter returned no load command")
		}
		next, _ := m.Update(cmd())
		m = next.(Model)
	}
	enter()
	if collections := m.navBrowser.artists; len(collections) != 1 || collections[0].Name != "Jazz" {
		t.Fatalf("collections = %+v", collections)
	}
	enter()
	if albums := m.navBrowser.albums; len(albums) != 2 || albums[0].Name != "Kind of Blue" ||
		albums[0].Artist != "Miles Davis" || albums[1].Name != "Bitches Brew" {
		t.Fatalf("albums in Plex order = %+v", albums)
	}
	enter()
	if track, ok := m.playlist.Track(0); !ok || track.Title != "So What" || m.playlist.Len() != 1 {
		t.Fatalf("queue after selecting Kind of Blue: %d tracks, first title %q", m.playlist.Len(), track.Title)
	}
	if m.navBrowser.visible || m.focus != focusPlaylist {
		t.Fatal("selecting an album did not return to the playlist")
	}
}

// The row that opens the collection browser is the first row of the Albums
// section, whatever comes before the albums.
func TestPlexCollectionsRowPlacement(t *testing.T) {
	var (
		list    = playlist.PlaylistInfo{ID: "pl:7", Name: "Jazz", Section: "Playlists"}
		station = playlist.PlaylistInfo{ID: "st:1", Name: "Library Radio", Section: "Radio"}
		albumA  = playlist.PlaylistInfo{ID: "100", Name: "Bitches Brew", Section: "Albums"}
		albumB  = playlist.PlaylistInfo{ID: "101", Name: "Kind of Blue", Section: "Albums"}
	)
	const row = "browse:collections"
	tests := []struct {
		name  string
		lists []playlist.PlaylistInfo
		want  []string
	}{
		{name: "albums only", lists: []playlist.PlaylistInfo{albumA, albumB}, want: []string{row, "100", "101"}},
		{name: "playlists and albums", lists: []playlist.PlaylistInfo{list, albumA}, want: []string{"pl:7", row, "100"}},
		{name: "another section before the albums", lists: []playlist.PlaylistInfo{list, station, albumA}, want: []string{"pl:7", "st:1", row, "100"}},
		{name: "no albums", lists: []playlist.PlaylistInfo{list}, want: []string{"pl:7"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows := providerListsWithBrowse(&plex.Provider{}, tt.lists)
			got := make([]string, 0, len(rows))
			for _, r := range rows {
				got = append(got, r.ID)
				if r.ID == row && (r.Name != "Browse collections" || r.Section != "Albums") {
					t.Errorf("collections row = %+v", r)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Plex rows = %v, want %v", got, tt.want)
			}
		})
	}
}

// A failed load names the level with the label of the provider.
func TestBrowseLoadErrorNamesLevel(t *testing.T) {
	offline := errors.New("offline")
	tests := []struct {
		name string
		prov playlist.Provider
		msg  func(gen uint64) tea.Msg
		want string
	}{
		{
			name: "Plex collections",
			prov: &plex.Provider{},
			msg:  func(gen uint64) tea.Msg { return navArtistsLoadedMsg{gen: gen, err: offline} },
			want: "Collection load failed: offline",
		},
		{
			name: "Plex albums",
			prov: &plex.Provider{},
			msg:  func(gen uint64) tea.Msg { return navAlbumsLoadedMsg{gen: gen, err: offline} },
			want: "Album load failed: offline",
		},
		{
			name: "default artists",
			prov: commandsTestProvider{name: "Navidrome"},
			msg:  func(gen uint64) tea.Msg { return navArtistsLoadedMsg{gen: gen, err: offline} },
			want: "Artist load failed: offline",
		},
		{
			name: "default albums",
			prov: commandsTestProvider{name: "Navidrome"},
			msg:  func(gen uint64) tea.Msg { return navAlbumsLoadedMsg{gen: gen, err: offline} },
			want: "Album load failed: offline",
		},
		{
			name: "podcast shows",
			prov: &podcast.Provider{},
			msg:  func(gen uint64) tea.Msg { return navAlbumsLoadedMsg{gen: gen, err: offline} },
			want: "Show load failed: offline",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := keybindingTestModel()
			m.openNavBrowserWith(tt.prov)
			next, _ := m.Update(tt.msg(m.requests.nav))
			if got := next.(Model).status.text; got != tt.want {
				t.Errorf("status = %q, want %q", got, tt.want)
			}
		})
	}
}
