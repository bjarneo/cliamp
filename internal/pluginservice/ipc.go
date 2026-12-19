package pluginservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/bjarneo/cliamp/internal/pluginipc"
	"github.com/bjarneo/cliamp/ipc"
)

const (
	maxIPCConnections   = 8
	ipcDeniedSocketBase = "cliamp.sock"
	ipcDeniedPIDBase    = "cliamp.sock.pid"
	ipcDeniedLockBase   = "cliamp.sock.lock"
)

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
	s.ipcs[id] = nil
	s.mu.Unlock()

	dialCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	conn, err := dialIPC(dialCtx, endpoint)
	cancel()

	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil || s.ctx.Err() != nil {
		delete(s.ipcs, id)
		if err == nil {
			_ = conn.Close()
			err = errors.New("plugin service closed")
		}
		return nil, err
	}
	s.ipcs[id] = conn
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
	if conn == nil {
		s.mu.Unlock()
		return nil, errors.New("ipc connection pending")
	}
	delete(s.ipcs, id)
	s.mu.Unlock()
	return success(conn.Close())
}
