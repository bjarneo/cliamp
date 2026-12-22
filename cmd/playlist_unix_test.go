//go:build !windows

package cmd

import (
	"errors"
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

// A read-only file refuses an export. A file that the user can write takes it,
// also in a read-only folder.
func TestPlaylistExportFollowsThePermissions(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write each file")
	}
	tests := []struct {
		name         string
		file, folder os.FileMode
		wantErr      error
		want         string
	}{
		{"read-only file", 0o444, 0o755, os.ErrPermission, "last export"},
		{"read-only folder", 0o644, 0o555, nil, "song.mp3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			folder := filepath.Join(setupTestEnv(t), "out")
			prov, err := newProvider()
			if err != nil {
				t.Fatal(err)
			}
			if err := prov.CreateTrackPlaylist("web", []playlist.Track{{Path: "https://media.example.com/song.mp3", Title: "Song"}}); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(folder, 0o755); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(folder, "web.m3u")
			if err := os.WriteFile(file, []byte("last export"), tt.file); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(folder, tt.folder); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(folder, 0o755) })
			if err := PlaylistExport("web", "m3u", file); !errors.Is(err, tt.wantErr) {
				t.Errorf("PlaylistExport = %v, want %v", err, tt.wantErr)
			}
			if data, err := os.ReadFile(file); err != nil || !strings.Contains(string(data), tt.want) {
				t.Errorf("file = %q, %v, want %q", data, err, tt.want)
			}
		})
	}
}
