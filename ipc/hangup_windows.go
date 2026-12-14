package ipc

import "net"

// peerClosed reports false. Windows has no check for a peer that closed
// both directions, so the calls in flight run to the end.
func peerClosed(net.Conn) bool { return false }
