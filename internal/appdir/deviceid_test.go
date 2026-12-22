package appdir

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func mustDeviceID(t *testing.T) string {
	t.Helper()
	id, err := DeviceID()
	if err != nil {
		t.Fatalf("DeviceID() error: %v", err)
	}
	if id == "" {
		t.Fatal("DeviceID() is empty")
	}
	return id
}

func TestDeviceIDStaysTheSameInOneHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	first := mustDeviceID(t)
	if again := mustDeviceID(t); again != first {
		t.Fatalf("second DeviceID() = %q, want %q", again, first)
	}
	info, err := os.Stat(filepath.Join(home, ".local", "share", "cliamp", "device_id"))
	if err != nil {
		t.Fatalf("stat device ID: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("device ID mode = %v, want 0600", info.Mode().Perm())
	}

	t.Setenv("HOME", t.TempDir())
	if other := mustDeviceID(t); other == first {
		t.Fatalf("2 home directories have the same device ID %q", first)
	}
}

func TestDeviceIDReplacesAnUnusableFile(t *testing.T) {
	for _, tt := range []struct {
		name, content, want string
	}{
		{name: "saved ID", content: "K7XQ2MWNPDR4T6BVCAZEYSHJ5L\n", want: "K7XQ2MWNPDR4T6BVCAZEYSHJ5L"},
		{name: "empty file"},
		{name: "zeros after a power loss", content: "\x00\x00\x00\x00"},
		{name: "characters that break a header", content: "a\", Token=\"b"},
		{name: "2 lines", content: "ABCDEF\nGHIJKL\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			dir := filepath.Join(home, ".local", "share", "cliamp")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "device_id"), []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			got := mustDeviceID(t)
			if tt.want != "" && got != tt.want {
				t.Fatalf("DeviceID() = %q, want the saved ID %q", got, tt.want)
			}
			if tt.want == "" && got == tt.content {
				t.Fatalf("DeviceID() = %q, want a new ID", got)
			}
			if again := mustDeviceID(t); again != got {
				t.Fatalf("second DeviceID() = %q, want %q", again, got)
			}
		})
	}
}

// Processes that start at the same time agree on one ID.
func TestDeviceIDConcurrentFirstUse(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fileutil.LockFile takes no lock on Windows")
	}
	t.Setenv("HOME", t.TempDir())
	ids := make([]string, 16)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() { ids[i], _ = DeviceID() })
	}
	wg.Wait()
	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Fatalf("concurrent device IDs = %q, want one ID", ids)
		}
	}
}

func TestDeviceIDReportsAnUnusableDataDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", file)
	if id, err := DeviceID(); err == nil {
		t.Fatalf("DeviceID() = %q, want an error when the data directory cannot exist", id)
	}
}
