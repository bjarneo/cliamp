//go:build !windows

package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
)

// A shell gives a pipe for -o >(command). The export must write to it and not
// replace it with a file.
func TestPlaylistExportWritesToAPipe(t *testing.T) {
	home := setupTestEnv(t)
	prov, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	if err := prov.CreateTrackPlaylist("web", []playlist.Track{{Path: "https://media.example.com/song.mp3", Title: "Song"}}); err != nil {
		t.Fatal(err)
	}
	pipe := filepath.Join(home, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	// An open for reading and writing does not wait for the other end.
	reader, err := os.OpenFile(pipe, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := PlaylistExport("web", "m3u", pipe); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(pipe); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("output after the export = %v, %v, want the pipe", info, err)
	}
	buf := make([]byte, 4096)
	if n, err := reader.Read(buf); err != nil || !strings.Contains(string(buf[:n]), "song.mp3") {
		t.Fatalf("pipe = %q, %v, want the track", buf[:n], err)
	}
}
