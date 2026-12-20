package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/ipc"
)

// ipcWait bounds each wait for the endpoint.
const ipcWait = 2 * time.Second

// ipcPeer is the server side of 1 accepted connection.
type ipcPeer interface {
	io.ReadWriteCloser
}

// ipcListener is a Unix socket or a named pipe. The files ipc_unix_test.go
// and ipc_windows_test.go implement listenIPC.
type ipcListener interface {
	Accept() (ipcPeer, error)
	Close() error
}

// ipcServer accepts connections and counts them.
type ipcServer struct {
	Path    string
	peers   chan ipcPeer
	accepts atomic.Int32
}

func newIPCServer(t *testing.T, name string) *ipcServer {
	t.Helper()
	ln, path := listenIPC(t, name)
	s := &ipcServer{Path: path, peers: make(chan ipcPeer, 16)}
	go func() {
		for {
			p, err := ln.Accept()
			if err != nil {
				return
			}
			s.accepts.Add(1)
			s.peers <- p
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		for {
			select {
			case p := <-s.peers:
				_ = p.Close()
			default:
				return
			}
		}
	})
	return s
}

// accept waits for the next connection.
func (s *ipcServer) accept(t *testing.T) ipcPeer {
	t.Helper()
	select {
	case p := <-s.peers:
		return p
	case <-time.After(ipcWait):
		t.Fatal("the endpoint accepted no connection")
		return nil
	}
}

// wantNoAccept checks that the endpoint accepted 0 connections. A refused call
// returns before it dials, so a short settle time covers a late accept.
func (s *ipcServer) wantNoAccept(t *testing.T, what string) {
	t.Helper()
	time.Sleep(50 * time.Millisecond)
	if n := s.accepts.Load(); n != 0 {
		t.Fatalf("%s: endpoint accepted %d connections, want 0", what, n)
	}
}

// wantEOF checks that the host closed the connection within 2 s.
func wantEOF(t *testing.T, p ipcPeer, what string) {
	t.Helper()
	res := make(chan error, 1)
	go func() {
		var b [1]byte
		n, err := p.Read(b[:])
		if err == nil {
			err = fmt.Errorf("read %d unexpected bytes", n)
		}
		res <- err
	}()
	select {
	case err := <-res:
		if strings.Contains(err.Error(), "unexpected bytes") {
			t.Fatalf("%s: %v", what, err)
		}
	case <-time.After(ipcWait):
		t.Fatalf("%s: the connection stayed open", what)
	}
}

// ipcFixture holds an isolated config directory and a short $TMPDIR.
type ipcFixture struct{ plugins string }

func newIPCFixture(t *testing.T) *ipcFixture {
	t.Helper()
	root, err := os.MkdirTemp("", "ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	runDir := filepath.Join(root, "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLIAMP_CONFIG_DIR", root)
	t.Setenv("HOME", root)
	t.Setenv("TMPDIR", runDir)
	return &ipcFixture{plugins: filepath.Join(root, "plugins")}
}

func (f *ipcFixture) install(t *testing.T, m wasm.Manifest) {
	t.Helper()
	wasmtest.Install(t, f.plugins, m)
}

// manager starts a manager with the given allowed_ipc entries.
func (f *ipcFixture) manager(t *testing.T, allowed ...string) *Manager {
	t.Helper()
	cfg := map[string]map[string]string{}
	if len(allowed) > 0 {
		cfg[""] = map[string]string{"allowed_ipc": strings.Join(allowed, ",")}
	}
	m, err := New(cfg, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

func ipcCall(ctx context.Context, m *Manager, id, method string, params string) (string, error) {
	return m.EmitCommand(ctx, id, "host", []string{method, params})
}

func ipcConnectCall(path string) string {
	b, _ := json.Marshal(map[string]string{"path": path})
	return string(b)
}

// ipcConnect opens a connection and returns its ID.
func ipcConnect(t *testing.T, m *Manager, id, path string) int64 {
	t.Helper()
	out, err := ipcCall(t.Context(), m, id, "ipc.connect", ipcConnectCall(path))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		ID  int64 `json:"id"`
		PID int   `json:"pid"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.ID == 0 {
		t.Fatalf("connect result %q: %v", out, err)
	}
	if got.PID != os.Getpid() {
		t.Fatalf("connect pid = %d, want %d", got.PID, os.Getpid())
	}
	return got.ID
}

func TestIPCPluginHost(t *testing.T) {
	f := newIPCFixture(t)
	srv := newIPCServer(t, "discord.sock")
	unlisted := newIPCServer(t, "unlisted.sock")
	other := newIPCServer(t, "other.sock")
	f.install(t, wasm.Manifest{ID: "rpc", Commands: []string{"host"}, Permissions: []string{"ipc:" + srv.Path}})
	f.install(t, wasm.Manifest{ID: "noipc", Commands: []string{"host"}})
	f.install(t, wasm.Manifest{ID: "wrong", Commands: []string{"host"}, Permissions: []string{"ipc:" + other.Path}})
	f.install(t, wasm.Manifest{ID: "unlisted", Commands: []string{"host"}, Permissions: []string{"ipc:" + unlisted.Path}})
	f.install(t, wasm.Manifest{ID: "control", Commands: []string{"host"}, Permissions: []string{"control"}})
	m := f.manager(t, "ipc:"+srv.Path)

	var gotGroup, gotOp string
	m.SetControlProvider(ControlProvider{Operation: func(_ context.Context, group, op string, _ json.RawMessage) (any, error) {
		gotGroup, gotOp = group, op
		return true, nil
	}})

	refused := []struct {
		name, plugin, method, params, want string
		server                             *ipcServer
	}{
		{"no grant", "noipc", "ipc.connect", ipcConnectCall(srv.Path), "ipc:<pattern> permission required", srv},
		{"no grant close", "noipc", "ipc.close", `{"id":1}`, "ipc:<pattern> permission required", srv},
		{"control only", "control", "ipc.connect", ipcConnectCall(srv.Path), "ipc:<pattern> permission required", srv},
		{"grant for another path", "wrong", "ipc.connect", ipcConnectCall(srv.Path), "permission does not allow", srv},
		{"not in allowed_ipc", "unlisted", "ipc.connect", ipcConnectCall(unlisted.Path), "allowlist does not allow", unlisted},
	}
	for _, tc := range refused {
		out, err := ipcCall(t.Context(), m, tc.plugin, tc.method, tc.params)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: out %q, error %v, want %q", tc.name, out, err, tc.want)
		}
		tc.server.wantNoAccept(t, tc.name)
	}
	if gotOp != "" {
		t.Fatalf("a refused local IPC call reached the control provider: %s.%s", gotGroup, gotOp)
	}

	out, err := ipcCall(t.Context(), m, "control", "ipc.queue.shuffle", `{}`)
	if err != nil || out != "true" || gotGroup != "ipc" || gotOp != "queue.shuffle" {
		t.Fatalf("ipc protocol call = %q, %v (%q %q)", out, err, gotGroup, gotOp)
	}

	id := ipcConnect(t, m, "rpc", srv.Path)
	peer := srv.accept(t)
	out, err = ipcCall(t.Context(), m, "rpc", "ipc.write", fmt.Sprintf(`{"id":%d,"data":"aGk="}`, id))
	if err != nil || out != "true" {
		t.Fatalf("write = %q, %v", out, err)
	}
	buf := make([]byte, 2)
	if _, err := io.ReadFull(peer, buf); err != nil || string(buf) != "hi" {
		t.Fatalf("endpoint read %q, %v", buf, err)
	}
	if _, err := peer.Write([]byte("yo")); err != nil {
		t.Fatal(err)
	}
	out, err = ipcCall(t.Context(), m, "rpc", "ipc.read", fmt.Sprintf(`{"id":%d,"max_bytes":8,"timeout_ms":1000}`, id))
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
	if _, err := ipcCall(t.Context(), m, "rpc", "ipc.close", fmt.Sprintf(`{"id":%d}`, id)); err != nil {
		t.Fatalf("close: %v", err)
	}
	wantEOF(t, peer, "after ipc.close")
	_, err = ipcCall(t.Context(), m, "rpc", "ipc.read", fmt.Sprintf(`{"id":%d,"timeout_ms":10}`, id))
	if err == nil || !strings.Contains(err.Error(), "unknown ipc connection id") {
		t.Fatalf("read after close error = %v", err)
	}
	if n := srv.accepts.Load(); n != 1 {
		t.Fatalf("endpoint accepted %d connections, want 1", n)
	}
	for name, other := range map[string]*ipcServer{"unlisted": unlisted, "other": other} {
		if n := other.accepts.Load(); n != 0 {
			t.Fatalf("%s endpoint accepted %d connections, want 0", name, n)
		}
	}
}

func TestIPCReleaseOnReactorRestart(t *testing.T) {
	for _, tc := range []struct {
		name   string
		expire func(t *testing.T, m *Manager)
	}{
		{"command deadline", func(t *testing.T, m *Manager) {
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			if _, err := m.EmitCommand(ctx, "rpc", "run", nil); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("run command error = %v, want deadline exceeded", err)
			}
		}},
		{"render deadline", func(t *testing.T, m *Manager) {
			// Band 0 at 9 makes the fixture guest spin in Render.
			m.RenderVis("rpc", [10]float64{9}, 5, 80, 1)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newIPCFixture(t)
			srv := newIPCServer(t, "discord.sock")
			f.install(t, wasm.Manifest{
				ID: "rpc", Name: "rpc", Visualizer: true,
				Commands:    []string{"host", "run"},
				Permissions: []string{"ipc:" + srv.Path},
			})
			m := f.manager(t, "ipc:"+srv.Path)

			first := ipcConnect(t, m, "rpc", srv.Path)
			old := srv.accept(t)
			tc.expire(t, m)
			wantEOF(t, old, "after the reactor expired")
			_ = old.Close()

			second := ipcConnect(t, m, "rpc", srv.Path)
			if second == first {
				t.Fatalf("connect after restart reused ID %d", first)
			}
			_ = srv.accept(t).Close()
		})
	}
}

func TestIPCAllowlistRequired(t *testing.T) {
	f := newIPCFixture(t)
	srv := newIPCServer(t, "discord.sock")
	f.install(t, wasm.Manifest{ID: "rpc", Commands: []string{"host"}, Permissions: []string{"ipc:" + srv.Path}})
	m := f.manager(t)

	out, err := ipcCall(t.Context(), m, "rpc", "ipc.connect", ipcConnectCall(srv.Path))
	if err == nil || !strings.Contains(err.Error(), "ipc allowlist required") {
		t.Fatalf("connect without allowed_ipc = %q, %v", out, err)
	}
	srv.wantNoAccept(t, "no allowed_ipc")
}

func TestIPCRegistryNames(t *testing.T) {
	r := ipc.DefaultRegistry()
	for _, name := range []string{"connect", "read", "write", "close"} {
		if _, ok := r.Lookup(name); ok {
			t.Errorf("the protocol registry has %q, so the host call would be ambiguous", name)
		}
	}
}

func TestIPCReleaseOnReloadAndQuit(t *testing.T) {
	f := newIPCFixture(t)
	srv := newIPCServer(t, "discord.sock")
	f.install(t, wasm.Manifest{ID: "rpc", Commands: []string{"host"}, Permissions: []string{"ipc:" + srv.Path}})
	m := f.manager(t, "ipc:"+srv.Path)

	ipcConnect(t, m, "rpc", srv.Path)
	old := srv.accept(t)
	if err := m.Reload(t.Context(), "rpc"); err != nil {
		t.Fatal(err)
	}
	wantEOF(t, old, "after reload")
	_ = old.Close()

	ipcConnect(t, m, "rpc", srv.Path)
	old = srv.accept(t)
	m.Close()
	wantEOF(t, old, "after quit")
}
