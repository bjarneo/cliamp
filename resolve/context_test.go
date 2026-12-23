package resolve

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeYTDL puts a yt-dlp shell script with body on PATH for the test.
func fakeYTDL(t *testing.T, body string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("skipping Unix shell script test on Windows")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// The config of the user can add lines to the output of yt-dlp, and it can
// convert the download to a file with another name.
func TestDownloadYTDLContext(t *testing.T) {
	// The script saves a file in the folder of -o. named prints its path as
	// --print after_move:%(filepath)j does.
	const save = `while [ "$1" != -o ]; do shift; done
dir=${2%/*}
printf audio > "$dir/Artist - Söng.opus"
named() { printf '"%s"\n' "$dir/Artist - S\\u00f6ng.$1"; }
`
	tests := []struct {
		name    string
		script  string
		want    string // file name in the save directory
		wantErr string
	}{
		{name: "downloaded file", script: save + "named opus", want: "Artist - Söng.opus"},
		{name: "lines of the config around the path", script: save + "echo Söng\nnamed webm\nnamed opus\necho '{\"id\":\"v1\"}'\necho 42", want: "Artist - Söng.opus"},
		{name: "only a file that does not exist", script: save + "named webm", wantErr: "no file downloaded"},
		{name: "no file", script: "echo Song", wantErr: "no file downloaded"},
		{name: "yt-dlp error", script: "echo 'ERROR: video unavailable' >&2\nexit 1", wantErr: "ERROR: video unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeYTDL(t, tt.script)
			dir := t.TempDir()
			got, err := DownloadYTDLContext(context.Background(), "https://example.com/v1", dir)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("DownloadYTDLContext() = %q, %v, want an error with %q", got, err, tt.wantErr)
				}
				return
			}
			if want := filepath.Join(dir, tt.want); err != nil || got != want {
				t.Fatalf("DownloadYTDLContext() = %q, %v, want %q", got, err, want)
			}
		})
	}
}

// A file name holds 255 bytes on most file systems. The limits also leave room
// for the names of fragments, such as .part-Frag1234.part.
func TestDownloadYTDLContextLimitsTheName(t *testing.T) {
	fakeYTDL(t, `while [ "$1" != -o ]; do shift; done; echo "$2" >&2; exit 1`)
	_, err := DownloadYTDLContext(context.Background(), "https://example.com/v1", t.TempDir())
	if want := "%(artist,uploader).60B - %(title).150B.%(ext)s"; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("output template in %v, want %s", err, want)
	}
}

// The download directory is no template, so yt-dlp must not replace a field in
// its name.
func TestDownloadYTDLContextKeepsTheDirectory(t *testing.T) {
	fakeYTDL(t, `while [ "$1" != -o ]; do shift; done; echo "$2" >&2; exit 1`)
	dir := filepath.Join(t.TempDir(), "100% %(id)s")
	_, err := DownloadYTDLContext(context.Background(), "https://example.com/v1", dir)
	if want := filepath.Join("100%% %%(id)s", "%("); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("output template in %v, want %s", err, want)
	}
}

// TestContextVariantsStopAtCancel checks that a cancel stops a slow yt-dlp
// run at once.
func TestContextVariantsStopAtCancel(t *testing.T) {
	tests := []struct {
		name string
		run  func(ctx context.Context, dir string) error
	}{
		{
			name: "RemoteContext",
			run: func(ctx context.Context, _ string) error {
				_, err := RemoteContext(ctx, []string{"ytsearch:slow query"})
				return err
			},
		},
		{
			name: "DownloadYTDLContext",
			run: func(ctx context.Context, dir string) error {
				_, err := DownloadYTDLContext(ctx, "https://example.com/v1", dir)
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeYTDL(t, "exec sleep 30")
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(100*time.Millisecond, cancel)
			start := time.Now()
			if err := tt.run(ctx, t.TempDir()); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
			if elapsed := time.Since(start); elapsed > 5*time.Second {
				t.Fatalf("returned after %v, want it to stop at the cancel", elapsed)
			}
		})
	}
}
