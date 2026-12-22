//go:build !linux

package spotify

import "os/exec"

// endWithParent does nothing, because only Linux has a parent death signal.
func endWithParent(*exec.Cmd) {}
