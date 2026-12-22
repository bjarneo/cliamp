package tracksave

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/playlist"
)

func TestSaveToCopiesTemporaryDownload(t *testing.T) {
	home := setTestHome(t)
	source, err := os.CreateTemp("", "cliamp-save-*.flac")
	if err != nil {
		t.Fatal(err)
	}
	sourcePath := source.Name()
	t.Cleanup(func() { _ = os.Remove(sourcePath) })
	if _, err := source.WriteString("audio"); err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}

	destination, err := SaveTo(context.Background(), playlist.Track{Path: sourcePath, Title: "Song", Artist: "Artist"}, "")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, "Music", "cliamp", "Artist - Song.flac")
	if destination != want {
		t.Fatalf("destination = %q, want %q", destination, want)
	}
	if data, err := os.ReadFile(destination); err != nil || string(data) != "audio" {
		t.Fatalf("saved data = %q, err=%v", data, err)
	}
}

func TestSaveToRejectsUserLibraryFile(t *testing.T) {
	setTestHome(t)
	if _, err := SaveTo(context.Background(), playlist.Track{Path: "/var/lib/music/song.flac"}, ""); err == nil {
		t.Fatal("SaveTo accepted a non-temporary library file")
	}
}

func setTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func TestDirectory(t *testing.T) {
	home := setTestHome(t)
	custom := t.TempDir()
	for _, tt := range []struct{ directory, want string }{
		{"", filepath.Join(home, "Music", "cliamp")},
		{custom, custom},
		{"~", home},
		{"~/Music/saved", filepath.Join(home, "Music", "saved")},
		{"~" + string(filepath.Separator) + "Music", filepath.Join(home, "Music")},
	} {
		if got, err := Directory(tt.directory); err != nil || got != tt.want {
			t.Errorf("Directory(%q) = %q, %v, want %q", tt.directory, got, err, tt.want)
		}
	}
}

func TestDirectoryRejectsRelativePaths(t *testing.T) {
	setTestHome(t)
	for _, directory := range []string{"Music", ".", "..", "../Music", "~music/Music", "./~/Music"} {
		t.Run(directory, func(t *testing.T) {
			got, err := Directory(directory)
			if err == nil || got != "" {
				t.Fatalf("Directory(%q) = %q, %v; want empty path and error", directory, got, err)
			}
		})
	}
}

func TestNeedsDownload(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"https://www.youtube.com/watch?v=abc", true},
		{"https://youtu.be/abc", true},
		{"https://soundcloud.com/artist/track", true},
		{"ytsearch1:lofi", true},
		{"https://radio.example/live.mp3", false},
		{"/tmp/cliamp-download/track.m4a", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := NeedsDownload(playlist.Track{Path: tt.path}); got != tt.want {
				t.Errorf("NeedsDownload(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestSaveToSanitizesFilenameAndGuardsSpecialStems(t *testing.T) {
	tests := []struct {
		name     string
		title    string
		artist   string
		srcBase  string
		wantName string
	}{
		{name: "strips control and NUL chars", title: "So\x00ng\n\r\t", artist: "Art\x1fist", srcBase: "dl.mp3", wantName: "Artist - Song.mp3"},
		{name: "replaces slashes and backslashes", title: `a/b\c:d*e?f"g<h>i|j`, artist: "", srcBase: "dl.mp3", wantName: "a_b_c_d_e_f_g_h_i_j.mp3"},
		{name: "guards dot stem", title: ".", artist: "", srcBase: "dl.flac", wantName: "track.flac"},
		{name: "guards dotdot stem", title: "..", artist: "", srcBase: "dl.flac", wantName: "track.flac"},
		{name: "guards dotdot with NUL", title: ".\x00.", artist: "", srcBase: "dl.flac", wantName: "track.flac"},
		{name: "guards empty stem", title: "\x00\n  ", artist: "\r\t", srcBase: ".mp3", wantName: "track.mp3"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			tmpDir := filepath.Join(root, "tmp")
			saveDir := filepath.Join(root, "saved")
			if err := os.MkdirAll(tmpDir, 0o755); err != nil {
				t.Fatal(err)
			}
			for _, env := range []string{"TMPDIR", "TMP", "TEMP"} {
				t.Setenv(env, tmpDir)
			}
			srcPath := filepath.Join(tmpDir, tt.srcBase)
			if err := os.WriteFile(srcPath, []byte("audio-bytes"), 0o600); err != nil {
				t.Fatal(err)
			}

			dest, err := SaveTo(context.Background(), playlist.Track{
				Path:   srcPath,
				Title:  tt.title,
				Artist: tt.artist,
			}, saveDir)
			if err != nil {
				t.Fatalf("SaveTo() error = %v", err)
			}
			want := filepath.Join(saveDir, tt.wantName)
			if dest != want {
				t.Fatalf("dest = %q, want %q", dest, want)
			}
			if filepath.Dir(dest) != saveDir {
				t.Fatalf("dest dir = %q, want %q", filepath.Dir(dest), saveDir)
			}
			data, err := os.ReadFile(dest)
			if err != nil || string(data) != "audio-bytes" {
				t.Fatalf("saved content = %q, err = %v", data, err)
			}
		})
	}
}

// A file name holds 255 bytes on most file systems, which is 85 characters in
// Chinese, Japanese or Korean.
func TestSaveToLimitsTheName(t *testing.T) {
	tmpDir := t.TempDir()
	for _, env := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(env, tmpDir)
	}
	src := filepath.Join(tmpDir, "dl.flac")
	if err := os.WriteFile(src, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, artist, title, want string
	}{
		{"long title", "Artist", strings.Repeat("音", 90), "Artist - " + strings.Repeat("音", 50) + ".flac"},
		{"long artist", strings.Repeat("é", 200), "Song", strings.Repeat("é", 30) + " - Song.flac"},
		{"cut inside a character", "A", "ab" + strings.Repeat("音", 90), "A - ab" + strings.Repeat("音", 49) + ".flac"},
		{"cut before a space", "A", strings.Repeat("a", 149) + " b", "A - " + strings.Repeat("a", 149) + ".flac"},
		{"at the limit", strings.Repeat("a", 60), strings.Repeat("b", 150), strings.Repeat("a", 60) + " - " + strings.Repeat("b", 150) + ".flac"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			got, err := SaveTo(context.Background(), playlist.Track{Path: src, Artist: tt.artist, Title: tt.title}, dir)
			if want := filepath.Join(dir, tt.want); err != nil || got != want {
				t.Fatalf("SaveTo() = %q, %v, want %q", got, err, want)
			}
		})
	}
}

func TestSaveToRejectsUnsafeSourcesAndSameFile(t *testing.T) {
	root := t.TempDir()
	tmpDir := filepath.Join(root, "tmp")
	outsideDir := filepath.Join(root, "outside")
	saveDir := filepath.Join(root, "saved")
	for _, d := range []string{tmpDir, outsideDir, saveDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, env := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(env, tmpDir)
	}

	outsideFile := filepath.Join(outsideDir, "secret.flac")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(tmpDir, "subdir.flac")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sameFile := filepath.Join(tmpDir, "Artist - Song.flac")
	if err := os.WriteFile(sameFile, []byte("keep-me"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name      string
		setup     func(t *testing.T) (playlist.Track, string)
		wantError string
	}{
		{
			name: "rejects directory inside temp dir",
			setup: func(t *testing.T) (playlist.Track, string) {
				return playlist.Track{Path: subDir, Title: "Dir"}, saveDir
			},
			wantError: "only yt-dlp tracks, such as YouTube, can be saved",
		},
		{
			name: "rejects symlink pointing outside temp dir",
			setup: func(t *testing.T) (playlist.Track, string) {
				if runtime.GOOS == "windows" {
					t.Skip("symlink creation requires elevated permissions on Windows")
				}
				link := filepath.Join(tmpDir, "escape.flac")
				if err := os.Symlink(outsideFile, link); err != nil {
					t.Fatal(err)
				}
				return playlist.Track{Path: link, Title: "Escape"}, saveDir
			},
			wantError: "only yt-dlp tracks, such as YouTube, can be saved",
		},
		{
			name: "rejects same-file copy",
			setup: func(t *testing.T) (playlist.Track, string) {
				return playlist.Track{Path: sameFile, Title: "Song", Artist: "Artist"}, tmpDir
			},
			wantError: "same file",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			track, dir := tt.setup(t)
			dest, err := SaveTo(context.Background(), track, dir)
			if err == nil || !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("SaveTo() = (%q, %v), want error containing %q", dest, err, tt.wantError)
			}
		})
	}

	// Verify SaveTo kept the same-file source intact.
	data, err := os.ReadFile(sameFile)
	if err != nil || string(data) != "keep-me" {
		t.Fatalf("sameFile content = %q, err = %v", data, err)
	}
}

func TestSaveToAvoidsOverwritingExistingFilesAndSymlinks(t *testing.T) {
	root := t.TempDir()
	tmpDir := filepath.Join(root, "tmp")
	saveDir := filepath.Join(root, "saved")
	victimDir := filepath.Join(root, "victim")
	for _, d := range []string{tmpDir, saveDir, victimDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, env := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(env, tmpDir)
	}

	src := filepath.Join(tmpDir, "dl.flac")
	if err := os.WriteFile(src, []byte("new-audio"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Pre-populate an existing regular file at the primary destination.
	existing := filepath.Join(saveDir, "Artist - Song.flac")
	if err := os.WriteFile(existing, []byte("existing-audio"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Also plant a symlink at the first collision slot on POSIX platforms.
	victim := filepath.Join(victimDir, "target.txt")
	if err := os.WriteFile(victim, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantDest := filepath.Join(saveDir, "Artist - Song (1).flac")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(victim, wantDest); err != nil {
			t.Fatal(err)
		}
		wantDest = filepath.Join(saveDir, "Artist - Song (2).flac")
	}

	dest, err := SaveTo(context.Background(), playlist.Track{
		Path:   src,
		Title:  "Song",
		Artist: "Artist",
	}, saveDir)
	if err != nil {
		t.Fatalf("SaveTo() error = %v", err)
	}
	if dest != wantDest {
		t.Fatalf("dest = %q, want %q", dest, wantDest)
	}
	if got, err := os.ReadFile(dest); err != nil || string(got) != "new-audio" {
		t.Fatalf("new file content = %q, err = %v", got, err)
	}
	if got, err := os.ReadFile(existing); err != nil || string(got) != "existing-audio" {
		t.Fatalf("existing file was overwritten: %q, err = %v", got, err)
	}
	if got, err := os.ReadFile(victim); err != nil || string(got) != "untouched" {
		t.Fatalf("symlink target was modified: %q, err = %v", got, err)
	}
}

// fakeYTDL puts a yt-dlp shell script on PATH. $url is the page and $file is
// the target in the folder of -o. As yt-dlp does, the script keeps a file with
// that name, and it adds to a partial file. It runs extra before the rename.
func fakeYTDL(t *testing.T, extra string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("skipping Unix shell script test on Windows")
	}
	script := `#!/bin/sh
for url; do :; done
while [ "$1" != -o ]; do shift; done
file="${2%/*}/Artist - Song.m4a"
if [ ! -e "$file" ]; then
	printf 'audio of %s' "$url" >> "$file.part"
	` + extra + `
	mv "$file.part" "$file" || exit 1
fi
printf '"%s"\n' "$file"
`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// savedFiles returns the content of each file in dir by its name. A folder
// that a download left there fails the test.
func savedFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string)
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[e.Name()] = string(data)
	}
	return files
}

const (
	pageOne = "https://www.youtube.com/watch?v=one"
	pageTwo = "https://www.youtube.com/watch?v=two"
)

func TestSaveToDownload(t *testing.T) {
	tests := []struct {
		name  string
		extra string // added to the fake yt-dlp
		pages []string
		saved []string // returned file for each page, "" for an error
		files map[string]string
	}{
		{
			name:  "tracks with one name",
			pages: []string{pageOne, pageTwo},
			saved: []string{"Artist - Song.m4a", "Artist - Song (1).m4a"},
			files: map[string]string{"Artist - Song.m4a": "audio of " + pageOne, "Artist - Song (1).m4a": "audio of " + pageTwo},
		},
		{
			name:  "one track again",
			pages: []string{pageOne, pageTwo, pageTwo, pageOne},
			saved: []string{"Artist - Song.m4a", "Artist - Song (1).m4a", "Artist - Song (1).m4a", "Artist - Song.m4a"},
			files: map[string]string{"Artist - Song.m4a": "audio of " + pageOne, "Artist - Song (1).m4a": "audio of " + pageTwo},
		},
		{
			name:  "cover that the yt-dlp config asks for",
			extra: `printf cover > "${file%.m4a}.webp"`,
			pages: []string{pageOne},
			saved: []string{"Artist - Song.m4a"},
			files: map[string]string{"Artist - Song.m4a": "audio of " + pageOne, "Artist - Song.webp": "cover"},
		},
		{
			name:  "one track again with metadata that changed",
			extra: `printf "metadata$(cat "$0.again" 2>/dev/null)" > "${file%.m4a}.info.json"; printf ' again' > "$0.again"`,
			pages: []string{pageOne, pageOne},
			saved: []string{"Artist - Song.m4a", "Artist - Song.m4a"},
			files: map[string]string{"Artist - Song.m4a": "audio of " + pageOne, "Artist - Song.info.json": "metadata"},
		},
		{
			name:  "failed download",
			extra: "echo 'ERROR: no more data' >&2; exit 1",
			pages: []string{pageOne},
			saved: []string{""},
			files: map[string]string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeYTDL(t, tt.extra)
			dir := t.TempDir()
			for i, page := range tt.pages {
				want := ""
				if tt.saved[i] != "" {
					want = filepath.Join(dir, tt.saved[i])
				}
				got, err := SaveTo(context.Background(), playlist.Track{Path: page}, dir)
				if got != want || (err != nil) != (want == "") {
					t.Fatalf("SaveTo() of page %d = %q, %v, want %q", i, got, err, want)
				}
			}
			if got := savedFiles(t, dir); !maps.Equal(got, tt.files) {
				t.Fatalf("files = %q, want %q", got, tt.files)
			}
		})
	}
}

// Two downloads with one name must not share a partial file.
func TestSaveToRunsDownloadsApart(t *testing.T) {
	started := t.TempDir()
	// Neither download ends before both have written their partial file.
	fakeYTDL(t, `touch "`+started+`/$$"
	while [ "$(ls "`+started+`" | wc -l)" -lt 2 ]; do sleep 0.01; done`)
	dir := t.TempDir()
	pages := []string{pageOne, pageTwo}
	saved := make([]string, len(pages))
	errs := make([]error, len(pages))
	var wg sync.WaitGroup
	for i, page := range pages {
		wg.Go(func() {
			saved[i], errs[i] = SaveTo(context.Background(), playlist.Track{Path: page}, dir)
		})
	}
	wg.Wait()
	files := savedFiles(t, dir)
	for i, page := range pages {
		if errs[i] != nil {
			t.Fatalf("SaveTo(%q) error = %v", page, errs[i])
		}
		if got := files[filepath.Base(saved[i])]; got != "audio of "+page {
			t.Errorf("%s holds %q, want the audio of %s", saved[i], got, page)
		}
	}
	if len(files) != len(pages) {
		t.Errorf("files = %q, want %d", files, len(pages))
	}
}

func TestSaveToCancelLeavesNoFile(t *testing.T) {
	fakeYTDL(t, "exec sleep 30")
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, cancel)
	if got, err := SaveTo(ctx, playlist.Track{Path: pageOne}, dir); err == nil {
		t.Fatalf("SaveTo() = %q, want an error after the cancel", got)
	}
	if files := savedFiles(t, dir); len(files) != 0 {
		t.Fatalf("files = %q, want none", files)
	}
}
