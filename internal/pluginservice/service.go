// Package pluginservice provides host calls for one installed plugin.
package pluginservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/bjarneo/cliamp/internal/ytdlcookies"
	"github.com/coder/websocket"
)

// Service owns the resources and the configuration of one plugin.
type Service struct {
	ctx                context.Context
	cancel             context.CancelFunc
	emit               func(context.Context, string, any)
	rules              writeRules
	client             *http.Client
	maxBody            int64
	allowed            []string
	store, credentials *pluginStore

	ipc         ipcConfig
	browser     string
	loadCookies func(context.Context, string) (http.CookieJar, error)

	mu        sync.Mutex
	wg        sync.WaitGroup
	nextID    int64
	ipcEpoch  uint64
	processes map[int64]context.CancelFunc
	sockets   map[int64]*websocket.Conn
	dc        map[int64]net.Conn
	ipcs      map[int64]ipcConn
	sessions  map[string]*browserSession
}

// New captures the host policy and approved manifest permissions before the
// plugin starts. emit must accept concurrent events. It can wait for space in
// the queue of the plugin until ctx ends, but not for the plugin to run.
func New(id string, cfg map[string]map[string]string, emit func(ctx context.Context, name string, data any), permissions []string) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	if emit == nil {
		emit = func(context.Context, string, any) {}
	}
	addrs, _ := resolveAllowedPrivateAddrs(cfg)
	timeout, maxBody := requestTimeout, int64(maxResponseBody)
	if slices.Contains(permissions, "provider") {
		timeout, maxBody = providerRequestTimeout, maxProviderResponseBody
	}
	return &Service{
		browser:     cfg[id]["cookies_from"],
		loadCookies: ytdlcookies.FromBrowser,
		sessions:    make(map[string]*browserSession),
		ctx:         ctx,
		cancel:      cancel,
		emit:        emit,
		rules:       loadWriteRules(),
		client:      newHTTPClient(addrs, timeout),
		maxBody:     maxBody,
		allowed:     resolveAllowedBinaries(cfg),
		store:       newPluginStore(id),
		credentials: newCredentialStore(id),
		ipc:         newIPCConfig(cfg, permissions),
		processes:   make(map[int64]context.CancelFunc),
		sockets:     make(map[int64]*websocket.Conn),
		ipcs:        make(map[int64]ipcConn),
	}
}

// Call dispatches a method after the caller checks the plugin permission.
// The call context bounds synchronous work. The service owns async handles.
func (s *Service) Call(ctx context.Context, method string, params json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		// An opted-in browser GET must also clear its cached session when the
		// caller canceled before dispatch. Ordinary calls keep their fast path.
		var p httpParams
		if json.Unmarshal(params, &p) != nil || !p.BrowserCookies || (method != "http.get" && !(method == "http.request" && strings.EqualFold(p.Method, "GET"))) {
			return nil, err
		}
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

// ReleaseConnections clears browser sessions and closes the Telegram, WebSocket
// and IPC connections of a guest instance that ended. The next instance does
// not know their IDs.
func (s *Service) ReleaseConnections() {
	s.mu.Lock()
	s.ipcEpoch++
	dc, sockets, ipcs := s.dc, s.sockets, s.ipcs
	s.dc = nil
	s.sockets = make(map[int64]*websocket.Conn)
	s.ipcs = make(map[int64]ipcConn)
	s.sessions = make(map[string]*browserSession)
	s.mu.Unlock()
	for _, conn := range dc {
		conn.Close()
	}
	for _, conn := range sockets {
		if conn != nil {
			conn.CloseNow()
		}
	}
	for _, conn := range ipcs {
		if conn != nil {
			conn.Close()
		}
	}
}

// Close cancels active calls, processes and sockets and waits for their events.
func (s *Service) Close() {
	s.mu.Lock()
	s.cancel()
	s.mu.Unlock()
	s.ReleaseConnections()
	s.wg.Wait()
	s.client.CloseIdleConnections()
}

func success(err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return true, nil
}
