//go:build !windows && !linux

package pluginservice

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnixAncestorChainRejectsWritableParent(t *testing.T) {
	dir, err := filepath.EvalSymlinks(ipcTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	unsafe := filepath.Join(dir, "unsafe")
	if err := os.Mkdir(unsafe, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unsafe, 0o777); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unsafe, 0o700) })
	if err := validateUnixAncestorChain(unsafe); err == nil || !strings.Contains(err.Error(), "writable parent") {
		t.Fatalf("writable ancestor error = %v", err)
	}
	if err := validateUnixAncestorChain(filepath.Dir(dir)); err != nil {
		t.Fatalf("trusted ancestor chain rejected: %v", err)
	}
}

func TestDialBoundUnixRejectsChangedInode(t *testing.T) {
	dir := ipcTempDir(t)
	one := filepath.Join(dir, "one.sock")
	two := filepath.Join(dir, "two.sock")
	first, err := net.Listen("unix", one)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := net.Listen("unix", two)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	expected, err := os.Lstat(one)
	if err != nil {
		t.Fatal(err)
	}
	if conn, err := dialBoundUnix(context.Background(), one, expected); err != nil {
		t.Fatalf("dial validated socket: %v", err)
	} else {
		_ = conn.Close()
	}
	if conn, err := dialBoundUnix(context.Background(), two, expected); err == nil || !strings.Contains(err.Error(), "changed after validation") {
		if conn != nil {
			_ = conn.Close()
		}
		t.Fatalf("dial swapped socket error = %v", err)
	}
}
