package pluginservice

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func ipcTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "cliamp-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("TMPDIR", dir)
	return dir
}

func TestIPCCallsReadWriteClose(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket test")
	}
	dir := ipcTempDir(t)
	sock := filepath.Join(dir, "discord-ipc-0")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	release := make(chan struct{})
	serverDone := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverDone <- err
			return
		}
		defer conn.Close()
		buf := make([]byte, 5)
		if _, err := io.ReadFull(conn, buf); err != nil {
			serverDone <- err
			return
		}
		if string(buf) != "hello" {
			serverDone <- errors.New("unexpected request: " + string(buf))
			return
		}
		if _, err := conn.Write([]byte("world")); err != nil {
			serverDone <- err
			return
		}
		<-release
		serverDone <- nil
	}()

	s := New("test", nil, nil, []string{"ipc:$TMPDIR/discord-ipc-*"})
	defer s.Close()

	h := call(t, s, "ipc.connect", args{"path": "$TMPDIR/discord-ipc-0"}).(args)
	if h["pid"] != os.Getpid() {
		t.Fatalf("connect pid = %v, want %d", h["pid"], os.Getpid())
	}
	if h["id"] == nil {
		t.Fatal("connect returned no id")
	}
	id := h["id"]
	if got := call(t, s, "ipc.write", args{"id": id, "data": "aGVsbG8="}); got != true {
		t.Fatalf("write = %v, want true", got)
	}
	read := call(t, s, "ipc.read", args{"id": id, "max_bytes": 16, "timeout_ms": 1000}).(args)
	if string(read["data"].([]byte)) != "world" || read["eof"] != false {
		t.Fatalf("read = %#v", read)
	}

	start := time.Now()
	empty := call(t, s, "ipc.read", args{"id": id, "max_bytes": 16, "timeout_ms": 50}).(args)
	if len(empty["data"].([]byte)) != 0 || empty["eof"] != false {
		t.Fatalf("timeout read = %#v", empty)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("timeout read took %s", time.Since(start))
	}

	close(release)
	if err := <-serverDone; err != nil {
		t.Fatal(err)
	}
	eof := call(t, s, "ipc.read", args{"id": id, "max_bytes": 16, "timeout_ms": 1000}).(args)
	if len(eof["data"].([]byte)) != 0 || eof["eof"] != true {
		t.Fatalf("eof read = %#v", eof)
	}

	callError(t, s, "ipc.read", args{"id": id, "max_bytes": maxIPCBytes + 1})
	callError(t, s, "ipc.read", args{"id": id, "timeout_ms": 5001})
	callError(t, s, "ipc.write", args{"id": id, "data": make([]byte, maxIPCBytes+1)})
	if got := call(t, s, "ipc.close", args{"id": id}); got != true {
		t.Fatalf("close = %v, want true", got)
	}
	if err := callError(t, s, "ipc.read", args{"id": id}); !strings.Contains(err, "unknown") {
		t.Fatal(err)
	}
}

func TestIPCPermissionsAndForbiddenEndpoints(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket test")
	}
	dir := ipcTempDir(t)
	cfgDir := filepath.Join(dir, "cfg")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLIAMP_CONFIG_DIR", cfgDir)
	sock := filepath.Join(cfgDir, "cliamp.sock")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	scoped := New("scoped", nil, nil, []string{"ipc:$TMPDIR/discord-ipc-*"})
	if err := callError(t, scoped, "ipc.connect", args{"path": "$TMPDIR/other.sock"}); !strings.Contains(err, "does not allow") {
		t.Fatal(err)
	}

	reserved := New("reserved", nil, nil, []string{"ipc:$TMPDIR/cfg/cliamp.sock", "ipc:$TMPDIR/cfg/cliamp.sock.pid"})
	for _, path := range []string{"$TMPDIR/cfg/cliamp.sock", "$TMPDIR/cfg/cliamp.sock.pid"} {
		if err := callError(t, reserved, "ipc.connect", args{"path": path}); !strings.Contains(err, "reserved") {
			t.Fatalf("%s: %v", path, err)
		}
	}

	none := New("none", nil, nil, nil)
	if err := callError(t, none, "ipc.connect", args{"path": "$TMPDIR/x.sock"}); !strings.Contains(err, "permission") {
		t.Fatal(err)
	}
	invalid := New("invalid", nil, nil, []string{"ipc:/etc/passwd"})
	if err := callError(t, invalid, "ipc.connect", args{"path": "$TMPDIR/x.sock"}); !strings.Contains(err, "invalid ipc permission") {
		t.Fatal(err)
	}

	escape := filepath.Join(dir, "escape")
	if err := os.Symlink("/etc/passwd", escape); err != nil {
		t.Skipf("symlink: %v", err)
	}
	symlinked := New("symlink", nil, nil, []string{"ipc:$TMPDIR/escape"})
	if err := callError(t, symlinked, "ipc.connect", args{"path": "$TMPDIR/escape"}); !strings.Contains(err, "outside") {
		t.Fatal(err)
	}
}

func TestIPCConnectionLimitAndServiceClose(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket test")
	}
	dir := ipcTempDir(t)
	sock := filepath.Join(dir, "discord.sock")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	accepted := make(chan net.Conn, maxIPCConnections+1)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted <- conn
		}
	}()

	s := New("test", nil, nil, []string{"ipc:$TMPDIR/discord.sock"})
	ids := make([]any, 0, maxIPCConnections)
	for range maxIPCConnections {
		h := call(t, s, "ipc.connect", args{"path": "$TMPDIR/discord.sock"}).(args)
		ids = append(ids, h["id"])
	}
	if err := callError(t, s, "ipc.connect", args{"path": "$TMPDIR/discord.sock"}); !strings.Contains(err, "limit") {
		t.Fatal(err)
	}
	if got := call(t, s, "ipc.close", args{"id": ids[0]}); got != true {
		t.Fatalf("close = %v", got)
	}
	call(t, s, "ipc.connect", args{"path": "$TMPDIR/discord.sock"})

	var conns []net.Conn
	deadline := time.After(2 * time.Second)
	for len(conns) < maxIPCConnections+1 {
		select {
		case conn := <-accepted:
			conns = append(conns, conn)
		case <-deadline:
			t.Fatalf("accepted %d connections, want %d", len(conns), maxIPCConnections+1)
		}
	}
	s.Close()
	for _, conn := range conns {
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		_, err := conn.Read(make([]byte, 1))
		if err == nil {
			t.Fatal("connection still open after service Close")
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			t.Fatal("connection still open after service Close")
		}
		_ = conn.Close()
	}
	if err := callError(t, s, "ipc.connect", args{"path": "$TMPDIR/discord.sock"}); !strings.Contains(err, "closed") {
		t.Fatal(err)
	}
}

func TestIPCReadHonorsCancellation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket test")
	}
	dir := ipcTempDir(t)
	sock := filepath.Join(dir, "discord.sock")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	peerDone := make(chan struct{})
	defer close(peerDone)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		<-peerDone
	}()

	s := New("test", nil, nil, []string{"ipc:$TMPDIR/discord.sock"})
	defer s.Close()
	h := call(t, s, "ipc.connect", args{"path": "$TMPDIR/discord.sock"}).(args)
	id := h["id"]

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		params, _ := json.Marshal(args{"id": id, "max_bytes": 16, "timeout_ms": 5000})
		_, err := s.Call(ctx, "ipc.read", params)
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("read error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ipc.read did not return after cancellation")
	}
}

func TestIPCMalformedParameters(t *testing.T) {
	s := testService(t, "test", nil, nil)
	if _, err := s.Call(t.Context(), "ipc.connect", json.RawMessage(`{`)); err == nil {
		t.Fatal("malformed ipc.connect accepted")
	}
	if _, err := s.Call(t.Context(), "ipc.read", json.RawMessage(`{"id":1,"data":"!!!invalid-base64"}`)); err == nil {
		t.Fatal("malformed base64 accepted")
	}
	if err := callError(t, s, "ipc.other", args{}); !strings.Contains(err, "unknown ipc method") {
		t.Fatal(err)
	}
}

func TestIPCBarePatternMatchesDirectChildrenOfAllowedRoots(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket test")
	}
	dir := ipcTempDir(t)
	sock := filepath.Join(dir, "discord-ipc-3")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			_ = conn.Close()
		}
	}()

	s := New("bare", nil, nil, []string{"ipc:discord-ipc-*"})
	defer s.Close()
	h := call(t, s, "ipc.connect", args{"path": "$TMPDIR/discord-ipc-3"}).(args)
	if h["id"] == nil {
		t.Fatal("connect returned no id")
	}
	if err := callError(t, s, "ipc.connect", args{"path": "$TMPDIR/nested/discord-ipc-3"}); !strings.Contains(err, "does not allow") {
		t.Fatal(err)
	}
}
