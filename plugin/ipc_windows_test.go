//go:build windows

package plugin

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/sys/windows"
)

var pipeSeq atomic.Int64

// listenIPC listens on a named pipe. The returned path is the form that a
// plugin writes in a call.
func listenIPC(t *testing.T, name string) (ipcListener, string) {
	t.Helper()
	path := fmt.Sprintf(`\\.\pipe\cliamp-plugin-ipc-%d-%d-%s`, os.Getpid(), pipeSeq.Add(1), name)
	l := &pipeListener{path: path}
	h, err := l.newInstance()
	if err != nil {
		t.Fatal(err)
	}
	l.pending = h
	return l, path
}

// pipeListener follows internal/pluginservice/ipc_windows_test.go. A pipe
// instance serves 1 client, so each accept starts a new instance.
type pipeListener struct {
	path    string
	mu      sync.Mutex
	pending windows.Handle
	closed  bool
}

func (l *pipeListener) newInstance() (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(l.path)
	if err != nil {
		return 0, err
	}
	return windows.CreateNamedPipe(
		name,
		windows.PIPE_ACCESS_DUPLEX,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT,
		windows.PIPE_UNLIMITED_INSTANCES, 4096, 4096, 0, nil,
	)
}

func (l *pipeListener) Accept() (ipcPeer, error) {
	l.mu.Lock()
	h := l.pending
	l.mu.Unlock()
	err := windows.ConnectNamedPipe(h, nil)
	if errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
		err = nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err != nil || l.closed {
		_ = windows.CloseHandle(h)
		l.pending = 0
		if err == nil {
			err = errPipeListenerClosed
		}
		return nil, err
	}
	next, err := l.newInstance()
	if err != nil {
		_ = windows.CloseHandle(h)
		l.pending = 0
		return nil, err
	}
	l.pending = next
	return &pipePeer{h: h}, nil
}

// Close wakes a blocked Accept with a client, then Accept closes the pending
// instance.
func (l *pipeListener) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	l.mu.Unlock()
	name, err := windows.UTF16PtrFromString(l.path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err == nil {
		_ = windows.CloseHandle(h)
	}
	return nil
}

var errPipeListenerClosed = errors.New("pipe listener closed")

type pipePeer struct{ h windows.Handle }

func (p *pipePeer) Read(b []byte) (int, error) {
	var n uint32
	err := windows.ReadFile(p.h, b, &n, nil)
	if errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) {
		return int(n), io.EOF
	}
	return int(n), err
}

func (p *pipePeer) Write(b []byte) (int, error) {
	var n uint32
	err := windows.WriteFile(p.h, b, &n, nil)
	return int(n), err
}

func (p *pipePeer) Close() error { return windows.CloseHandle(p.h) }
