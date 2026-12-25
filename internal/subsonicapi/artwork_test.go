package subsonicapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

const pngCover = "\x89PNG\r\n\x1a\nimage"

// coverServer serves the songs with-cover, no-cover, bad-cover and slow. It
// returns the endpoints and IDs of the requests that it got.
func coverServer(t *testing.T, headers map[string]string) (c *Client, requests func() []string, release chan struct{}) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	release = make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		mu.Lock()
		got = append(got, strings.TrimPrefix(r.URL.Path, "/rest/")+" "+id)
		mu.Unlock()
		for name, value := range headers {
			if r.Header.Get(name) != value {
				t.Errorf("%s: header %s = %q, want %q", r.URL.Path, name, r.Header.Get(name), value)
			}
		}
		if id == "slow" {
			<-release
		}
		if r.URL.Path == "/rest/getSong" {
			cover := map[string]string{"with-cover": "al-1", "bad-cover": "al-2", "slow": "al-1"}[id]
			fmt.Fprintf(w, `{"subsonic-response":{"status":"ok","song":{"id":%q,"coverArt":%q}}}`, id, cover)
			return
		}
		if id == "al-1" {
			w.Write([]byte(pngCover))
			return
		}
		// A Subsonic server reports an error with status 200.
		fmt.Fprint(w, `{"subsonic-response":{"status":"failed","error":{"code":70,"message":"Artwork not found"}}}`)
	}))
	t.Cleanup(srv.Close)
	c = NewNavidromeClient(Config{
		BaseURL: srv.URL, User: "alice", Password: "secret",
		Headers: httpclient.NewHostHeaders(srv.URL, headers, func(name, reason string) { t.Errorf("header %s: %s", name, reason) }),
	})
	return c, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}, release
}

func coverSong(id string) playlist.Track {
	return playlist.Track{
		Path:         playlist.ServerTrackURI("navidrome", id),
		ProviderMeta: map[string]string{provider.MetaNavidromeID: id},
	}
}

// waitFor polls cond, because ArtworkFor loads the cover in the background.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !cond(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no %s after 5 seconds", what)
		}
	}
}

// The media controls and the plugins get a local copy of the cover, because
// the cover URL of the server holds the login.
func TestArtworkForReturnsALocalCopy(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	c, requests, _ := coverServer(t, map[string]string{"X-Access": "token"})
	song := coverSong("with-cover")
	if art, ok := c.ArtworkFor(song); ok || art != "" {
		t.Fatalf("first call = %q, %v, want no cover while it loads", art, ok)
	}
	var art string
	waitFor(t, "cover", func() bool {
		var ok bool
		art, ok = c.ArtworkFor(song)
		return ok
	})
	u, err := url.Parse(art)
	if err != nil || u.Scheme != "file" || filepath.Ext(u.Path) != ".png" || u.RawQuery != "" {
		t.Fatalf("cover = %q, want the file URL of a PNG file", art)
	}
	path := u.Path
	if runtime.GOOS == "windows" {
		path = windowsArtworkPath(path)
	}
	if data, err := os.ReadFile(filepath.FromSlash(path)); err != nil || string(data) != pngCover {
		t.Fatalf("cached cover = %q, %v, want the image of the server", data, err)
	}
	for range 3 {
		c.ArtworkFor(song)
	}
	if got := requests(); len(got) != 2 || got[0] != "getSong with-cover" || got[1] != "getCoverArt al-1" {
		t.Fatalf("requests = %q, want 1 lookup and 1 download", got)
	}
}

func windowsArtworkPath(name string) string {
	if len(name) >= 4 && name[0] == '/' && name[2] == ':' && name[3] == '/' &&
		(name[1] >= 'A' && name[1] <= 'Z' || name[1] >= 'a' && name[1] <= 'z') {
		return name[1:]
	}
	return name
}

func TestWindowsArtworkFileURLPaths(t *testing.T) {
	for _, tt := range []struct{ name, want string }{
		{"/C:/cache/cover.jpg", "C:/cache/cover.jpg"},
		{"/c:/cache/cover.jpg", "c:/cache/cover.jpg"},
		{"//server/share/cover.jpg", "//server/share/cover.jpg"},
		{"/cache/cover.jpg", "/cache/cover.jpg"},
		{"C:/cache/cover.jpg", "C:/cache/cover.jpg"},
		{"/1:/cache/cover.jpg", "/1:/cache/cover.jpg"},
		{"/C:relative.jpg", "/C:relative.jpg"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := windowsArtworkPath(tt.name); got != tt.want {
				t.Fatalf("path = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestArtworkForWithoutACover(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, tt := range []struct {
		name     string
		track    playlist.Track
		requests int
	}{
		{name: "song without a cover", track: coverSong("no-cover"), requests: 1},
		{name: "error of the server", track: coverSong("bad-cover"), requests: 2},
		{name: "track of another provider", track: playlist.Track{Path: "/music/a.flac"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, requests, _ := coverServer(t, nil)
			c.ArtworkFor(tt.track)
			waitFor(t, "lookup", func() bool { return len(requests()) == tt.requests })
			time.Sleep(20 * time.Millisecond)
			if art, ok := c.ArtworkFor(tt.track); ok || art != "" {
				t.Fatalf("cover = %q, %v, want none", art, ok)
			}
			if got := requests(); len(got) != tt.requests {
				t.Fatalf("requests = %q, want %d", got, tt.requests)
			}
		})
	}
}

// A cover that arrives after the next song started does not replace the cover
// of that song.
func TestArtworkForDropsTheCoverOfTheLastSong(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	c, requests, release := coverServer(t, nil)
	c.ArtworkFor(coverSong("slow"))
	waitFor(t, "lookup", func() bool { return len(requests()) == 1 })
	c.ArtworkFor(coverSong("no-cover"))
	close(release)
	waitFor(t, "download of the slow cover", func() bool { return len(requests()) == 3 })
	time.Sleep(20 * time.Millisecond)
	if art, ok := c.ArtworkFor(coverSong("no-cover")); ok {
		t.Fatalf("cover = %q, want none for the song without a cover", art)
	}
}
