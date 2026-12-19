//go:build windows

package pluginservice

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"

	"github.com/bjarneo/cliamp/internal/pluginipc"
	"golang.org/x/sys/windows"
)

func dialIPC(ctx context.Context, endpoint pluginipc.Endpoint) (io.ReadWriteCloser, error) {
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
			return os.NewFile(uintptr(handle), endpoint.Path), nil
		}
		if !errors.Is(err, windows.ERROR_PIPE_BUSY) {
			return nil, fmt.Errorf("open named pipe %s: %w", endpoint.Path, err)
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
