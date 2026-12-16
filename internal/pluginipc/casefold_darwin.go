//go:build darwin

package pluginipc

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// darwinPCCaseSensitive is _PC_CASE_SENSITIVE from <unistd.h>. pathconf
// reports the mounted filesystem at a path, including when the path itself is
// a mount point, unlike probing a case-variant of the path's own name.
const darwinPCCaseSensitive = 11

func darwinCaseFoldAt(path string) (bool, bool) {
	for {
		info, err := os.Stat(path)
		if err == nil {
			if !info.IsDir() {
				parent := filepath.Dir(path)
				if parent == path {
					return false, false
				}
				path = parent
				continue
			}
			value, err := unix.Pathconf(path, darwinPCCaseSensitive)
			if err != nil || (value != 0 && value != 1) {
				return false, false
			}
			return value == 0, true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false, false
		}
		path = parent
	}
}
