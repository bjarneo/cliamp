//go:build !windows

package ipc

import (
	"os"
	"syscall"
)

// fileOwnedByUser reports whether the effective user of this process owns
// info.
func fileOwnedByUser(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return !ok || peerUIDAllowed(st.Uid, os.Geteuid()) == nil
}
