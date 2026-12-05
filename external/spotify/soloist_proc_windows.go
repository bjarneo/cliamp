//go:build windows

package spotify

import (
	"os/exec"
	"time"
)

// stopSoloistProcess terminates a Soloist process on Windows.
func stopSoloistProcess(cmd *exec.Cmd, done <-chan struct{}) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}
