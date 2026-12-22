package plugin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
)

// A guest gets an error for a body over its limit, never a part of the body.
// The provider permission raises the limit.
func TestHTTPBodyOverLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(make([]byte, 6_000_001))
	}))
	defer srv.Close()
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	t.Setenv("HOME", dir)
	plugins := filepath.Join(dir, "plugins")
	wasmtest.Install(t, plugins, wasm.Manifest{ID: "small", Commands: []string{"host"}, Permissions: []string{"http"}})
	wasmtest.Install(t, plugins, wasm.Manifest{ID: "library", Commands: []string{"host"}, Permissions: []string{"provider", "http"}, Provider: &wasm.Provider{}})
	m, err := New(map[string]map[string]string{"": {"allowed_private_addresses": srv.Listener.Addr().String()}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for id, want := range map[string]string{"small": "exceeds 1048576 bytes", "library": "exceeds 6000000 bytes"} {
		_, err := m.EmitCommand(t.Context(), id, "host", []string{"http.request", `{"method":"GET","url":"` + srv.URL + `"}`})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %v, want %q", id, err, want)
		}
	}
}

// A closed instance leaves no connection behind, because the next instance does
// not know its ID and each connection uses up the limit of 4.
func TestConnectionsEndWithInstance(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		conn.Read(r.Context())
	}))
	defer srv.Close()
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	t.Setenv("HOME", dir)
	wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{ID: "live", Commands: []string{"host", "run"}, Permissions: []string{"websocket"}})
	m, err := New(map[string]map[string]string{"": {"allowed_private_addresses": srv.Listener.Addr().String()}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for round := range 2 {
		for range 4 {
			if _, err := m.EmitCommand(t.Context(), "live", "host", []string{"websocket.connect", `{"url":"ws` + strings.TrimPrefix(srv.URL, "http") + `"}`}); err != nil {
				t.Fatalf("round %d: %v", round, err)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		_, err := m.EmitCommand(ctx, "live", "run", nil)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("endless command: %v", err)
		}
	}
}
