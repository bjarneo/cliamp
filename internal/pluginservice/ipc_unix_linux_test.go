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

func TestOpenUnixSocketInodeRejectsSymlink(t *testing.T) {
	dir := ipcTempDir(t)
	sock := filepath.Join(dir, "discord.sock")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	link := filepath.Join(dir, "link.sock")
	if err := os.Symlink(sock, link); err != nil {
		t.Fatal(err)
	}
	if file, err := openUnixSocketInode(link); err == nil {
		_ = file.Close()
		t.Fatal("openUnixSocketInode followed a symlink")
	}
}

func TestDialBoundUnixMatchesValidatedInode(t *testing.T) {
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
	conn, err := dialBoundUnix(context.Background(), one, expected)
	if err != nil {
		t.Fatalf("dial validated socket: %v", err)
	}
	_ = conn.Close()

	if conn, err := dialBoundUnix(context.Background(), two, expected); err == nil || !strings.Contains(err.Error(), "changed after validation") {
		if conn != nil {
			_ = conn.Close()
		}
		t.Fatalf("dial swapped socket error = %v", err)
	}
}
