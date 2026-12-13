//go:build !windows

package ipc

import (
	"net"

	"golang.org/x/sys/unix"
)

// peerClosed reports whether the peer closed both directions of conn. A
// peer that closed only its write side can still read its responses, so it
// does not count. The check asks only for POLLOUT, because Darwin also
// reports POLLHUP for a read side that the peer closed.
func peerClosed(conn net.Conn) bool {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return false
	}
	rawConn, err := unixConn.SyscallConn()
	if err != nil {
		return false
	}
	closed := false
	_ = rawConn.Control(func(fd uintptr) {
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
		if n, err := unix.Poll(fds, 0); err == nil && n > 0 {
			closed = fds[0].Revents&(unix.POLLHUP|unix.POLLERR) != 0
		}
	})
	return closed
}
