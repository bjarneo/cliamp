package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
)

// limitManager runs the test provider with a server for its HTTP requests.
func limitManager(t *testing.T, serve http.HandlerFunc) (m *Manager, dir, url string) {
	t.Helper()
	srv := httptest.NewServer(serve)
	t.Cleanup(srv.Close)
	dir = t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	t.Setenv("HOME", dir)
	wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{
		ID: "library", Commands: []string{"host", "ping", "run"}, Permissions: []string{"provider", "http", "websocket", "credentials"}, Provider: &wasm.Provider{},
	})
	m, err := New(map[string]map[string]string{"": {"allowed_private_addresses": srv.Listener.Addr().String()}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	// The first call compiles the module.
	if _, err := m.EmitCommand(t.Context(), "library", "ping", nil); err != nil {
		t.Fatal(err)
	}
	return m, dir, srv.URL
}

// Each page of a list restarts the idle limit, so only a stop of the data or
// the total limit ends the load.
func TestRequestLimit(t *testing.T) {
	m, dir, url := limitManager(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stall" {
			<-r.Context().Done()
			return
		}
		time.Sleep(200 * time.Millisecond)
	})
	for _, tc := range []struct {
		name, path  string
		idle, total time.Duration
		want        string
	}{
		{"steady list", "/", 1500 * time.Millisecond, time.Minute, ""},
		{"no more data", "/stall", 200 * time.Millisecond, time.Minute, "no data for 200ms"},
		{"endless list", "/", time.Minute, 300 * time.Millisecond, "no result after 300ms"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := m.plugins[0].request(t.Context(), limit{idle: tc.idle, total: tc.total}, "provider.tracks", args{"id": "10 " + url + tc.path})
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			log, err := os.ReadFile(filepath.Join(dir, pluginLogName))
			if err != nil || !strings.Contains(string(log), "[library] error: provider.tracks: "+tc.want) {
				t.Fatalf("log = %q, %v, want %q", log, err, tc.want)
			}
		})
	}
}

// A caller can leave while the guest swaps a token that the server accepts
// once. The guest must store the new token and keep its memory.
func TestCancelKeepsInstance(t *testing.T) {
	var held atomic.Value // the path that gets no answer before release
	var tokens atomic.Int32
	reached, release := make(chan string, 8), make(chan struct{}, 1)
	m, dir, url := limitManager(t, func(w http.ResponseWriter, r *http.Request) {
		reached <- r.URL.Path
		if r.URL.Path == held.Load() {
			select {
			case <-release:
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
				t.Errorf("%s continues after the cancel", r.URL.Path)
			}
		}
		if r.URL.Path == "/token" {
			fmt.Fprintf(w, "token-%d", tokens.Add(1))
		}
	})
	p := m.plugins[0]
	search := func(ctx context.Context) (string, error) {
		out, err := p.request(ctx, limit{idle: time.Minute, total: time.Minute, grace: time.Minute}, "provider.search", args{"query": url})
		if err != nil {
			return "", err
		}
		var tracks [1]struct{ Title string }
		err = json.Unmarshal(out, &tracks)
		return tracks[0].Title, err
	}
	for _, tc := range []struct {
		held   string
		answer bool // the server answers after the cancel
		token  string
	}{
		{"/token", true, "token-1"},
		{"/search", false, "token-2"},
	} {
		held.Store(tc.held)
		ctx, cancel := context.WithCancel(t.Context())
		result := make(chan error, 1)
		go func() { _, err := search(ctx); result <- err }()
		for path := range reached {
			if path == tc.held {
				break
			}
		}
		cancel()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatalf("%s: error = %v, want a cancel", tc.held, err)
		}
		if tc.answer {
			release <- struct{}{}
		}
		token, err := m.EmitCommand(t.Context(), "library", "host", []string{"credentials.get", `{"key":"token"}`})
		if err != nil || token != tc.token {
			t.Errorf("%s: token = %q, %v, want %q", tc.held, token, err, tc.token)
		}
		if len(reached) != 0 {
			t.Errorf("%s: the guest sent a request after the cancel: %s", tc.held, <-reached)
		}
	}
	held.Store("")
	if n, err := search(t.Context()); err != nil || n != "3" {
		t.Fatalf("search %q, %v, want 3 searches in 1 instance", n, err)
	}

	// A guest that does not return loses its instance.
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := p.request(ctx, limit{idle: time.Minute, total: time.Minute, grace: 50 * time.Millisecond}, "spin", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("endless call: %v", err)
	}
	if n, err := search(t.Context()); err != nil || n != "1" {
		t.Fatalf("search %q, %v, want 1 search in a new instance", n, err)
	}
	log, err := os.ReadFile(filepath.Join(dir, pluginLogName))
	if err != nil || !strings.Contains(string(log), "[library] error: spin: "+errAbandoned.Error()) {
		t.Fatalf("log = %q, %v", log, err)
	}
}

func TestHasData(t *testing.T) {
	for _, tc := range []struct {
		method string
		out    any
		want   bool
	}{
		{"http.request", args{"status": 200}, true},
		{"catalog.batch", args{"entries": 0}, true},
		{"library.provider.tracks", nil, true},
		{"telegram.read", []byte("data"), true},
		{"telegram.read", []byte{}, false},
		{"ipc.read", args{"data": []byte("data"), "eof": false}, true},
		{"ipc.read", args{"data": []byte{}, "eof": false}, false},
		{"sleep", true, false},
		{"log", true, false},
		{"store.get", "value", false},
	} {
		if got := hasData(tc.method, tc.out); got != tc.want {
			t.Errorf("%s with %v = %v, want %v", tc.method, tc.out, got, tc.want)
		}
	}
}
