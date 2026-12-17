package model

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/plex"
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
	if rows := providerListsWithBrowse(p, []playlist.PlaylistInfo{album}); len(rows) != 2 || rows[0].Name != "Browse collections" || rows[1].ID != album.ID {
		t.Fatalf("Plex rows without playlists = %+v", rows)
	}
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

func TestPlexCollectionLoadError(t *testing.T) {
	m := keybindingTestModel()
	m.openNavBrowserWith(&plex.Provider{})
	next, _ := m.Update(navArtistsLoadedMsg{gen: m.requests.nav, err: errors.New("offline")})
	if got := next.(Model).status.text; got != "Collection load failed: offline" {
		t.Fatalf("status = %q", got)
	}
}
