package embyapi

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// sessionServer answers with the session rule of Jellyfin 10.9 and later: a
// password sign-in ends the older session of the same device ID.
type sessionServer struct {
	mu       sync.Mutex
	sessions map[string]string // device ID to token
	signIns  int
	devices  []string // device ID of each request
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
	s.mu.Lock()
	defer s.mu.Unlock()
	device := deviceIDPattern.FindStringSubmatch(req.Header.Get("Authorization"))
	if device == nil {
		return statusResponse(http.StatusBadRequest), nil
	}
	s.devices = append(s.devices, device[1])
	if req.URL.Path == "/Users/AuthenticateByName" {
		s.signIns++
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
