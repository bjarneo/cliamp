package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/pluginmgr"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/resolve"
	"os"
)

// Exercise installation, the flag parser, the provider bridge and player hook
// with the actual guest, including a real HTTP round trip through the host.
func TestSubsonicGuest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("u") != "test" || len(q.Get("t")) != 32 || q.Get("s") == "" || q.Has("password") {
			t.Error("missing Subsonic token authentication")
		}
		var body string
		switch r.URL.Path {
		case "/rest/getPlaylists.view":
			body = `"playlists":{"playlist":[{"id":"demo","name":"Demo","songCount":1}]}`
		case "/rest/getPlaylist.view":
			body = `"playlist":{"entry":[{"id":"one/two","title":"Track","duration":111}]}`
		case "/rest/search3.view":
			body = `"searchResult3":{"song":[{"id":"three","title":"Search"}]}`
		default:
			t.Errorf("unexpected route: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"subsonic-response":{"status":"ok",%s}}`, body)
	}))
	defer server.Close()
	home := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", home)
	t.Setenv("HOME", home)
	path := filepath.Join(home, "subsonic.wasm")
	if err := os.WriteFile(path, wasmtest.Example(t, "navidrome"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := pluginmgr.Install(path, true); err != nil {
		t.Fatal(err)
	}
	if id, err := parseProviderKey("SUBSONIC"); err != nil || id != "subsonic" {
		t.Fatalf("flag %q: %v", id, err)
	}
	m, err := plugin.New(map[string]map[string]string{"": {"allowed_private_addresses": server.Listener.Addr().String()}, "subsonic": {"url": server.URL, "username": "test", "password": "demo"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	var set providerSet
	set.addPlugins(m)
	if len(set.entries) != 1 {
		t.Fatal("missing provider")
	}
	s := set.entries[0].Provider
	if _, ok := provider.As[provider.TrackPager](s); ok {
		t.Fatal("guest incorrectly advertises pagination")
	}
	if _, ok := provider.As[provider.PlaybackReporter](s); !ok {
		t.Fatal("missing reports")
	}
	lists, err := s.Playlists()
	if err != nil || len(lists) != 2 || lists[1].TrackCount != 1 {
		t.Fatalf("playlists: %+v %v", lists, err)
	}
	tracks, err := s.Tracks(lists[1].ID)
	if err != nil || len(tracks) != 1 || tracks[0].Path != "plugin://subsonic/one%2Ftwo" || tracks[0].DurationSecs != 111 {
		t.Fatalf("tracks: %+v %v", tracks, err)
	}
	search, ok := provider.As[provider.Searcher](s)
	if !ok {
		t.Fatal("missing search")
	}
	result, err := search.SearchTracks(t.Context(), "Search", 5)
	if err != nil || len(result) != 1 || result[0].Title != "Search" {
		t.Fatalf("search: %+v %v", result, err)
	}
	uri := tracks[0].Path
	resolved, err := resolve.Args([]string{uri})
	if err != nil || len(resolved.Tracks) != 1 || resolved.Tracks[0].Path != uri {
		t.Fatalf("args: %+v %v", resolved, err)
	}
	var engine player.Player
	set.registerPlayerHooks(&engine)
	if !engine.HasSourceResolver(uri) {
		t.Fatal("no player hook")
	}
	source := s.(*plugin.Source)
	first, err := source.Resolve(t.Context(), uri)
	if err != nil {
		t.Fatal(err)
	}
	second, err := source.Resolve(t.Context(), uri)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(first.URL)
	if err != nil || !first.Buffered || u.Query().Get("id") != "one/two" || !strings.HasSuffix(u.Path, "stream.view") || first.URL == second.URL {
		t.Fatal("guest did not issue fresh stream URLs")
	}
	if fav, ok := provider.As[provider.TrackFavoriter](s); !ok || !fav.CanFavoriteTrack(tracks[0]) || fav.CanFavoriteTrack(playlist.Track{Path: "other"}) {
		t.Fatal("wrong track ownership")
	}
}
