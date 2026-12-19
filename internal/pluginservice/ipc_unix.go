//go:build !windows

package pluginservice

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/bjarneo/cliamp/internal/pluginipc"
	"github.com/bjarneo/cliamp/ipc"
)

// verifyIPCPeer checks the user of the process that serves the socket. Tests
// replace it.
var verifyIPCPeer = ipc.VerifyPeerUser

// currentEUID returns the effective user ID of cliamp. Tests replace it.
var currentEUID = os.Geteuid

func dialIPC(ctx context.Context, endpoint pluginipc.Endpoint) (io.ReadWriteCloser, error) {
	info, err := validateUnixEndpoint(endpoint.Path, endpoint.Root())
	if err != nil {
		return nil, err
	}
	conn, err := dialUnix(ctx, endpoint.Path, info)
	if err != nil {
		return nil, err
	}
	// The kernel names the user that serves the socket. A socket that another
	// user serves cannot pass this check. A swap to a socket of the same user
	// passes it, so the reserved path and inode checks and the inode-bound
	// dial on Linux cover that case.
	if err := verifyIPCPeer(conn); err != nil {
		// The detail holds user IDs. The plugin gets a fixed text.
		_ = conn.Close()
		return nil, errors.New("ipc endpoint is not served by the current user")
	}
	return conn, nil
}

// validateUnixEndpoint checks that the endpoint is a socket reached through
// directories from the allowed root that other local users cannot replace
// between validation and dial. dialUnix binds the dial on each platform.
func validateUnixEndpoint(path, root string) (os.FileInfo, error) {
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
	if !socketOwnerAllowed(info) {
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
		return errors.New("ipc path has a parent directory not owned by the current user")
	}
	if info.Mode().Perm()&0o022 != 0 && info.Mode()&os.ModeSticky == 0 {
		return errors.New("ipc path has a writable parent directory")
	}
	return nil
}

// isCliampReservedInode rejects hard links to cliamp's own IPC socket, PID
// file or lock file even when the endpoint path itself is allowed. A reserved
// file that cannot be read counts as a match, so the check fails closed.
func isCliampReservedInode(info os.FileInfo) bool {
	for _, path := range cliampReservedIPCPaths() {
		reserved, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		}
		if err != nil || os.SameFile(info, reserved) {
			return true
		}
	}
	return false
}

func ownerAllowed(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && (st.Uid == uint32(currentEUID()) || st.Uid == 0)
}

func socketOwnerAllowed(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(currentEUID())
}
