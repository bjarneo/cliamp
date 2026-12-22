//go:build !windows

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// readerGone reports whether out is a pipe or a socket with a closed reader.
func readerGone(out *os.File) bool {
	conn, err := out.SyscallConn()
	if err != nil {
		return false
	}
	gone := false
	_ = conn.Control(func(fd uintptr) {
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
		if n, err := unix.Poll(fds, 0); err == nil && n > 0 {
			gone = fds[0].Revents&(unix.POLLERR|unix.POLLHUP) != 0
		}
	})
	return gone
}
