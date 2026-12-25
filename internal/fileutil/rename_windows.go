package fileutil

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func renameFile(oldpath, newpath string) error {
	fail := func(err error) error {
		return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: err}
	}
	from, err := windows.UTF16PtrFromString(windowsLongPath(oldpath))
	if err != nil {
		return fail(err)
	}
	to, err := filepath.Abs(newpath)
	if err != nil {
		return fail(err)
	}
	name, err := windows.UTF16FromString(windowsLongPath(to))
	if err != nil {
		return fail(err)
	}
	handle, err := windows.CreateFile(from, windows.DELETE|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fail(err)
	}
	f := os.NewFile(uintptr(handle), oldpath)
	defer f.Close()
	var attributes windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &attributes); err != nil {
		return fail(err)
	}
	if attributes.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fail(windows.ERROR_ACCESS_DENIED)
	}

	// MoveFileEx (os.Rename) cannot supersede an open destination, even when
	// its readers share delete access. POSIX semantics keep their old snapshot
	// readable and direct new readers to the replacement.
	type renameInfo struct {
		Flags          uint32
		RootDirectory  windows.Handle
		FileNameLength uint32
		FileName       [1]uint16
	}
	var header renameInfo
	length := len(name) - 1 // FileNameLength excludes the terminating NUL.
	offset := unsafe.Offsetof(header.FileName)
	buf := make([]byte, int(unsafe.Sizeof(header))+length*2)
	info := (*renameInfo)(unsafe.Pointer(&buf[0]))
	info.Flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	info.FileNameLength = uint32(length * 2)
	copy(unsafe.Slice(&info.FileName[0], length), name[:length])
	err = windows.SetFileInformationByHandle(handle, windows.FileRenameInfoEx,
		&buf[0], uint32(offset)+info.FileNameLength)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
		// Older Windows versions and filesystems still support ordinary rename.
		_ = f.Close()
		return os.Rename(oldpath, newpath)
	}
	if err != nil {
		return fail(err)
	}
	return nil
}
