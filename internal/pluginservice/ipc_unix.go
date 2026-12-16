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
	return dialBoundUnix(ctx, endpoint.Path, info)
}

// validateUnixEndpoint restricts Unix IPC endpoints to sockets reached through
// directories from the allowed root that untrusted local users cannot replace
// between validation and dial. Remaining platform-specific binding happens in
// dialBoundUnix.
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
	if !trustedOwner(info) {
		return nil, errors.New("ipc endpoint is not owned by the current user")
	}
	rootInfo, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !rootInfo.IsDir() {
		return nil, errors.New("ipc allowed root is not a directory")
	}
	if err := validateUnixRootAncestors(root); err != nil {
		return nil, err
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		dirInfo, err := os.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if !dirInfo.IsDir() {
			return nil, errors.New("ipc path has a non-directory parent")
		}
		if !trustedOwner(dirInfo) {
			return nil, errors.New("ipc path has an untrusted parent directory")
		}
		if dirInfo.Mode().Perm()&0o022 != 0 && dirInfo.Mode()&os.ModeSticky == 0 {
			return nil, errors.New("ipc path has a writable parent directory")
		}
		if os.SameFile(dirInfo, rootInfo) {
			return info, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, errors.New("ipc path is outside the allowed root")
		}
	}
}

// isCliampReservedInode rejects hard links to cliamp's own IPC socket, PID
// file or lock file even when the endpoint path itself is allowed.
func isCliampReservedInode(info os.FileInfo) bool {
	for _, path := range cliampReservedIPCPaths() {
		reserved, err := os.Lstat(path)
		if err == nil && os.SameFile(info, reserved) {
			return true
		}
	}
	return false
}

func trustedOwner(info os.FileInfo) bool {
	var uid uint32
	switch st := info.Sys().(type) {
	case *syscall.Stat_t:
		uid = st.Uid
	default:
		return false
	}
	return uid == uint32(os.Geteuid()) || uid == 0
}
