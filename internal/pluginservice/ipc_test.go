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
	"sync"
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

func TestIPCReleaseClosesConnections(t *testing.T) {
	dir := ipcTempDir(t)
	sock := filepath.Join(dir, "discord.sock")
	listener := ipcListen(t, sock)
	accepted := make(chan net.Conn, 2)
	go func() {
		for range 2 {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted <- conn
		}
	}()

	s := ipcService(t, "test", "ipc:$TMPDIR/discord.sock")
	ids := make([]any, 0, 2)
	for range 2 {
		h := call(t, s, "ipc.connect", args{"path": "$TMPDIR/discord.sock"}).(args)
		ids = append(ids, h["id"])
	}
	conns := make([]net.Conn, 0, 2)
	for range 2 {
		select {
		case conn := <-accepted:
			conns = append(conns, conn)
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for accepted connections")
		}
	}
	s.ReleaseConnections()
	for _, conn := range conns {
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		_, err := conn.Read(make([]byte, 1))
		if err == nil {
			t.Fatal("connection still open after ReleaseConnections")
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			t.Fatal("connection still open after ReleaseConnections")
		}
		_ = conn.Close()
	}
	for _, id := range ids {
		if err := callError(t, s, "ipc.close", args{"id": id}); !strings.Contains(err, "unknown") {
			t.Fatal(err)
		}
	}
	if h := call(t, s, "ipc.connect", args{"path": "$TMPDIR/discord.sock"}).(args); h["id"] == nil {
		t.Fatal("connect after ReleaseConnections returned no id")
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

func TestIPCCallsReadWriteClose(t *testing.T) {
	dir := ipcTempDir(t)
	sock := filepath.Join(dir, "discord-ipc-0")
	listener := ipcListen(t, sock)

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

	s := ipcService(t, "test", "ipc:$TMPDIR/discord-ipc-*")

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

	if got := call(t, s, "ipc.close", args{"id": id}); got != true {
		t.Fatalf("close = %v, want true", got)
	}
	if err := callError(t, s, "ipc.read", args{"id": id}); !strings.Contains(err, "unknown") {
		t.Fatal(err)
	}
}

// deadlineIPCConn blocks a Read until a deadline in the past ends it.
type deadlineIPCConn struct {
	partialIPCConn
	entered chan struct{}
	expired chan struct{}
	once    sync.Once
}

func (c *deadlineIPCConn) Read([]byte) (int, error) {
	close(c.entered)
	<-c.expired
	return 0, os.ErrDeadlineExceeded
}

func (c *deadlineIPCConn) SetReadDeadline(deadline time.Time) error {
	if !deadline.After(time.Now()) {
		c.once.Do(func() { close(c.expired) })
	}
	return nil
}

// Close ends a blocked Read, so Service.Close does not wait for it.
func (c *deadlineIPCConn) Close() error {
	c.once.Do(func() { close(c.expired) })
	return c.partialIPCConn.Close()
}

func TestIPCReadHonorsCancellation(t *testing.T) {
	s := New("test", nil, nil, nil)
	t.Cleanup(s.Close)
	conn := &deadlineIPCConn{entered: make(chan struct{}), expired: make(chan struct{})}
	s.mu.Lock()
	s.ipcs[1] = conn
	s.mu.Unlock()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		params, _ := json.Marshal(args{"id": 1, "max_bytes": 16, "timeout_ms": 5000})
		_, err := s.Call(ctx, "ipc.read", params)
		done <- err
	}()
	select {
	case <-conn.entered:
	case err := <-done:
		t.Fatalf("the read ended before it blocked: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("the read did not block")
	}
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

// readDeadlineIPCConn wraps a real connection and signals on the first
// SetReadDeadline call, which ipc.read makes before it blocks in Read.
type readDeadlineIPCConn struct {
	ipcConn
	set  chan struct{}
	once sync.Once
}

func (c *readDeadlineIPCConn) SetReadDeadline(deadline time.Time) error {
	c.once.Do(func() { close(c.set) })
	return c.ipcConn.SetReadDeadline(deadline)
}

// TestIPCReadCancelEndsBlockedRealRead cancels a read on a real socket. The
// peer sends no data. The cancel can come before or during the Read. In both
// cases the cancel moves the read deadline to now, so the read returns the
// context error.
func TestIPCReadCancelEndsBlockedRealRead(t *testing.T) {
	s, id, _ := ipcPeer(t)
	connID := id.(int64)
	s.mu.Lock()
	conn := &readDeadlineIPCConn{ipcConn: s.ipcs[connID], set: make(chan struct{})}
	s.ipcs[connID] = conn
	s.mu.Unlock()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		params, _ := json.Marshal(args{"id": connID, "max_bytes": 16, "timeout_ms": 5000})
		_, err := s.Call(ctx, "ipc.read", params)
		done <- err
	}()
	select {
	case <-conn.set:
	case err := <-done:
		t.Fatalf("the read ended before it set a deadline: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("the read did not set a deadline")
	}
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

func TestIPCTimeoutValidation(t *testing.T) {
	if got, err := ipcTimeout(0, defaultIPCReadWait); err != nil || got != defaultIPCReadWait {
		t.Fatalf("default timeout = %v, %v", got, err)
	}
	if got, err := ipcTimeout(50, requestTimeout); err != nil || got != 50*time.Millisecond {
		t.Fatalf("50 ms timeout = %v, %v", got, err)
	}
	for _, ms := range []int{-1, 5001} {
		if _, err := ipcTimeout(ms, requestTimeout); err == nil {
			t.Errorf("ipcTimeout(%d) accepted an invalid timeout", ms)
		}
	}
}

func TestIPCDefaultDeadlinePreservesShortContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	deadline := ipcDeadline(ctx, 100*time.Millisecond)
	if !deadline.After(start) {
		t.Fatalf("deadline %v is not after %v", deadline, start)
	}
	if end, ok := ctx.Deadline(); !ok || deadline.After(end) {
		t.Fatalf("deadline %v exceeds context deadline %v", deadline, end)
	}
}

type partialIPCConn struct {
	closed                      bool
	readDeadline, writeDeadline time.Time
}

func (c *partialIPCConn) Read([]byte) (int, error) { return 0, io.EOF }
func (c *partialIPCConn) Write(p []byte) (int, error) {
	if len(p) > 1 {
		return 1, errors.New("write failed after one byte")
	}
	return len(p), nil
}
func (c *partialIPCConn) SetReadDeadline(deadline time.Time) error {
	c.readDeadline = deadline
	return nil
}
func (c *partialIPCConn) SetWriteDeadline(deadline time.Time) error {
	c.writeDeadline = deadline
	return nil
}
func (c *partialIPCConn) Close() error {
	c.closed = true
	return nil
}

func TestIPCWritePartialFailureDropsConnection(t *testing.T) {
	s := New("test", nil, nil, nil)
	t.Cleanup(s.Close)
	conn := &partialIPCConn{}
	s.mu.Lock()
	s.ipcs[1] = conn
	s.mu.Unlock()
	if err := callError(t, s, "ipc.write", args{"id": 1, "data": "aGVsbG8="}); !strings.Contains(err, "write failed") {
		t.Fatal(err)
	}
	if !conn.closed {
		t.Fatal("partial write left the connection open")
	}
	if err := callError(t, s, "ipc.read", args{"id": 1}); !strings.Contains(err, "unknown") {
		t.Fatal(err)
	}
}

func TestIPCReadWriteDeadlinesAreIndependent(t *testing.T) {
	s := New("test", nil, nil, nil)
	t.Cleanup(s.Close)
	conn := &partialIPCConn{}
	s.mu.Lock()
	s.ipcs[1] = conn
	s.mu.Unlock()

	if got := call(t, s, "ipc.write", args{"id": 1, "data": "YQ=="}); got != true {
		t.Fatalf("write = %v, want true", got)
	}
	writeDeadline := conn.writeDeadline
	if writeDeadline.IsZero() {
		t.Fatal("write did not set a write deadline")
	}
	call(t, s, "ipc.read", args{"id": 1, "max_bytes": 16})
	if conn.readDeadline.IsZero() {
		t.Fatal("read did not set a read deadline")
	}
	if !conn.writeDeadline.Equal(writeDeadline) {
		t.Fatalf("read changed write deadline from %v to %v", writeDeadline, conn.writeDeadline)
	}
}

type cancelIPCConn struct {
	partialIPCConn
	cancel           context.CancelFunc
	entered, release chan struct{}
	closed           chan struct{}
	closeOnce        sync.Once
	releaseOnce      sync.Once
}

func (c *cancelIPCConn) Read([]byte) (int, error) {
	c.cancel()
	select {
	case <-c.entered:
		return 1, nil
	case <-c.closed:
		return 0, net.ErrClosed
	}
}

// Close ends a blocked Read, so Service.Close does not wait for it.
func (c *cancelIPCConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return c.partialIPCConn.Close()
}

func (c *cancelIPCConn) free() { c.releaseOnce.Do(func() { close(c.release) }) }

func (c *cancelIPCConn) SetReadDeadline(deadline time.Time) error {
	if !deadline.After(time.Now()) {
		close(c.entered)
		<-c.release
	}
	return nil
}

func TestIPCReadWaitsForCancelCallback(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	conn := &cancelIPCConn{cancel: cancel, entered: make(chan struct{}), release: make(chan struct{}), closed: make(chan struct{})}
	s := New("test", nil, nil, nil)
	t.Cleanup(s.Close)
	t.Cleanup(conn.free)
	s.mu.Lock()
	s.ipcs[1] = conn
	s.mu.Unlock()

	params, err := json.Marshal(args{"id": 1, "max_bytes": 16, "timeout_ms": 5000})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.Call(ctx, "ipc.read", params)
		done <- err
	}()
	select {
	case <-conn.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not move the read deadline")
	}
	select {
	case err := <-done:
		t.Fatalf("read returned before cancel callback finished: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	conn.free()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ipc.read did not return after cancellation")
	}
}

func TestIPCReadWriteRejectBadParameters(t *testing.T) {
	s := New("test", nil, nil, nil)
	t.Cleanup(s.Close)
	conn := &partialIPCConn{}
	s.mu.Lock()
	s.ipcs[1] = conn
	s.ipcs[2] = nil // a dial that has not ended
	s.mu.Unlock()

	tests := []struct {
		name, method string
		params       args
		want         string
	}{
		{"read size over the limit", "ipc.read", args{"id": 1, "max_bytes": maxIPCBytes + 1}, "max_bytes must be between"},
		{"read size below 1", "ipc.read", args{"id": 1, "max_bytes": -1}, "max_bytes must be between"},
		{"read timeout over the limit", "ipc.read", args{"id": 1, "timeout_ms": 5001}, "ipc timeout must be between"},
		{"read timeout below 0", "ipc.read", args{"id": 1, "timeout_ms": -1}, "ipc timeout must be between"},
		{"write size over the limit", "ipc.write", args{"id": 1, "data": make([]byte, maxIPCBytes+1)}, "ipc write needs 1 to 1048576 bytes of data"},
		{"write with no data key", "ipc.write", args{"id": 1}, "ipc write needs 1 to"},
		{"write with null data", "ipc.write", args{"id": 1, "data": nil}, "ipc write needs 1 to"},
		{"write with empty data", "ipc.write", args{"id": 1, "data": ""}, "ipc write needs 1 to"},
		{"write timeout over the limit", "ipc.write", args{"id": 1, "data": "YQ==", "timeout_ms": 5001}, "ipc timeout must be between"},
		{"read of an unknown ID", "ipc.read", args{"id": 99}, "unknown ipc connection id"},
		{"write to an unknown ID", "ipc.write", args{"id": 99, "data": "YQ=="}, "unknown ipc connection id"},
		{"read of a negative ID", "ipc.read", args{"id": -1}, "unknown ipc connection id"},
		{"read of a pending ID", "ipc.read", args{"id": 2}, "unknown ipc connection id"},
		{"write to a pending ID", "ipc.write", args{"id": 2, "data": "YQ=="}, "unknown ipc connection id"},
		{"ID that is not an integer", "ipc.read", args{"id": 1.5}, "cannot unmarshal"},
		{"data that is not base64", "ipc.write", args{"id": 1, "data": "%"}, "illegal base64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := callError(t, s, tt.method, tt.params); !strings.Contains(err, tt.want) {
				t.Fatal(err)
			}
		})
	}
	if conn.closed || !conn.readDeadline.IsZero() || !conn.writeDeadline.IsZero() {
		t.Fatal("a refused call reached the connection")
	}
}

// scriptIPCConn returns 1 fixed result from each Write.
type scriptIPCConn struct {
	partialIPCConn
	n   int
	err error
}

func (c *scriptIPCConn) Write([]byte) (int, error) { return c.n, c.err }

func TestIPCWriteErrorDropsOnlyAfterProgress(t *testing.T) {
	tests := []struct {
		name     string
		n        int
		err      error
		want     string
		wantDrop bool
	}{
		{"timeout before the first byte", 0, os.ErrDeadlineExceeded, "ipc write timed out", false},
		{"timeout after 1 byte", 1, os.ErrDeadlineExceeded, "ipc connection closed after a partial write: ipc write timed out", true},
		{"error before the first byte", 0, errors.New("broken pipe"), "broken pipe", false},
		{"no progress and no error", 0, nil, "short write", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := New("test", nil, nil, nil)
			t.Cleanup(s.Close)
			conn := &scriptIPCConn{n: tt.n, err: tt.err}
			s.mu.Lock()
			s.ipcs[1] = conn
			s.mu.Unlock()
			if err := callError(t, s, "ipc.write", args{"id": 1, "data": "aGVsbG8="}); !strings.Contains(err, tt.want) {
				t.Fatal(err)
			}
			s.mu.Lock()
			_, open := s.ipcs[1]
			s.mu.Unlock()
			if open == tt.wantDrop || conn.closed != tt.wantDrop {
				t.Fatalf("open = %v, closed = %v, want drop = %v", open, conn.closed, tt.wantDrop)
			}
		})
	}
}

// ipcPeer connects a service to a socket. It returns the service, the ID and
// the server side of the connection. The server side does nothing by itself.
func ipcPeer(t *testing.T) (*Service, any, net.Conn) {
	t.Helper()
	dir := ipcTempDir(t)
	listener := ipcListen(t, filepath.Join(dir, "discord.sock"))
	accepted := make(chan net.Conn, 1)
	go func() {
		if conn, err := listener.Accept(); err == nil {
			accepted <- conn
		}
	}()
	s := ipcService(t, "test", "ipc:$TMPDIR/discord.sock")
	id := call(t, s, "ipc.connect", args{"path": "$TMPDIR/discord.sock"}).(args)["id"]
	select {
	case peer := <-accepted:
		t.Cleanup(func() { _ = peer.Close() })
		return s, id, peer
	case <-time.After(2 * time.Second):
		t.Fatal("the listener saw no connection")
		return nil, nil, nil
	}
}

// blockIPCConn blocks a Read until Close.
type blockIPCConn struct {
	partialIPCConn
	entered, done chan struct{}
	once          sync.Once
}

func (c *blockIPCConn) Read([]byte) (int, error) {
	close(c.entered)
	<-c.done
	return 0, net.ErrClosed
}

func (c *blockIPCConn) Close() error {
	c.once.Do(func() { close(c.done) })
	return nil
}

func TestIPCServiceCloseEndsBlockedRead(t *testing.T) {
	s := New("test", nil, nil, nil)
	conn := &blockIPCConn{entered: make(chan struct{}), done: make(chan struct{})}
	s.mu.Lock()
	s.ipcs[1] = conn
	s.mu.Unlock()
	params, err := json.Marshal(args{"id": 1, "timeout_ms": 5000})
	if err != nil {
		t.Fatal(err)
	}
	read := make(chan error, 1)
	go func() {
		_, err := s.Call(context.Background(), "ipc.read", params)
		read <- err
	}()
	select {
	case <-conn.entered:
	case err := <-read:
		t.Fatalf("the read ended before it blocked: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("the read did not block")
	}
	closed := make(chan struct{})
	go func() {
		s.Close()
		close(closed)
	}()
	select {
	case err := <-read:
		if err == nil {
			t.Fatal("the read returned no error after Close")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ipc.read did not return after Close")
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not return")
	}
}

func TestIPCWriteHonorsCancellation(t *testing.T) {
	s, id, peer := ipcPeer(t)
	// The peer reads 1 byte only, so 1 MiB fills the socket buffer and the
	// write waits with a part of the data sent.
	params, err := json.Marshal(args{"id": id, "data": make([]byte, maxIPCBytes), "timeout_ms": 5000})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.Call(ctx, "ipc.write", params)
		done <- err
	}()
	_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadFull(peer, make([]byte, 1)); err != nil {
		t.Fatalf("the peer got no data: %v", err)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "closed after a partial write") {
			t.Fatalf("write error = %v, want a partial write error that wraps context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ipc.write did not return after cancellation")
	}
	// A part of the frame reached the peer, so the service closed the connection.
	if err := callError(t, s, "ipc.read", args{"id": id}); !strings.Contains(err, "unknown") {
		t.Fatal(err)
	}
}
