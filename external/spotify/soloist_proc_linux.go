package spotify

import (
	"os/exec"
	"syscall"
)

// endWithParent makes the kernel stop the process of cmd when the thread that
// starts it ends, so Soloist does not play on after a crash of cliamp.
func endWithParent(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
}
