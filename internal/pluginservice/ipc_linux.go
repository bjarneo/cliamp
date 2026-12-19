//go:build linux

package pluginservice

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// validateUnixRootAncestors is a no-op on Linux: dialUnix binds the dial to
// the opened inode and rejects a different socket after validation.
func validateUnixRootAncestors(string) error { return nil }

// dialUnix opens the validated socket inode with openat2 and dials that held
// descriptor through /proc/self/fd, so a path swap after validation cannot
// redirect the dial.
func dialUnix(ctx context.Context, path string, expected os.FileInfo) (io.ReadWriteCloser, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, errors.New("ipc path must be absolute")
	}
	rootfd, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(rootfd)
	how := &unix.OpenHow{Flags: uint64(unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC), Resolve: uint64(unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS)}
	fd, err := unix.Openat2(rootfd, strings.TrimPrefix(path, "/"), how)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(expected, info) {
		return nil, errors.New("ipc endpoint changed after validation")
	}
	dialer := net.Dialer{}
	return dialer.DialContext(ctx, "unix", "/proc/self/fd/"+strconv.Itoa(int(file.Fd())))
}
