//go:build !windows && !linux

package pluginservice

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateUnixRootAncestors(t *testing.T) {
	dir := ipcTempDir(t)
	unsafe := filepath.Join(dir, "unsafe")
	if err := os.Mkdir(unsafe, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unsafe, 0o777); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unsafe, 0o700) })
	if err := validateUnixRootAncestors(filepath.Join(unsafe, "root")); err == nil || !strings.Contains(err.Error(), "writable parent") {
		t.Fatalf("writable ancestor error = %v", err)
	}
	if err := validateUnixRootAncestors(filepath.Join(dir, "root")); err != nil {
		t.Fatalf("trusted ancestor chain rejected: %v", err)
	}
}
