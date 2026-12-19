//go:build !windows

package pluginservice

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/bjarneo/cliamp/internal/pluginipc"
)

func dialIPC(ctx context.Context, endpoint pluginipc.Endpoint) (ipcConn, error) {
	if endpoint.IsPipe() {
		return nil, errors.New("named pipes are only available on Windows")
	}
	info, err := validateUnixEndpoint(endpoint.Path, endpoint.Root())
	if err != nil {
		return nil, err
	}
	return dialUnix(ctx, endpoint.Path, info)
}

// validateUnixEndpoint restricts Unix IPC endpoints to sockets reached through
// directories from the allowed root that untrusted local users cannot replace
// between validation and dial. Remaining platform-specific binding happens in
// dialUnix.
func validateUnixEndpoint(path, root string) (os.FileInfo, error) {
	if root == "" {
		return nil, errors.New("ipc endpoint has no allowed root")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return nil, errors.New("ipc endpoint is not a Unix socket")
	}
	if isCliampReservedInode(info) {
		return nil, errors.New("ipc endpoint is reserved by cliamp")
	}
	if !ownerAllowed(info) {
		return nil, errors.New("ipc endpoint is not owned by the current user")
	}
	rootInfo, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if err := validateUnixRootAncestors(root); err != nil {
		return nil, err
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		dirInfo, err := os.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if err := checkUnixDir(dirInfo); err != nil {
			return nil, err
		}
		if os.SameFile(dirInfo, rootInfo) {
			return info, nil
		}
		if filepath.Dir(dir) == dir {
			return nil, errors.New("ipc path is outside the allowed root")
		}
	}
}

func checkUnixDir(info os.FileInfo) error {
	if !info.IsDir() {
		return errors.New("ipc path has a non-directory parent")
	}
	if !ownerAllowed(info) {
		return errors.New("ipc path has an untrusted parent directory")
	}
	if info.Mode().Perm()&0o022 != 0 && info.Mode()&os.ModeSticky == 0 {
		return errors.New("ipc path has a writable parent directory")
	}
	return nil
}

// isCliampReservedInode rejects hard links to cliamp's own IPC socket, PID
// file or lock file even when the endpoint path itself is allowed.
func isCliampReservedInode(info os.FileInfo) bool {
	for _, path := range cliampReservedIPCPaths() {
		if reserved, err := os.Lstat(path); err == nil && os.SameFile(info, reserved) {
			return true
		}
	}
	return false
}

func ownerAllowed(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && (st.Uid == uint32(os.Geteuid()) || st.Uid == 0)
}
