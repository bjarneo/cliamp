//go:build windows

package pluginservice

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"

	"github.com/bjarneo/cliamp/internal/pluginipc"
	"golang.org/x/sys/windows"
)

// errorPipeBusy is Windows' ERROR_PIPE_BUSY, returned when every instance of a
// named pipe is in use.
const errorPipeBusy = syscall.Errno(231)

func dialIPC(ctx context.Context, endpoint pluginipc.Endpoint) (ipcConn, error) {
	if !endpoint.IsPipe() {
		return nil, errors.New("Unix sockets are not available on Windows")
	}
	name, err := syscall.UTF16PtrFromString(endpoint.Path)
	if err != nil {
		return nil, err
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		openFlags := uint32(syscall.FILE_FLAG_OVERLAPPED | windows.SECURITY_SQOS_PRESENT | windows.SECURITY_IDENTIFICATION)
		handle, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING, openFlags, 0)
		if err == nil {
			file := os.NewFile(uintptr(handle), endpoint.Path)
			if file == nil {
				_ = syscall.CloseHandle(handle)
				return nil, errors.New("invalid named pipe handle")
			}
			return file, nil
		}
		if !errors.Is(err, errorPipeBusy) {
			return nil, err
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
