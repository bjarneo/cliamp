// Package pluginservice provides host calls for one installed plugin.
package pluginservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/bjarneo/cliamp/internal/pluginipc"
	"github.com/coder/websocket"
)

// Service owns the resources and the configuration of one plugin.
type Service struct {
	ctx                context.Context
	cancel             context.CancelFunc
	emit               func(string, any)
	rules              writeRules
	client             *http.Client
	allowed            []string
	store, credentials *pluginStore

	ipcPatterns []pluginipc.Pattern
	ipcAllowed  []pluginipc.Pattern
	ipcPolicy   *pluginipc.Policy
	ipcErr      error

	mu        sync.Mutex
	wg        sync.WaitGroup
	nextID    int64
	processes map[int64]context.CancelFunc
	sockets   map[int64]*websocket.Conn
	dc        map[int64]net.Conn
	ipcs      map[int64]io.ReadWriteCloser
}

// New captures the host policy and approved manifest permissions before the
// plugin starts. emit must accept concurrent events and return without waiting
// for the plugin to run.
func New(id string, cfg map[string]map[string]string, emit func(string, any), permissions []string) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	if emit == nil {
		emit = func(string, any) {}
	}
	addrs, _ := resolveAllowedPrivateAddrs(cfg)
	ipcAllowed, _ := resolveAllowedIPC(cfg)
	s := &Service{
		ctx:         ctx,
		cancel:      cancel,
		emit:        emit,
		rules:       loadWriteRules(),
		client:      newHTTPClient(addrs),
		allowed:     resolveAllowedBinaries(cfg),
		store:       newPluginStore(id),
		credentials: newCredentialStore(id),
		processes:   make(map[int64]context.CancelFunc),
		sockets:     make(map[int64]*websocket.Conn),
		ipcs:        make(map[int64]io.ReadWriteCloser),
		ipcAllowed:  ipcAllowed,
		ipcPolicy:   newIPCPolicy(),
	}
	for _, permission := range permissions {
		if !strings.HasPrefix(permission, pluginipc.Prefix) {
			continue
		}
		pattern, err := pluginipc.ParsePermission(permission)
		if err != nil {
			s.ipcErr = fmt.Errorf("invalid ipc permission %q: %w", permission, err)
			break
		}
		s.ipcPatterns = append(s.ipcPatterns, pattern)
	}
	return s
}

// Call dispatches a method after the caller checks the plugin permission.
// The call context bounds synchronous work. The service owns async handles.
func (s *Service) Call(ctx context.Context, method string, params json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		return nil, errors.New("plugin service closed")
	}
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()

	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	defer cancel()
	defer stop()
	if len(params) == 0 {
		params = json.RawMessage(`{}`)
	}
	prefix, op, _ := strings.Cut(method, ".")
	switch prefix {
	case "telegram":
		return s.telegramCall(ctx, op, params)
	case "fs":
		return s.rules.call(op, params)
	case "http":
		return s.httpCall(ctx, op, params)
	case "notify":
		if method == "notify" {
			return notify(ctx, params)
		}
	case "exec":
		return s.execCall(ctx, op, params)
	case "store":
		return s.store.call(op, params)
	case "credentials":
		return s.credentials.call(op, params)
	case "websocket":
		return s.websocketCall(ctx, op, params)
	case "ipc":
		return s.ipcCall(ctx, op, params)
	}
	return nil, fmt.Errorf("unknown plugin method %q", method)
}

// Close cancels active calls, processes and sockets and waits for their events.
func (s *Service) Close() {
	s.mu.Lock()
	s.cancel()
	for _, conn := range s.dc {
		conn.Close()
	}
	clear(s.dc)
	for _, conn := range s.ipcs {
		if conn != nil {
			conn.Close()
		}
	}
	clear(s.ipcs)
	s.mu.Unlock()
	s.wg.Wait()
	s.client.CloseIdleConnections()
}

func success(err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return true, nil
}
