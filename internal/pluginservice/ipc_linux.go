//go:build linux

package pluginservice

import (
	"context"
	"errors"
	"fmt"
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
func dialUnix(ctx context.Context, path string, expected os.FileInfo) (net.Conn, error) {
	rootfd, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open /: %w", err)
	}
	defer unix.Close(rootfd)
	how := &unix.OpenHow{Flags: uint64(unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC), Resolve: uint64(unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS)}
	fd, err := unix.Openat2(rootfd, strings.TrimPrefix(path, "/"), how)
	if errors.Is(err, unix.ENOSYS) {
		return nil, errors.New("local ipc needs openat2, which Linux has from version 5.6")
	}
	if err != nil {
		return nil, fmt.Errorf("open ipc endpoint %s: %w", path, err)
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
	conn, err := dialer.DialContext(ctx, "unix", "/proc/self/fd/"+strconv.Itoa(int(file.Fd())))
	if err != nil {
		// The dial address is the held descriptor. Name the socket path.
		var opErr *net.OpError
		if errors.As(err, &opErr) {
			err = opErr.Err
		}
		return nil, fmt.Errorf("dial %s: %w", path, err)
	}
	return conn, nil
}
