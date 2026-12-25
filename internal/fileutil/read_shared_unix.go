//go:build !windows

package fileutil

import "os"

// ReadFileShared reads a snapshot without preventing atomic replacement.
func ReadFileShared(path string) ([]byte, error) {
	return os.ReadFile(path)
}
