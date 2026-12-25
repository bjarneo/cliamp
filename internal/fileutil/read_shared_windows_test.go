package fileutil

import (
	"io"
	"path/filepath"
	"testing"
)

func TestSharedReadAllowsAtomicReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "snapshot.json")
	if err := WriteFileAtomic(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := openSharedRead(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := WriteFileAtomic(path, []byte("new"), 0600); err != nil {
		t.Fatalf("replace while a reader is open: %v", err)
	}
	old, err := io.ReadAll(f)
	if err != nil || string(old) != "old" {
		t.Fatalf("open snapshot = %q, %v, want old", old, err)
	}
	current, err := ReadFileShared(path)
	if err != nil || string(current) != "new" {
		t.Fatalf("current snapshot = %q, %v, want new", current, err)
	}
}
