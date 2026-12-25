package audioinfo

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseDuration(t *testing.T) {
	tests := []struct {
		in   string
		want int
	}{
		{"NaN", 0},
		{"Inf", 0},
		{"+Inf", 0},
		{"-Inf", 0},
		{"-1", 0},
		{"0", 0},
		{"", 0},
		{"N/A", 0},
		{"12.5\n", 12},
		{"2147483647", 2147483647},
		{"2147483647.9", 0},
		{"2147483648", 0},
		{"1e30", 0},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := parseDuration(tt.in); got != tt.want {
				t.Fatalf("parseDuration(%q) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}

// fakeFFprobe puts an ffprobe script first on PATH. The length of a file is its
// content. The script logs each file, and waits with the file wait.mp3 until
// the test ends the call.
func fakeFFprobe(t *testing.T, body string) (dir string, probed func() string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake ffprobe binary is a shell script")
	}
	bin, dir := t.TempDir(), t.TempDir()
	log := filepath.Join(bin, "log")
	script := "#!/bin/sh\nfor file; do :; done\nfile=${file#file:}\nname=${file##*/}\necho \"$name\" >> '" + log + "'\n" + body + "\ncat \"$file\"\n"
	if err := os.WriteFile(filepath.Join(bin, "ffprobe"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir, func() string {
		data, _ := os.ReadFile(log)
		os.Remove(log)
		return string(data)
	}
}

func writeLength(t *testing.T, path, secs string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(secs), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A call that stops early keeps the lengths that it found, and the next call
// goes on with the other files.
func TestCacheGoesOnWhereItStopped(t *testing.T) {
	dir, probed := fakeFFprobe(t, `[ "$name" != wait.mp3 ] || exec sleep 60`)
	a := writeLength(t, filepath.Join(dir, "a.mp3"), "61.5")
	bad := writeLength(t, filepath.Join(dir, "bad.mp3"), "no length")
	wait := writeLength(t, filepath.Join(dir, "wait.mp3"), "30")
	missing := filepath.Join(dir, "missing.mp3")
	paths := []string{a, bad, missing, wait}

	var c Cache
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	want := map[string]int{a: 61, bad: 0, missing: 0, wait: 0}
	if got := c.Durations(ctx, paths); !maps.Equal(got, want) {
		t.Fatalf("lengths of the call that stops = %v, want %v", got, want)
	}
	if got := probed(); strings.Count(got, "\n") != 3 {
		t.Fatalf("files read = %q, want 3", got)
	}

	// The file is ready now, and another file changed.
	if err := os.Rename(wait, filepath.Join(dir, "ready.mp3")); err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(dir, "ready.mp3")
	writeLength(t, a, "100")
	want = map[string]int{a: 100, bad: 0, ready: 30}
	if got := c.Durations(t.Context(), []string{a, bad, ready}); !maps.Equal(got, want) {
		t.Fatalf("lengths of the next call = %v, want %v", got, want)
	}
	if got := probed(); strings.Contains(got, "bad.mp3") || strings.Count(got, "\n") != 2 {
		t.Fatalf("files read = %q, want only the changed and the new one", got)
	}
	if got := c.Durations(t.Context(), []string{a, bad, ready}); !maps.Equal(got, want) {
		t.Fatalf("lengths of the last call = %v, want %v", got, want)
	}
	if got := probed(); got != "" {
		t.Fatalf("files read = %q, want none", got)
	}
}

// Each fake ffprobe waits until another one runs too.
func TestCacheReadsFilesAtTheSameTime(t *testing.T) {
	meet := t.TempDir()
	dir, _ := fakeFFprobe(t, `: > '`+meet+`'/"$name"
i=0
while [ $i -lt 200 ]; do
	set -- '`+meet+`'/*
	[ $# -lt 2 ] || break
	i=$((i+1))
	sleep 0.05
done
[ $i -lt 200 ] || exit 1`)
	a := writeLength(t, filepath.Join(dir, "a.mp3"), "1")
	b := writeLength(t, filepath.Join(dir, "b.mp3"), "2")
	var c Cache
	if got, want := c.Durations(t.Context(), []string{a, b}), (map[string]int{a: 1, b: 2}); !maps.Equal(got, want) {
		t.Fatalf("lengths = %v, want %v", got, want)
	}
}

// A playlist entry such as tcp://host must not make ffprobe open a connection.
func TestDurationReadsOnlyLocalFiles(t *testing.T) {
	_, probed := fakeFFprobe(t, `echo "$*" >> "${0%/*}/log"; echo 42; exit`)
	if got := Duration(t.Context(), "tcp://127.0.0.1:1"); got != 42 {
		t.Fatalf("Duration = %d, want 42", got)
	}
	got := probed()
	for _, want := range []string{"-protocol_whitelist file ", "-i file:tcp://127.0.0.1:1\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("ffprobe arguments = %q, want %q", got, want)
		}
	}
}
