//go:build !windows && !linux

package pluginservice

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
)

// validateUnixRootAncestors checks the directories above the allowed root,
// because non-Linux Unix has no descriptor-bound dial after validation.
func validateUnixRootAncestors(root string) error {
	for dir := filepath.Dir(root); ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if err := checkUnixDir(info); err != nil {
			return err
		}
		if filepath.Dir(dir) == dir {
			return nil
		}
	}
}

// dialUnix dials the path and then confirms that it still names the socket
// validated before the dial. Ancestors above the allowed root were checked
// too, so an untrusted local user cannot swap the path back after the dial.
func dialUnix(ctx context.Context, path string, expected os.FileInfo) (io.ReadWriteCloser, error) {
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
	if !os.SameFile(expected, current) {
		_ = conn.Close()
		return nil, errors.New("ipc endpoint changed after validation")
	}
	return conn, nil
}
