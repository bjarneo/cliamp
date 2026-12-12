package fileutil

import (
	"fmt"
	"os"
)

// ReadDir rejects a regular file even when Windows reports an empty directory.
func ReadDir(path string) ([]os.DirEntry, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", path)
	}
	return os.ReadDir(path)
}
