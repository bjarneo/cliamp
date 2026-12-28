package plugin

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
)

func wasmCacheFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			files = append(files, path)
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	slices.Sort(files)
	return files
}

// The compiled Wasm cache must land under the config directory and a second
// manager must reuse it without writing new entries or failing to compile.
func TestCompilationCachePersists(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	t.Setenv("HOME", dir)
	manifest := wasm.Manifest{ID: "cached", Commands: []string{"ping"}}
	wasmtest.Install(t, filepath.Join(dir, "plugins"), manifest)
	cacheDir := filepath.Join(dir, "wasm-cache")

	run := func() {
		m, err := New(nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		if _, err := m.EmitCommand(t.Context(), manifest.ID, "ping", nil); err != nil {
			t.Fatalf("ping: %v", err)
		}
	}

	run()
	first := wasmCacheFiles(t, cacheDir)
	if len(first) == 0 {
		t.Fatal("no compiled Wasm cache files were written")
	}
	run()
	if second := wasmCacheFiles(t, cacheDir); !slices.Equal(second, first) {
		t.Fatalf("second run changed the cache entries:\nfirst:  %v\nsecond: %v", first, second)
	}
}
