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
	"github.com/bjarneo/cliamp/resolve"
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

// newSession starts the providers as a new run of cliamp does. The config
// directory of the test stays the same.
func newSession(t *testing.T, cfg config.Config) (*providerSet, *player.Player) {
	t.Helper()
	set := buildProviders(cfg)
	t.Cleanup(set.Close)
	engine := &player.Player{}
	set.registerPlayerHooks(engine)
	return set, engine
}

func navidromeConfig(serverURL, password string) config.Config {
	return config.Config{Navidrome: config.NavidromeConfig{URL: serverURL, User: "alice", Password: password}}
}

// savedNavidromeURL returns the path that an older version saved for s1.
func savedNavidromeURL(serverURL, password, salt string) string {
	sum := md5.Sum([]byte(password + salt))
	q := url.Values{"id": {"s1"}, "u": {"alice"}, "s": {salt}, "t": {hex.EncodeToString(sum[:])}, "v": {"1.0.0"}, "c": {"cliamp"}, "f": {"json"}}
	return serverURL + "/rest/stream?" + q.Encode()
}

// writeConfigFiles writes files into the config directory of the test.
func writeConfigFiles(t *testing.T, files map[string]string) {
	t.Helper()
	dir := filepath.Dir(favorites.New().Path())
	for name, data := range files {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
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
		set, _ := newSession(t, navidromeConfig(srv.URL, password))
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
// with the address and the login of that time. Such a row is the same song
// after a new password or a new address, and it plays with the current ones.
func TestNavidromeOldRowsUseCurrentLogin(t *testing.T) {
	isolateProviderEnv(t)
	password := "new-password"
	srv, streams := fakeNavidrome(t, &password)
	row := func(path string) string {
		return fmt.Sprintf("path = %q\ntitle = \"First\"\nalbum_art_url = %q\n", path, strings.Replace(path, "/rest/stream", "/rest/getCoverArt", 1))
	}
	oldPassword := func(salt string) string { return row(savedNavidromeURL(srv.URL, "old-password", salt)) }
	oldAddress := func(salt string) string { return row(savedNavidromeURL("http://127.0.0.1:1", password, salt)) }
	writeConfigFiles(t, map[string]string{
		"favorites.toml": "[[entry]]\nfavorited_at = \"2026-09-02T10:00:00Z\"\n" + oldPassword("ab") +
			"[[entry]]\nfavorited_at = \"2026-09-01T10:00:00Z\"\n" + oldAddress("cd"),
		"history.toml": "[[entry]]\nplayed_at = \"2026-09-02T10:00:00Z\"\n" + oldAddress("ef") +
			"[[entry]]\nplayed_at = \"2026-09-01T10:00:00Z\"\n" + oldPassword("01"),
		"playlists/Mix.toml": "[[track]]\n" + oldPassword("23"),
	})

	set, engine := newSession(t, navidromeConfig(srv.URL, password))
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

// An old row of a server that is not the configured one keeps its URL, the
// only copy of its address and login. It plays from its server as before.
func TestNavidromeRowOfAnotherServerStays(t *testing.T) {
	for name, cfg := range map[string]config.Config{
		"another server": navidromeConfig("http://127.0.0.1:1", "new-password"),
		"no server":      {},
	} {
		t.Run(name, func(t *testing.T) {
			isolateProviderEnv(t)
			password := "old-password"
			srv, streams := fakeNavidrome(t, &password)
			saved := savedNavidromeURL(srv.URL, password, "ab")
			writeConfigFiles(t, map[string]string{
				"favorites.toml": fmt.Sprintf("[[entry]]\nfavorited_at = \"2026-09-02T10:00:00Z\"\npath = %q\n", saved),
			})
			set, engine := newSession(t, cfg)
			tracks, err := set.local.Tracks("Favorites")
			if err != nil || len(tracks) != 1 || tracks[0].Path != saved {
				t.Fatalf("Favorites = %+v, %v; want the saved URL", tracks, err)
			}
			if got := playedStream(t, engine, tracks[0].Path, streams); got != "s1" {
				t.Errorf("the server got %q, want song s1 with the saved login", got)
			}
		})
	}
}

// A stream URL on the command line or in queue.add is the song of the server
// too, so the heart finds it and no file gets its login.
func TestNavidromeURLArgumentIsTheServerSong(t *testing.T) {
	isolateProviderEnv(t)
	password := "password"
	srv, _ := fakeNavidrome(t, &password)
	set, _ := newSession(t, navidromeConfig(srv.URL, password))
	song := navidromeSong(t, set)
	tracks, err := resolve.URL(savedNavidromeURL(srv.URL, password, "ab"))
	if err != nil || len(tracks) != 1 || tracks[0].Path != song.Path {
		t.Fatalf("resolve.URL = %+v, %v; want %s", tracks, err, song.Path)
	}
	for _, want := range []bool{true, false} {
		if on, err := set.favorites.Toggle(tracks[0]); err != nil || on != want || set.favorites.IsFavorited(tracks[0].Path) != want {
			t.Errorf("Toggle = %v, %v; want %v", on, err, want)
		}
	}
}

// The commands that read the files find the server in config.toml, so an old
// row prints and exports with no login.
func TestCommandsHideNavidromeLogin(t *testing.T) {
	isolateProviderEnv(t)
	path := savedNavidromeURL("https://music.example.com", "old-password", "ab")
	writeConfigFiles(t, map[string]string{
		"config.toml":        "[navidrome]\nurl = \"https://music.example.com\"\nuser = \"alice\"\npassword = \"new-password\"\n",
		"history.toml":       fmt.Sprintf("[[entry]]\nplayed_at = \"2026-09-02T10:00:00Z\"\npath = %q\ntitle = \"First\"\n", path),
		"playlists/Mix.toml": fmt.Sprintf("[[track]]\npath = %q\ntitle = \"First\"\n", path),
	})
	for _, args := range [][]string{
		{"history", "--json"},
		{"playlist", "show", "Mix", "--json"},
		{"playlist", "export", "Mix"},
		{"playlist", "export", "Mix", "--format", "pls"},
	} {
		playlist.SetStreamOwner(nil) // each command is a new process
		out, _, err := runCLI(t, args...)
		if err != nil || !strings.Contains(out, "navidrome:track:s1") || strings.Contains(out, "u=alice") {
			t.Errorf("cliamp %s = %v, want navidrome:track:s1 with no login\n%s", strings.Join(args, " "), err, out)
		}
	}
}

// No file of the config directory holds the login of a Navidrome song.
func TestNavidromeLoginStaysOutOfFiles(t *testing.T) {
	isolateProviderEnv(t)
	password := "password"
	srv, _ := fakeNavidrome(t, &password)
	set, _ := newSession(t, navidromeConfig(srv.URL, password))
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
	_, engine := newSession(t, config.Config{})
	engine.SetPlaybackGeneration(1)
	for path, want := range map[string]string{
		"navidrome:track:s1":  "Navidrome is not configured",
		"plex:track:server:1": "Plex is not configured",
		"jellyfin:track:s1":   "Jellyfin is not configured",
		"emby:track:s1":       "Emby is not configured",
		"spotify:track:s1":    "Spotify is not configured",
		"spotify:episode:s1":  "Spotify is not configured",
	} {
		if err := engine.PlayAtForGeneration(path, time.Minute, 0, 1); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("play %s = %v, want %q", path, err, want)
		}
	}
}
