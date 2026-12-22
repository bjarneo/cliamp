//go:build windows

package ytdlbin

import "os/exec"

// startGroup does nothing on Windows.
func startGroup(*exec.Cmd) {}

// Kill ends only cmd on Windows. Set cmd.WaitDelay, so that cmd.Wait does not
// wait for the child processes.
func Kill(cmd *exec.Cmd) error { return cmd.Process.Kill() }
