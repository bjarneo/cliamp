//go:build windows

package player

import "os/exec"

// startProcessGroup does nothing on Windows.
func startProcessGroup(*exec.Cmd) {}

// killProcessGroup ends only cmd on Windows. After ytdlWaitDelay, cmd.Wait no
// longer waits for the child processes.
func killProcessGroup(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
