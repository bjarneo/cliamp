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

	"github.com/bjarneo/cliamp/internal/plugintrust"
	"github.com/bjarneo/cliamp/internal/wasm"
)

var buildEnv = os.Environ()
var fixture = sync.OnceValues(func() ([]byte, error) { return build("./testdata/guest") })

func build(pkg string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "cliamp-reactor-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	_, file, _, _ := runtime.Caller(0)
	path := filepath.Join(dir, "test.wasm")
	cmd := exec.Command("go", "build", "-trimpath", "-buildmode=c-shared", "-ldflags=-s -w", "-o", path, pkg)
	cmd.Env = append(buildEnv, "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0", "GOFLAGS=")
	cmd.Dir = filepath.Dir(file)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("guest build: %w: %s", err, out)
	}
	return os.ReadFile(path)
}

func Example(t testing.TB, name string) []byte {
	t.Helper()
	pkg := "../../plugins/" + name
	b, err := build(pkg)
	if err != nil {
		t.Fatal(err)
	}
	_, file, _, _ := runtime.Caller(0)
	manifest, err := os.ReadFile(filepath.Join(filepath.Dir(file), pkg, "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := wasm.Pack(b, manifest)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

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

func Install(t testing.TB, dir string, m wasm.Manifest) {
	t.Helper()
	data := Module(t, m)
	path := filepath.Join(dir, m.ID+".wasm")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := plugintrust.ApproveHash(dir, m.ID, path, plugintrust.Hash(data), m.Permissions); err != nil {
		t.Fatal(err)
	}
}
