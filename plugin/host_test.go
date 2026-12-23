package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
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
	m, _, url := limitManager(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		conn.Read(r.Context())
	})
	for round := range 2 {
		for range 4 {
			if _, err := m.EmitCommand(t.Context(), "library", "host", []string{"websocket.connect", `{"url":"ws` + strings.TrimPrefix(url, "http") + `"}`}); err != nil {
				t.Fatalf("round %d: %v", round, err)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		_, err := m.EmitCommand(ctx, "library", "run", nil)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("endless command: %v", err)
		}
	}
}

// A program can print lines faster than the plugin takes them. The plugin gets
// each line in order and then the exit.
func TestProgramOutput(t *testing.T) {
	if _, err := exec.LookPath("seq"); err != nil {
		t.Skip("needs seq")
	}
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	t.Setenv("HOME", dir)
	wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{ID: "programs", Commands: []string{"host", "output"}, Permissions: []string{"exec"}})
	m, err := New(map[string]map[string]string{"": {"allowed_binaries": "seq"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	count := func(last int) {
		t.Helper()
		if _, err := m.EmitCommand(t.Context(), "programs", "host", []string{"exec.run", fmt.Sprintf(`{"binary":"seq","args":["1","%d"]}`, last)}); err != nil {
			t.Fatal(err)
		}
	}

	const lines = 6000 // more than the plugin can have in its queue
	count(lines)
	var got [2]int // the lines in order and the exits
	for end := time.Now().Add(time.Minute); got[1] == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no exec.exit after %d of %d lines", got[0], lines)
		}
		out, err := m.EmitCommand(t.Context(), "programs", "output", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatal(err)
		}
	}
	if got != [2]int{lines, 1} {
		t.Fatalf("%d lines in order and %d exits, want %d lines and 1 exit", got[0], got[1], lines)
	}

	// A program that waits for the plugin does not hold the end of cliamp.
	count(1_000_000)
	start := time.Now()
	m.Close()
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("Close took %v", elapsed)
	}
}

// After a reload, the connection IDs start at 1 again. The new instance would
// take the end of an old connection for the end of its own connection.
func TestReloadDropsTheEventsOfOldConnections(t *testing.T) {
	m, dir, url := limitManager(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		conn.Read(r.Context())
	})
	for _, step := range []string{"before", "after"} {
		if step == "after" {
			if err := m.Reload(t.Context(), "library"); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := m.EmitCommand(t.Context(), "library", "host", []string{"websocket.connect", `{"url":"ws` + strings.TrimPrefix(url, "http") + `"}`}); err != nil {
			t.Fatalf("connect %s the reload: %v", step, err)
		}
	}
	// The guest fails on an event that it does not know. Without an error, there
	// is no log file.
	log, err := os.ReadFile(filepath.Join(dir, pluginLogName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if strings.Contains(string(log), "websocket.close") {
		t.Errorf("the new instance got the end of the old connection: %s", log)
	}
}
