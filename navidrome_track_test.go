package main

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// fakeNavidrome serves the playlist p1 with the song s1. It reports each
// stream request on streams, as the song ID when the login is right and as
// "wrong login" when it is not. A stream request gets no audio.
func fakeNavidrome(t *testing.T, password *string) (srv *httptest.Server, streams chan string) {
	t.Helper()
	t.Setenv("NO_PROXY", "127.0.0.1")
	streams = make(chan string, 8)
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		sum := md5.Sum([]byte(*password + q.Get("s")))
		login := q.Get("u") == "alice" && q.Get("t") == hex.EncodeToString(sum[:])
		switch r.URL.Path {
		case "/rest/getPlaylist":
			fmt.Fprint(w, `{"subsonic-response":{"status":"ok","playlist":{"entry":[
				{"id":"s1","coverArt":"al-1","title":"First","artist":"Artist","album":"Album","duration":180}]}}}`)
		case "/rest/stream":
			if login {
				streams <- q.Get("id")
			} else {
				streams <- "wrong login"
			}
			http.Error(w, "no audio", http.StatusNotFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, streams
}

// navidromeSession starts the providers as a new run of cliamp does. The
// config directory of the test stays the same.
func navidromeSession(t *testing.T, serverURL, password string) (*providerSet, *player.Player) {
	t.Helper()
	set := buildProviders(config.Config{Navidrome: config.NavidromeConfig{URL: serverURL, User: "alice", Password: password}})
	t.Cleanup(set.Close)
	engine := &player.Player{}
	set.registerPlayerHooks(engine)
	return set, engine
}

// navidromeSong loads the song s1 from its server playlist.
func navidromeSong(t *testing.T, set *providerSet) playlist.Track {
	t.Helper()
	for _, e := range set.entries {
		if e.Key != "navidrome" {
			continue
		}
		tracks, err := e.Provider.Tracks("p1")
		if err != nil || len(tracks) != 1 {
			t.Fatalf("Tracks(p1) = %+v, %v; want 1 song", tracks, err)
		}
		return tracks[0]
	}
	t.Fatal("no Navidrome provider")
	return playlist.Track{}
}

// playedStream returns what the server reports for a play of path.
func playedStream(t *testing.T, engine *player.Player, path string, streams <-chan string) string {
	t.Helper()
	engine.SetPlaybackGeneration(1)
	err := engine.PlayAtForGeneration(path, time.Minute, 0, 1)
	select {
	case got := <-streams:
		return got
	default:
		t.Fatalf("play %q sent no stream request: %v", path, err)
		return ""
	}
}

// A song from the server is the same song in each session: the heart, the
// history and the saved playlists compare its path.
func TestNavidromeSongKeepsItsIdentity(t *testing.T) {
	isolateProviderEnv(t)
	password := "old-password"
	srv, _ := fakeNavidrome(t, &password)

	for session := range 2 {
		set, _ := navidromeSession(t, srv.URL, password)
		song := navidromeSong(t, set)
		if got, want := set.favorites.IsFavorited(song.Path), session == 1; got != want {
			t.Errorf("session %d: favorite = %v, want %v", session, got, want)
		}
		if on, err := set.favorites.Toggle(song); err != nil || on != (session == 0) {
			t.Errorf("session %d: Toggle = %v, %v; want %v", session, on, err, session == 0)
		}
		if err := set.history.Record(song, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := set.local.AddTrack("Mix", song); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"Recently Played", "Mix"} {
			if tracks, err := set.local.Tracks(name); err != nil || len(tracks) != 1 {
				t.Errorf("session %d: %s = %+v, %v; want 1 row", session, name, tracks, err)
			}
		}
	}
}

// Older versions saved the stream URL, with a new salt in each session and
// with the login of that time. Such a row is the same song, and it plays with
// the current address and login.
func TestNavidromeOldRowsUseCurrentLogin(t *testing.T) {
	isolateProviderEnv(t)
	password := "new-password"
	srv, streams := fakeNavidrome(t, &password)
	row := func(salt string) string {
		sum := md5.Sum([]byte("old-password" + salt))
		q := url.Values{"id": {"s1"}, "u": {"alice"}, "s": {salt}, "t": {hex.EncodeToString(sum[:])}, "v": {"1.0.0"}, "c": {"cliamp"}, "f": {"json"}}
		path := "http://127.0.0.1:1/rest/stream?" + q.Encode()
		q.Set("id", "al-1")
		return fmt.Sprintf("path = %q\ntitle = \"First\"\nalbum_art_url = %q\n", path, "http://127.0.0.1:1/rest/getCoverArt?"+q.Encode())
	}
	dir := filepath.Dir(favorites.New().Path())
	for name, data := range map[string]string{
		"favorites.toml": "[[entry]]\nfavorited_at = \"2026-09-02T10:00:00Z\"\n" + row("ab") +
			"[[entry]]\nfavorited_at = \"2026-09-01T10:00:00Z\"\n" + row("cd"),
		"history.toml": "[[entry]]\nplayed_at = \"2026-09-02T10:00:00Z\"\n" + row("ef") +
			"[[entry]]\nplayed_at = \"2026-09-01T10:00:00Z\"\n" + row("01"),
		"playlists/Mix.toml": "[[track]]\n" + row("23"),
	} {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	set, engine := navidromeSession(t, srv.URL, password)
	song := navidromeSong(t, set)
	if !set.favorites.IsFavorited(song.Path) {
		t.Error("the song of the server playlist is not a favorite")
	}
	for _, name := range []string{"Favorites", "Recently Played", "Mix"} {
		tracks, err := set.local.Tracks(name)
		if err != nil || len(tracks) != 1 {
			t.Fatalf("%s = %+v, %v; want 1 song", name, tracks, err)
		}
		track := tracks[0]
		if track.Path != song.Path || !track.Stream || track.Meta(provider.MetaNavidromeID) != "s1" {
			t.Errorf("%s = %+v, want the song of the server playlist", name, track)
		}
		if strings.Contains(track.Path+track.AlbumArtURL, "t=") {
			t.Errorf("%s holds a login: path %q, cover %q", name, track.Path, track.AlbumArtURL)
		}
		if got := playedStream(t, engine, track.Path, streams); got != "s1" {
			t.Errorf("%s: the server got %q, want song s1 with the new login", name, got)
		}
	}
}

// No file of the config directory holds the login of a Navidrome song.
func TestNavidromeLoginStaysOutOfFiles(t *testing.T) {
	isolateProviderEnv(t)
	password := "password"
	srv, _ := fakeNavidrome(t, &password)
	set, _ := navidromeSession(t, srv.URL, password)
	song := navidromeSong(t, set)
	if _, err := set.favorites.Toggle(song); err != nil {
		t.Fatal(err)
	}
	if err := set.history.Record(song, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := set.local.AddTrack("Mix", song); err != nil {
		t.Fatal(err)
	}
	files := 0
	err := filepath.WalkDir(filepath.Dir(set.favorites.Path()), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".toml" {
			return err
		}
		files++
		data, err := os.ReadFile(path)
		if strings.Contains(string(data), "u=alice") {
			t.Errorf("%s holds the login:\n%s", filepath.Base(path), data)
		}
		return err
	})
	if err != nil || files != 3 {
		t.Fatalf("read %d files, %v; want favorites, history and the playlist", files, err)
	}
}

// A saved track of a server that is not configured fails with a clear error.
func TestServerTrackWithoutItsServer(t *testing.T) {
	isolateProviderEnv(t)
	set := buildProviders(config.Config{})
	t.Cleanup(set.Close)
	engine := &player.Player{}
	set.registerPlayerHooks(engine)
	engine.SetPlaybackGeneration(1)
	for path, want := range map[string]string{
		"navidrome:track:s1":  "Navidrome is not configured",
		"plex:track:server:1": "Plex is not configured",
	} {
		if err := engine.PlayAtForGeneration(path, time.Minute, 0, 1); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("play %s = %v, want %q", path, err, want)
		}
	}
}
