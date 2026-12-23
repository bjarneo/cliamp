//go:build !windows

package player

import (
	"os"
	"syscall"
)

// lockBufferFile marks an open buffer file as in use. It fails when the file is
// open and locked somewhere else. The lock ends when file closes, and also when
// the process crashes.
func lockBufferFile(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
