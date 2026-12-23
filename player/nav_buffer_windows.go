//go:build windows

package player

import "os"

// lockBufferFile does nothing, because Windows does not delete an open file.
func lockBufferFile(*os.File) error { return nil }
