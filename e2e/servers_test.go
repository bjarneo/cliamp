//go:build linux

package e2e

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// serveSong starts a Navidrome, Jellyfin or Emby server with the song s1. Its
// secret is the password of the user or the access token.
func serveSong(t *testing.T, secret *string, song tone) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		sum := md5.Sum([]byte(*secret + q.Get("s")))
		switch path := r.URL.Path; {
		case path == "/rest/getPlaylist":
			fmt.Fprint(w, `{"subsonic-response":{"status":"ok","playlist":{"entry":[{"id":"s1","coverArt":"al-1","title":"First","artist":"Artist","duration":12}]}}}`)
		case path == "/Items":
			fmt.Fprint(w, `{"Items":[{"Id":"s1","Name":"First","Artists":["Artist"],"RunTimeTicks":120000000}]}`)
		case path == "/rest/stream" && q.Get("t") == hex.EncodeToString(sum[:]), path == "/Items/s1/Download" && q.Get("api_key") == *secret:
			w.Header().Set("Content-Type", "audio/wav")
			http.ServeFile(w, r, song.path)
		case path == "/rest/stream", path == "/Items/s1/Download":
			http.Error(w, "wrong login", http.StatusUnauthorized)
		case strings.HasPrefix(path, "/rest/"):
			fmt.Fprint(w, `{"subsonic-response":{"status":"ok"}}`)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestMediaServerLogin plays a song of a media server. The login must not
// reach the files, the JSON output or the session bus. A favorite and a row of
// an early version must play after the login changed.
func TestMediaServerLogin(t *testing.T) {
	for _, server := range []struct{ key, config, list, early string }{
		{"navidrome", "user = \"alice\"\npassword", "playlist", "/rest/stream?c=cliamp&f=json&id=s1&s=ab&t=early-token&u=alice&v=1.0.0"},
		{"jellyfin", "user_id = \"user-1\"\ntoken", "album", "/Items/s1/Download?ApiKey=early-token&api_key=early-token"},
		{"emby", "user_id = \"user-1\"\ntoken", "album", "/Items/s1/Download?api_key=early-token"},
	} {
		t.Run(server.key, func(t *testing.T) {
			addr := startBus(t)
			e := newEnv(t, "DBUS_SESSION_BUS_ADDRESS="+addr)
			song, secret := fx.library[2], "secret-1"
			srv := serveSong(t, &secret, song)
			var shown strings.Builder // what a user or another program can read
			play := func(params map[string]any) {
				t.Helper()
				mark := e.sink.mark()
				e.do("queue.load", params)
				e.sink.waitTone(t, mark, song.freq, 15*time.Second)
				_, obj := connectMPRIS(t, addr)
				v, err := obj.GetProperty(mprisPlayer + ".Metadata")
				if err != nil {
					t.Fatal(err)
				}
				meta, _ := v.Value().(map[string]dbus.Variant)
				if got, want := meta["xesam:url"].Value(), server.key+":track:s1"; got != want {
					t.Errorf("xesam:url = %v, want %q", got, want)
				}
				fmt.Fprintln(&shown, meta, e.ok("status", "--json"), e.ok("history", "--json"))
			}
			config := "[" + server.key + "]\nurl = \"" + srv.URL + "\"\n" + server.config + " = "

			e.writeConfig(config + "\"secret-1\"\n")
			if err := os.Mkdir(filepath.Join(e.config, "playlists"), 0o700); err != nil {
				t.Fatal(err)
			}
			early := filepath.Join(e.config, "playlists", "Early.toml")
			if err := os.WriteFile(early, []byte("[[track]]\npath = \""+srv.URL+server.early+"\"\ntitle = \"First\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			p := e.startDaemon()
			play(map[string]any{"provider": server.key, server.list: "p1"})
			e.do("track.favorite", map[string]any{"enabled": true})
			if code := p.stop(syscall.SIGTERM); code != 0 {
				t.Fatalf("exit = %d", code)
			}

			secret = "secret-2"
			e.writeConfig(config + "\"secret-2\"\n")
			p = e.startDaemon()
			play(map[string]any{"provider": "local", "playlist": "Favorites"})
			play(map[string]any{"provider": "local", "playlist": "Early"})
			e.pauseAt(5) // resume.json needs a position
			if code := p.stop(syscall.SIGTERM); code != 0 {
				t.Fatalf("exit = %d", code)
			}

			shown.WriteString(e.ok("playlist", "export", "Early", "--format", "m3u"))
			for _, name := range []string{"cliamp.log", "favorites.toml", "history.toml", "resume.json"} {
				shown.WriteString(e.readFile(name))
			}
			for _, login := range []string{"secret-", "early-token", "alice", "s=", "api_key="} {
				if strings.Contains(shown.String(), login) {
					t.Errorf("%q leaves cliamp:\n%s", login, shown.String())
				}
			}
		})
	}
}
