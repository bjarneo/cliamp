package embyapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/playlist"
)

// sessionServer answers with the session rule of Jellyfin 10.9 and later: a
// password sign-in ends the older session of the same device ID.
type sessionServer struct {
	mu       sync.Mutex
	sessions map[string]string // device ID to token
	signIns  int
	devices  []string // device ID of each request
	requests []string // method, path and body of each request

	password     string          // "" accepts every password
	signInStatus int             // answers each sign-in with this status when set
	refused      *sync.WaitGroup // holds each 401 until all these requests arrived
}

// endSessions removes every session, as an administrator does.
func (s *sessionServer) endSessions() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.sessions)
}

func (s *sessionServer) signInCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.signIns
}

var deviceIDPattern = regexp.MustCompile(`DeviceId="([^"]*)"`)

func statusResponse(code int) *http.Response {
	return &http.Response{
		StatusCode: code,
		Status:     fmt.Sprintf("%d %s", code, http.StatusText(code)),
		Body:       io.NopCloser(strings.NewReader("")),
	}
}

func (s *sessionServer) serve(req *http.Request) (*http.Response, error) {
	resp, err := s.answer(req)
	if s.refused != nil && err == nil && resp.StatusCode == http.StatusUnauthorized {
		s.refused.Done()
		s.refused.Wait()
	}
	return resp, err
}

func (s *sessionServer) answer(req *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	device := deviceIDPattern.FindStringSubmatch(req.Header.Get("Authorization"))
	if device == nil {
		return statusResponse(http.StatusBadRequest), nil
	}
	s.devices = append(s.devices, device[1])
	var body []byte
	if req.Body != nil {
		var err error
		if body, err = io.ReadAll(req.Body); err != nil {
			return nil, err
		}
	}
	s.requests = append(s.requests, strings.TrimSpace(req.Method+" "+req.URL.Path+" "+string(body)))
	if req.URL.Path == "/Users/AuthenticateByName" {
		s.signIns++
		if s.signInStatus != 0 {
			return statusResponse(s.signInStatus), nil
		}
		var credentials struct{ Pw string }
		if err := json.Unmarshal(body, &credentials); err != nil {
			return nil, err
		}
		if s.password != "" && s.password != credentials.Pw {
			return statusResponse(http.StatusUnauthorized), nil
		}
		token := fmt.Sprintf("session-%d", s.signIns)
		if s.sessions == nil {
			s.sessions = make(map[string]string)
		}
		s.sessions[device[1]] = token
		return jsonResponse(fmt.Sprintf(`{"User":{"Id":"user-1"},"AccessToken":%q}`, token)), nil
	}
	if token := req.Header.Get("X-Emby-Token"); token == "" || s.sessions[device[1]] != token {
		return statusResponse(http.StatusUnauthorized), nil
	}
	if req.Method == http.MethodPost {
		return noContentResponse(), nil
	}
	return jsonResponse(`{"Items":[]}`), nil
}

var passwordClients = []struct {
	name string
	new  func(baseURL, token, userID, user, password string) *Client
}{
	{"jellyfin", NewJellyfinClient},
	{"emby", NewEmbyClient},
}

func TestSignInKeepsTheSessionOfAnotherComputer(t *testing.T) {
	for _, tt := range passwordClients {
		t.Run(tt.name, func(t *testing.T) {
			var srv sessionServer
			computer := func() *Client {
				t.Setenv("HOME", t.TempDir())
				c := mock(tt.new("https://media.example.com", "", "", "alice", "pw"), srv.serve)
				if _, err := c.Search("song", 1); err != nil {
					t.Fatalf("Search() after the sign-in: %v", err)
				}
				return c
			}
			first := computer()
			computer()
			if _, err := first.Search("song", 1); err != nil {
				t.Fatalf("Search() on the first computer after the second one signed in: %v", err)
			}
			if srv.signIns != 2 {
				t.Errorf("sign-ins = %d, want 1 for each computer", srv.signIns)
			}
		})
	}
}

// Each client of one installation sends the same device ID with each request,
// so the server lists one device.
func TestDeviceIDIsTheSameForEachRequest(t *testing.T) {
	home := t.TempDir()
	notADir := filepath.Join(home, "file")
	if err := os.WriteFile(notADir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name    string
		home    string
		clients int
	}{
		{name: "saved ID", home: home, clients: 2},
		{name: "ID that cannot be saved", home: notADir, clients: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", tt.home)
			var srv sessionServer
			for range tt.clients {
				c := mock(NewJellyfinClient("https://media.example.com", "", "", "alice", "pw"), srv.serve)
				if _, err := c.Search("song", 1); err != nil {
					t.Fatalf("Search() error: %v", err)
				}
			}
			for _, id := range srv.devices {
				if id == "" || id == "cliamp" || id != srv.devices[0] {
					t.Fatalf("device IDs = %q, want one random ID", srv.devices)
				}
			}
		})
	}
}

// A client that sends no request creates no file.
func TestNewClientWritesNoDeviceID(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	c := NewJellyfinClient("https://media.example.com", "token", "user-1", "", "")
	c.StreamURL("track-1")
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("home directory = %v, want it empty", entries)
	}
}

// After the server ended the session, each kind of request signs in again 1
// time and succeeds. The repeated request sends the same body.
func TestEndedSessionSignsInAgain(t *testing.T) {
	calls := []struct {
		name string
		want string // the repeated request
		call func(*Client) error
	}{
		{"ping", "GET", (*Client).Ping},
		{"library", "GET /Users/user-1/Views", func(c *Client) error { _, err := c.MusicLibraries(); return err }},
		{"search", "GET /Items", func(c *Client) error { _, err := c.Search("song", 1); return err }},
		{"report", "POST /Sessions/Playing {", func(c *Client) error { return c.ReportNowPlaying(playlist.Track{}, time.Second, true) }},
		{"progress", "POST /Sessions/Playing/Progress {", func(c *Client) error { return c.ReportProgress(playlist.Track{}, time.Second) }},
	}
	for _, tt := range passwordClients {
		for _, tc := range calls {
			t.Run(tt.name+"/"+tc.name, func(t *testing.T) {
				var srv sessionServer
				c := mock(tt.new("https://media.example.com", "", "", "alice", "pw"), srv.serve)
				if err := c.ensureAuth(); err != nil {
					t.Fatal(err)
				}
				srv.endSessions()
				if err := tc.call(c); err != nil {
					t.Fatalf("request after the server ended the session: %v", err)
				}
				if len(srv.requests) != 4 || srv.signIns != 2 {
					t.Fatalf("requests = %q, want sign-in, refused request, sign-in, repeated request", srv.requests)
				}
				if got := srv.requests[3]; got != srv.requests[1] || !strings.HasPrefix(got, tc.want) {
					t.Fatalf("repeated request = %q, want %q again", got, srv.requests[1])
				}
			})
		}
	}
}

// Requests that the server refuses at the same time share 1 new sign-in.
func TestManyRefusedRequestsSignInOnce(t *testing.T) {
	const callers = 16
	var srv sessionServer
	c := mock(NewJellyfinClient("https://media.example.com", "", "", "alice", "pw"), srv.serve)
	if err := c.ensureAuth(); err != nil {
		t.Fatal(err)
	}
	srv.endSessions()
	srv.refused = new(sync.WaitGroup)
	srv.refused.Add(callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { _, errs[i] = c.Search("song", 1) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("request %d: %v", i, err)
		}
	}
	if got := srv.signInCount(); got != 2 {
		t.Fatalf("sign-ins = %d, want the first one and 1 new one for %d requests", got, callers)
	}
}

// Jellyfin can disable an account after 3 wrong passwords, so cliamp sends a
// refused password again only after a manual refresh.
func TestRefusedPasswordIsNotSentAgain(t *testing.T) {
	for _, tt := range passwordClients {
		for _, ended := range []bool{false, true} {
			name := tt.name + "/first sign-in"
			if ended {
				name = tt.name + "/after an ended session"
			}
			t.Run(name, func(t *testing.T) {
				srv := sessionServer{password: "new"}
				c := mock(tt.new("https://media.example.com", "", "", "alice", "old"), srv.serve)
				before := 0
				if ended {
					srv.password = "old"
					if err := c.ensureAuth(); err != nil {
						t.Fatal(err)
					}
					srv.password, before = "new", 1
					srv.endSessions()
				}
				search := func() {
					t.Helper()
					_, err := c.Search("song", 1)
					if want := tt.name + ": auth: http status 401 Unauthorized"; err == nil || err.Error() != want {
						t.Errorf("Search() error = %v, want %q", err, want)
					}
				}
				var wg sync.WaitGroup
				for range 8 {
					wg.Go(search)
				}
				wg.Wait()
				search()
				if got := srv.signInCount() - before; got != 1 {
					t.Fatalf("sign-ins with the wrong password = %d, want 1", got)
				}

				p := NewProvider(c, tt.name)
				p.Refresh()
				search()
				search()
				if got := srv.signInCount() - before; got != 2 {
					t.Fatalf("sign-ins after 1 refresh = %d, want 2", got)
				}
				srv.password = "old"
				p.Refresh()
				if _, err := c.Search("song", 1); err != nil {
					t.Fatalf("Search() after the server accepts the password: %v", err)
				}
			})
		}
	}
}

// A sign-in that fails for another reason, such as a server that restarts, is
// sent again with the next request.
func TestFailedSignInIsTriedAgain(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var srv sessionServer
			c := mock(NewJellyfinClient("https://media.example.com", "", "", "alice", "pw"), srv.serve)
			if err := c.ensureAuth(); err != nil {
				t.Fatal(err)
			}
			srv.endSessions()
			srv.signInStatus = status
			if _, err := c.Search("song", 1); err == nil || !strings.Contains(err.Error(), "jellyfin: auth: http status "+fmt.Sprint(status)) {
				t.Fatalf("Search() error = %v, want the sign-in failure %d", err, status)
			}
			srv.signInStatus = 0
			if _, err := c.Search("song", 1); err != nil {
				t.Fatalf("Search() after the server is back: %v", err)
			}
		})
	}
}

func TestRefusedTokenFromTheConfig(t *testing.T) {
	for _, tt := range []struct {
		name, user, password string
		want                 []string
		wantErr              string
	}{
		{
			name: "no password",
			user: "alice",
			want: []string{"GET /Items"}, wantErr: "jellyfin: /Items: http status 401 Unauthorized",
		},
		{
			name: "password",
			user: "alice", password: "pw",
			want: []string{"GET /Items", `POST /Users/AuthenticateByName {"Pw":"pw","Username":"alice"}`, "GET /Items"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var srv sessionServer
			c := mock(NewJellyfinClient("https://media.example.com", "revoked", "user-1", tt.user, tt.password), srv.serve)
			_, err := c.Search("song", 1)
			if got := fmt.Sprint(err); err != nil && got != tt.wantErr || err == nil && tt.wantErr != "" {
				t.Fatalf("Search() error = %v, want %q", err, tt.wantErr)
			}
			if !slices.Equal(srv.requests, tt.want) {
				t.Fatalf("requests = %q, want %q", srv.requests, tt.want)
			}
		})
	}
}

// A server that refuses the new token too gets the request 2 times, not more.
func TestRequestIsRepeatedOnce(t *testing.T) {
	var paths []string
	c := mock(NewJellyfinClient("https://media.example.com", "", "user-1", "alice", "pw"), func(req *http.Request) (*http.Response, error) {
		paths = append(paths, req.URL.Path)
		if req.URL.Path == "/Users/AuthenticateByName" {
			return jsonResponse(`{"User":{"Id":"user-1"},"AccessToken":"tok"}`), nil
		}
		return statusResponse(http.StatusUnauthorized), nil
	})
	if _, err := c.Search("song", 1); !isHTTPStatus(err, http.StatusUnauthorized) {
		t.Fatalf("Search() error = %v, want the 401 of /Items", err)
	}
	want := []string{"/Users/AuthenticateByName", "/Items", "/Users/AuthenticateByName", "/Items"}
	if !slices.Equal(paths, want) {
		t.Fatalf("requests = %q, want %q", paths, want)
	}
}

func TestSourceRefused(t *testing.T) {
	const base = "https://media.example.com"
	refusal := errors.New("nav buffer: http status 401 Unauthorized")
	for _, tt := range []struct {
		name     string
		url      string // "" asks with the URL of the current token
		password string
		ended    bool
		want     string
		wantErr  string
		denied   bool // the error is ErrDownloadDenied
		signIns  int
	}{
		{name: "ended session", password: "pw", ended: true, want: base + "/Items/track-1/Download?ApiKey=session-2&api_key=session-2", signIns: 2},
		{name: "live session", password: "pw", wantErr: "jellyfin: no permission to download media: " + refusal.Error(), denied: true, signIns: 1},
		{name: "wrong password", password: "changed", ended: true, wantErr: "jellyfin: auth: http status 401 Unauthorized", signIns: 2},
		{name: "another server", url: "https://other.example.com/Items/track-1/Download", password: "pw", ended: true, wantErr: refusal.Error(), signIns: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var srv sessionServer
			c := mock(NewJellyfinClient(base, "", "", "alice", "pw"), srv.serve)
			url, err := c.ResolveSource(base + "/Items/track-1/Download")
			if err != nil {
				t.Fatal(err)
			}
			if tt.url != "" {
				url = tt.url
			}
			if tt.ended {
				srv.endSessions()
			}
			srv.password = tt.password
			got, err := NewProvider(c, "Jellyfin").SourceRefused(url, refusal)
			if got != tt.want || (err == nil) != (tt.wantErr == "") || err != nil && err.Error() != tt.wantErr {
				t.Fatalf("SourceRefused() = (%q, %v), want (%q, %q)", got, err, tt.want, tt.wantErr)
			}
			if denied := errors.Is(err, playlist.ErrDownloadDenied); denied != tt.denied {
				t.Errorf("%v is ErrDownloadDenied = %v, want %v", err, denied, tt.denied)
			}
			if srv.signIns != tt.signIns {
				t.Fatalf("sign-ins = %d, want %d", srv.signIns, tt.signIns)
			}
		})
	}
}

// Without a password, a refused API key is the error to report.
func TestSourceRefusedReportsADeadAPIKey(t *testing.T) {
	var srv sessionServer
	c := mock(NewEmbyClient("https://media.example.com", "revoked", "", "", ""), srv.serve)
	got, err := c.SourceRefused(c.StreamURL("track-1"), errors.New("http status 401"))
	if got != "" || !isHTTPStatus(err, http.StatusUnauthorized) || srv.signIns != 0 {
		t.Fatalf("SourceRefused() = (%q, %v) after %d sign-ins, want the 401 of the API key", got, err, srv.signIns)
	}
}

// A redirect to another host must not get the password or the token. The error
// names the new address, so the user can put it in the config.
func TestRedirectKeepsTheLoginOnTheServer(t *testing.T) {
	for _, tt := range passwordClients {
		for _, tc := range []struct {
			name  string
			token string
			call  func(*Client) error
		}{
			{"sign-in", "", (*Client).Ping},
			{"get", "secret-token", (*Client).Ping},
			{"post", "secret-token", func(c *Client) error { return c.ReportNowPlaying(playlist.Track{}, 0, false) }},
		} {
			t.Run(tt.name+"/"+tc.name, func(t *testing.T) {
				other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, _ := io.ReadAll(r.Body)
					t.Errorf("another host got %s %s with the token %q and the body %q", r.Method, r.URL.Path, r.Header.Get("X-Emby-Token"), body)
					io.WriteString(w, `{"User":{"Id":"user-1"},"AccessToken":"tok"}`)
				}))
				defer other.Close()
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					http.Redirect(w, r, other.URL+r.URL.Path, http.StatusPermanentRedirect)
				}))
				defer srv.Close()

				err := tc.call(tt.new(srv.URL, tc.token, "", "alice", "secret-password"))
				if want := "http status 308 Permanent Redirect to " + other.URL; err == nil || !strings.HasSuffix(err.Error(), want) {
					t.Fatalf("error = %v, want it to end with %q", err, want)
				}
			})
		}
	}
}

// A proxy often answers http with a 301 to https. Go turns the sign-in into a
// GET without the password then, and the server answers it with a 405. The
// error must name the address instead.
func TestMovedSignInNamesTheAddress(t *testing.T) {
	for _, tt := range passwordClients {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.new("http://nas.example.com", "", "", "alice", "secret-password")
			hc := *c.httpClient
			c.httpClient = &hc
			hc.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Scheme == "https" {
					t.Errorf("the new address got %s %s", req.Method, req.URL.Path)
				}
				return &http.Response{
					StatusCode: http.StatusMovedPermanently,
					Status:     "301 Moved Permanently",
					Header:     http.Header{"Location": {"https://nas.example.com" + req.URL.Path}},
					Body:       http.NoBody,
					Request:    req,
				}, nil
			})
			err := c.Ping()
			if want := "auth: http status 301 Moved Permanently to https://nas.example.com"; err == nil || !strings.HasSuffix(err.Error(), want) {
				t.Fatalf("Ping() error = %v, want it to end with %q", err, want)
			}
		})
	}
}
