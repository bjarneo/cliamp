// Package wasmtest builds one real Go reactor per test process.
package wasmtest

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/bjarneo/cliamp/internal/wasm"
)

var buildEnv = os.Environ()
var fixture = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "cliamp-reactor-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	_, file, _, _ := runtime.Caller(0)
	path := filepath.Join(dir, "test.wasm")
	cmd := exec.Command("go", "build", "-trimpath", "-buildmode=c-shared", "-ldflags=-s -w", "-o", path, "./testdata/guest")
	cmd.Env = append(buildEnv, "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0", "GOFLAGS=")
	cmd.Dir = filepath.Dir(file)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("guest build: %w: %s", err, out)
	}
	return os.ReadFile(path)
})

func Module(t testing.TB, m wasm.Manifest) []byte {
	t.Helper()
	data, err := fixture()
	if err != nil {
		t.Fatal(err)
	}
	m.ABI = wasm.ABI
	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	out, err := wasm.Pack(data, manifest)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
