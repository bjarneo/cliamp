//go:build !windows && !linux

package pluginservice

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
)

// validateUnixRootAncestors checks the directories above the allowed root,
// because non-Linux Unix has no descriptor-bound dial after validation.
func validateUnixRootAncestors(root string) error {
	return validateUnixAncestorChain(filepath.Dir(root))
}

// validateUnixAncestorChain checks directories above an allowed root. Platform
// dialers that cannot bind a dial to the validated object call this so an
// untrusted local user cannot rename an ancestor and replace the root.
func validateUnixAncestorChain(dir string) error {
	for {
		info, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("ipc allowed root has a non-directory parent")
		}
		if !trustedOwner(info) {
			return errors.New("ipc allowed root has an untrusted parent directory")
		}
		if info.Mode().Perm()&0o022 != 0 && info.Mode()&os.ModeSticky == 0 {
			return errors.New("ipc allowed root has a writable parent directory")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}

// dialBoundUnix dials the path and then confirms that it still names the
// socket validated before the dial. Ancestors above the allowed root were
// checked too, so an untrusted local user cannot swap the path back after the
// dial.
func dialBoundUnix(ctx context.Context, path string, expected os.FileInfo) (ipcConn, error) {
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	current, err := os.Lstat(path)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if current.Mode()&os.ModeSocket == 0 {
		_ = conn.Close()
		return nil, errors.New("ipc endpoint is not a Unix socket")
	}
	if !trustedOwner(current) {
		_ = conn.Close()
		return nil, errors.New("ipc endpoint is not owned by the current user")
	}
	if expected != nil && !os.SameFile(expected, current) {
		_ = conn.Close()
		return nil, errors.New("ipc endpoint changed after validation")
	}
	return conn, nil
}
