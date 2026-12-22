package embyapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/appmeta"
	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/internal/netdiag"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func mock(c *Client, fn roundTripFunc) *Client {
	c.SetHTTPClient(&http.Client{Transport: fn})
	return c
}

func jsonResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(body)),
	}
}

func noContentResponse() *http.Response {
	return &http.Response{
		StatusCode: http.StatusNoContent,
		Status:     "204 No Content",
		Body:       io.NopCloser(bytes.NewBuffer(nil)),
	}
}

// --- Dialect-specific: Ping endpoint ---

func TestEmbyPingUsesSystemInfo(t *testing.T) {
	c := mock(NewEmbyClient("https://emby.example.com", "tok", "user-1", "", ""), func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/System/Info" {
			t.Fatalf("Ping path = %s, want /System/Info", req.URL.Path)
		}
		return jsonResponse(`{"ServerName":"My Emby","Version":"4.8.0.0"}`), nil
	})
	if err := c.Ping(); err != nil {
		t.Fatalf("Ping() error: %v", err)
	}
}

// TestJellyfinPingUsesUsersMe verifies that Ping hits the /Users/Me endpoint
// for Jellyfin.
func TestJellyfinPingUsesUsersMe(t *testing.T) {
	c := mock(NewJellyfinClient("https://jf.example.com", "tok", "user-1", "", ""), func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/Users/Me" {
			t.Fatalf("Ping path = %s, want /Users/Me", req.URL.Path)
		}
		return jsonResponse(`{"Id":"user-1","Name":"Nomad"}`), nil
	})
	if err := c.Ping(); err != nil {
		t.Fatalf("Ping() error: %v", err)
	}
}

// TestJellyfinPingAPIKeyFallsBackToUsers verifies that Ping falls back to the
// /Users listing when /Users/Me returns a 400 for a server-level API key.
func TestJellyfinPingAPIKeyFallsBackToUsers(t *testing.T) {
	// API keys aren't owned by a user, so /Users/Me returns an empty-body 400;
	// /Users must succeed to prove the key is valid.
	var requested []string
	c := mock(NewJellyfinClient("https://jf.example.com", "tok", "", "", ""), func(req *http.Request) (*http.Response, error) {
		requested = append(requested, req.URL.Path)
		switch req.URL.Path {
		case "/Users/Me":
			return &http.Response{StatusCode: 400, Status: "400 Bad Request", Body: io.NopCloser(bytes.NewBuffer(nil))}, nil
		case "/Users":
			return jsonResponse(`[{"Id":"user-1","Name":"Alice"}]`), nil
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
			return nil, nil
		}
	})
	if err := c.Ping(); err != nil {
		t.Fatalf("Ping() with API key error: %v", err)
	}
	if len(requested) != 2 || requested[0] != "/Users/Me" || requested[1] != "/Users" {
		t.Fatalf("requested paths = %v, want [/Users/Me, /Users]", requested)
	}
}

// TestJellyfinPingAPIKeyWithUsernameFallsBackToUsers verifies that a username
// configured alongside an API key still falls back to /Users.
func TestJellyfinPingAPIKeyWithUsernameFallsBackToUsers(t *testing.T) {
	// A username configured alongside an API key must not block the fallback:
	// /Users/Me still returns 400 because the key isn't owned by a user.
	var requested []string
	c := mock(NewJellyfinClient("https://jf.example.com", "tok", "", "alice", ""), func(req *http.Request) (*http.Response, error) {
		requested = append(requested, req.URL.Path)
		switch req.URL.Path {
		case "/Users/Me":
			return &http.Response{StatusCode: 400, Status: "400 Bad Request", Body: io.NopCloser(bytes.NewBuffer(nil))}, nil
		case "/Users":
			return jsonResponse(`[{"Id":"user-1","Name":"Alice"}]`), nil
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
			return nil, nil
		}
	})
	if err := c.Ping(); err != nil {
		t.Fatalf("Ping() with API key + username error: %v", err)
	}
	if len(requested) != 2 || requested[0] != "/Users/Me" || requested[1] != "/Users" {
		t.Fatalf("requested paths = %v, want [/Users/Me, /Users]", requested)
	}
}

// TestJellyfinPingAPIKeyBadTokenFails verifies that Ping fails when an invalid
// API key is rejected by both /Users/Me and /Users.
func TestJellyfinPingAPIKeyBadTokenFails(t *testing.T) {
	var requested []string
	c := mock(NewJellyfinClient("https://jf.example.com", "bad-tok", "", "", ""), func(req *http.Request) (*http.Response, error) {
		requested = append(requested, req.URL.Path)
		switch req.URL.Path {
		case "/Users/Me":
			return &http.Response{StatusCode: 400, Status: "400 Bad Request", Body: io.NopCloser(bytes.NewBuffer(nil))}, nil
		case "/Users":
			return &http.Response{StatusCode: 401, Status: "401 Unauthorized", Body: io.NopCloser(bytes.NewBuffer(nil))}, nil
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
			return nil, nil
		}
	})
	if err := c.Ping(); err == nil {
		t.Fatal("Ping() with invalid API key succeeded, want error")
	}
	if len(requested) != 2 || requested[0] != "/Users/Me" || requested[1] != "/Users" {
		t.Fatalf("requested paths = %v, want [/Users/Me, /Users]", requested)
	}
}

// TestJellyfinPingUnrelatedErrorDoesNotFallBackToUsers verifies that a ping
// failure other than the API-key 400 does not trigger the /Users fallback.
func TestJellyfinPingUnrelatedErrorDoesNotFallBackToUsers(t *testing.T) {
	// /Users/Me failing with an error other than the API-key response must not
	// trigger the /Users fallback.
	c := mock(NewJellyfinClient("https://jf.example.com", "tok", "", "", ""), func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/Users/Me":
			return &http.Response{StatusCode: 500, Status: "500 Internal Server Error", Body: io.NopCloser(bytes.NewBuffer([]byte("server error")))}, nil
		case "/Users":
			t.Fatal("unexpected fallback to /Users on server error")
			return jsonResponse(`[{"Id":"user-1","Name":"Alice"}]`), nil
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
			return nil, nil
		}
	})
	if err := c.Ping(); err == nil {
		t.Fatal("Ping() succeeded on 500 error, want error")
	}
}

// TestJellyfinPingNon400WithTokenMessageDoesNotFallBackToUsers verifies that a
// non-400 response carrying the API-key message does not trigger the fallback.
func TestJellyfinPingNon400WithTokenMessageDoesNotFallBackToUsers(t *testing.T) {
	// A non-400 response carrying the API-key message must not fall back.
	c := mock(NewJellyfinClient("https://jf.example.com", "tok", "", "", ""), func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/Users/Me":
			return &http.Response{StatusCode: 401, Status: "401 Unauthorized", Body: io.NopCloser(bytes.NewBuffer([]byte("Token is not owned by a user.")))}, nil
		case "/Users":
			t.Fatal("unexpected fallback to /Users on non-400 response")
			return jsonResponse(`[{"Id":"user-1","Name":"Alice"}]`), nil
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
			return nil, nil
		}
	})
	if err := c.Ping(); err == nil {
		t.Fatal("Ping() succeeded on 401 error, want error")
	}
}

// TestEmbyPingFailureDoesNotFallBackToUsers verifies that Emby ping failures
// never fall back to /Users.
func TestEmbyPingFailureDoesNotFallBackToUsers(t *testing.T) {
	// Emby ping failures must return the original error, never fall back.
	c := mock(NewEmbyClient("https://emby.example.com", "tok", "", "", ""), func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/System/Info":
			return &http.Response{StatusCode: 401, Status: "401 Unauthorized", Body: io.NopCloser(bytes.NewBuffer(nil))}, nil
		case "/Users":
			t.Fatal("unexpected fallback to /Users on Emby ping failure")
			return jsonResponse(`[{"Id":"user-1","Name":"Alice"}]`), nil
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
			return nil, nil
		}
	})
	if err := c.Ping(); err == nil {
		t.Fatal("Ping() succeeded on Emby 401 error, want error")
	}
}

// TestJellyfinUserIDAPIKeyFallback verifies that user-id discovery falls back
// to /Users and picks a user when authenticated with an API key.
func TestJellyfinUserIDAPIKeyFallback(t *testing.T) {
	// /Users/Me returns 400 for API keys; fall back to /Users and pick the
	// first user.
	c := mock(NewJellyfinClient("https://jf.example.com", "tok", "", "", ""), func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/Users/Me":
			return &http.Response{StatusCode: 400, Status: "400 Bad Request", Body: io.NopCloser(bytes.NewBuffer(nil))}, nil
		case "/Users":
			return jsonResponse(`[{"Id":"user-1","Name":"Alice"}]`), nil
		case "/Users/user-1/Views":
			return jsonResponse(`{"Items":[{"Id":"lib-1","Name":"Music","CollectionType":"music"}]}`), nil
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
			return nil, nil
		}
	})
	libs, err := c.MusicLibraries()
	if err != nil {
		t.Fatalf("MusicLibraries() error: %v", err)
	}
	if c.userID != "user-1" {
		t.Fatalf("userID = %q after API key fallback, want user-1", c.userID)
	}
	if len(libs) != 1 || libs[0].ID != "lib-1" {
		t.Fatalf("libraries = %+v", libs)
	}
}

// TestJellyfinUserIDNon400ErrorNotMaskedByFallback verifies that a non-400
// /Users/Me failure surfaces through UserID instead of the /Users fallback.
func TestJellyfinUserIDNon400ErrorNotMaskedByFallback(t *testing.T) {
	// A non-400 failure of /Users/Me must surface through UserID instead of
	// being masked by the /Users fallback.
	var requested []string
	c := mock(NewJellyfinClient("https://jf.example.com", "tok", "", "", ""), func(req *http.Request) (*http.Response, error) {
		requested = append(requested, req.URL.Path)
		switch req.URL.Path {
		case "/Users/Me":
			return &http.Response{StatusCode: 401, Status: "401 Unauthorized", Body: io.NopCloser(bytes.NewBuffer(nil))}, nil
		case "/Users":
			t.Fatal("unexpected fallback to /Users on 401 response")
			return jsonResponse(`[{"Id":"user-1","Name":"Alice"}]`), nil
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
			return nil, nil
		}
	})
	if _, err := c.UserID(); err == nil {
		t.Fatal("UserID() succeeded on 401 error, want error")
	}
	if len(requested) != 1 || requested[0] != "/Users/Me" {
		t.Fatalf("requested paths = %v, want [/Users/Me] only", requested)
	}
}

// TestJellyfinUserIDEmptyMeResponseErrors verifies that a /Users/Me 200 with an
// empty user id fails immediately instead of entering the /Users fallback.
func TestJellyfinUserIDEmptyMeResponseErrors(t *testing.T) {
	var requested []string
	c := mock(NewJellyfinClient("https://jf.example.com", "tok", "", "", ""), func(req *http.Request) (*http.Response, error) {
		requested = append(requested, req.URL.Path)
		switch req.URL.Path {
		case "/Users/Me":
			return jsonResponse(`{}`), nil
		case "/Users":
			t.Fatal("unexpected fallback to /Users on empty /Users/Me response")
			return jsonResponse(`[{"Id":"user-1","Name":"Alice"}]`), nil
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
			return nil, nil
		}
	})
	if _, err := c.UserID(); err == nil {
		t.Fatal("UserID() succeeded with empty /Users/Me id, want error")
	}
	if len(requested) != 1 || requested[0] != "/Users/Me" {
		t.Fatalf("requested paths = %v, want [/Users/Me] only", requested)
	}
}

// --- Dialect-specific: Emby API-key user-id fallback ---

func TestEmbyUserIDAPIKeyFallback(t *testing.T) {
	// /Users/Me returns 500 for server-level API keys; fall back to /Users.
	c := mock(NewEmbyClient("https://emby.example.com", "tok", "", "", ""), func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/Users/Me":
			return &http.Response{StatusCode: 500, Status: "500 Internal Server Error", Body: io.NopCloser(bytes.NewBuffer(nil))}, nil
		case "/Users":
			return jsonResponse(`[{"Id":"user-1","Name":"Alice"},{"Id":"user-2","Name":"Bob"}]`), nil
		case "/Users/user-1/Views":
			return jsonResponse(`{"Items":[{"Id":"lib-1","Name":"Music","CollectionType":"music"}]}`), nil
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
			return nil, nil
		}
	})
	libs, err := c.MusicLibraries()
	if err != nil {
		t.Fatalf("MusicLibraries() error: %v", err)
	}
	if c.userID != "user-1" {
		t.Fatalf("userID = %q after API key fallback, want user-1", c.userID)
	}
	if len(libs) != 1 || libs[0].ID != "lib-1" {
		t.Fatalf("libraries = %+v", libs)
	}
}

// --- Dialect-specific: auth header scheme ---

func TestEmbyAuthHeaderScheme(t *testing.T) {
	c := mock(NewEmbyClient("https://emby.example.com", "tok", "", "", ""), func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/Users/Me":
			return jsonResponse(`{"Id":"user-1","Name":"Nomad"}`), nil
		case "/Users/user-1/Views":
			if got := req.Header.Get("X-Emby-Token"); got != "tok" {
				t.Fatalf("X-Emby-Token = %q, want tok", got)
			}
			if got := req.Header.Get("Authorization"); !strings.HasPrefix(got, "Emby ") {
				t.Fatalf("Authorization = %q, want Emby scheme", got)
			}
			return jsonResponse(`{"Items":[{"Id":"music-1","Name":"Music","CollectionType":"music"}]}`), nil
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
			return nil, nil
		}
	})
	if _, err := c.MusicLibraries(); err != nil {
		t.Fatalf("MusicLibraries() error: %v", err)
	}
}

// TestJellyfinAuthHeaderScheme verifies that Jellyfin requests include
// standard Authorization and legacy X-Emby-Authorization headers.
func TestJellyfinAuthHeaderScheme(t *testing.T) {
	c := mock(NewJellyfinClient("https://jf.example.com", "tok", "", "", ""), func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/Users/Me":
			return jsonResponse(`{"Id":"user-1","Name":"Nomad"}`), nil
		case "/Users/user-1/Views":
			if got := req.Header.Get("X-Emby-Token"); got != "tok" {
				t.Fatalf("X-Emby-Token = %q, want tok", got)
			}
			if got := req.Header.Get("Authorization"); !strings.HasPrefix(got, "MediaBrowser ") || !strings.Contains(got, `Token="tok"`) {
				t.Fatalf("Authorization = %q, want MediaBrowser scheme with token", got)
			}
			if got := req.Header.Get("X-Emby-Authorization"); !strings.HasPrefix(got, "MediaBrowser ") {
				t.Fatalf("X-Emby-Authorization = %q, want MediaBrowser scheme", got)
			}
			return jsonResponse(`{"Items":[{"Id":"music-1","Name":"Music","CollectionType":"music"}]}`), nil
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
			return nil, nil
		}
	})
	if _, err := c.MusicLibraries(); err != nil {
		t.Fatalf("MusicLibraries() error: %v", err)
	}
}

// --- Dialect-specific: password auth ---

func TestEmbyAuthenticatesWithPassword(t *testing.T) {
	c := mock(NewEmbyClient("https://emby.example.com", "", "", "alice", "s3cret"), func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/Users/AuthenticateByName":
			if req.Method != http.MethodPost {
				t.Fatalf("method = %s, want POST", req.Method)
			}
			if got := req.Header.Get("Authorization"); !strings.HasPrefix(got, "Emby ") {
				t.Fatalf("auth request Authorization = %q, want Emby scheme", got)
			}
			return jsonResponse(`{"User":{"Id":"user-1"},"AccessToken":"tok-1"}`), nil
		case "/Users/user-1/Views":
			if got := req.Header.Get("Authorization"); !strings.HasPrefix(got, "Emby ") || !strings.Contains(got, `Token="tok-1"`) {
				t.Fatalf("Authorization = %q, want Emby scheme with token", got)
			}
			return jsonResponse(`{"Items":[{"Id":"music-1","Name":"Music","CollectionType":"music"}]}`), nil
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
			return nil, nil
		}
	})
	if _, err := c.MusicLibraries(); err != nil {
		t.Fatalf("MusicLibraries() error: %v", err)
	}
	if c.token != "tok-1" || c.userID != "user-1" {
		t.Fatalf("client auth state = token:%q userID:%q", c.token, c.userID)
	}
}

// TestJellyfinAuthenticatesWithPassword verifies password authentication
// against Jellyfin servers using MediaBrowser authorization headers.
func TestJellyfinAuthenticatesWithPassword(t *testing.T) {
	c := mock(NewJellyfinClient("https://jf.example.com", "", "", "finamp", "1qazxsw2"), func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/Users/AuthenticateByName":
			if got := req.Header.Get("Authorization"); !strings.HasPrefix(got, "MediaBrowser ") {
				t.Fatalf("auth request Authorization = %q, want MediaBrowser scheme", got)
			}
			if got := req.Header.Get("X-Emby-Authorization"); !strings.HasPrefix(got, "MediaBrowser ") {
				t.Fatalf("auth request X-Emby-Authorization = %q, want MediaBrowser scheme", got)
			}
			return jsonResponse(`{"User":{"Id":"user-1"},"AccessToken":"tok-1"}`), nil
		case "/Users/user-1/Views":
			if got := req.Header.Get("X-Emby-Token"); got != "tok-1" {
				t.Fatalf("X-Emby-Token = %q, want tok-1", got)
			}
			if got := req.Header.Get("Authorization"); !strings.HasPrefix(got, "MediaBrowser ") || !strings.Contains(got, `Token="tok-1"`) {
				t.Fatalf("Authorization = %q, want MediaBrowser scheme with token", got)
			}
			return jsonResponse(`{"Items":[{"Id":"music-1","Name":"Music","CollectionType":"music"}]}`), nil
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
			return nil, nil
		}
	})
	if _, err := c.MusicLibraries(); err != nil {
		t.Fatalf("MusicLibraries() error: %v", err)
	}
	if c.token != "tok-1" || c.userID != "user-1" {
		t.Fatalf("client auth state = token:%q userID:%q", c.token, c.userID)
	}
}

func TestConcurrentJellyfinAuthenticationUsesSingleRequest(t *testing.T) {
	var authCalls atomic.Int32
	c := mock(NewJellyfinClient("https://jf.example.com", "", "", "finamp", "1qazxsw2"), func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/Users/AuthenticateByName" {
			t.Fatalf("unexpected path %s", req.URL.Path)
		}
		authCalls.Add(1)
		time.Sleep(25 * time.Millisecond)
		return jsonResponse(`{"User":{"Id":"user-1"},"AccessToken":"tok-1"}`), nil
	})

	const callers = 16
	start := make(chan struct{})
	errs := make(chan error, callers)
	var wg sync.WaitGroup
	wg.Add(callers)
	for range callers {
		go func() {
			defer wg.Done()
			<-start
			errs <- c.ensureAuth()
		}()
	}
	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Errorf("ensureAuth() error: %v", err)
		}
	}
	if got := authCalls.Load(); got != 1 {
		t.Fatalf("authentication requests = %d, want 1", got)
	}
}

// --- Dialect-specific: scrobble metadata key + auth header ---

func TestEmbyReportNowPlaying(t *testing.T) {
	appmeta.SetVersion("v1.31.2")
	t.Cleanup(func() { appmeta.SetVersion("dev") })
	c := mock(NewEmbyClient("https://emby.example.com", "tok", "user-1", "", ""), func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/Sessions/Playing" {
			t.Fatalf("path = %s, want /Sessions/Playing", req.URL.Path)
		}
		if got := req.Header.Get("Authorization"); !strings.HasPrefix(got, "Emby ") || !strings.Contains(got, `Version="v1.31.2"`) {
			t.Fatalf("Authorization = %q, want Emby scheme with release version", got)
		}
		var payload playbackInfo
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		if payload.ItemID != "track-1" || !payload.CanSeek || payload.PositionTicks != 15*time.Second.Nanoseconds()/100 {
			t.Fatalf("payload = %+v", payload)
		}
		return noContentResponse(), nil
	})
	track := playlist.Track{ProviderMeta: map[string]string{provider.MetaEmbyID: "track-1"}}
	if err := c.ReportNowPlaying(track, 15*time.Second, true); err != nil {
		t.Fatalf("ReportNowPlaying() error: %v", err)
	}
}

func TestJellyfinReportNowPlaying(t *testing.T) {
	c := mock(NewJellyfinClient("https://jf.example.com", "tok", "user-1", "", ""), func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/Sessions/Playing" {
			t.Fatalf("path = %s, want /Sessions/Playing", req.URL.Path)
		}
		if got := req.Header.Get("X-Emby-Token"); got != "tok" {
			t.Fatalf("X-Emby-Token = %q, want tok", got)
		}
		var payload playbackInfo
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		if payload.ItemID != "track-1" {
			t.Fatalf("payload ItemID = %q, want track-1 (from jellyfin meta key)", payload.ItemID)
		}
		return noContentResponse(), nil
	})
	track := playlist.Track{ProviderMeta: map[string]string{provider.MetaJellyfinID: "track-1"}}
	if err := c.ReportNowPlaying(track, 15*time.Second, true); err != nil {
		t.Fatalf("ReportNowPlaying() error: %v", err)
	}
}

// --- Shared behavior (parsing/caching/URLs): tested once, dialect-agnostic ---

func TestAlbumsByLibrary(t *testing.T) {
	c := mock(NewJellyfinClient("https://jf.example.com", "tok", "user-1", "", ""), func(req *http.Request) (*http.Response, error) {
		q := req.URL.Query()
		if req.URL.Path != "/Items" || q.Get("parentId") != "lib-1" || q.Get("includeItemTypes") != "MusicAlbum" {
			t.Fatalf("unexpected request %s?%s", req.URL.Path, req.URL.RawQuery)
		}
		return jsonResponse(`{"Items":[{"Id":"album-1","Name":"Kind of Blue","AlbumArtist":"Miles Davis","AlbumArtists":[{"Id":"artist-1","Name":"Miles Davis"}],"ProductionYear":1959,"ChildCount":5}]}`), nil
	})
	albums, err := c.AlbumsByLibrary("lib-1")
	if err != nil {
		t.Fatalf("AlbumsByLibrary() error: %v", err)
	}
	if len(albums) != 1 {
		t.Fatalf("expected 1 album, got %d", len(albums))
	}
	a := albums[0]
	if a.ID != "album-1" || a.Name != "Kind of Blue" || a.Artist != "Miles Davis" || a.ArtistID != "artist-1" || a.Year != 1959 || a.TrackCount != 5 {
		t.Fatalf("album = %+v", a)
	}
}

// TestTracksParsing verifies that track dictionaries are parsed from the
// server's Items response.
func TestTracksParsing(t *testing.T) {
	c := mock(NewJellyfinClient("https://jf.example.com", "tok", "user-1", "", ""), func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/Items" || req.URL.Query().Get("includeItemTypes") != "Audio" {
			t.Fatalf("unexpected request %s?%s", req.URL.Path, req.URL.RawQuery)
		}
		return jsonResponse(`{"Items":[{"Id":"track-1","Name":"So What","Album":"Kind of Blue","Artists":["Miles Davis"],"ProductionYear":1959,"IndexNumber":1,"RunTimeTicks":5650000000}]}`), nil
	})
	tracks, err := c.Tracks("album-1")
	if err != nil {
		t.Fatalf("Tracks() error: %v", err)
	}
	if len(tracks) != 1 {
		t.Fatalf("expected 1 track, got %d", len(tracks))
	}
	tr := tracks[0]
	if tr.ID != "track-1" || tr.Name != "So What" || tr.Artist != "Miles Davis" || tr.Album != "Kind of Blue" || tr.Year != 1959 || tr.TrackNumber != 1 || tr.DurationSecs != 565 {
		t.Fatalf("track = %+v", tr)
	}
}

// TestStreamURL verifies that StreamURL builds the download URL with both the
// modern ApiKey and legacy api_key query parameters.
func TestStreamURL(t *testing.T) {
	c := NewEmbyClient("https://emby.example.com", "tok", "user-1", "", "")
	u := c.StreamURL("track-1")
	if !strings.HasPrefix(u, "https://emby.example.com/Items/track-1/Download?") {
		t.Fatalf("URL = %q, want Download route prefix", u)
	}
	if !strings.Contains(u, "api_key=tok") {
		t.Fatalf("URL missing api_key: %q", u)
	}
	if !strings.Contains(u, "ApiKey=tok") {
		t.Fatalf("URL missing ApiKey: %q", u)
	}
}

// TestStreamURLFromCurrentAuth verifies that StreamURLFromCurrentAuth embeds
// the current token as both ApiKey and api_key, and returns no URL before
// password authentication completes.
func TestStreamURLFromCurrentAuth(t *testing.T) {
	withToken := NewJellyfinClient("https://jf.example.com", "token", "user-1", "", "")
	got, ok := withToken.StreamURLFromCurrentAuth("track-1")
	if !ok {
		t.Fatalf("StreamURLFromCurrentAuth() ok = false, want true")
	}
	u, err := url.Parse(got)
	if err != nil {
		t.Fatalf("StreamURLFromCurrentAuth() returned invalid URL %q: %v", got, err)
	}
	q := u.Query()
	if q.Get("api_key") != "token" {
		t.Fatalf("api_key = %q, want token (URL %q)", q.Get("api_key"), got)
	}
	if q.Get("ApiKey") != "token" {
		t.Fatalf("ApiKey = %q, want token (URL %q)", q.Get("ApiKey"), got)
	}

	passwordOnly := NewJellyfinClient("https://jf.example.com", "", "", "user", "password")
	if got, ok := passwordOnly.StreamURLFromCurrentAuth("track-1"); ok || got != "" {
		t.Fatalf("StreamURLFromCurrentAuth() = (%q, %v), want no URL before authentication", got, ok)
	}
}

// TestStreamItemID verifies that StreamItemID extracts the item id only from
// URLs matching the configured server and download route.
func TestStreamItemID(t *testing.T) {
	c := NewJellyfinClient("https://jf.example.com/media", "new-token", "user-1", "", "")
	tests := []struct {
		name string
		url  string
		want string
	}{
		{name: "matching server", url: "https://jf.example.com/media/Items/track-1/Download?api_key=old-token", want: "track-1"},
		{name: "case insensitive route", url: "https://JF.EXAMPLE.COM/media/items/track-2/download", want: "track-2"},
		{name: "different server", url: "https://other.example.com/media/Items/track-1/Download"},
		{name: "outside base path", url: "https://jf.example.com/Items/track-1/Download"},
		{name: "extra path", url: "https://jf.example.com/media/Items/track-1/Download/more"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := c.StreamItemID(tt.url)
			if got != tt.want || ok != (tt.want != "") {
				t.Fatalf("StreamItemID(%q) = (%q, %v), want (%q, %v)", tt.url, got, ok, tt.want, tt.want != "")
			}
		})
	}
}

// TestResolveSourceAuthenticatesWithPassword verifies that source resolution
// authenticates via password when no token is present and appends auth params.
func TestResolveSourceAuthenticatesWithPassword(t *testing.T) {
	for _, baseURL := range []string{"https://jf.example.com/media", "http://jf.lan:8096/media"} {
		t.Run(baseURL, func(t *testing.T) {
			authCalls := 0
			c := mock(NewJellyfinClient(baseURL+"/", "", "", "user", "password"), func(req *http.Request) (*http.Response, error) {
				authCalls++
				if req.Method != http.MethodPost || req.URL.String() != baseURL+"/Users/AuthenticateByName" {
					t.Fatalf("unexpected authentication request: %s %s", req.Method, req.URL)
				}
				var credentials map[string]string
				if err := json.NewDecoder(req.Body).Decode(&credentials); err != nil {
					t.Fatal(err)
				}
				if credentials["Username"] != "user" || credentials["Pw"] != "password" {
					t.Fatalf("unexpected credentials: %v", credentials)
				}
				return jsonResponse(`{"User":{"Id":"user-1"},"AccessToken":"new-token"}`), nil
			})
			for source, itemID := range map[string]string{
				"jellyfin:track:track-1":                              "track-1",
				baseURL + "/Items/track-2/Download?api_key=old-token": "track-2",
			} {
				got, err := c.ResolveSource(source)
				if err != nil {
					t.Fatalf("ResolveSource() error: %v", err)
				}
				if want := baseURL + "/Items/" + itemID + "/Download?ApiKey=new-token&api_key=new-token"; got != want {
					t.Fatalf("ResolveSource() = %q, want %q", got, want)
				}
			}
			if authCalls != 1 {
				t.Fatalf("authentication requests = %d, want 1", authCalls)
			}
		})
	}
}

// TestResolveSourceAuthenticationFailure verifies that source resolution
// returns no URL and surfaces the authentication error.
func TestResolveSourceAuthenticationFailure(t *testing.T) {
	c := mock(NewJellyfinClient("https://jf.example.com", "", "", "user", "password"), func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusUnauthorized,
			Status:     "401 Unauthorized",
			Body:       io.NopCloser(strings.NewReader("")),
		}, nil
	})
	got, err := c.ResolveSource("https://jf.example.com/Items/track-1/Download?api_key=old-token")
	if err == nil || !strings.Contains(err.Error(), "jellyfin: auth: http status 401 Unauthorized") {
		t.Fatalf("ResolveSource() error = %v, want authentication failure", err)
	}
	if got != "" {
		t.Fatalf("ResolveSource() = %q, want no source after authentication failure", got)
	}
}

// TestResolveSourceWithTokenDoesNotRequest ensures that resolving a stream URL
// with a configured token sends no authentication request.
func TestResolveSourceWithTokenDoesNotRequest(t *testing.T) {
	c := mock(NewJellyfinClient("https://jf.example.com/media", "new-token", "", "", ""), func(req *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected request with configured token: %s", req.URL)
		return nil, nil
	})
	got, err := c.ResolveSource("https://jf.example.com/media/Items/track-1/Download?api_key=old-token")
	if err != nil {
		t.Fatalf("ResolveSource() error: %v", err)
	}
	if want := "https://jf.example.com/media/Items/track-1/Download?ApiKey=new-token&api_key=new-token"; got != want {
		t.Fatalf("ResolveSource() = %q, want %q", got, want)
	}
}

// The item ID becomes a part of the request path, so an ID that a file or a
// client made up must not reach another endpoint with the token.
func TestResolveSourceRejectsInvalidItemID(t *testing.T) {
	c := NewJellyfinClient("https://jf.example.com", "token", "user-1", "", "")
	for _, id := range []string{"..", "../../System/Shutdown", "a/b", "a?b", "a b", "æ"} {
		got, err := c.ResolveSource(playlist.ServerTrackURI("jellyfin", id))
		if err == nil || got != "" {
			t.Errorf("ResolveSource(%q) = (%q, %v), want an error", id, got, err)
		}
	}
}

func TestResolveSourcePassesThroughUnrelatedSources(t *testing.T) {
	tests := []struct {
		name string
		url  string
	}{
		{name: "foreign host", url: "https://other.example.com:8920/media/Items/track-1/Download?api_key=old-token"},
		{name: "lookalike host", url: "https://jf.example.com.evil:8920/media/Items/track-1/Download?api_key=old-token"},
		{name: "different scheme", url: "http://jf.example.com:8920/media/Items/track-1/Download?api_key=old-token"},
		{name: "different port", url: "https://jf.example.com:8921/media/Items/track-1/Download?api_key=old-token"},
		{name: "missing port", url: "https://jf.example.com/media/Items/track-1/Download?api_key=old-token"},
		{name: "outside base path", url: "https://jf.example.com:8920/Items/track-1/Download?api_key=old-token"},
		{name: "lookalike base path", url: "https://jf.example.com:8920/media-other/Items/track-1/Download?api_key=old-token"},
		{name: "unrelated route", url: "https://jf.example.com:8920/media/radio.mp3?token=original&x=%2f"},
		{name: "track of the other server", url: "emby:track:track-1"},
		{name: "invalid URL", url: "%"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := mock(NewJellyfinClient("https://jf.example.com:8920/media", "", "", "user", "password"), func(req *http.Request) (*http.Response, error) {
				t.Fatalf("unexpected authentication for unrelated source: %s", req.URL)
				return nil, nil
			})
			got, err := c.ResolveSource(tt.url)
			if err != nil || got != tt.url {
				t.Fatalf("ResolveSource() = (%q, %v), want unchanged %q", got, err, tt.url)
			}
		})
	}
}

func TestReportScrobble(t *testing.T) {
	c := NewJellyfinClient("https://jf.example.com", "tok", "user-1", "", "")
	call := 0
	mock(c, func(req *http.Request) (*http.Response, error) {
		call++
		switch call {
		case 1:
			if req.URL.Path != "/Sessions/Playing/Progress" {
				t.Fatalf("progress path = %s", req.URL.Path)
			}
		case 2:
			if req.URL.Path != "/Sessions/Playing/Stopped" {
				t.Fatalf("stopped path = %s", req.URL.Path)
			}
			var payload playbackStopInfo
			if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
				t.Fatalf("decode stop payload: %v", err)
			}
			if payload.ItemID != "track-1" || payload.PositionTicks != 42*time.Second.Nanoseconds()/100 || payload.Failed {
				t.Fatalf("stop payload = %+v", payload)
			}
		default:
			t.Fatalf("unexpected extra call %d", call)
		}
		return noContentResponse(), nil
	})
	track := playlist.Track{ProviderMeta: map[string]string{provider.MetaJellyfinID: "track-1"}}
	if err := c.ReportScrobble(track, 42*time.Second, true); err != nil {
		t.Fatalf("ReportScrobble() error: %v", err)
	}
	if call != 2 {
		t.Fatalf("call count = %d, want 2", call)
	}
}

func TestIsStreamURL(t *testing.T) {
	if !IsStreamURL("https://x/Items/abc/Download?api_key=z") {
		t.Fatal("download URL should be a stream URL")
	}
	if IsStreamURL("https://x/Items/abc") {
		t.Fatal("non-download URL should not be a stream URL")
	}
}

// TestGetReportsOversizedResponse verifies that a response body over the read
// limit fails with the size error instead of a truncated JSON error.
func TestGetReportsOversizedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A valid JSON document with padding that crosses the limit.
		io.WriteString(w, `{"Items":[],"Pad":"`)
		io.Copy(w, io.LimitReader(zeroReader{}, maxResponseBody))
		io.WriteString(w, `"}`)
	}))
	defer srv.Close()

	c := NewJellyfinClient(srv.URL, "tok", "user-1", "", "")
	_, err := c.AlbumsByLibrary("lib-1")
	if !errors.Is(err, httpclient.ErrTooLarge) {
		t.Fatalf("AlbumsByLibrary() error = %v, want httpclient.ErrTooLarge", err)
	}
	if !strings.Contains(err.Error(), "jellyfin: /Items") {
		t.Fatalf("error %q does not name the dialect and path", err)
	}
}

// zeroReader returns an endless stream of ASCII zero digits.
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = '0'
	}
	return len(p), nil
}

// TestAlbumsByLibraryPages verifies that AlbumsByLibrary walks the library in
// pages of albumPageSize and stops after the first short page.
func TestAlbumsByLibraryPages(t *testing.T) {
	const total = 2*albumPageSize + 7
	for _, tc := range []struct {
		name      string
		newClient func(baseURL string) *Client
	}{
		{"jellyfin", func(u string) *Client { return NewJellyfinClient(u, "tok", "user-1", "", "") }},
		{"emby", func(u string) *Client { return NewEmbyClient(u, "tok", "user-1", "", "") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var starts []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if r.URL.Path != "/Items" || q.Get("parentId") != "lib-1" || q.Get("includeItemTypes") != "MusicAlbum" {
					t.Errorf("unexpected request %s?%s", r.URL.Path, r.URL.RawQuery)
				}
				if got := q.Get("limit"); got != strconv.Itoa(albumPageSize) {
					t.Errorf("limit = %q, want %d", got, albumPageSize)
				}
				starts = append(starts, q.Get("startIndex"))
				start, _ := strconv.Atoi(q.Get("startIndex"))
				end := min(start+albumPageSize, total)
				resp := itemsResponseDTO{}
				for i := start; i < end; i++ {
					resp.Items = append(resp.Items, itemDTO{ID: "album-" + strconv.Itoa(i), Name: "Album", AlbumArtist: "Artist"})
				}
				json.NewEncoder(w).Encode(resp)
			}))
			defer srv.Close()

			albums, err := tc.newClient(srv.URL).AlbumsByLibrary("lib-1")
			if err != nil {
				t.Fatalf("AlbumsByLibrary() error: %v", err)
			}
			if len(albums) != total {
				t.Fatalf("got %d albums, want %d", len(albums), total)
			}
			for i, a := range albums {
				if want := "album-" + strconv.Itoa(i); a.ID != want {
					t.Fatalf("albums[%d].ID = %q, want %q", i, a.ID, want)
				}
			}
			wantStarts := []string{"0", strconv.Itoa(albumPageSize), strconv.Itoa(2 * albumPageSize)}
			if !slices.Equal(starts, wantStarts) {
				t.Fatalf("startIndex values = %v, want %v", starts, wantStarts)
			}
		})
	}
}

// TestAlbumsByLibraryStopsWhenServerIgnoresPaging verifies that
// AlbumsByLibrary stops paging when a server ignores limit or startIndex.
func TestAlbumsByLibraryStopsWhenServerIgnoresPaging(t *testing.T) {
	tests := []struct {
		name string
		// pageLen is the number of albums the server sends on every
		// request. Each response starts at album-0.
		pageLen      int
		wantAlbums   int
		wantRequests int
		wantErr      string
	}{
		{
			name:         "server ignores limit",
			pageLen:      albumPageSize + 1,
			wantAlbums:   albumPageSize + 1,
			wantRequests: 1,
		},
		{
			name:         "server ignores startIndex",
			pageLen:      albumPageSize,
			wantRequests: 2,
			wantErr:      "jellyfin: /Items: server ignored startIndex",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requests := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				resp := itemsResponseDTO{}
				for i := range tt.pageLen {
					resp.Items = append(resp.Items, itemDTO{ID: "album-" + strconv.Itoa(i)})
				}
				json.NewEncoder(w).Encode(resp)
			}))
			defer srv.Close()

			albums, err := NewJellyfinClient(srv.URL, "tok", "user-1", "", "").AlbumsByLibrary("lib-1")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("AlbumsByLibrary() error = %v, want %q", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatalf("AlbumsByLibrary() error: %v", err)
			}
			if len(albums) != tt.wantAlbums || requests != tt.wantRequests {
				t.Fatalf("got %d albums in %d requests, want %d albums in %d requests", len(albums), requests, tt.wantAlbums, tt.wantRequests)
			}
		})
	}
}

// TestUserIDFromUsersList verifies how both dialects pick a user from the
// /Users listing after /Users/Me rejects a server-level API key.
func TestUserIDFromUsersList(t *testing.T) {
	tests := []struct {
		name    string
		user    string
		users   string
		status  int
		want    string
		wantErr string
	}{
		{name: "configured user", user: "BOB", users: `[{"Id":"user-1","Name":"Alice"},{"Id":"user-2","Name":"Bob"}]`, want: "user-2"},
		{name: "first user without a configured name", users: `[{"Id":"user-1","Name":"Alice"},{"Id":"user-2","Name":"Bob"}]`, want: "user-1"},
		{name: "configured user missing", user: "carol", users: `[{"Id":"user-1","Name":"Alice"}]`, wantErr: `user "carol" not found`},
		{name: "empty listing", users: `[]`, wantErr: "could not discover user id"},
		{name: "listing rejected", status: http.StatusUnauthorized, wantErr: "could not discover user id (set user_id in config)"},
	}
	for _, d := range providerDialects {
		for _, tt := range tests {
			t.Run(d.name+"/"+tt.name, func(t *testing.T) {
				c := mock(d.newClient("https://media.example.com", "tok", "", tt.user, ""), func(req *http.Request) (*http.Response, error) {
					switch req.URL.Path {
					case "/Users/Me":
						return &http.Response{StatusCode: 400, Status: "400 Bad Request", Body: io.NopCloser(bytes.NewBuffer(nil))}, nil
					case "/Users":
						if tt.status != 0 {
							return &http.Response{StatusCode: tt.status, Status: http.StatusText(tt.status), Body: io.NopCloser(bytes.NewBuffer(nil))}, nil
						}
						return jsonResponse(tt.users), nil
					default:
						t.Fatalf("unexpected path %s", req.URL.Path)
						return nil, nil
					}
				})
				got, err := c.UserID()
				if tt.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.HasPrefix(err.Error(), d.name+": ") {
						t.Fatalf("UserID() = (%q, %v), want an error with prefix %q that contains %q", got, err, d.name+": ", tt.wantErr)
					}
					return
				}
				if err != nil || got != tt.want {
					t.Fatalf("UserID() = (%q, %v), want %q", got, err, tt.want)
				}
				if again, _ := c.UserID(); again != tt.want {
					t.Fatalf("second UserID() = %q, want the stored id %q", again, tt.want)
				}
			})
		}
	}
}

// TestDefaultClientSendsUserAgent verifies that the default HTTP client sends
// the cliamp User-Agent on the auth, GET and POST paths of both dialects.
func TestDefaultClientSendsUserAgent(t *testing.T) {
	for _, tc := range []struct {
		name      string
		newClient func(baseURL string) *Client
	}{
		{"jellyfin", func(u string) *Client { return NewJellyfinClient(u, "", "", "user", "pw") }},
		{"emby", func(u string) *Client { return NewEmbyClient(u, "", "", "user", "pw") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			agents := map[string]string{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				agents[r.Method+" "+r.URL.Path] = r.UserAgent()
				mu.Unlock()
				if r.URL.Path == "/Users/AuthenticateByName" {
					io.WriteString(w, `{"AccessToken":"tok","User":{"Id":"user-1"}}`)
					return
				}
				io.WriteString(w, `{}`)
			}))
			defer srv.Close()

			c := tc.newClient(srv.URL)
			if err := c.Ping(); err != nil {
				t.Fatalf("Ping() error: %v", err)
			}
			if err := c.ReportNowPlaying(playlist.Track{}, 0, false); err != nil {
				t.Fatalf("ReportNowPlaying() error: %v", err)
			}

			mu.Lock()
			defer mu.Unlock()
			for _, req := range []string{"POST /Users/AuthenticateByName", "POST /Sessions/Playing"} {
				if _, ok := agents[req]; !ok {
					t.Errorf("server got no %s request, got %v", req, agents)
				}
			}
			if len(agents) != 3 {
				t.Errorf("server got %d distinct requests, want auth, ping and report: %v", len(agents), agents)
			}
			for req, ua := range agents {
				if ua != httpclient.UserAgent {
					t.Errorf("%s User-Agent = %q, want %q", req, ua, httpclient.UserAgent)
				}
			}
		})
	}
}

// TestDialErrorGetsNetdiagHint verifies that the auth, GET and POST paths of
// both dialects pass a dial failure through netdiag.Explain. On macOS the error
// then carries the Local Network hint. On other systems it stays the same.
func TestDialErrorGetsNetdiagHint(t *testing.T) {
	dialErr := &net.OpError{
		Op:   "dial",
		Net:  "tcp",
		Addr: &net.TCPAddr{IP: net.ParseIP("192.168.1.20"), Port: 8096},
		Err:  os.NewSyscallError("connect", syscall.EHOSTUNREACH),
	}
	want := netdiag.Explain(dialErr).Error()

	dialects := []struct {
		name      string
		newClient func(baseURL, token, userID, user, password string) *Client
	}{
		{"jellyfin", NewJellyfinClient},
		{"emby", NewEmbyClient},
	}
	calls := []struct {
		name  string
		token string
		call  func(*Client) error
	}{
		{"auth", "", (*Client).Ping},
		{"get", "tok", (*Client).Ping},
		{"post", "tok", func(c *Client) error { return c.ReportNowPlaying(playlist.Track{}, 0, false) }},
	}
	for _, d := range dialects {
		for _, tc := range calls {
			t.Run(d.name+"/"+tc.name, func(t *testing.T) {
				c := mock(d.newClient("http://192.168.1.20:8096", tc.token, "user-1", "user", "pw"), func(*http.Request) (*http.Response, error) {
					return nil, dialErr
				})
				err := tc.call(c)
				if !errors.Is(err, syscall.EHOSTUNREACH) {
					t.Fatalf("error = %v, want the dial error in the chain", err)
				}
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to contain %q", err, want)
				}
			})
		}
	}
}

// TestReportProgress checks the interim report of both dialects. The server
// behavior is assumed: it accepts a POST to /Sessions/Playing/Progress with
// the item ID, the position and IsPaused false.
func TestReportProgress(t *testing.T) {
	for _, d := range providerDialects {
		t.Run(d.name, func(t *testing.T) {
			calls := 0
			c := mock(d.newClient("https://media.example.com", "tok", "user-1", "", ""), func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != http.MethodPost || req.URL.Path != "/Sessions/Playing/Progress" {
					t.Fatalf("request = %s %s", req.Method, req.URL.Path)
				}
				var payload playbackInfo
				if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
					t.Fatalf("decode payload: %v", err)
				}
				if payload.ItemID != "track-1" || payload.IsPaused || payload.PositionTicks != 30*time.Second.Nanoseconds()/100 {
					t.Fatalf("payload = %+v", payload)
				}
				return noContentResponse(), nil
			})
			track := playlist.Track{ProviderMeta: map[string]string{d.metaKey: "track-1"}}
			if err := NewProvider(c, d.name).ReportProgress(track, 30*time.Second); err != nil {
				t.Fatalf("ReportProgress() error: %v", err)
			}
			if calls != 1 {
				t.Fatalf("calls = %d, want 1", calls)
			}
		})
	}
}

// TestReportProgressRefused checks that a refused report returns an error
// that names the path and the status and does not contain the token.
func TestReportProgressRefused(t *testing.T) {
	for _, d := range providerDialects {
		t.Run(d.name, func(t *testing.T) {
			c := mock(d.newClient("https://media.example.com", "secret-token", "user-1", "", ""), func(req *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusForbidden, Status: "403 Forbidden", Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
			})
			track := playlist.Track{ProviderMeta: map[string]string{d.metaKey: "track-1"}}
			err := c.ReportProgress(track, time.Second)
			if err == nil {
				t.Fatal("ReportProgress() error = nil, want a refusal")
			}
			if !strings.Contains(err.Error(), "/Sessions/Playing/Progress") || strings.Contains(err.Error(), "secret-token") {
				t.Fatalf("error = %q", err)
			}
		})
	}
}
