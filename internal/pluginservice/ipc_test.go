package pluginservice

import (
	"encoding/json"
	"errors"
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
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket test")
	}
	dir, err := os.MkdirTemp("", "cliamp-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	t.Setenv("TMPDIR", dir)
	return dir
}

func ipcService(t *testing.T, id string, permissions ...string) *Service {
	t.Helper()
	var cfg map[string]map[string]string
	if len(permissions) > 0 {
		cfg = map[string]map[string]string{"": {"allowed_ipc": strings.Join(permissions, ",")}}
	}
	s := New(id, cfg, nil, permissions)
	t.Cleanup(s.Close)
	return s
}

func ipcListen(t *testing.T, path string) net.Listener {
	t.Helper()
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

func ipcAccept(listener net.Listener) {
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
}

func TestIPCPermissionsAndForbiddenEndpoints(t *testing.T) {
	dir := ipcTempDir(t)
	cfgDir := filepath.Join(dir, "cfg")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLIAMP_CONFIG_DIR", cfgDir)
	sock := filepath.Join(cfgDir, "cliamp.sock")
	ipcListen(t, sock)
	if err := os.Link(sock, filepath.Join(dir, "discord-ipc-0")); err != nil {
		t.Fatalf("hard-link cliamp socket: %v", err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "escape")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plain"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name        string
		permissions []string
		path        string
		want        string
	}{
		{"scoped", []string{"ipc:$TMPDIR/discord-ipc-*"}, "$TMPDIR/other.sock", "does not allow"},
		{"reserved socket", []string{"ipc:$TMPDIR/cfg/cliamp.sock"}, "$TMPDIR/cfg/cliamp.sock", "reserved"},
		{"reserved pid", []string{"ipc:$TMPDIR/cfg/cliamp.sock.pid"}, "$TMPDIR/cfg/cliamp.sock.pid", "reserved"},
		{"hard link alias", []string{"ipc:$TMPDIR/discord-ipc-*"}, "$TMPDIR/discord-ipc-0", "endpoint is reserved"},
		{"regular file", []string{"ipc:$TMPDIR/plain"}, "$TMPDIR/plain", "not a Unix socket"},
		{"missing permission", nil, "$TMPDIR/x.sock", "permission"},
		{"invalid permission", []string{"ipc:/etc/passwd"}, "$TMPDIR/x.sock", "invalid ipc permission"},
		{"symlink escape", []string{"ipc:$TMPDIR/escape"}, "$TMPDIR/escape", "outside"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := ipcService(t, tc.name, tc.permissions...)
			if err := callError(t, s, "ipc.connect", args{"path": tc.path}); !strings.Contains(err, tc.want) {
				t.Fatal(err)
			}
		})
	}
}

func TestIPCFailedConnectFreesSlot(t *testing.T) {
	ipcTempDir(t)
	s := ipcService(t, "test", "ipc:$TMPDIR/missing.sock")
	for range maxIPCConnections + 1 {
		if err := callError(t, s, "ipc.connect", args{"path": "$TMPDIR/missing.sock"}); strings.Contains(err, "limit") {
			t.Fatal(err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.ipcs) != 0 {
		t.Fatalf("%d slots stay reserved after failed connects", len(s.ipcs))
	}
}

func TestIPCConnectionLimitAndServiceClose(t *testing.T) {
	dir := ipcTempDir(t)
	sock := filepath.Join(dir, "discord.sock")
	listener := ipcListen(t, sock)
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

	s := ipcService(t, "test", "ipc:$TMPDIR/discord.sock")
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

func TestIPCClosePendingConnection(t *testing.T) {
	s := ipcService(t, "pending")
	s.mu.Lock()
	s.ipcs[1] = nil
	s.mu.Unlock()
	if err := callError(t, s, "ipc.close", args{"id": 1}); !strings.Contains(err, "pending") {
		t.Fatal(err)
	}
	s.mu.Lock()
	_, ok := s.ipcs[1]
	s.mu.Unlock()
	if !ok {
		t.Fatal("pending close removed reservation")
	}
}

func TestIPCRejectsWritableParentDirectory(t *testing.T) {
	dir := ipcTempDir(t)
	unsafe := filepath.Join(dir, "writable")
	if err := os.Mkdir(unsafe, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unsafe, 0o777); err != nil {
		t.Fatal(err)
	}
	ipcListen(t, filepath.Join(unsafe, "discord.sock"))
	s := ipcService(t, "test", "ipc:$TMPDIR/writable/discord.sock")
	if err := callError(t, s, "ipc.connect", args{"path": "$TMPDIR/writable/discord.sock"}); !strings.Contains(err, "writable parent") {
		t.Fatal(err)
	}
}

func TestIPCMalformedParameters(t *testing.T) {
	s := testService(t, "test", nil, nil)
	if _, err := s.Call(t.Context(), "ipc.connect", json.RawMessage(`{`)); err == nil {
		t.Fatal("malformed ipc.connect accepted")
	}
	if err := callError(t, s, "ipc.other", args{}); !strings.Contains(err, "unknown ipc method") {
		t.Fatal(err)
	}
	if err := callError(t, s, "ipc.close", args{"id": 1}); !strings.Contains(err, "unknown") {
		t.Fatal(err)
	}
}

func TestIPCBarePatternMatchesDirectChildrenOfAllowedRoots(t *testing.T) {
	dir := ipcTempDir(t)
	ipcAccept(ipcListen(t, filepath.Join(dir, "discord-ipc-3")))

	s := ipcService(t, "bare", "ipc:discord-ipc-*")
	if h := call(t, s, "ipc.connect", args{"path": "$TMPDIR/discord-ipc-3"}).(args); h["id"] == nil {
		t.Fatal("connect returned no id")
	}
	if err := callError(t, s, "ipc.connect", args{"path": "$TMPDIR/nested/discord-ipc-3"}); !strings.Contains(err, "does not allow") {
		t.Fatal(err)
	}
}

func TestIPCRequiresManifestAndAllowlist(t *testing.T) {
	dir := ipcTempDir(t)
	ipcAccept(ipcListen(t, filepath.Join(dir, "discord.sock")))
	const manifest = "ipc:$TMPDIR/discord.sock"
	cases := []struct {
		name        string
		cfg         map[string]map[string]string
		permissions []string
		want        string
	}{
		{"missing allowlist", nil, []string{manifest}, "allowlist"},
		{"mismatched allowlist", map[string]map[string]string{"": {"allowed_ipc": "ipc:$TMPDIR/other.sock"}}, []string{manifest}, "allowlist"},
		{"manifest mismatch", map[string]map[string]string{"": {"allowed_ipc": "ipc:$TMPDIR/discord.sock"}}, []string{"ipc:$TMPDIR/other.sock"}, "permission does not allow"},
		{"bare allowlist", map[string]map[string]string{"": {"allowed_ipc": "$TMPDIR/discord.sock"}}, []string{manifest}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := New(tc.name, tc.cfg, nil, tc.permissions)
			t.Cleanup(s.Close)
			if tc.want == "" {
				if h := call(t, s, "ipc.connect", args{"path": "$TMPDIR/discord.sock"}).(args); h["id"] == nil {
					t.Fatal("connect returned no id")
				}
				return
			}
			if err := callError(t, s, "ipc.connect", args{"path": "$TMPDIR/discord.sock"}); !strings.Contains(err, tc.want) {
				t.Fatal(err)
			}
		})
	}
}

func TestResolveAllowedIPC(t *testing.T) {
	allowedIPC := `ipc:$TMPDIR/discord-ipc-*, $XDG_RUNTIME_DIR/discord-ipc-*, \\.\pipe\discord-ipc-*, ,bad/path, ipc:`
	cfg := map[string]map[string]string{"": {"allowed_ipc": allowedIPC}}
	allowed, invalid := resolveAllowedIPC(cfg)
	if len(allowed) != 3 {
		t.Fatalf("allowed = %v, want 3 patterns", allowed)
	}
	wantInvalid := []string{"bad/path", "ipc:"}
	if strings.Join(invalid, ",") != strings.Join(wantInvalid, ",") {
		t.Fatalf("invalid = %v, want %v", invalid, wantInvalid)
	}
	if allowed, invalid := resolveAllowedIPC(nil); len(allowed) != 0 || len(invalid) != 0 {
		t.Fatalf("nil config: allowed = %v, invalid = %v", allowed, invalid)
	}
}
