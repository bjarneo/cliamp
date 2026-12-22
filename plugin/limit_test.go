package plugin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
		ID: "library", Commands: []string{"ping"}, Permissions: []string{"provider", "http"}, Provider: &wasm.Provider{},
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
			_, err := m.plugins[0].request(t.Context(), limit{tc.idle, tc.total}, "provider.tracks", args{"id": "10 " + url + tc.path})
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
