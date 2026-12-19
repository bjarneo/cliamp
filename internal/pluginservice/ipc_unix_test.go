//go:build !windows

package pluginservice

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

type statInfo struct {
	os.FileInfo
	stat *syscall.Stat_t
}

func (s statInfo) Sys() any { return s.stat }

func TestSocketOwnerAllowed(t *testing.T) {
	euid := uint32(os.Geteuid())
	tests := []struct {
		name          string
		uid           uint32
		socket, owner bool
	}{
		{"current user", euid, true, true},
		{"root", 0, euid == 0, true},
		{"other user", euid + 1, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := statInfo{stat: &syscall.Stat_t{Uid: tt.uid}}
			if got := socketOwnerAllowed(info); got != tt.socket {
				t.Fatalf("socketOwnerAllowed = %v, want %v", got, tt.socket)
			}
			if got := ownerAllowed(info); got != tt.owner {
				t.Fatalf("ownerAllowed = %v, want %v", got, tt.owner)
			}
		})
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
