package spotify

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bjarneo/cliamp/playlist"
)

// stubSpotifyAPI serves each request path from routes and fails on others.
func stubSpotifyAPI(clientID string, routes map[string]func(*http.Request) *http.Response) *SpotifyProvider {
	return New(stubSession(routeTransport(routes)), clientID, 320)
}

// routeTransport serves each request path from routes and fails on others.
func routeTransport(routes map[string]func(*http.Request) *http.Response) roundTripFunc {
	return roundTripFunc(func(req *http.Request) (*http.Response, error) {
		route, ok := routes[req.URL.Path]
		if !ok {
			return nil, fmt.Errorf("unexpected Spotify API path %q", req.URL.Path)
		}
		resp := route(req)
		resp.Request = req
		if resp.Header == nil {
			resp.Header = make(http.Header)
		}
		return resp, nil
	})
}

func apiResponse(status int, body string) func(*http.Request) *http.Response {
	return func(*http.Request) *http.Response {
		return &http.Response{
			StatusCode: status,
			Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
			Body:       io.NopCloser(strings.NewReader(body)),
		}
	}
}

func TestNewAPIErrorReadsSpotifyMessage(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "web api error", body: `{"error":{"status":403,"message":"Forbidden"}}`, want: "http status 403: Forbidden"},
		{name: "oauth error", body: `{"error":"invalid_client","error_description":"Invalid client"}`, want: "http status 403: Invalid client"},
		{name: "plain string error", body: `{"error":"quota"}`, want: "http status 403: quota"},
		{name: "not json", body: "upstream down", want: "http status 403: upstream down"},
		{name: "empty body", body: "", want: "http status 403: Forbidden"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := newAPIError(http.StatusForbidden, []byte(tt.body)).Error(); got != tt.want {
				t.Fatalf("Error() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAPIErrorMatchesNotFound(t *testing.T) {
	for status, want := range map[int]bool{http.StatusNotFound: true, http.StatusForbidden: false, http.StatusBadGateway: false} {
		err := fmt.Errorf("spotify: album: %w", newAPIError(status, nil))
		if got := errors.Is(err, playlist.ErrNotFound); got != want {
			t.Errorf("errors.Is(%v, playlist.ErrNotFound) = %v, want %v", err, got, want)
		}
	}
}

func TestWebAPIReportsLongRetryAfterWithoutWaiting(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		clientID string
		wantHint string
	}{
		{name: "built-in client", clientID: DefaultClientID, wantHint: "set client_id in [spotify]"},
		{name: "own client", clientID: "own", wantHint: "try again later"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := stubSpotifyAPI(tt.clientID, map[string]func(*http.Request) *http.Response{
				"/v1/me": func(*http.Request) *http.Response {
					resp := apiResponse(http.StatusTooManyRequests, "")(nil)
					resp.Header = http.Header{"Retry-After": {"86400"}}
					return resp
				},
			})

			start := time.Now()
			_, err := p.webAPI(context.Background(), "GET", "/v1/me", nil)
			if err == nil {
				t.Fatal("webAPI() error = nil, want rate-limit error")
			}
			if elapsed := time.Since(start); elapsed > time.Second {
				t.Fatalf("webAPI() waited %v, want an immediate error", elapsed)
			}
			for _, want := range []string{"rate-limited on /v1/me", "24h0m0s", tt.wantHint} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %q, want it to contain %q", err, want)
				}
			}
			if strings.Contains(err.Error(), "re-authenticat") {
				t.Fatalf("error = %q, want no advice to sign in again", err)
			}
		})
	}
}

// TestWebAPIUnauthorizedAsksForSignIn checks that a rejected access token
// asks for sign-in, and that the error still carries the API status.
func TestWebAPIUnauthorizedAsksForSignIn(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		status   int
		wantAuth bool
	}{
		{name: "401 asks for sign-in", status: http.StatusUnauthorized, wantAuth: true},
		{name: "403 does not", status: http.StatusForbidden},
		{name: "500 does not", status: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The retries of the 500 wait in the time of the bubble.
			synctest.Test(t, func(t *testing.T) {
				p := stubSpotifyAPI("own", map[string]func(*http.Request) *http.Response{
					"/v1/me/tracks": apiResponse(tt.status, `{"error":{"status":0,"message":"rejected"}}`),
				})

				_, err := p.Playlists()
				if err == nil {
					t.Fatal("Playlists() error = nil, want an error")
				}
				if got := errors.Is(err, playlist.ErrNeedsAuth); got != tt.wantAuth {
					t.Errorf("errors.Is(%v, ErrNeedsAuth) = %v, want %v", err, got, tt.wantAuth)
				}
				if !hasStatus(err, tt.status) {
					t.Errorf("error = %v, want it to wrap status %d", err, tt.status)
				}
			})
		})
	}
}

// Spotify answers some requests with a server error that is gone at the next
// try. Only a request without a second effect may repeat.
func TestWebAPIRetriesServerErrors(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		status     int
		retryAfter string
		failures   int           // answers with status before the 200
		deadline   time.Duration // of the request, 0 for none
		wantCalls  int
		wantWait   time.Duration
		wantStatus int // status of the error, 0 for no error
	}{
		{name: "500", status: 500, failures: 1, wantCalls: 2, wantWait: time.Second},
		{name: "502", status: 502, failures: 1, wantCalls: 2, wantWait: time.Second},
		{name: "503", status: 503, failures: 1, wantCalls: 2, wantWait: time.Second},
		{name: "504", status: 504, failures: 1, wantCalls: 2, wantWait: time.Second},
		{name: "third retry works", status: 503, failures: 3, wantCalls: 4, wantWait: 7 * time.Second},
		{name: "third retry fails", status: 503, failures: 4, wantCalls: 4, wantWait: 7 * time.Second, wantStatus: 503},
		{name: "Retry-After", status: 503, retryAfter: "5", failures: 1, wantCalls: 2, wantWait: 5 * time.Second},
		{name: "long Retry-After", status: 503, retryAfter: "3600", failures: 1, wantCalls: 1, wantStatus: 503},
		{name: "no time for a retry", status: 503, failures: 9, deadline: 2 * time.Second, wantCalls: 2, wantWait: time.Second, wantStatus: 503},
		{name: "write request", method: "POST", status: 503, failures: 1, wantCalls: 1, wantStatus: 503},
		{name: "other status", status: 501, failures: 1, wantCalls: 1, wantStatus: 501},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				p := stubSpotifyAPI("own", map[string]func(*http.Request) *http.Response{
					"/v1/me": func(*http.Request) *http.Response {
						if calls++; calls > tt.failures {
							return apiResponse(http.StatusOK, `{}`)(nil)
						}
						resp := apiResponse(tt.status, "")(nil)
						resp.Header = http.Header{"Retry-After": {tt.retryAfter}}
						return resp
					},
				})
				ctx := t.Context()
				if tt.deadline > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, tt.deadline)
					defer cancel()
				}
				start := time.Now()
				_, err := p.webAPI(ctx, cmp.Or(tt.method, http.MethodGet), "/v1/me", nil)
				if tt.wantStatus == 0 && err != nil || tt.wantStatus != 0 && !hasStatus(err, tt.wantStatus) {
					t.Errorf("error = %v, want status %d", err, tt.wantStatus)
				}
				if calls != tt.wantCalls {
					t.Errorf("sent %d requests, want %d", calls, tt.wantCalls)
				}
				if got := time.Since(start); got != tt.wantWait {
					t.Errorf("waited %v, want %v", got, tt.wantWait)
				}
			})
		})
	}
}

// One server error on each request must not drop the playlists.
func TestPlaylistsSurviveServerErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		routes := playlistRoutes(apiResponse(http.StatusOK, `{"total":1,"items":[{"album":{"id":"a1","name":"Album"}}]}`))
		for path, answer := range routes {
			failed := false
			routes[path] = func(req *http.Request) *http.Response {
				if !failed {
					failed = true
					return apiResponse(http.StatusServiceUnavailable, "")(req)
				}
				return answer(req)
			}
		}

		p := stubSpotifyAPI("own", routes)
		lists, err := p.Playlists()
		if err != nil || len(lists) != 5 {
			t.Errorf("Playlists() = %d entries, %v, want Your Music, 3 playlists and 1 album", len(lists), err)
		}
	})
}

func TestTracksExplainsForbiddenPlaylist(t *testing.T) {
	t.Parallel()
	p := stubSpotifyAPI("own", map[string]func(*http.Request) *http.Response{
		"/v1/playlists/other/items": apiResponse(http.StatusForbidden, `{"error":{"status":403,"message":"Forbidden"}}`),
	})

	_, err := p.Tracks("other")
	if err == nil {
		t.Fatal("Tracks() error = nil, want 403")
	}
	if !strings.Contains(err.Error(), "does not let this app read the playlist") || !hasStatus(err, http.StatusForbidden) {
		t.Fatalf("error = %q, want an explanation that wraps the 403", err)
	}
}

func playlistRoutes(albums func(*http.Request) *http.Response) map[string]func(*http.Request) *http.Response {
	return map[string]func(*http.Request) *http.Response{
		"/v1/me":        apiResponse(http.StatusOK, `{"id":"me"}`),
		"/v1/me/tracks": apiResponse(http.StatusOK, `{"total":3}`),
		"/v1/me/playlists": apiResponse(http.StatusOK, `{"total":3,"items":[
			{"id":"mine","name":"Mine","owner":{"id":"me"}},
			{"id":"shared","name":"Shared","collaborative":true,"owner":{"id":"friend"}},
			{"id":"followed","name":"Followed","owner":{"id":"friend"}}
		]}`),
		"/v1/me/albums": albums,
	}
}

func TestPlaylistsKeepsPlaylistsWhenSavedAlbumsFail(t *testing.T) {
	t.Parallel()
	// Each load sends the album request and its 3 retries. They wait in the
	// time of the bubble.
	const callsPerLoad = 4
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		p := stubSpotifyAPI("own", playlistRoutes(func(req *http.Request) *http.Response {
			calls++
			return apiResponse(http.StatusInternalServerError, `{"error":{"status":500,"message":"Server error"}}`)(req)
		}))

		lists, err := p.Playlists()
		if err == nil {
			t.Fatal("Playlists() error = nil, want the saved-albums error")
		}
		if len(lists) != 4 {
			t.Fatalf("Playlists() returned %d entries, want Your Music and 3 playlists", len(lists))
		}
		if _, err := p.Playlists(); err == nil || calls != 2*callsPerLoad {
			t.Fatalf("second Playlists(): err = %v, album calls = %d, want no cached partial list", err, calls)
		}
	})
}

func TestCanAddToPlaylistAcceptsOwnedAndCollaborative(t *testing.T) {
	t.Parallel()
	p := stubSpotifyAPI("own", playlistRoutes(apiResponse(http.StatusOK, `{"total":1,"items":[
		{"album":{"id":"a1","name":"Album","total_tracks":3}}
	]}`)))

	lists, err := p.Playlists()
	if err != nil {
		t.Fatalf("Playlists() error = %v", err)
	}
	want := map[string]bool{
		savedTracksPlaylistID:     false,
		"mine":                    true,
		"shared":                  true,
		"followed":                false,
		savedAlbumIDPrefix + "a1": false,
	}
	if len(lists) != len(want) {
		t.Fatalf("Playlists() returned %d entries, want %d", len(lists), len(want))
	}
	for _, pl := range lists {
		if got := p.CanAddToPlaylist(pl); got != want[pl.ID] {
			t.Errorf("CanAddToPlaylist(%q) = %v, want %v", pl.ID, got, want[pl.ID])
		}
	}
}

// Without the user ID no playlist counts as the user's own. The next load of
// the list must ask for the ID again.
func TestPlaylistsAsksForUserIDAgain(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		reload func(p *SpotifyProvider)
	}{
		{"Refresh", (*SpotifyProvider).Refresh},
		{"cached list expires", func(*SpotifyProvider) { time.Sleep(playlistListCacheTTL) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				routes := playlistRoutes(apiResponse(http.StatusOK, `{"total":0,"items":[]}`))
				profile, calls := routes["/v1/me"], 0
				routes["/v1/me"] = func(req *http.Request) *http.Response {
					if calls++; calls == 1 {
						return apiResponse(http.StatusForbidden, "")(req)
					}
					return profile(req)
				}
				p := stubSpotifyAPI("own", routes)
				check := func(load, wantSection string, wantAdd bool) {
					t.Helper()
					lists, err := p.Playlists()
					if err != nil {
						t.Fatalf("%s: %v", load, err)
					}
					for _, pl := range lists {
						if pl.ID == "mine" && pl.Section != wantSection {
							t.Errorf("%s: own playlist is in %q, want %q", load, pl.Section, wantSection)
						}
						if pl.ID == "followed" && p.CanAddToPlaylist(pl) != wantAdd {
							t.Errorf("%s: CanAddToPlaylist() of a followed playlist = %v, want %v", load, !wantAdd, wantAdd)
						}
					}
				}

				check("load without the user ID", "Followed playlists", true)
				tt.reload(p)
				check("second load", "Your playlists", false)
				tt.reload(p)
				check("third load", "Your playlists", false)
				if calls != 2 {
					t.Errorf("sent %d profile requests, want 2", calls)
				}
			})
		})
	}
}

func TestRefreshDropsCachedLists(t *testing.T) {
	p := New(nil, "own", 320)
	p.listCache = []playlist.PlaylistInfo{{ID: "stale"}}
	p.listCacheAt = time.Now()
	p.trackCache["mine"] = &playlistCache{snapshotID: "s1", tracks: []playlist.Track{{Path: "spotify:track:1"}}}
	p.writable["mine"] = true

	p.Refresh()

	if p.listCache != nil || len(p.trackCache) != 0 || len(p.writable) != 0 {
		t.Fatalf("after Refresh: listCache = %v, trackCache = %v, writable = %v, want all empty", p.listCache, p.trackCache, p.writable)
	}
}

// The next session can belong to a different account.
func TestSessionResetDropsCachedLists(t *testing.T) {
	p := New(nil, "own", 320)
	p.listCache = []playlist.PlaylistInfo{{ID: "mine"}}
	p.trackCache[savedTracksPlaylistID] = &playlistCache{tracks: []playlist.Track{{Path: "spotify:track:1"}}}
	p.writable["mine"] = true

	p.mu.Lock()
	p.resetSessionScopedStateLocked()
	p.mu.Unlock()

	if p.listCache != nil || len(p.trackCache) != 0 || p.CanAddToPlaylist(playlist.PlaylistInfo{ID: "mine"}) {
		t.Fatalf("after reset: listCache = %v, trackCache = %v, writable = %v, want all empty", p.listCache, p.trackCache, p.writable)
	}
}

func TestRefreshAndResetClearPending(t *testing.T) {
	t.Run("Refresh clears pending", func(t *testing.T) {
		p := New(nil, "own", 320)
		p.pending["pl1"] = &pendingTracks{want: 50, total: 100}
		p.Refresh()
		if len(p.pending) != 0 {
			t.Fatalf("pending after Refresh = %v, want empty", p.pending)
		}
	})
	t.Run("resetSessionScopedStateLocked clears pending", func(t *testing.T) {
		p := New(nil, "own", 320)
		p.pending["pl1"] = &pendingTracks{want: 50, total: 100}
		p.mu.Lock()
		p.resetSessionScopedStateLocked()
		p.mu.Unlock()
		if len(p.pending) != 0 {
			t.Fatalf("pending after reset = %v, want empty", p.pending)
		}
	})
}

func TestWebAPIClampsOverflowingRetryAfter(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		value string
	}{
		{name: "overflows time.Duration", value: "9223372037"},
		{name: "overflows int64", value: "99999999999999999999999999"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := stubSpotifyAPI("own", map[string]func(*http.Request) *http.Response{
				"/v1/me": func(*http.Request) *http.Response {
					resp := apiResponse(http.StatusTooManyRequests, "")(nil)
					resp.Header = http.Header{"Retry-After": {tt.value}}
					return resp
				},
			})
			start := time.Now()
			_, err := p.webAPI(context.Background(), "GET", "/v1/me", nil)
			if err == nil {
				t.Fatal("webAPI() error = nil, want rate-limit error")
			}
			if elapsed := time.Since(start); elapsed > time.Second {
				t.Fatalf("webAPI() waited %v, want immediate error", elapsed)
			}
			if !strings.Contains(err.Error(), "24h0m0s") {
				t.Fatalf("error = %q, want clamped 24h0m0s", err)
			}
		})
	}
}

func TestPlaylistIDEscaping(t *testing.T) {
	t.Parallel()
	const maliciousID = "a/b?x=1#frag"
	const escapedID = "a%2Fb%3Fx=1%23frag"

	var gotRawPaths []string
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		gotRawPaths = append(gotRawPaths, req.URL.EscapedPath())
		resp := apiResponse(http.StatusOK, `{"items":[],"total":0,"snapshot_id":"snap1"}`)(req)
		resp.Request = req
		resp.Header = make(http.Header)
		return resp, nil
	})
	p := New(stubSession(rt), "own", 320)

	if _, err := p.Tracks(maliciousID); err != nil {
		t.Fatalf("Tracks() error = %v", err)
	}
	if _, err := p.playlistSnapshot(context.Background(), maliciousID); err != nil {
		t.Fatalf("playlistSnapshot() error = %v", err)
	}
	if err := p.AddTrackToPlaylist(context.Background(), maliciousID, playlist.Track{Path: "spotify:track:1"}); err != nil {
		t.Fatalf("AddTrackToPlaylist() error = %v", err)
	}

	want := []string{
		"/v1/playlists/" + escapedID, // Tracks reads the snapshot_id first
		"/v1/playlists/" + escapedID + "/items",
		"/v1/playlists/" + escapedID,
		"/v1/playlists/" + escapedID + "/items",
	}
	if len(gotRawPaths) != len(want) {
		t.Fatalf("got paths %v, want %v", gotRawPaths, want)
	}
	for i := range want {
		if gotRawPaths[i] != want[i] {
			t.Errorf("request %d EscapedPath = %q, want %q", i, gotRawPaths[i], want[i])
		}
	}
}

func TestIsInvalidLimitNeedsBadRequest(t *testing.T) {
	if !isInvalidLimit(fmt.Errorf("page: %w", newAPIError(http.StatusBadRequest, []byte(`{"error":{"message":"Invalid limit"}}`)))) {
		t.Fatal("isInvalidLimit() = false for 400 Invalid limit")
	}
	if isInvalidLimit(newAPIError(http.StatusForbidden, []byte(`{"error":{"message":"Invalid limit"}}`))) {
		t.Fatal("isInvalidLimit() = true for a 403")
	}
	if isInvalidLimit(errors.New("400 Invalid limit")) {
		t.Fatal("isInvalidLimit() = true for a plain error")
	}
}
