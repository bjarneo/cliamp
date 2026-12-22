package fileutil

import (
	"path/filepath"
	"testing"
	"time"
)

// Each process opens the lock file itself, so a second LockFile in this process
// waits as another process does.
func TestLockFileWaitsForTheOtherHolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml.lock")
	unlock, err := LockFile(path)
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		unlock func() error
		err    error
	}
	second := make(chan result, 1)
	go func() {
		unlock, err := LockFile(path)
		second <- result{unlock, err}
	}()
	select {
	case r := <-second:
		t.Fatalf("the second LockFile did not wait, error %v", r.err)
	case <-time.After(100 * time.Millisecond):
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-second:
		if r.err != nil {
			t.Fatal(r.err)
		}
		if err := r.unlock(); err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the second LockFile did not get the released lock")
	}
}
