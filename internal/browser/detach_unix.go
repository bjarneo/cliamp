//go:build !windows

package browser

import (
	"os/exec"
	"syscall"
)

// detach gives cmd its own session. Without it, a browser that cmd starts gets
// SIGHUP and closes when the terminal of cliamp closes.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
