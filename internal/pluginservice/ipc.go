package pluginservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/pluginipc"
	"github.com/bjarneo/cliamp/ipc"
)

const (
	maxIPCConnections   = 8
	maxIPCBytes         = 1 << 20
	defaultIPCReadBytes = 4096
	defaultIPCReadWait  = 100 * time.Millisecond
	ipcDeadlineMargin   = 75 * time.Millisecond
	ipcDeniedSocketBase = "cliamp.sock"
	ipcDeniedPIDBase    = "cliamp.sock.pid"
	ipcDeniedLockBase   = "cliamp.sock.lock"
)

// ipcConn is satisfied by net.Conn and *os.File (Windows named pipes).
type ipcConn interface {
	io.ReadWriteCloser
	SetDeadline(time.Time) error
}

func cliampReservedIPCPaths() []string {
	var paths []string
	if dir, err := appdir.Dir(); err == nil {
		paths = append(paths, filepath.Join(dir, ipcDeniedSocketBase), filepath.Join(dir, ipcDeniedPIDBase), filepath.Join(dir, ipcDeniedLockBase))
	}
	sock := ipc.DefaultSocketPath()
	return append(paths, sock, sock+".pid", sock+".lock")
}

func newIPCPolicy() *pluginipc.Policy {
	return pluginipc.NewPolicy(cliampReservedIPCPaths(), ipcDeniedSocketBase, ipcDeniedPIDBase, ipcDeniedLockBase)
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
		return s.ipcConnect(ctx, p.Path, p.TimeoutMS)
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
	if timeoutMS < 0 {
		return 0, errors.New("timeout_ms cannot be negative")
	}
	if timeoutMS == 0 {
		return fallback, nil
	}
	maxMS := requestTimeout.Milliseconds()
	if int64(timeoutMS) > maxMS {
		return 0, fmt.Errorf("ipc timeout exceeds %d ms", maxMS)
	}
	return time.Duration(timeoutMS) * time.Millisecond, nil
}

func ipcDeadline(ctx context.Context, timeout time.Duration) time.Time {
	deadline := time.Now().Add(timeout)
	end, ok := ctx.Deadline()
	if !ok {
		return deadline
	}
	remaining := time.Until(end)
	if remaining <= 0 {
		return end
	}
	margin := ipcDeadlineMargin
	if quarter := remaining / 4; quarter < margin {
		margin = quarter
	}
	limit := end.Add(-margin)
	if limit.Before(deadline) {
		deadline = limit
	}
	return deadline
}

func watchIPCDeadline(ctx context.Context, conn ipcConn) func() {
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = conn.SetDeadline(time.Now())
		close(done)
	})
	return func() {
		if !stop() {
			<-done
		}
	}
}

func (s *Service) ipcConnect(ctx context.Context, rawPath string, timeoutMS int) (any, error) {
	if s.ipcErr != nil {
		return nil, s.ipcErr
	}
	if len(s.ipcPatterns) == 0 {
		return nil, errors.New("ipc permission required")
	}
	endpoint, err := s.ipcPolicy.Allow(s.ipcPatterns, rawPath)
	if err != nil {
		return nil, err
	}
	timeout, err := ipcTimeout(timeoutMS, requestTimeout)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	deadline := ipcDeadline(ctx, timeout)
	if !deadline.After(time.Now()) {
		return nil, context.DeadlineExceeded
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

	dialCtx, cancel := context.WithDeadline(ctx, deadline)
	conn, err := dialIPC(dialCtx, endpoint)
	cancel()

	s.mu.Lock()
	if err != nil {
		delete(s.ipcs, id)
		s.mu.Unlock()
		return nil, err
	}
	if s.ctx.Err() != nil || s.ipcEpoch != epoch {
		delete(s.ipcs, id)
		s.mu.Unlock()
		_ = conn.Close()
		if s.ctx.Err() != nil {
			return nil, errors.New("plugin service closed")
		}
		return nil, errors.New("ipc connections released")
	}
	s.ipcs[id] = conn
	s.mu.Unlock()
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

func (s *Service) dropIPC(id int64, conn ipcConn) {
	s.mu.Lock()
	if s.ipcs[id] == conn {
		delete(s.ipcs, id)
	}
	s.mu.Unlock()
	_ = conn.Close()
}

func (s *Service) ipcConn(id int64) (ipcConn, error) {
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
	conn, err := s.ipcConn(id)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(ipcDeadline(ctx, timeout)); err != nil {
		return nil, err
	}
	// Wake a blocked read when the call context ends.
	stop := watchIPCDeadline(ctx, conn)
	defer stop()

	buf := make([]byte, maxBytes)
	n, err := conn.Read(buf)
	if n > 0 {
		return map[string]any{"data": buf[:n], "eof": errors.Is(err, io.EOF)}, nil
	}
	if err == nil || isIPCTimeout(err) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return map[string]any{"data": []byte{}, "eof": false}, nil
	}
	if errors.Is(err, io.EOF) {
		return map[string]any{"data": []byte{}, "eof": true}, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, err
}

func (s *Service) ipcWrite(ctx context.Context, id int64, data []byte, timeoutMS int) (any, error) {
	if len(data) > maxIPCBytes {
		return nil, fmt.Errorf("ipc write exceeds %d bytes", maxIPCBytes)
	}
	timeout, err := ipcTimeout(timeoutMS, requestTimeout)
	if err != nil {
		return nil, err
	}
	conn, err := s.ipcConn(id)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	deadline := ipcDeadline(ctx, timeout)
	if !deadline.After(time.Now()) {
		return nil, context.DeadlineExceeded
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, err
	}
	// Wake a blocked write when the call context ends.
	stop := watchIPCDeadline(ctx, conn)
	defer stop()

	written := 0
	for written < len(data) {
		n, err := conn.Write(data[written:])
		written += n
		if err != nil {
			if written > 0 {
				// A partial frame reached the peer; the guest must reconnect.
				s.dropIPC(id, conn)
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if isIPCTimeout(err) {
				return nil, errors.New("ipc write timed out")
			}
			return nil, err
		}
		if n == 0 {
			s.dropIPC(id, conn)
			return nil, io.ErrShortWrite
		}
	}
	return true, nil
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
	delete(s.ipcs, id)
	s.mu.Unlock()
	if conn == nil {
		return true, nil
	}
	return success(conn.Close())
}

func isIPCTimeout(err error) bool {
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var timeout interface{ Timeout() bool }
	return errors.As(err, &timeout) && timeout.Timeout()
}
