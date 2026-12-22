//go:build !windows

package ytdlbin

import (
	"os/exec"
	"syscall"
)

// startGroup makes cmd start in its own process group. Call it before
// cmd.Start.
func startGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// Kill ends a command of this package and its child processes. A wrapper
// script without exec runs yt-dlp as its child. Do not call Kill after
// cmd.Wait returned.
func Kill(cmd *exec.Cmd) error {
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	return cmd.Process.Kill()
}
