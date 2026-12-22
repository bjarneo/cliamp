//go:build windows

package ipc

import "os"

// fileOwnedByUser does not check the owner on Windows.
func fileOwnedByUser(os.FileInfo) bool { return true }
