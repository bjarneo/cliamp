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
	sock := ipc.DefaultSocketPath()
	return []string{sock, sock + ".pid", sock + ".lock"}
}

func newIPCPolicy() *pluginipc.Policy {
	return pluginipc.NewPolicy(cliampReservedIPCPaths(), ipcDeniedSocketBase, ipcDeniedPIDBase, ipcDeniedLockBase)
}

// resolveAllowedIPC parses [plugins] allowed_ipc as a comma-separated list of
// ipc patterns. Entries may include the ipc: prefix used by manifest grants.
func resolveAllowedIPC(pluginCfg map[string]map[string]string) (allowed []pluginipc.Pattern, invalid []string) {
	for entry := range strings.SplitSeq(pluginCfg[""]["allowed_ipc"], ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		parse := pluginipc.ParsePattern
		if strings.HasPrefix(entry, pluginipc.Prefix) {
			parse = pluginipc.ParsePermission
		}
		pattern, err := parse(entry)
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
		Path string
		ID   int64
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	switch op {
	case "connect":
		return s.ipcConnect(ctx, p.Path)
	case "close":
		return s.ipcClose(p.ID)
	}
	return nil, fmt.Errorf("unknown ipc method %q", op)
}

func (s *Service) ipcConnect(ctx context.Context, rawPath string) (any, error) {
	if s.ipcErr != nil {
		return nil, s.ipcErr
	}
	endpoint, err := s.ipcPolicy.Authorize(s.ipcPatterns, s.ipcAllowed, rawPath)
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
	s.ipcs[id] = nil
	s.mu.Unlock()

	dialCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	conn, err := dialIPC(dialCtx, endpoint)
	cancel()

	s.mu.Lock()
	if err != nil {
		delete(s.ipcs, id)
		s.mu.Unlock()
		return nil, err
	}
	if s.ctx.Err() != nil {
		delete(s.ipcs, id)
		s.mu.Unlock()
		_ = conn.Close()
		return nil, errors.New("plugin service closed")
	}
	s.ipcs[id] = conn
	s.mu.Unlock()
	return map[string]any{"id": id, "pid": os.Getpid()}, nil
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
