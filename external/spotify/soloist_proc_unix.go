//go:build !windows

package spotify

import (
	"os/exec"
	"syscall"
	"time"
)

// stopSoloistProcess asks a Soloist process to shut down cleanly with SIGTERM
// before falling back to SIGKILL after 2 seconds.
func stopSoloistProcess(cmd *exec.Cmd, done <-chan struct{}) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-done:
		return
	case <-time.After(2 * time.Second):
	}
	_ = cmd.Process.Kill()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}
