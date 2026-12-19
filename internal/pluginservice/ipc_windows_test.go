//go:build windows

package pluginservice

import (
	"context"
	"errors"
	"fmt"
	"os"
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
