package subsonicapi

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/internal/netdiag"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// subsonicHandler serves fake Subsonic API responses for testing.
func subsonicHandler(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := strings.TrimSuffix(r.URL.Path, ".view")
		switch {
		case strings.HasSuffix(path, "/rest/getPlaylists"):
			w.Write([]byte(`{
				"subsonic-response": {
					"status": "ok",
					"playlists": {
						"playlist": [
							{"id":"pl-1","name":"Jazz Classics","songCount":12},
							{"id":"pl-2","name":"Late Night","songCount":8}
						]
					}
				}
			}`))
		case strings.HasSuffix(path, "/rest/getPlaylist"):
			w.Write([]byte(`{
				"subsonic-response": {
					"status": "ok",
					"playlist": {
						"entry": [
							{
								"id":"song-1","coverArt":"cover-1","title":"So What","artist":"Miles Davis",
								"album":"Kind of Blue","year":1959,"track":1,"genre":"Jazz","duration":565,"userRating":4
							},
							{
								"id":"song-2","title":"Blue in Green","artist":"Miles Davis",
								"album":"Kind of Blue","year":1959,"track":3,"genre":"Jazz","duration":327
							}
						]
					}
				}
			}`))
		case strings.HasSuffix(path, "/rest/getArtists"):
			w.Write([]byte(`{
				"subsonic-response": {
					"status": "ok",
					"artists": {
						"index": [
							{
								"artist": [
									{"id":"ar-1","name":"Miles Davis","albumCount":5},
									{"id":"ar-2","name":"Mingus","albumCount":3}
								]
							},
							{
								"artist": [
									{"id":"ar-3","name":"Thelonious Monk","albumCount":4}
								]
							}
						]
					}
				}
			}`))
		case strings.HasSuffix(path, "/rest/getArtist"):
			w.Write([]byte(`{
				"subsonic-response": {
					"status": "ok",
					"artist": {
						"album": [
							{"id":"al-1","name":"Kind of Blue","artist":"Miles Davis","artistId":"ar-1","year":1959,"songCount":5,"genre":"Jazz"},
							{"id":"al-2","name":"Bitches Brew","artist":"Miles Davis","artistId":"ar-1","year":1970,"songCount":4,"genre":"Jazz"}
						]
					}
				}
			}`))
		case strings.HasSuffix(path, "/rest/getAlbumList2"):
			w.Write([]byte(`{
				"subsonic-response": {
					"status": "ok",
					"albumList2": {
						"album": [
							{"id":"al-1","name":"Kind of Blue","artist":"Miles Davis","artistId":"ar-1","year":1959,"songCount":5,"genre":"Jazz"}
						]
					}
				}
			}`))
		case strings.HasSuffix(path, "/rest/getAlbum"):
			w.Write([]byte(`{
				"subsonic-response": {
					"status": "ok",
					"album": {
						"song": [
							{
								"id":"song-1","title":"So What","artist":"Miles Davis",
								"album":"Kind of Blue","year":1959,"track":1,"genre":"Jazz","duration":565
							}
						]
					}
				}
			}`))
		case strings.HasSuffix(path, "/rest/search3"):
			w.Write([]byte(`{
				"subsonic-response": {
					"status": "ok",
					"searchResult3": {
						"song": [
							{
								"id":"song-1","title":"So What","artist":"Miles Davis",
								"album":"Kind of Blue","year":1959,"track":1,"genre":"Jazz","duration":565
							},
							{
								"id":"song-7","title":"What'd I Say","artist":"Ray Charles",
								"album":"What'd I Say","year":1959,"track":1,"genre":"Soul","duration":380
							}
						]
					}
				}
			}`))
		case strings.HasSuffix(path, "/rest/scrobble"):
			w.Write([]byte(`{"subsonic-response":{"status":"ok"}}`))
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newNavidromeTestClient(t *testing.T) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(subsonicHandler(t))
	c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "testuser", Password: "testpass"})
	return c, srv
}

func TestName(t *testing.T) {
	c := NewNavidromeClient(Config{BaseURL: "http://localhost", User: "u", Password: "p"})
	if c.Name() != "Navidrome" {
		t.Errorf("Name() = %q, want %q", c.Name(), "Navidrome")
	}
}

func TestPlaylists(t *testing.T) {
	c, srv := newNavidromeTestClient(t)
	defer srv.Close()

	lists, err := c.Playlists()
	if err != nil {
		t.Fatalf("Playlists() error: %v", err)
	}
	if len(lists) != 2 {
		t.Fatalf("expected 2 playlists, got %d", len(lists))
	}
	if lists[0].ID != "pl-1" || lists[0].Name != "Jazz Classics" || lists[0].TrackCount != 12 {
		t.Errorf("lists[0] = %+v", lists[0])
	}
	if lists[1].ID != "pl-2" || lists[1].Name != "Late Night" || lists[1].TrackCount != 8 {
		t.Errorf("lists[1] = %+v", lists[1])
	}
}

func TestPlaylists_Cached(t *testing.T) {
	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/rest/getPlaylists") {
			callCount++
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{
			"subsonic-response": {
				"status": "ok",
				"playlists": {"playlist": [{"id":"1","name":"P","songCount":1}]}
			}
		}`))
	}))
	defer srv.Close()

	c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p"})
	if _, err := c.Playlists(); err != nil {
		t.Fatalf("first Playlists() error: %v", err)
	}
	if _, err := c.Playlists(); err != nil {
		t.Fatalf("second Playlists() error: %v", err)
	}
	if callCount != 1 {
		t.Errorf("expected getPlaylists called once, called %d times", callCount)
	}
}

func TestTracks(t *testing.T) {
	c, srv := newNavidromeTestClient(t)
	defer srv.Close()

	tracks, err := c.Tracks("pl-1")
	if err != nil {
		t.Fatalf("Tracks() error: %v", err)
	}
	if len(tracks) != 2 {
		t.Fatalf("expected 2 tracks, got %d", len(tracks))
	}

	tr := tracks[0]
	if tr.Title != "So What" {
		t.Errorf("Title = %q, want %q", tr.Title, "So What")
	}
	if tr.Artist != "Miles Davis" {
		t.Errorf("Artist = %q, want %q", tr.Artist, "Miles Davis")
	}
	if tr.Album != "Kind of Blue" {
		t.Errorf("Album = %q, want %q", tr.Album, "Kind of Blue")
	}
	if tr.Year != 1959 {
		t.Errorf("Year = %d, want 1959", tr.Year)
	}
	if tr.TrackNumber != 1 {
		t.Errorf("TrackNumber = %d, want 1", tr.TrackNumber)
	}
	if tr.Genre != "Jazz" {
		t.Errorf("Genre = %q, want %q", tr.Genre, "Jazz")
	}
	if tr.DurationSecs != 565 {
		t.Errorf("DurationSecs = %d, want 565", tr.DurationSecs)
	}
	if tr.UserRating != 4 {
		t.Errorf("UserRating = %d, want 4", tr.UserRating)
	}
	// Files, plugins and clients get the track, so it must not hold the login.
	if tr.Path != "navidrome:track:song-1" || tr.AlbumArtURL != "" {
		t.Errorf("Path = %q, AlbumArtURL = %q; want navidrome:track:song-1 and no cover", tr.Path, tr.AlbumArtURL)
	}
	if !tr.Stream {
		t.Error("Stream = false, want true")
	}
	if got := tr.Meta(provider.MetaNavidromeID); got != "song-1" {
		t.Errorf("Meta(NavidromeID) = %q, want %q", got, "song-1")
	}
}

// A URL of this server has its address or its login. The URL of another server
// or another client must keep its own login, so it has no ID here.
func TestStreamTrackID(t *testing.T) {
	const stream = "https://music.example.com/sub/rest/stream"
	// The token of the password testpass with the salt ab.
	login := fmt.Sprintf("&s=ab&t=%x&u=testuser", md5.Sum([]byte("testpassab")))
	oldLogin := fmt.Sprintf("&s=ab&t=%x&u=testuser", md5.Sum([]byte("old-passab")))
	c := NewNavidromeClient(Config{BaseURL: "https://music.example.com/sub/", User: "testuser", Password: "testpass"})
	for name, tt := range map[string]struct{ rawURL, want string }{
		"current login":          {stream + "?c=cliamp&format=raw&id=a%2Fb" + login, "a/b"},
		"old password":           {stream + "?c=cliamp&id=s1" + oldLogin, "s1"},
		"extra slash":            {"https://music.example.com/sub//rest/stream?c=cliamp&id=s1" + oldLogin, "s1"},
		"old address":            {"http://192.0.2.1:4533/rest/stream?c=cliamp&id=s1" + login, "s1"},
		"another server":         {"http://192.0.2.1:4533/rest/stream?c=cliamp&id=s1" + oldLogin, ""},
		"another user elsewhere": {"http://192.0.2.1:4533/rest/stream?c=cliamp&id=s1" + strings.Replace(login, "testuser", "other", 1), ""},
		"another client":         {stream + "?c=other&id=s1" + login, ""},
		"no ID":                  {stream + "?c=cliamp" + login, ""},
		"cover":                  {"https://music.example.com/sub/rest/getCoverArt?c=cliamp&id=s1" + login, ""},
		"Bandcamp":               {"https://bandcamp.com/api/subsonic/2/rest/stream.view?c=cliamp&id=s1" + login, ""},
		"track path":             {"navidrome:track:s1", ""},
		"invalid query":          {stream + "?c=cliamp&id=%zz", ""},
	} {
		if got, ok := c.StreamTrackID(tt.rawURL); got != tt.want || ok != (tt.want != "") {
			t.Errorf("%s: StreamTrackID(%q) = %q, %v; want %q", name, tt.rawURL, got, ok, tt.want)
		}
	}
}

func TestResolveSource(t *testing.T) {
	c := NewNavidromeClient(Config{BaseURL: "https://music.example.com", User: "testuser", Password: "testpass"})
	for _, id := range []string{"song-1", "a/b?c=d&e f:g%2F"} {
		stream, err := c.ResolveSource(playlist.ServerTrackURI("navidrome", id))
		if err != nil {
			t.Fatalf("ResolveSource(%q) error: %v", id, err)
		}
		u, err := url.Parse(stream)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		token := md5.Sum([]byte("testpass" + q.Get("s")))
		if u.Host != "music.example.com" || u.Path != "/rest/stream" || q.Get("id") != id ||
			q.Get("u") != "testuser" || q.Get("t") != hex.EncodeToString(token[:]) {
			t.Errorf("ResolveSource(%q) = %q, want the stream of this song with the login", id, stream)
		}
		if q.Has("format") {
			t.Errorf("ResolveSource(%q) = %q, want no format parameter without StreamFormat", id, stream)
		}
	}
	for _, path := range []string{"", "/music/a.mp3", "navidrome:track:", "plex:track:server:1", "https://music.example.com/rest/stream?id=1&t=secret"} {
		stream, err := c.ResolveSource(path)
		if err == nil || stream != "" {
			t.Errorf("ResolveSource(%q) = %q, %v; want an error", path, stream, err)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("ResolveSource error shows the login: %v", err)
		}
	}
}

func TestTracks_Cached(t *testing.T) {
	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/rest/getPlaylist") {
			callCount++
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{
			"subsonic-response": {
				"status": "ok",
				"playlist": {"entry": [{"id":"1","title":"T","artist":"A","album":"Al","duration":60}]}
			}
		}`))
	}))
	defer srv.Close()

	c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p"})
	if _, err := c.Tracks("pl-1"); err != nil {
		t.Fatalf("first Tracks() error: %v", err)
	}
	if _, err := c.Tracks("pl-1"); err != nil {
		t.Fatalf("second Tracks() error: %v", err)
	}
	if callCount != 1 {
		t.Errorf("expected getPlaylist called once, called %d times", callCount)
	}
}

func TestArtists(t *testing.T) {
	c, srv := newNavidromeTestClient(t)
	defer srv.Close()

	artists, err := c.Artists()
	if err != nil {
		t.Fatalf("Artists() error: %v", err)
	}
	if len(artists) != 3 {
		t.Fatalf("expected 3 artists (across 2 indexes), got %d", len(artists))
	}
	if artists[0].ID != "ar-1" || artists[0].Name != "Miles Davis" || artists[0].AlbumCount != 5 {
		t.Errorf("artists[0] = %+v", artists[0])
	}
	if artists[2].ID != "ar-3" || artists[2].Name != "Thelonious Monk" {
		t.Errorf("artists[2] = %+v", artists[2])
	}
}

func TestArtistAlbums(t *testing.T) {
	c, srv := newNavidromeTestClient(t)
	defer srv.Close()

	albums, err := c.ArtistAlbums("ar-1")
	if err != nil {
		t.Fatalf("ArtistAlbums() error: %v", err)
	}
	if len(albums) != 2 {
		t.Fatalf("expected 2 albums, got %d", len(albums))
	}
	if albums[0].ID != "al-1" || albums[0].Name != "Kind of Blue" || albums[0].Year != 1959 {
		t.Errorf("albums[0] = %+v", albums[0])
	}
	if albums[1].ID != "al-2" || albums[1].Name != "Bitches Brew" || albums[1].Year != 1970 {
		t.Errorf("albums[1] = %+v", albums[1])
	}
}

func TestAlbumList(t *testing.T) {
	c, srv := newNavidromeTestClient(t)
	defer srv.Close()

	albums, err := c.AlbumList(SortAlphabeticalByName, 0, 50)
	if err != nil {
		t.Fatalf("AlbumList() error: %v", err)
	}
	if len(albums) != 1 {
		t.Fatalf("expected 1 album, got %d", len(albums))
	}
	if albums[0].ID != "al-1" || albums[0].Name != "Kind of Blue" {
		t.Errorf("albums[0] = %+v", albums[0])
	}
}

func TestAlbumTracks(t *testing.T) {
	c, srv := newNavidromeTestClient(t)
	defer srv.Close()

	tracks, err := c.AlbumTracks("al-1")
	if err != nil {
		t.Fatalf("AlbumTracks() error: %v", err)
	}
	if len(tracks) != 1 {
		t.Fatalf("expected 1 track, got %d", len(tracks))
	}
	if tracks[0].Title != "So What" || tracks[0].DurationSecs != 565 {
		t.Errorf("tracks[0] = %+v", tracks[0])
	}
}

func TestSearchTracks(t *testing.T) {
	c, srv := newNavidromeTestClient(t)
	defer srv.Close()

	tracks, err := c.SearchTracks(t.Context(), "what", 20)
	if err != nil {
		t.Fatalf("SearchTracks() error: %v", err)
	}
	if len(tracks) != 2 {
		t.Fatalf("expected 2 tracks, got %d", len(tracks))
	}
	if tracks[0].Title != "So What" {
		t.Errorf("tracks[0].Title = %q, want %q", tracks[0].Title, "So What")
	}
	if !tracks[0].Stream {
		t.Error("tracks[0].Stream should be true")
	}
	if tracks[0].Meta(provider.MetaNavidromeID) != "song-1" {
		t.Errorf("tracks[0] meta navidrome id = %q, want song-1", tracks[0].Meta(provider.MetaNavidromeID))
	}
}

func TestSubsonicError(t *testing.T) {
	kinds := []error{ErrBadCredentials, playlist.ErrNotFound}
	for _, tt := range []struct {
		code    int
		message string
		want    error // nil when the error is of no kind
	}{
		{code: 40, message: "Wrong username or password", want: ErrBadCredentials},
		{code: 50, message: "User is not authorized"},
		{code: 70, message: "Playlist not in the library", want: playlist.ErrNotFound},
	} {
		t.Run(tt.message, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"subsonic-response":{"status":"failed","error":{"code":%d,"message":%q}}}`, tt.code, tt.message)
			}))
			defer srv.Close()

			c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p"})
			_, err := c.Playlists()
			if want := fmt.Sprintf("%s (code %d)", tt.message, tt.code); err == nil || !strings.HasSuffix(err.Error(), want) {
				t.Errorf("error = %v, want the suffix %q", err, want)
			}
			for _, kind := range kinds {
				if got := errors.Is(err, kind); got != (kind == tt.want) {
					t.Errorf("errors.Is(%v, %v) = %v", err, kind, got)
				}
			}
		})
	}
}

func TestHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p"})
	_, err := c.Playlists()
	if err == nil {
		t.Fatal("expected error for HTTP 500, got nil")
	}
}

func TestBuildURL_AuthParams(t *testing.T) {
	c := NewNavidromeClient(Config{BaseURL: "https://music.example.com", User: "alice", Password: "secret123"})
	u := c.buildURL("ping", nil)

	parsed, err := url.Parse(u)
	if err != nil {
		t.Fatalf("buildURL() returned invalid URL: %v", err)
	}
	q := parsed.Query()
	if q.Get("u") != "alice" {
		t.Errorf("user = %q, want alice", q.Get("u"))
	}
	if q.Get("t") == "" {
		t.Error("token (t) is empty")
	}
	if q.Get("s") == "" {
		t.Error("salt (s) is empty")
	}
	if q.Get("v") != "1.0.0" {
		t.Errorf("version = %q, want 1.0.0", q.Get("v"))
	}
	if q.Get("c") != "cliamp" {
		t.Errorf("client = %q, want cliamp", q.Get("c"))
	}
	if q.Get("f") != "json" {
		t.Errorf("format = %q, want json", q.Get("f"))
	}
	if !strings.HasPrefix(u, "https://music.example.com/rest/ping?") {
		t.Errorf("URL = %q, missing expected prefix", u)
	}
}

func TestBuildURL_TrimsTrailingSlash(t *testing.T) {
	c := NewNavidromeClient(Config{BaseURL: "https://music.example.com/", User: "u", Password: "p"})
	u := c.buildURL("ping", nil)
	if !strings.HasPrefix(u, "https://music.example.com/rest/ping?") {
		t.Errorf("URL = %q, trailing slash not trimmed", u)
	}
}

func TestUserAgent(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		w.Write([]byte(`{"subsonic-response":{"status":"ok"}}`))
	}))
	defer srv.Close()

	c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p"})
	if err := c.Ping(); err != nil {
		t.Fatalf("Ping() error: %v", err)
	}
	if gotUA != httpclient.UserAgent {
		t.Errorf("User-Agent = %q, want %q (shared with the stream download)", gotUA, httpclient.UserAgent)
	}
}

func TestStreamURLFormat(t *testing.T) {
	for _, tt := range []struct{ format, want string }{
		{"", ""}, {"raw", "raw"}, {" MP3 ", "mp3"}, {" \t", ""},
	} {
		c := NewNavidromeClient(Config{BaseURL: "https://music.example.com", User: "u", Password: "p", StreamFormat: tt.format})
		q, err := url.Parse(c.streamURL("song-1"))
		if err != nil {
			t.Fatal(err)
		}
		if got := q.Query().Get("format"); got != tt.want {
			t.Errorf("StreamFormat %q: format = %q, want %q", tt.format, got, tt.want)
		}
	}
}

func largePlaylistBody(sizeBytes int) ([]byte, int) {
	pad := strings.Repeat("x", 4000)
	var b strings.Builder
	b.WriteString(`{"subsonic-response":{"status":"ok","playlist":{"entry":[`)
	n := 0
	for ; b.Len() < sizeBytes; n++ {
		if n > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"id":"song-%d","title":"Track %d","artist":"A","album":"%s","year":2020,"track":%d,"genre":"G","duration":180}`, n, n, pad, n)
	}
	b.WriteString(`]}}}`)
	return []byte(b.String()), n
}

// TestTracks_LargePlaylist guards against silently truncating the response
// body. A playlist bigger than the old read cap must not be cut mid-JSON.
func TestTracks_LargePlaylist(t *testing.T) {
	body, want := largePlaylistBody(16 << 20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	}))
	defer srv.Close()

	c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p"})
	tracks, err := c.Tracks("pl-big")
	if err != nil {
		t.Fatalf("Tracks() on %d-byte playlist: %v", len(body), err)
	}
	if len(tracks) != want {
		t.Fatalf("len(tracks) = %d, want %d", len(tracks), want)
	}
	if lastTitle := fmt.Sprintf("Track %d", want-1); tracks[want-1].Title != lastTitle {
		t.Errorf("tracks[%d].Title = %q, want %q", want-1, tracks[want-1].Title, lastTitle)
	}
}

// TestSubsonicGet_OversizeResponse checks that a response too large to read
// fails with an explicit size error instead of a confusing JSON parse error.
func TestSubsonicGet_OversizeResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"subsonic-response":{"status":"ok","playlist":{"entry":[`))
		chunk := strings.Repeat("x", 1<<20)
		for written := 0; written < maxResponseBody+(1<<20); written += len(chunk) {
			w.Write([]byte(chunk))
		}
	}))
	defer srv.Close()

	c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p"})
	_, err := c.Tracks("pl-huge")
	if err == nil {
		t.Fatal("expected an error for an oversize response, got nil")
	}
	if strings.Contains(err.Error(), "unexpected end of JSON input") {
		t.Errorf("got opaque truncation error %q, want an explicit size error", err)
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("error = %q, want it to mention the size limit", err)
	}
}

func TestRetryOn429(t *testing.T) {
	after = func(time.Duration) <-chan time.Time {
		ch := make(chan time.Time, 1)
		ch <- time.Time{}
		return ch
	}
	defer func() { after = time.After }()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`{"subsonic-response":{"status":"ok"}}`))
	}))
	defer srv.Close()

	c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p"})
	if err := c.Ping(); err != nil {
		t.Fatalf("Ping() after 429 error: %v", err)
	}
	if calls != 2 {
		t.Errorf("expected 2 calls (429 then retry), got %d", calls)
	}
}

// TestAlbumSortTypes lists albums with each sort that cliamp offers. The server
// follows Navidrome, which refuses byYear without a range of years and byGenre
// without a genre.
func TestAlbumSortTypes(t *testing.T) {
	var query url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
		required := map[string][]string{SortByYear: {"fromYear", "toYear"}, SortByGenre: {"genre"}}[query.Get("type")]
		for _, name := range required {
			if query.Get(name) == "" {
				fmt.Fprintf(w, `{"subsonic-response":{"status":"failed","error":{"code":10,"message":"missing parameter: '%s'"}}}`, name)
				return
			}
		}
		fmt.Fprint(w, `{"subsonic-response":{"status":"ok","albumList2":{"album":[{"id":"al-1"}]}}}`)
	}))
	defer srv.Close()
	c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p"})
	sorts := c.AlbumSortTypes()
	if len(sorts) != 8 {
		t.Errorf("expected 8 sort types, got %d", len(sorts))
	}
	for _, sort := range sorts {
		albums, err := c.AlbumList(sort.ID, 0, 10)
		if err != nil || len(albums) != 1 {
			t.Errorf("AlbumList(%q) = %v, %v; want 1 album", sort.ID, albums, err)
		}
		// Navidrome gives an album without a year the year 0.
		from, to := "", ""
		if sort.ID == SortByYear {
			from, to = "0", "9999"
		}
		if query.Get("fromYear") != from || query.Get("toYear") != to {
			t.Errorf("AlbumList(%q) sent the years %q to %q, want %q to %q", sort.ID, query.Get("fromYear"), query.Get("toYear"), from, to)
		}
	}
}

func TestDefaultAlbumSort(t *testing.T) {
	for _, tt := range []struct{ saved, want string }{
		{"", SortAlphabeticalByName},
		{SortNewest, SortNewest},
		{"highest", "highest"}, // not in the list, but the server takes it
		{SortByGenre, SortAlphabeticalByName},
	} {
		c := NewNavidromeClient(Config{BaseURL: "http://localhost", User: "u", Password: "p", BrowseSort: tt.saved})
		if got := c.DefaultAlbumSort(); got != tt.want {
			t.Errorf("DefaultAlbumSort() with browse_sort %q = %q, want %q", tt.saved, got, tt.want)
		}
	}
}

func TestCanReportPlayback(t *testing.T) {
	c := NewNavidromeClient(Config{BaseURL: "http://localhost", User: "u", Password: "p"})
	track := trackWithNavidromeMeta("song-1")
	if !c.CanReportPlayback(track) {
		t.Error("CanReportPlayback() = false for track with navidrome ID")
	}

	c = NewNavidromeClient(Config{BaseURL: "http://localhost", User: "u", Password: "p", ScrobbleDisabled: true})
	if c.CanReportPlayback(track) {
		t.Error("CanReportPlayback() = true when scrobbling is disabled")
	}
}

func TestCanReportPlayback_NoMeta(t *testing.T) {
	c := NewNavidromeClient(Config{BaseURL: "http://localhost", User: "u", Password: "p"})
	track := trackWithNavidromeMeta("")
	if c.CanReportPlayback(track) {
		t.Error("CanReportPlayback() = true for track without navidrome ID")
	}
}

func TestScrobble(t *testing.T) {
	var gotSubmission string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/rest/scrobble") {
			gotSubmission = r.URL.Query().Get("submission")
		}
		w.Write([]byte(`{"subsonic-response":{"status":"ok"}}`))
	}))
	defer srv.Close()

	c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p"})

	c.ReportNowPlaying(trackWithNavidromeMeta("song-1"), 0, false)
	if gotSubmission != "false" {
		t.Errorf("ReportNowPlaying submission = %q, want false", gotSubmission)
	}

	c.ReportScrobble(trackWithNavidromeMeta("song-1"), 0, 0, false)
	if gotSubmission != "true" {
		t.Errorf("ReportScrobble submission = %q, want true", gotSubmission)
	}
}

// A play report that the server refuses is an error, so that the log names it.
func TestRefusedPlayReport(t *testing.T) {
	song := trackWithNavidromeMeta("song-1")
	reports := map[string]func(c *Client) error{
		"now playing": func(c *Client) error { return c.ReportNowPlaying(song, 0, false) },
		"scrobble":    func(c *Client) error { return c.ReportScrobble(song, 0, 0, false) },
	}
	for _, tt := range []struct {
		name   string
		status int
		body   string
		want   string // part of the error
	}{
		{name: "HTTP 500", status: http.StatusInternalServerError, want: "http status 500"},
		{name: "HTTP 401", status: http.StatusUnauthorized, want: "http status 401"},
		{name: "API error", status: http.StatusOK, want: "not authorized", body: `{"subsonic-response":{"status":"failed","error":{"code":50,"message":"not authorized"}}}`},
	} {
		for name, report := range reports {
			t.Run(tt.name+"/"+name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(tt.status)
					_, _ = w.Write([]byte(tt.body))
				}))
				defer srv.Close()
				c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p"})
				if err := report(c); err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Fatalf("error = %v, want %q", err, tt.want)
				}
			})
		}
	}
}

func TestCheckSubsonicError(t *testing.T) {
	if err := checkSubsonicError("navidrome", "ok", nil); err != nil {
		t.Errorf("expected nil for status ok, got %v", err)
	}
	if err := checkSubsonicError("navidrome", "", nil); err != nil {
		t.Errorf("expected nil for empty status, got %v", err)
	}

	err := checkSubsonicError("navidrome", "failed", &subsonicError{Code: 40, Message: "Wrong password"})
	if err == nil {
		t.Fatal("expected error for failed status")
	}
	if !strings.Contains(err.Error(), "Wrong password") {
		t.Errorf("error = %q, missing message", err.Error())
	}

	err = checkSubsonicError("navidrome", "failed", nil)
	if err == nil {
		t.Fatal("expected error for failed status with nil error body")
	}
}

func trackWithNavidromeMeta(id string) playlist.Track {
	meta := map[string]string{}
	if id != "" {
		meta[provider.MetaNavidromeID] = id
	}
	return playlist.Track{ProviderMeta: meta}
}

func TestFailedBatchAddInvalidatesCache(t *testing.T) {
	// The server may have applied an updatePlaylist whose response failed
	// client-side, so the playlist's cached tracks must be dropped even
	// when the call reports no adds.
	var playlistFetches atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/rest/getPlaylist"):
			playlistFetches.Add(1)
			w.Write([]byte(`{"subsonic-response":{"status":"ok","playlist":{"entry":[{"id":"1","title":"T","duration":1}]}}}`))
		case strings.HasSuffix(r.URL.Path, "/rest/updatePlaylist"):
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.Write([]byte(`{"subsonic-response":{"status":"ok"}}`))
		}
	}))
	defer srv.Close()

	c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p"})
	tracks, err := c.Tracks("pl-1")
	if err != nil {
		t.Fatal(err)
	}
	if added, _, err := c.AddTracksToPlaylist(t.Context(), "pl-1", tracks); err == nil || added != 0 {
		t.Fatalf("AddTracksToPlaylist = (%d, %v), want (0, error)", added, err)
	}
	if _, err := c.Tracks("pl-1"); err != nil {
		t.Fatal(err)
	}
	if got := playlistFetches.Load(); got != 2 {
		t.Errorf("getPlaylist fetched %d times, want 2 (cache dropped after the failed add)", got)
	}
}

// The song IDs of a bulk add go in the URL, and a proxy refuses a long one. A
// failure in a later group tells how many songs the playlist has already.
func TestAddTracksToPlaylistInGroups(t *testing.T) {
	const songs = 250
	tracks := make([]playlist.Track, songs)
	var ids []string
	for i := range tracks {
		ids = append(ids, fmt.Sprintf("%032d", i))
		tracks[i] = trackWithNavidromeMeta(ids[i])
	}
	tracks = append(tracks, playlist.Track{Path: "/music/local.flac"})
	for _, tt := range []struct {
		name    string
		fails   int // the request that fails, 0 for none
		added   int
		wantErr string
	}{
		{name: "all groups", added: songs},
		{name: "first group fails", fails: 1, wantErr: "http status 500"},
		{name: "later group fails", fails: 3, added: 200, wantErr: "added 200 of 250 tracks before failing"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var requests, longest int
			var got []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				longest = max(longest, len(r.RequestURI))
				if requests++; requests == tt.fails {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				got = append(got, r.URL.Query()["songIdToAdd"]...)
				w.Write([]byte(`{"subsonic-response":{"status":"ok"}}`))
			}))
			defer srv.Close()

			c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p"})
			added, skipped, err := c.AddTracksToPlaylist(t.Context(), "pl-1", tracks)
			if added != tt.added || skipped != 1 {
				t.Errorf("added = %d, skipped = %d, want %d and 1", added, skipped, tt.added)
			}
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
			if !slices.Equal(got, ids[:tt.added]) {
				t.Errorf("the server got %d songs, want the first %d in order", len(got), tt.added)
			}
			if longest > 8000 {
				t.Errorf("the longest request line has %d bytes, want less than 8000", longest)
			}
		})
	}
}

// A refresh or a new playlist can come while the playlists still load. The
// answer on its way is then older, so it must not come back from the cache.
func TestPlaylistsDropAnOlderAnswer(t *testing.T) {
	changes := map[string]func(c *Client) error{
		"refresh":      func(c *Client) error { c.Refresh(); return nil },
		"new playlist": func(c *Client) error { _, err := c.CreatePlaylist(t.Context(), "New"); return err },
		"added track": func(c *Client) error {
			return c.AddTrackToPlaylist(t.Context(), "1", trackWithNavidromeMeta("song-1"))
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			var c *Client
			var requests atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				lists := `{"id":"1","name":"Old"}`
				if strings.HasSuffix(r.URL.Path, "/rest/getPlaylists") {
					if requests.Add(1) == 1 {
						if err := change(c); err != nil {
							t.Error(err)
						}
					} else {
						lists += `,{"id":"2","name":"New"}`
					}
				}
				fmt.Fprintf(w, `{"subsonic-response":{"status":"ok","playlist":{"id":"2"},"playlists":{"playlist":[%s]}}}`, lists)
			}))
			defer srv.Close()

			c = NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p"})
			for i, want := range []int{1, 2, 2} {
				if lists, err := c.Playlists(); err != nil || len(lists) != want {
					t.Fatalf("load %d = %v, %v, want %d playlists", i+1, lists, err, want)
				}
			}
			if got := requests.Load(); got != 2 {
				t.Errorf("requests = %d, want 2, the last load reads the cache", got)
			}
		})
	}
}

// roundTripFunc lets a test answer requests without a server.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// TestDialErrorGetsNetdiagHint verifies that the API and scrobble paths pass a
// dial failure through netdiag.Explain. On macOS the error then carries the
// Local Network hint. On other systems it stays the same.
func TestDialErrorGetsNetdiagHint(t *testing.T) {
	dialErr := &net.OpError{
		Op:   "dial",
		Net:  "tcp",
		Addr: &net.TCPAddr{IP: net.ParseIP("192.168.1.20"), Port: 4533},
		Err:  os.NewSyscallError("connect", syscall.EHOSTUNREACH),
	}
	want := netdiag.Explain(dialErr).Error()

	song := trackWithNavidromeMeta("song-1")
	tests := []struct {
		name string
		call func(*Client) error
	}{
		{"api", (*Client).Ping},
		{"scrobble", func(c *Client) error { return c.ReportNowPlaying(song, 0, false) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := NewNavidromeClient(Config{BaseURL: "http://192.168.1.20:4533", User: "user", Password: "pw"})
			c.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, dialErr
			})}
			err := tt.call(c)
			if !errors.Is(err, syscall.EHOSTUNREACH) {
				t.Fatalf("error = %v, want the dial error in the chain", err)
			}
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want it to contain %q", err, want)
			}
		})
	}
}

func TestAlbumSortTypesRandom(t *testing.T) {
	has := func(c *Client) bool {
		for _, st := range c.AlbumSortTypes() {
			if st.ID == SortRandom {
				return st.Label == "Random"
			}
		}
		return false
	}
	cfg := Config{BaseURL: "http://localhost", User: "u", Password: "p"}
	if !has(NewNavidromeClient(cfg)) {
		t.Error("navidrome sort list is missing Random")
	}
}

func TestAlbumListSendsRandomType(t *testing.T) {
	var gotType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotType = r.URL.Query().Get("type")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"subsonic-response":{"status":"ok","albumList2":{"album":[{"id":"al-1","name":"Kind of Blue"}]}}}`))
	}))
	defer srv.Close()

	c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p"})
	if _, err := c.AlbumList(SortRandom, 0, 10); err != nil {
		t.Fatalf("AlbumList() error: %v", err)
	}
	if gotType != "random" {
		t.Errorf("getAlbumList2 type = %q, want random", gotType)
	}
}

// TestAPIRequestsCarryHostHeaders checks that API calls to the server carry
// the custom headers, and that a redirect to another host gets no request.
func TestAPIRequestsCarryHostHeaders(t *testing.T) {
	var other http.Header
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		other = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"subsonic-response":{"status":"ok","version":"1.16.1"}}`))
	}))
	defer otherSrv.Close()

	var got []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Clone())
		if !strings.HasPrefix(r.URL.Path, "/rest/ping") {
			http.Redirect(w, r, otherSrv.URL+r.URL.Path, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"subsonic-response":{"status":"ok","version":"1.16.1"}}`))
	}))
	defer srv.Close()

	hdr := httpclient.NewHostHeaders(srv.URL, map[string]string{
		"CF-Access-Client-Id": "id-1", "CF-Access-Client-Secret": "secret-1",
	}, nil)
	c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p", Headers: hdr})

	if err := c.Ping(); err != nil {
		t.Fatalf("Ping() error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("server saw %d requests, want 1", len(got))
	}
	if got[0].Get("Cf-Access-Client-Id") != "id-1" || got[0].Get("Cf-Access-Client-Secret") != "secret-1" {
		t.Errorf("API request lacks headers: %v", got[0])
	}
	if got[0].Get("User-Agent") != httpclient.UserAgent {
		t.Errorf("User-Agent = %q, want %q", got[0].Get("User-Agent"), httpclient.UserAgent)
	}

	// The second server must get neither the headers nor the login.
	if _, err := c.Playlists(); err == nil {
		t.Error("Playlists() error = nil, want the refused redirect")
	}
	if other != nil {
		t.Errorf("redirect target got a request with the headers %v", other)
	}
}

// TestAPIRequestsCarryHostHeadersBasePath checks that API calls to a server
// URL with a base path still carry the headers.
func TestAPIRequestsCarryHostHeadersBasePath(t *testing.T) {
	var got http.Header
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, gotPath = r.Header.Clone(), r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"subsonic-response":{"status":"ok","version":"1.16.1"}}`))
	}))
	defer srv.Close()
	for _, base := range []string{srv.URL + "/navidrome", srv.URL + "/navidrome/"} {
		hdr := httpclient.NewHostHeaders(base, map[string]string{"X-Secret": "s"}, nil)
		c := NewNavidromeClient(Config{BaseURL: base, User: "u", Password: "p", Headers: hdr})
		got = nil
		if err := c.Ping(); err != nil {
			t.Fatalf("Ping() error: %v", err)
		}
		if !strings.HasPrefix(gotPath, "/navidrome/rest/ping") {
			t.Errorf("path = %q, want a /navidrome/rest/ping path", gotPath)
		}
		if got.Get("X-Secret") != "s" {
			t.Errorf("base %q: API request lacks the header: %v", base, got)
		}
	}
}

// TestNoHostHeadersNoChange checks that a client without headers sends none.
func TestNoHostHeadersNoChange(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"subsonic-response":{"status":"ok","version":"1.16.1"}}`))
	}))
	defer srv.Close()
	c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "u", Password: "p"})
	if c.HostHeaders() != nil {
		t.Error("HostHeaders() must be nil")
	}
	if err := c.Ping(); err != nil {
		t.Fatalf("Ping() error: %v", err)
	}
	for name := range got {
		switch name {
		case "User-Agent", "Accept-Encoding":
		default:
			t.Errorf("unexpected header %q", name)
		}
	}
}

// TestHostHeaderValueNotInErrors checks that no error text holds a header
// value, for an HTTP error and for a refused connection.
func TestHostHeaderValueNotInErrors(t *testing.T) {
	const secret = "s3cret-header-value"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden "+r.Header.Get("X-Secret"), http.StatusForbidden)
	}))
	url := srv.URL
	hdr := httpclient.NewHostHeaders(url, map[string]string{"X-Secret": secret}, nil)
	c := NewNavidromeClient(Config{BaseURL: url, User: "u", Password: "p", Headers: hdr})
	err := c.Ping()
	if err == nil {
		t.Fatal("Ping() error = nil, want an HTTP error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("HTTP error holds the header value: %v", err)
	}
	srv.Close()
	err = c.Ping()
	if err == nil {
		t.Fatal("Ping() error = nil, want a connection error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("connection error holds the header value: %v", err)
	}
}

// A redirect to another host must not get the login parameters of the URL,
// neither in the new URL nor in a Referer. The error names the new address, so
// the user can put it in the config.
func TestRedirectKeepsTheLoginOnTheServer(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("another host got %s with the Referer %q", r.URL, r.Header.Get("Referer"))
		fmt.Fprint(w, `{"subsonic-response":{"status":"ok"}}`)
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.RequestURI(), http.StatusMovedPermanently)
	}))
	defer srv.Close()

	c := NewNavidromeClient(Config{BaseURL: srv.URL, User: "alice", Password: "secret"})
	want := "navidrome: ping.view: http status 301 Moved Permanently to " + other.URL
	if err := c.Ping(); err == nil || err.Error() != want {
		t.Fatalf("Ping() error = %v, want %q", err, want)
	}
}

func TestRedirectOnTheServerIsFollowed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if path, ok := strings.CutPrefix(r.URL.Path, "/rest"); ok {
			http.Redirect(w, r, "/music/rest"+path+"?"+r.URL.RawQuery, http.StatusFound)
			return
		}
		fmt.Fprint(w, `{"subsonic-response":{"status":"ok"}}`)
	}))
	defer srv.Close()
	if err := NewNavidromeClient(Config{BaseURL: srv.URL, User: "alice", Password: "secret"}).Ping(); err != nil {
		t.Fatalf("Ping() error = %v, want the redirect on the same server", err)
	}
}
