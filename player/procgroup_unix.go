//go:build !windows

package player

import (
	"os/exec"
	"syscall"
)

// startProcessGroup makes cmd start in its own process group. Call it before
// cmd.Start.
func startProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killProcessGroup ends cmd and its child processes. A wrapper script without
// exec runs the program as its child. Do not call it after cmd.Wait returned.
func killProcessGroup(cmd *exec.Cmd) {
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = cmd.Process.Kill()
}
