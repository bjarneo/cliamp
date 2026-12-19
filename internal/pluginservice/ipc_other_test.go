//go:build !windows && !linux

package pluginservice

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateUnixRootAncestors(t *testing.T) {
	dir := ipcTempDir(t)
	unsafe := filepath.Join(dir, "unsafe")
	if err := os.Mkdir(unsafe, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unsafe, 0o777); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unsafe, 0o700) })
	if err := validateUnixRootAncestors(filepath.Join(unsafe, "root")); err == nil || !strings.Contains(err.Error(), "writable parent") {
		t.Fatalf("writable ancestor error = %v", err)
	}
	if err := validateUnixRootAncestors(filepath.Join(dir, "root")); err != nil {
		t.Fatalf("trusted ancestor chain rejected: %v", err)
	}
}

func TestDialUnixRejectsChangedInode(t *testing.T) {
	dir := ipcTempDir(t)
	one := filepath.Join(dir, "one.sock")
	two := filepath.Join(dir, "two.sock")
	ipcListen(t, one)
	ipcListen(t, two)

	expected, err := os.Lstat(one)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := dialUnix(context.Background(), one, expected)
	if err != nil {
		t.Fatalf("dial validated socket: %v", err)
	}
	_ = conn.Close()
	if conn, err := dialUnix(context.Background(), two, expected); err == nil || !strings.Contains(err.Error(), "changed after validation") {
		if conn != nil {
			_ = conn.Close()
		}
		t.Fatalf("dial swapped socket error = %v", err)
	}
}
