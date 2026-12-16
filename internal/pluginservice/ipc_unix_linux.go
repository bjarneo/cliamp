//go:build linux

package pluginservice

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// dialBoundUnix opens the validated socket inode with openat2 and connects to
// that held descriptor through /proc/self/fd, so a path swap after policy
// validation cannot redirect the dial.
func dialBoundUnix(ctx context.Context, path string) (ipcConn, error) {
	fd, err := openUnixSocketInode(path)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	dialer := net.Dialer{}
	return dialer.DialContext(ctx, "unix", "/proc/self/fd/"+strconv.Itoa(fd))
}

func openUnixSocketInode(path string) (int, error) {
	if !strings.HasPrefix(path, "/") {
		return -1, errors.New("ipc path must be absolute")
	}
	rootfd, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	defer unix.Close(rootfd)
	how := &unix.OpenHow{
		Flags:   uint64(unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC),
		Resolve: uint64(unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS),
	}
	fd, err := unix.Openat2(rootfd, strings.TrimPrefix(path, "/"), how)
	if err != nil {
		return -1, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return -1, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFSOCK {
		_ = unix.Close(fd)
		return -1, errors.New("ipc endpoint is not a Unix socket")
	}
	return fd, nil
}
