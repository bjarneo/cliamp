//go:build windows

package pluginservice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/pluginipc"
	"golang.org/x/sys/windows"
)

func TestDialIPCAcceptsCurrentUserNamedPipe(t *testing.T) {
	name := fmt.Sprintf(`\\.\pipe\cliamp-ipc-test-%d`, os.Getpid())
	endpoint, err := pluginipc.NewPolicy(nil).Resolve(name)
	if err != nil {
		t.Fatal(err)
	}
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	server, err := windows.CreateNamedPipe(
		namePtr,
		windows.PIPE_ACCESS_DUPLEX,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT,
		1, 4096, 4096, 0, nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(server) })

	connected := make(chan error, 1)
	go func() {
		err := windows.ConnectNamedPipe(server, nil)
		if errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			err = nil
		}
		connected <- err
	}()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, err := dialIPC(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := <-connected; err != nil {
		t.Fatalf("ConnectNamedPipe: %v", err)
	}
}

func TestIPCReadWriteNamedPipe(t *testing.T) {
	name := fmt.Sprintf(`\\.\pipe\cliamp-ipc-rw-test-%d`, os.Getpid())
	endpoint, err := pluginipc.NewPolicy(nil).Resolve(name)
	if err != nil {
		t.Fatal(err)
	}
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	server, err := windows.CreateNamedPipe(
		namePtr,
		windows.PIPE_ACCESS_DUPLEX,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT,
		1, 4096, 4096, 0, nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	closeServer := sync.OnceFunc(func() { _ = windows.CloseHandle(server) })
	t.Cleanup(closeServer)
	connected := make(chan error, 1)
	go func() {
		err := windows.ConnectNamedPipe(server, nil)
		if errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			err = nil
		}
		connected <- err
	}()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, err := dialIPC(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-connected:
		if err != nil {
			t.Fatalf("ConnectNamedPipe: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ConnectNamedPipe did not return")
	}
	s := New("test", nil, nil, nil)
	t.Cleanup(s.Close)
	s.mu.Lock()
	s.ipcs[1] = conn
	s.mu.Unlock()

	// The server sent no data, so only the read deadline can end this call.
	start := time.Now()
	empty := call(t, s, "ipc.read", args{"id": 1, "timeout_ms": 50}).(args)
	if len(empty["data"].([]byte)) != 0 || empty["eof"] != false {
		t.Fatalf("timeout read = %#v", empty)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("timeout read took %s", time.Since(start))
	}

	var n uint32
	if err := windows.WriteFile(server, []byte("world"), &n, nil); err != nil {
		t.Fatal(err)
	}
	read := call(t, s, "ipc.read", args{"id": 1, "timeout_ms": 1000}).(args)
	if string(read["data"].([]byte)) != "world" || read["eof"] != false {
		t.Fatalf("read = %#v", read)
	}
	if got := call(t, s, "ipc.write", args{"id": 1, "data": []byte("hello")}); got != true {
		t.Fatalf("write = %v, want true", got)
	}
	buf := make([]byte, 5)
	if err := windows.ReadFile(server, buf, &n, nil); err != nil || string(buf[:n]) != "hello" {
		t.Fatalf("server read = %q, %v", buf[:n], err)
	}
	closeServer()
	eof := call(t, s, "ipc.read", args{"id": 1, "timeout_ms": 1000}).(args)
	if len(eof["data"].([]byte)) != 0 || eof["eof"] != true {
		t.Fatalf("eof read = %#v", eof)
	}
}
