//go:build windows

package pluginservice

// Windows does not provide O_NOFOLLOW.
const writeOpenFlags = 0
