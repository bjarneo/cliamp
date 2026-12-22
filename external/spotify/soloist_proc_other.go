//go:build !linux

package spotify

import "os/exec"

// endWithParent does nothing. macOS and Windows have no parent death signal.
func endWithParent(*exec.Cmd) {}
