package fileutil

import (
	"bytes"
	"os"
)

// RotateLog moves the last maxSize bytes of a larger log at path to path.1, in
// place of the older lines there. The log keeps its file, because another
// cliamp process can have it open and appends to it. The lock keeps 2 processes
// apart.
func RotateLog(path string, maxSize int64) error {
	if info, err := os.Stat(path); err != nil || info.Size() <= maxSize {
		return err
	}
	unlock, err := LockFile(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() <= maxSize { // another process moved the lines
		return err
	}
	old := make([]byte, maxSize)
	if _, err := f.ReadAt(old, info.Size()-maxSize); err != nil {
		return err
	}
	// The first line can lack its start.
	if _, lines, ok := bytes.Cut(old, []byte("\n")); ok {
		old = lines
	}
	if err := WriteFileAtomic(path+".1", old, 0o600); err != nil {
		return err
	}
	return f.Truncate(0)
}
