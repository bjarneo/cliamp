//go:build unix

package resolve

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A list can name a pipe, for example the audio output of another player. An
// open for the tags would wait for a writer, and the start would wait with it.
func TestLocalListWithPipeDoesNotBlock(t *testing.T) {
	dir := t.TempDir()
	pipe := filepath.Join(dir, "output.wav")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	list := filepath.Join(dir, "list.m3u")
	if err := os.WriteFile(list, []byte("#EXTINF:-1,Other player\noutput.wav\noutput.wav\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		got, err := LocalPlaylist(list)
		if err == nil && (len(got) != 2 || got[0].Path != pipe || got[0].Title != "Other player" || got[1].Title != "output") {
			t.Errorf("tracks = %+v, want the pipe with the title of the list and with its name", got)
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("LocalPlaylist: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("LocalPlaylist blocked on a pipe")
	}
}
