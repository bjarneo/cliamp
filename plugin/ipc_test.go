package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
)

func TestIPCPluginHost(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket test")
	}
	root, err := os.MkdirTemp("", "cliamp-plugin-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	runDir := filepath.Join(root, "run")
	plugins := filepath.Join(root, "plugins")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLIAMP_CONFIG_DIR", root)
	t.Setenv("HOME", root)
	t.Setenv("TMPDIR", runDir)

	sock := filepath.Join(runDir, "discord.sock")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	release := make(chan struct{})
	serverErr := make(chan error, 1)
	closed := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		buf := make([]byte, 2)
		if _, err := io.ReadFull(conn, buf); err != nil {
			serverErr <- err
			return
		}
		if string(buf) != "hi" {
			serverErr <- fmt.Errorf("unexpected request %q", buf)
			return
		}
		if _, err := conn.Write([]byte("yo")); err != nil {
			serverErr <- err
			return
		}
		serverErr <- nil
		<-release
		_, err = conn.Read(make([]byte, 1))
		closed <- err
	}()

	wasmtest.Install(t, plugins, wasm.Manifest{ID: "rpc", Commands: []string{"host"}, Permissions: []string{"ipc:$TMPDIR/discord.sock"}})
	wasmtest.Install(t, plugins, wasm.Manifest{ID: "noipc", Commands: []string{"host"}})
	wasmtest.Install(t, plugins, wasm.Manifest{ID: "wrong", Commands: []string{"host"}, Permissions: []string{"ipc:$TMPDIR/other.sock"}})
	wasmtest.Install(t, plugins, wasm.Manifest{ID: "unlisted", Commands: []string{"host"}, Permissions: []string{"ipc:$TMPDIR/unlisted.sock"}})
	wasmtest.Install(t, plugins, wasm.Manifest{ID: "control", Commands: []string{"host"}, Permissions: []string{"control"}})

	m, err := New(map[string]map[string]string{"": {"allowed_ipc": "ipc:$TMPDIR/discord.sock"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	var gotGroup, gotOp string
	m.SetControlProvider(ControlProvider{Operation: func(_ context.Context, group, op string, _ json.RawMessage) (any, error) {
		gotGroup, gotOp = group, op
		return true, nil
	}})

	if out, err := m.EmitCommand(t.Context(), "noipc", "host", []string{"ipc.connect", `{"path":"$TMPDIR/discord.sock"}`}); err == nil || !strings.Contains(err.Error(), "permission") {
		t.Fatalf("noipc connect = %q, %v", out, err)
	}
	if out, err := m.EmitCommand(t.Context(), "wrong", "host", []string{"ipc.connect", `{"path":"$TMPDIR/discord.sock"}`}); err == nil || !strings.Contains(err.Error(), "does not allow") {
		t.Fatalf("wrong connect = %q, %v", out, err)
	}
	if out, err := m.EmitCommand(t.Context(), "unlisted", "host", []string{"ipc.connect", `{"path":"$TMPDIR/unlisted.sock"}`}); err == nil || !strings.Contains(err.Error(), "allowlist") {
		t.Fatalf("unlisted connect = %q, %v", out, err)
	}
	if out, err := m.EmitCommand(t.Context(), "control", "host", []string{"ipc.connect", `{"path":"$TMPDIR/discord.sock"}`}); err == nil || !strings.Contains(err.Error(), "permission") || gotOp != "" {
		t.Fatalf("control connect = %q, %v (op %q)", out, err, gotOp)
	}
	out, err := m.EmitCommand(t.Context(), "control", "host", []string{"ipc.queue.shuffle", `{}`})
	if err != nil || out != "true" || gotGroup != "ipc" || gotOp != "queue.shuffle" {
		t.Fatalf("ipc protocol call = %q, %v (%q %q)", out, err, gotGroup, gotOp)
	}

	out, err = m.EmitCommand(t.Context(), "rpc", "host", []string{"ipc.connect", `{"path":"$TMPDIR/discord.sock"}`})
	if err != nil {
		t.Fatal(err)
	}
	var connected struct {
		ID  int64 `json:"id"`
		PID int   `json:"pid"`
	}
	if err := json.Unmarshal([]byte(out), &connected); err != nil {
		t.Fatalf("connect result %q: %v", out, err)
	}
	if connected.ID == 0 || connected.PID != os.Getpid() {
		t.Fatalf("connect result = %+v, want pid %d", connected, os.Getpid())
	}

	out, err = m.EmitCommand(t.Context(), "rpc", "host", []string{"ipc.write", fmt.Sprintf(`{"id":%d,"data":"aGk="}`, connected.ID)})
	if err != nil || out != "true" {
		t.Fatalf("write = %q, %v", out, err)
	}
	out, err = m.EmitCommand(t.Context(), "rpc", "host", []string{"ipc.read", fmt.Sprintf(`{"id":%d,"max_bytes":8,"timeout_ms":1000}`, connected.ID)})
	if err != nil {
		t.Fatal(err)
	}
	var read struct {
		Data []byte `json:"data"`
		EOF  bool   `json:"eof"`
	}
	if err := json.Unmarshal([]byte(out), &read); err != nil {
		t.Fatalf("read result %q: %v", out, err)
	}
	if string(read.Data) != "yo" || read.EOF {
		t.Fatalf("read = %+v", read)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}

	m.Close()
	close(release)
	select {
	case err := <-closed:
		if err == nil {
			t.Fatal("plugin close left the IPC connection open")
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			t.Fatal("plugin close left the IPC connection open")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for IPC close")
	}
}

func TestIPCReleaseOnReactorRestart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket test")
	}
	root, err := os.MkdirTemp("", "ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	runDir := filepath.Join(root, "run")
	plugins := filepath.Join(root, "plugins")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLIAMP_CONFIG_DIR", root)
	t.Setenv("HOME", root)
	t.Setenv("TMPDIR", runDir)
	sock := filepath.Join(runDir, "discord.sock")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 4)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted <- conn
		}
	}()

	wasmtest.Install(t, plugins, wasm.Manifest{
		ID:          "rpc",
		Commands:    []string{"host", "run"},
		Permissions: []string{"ipc:$TMPDIR/discord.sock"},
	})
	m, err := New(map[string]map[string]string{"": {"allowed_ipc": "ipc:$TMPDIR/discord.sock"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	out, err := m.EmitCommand(t.Context(), "rpc", "host", []string{"ipc.connect", `{"path":"$TMPDIR/discord.sock"}`})
	if err != nil {
		t.Fatal(err)
	}
	var connected struct{ ID int64 }
	if err := json.Unmarshal([]byte(out), &connected); err != nil || connected.ID == 0 {
		t.Fatalf("connect result %q: %v", out, err)
	}
	var oldConn net.Conn
	select {
	case oldConn = <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first connection")
	}
	spinCtx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := m.EmitCommand(spinCtx, "rpc", "run", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("run command error = %v, want deadline exceeded", err)
	}
	// Reactor expiry must close the guest's IPC streams without waiting for
	// another invocation.
	_ = oldConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := oldConn.Read(make([]byte, 1)); err == nil {
		t.Fatal("old connection survived reactor expiry")
	} else {
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			t.Fatal("old connection survived reactor expiry")
		}
	}
	_ = oldConn.Close()
	out, err = m.EmitCommand(t.Context(), "rpc", "host", []string{"ipc.connect", `{"path":"$TMPDIR/discord.sock"}`})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &connected); err != nil || connected.ID == 0 {
		t.Fatalf("connect after restart result %q: %v", out, err)
	}
	select {
	case conn := <-accepted:
		_ = conn.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for replacement connection")
	}
}
