package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/resume"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// mediaServers holds the servers that share one client and one URL form.
var mediaServers = []struct{ key, metaKey string }{
	{key: "jellyfin", metaKey: provider.MetaJellyfinID},
	{key: "emby", metaKey: provider.MetaEmbyID},
}

// fakeMediaServer serves the album a1 with the song s1. It reports the token
// of each stream request on streams. A stream request gets no audio.
func fakeMediaServer(t *testing.T) (srv *httptest.Server, streams chan string) {
	t.Helper()
	t.Setenv("NO_PROXY", "127.0.0.1")
	streams = make(chan string, 8)
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Items":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"Items":[{"Id":"s1","Name":"First","Album":"Album","Artists":["Artist"],"RunTimeTicks":1800000000}]}`)
		case "/Items/s1/Download":
			streams <- r.URL.Query().Get("api_key")
			http.Error(w, "no audio", http.StatusNotFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, streams
}

// mediaServerSession starts the providers with the server key and loads the
// song s1.
func mediaServerSession(t *testing.T, key, serverURL, token string) (*providerSet, *player.Player, playlist.Track) {
	t.Helper()
	var cfg config.Config
	if key == "jellyfin" {
		cfg.Jellyfin = config.JellyfinConfig{URL: serverURL, Token: token, UserID: "user-1"}
	} else {
		cfg.Emby = config.EmbyConfig{URL: serverURL, Token: token, UserID: "user-1"}
	}
	set, engine := newSession(t, cfg)
	tracks, err := set.resumeServer(key).Tracks("a1")
	if err != nil || len(tracks) != 1 {
		t.Fatalf("Tracks(a1) = %+v, %v; want 1 song", tracks, err)
	}
	return set, engine, tracks[0]
}

// A song from the server is the same song after a new sign-in, and no store
// holds a token.
func TestMediaServerSongKeepsItsIdentity(t *testing.T) {
	for _, server := range mediaServers {
		t.Run(server.key, func(t *testing.T) {
			isolateProviderEnv(t)
			srv, _ := fakeMediaServer(t)
			for session, token := range []string{"token-1", "token-2"} {
				set, _, song := mediaServerSession(t, server.key, srv.URL, token)
				if got, want := set.favorites.IsFavorited(song.Path), session == 1; got != want {
					t.Errorf("session %d: favorite = %v, want %v", session, got, want)
				}
				if session == 0 {
					if _, err := set.favorites.Toggle(song); err != nil {
						t.Fatal(err)
					}
				}
				if err := set.history.Record(song, time.Now()); err != nil {
					t.Fatal(err)
				}
				if err := set.local.AddTrack("Mix", song); err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{"Favorites", "Recently Played", "Mix"} {
					if tracks, err := set.local.Tracks(name); err != nil || len(tracks) != 1 {
						t.Errorf("session %d: %s = %+v, %v; want 1 row", session, name, tracks, err)
					}
				}
				for _, name := range []string{"favorites.toml", "history.toml", "playlists/Mix.toml"} {
					data, err := os.ReadFile(filepath.Join(filepath.Dir(set.favorites.Path()), filepath.FromSlash(name)))
					if err != nil || strings.Contains(string(data), "token-") {
						t.Errorf("%s holds a token, %v:\n%s", name, err, data)
					}
				}
			}
		})
	}
}

// Older versions saved the download URL with the token of that time. Such a
// row is the same song, and it plays with the current token. cliamp 2.3 and
// older saved no metadata.
func TestMediaServerOldRowsUseCurrentLogin(t *testing.T) {
	for _, server := range mediaServers {
		t.Run(server.key, func(t *testing.T) {
			isolateProviderEnv(t)
			srv, streams := fakeMediaServer(t)
			plain := fmt.Sprintf("path = \"%s/Items/s1/Download?api_key=old-1\"\ntitle = \"First\"\n", srv.URL)
			withMeta := fmt.Sprintf("path = \"%s/Items/s1/Download?ApiKey=old-2&api_key=old-2\"\ntitle = \"First\"\nprovider_meta.%s = \"s1\"\n", srv.URL, server.metaKey)
			writeConfigFiles(t, map[string]string{
				"favorites.toml": "[[entry]]\nfavorited_at = \"2026-09-02T10:00:00Z\"\n" + withMeta +
					"[[entry]]\nfavorited_at = \"2026-09-01T10:00:00Z\"\n" + plain,
				"history.toml": "[[entry]]\nplayed_at = \"2026-09-02T10:00:00Z\"\n" + plain +
					"[[entry]]\nplayed_at = \"2026-09-01T10:00:00Z\"\n" + withMeta,
				"playlists/Mix.toml": "[[track]]\n" + plain,
			})

			set, engine, song := mediaServerSession(t, server.key, srv.URL, "new-token")
			if !set.favorites.IsFavorited(song.Path) {
				t.Error("the song of the album is not a favorite")
			}
			for _, name := range []string{"Favorites", "Recently Played", "Mix"} {
				tracks, err := set.local.Tracks(name)
				if err != nil || len(tracks) != 1 {
					t.Fatalf("%s = %+v, %v; want 1 song", name, tracks, err)
				}
				track := tracks[0]
				if track.Path != song.Path || !track.Stream || track.Meta(server.metaKey) != "s1" {
					t.Errorf("%s = %+v, want the song of the album", name, track)
				}
				if got := playedStream(t, engine, track.Path, streams); got != "new-token" {
					t.Errorf("%s: the server got the token %q, want new-token", name, got)
				}
			}
		})
	}
}

// The start list of an older version holds download URLs too. cliamp restores
// it with the same paths that the album has now.
func TestMediaServerOldResumeStateRestores(t *testing.T) {
	for _, server := range mediaServers {
		t.Run(server.key, func(t *testing.T) {
			isolateProviderEnv(t)
			srv, _ := fakeMediaServer(t)
			saved := srv.URL + "/Items/s1/Download?api_key=old-token"
			writeConfigFiles(t, map[string]string{
				"resume.json": fmt.Sprintf(`{"path":%q,"position_sec":95,"context":[{"Path":"/music/a.mp3"},{"Path":%q,"Title":"First"}],"context_index":1}`, saved, saved),
			})
			set, _, song := mediaServerSession(t, server.key, srv.URL, "new-token")
			tracks, index, path, ok := restoreServerContext(resume.Load(), set.resumeServer(server.key))
			if !ok || len(tracks) != 2 || index != 1 || path != song.Path || tracks[1].Path != song.Path || tracks[1].Title != "First" {
				t.Errorf("restore = %+v, %d, %q, %v; want the saved list at %s", tracks, index, path, ok, song.Path)
			}
		})
	}
}

// The commands that read the stores find the servers in config.toml, so an old
// row prints and exports with no token. The URL of another server stays.
func TestCommandsHideMediaServerToken(t *testing.T) {
	isolateProviderEnv(t)
	rows := func(header string) string {
		return header + "path = \"https://jf.example.com/Items/s1/Download?api_key=old-token\"\ntitle = \"First\"\n" +
			header + "path = \"https://emby.example.com/Items/s2/Download?api_key=old-token\"\ntitle = \"Second\"\n" +
			header + "path = \"https://other.example.com/Items/s3/Download?api_key=their-token\"\ntitle = \"Third\"\n"
	}
	writeConfigFiles(t, map[string]string{
		"config.toml": "[jellyfin]\nurl = \"https://jf.example.com\"\ntoken = \"new-token\"\n" +
			"[emby]\nurl = \"https://emby.example.com\"\ntoken = \"new-token\"\n",
		"history.toml":       rows("[[entry]]\nplayed_at = \"2026-09-02T10:00:00Z\"\n"),
		"playlists/Mix.toml": rows("[[track]]\n"),
	})
	for _, args := range [][]string{
		{"history", "--json"},
		{"playlist", "show", "Mix", "--json"},
		{"playlist", "export", "Mix"},
		{"playlist", "export", "Mix", "--format", "pls"},
	} {
		playlist.SetStreamOwner(nil) // each command is a new process
		out, _, err := runCLI(t, args...)
		if err != nil || strings.Contains(out, "old-token") {
			t.Errorf("cliamp %s = %v, want no token\n%s", strings.Join(args, " "), err, out)
		}
		for _, want := range []string{"jellyfin:track:s1", "emby:track:s2", "https://other.example.com/Items/s3/Download?api_key=their-token"} {
			if !strings.Contains(out, want) {
				t.Errorf("cliamp %s does not name %s\n%s", strings.Join(args, " "), want, out)
			}
		}
	}
}
