//go:build linux

package pluginservice

import (
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// validateUnixRootAncestors is a no-op on Linux: dialBoundUnix binds the dial
// to the opened inode and rejects a different socket after validation.
func validateUnixRootAncestors(string) error { return nil }

// dialBoundUnix opens the validated socket inode with openat2 and connects to
// that held descriptor through /proc/self/fd, so a path swap after policy
// validation cannot redirect the dial. It also compares the opened inode with
// the one checked during validation.
func dialBoundUnix(ctx context.Context, path string, expected os.FileInfo) (ipcConn, error) {
	file, err := openUnixSocketInode(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return nil, errors.New("ipc endpoint is not a Unix socket")
	}
	if !trustedOwner(info) {
		return nil, errors.New("ipc endpoint is not owned by the current user")
	}
	if expected != nil && !os.SameFile(expected, info) {
		return nil, errors.New("ipc endpoint changed after validation")
	}
	dialer := net.Dialer{}
	return dialer.DialContext(ctx, "unix", "/proc/self/fd/"+strconv.Itoa(int(file.Fd())))
}

func openUnixSocketInode(path string) (*os.File, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, errors.New("ipc path must be absolute")
	}
	rootfd, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(rootfd)
	how := &unix.OpenHow{
		Flags:   uint64(unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC),
		Resolve: uint64(unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS),
	}
	fd, err := unix.Openat2(rootfd, strings.TrimPrefix(path, "/"), how)
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFSOCK {
		_ = unix.Close(fd)
		return nil, errors.New("ipc endpoint is not a Unix socket")
	}
	return os.NewFile(uintptr(fd), path), nil
}
