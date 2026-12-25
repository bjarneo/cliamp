package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/fileutil"
)

const (
	maxConcurrentConns = 64
	drainTimeout       = time.Second
)

// Call is one call that the server hands to the runtime. The runtime starts
// the job with Jobs.Start and ends it with Jobs.Succeed, Jobs.Fail or
// Jobs.Cancel.
type Call struct {
	Method string
	Params Params
	Jobs   *JobStore
	JobID  string
}

// Start starts the job of the call and returns the job context. It returns
// nil when the job ended before it started, for example when its client
// canceled it.
func (c Call) Start() context.Context {
	if c.Jobs == nil || c.JobID == "" {
		return nil
	}
	ctx, err := c.Jobs.Start(c.JobID)
	if err != nil || ctx.Err() != nil {
		return nil
	}
	return ctx
}

// Finish ends the job of the call with failure when it is set. Otherwise it
// ends the job with result, encoded as JSON.
func (c Call) Finish(result any, failure *Error) {
	if failure != nil {
		if err := c.Jobs.Fail(c.JobID, failure); errors.Is(err, ErrInvalidJobResult) {
			_ = c.Jobs.Fail(c.JobID, Errorf(CodeInternal, "the runtime returned an invalid error"))
		}
		return
	}
	data, err := json.Marshal(result)
	if err != nil {
		_ = c.Jobs.Fail(c.JobID, Errorf(CodeInternal, "encode the result: %v", err))
		return
	}
	_ = c.Jobs.Succeed(c.JobID, data)
}

// Dispatcher runs the calls that the server does not answer itself.
// Dispatch must return at once and must keep the order of the calls, so
// that the calls of one connection reach the runtime in the order they
// came. An error means that the runtime did not take the call.
type Dispatcher interface {
	Dispatch(call Call) *Error
}

// DispatcherFunc adapts a function to Dispatcher.
type DispatcherFunc func(Call) *Error

// Dispatch implements Dispatcher.
func (f DispatcherFunc) Dispatch(call Call) *Error { return f(call) }

// ServerInfo describes the runtime in the result of capabilities. Mode is
// tui or headless.
type ServerInfo struct {
	Version string
	Mode    string
}

// ServerOption configures a Server before it accepts connections.
type ServerOption func(*serverConfig)

type serverConfig struct {
	broker     *Broker
	dispatcher Dispatcher
	registry   *Registry
	info       ServerInfo
}

// WithBroker sets the event broker of the server. The caller keeps
// ownership of broker and closes it.
func WithBroker(broker *Broker) ServerOption {
	return func(cfg *serverConfig) { cfg.broker = broker }
}

// WithDispatcher sets the runtime that runs the calls.
func WithDispatcher(dispatcher Dispatcher) ServerOption {
	return func(cfg *serverConfig) { cfg.dispatcher = dispatcher }
}

// WithRegistry sets the methods that the server serves. The default is
// DefaultRegistry.
func WithRegistry(registry *Registry) ServerOption {
	return func(cfg *serverConfig) { cfg.registry = registry }
}

// WithServerInfo sets the version and the mode that capabilities reports.
func WithServerInfo(info ServerInfo) ServerOption {
	return func(cfg *serverConfig) { cfg.info = info }
}

// Server listens on a Unix socket and serves protocol version 3.
type Server struct {
	listener    net.Listener
	sockPath    string
	socketInfo  os.FileInfo
	pidInfo     os.FileInfo
	broker      *Broker
	brokerOwned bool

	dispatcher Dispatcher
	registry   *Registry
	jobs       *JobStore
	info       ServerInfo
	context    context.Context
	cancel     context.CancelFunc

	done      chan struct{}
	wg        sync.WaitGroup
	refusals  atomic.Int32
	closeOnce sync.Once
	closeErr  error

	// Close takes the write lock to stop new jobs and expire all reads.
	connMu sync.RWMutex
	conns  map[net.Conn]struct{} // live connections, closed on shutdown
}

// addConn registers a live connection. It returns false when the server is
// shutting down or at the concurrent connection limit.
func (s *Server) addConn(c net.Conn) bool {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	if s.closing() || len(s.conns) >= maxConcurrentConns {
		return false
	}
	s.conns[c] = struct{}{}
	return true
}

func (s *Server) removeConn(c net.Conn) {
	s.connMu.Lock()
	delete(s.conns, c)
	s.connMu.Unlock()
}

func (s *Server) closing() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// stopReads waits for dispatch to finish before Close cancels the jobs.
// A connection can still write its last replies after its read expires.
func (s *Server) stopReads() {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	now := time.Now()
	for c := range s.conns {
		_ = c.SetReadDeadline(now)
	}
}

func (s *Server) closeConns() {
	s.connMu.Lock()
	for c := range s.conns {
		c.Close()
	}
	s.connMu.Unlock()
}

// JobStore returns the job store of the server.
func (s *Server) JobStore() *JobStore {
	return s.jobs
}

// Done closes when the server begins shutdown.
func (s *Server) Done() <-chan struct{} {
	return s.done
}

// NewServer starts a server on sockPath with options applied before the
// server accepts connections. Without WithBroker the server owns a new
// broker.
func NewServer(sockPath string, options ...ServerOption) (*Server, error) {
	cfg := serverConfig{}
	for _, option := range options {
		if option != nil {
			option(&cfg)
		}
	}
	if cfg.registry == nil {
		cfg.registry = DefaultRegistry()
	}
	brokerOwned := false
	if cfg.broker == nil {
		cfg.broker = NewBroker()
		brokerOwned = true
	}
	return newServer(sockPath, cfg, brokerOwned)
}

func newServer(sockPath string, cfg serverConfig, brokerOwned bool) (*Server, error) {
	if err := checkSocketPath(sockPath); err != nil {
		return nil, fmt.Errorf("ipc: %w", err)
	}

	if err := secureSocketDir(filepath.Dir(sockPath)); err != nil {
		return nil, err
	}

	// Serialize the first bind, socket permissions, and PID publication.
	// Otherwise another starter could mistake a bound but not yet listening
	// socket for a stale path and unlink it.
	unlock, err := lockSocketStale(sockPath)
	if err != nil {
		return nil, fmt.Errorf("ipc: socket lock: %w", err)
	}
	defer func() { _ = unlock() }()

	ln, err := listenExclusive(sockPath)
	if err != nil {
		// Listening and removeStaleSocket already include the ipc: prefix.
		if strings.HasPrefix(err.Error(), "ipc: ") {
			return nil, err
		}
		return nil, fmt.Errorf("ipc: listen: %w", err)
	}
	// net.UnixListener.Close normally unlinks its path without checking
	// ownership. A different server may now own that pathname.
	if unixListener, ok := ln.(*net.UnixListener); ok {
		unixListener.SetUnlinkOnClose(false)
	}
	socketInfo, err := os.Lstat(sockPath)
	if err != nil {
		_ = ln.Close()
		_ = removeStaleSocket(sockPath)
		return nil, fmt.Errorf("ipc: stat socket: %w", err)
	}

	// Restrict socket permissions to owner only.
	if err := os.Chmod(sockPath, 0o600); err != nil {
		_ = ln.Close()
		_ = removeStaleSocket(sockPath)
		return nil, fmt.Errorf("ipc: chmod: %w", err)
	}

	// Publish a new PID inode without following symlinks, so a previous
	// instance can distinguish its PID file from a replacement with the same
	// numeric PID.
	pidInfo, err := publishPID(sockPath + ".pid")
	if err != nil {
		_ = ln.Close()
		_ = removeStaleSocket(sockPath)
		return nil, fmt.Errorf("ipc: write pid: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		listener:    ln,
		sockPath:    sockPath,
		socketInfo:  socketInfo,
		pidInfo:     pidInfo,
		broker:      cfg.broker,
		brokerOwned: brokerOwned,
		dispatcher:  cfg.dispatcher,
		registry:    cfg.registry,
		jobs:        NewJobStore(),
		info:        cfg.info,
		context:     ctx,
		cancel:      cancel,
		done:        make(chan struct{}),
		conns:       make(map[net.Conn]struct{}),
	}

	s.wg.Add(1)
	go s.acceptLoop()
	return s, nil
}

// Close shuts down the server and removes only its own socket and PID file.
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		if s.done != nil {
			close(s.done)
		}
		if s.listener != nil {
			s.closeErr = s.listener.Close()
		}
		s.stopReads()
		if s.jobs != nil {
			s.jobs.cancelAll(errQuitting())
		}

		// Keep the writers alive until they drain. One slow client must not
		// hold up shutdown past the shared deadline.
		drained := make(chan struct{})
		go func() {
			s.wg.Wait()
			close(drained)
		}()
		select {
		case <-drained:
		case <-time.After(drainTimeout):
			s.closeConns()
		}
		if s.cancel != nil {
			s.cancel()
		}
		<-drained
		if s.brokerOwned && s.broker != nil {
			s.broker.Close()
		}
		if s.sockPath != "" {
			removeOwnedSocket(s.sockPath, s.socketInfo, s.pidInfo)
		}
	})
	return s.closeErr
}

// publishPID atomically replaces the stale PID file with a new inode,
// refusing to overwrite symlinks or non-regular files at pidPath.
func publishPID(pidPath string) (os.FileInfo, error) {
	if info, err := os.Lstat(pidPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("pid file %s is not a regular file", pidPath)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	f, err := os.CreateTemp(filepath.Dir(pidPath), ".cliamp-pid-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(strconv.Itoa(os.Getpid())); err != nil {
		_ = f.Close()
		return nil, err
	}
	pidInfo, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(f.Name(), pidPath); err != nil {
		return nil, err
	}
	return pidInfo, nil
}

// removeOwnedSocket uses the same stale-socket lock as startup, and only
// unlinks a socket whose file identity still belongs to this server. A live
// listener means the pathname was taken over while this server was shutting
// down, so its socket and PID file are left alone. The PID file is compared by
// content because a replacement at the same path can reuse the freed inode.
func removeOwnedSocket(sockPath string, socketInfo, pidInfo os.FileInfo) {
	if socketInfo == nil {
		return
	}
	unlock, err := lockSocketStale(sockPath)
	if err != nil {
		applog.Warn("ipc: lock socket cleanup: %v", err)
		return
	}
	defer func() { _ = unlock() }()

	// A filesystem that recycles the inode number of the removed socket makes
	// the os.SameFile check below match the replacement. Probe instead: a live
	// server is never ours to remove.
	if listening, err := Listening(sockPath); err == nil && listening {
		return
	}

	current, err := os.Lstat(sockPath)
	if err != nil || !os.SameFile(current, socketInfo) {
		return
	}
	if err := os.Remove(sockPath); err != nil {
		applog.Warn("ipc: remove socket: %v", err)
		return
	}
	if pidInfo != nil {
		// Compare contents, not inodes: the filesystem can recycle the inode
		// of the removed PID file for a replacement at the same path, which
		// would make os.SameFile remove a file this server does not own.
		data, err := os.ReadFile(sockPath + ".pid")
		if err != nil || strings.TrimSpace(string(data)) != strconv.Itoa(os.Getpid()) {
			return
		}
		if err := os.Remove(sockPath + ".pid"); err != nil {
			applog.Warn("ipc: remove pid file: %v", err)
		}
	}
}

// acceptLoop accepts incoming connections until the server is closed. At the
// connection limit it refuses each new one, and writes 1 line to the log until
// a connection fits again.
func (s *Server) acceptLoop() {
	defer s.wg.Done()
	full := false
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			select {
			case <-s.done:
				return
			default:
			}
			// A closed listener is permanent. Stop instead of spinning.
			if errors.Is(err, net.ErrClosed) {
				return
			}
			applog.Warn("ipc: accept: %v", err)
			timer := time.NewTimer(100 * time.Millisecond)
			select {
			case <-s.done:
				timer.Stop()
				return
			case <-timer.C:
			}
			continue
		}
		if !s.addConn(conn) {
			if !s.closing() {
				if !full {
					applog.Warn("ipc: refuse a connection: %d connections are open", maxConcurrentConns)
				}
				full = true
				// Bound rejected-client cleanup independently of the accept loop.
				if s.refusals.Add(1) <= maxConcurrentConns {
					s.wg.Add(1)
					go func() {
						defer s.wg.Done()
						defer s.refusals.Add(-1)
						defer conn.Close()
						refuseConn(conn)
					}()
					continue
				}
				s.refusals.Add(-1)
			}
			_ = conn.Close()
			continue
		}
		full = false
		s.wg.Add(1)
		go s.handleConn(conn)
	}
}

// refuseConn names the connection limit to the client. The frame has no id,
// because the server does not parse requests on a refused connection.
func refuseConn(conn net.Conn) {
	frame, err := Response{Error: Errorf(CodeUnavailable, "too many connections: cliamp serves %d at the same time", maxConcurrentConns)}.MarshalJSON()
	if err != nil {
		return
	}
	// Bound both the reply and draining a rejected client's input.
	_ = conn.SetDeadline(time.Now().Add(100 * time.Millisecond))
	_, _ = conn.Write(append(frame, '\n'))
	// Closing with unread input can reset a Windows socket before the client
	// receives the refusal. Finish the reply and drain bounded input first.
	if half, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = half.CloseWrite()
	}
	_, _ = io.CopyN(io.Discard, conn, maxIPCFrameSize)
}

// ownedByUser reports whether this user owns a directory or a symlink. Tests
// replace it.
var ownedByUser = fileOwnedByUser

// secureSocketDir creates dir when missing, rejects foreign owners, and
// enforces 0700 permissions. dir can be a symlink, for example to a directory
// in a dotfiles repository. This user must own the symlink too, because its
// owner can change the target at any time.
func secureSocketDir(dir string) error {
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("ipc: mkdir: %w", err)
		}
		info, err = os.Lstat(dir)
	}
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		if !ownedByUser(info) {
			return fmt.Errorf("ipc: socket directory %s is a symlink of another user", dir)
		}
		info, err = os.Stat(dir)
	}
	if err != nil {
		return fmt.Errorf("ipc: stat socket directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("ipc: socket directory %s is not a directory", dir)
	}
	if !ownedByUser(info) {
		return fmt.Errorf("ipc: socket directory %s belongs to another user", dir)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("ipc: chmod socket directory: %w", err)
	}
	return nil
}

func peerUIDAllowed(uid uint32, euid int) error {
	if euid < 0 || uint64(uid) != uint64(euid) {
		return fmt.Errorf("ipc: peer uid %d does not match effective uid %d", uid, euid)
	}
	return nil
}

// VerifyPeerUser checks that the peer of a connected Unix socket runs as the
// effective user of this process. A platform without peer credentials reports
// no error.
func VerifyPeerUser(conn net.Conn) error { return verifyPeerCred(conn) }

// removeStaleSocket removes sockPath only when os.Lstat reports a socket.
func removeStaleSocket(sockPath string) error {
	info, err := os.Lstat(sockPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("ipc: stat socket %s: %w", sockPath, err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("ipc: refusing to remove non-socket path %s", sockPath)
	}
	if err := os.Remove(sockPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("ipc: remove stale socket %s: %w", sockPath, err)
	}
	return nil
}

// Listening reports whether a server accepts connections on sockPath. A
// missing socket, or one that refuses the connection, is not an error.
func Listening(sockPath string) (bool, error) {
	conn, err := dialSocket(sockPath, 200*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		return true, nil
	}
	if isSocketUnavailable(err) {
		return false, nil
	}
	return false, fmt.Errorf("ipc: probe socket %s: %w", sockPath, err)
}

// listenExclusive binds sockPath, clearing an inode left by a dead process.
// The caller holds cliamp.sock.lock from before the first bind through
// socket permission changes and PID publication. A successful bind wins;
// an occupied path is probed, removed only if it is a stale socket with no
// listening server, and bound once more. A PID is never used to decide whether
// the server is live.
func listenExclusive(sockPath string) (net.Listener, error) {
	ln, err := listenSocket(sockPath)
	if err == nil || !isAddrInUse(err) {
		return ln, err
	}

	listening, err := Listening(sockPath)
	if err != nil {
		return nil, err
	}
	if listening {
		return nil, fmt.Errorf("ipc: cliamp is already running")
	}

	if err := removeStaleSocket(sockPath); err != nil {
		return nil, err
	}
	return listenSocket(sockPath)
}

// lockSocketStale serializes socket startup and shutdown with the same
// file lock used by the config writers.
func lockSocketStale(sockPath string) (func() error, error) {
	return fileutil.LockFile(sockPath + ".lock")
}
