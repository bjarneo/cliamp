package plugin

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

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
