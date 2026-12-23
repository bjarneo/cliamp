package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A plugin selects its level and its message. Each call writes 1 line with the
// ID of the plugin.
func TestPluginLogWritesOneLine(t *testing.T) {
	const other = "2026-01-02 03:04:05 [other] error: b"
	for _, tt := range []struct{ name, level, msg, want string }{
		{"normal", "info", "Loaded 100% of 2 tracks", "info: Loaded 100% of 2 tracks"},
		{"line break in the message", "info", "a\n" + other, "info: a " + other},
		{"line break in the level", "info: a\n2026-01-02 03:04:05 [other] error", "b", "info: a " + other},
		{"escape sequence", "info", "\x1b[2J\x1b]0;title\x07a", "info: a"},
		{"long message", "info", strings.Repeat("ø", maxLogLine), "info: " + strings.Repeat("ø", maxLogLine/2-3) + "..."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), pluginLogName)
			l := newPluginLogger(path)
			defer l.close()
			l.log("hello", tt.level, "%s", tt.msg)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			_, got, _ := strings.Cut(string(data), " [hello] ")
			if got != tt.want+"\n" {
				t.Errorf("log = %.200q, want %.200q", data, tt.want)
			}
		})
	}
}

// A plugin that logs all the time fills 2 files and not the disk.
func TestPluginLogRotates(t *testing.T) {
	path := filepath.Join(t.TempDir(), pluginLogName)
	l := newPluginLogger(path)
	defer l.close()
	text := strings.Repeat("x", maxLogLine-100)
	for i := range 2*maxLogSize/len(text) + 100 {
		l.log("hello", "info", "%d %s", i, text)
	}
	l.log("hello", "info", "last")
	for _, name := range []string{path, path + ".1"} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if len(data) > maxLogSize {
			t.Errorf("%s has %d bytes, want %d at most", filepath.Base(name), len(data), maxLogSize)
		}
		if ok := strings.HasSuffix(string(data), " [hello] info: last\n"); ok != (name == path) {
			t.Errorf("%s ends with %.100q", filepath.Base(name), data[max(0, len(data)-100):])
		}
	}
}

// A user can delete the log while cliamp runs. Nobody sees a line in the deleted
// file, so the next line starts a new file.
func TestPluginLogAfterADelete(t *testing.T) {
	path := filepath.Join(t.TempDir(), pluginLogName)
	l := newPluginLogger(path)
	defer l.close()
	l.log("hello", "info", "one")
	if err := os.Remove(path); err != nil {
		t.Skipf("the system keeps an open file: %v", err)
	}
	l.log("hello", "info", "two")
	l.log("hello", "info", "three")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); strings.Count(got, "\n") != 2 || !strings.HasSuffix(got, " [hello] info: three\n") {
		t.Errorf("log = %q, want the lines after the delete", got)
	}
}

// The log keeps its lines when they cannot move, and it tries that only once.
func TestPluginLogKeepsLinesThatCannotMove(t *testing.T) {
	path := filepath.Join(t.TempDir(), pluginLogName)
	if err := os.WriteFile(path, []byte(strings.Repeat("a line\n", maxLogSize/7+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path+".1", "dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	l := newPluginLogger(path)
	defer l.close()
	l.log("hello", "info", "one")
	l.log("hello", "info", "two")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data[maxLogSize:]); strings.Count(got, "[cliamp] warn: ") != 1 || strings.Count(got, "[hello] info: ") != 2 {
		t.Errorf("log ends with %q", got)
	}
}
