//go:build windows

package pluginservice

import (
	"context"
	"errors"
	"fmt"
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
			if err := checkPipeOwner(handle); err != nil {
				_ = syscall.CloseHandle(handle)
				return nil, err
			}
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
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// checkPipeOwner refuses a named pipe server whose pipe object is not owned
// by the current user. The pipe name is global, so another local user could
// create a pipe with the expected name before the real server does.
func checkPipeOwner(pipe syscall.Handle) error {
	current, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("query current user SID: %w", err)
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(pipe), windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read named pipe owner: %w", err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return fmt.Errorf("read named pipe owner: %w", err)
	}
	if owner == nil || current.User.Sid == nil || !owner.Equals(current.User.Sid) {
		return errors.New("named pipe is not owned by the current user")
	}
	return nil
}
