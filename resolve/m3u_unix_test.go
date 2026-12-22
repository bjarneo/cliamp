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

// Windows players write a backslash between folders.
func TestLocalListBackslashes(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"lists/x.mp3", "lists/sub/a.mp3", "lists/My Song.mp3", "music/b.mp3", `lists/real\name.mp3`, `lists/both\c.mp3`, "lists/both/c.mp3"} {
		writeFiles(t, filepath.Join(dir, name))
	}
	checkLocalEntries(t, filepath.Join(dir, "lists"), []localEntry{
		{"folder", `sub\a.mp3`, "{dir}/sub/a.mp3"},
		{"folder and percent code", `.\My%20Song.mp3`, "{dir}/My Song.mp3"},
		{"same folder", `.\My Song.mp3`, "{dir}/My Song.mp3"},
		{"parent folder", `..\music\b.mp3`, filepath.Join(dir, "music", "b.mp3")},
		{"absolute path", `{dir}\sub\a.mp3`, "{dir}/sub/a.mp3"},
		{"file with a backslash in its name", `real\name.mp3`, `{dir}/real\name.mp3`},
		{"both names exist", `both\c.mp3`, `{dir}/both\c.mp3`},
		{"missing file", `sub\none.mp3`, `{dir}/sub\none.mp3`},
		{"drive path", `C:\Music\a.mp3`, `C:\Music\a.mp3`},
		{"network path", `\\server\share\a.mp3`, `\\server\share\a.mp3`},
	})
}

// A disk from an older system can hold names in another code page. The bytes
// of the entry then name the file.
func TestLocalListKeepsBytesOfExistingName(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "R\xf3s.mp3"), nil, 0o644); err != nil {
		t.Skipf("the file system takes only UTF-8 names: %v", err)
	}
	writeFiles(t, filepath.Join(dir, "Rós.mp3"))
	checkLocalEntries(t, dir, []localEntry{{"bytes of the name", "R\xf3s.mp3", "{dir}/R\xf3s.mp3"}})
}
