//go:build !windows

package pluginservice

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSocketOwnerRejectsRootOwnedWhenNotRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	root, err := os.Stat("/")
	if err != nil {
		t.Fatal(err)
	}
	if socketOwnerAllowed(root) {
		t.Fatal("root-owned endpoint accepted as current user")
	}
	if !ownerAllowed(root) {
		t.Fatal("root-owned directory rejected")
	}
}

func TestDialUnixBindsValidatedInode(t *testing.T) {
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

	link := filepath.Join(dir, "link.sock")
	if err := os.Symlink(one, link); err != nil {
		t.Fatal(err)
	}
	if conn, err := dialUnix(context.Background(), link, expected); err == nil {
		_ = conn.Close()
		t.Fatal("dialUnix followed a symlink")
	}
}
