// Package wasmtest builds one real Go reactor per test process.
package wasmtest

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/bjarneo/cliamp/internal/plugintrust"
	"github.com/bjarneo/cliamp/internal/wasm"
)

var buildEnv = os.Environ()
var fixture = sync.OnceValues(func() ([]byte, error) { return build("./internal/wasmtest/testdata/guest") })

// Locate the module from the test directory. A -trimpath build has no
// absolute source paths in the executable.
var root = sync.OnceValue(func() string {
	dir, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	for filepath.Dir(dir) != dir {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	panic("cannot find cliamp go.mod")
})

func build(pkg string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "cliamp-reactor-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "test.wasm")
	cmd := exec.Command("go", "build", "-trimpath", "-buildmode=c-shared", "-ldflags=-s -w", "-o", path, pkg)
	cmd.Env = append(buildEnv, "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0", "GOFLAGS=")
	cmd.Dir = root()
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("guest build: %w: %s", err, out)
	}
	return os.ReadFile(path)
}

func Example(t testing.TB, name string) []byte {
	t.Helper()
	pkg := "./plugins/" + name
	b, err := build(pkg)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join(root(), pkg, "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := wasm.Pack(b, manifest)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Reactor returns the module as the compiler writes it, without a manifest.
func Reactor(t testing.TB) []byte {
	t.Helper()
	data, err := fixture()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func Module(t testing.TB, m wasm.Manifest) []byte {
	t.Helper()
	data := Reactor(t)
	m.ABI = wasm.ABI
	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	guide, err := json.Marshal(m.Setup)
	if err != nil {
		t.Fatal(err)
	}
	if string(guide) == "{}" {
		guide = nil
	}
	out, err := wasm.PackWithSetup(data, manifest, guide)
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
