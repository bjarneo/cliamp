//go:build !windows

package pluginservice

import "syscall"

// Do not follow a symlink at the last path component.
const writeOpenFlags = syscall.O_NOFOLLOW
