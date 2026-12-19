//go:build linux

package pluginservice

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDialUnixMatchesValidatedInode(t *testing.T) {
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
