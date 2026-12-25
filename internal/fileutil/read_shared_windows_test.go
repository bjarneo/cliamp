package fileutil

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsLongPath(t *testing.T) {
	long := strings.Repeat(`directory\`, 30) + "snapshot.json"
	for _, tt := range []struct{ path, want string }{
		{`C:\short\snapshot.json`, `C:\short\snapshot.json`},
		{`C:\` + long, `\\?\C:\` + long},
		{`\\server\share\` + long, `\\?\UNC\server\share\` + long},
		{`\\?\C:\` + long, `\\?\C:\` + long},
		{`\\.\C:\` + long, `\\.\C:\` + long},
		{`\??\C:\` + long, `\??\C:\` + long},
		{`//?/C:/` + long, `\\?\C:\` + long},
		{`//./C:/` + long, `\\.\C:\` + long},
	} {
		if got := windowsLongPath(tt.path); got != tt.want {
			t.Errorf("windowsLongPath(%q) = %q, want %q", tt.path, got, tt.want)
		}
	}
	abs, err := filepath.Abs(long)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := windowsLongPath(long), windowsLongPath(abs); got != want {
		t.Errorf("relative long path = %q, want %q", got, want)
	}
}

func TestReadFileSharedLongPath(t *testing.T) {
	dir := t.TempDir()
	for len(dir) < 280 {
		dir = filepath.Join(dir, "long-directory")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "résumé.json")
	if err := WriteFileAtomic(path, []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFileShared(path)
	if err != nil || string(got) != "saved" {
		t.Fatalf("long-path snapshot = %q, %v, want saved", got, err)
	}
}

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
