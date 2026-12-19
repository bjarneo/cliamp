//go:build !windows

package pluginservice

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type statInfo struct {
	os.FileInfo
	mode os.FileMode
	stat *syscall.Stat_t
}

func (s statInfo) Mode() os.FileMode { return s.mode }
func (s statInfo) IsDir() bool       { return s.mode.IsDir() }
func (s statInfo) Sys() any          { return s.stat }

func TestCheckUnixDir(t *testing.T) {
	euid := uint32(os.Geteuid())
	tests := []struct {
		name string
		mode os.FileMode
		uid  uint32
		want string
	}{
		{"own private directory", os.ModeDir | 0o700, euid, ""},
		{"root sticky directory", os.ModeDir | os.ModeSticky | 0o777, 0, ""},
		{"directory of another user", os.ModeDir | 0o700, euid + 1, "not owned"},
		{"group writable", os.ModeDir | 0o770, euid, "writable parent"},
		{"world writable", os.ModeDir | 0o777, 0, "writable parent"},
		{"not a directory", 0o600, euid, "non-directory"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkUnixDir(statInfo{mode: tt.mode, stat: &syscall.Stat_t{Uid: tt.uid}})
			if tt.want == "" {
				if err != nil {
					t.Fatalf("checkUnixDir = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("checkUnixDir = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestIPCRejectsSocketOfAnotherUser(t *testing.T) {
	dir := ipcTempDir(t)
	ipcAccept(ipcListen(t, filepath.Join(dir, "discord.sock")))
	real := currentEUID
	currentEUID = func() int { return real() + 1 }
	t.Cleanup(func() { currentEUID = real })

	s := ipcService(t, "owner", "ipc:$TMPDIR/discord.sock")
	if err := callError(t, s, "ipc.connect", args{"path": "$TMPDIR/discord.sock"}); !strings.Contains(err, "endpoint is not owned") {
		t.Fatal(err)
	}
}

func TestIPCRejectsPeerOfAnotherUser(t *testing.T) {
	dir := ipcTempDir(t)
	listener := ipcListen(t, filepath.Join(dir, "discord.sock"))
	accepted := make(chan net.Conn, 1)
	go func() {
		if conn, err := listener.Accept(); err == nil {
			accepted <- conn
		}
	}()
	real := verifyIPCPeer
	verifyIPCPeer = func(net.Conn) error { return errors.New("peer uid 4242 does not match") }
	t.Cleanup(func() { verifyIPCPeer = real })

	s := ipcService(t, "peer", "ipc:$TMPDIR/discord.sock")
	if err := callError(t, s, "ipc.connect", args{"path": "$TMPDIR/discord.sock"}); !strings.Contains(err, "not served by the current user") || strings.Contains(err, "4242") {
		t.Fatal(err)
	}
	select {
	case conn := <-accepted:
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			t.Fatalf("read = %v, want EOF after the refusal", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the listener saw no connection")
	}
}

func TestIsCliampReservedInodeFailsClosed(t *testing.T) {
	info, err := os.Lstat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Run("unreadable directory is reserved", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads a directory of mode 000")
		}
		dir := t.TempDir()
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		if err := os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		t.Setenv("CLIAMP_CONFIG_DIR", dir)
		if !isCliampReservedInode(info) {
			t.Error("an unreadable reserved path must count as reserved")
		}
	})
	t.Run("missing directory is not reserved", func(t *testing.T) {
		t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "missing"))
		if isCliampReservedInode(info) {
			t.Error("a missing reserved path must not count as reserved")
		}
	})
}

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
