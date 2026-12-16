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
	if err := validateUnixEndpoint(endpoint.Path); err != nil {
		return nil, err
	}
	return dialBoundUnix(ctx, endpoint.Path)
}

// validateUnixEndpoint restricts Unix IPC endpoints to sockets reached through
// directories that untrusted local users cannot replace between validation and
// dial. Remaining platform-specific binding happens in dialBoundUnix.
func validateUnixEndpoint(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return errors.New("ipc endpoint is not a Unix socket")
	}
	if !trustedOwner(info) {
		return errors.New("ipc endpoint is not owned by the current user")
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("ipc path has a non-directory parent")
		}
		if !trustedOwner(info) {
			return errors.New("ipc path has an untrusted parent directory")
		}
		if info.Mode().Perm()&0o022 != 0 && info.Mode()&os.ModeSticky == 0 {
			return errors.New("ipc path has a writable parent directory")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
	}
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
