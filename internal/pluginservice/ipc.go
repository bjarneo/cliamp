package pluginservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/bjarneo/cliamp/internal/pluginipc"
	"github.com/bjarneo/cliamp/ipc"
)

const (
	maxIPCConnections   = 8
	maxIPCBytes         = 1 << 20
	defaultIPCReadBytes = 4096
	defaultIPCReadWait  = 100 * time.Millisecond
	ipcDeniedSocketBase = "cliamp.sock"
	ipcDeniedPIDBase    = "cliamp.sock.pid"
	ipcDeniedLockBase   = "cliamp.sock.lock"
)

// ipcConn is satisfied by net.Conn and *os.File (Windows named pipes).
type ipcConn interface {
	io.ReadWriteCloser
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}

func cliampReservedIPCPaths() []string {
	sock := ipc.DefaultSocketPath()
	return []string{sock, sock + ".pid", sock + ".lock"}
}

func newIPCPolicy() *pluginipc.Policy {
	return pluginipc.NewPolicy(cliampReservedIPCPaths(), ipcDeniedSocketBase, ipcDeniedPIDBase, ipcDeniedLockBase)
}

type ipcConfig struct {
	policy   *pluginipc.Policy
	manifest []pluginipc.Pattern
	allowed  []pluginipc.Pattern
	err      error
}

func newIPCConfig(pluginCfg map[string]map[string]string, permissions []string) ipcConfig {
	allowed, _ := resolveAllowedIPC(pluginCfg)
	cfg := ipcConfig{policy: newIPCPolicy(), allowed: allowed}
	for _, permission := range permissions {
		if !strings.HasPrefix(permission, pluginipc.Prefix) {
			continue
		}
		pattern, err := pluginipc.ParsePermission(permission)
		if err != nil {
			cfg.err = fmt.Errorf("invalid ipc permission %q: %w", permission, err)
			break
		}
		cfg.manifest = append(cfg.manifest, pattern)
	}
	return cfg
}

// resolveAllowedIPC parses [plugins] allowed_ipc as a comma-separated list of
// ipc patterns. Entries may include the ipc: prefix used by manifest grants.
func resolveAllowedIPC(pluginCfg map[string]map[string]string) (allowed []pluginipc.Pattern, invalid []string) {
	for entry := range strings.SplitSeq(pluginCfg[""]["allowed_ipc"], ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		permission := entry
		if !strings.HasPrefix(permission, pluginipc.Prefix) {
			permission = pluginipc.Prefix + permission
		}
		pattern, err := pluginipc.ParsePermission(permission)
		if err != nil {
			invalid = append(invalid, entry)
			continue
		}
		allowed = append(allowed, pattern)
	}
	return allowed, invalid
}

func (s *Service) ipcCall(ctx context.Context, op string, params json.RawMessage) (any, error) {
	var p struct {
		Path      string
		ID        int64
		MaxBytes  int `json:"max_bytes"`
		TimeoutMS int `json:"timeout_ms"`
		Data      []byte
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	switch op {
	case "connect":
		return s.ipcConnect(ctx, p.Path)
	case "read":
		return s.ipcRead(ctx, p.ID, p.MaxBytes, p.TimeoutMS)
	case "write":
		return s.ipcWrite(ctx, p.ID, p.Data, p.TimeoutMS)
	case "close":
		return s.ipcClose(p.ID)
	}
	return nil, fmt.Errorf("unknown ipc method %q", op)
}

func ipcTimeout(timeoutMS int, fallback time.Duration) (time.Duration, error) {
	if timeoutMS == 0 {
		return fallback, nil
	}
	maxMS := requestTimeout.Milliseconds()
	if timeoutMS < 0 || int64(timeoutMS) > maxMS {
		return 0, fmt.Errorf("ipc timeout must be between 1 and %d ms", maxMS)
	}
	return time.Duration(timeoutMS) * time.Millisecond, nil
}

func ipcDeadline(ctx context.Context, timeout time.Duration) time.Time {
	deadline := time.Now().Add(timeout)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		return end
	}
	return deadline
}

// setIPCTimeout sets one deadline for one direction of a connection and moves
// it to now when ctx ends. A connection has 1 read deadline and 1 write
// deadline. Two calls in the same direction on 1 ID would share the deadline.
// The plugin worker runs 1 host call at a time, so this cannot occur. The
// function adds no guard. The returned function waits for a cancel callback
// that already started.
func setIPCTimeout(ctx context.Context, set func(time.Time) error, timeout time.Duration) (func(), error) {
	if err := set(ipcDeadline(ctx, timeout)); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		_ = set(time.Now())
	})
	return func() {
		if !stop() {
			<-done
		}
	}, nil
}

func (s *Service) ipcConnect(ctx context.Context, rawPath string) (any, error) {
	if s.ipc.err != nil {
		return nil, s.ipc.err
	}
	endpoint, err := s.ipc.policy.Authorize(s.ipc.manifest, s.ipc.allowed, rawPath)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Reserve a slot before dialing so concurrent calls respect the cap.
	s.mu.Lock()
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		return nil, errors.New("plugin service closed")
	}
	if len(s.ipcs) >= maxIPCConnections {
		s.mu.Unlock()
		return nil, errors.New("ipc connection limit reached")
	}
	s.nextID++
	id := s.nextID
	epoch := s.ipcEpoch
	s.ipcs[id] = nil
	s.mu.Unlock()

	dialCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	conn, err := dialIPC(dialCtx, endpoint)
	cancel()

	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		delete(s.ipcs, id)
		return nil, err
	}
	if s.ctx.Err() != nil || s.ipcEpoch != epoch {
		delete(s.ipcs, id)
		_ = conn.Close()
		if s.ctx.Err() != nil {
			return nil, errors.New("plugin service closed")
		}
		return nil, errors.New("ipc connections released")
	}
	s.ipcs[id] = conn
	return map[string]any{"id": id, "pid": os.Getpid()}, nil
}

// ReleaseIPC closes the IPC connections owned by the current guest instance.
// The replacement guest starts with no connection IDs.
func (s *Service) ReleaseIPC() {
	s.mu.Lock()
	s.ipcEpoch++
	conns := s.ipcs
	s.ipcs = make(map[int64]ipcConn)
	s.mu.Unlock()
	for _, conn := range conns {
		if conn != nil {
			_ = conn.Close()
		}
	}
}

func (s *Service) ipcByID(id int64) (ipcConn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return nil, errors.New("plugin service closed")
	}
	conn := s.ipcs[id]
	if conn == nil {
		return nil, errors.New("unknown ipc connection id")
	}
	return conn, nil
}

func (s *Service) dropIPC(id int64, conn ipcConn) {
	s.mu.Lock()
	if s.ipcs[id] == conn {
		delete(s.ipcs, id)
	}
	s.mu.Unlock()
	_ = conn.Close()
}

func (s *Service) ipcRead(ctx context.Context, id int64, maxBytes, timeoutMS int) (any, error) {
	if maxBytes == 0 {
		maxBytes = defaultIPCReadBytes
	}
	if maxBytes < 1 || maxBytes > maxIPCBytes {
		return nil, fmt.Errorf("max_bytes must be between 1 and %d", maxIPCBytes)
	}
	timeout, err := ipcTimeout(timeoutMS, defaultIPCReadWait)
	if err != nil {
		return nil, err
	}
	conn, err := s.ipcByID(id)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	release, err := setIPCTimeout(ctx, conn.SetReadDeadline, timeout)
	if err != nil {
		return nil, err
	}
	defer release()

	buf := make([]byte, maxBytes)
	n, err := conn.Read(buf)
	if n > 0 || errors.Is(err, io.EOF) {
		return map[string]any{"data": buf[:n], "eof": errors.Is(err, io.EOF)}, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err == nil || isIPCTimeout(err) {
		return map[string]any{"data": []byte{}, "eof": false}, nil
	}
	return nil, err
}

func (s *Service) ipcWrite(ctx context.Context, id int64, data []byte, timeoutMS int) (any, error) {
	if len(data) < 1 || len(data) > maxIPCBytes {
		return nil, fmt.Errorf("ipc write needs 1 to %d bytes of data", maxIPCBytes)
	}
	timeout, err := ipcTimeout(timeoutMS, requestTimeout)
	if err != nil {
		return nil, err
	}
	conn, err := s.ipcByID(id)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	release, err := setIPCTimeout(ctx, conn.SetWriteDeadline, timeout)
	if err != nil {
		return nil, err
	}
	defer release()

	written := 0
	for written < len(data) {
		n, err := conn.Write(data[written:])
		written += n
		if err != nil {
			switch {
			case ctx.Err() != nil:
				err = ctx.Err()
			case isIPCTimeout(err):
				err = errors.New("ipc write timed out")
			}
			return nil, s.failIPCWrite(id, conn, written, err)
		}
		if n == 0 {
			return nil, s.failIPCWrite(id, conn, written, io.ErrShortWrite)
		}
	}
	return true, nil
}

// failIPCWrite returns the error of a failed write. After a partial write the
// peer holds a part of a frame, so the function closes the connection and
// wraps the error. A failure before the first byte keeps the connection. When
// the error is io.ErrShortWrite, the function closes the connection in both
// cases.
func (s *Service) failIPCWrite(id int64, conn ipcConn, written int, err error) error {
	if written > 0 {
		s.dropIPC(id, conn)
		return fmt.Errorf("ipc connection closed after a partial write: %w", err)
	}
	if errors.Is(err, io.ErrShortWrite) {
		s.dropIPC(id, conn)
	}
	return err
}

func (s *Service) ipcClose(id int64) (any, error) {
	s.mu.Lock()
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		return nil, errors.New("plugin service closed")
	}
	conn, ok := s.ipcs[id]
	if !ok {
		s.mu.Unlock()
		return nil, errors.New("unknown ipc connection id")
	}
	if conn == nil {
		s.mu.Unlock()
		return nil, errors.New("ipc connection pending")
	}
	delete(s.ipcs, id)
	s.mu.Unlock()
	return success(conn.Close())
}

func isIPCTimeout(err error) bool {
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var timeout interface{ Timeout() bool }
	return errors.As(err, &timeout) && timeout.Timeout()
}
