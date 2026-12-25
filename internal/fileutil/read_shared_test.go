package fileutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadFileSharedReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "résumé.json")
	if err := os.WriteFile(path, []byte("saved"), 0400); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFileShared(path)
	if err != nil || string(got) != "saved" {
		t.Fatalf("snapshot = %q, %v", got, err)
	}
}

func TestReadFileSharedMissing(t *testing.T) {
	_, err := ReadFileShared(filepath.Join(t.TempDir(), "missing.json"))
	if !os.IsNotExist(err) {
		t.Fatalf("missing file = %v, want a not-exist error", err)
	}
}
