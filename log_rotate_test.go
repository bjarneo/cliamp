package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/fileutil"
)

// A start moves the last lines of a large cliamp.log to cliamp.log.1, in place
// of an older file. A second cliamp process that has the log open writes its
// next line to cliamp.log.
func TestInitLoggingRotatesLargeLog(t *testing.T) {
	var large strings.Builder
	for i := 0; large.Len() <= 2*maxLogSize; i++ {
		fmt.Fprintf(&large, "line %d %s\n", i, strings.Repeat("x", 100))
	}
	for _, tt := range []struct {
		name string
		log  string
		old  bool // the start moves the lines
	}{
		{"large", large.String(), true},
		{"small", large.String()[:maxLogSize], false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("CLIAMP_CONFIG_DIR", dir)
			path := filepath.Join(dir, "cliamp.log")
			writeLogFile(t, path, tt.log)
			writeLogFile(t, path+".1", "older lines\n")
			other, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()

			closeLog, _, err := initLogging("")
			if err != nil {
				t.Fatal(err)
			}
			defer closeLog()
			applog.Info("a line of this process")
			if _, err := other.WriteString("a line of the other process\n"); err != nil {
				t.Fatal(err)
			}

			log, old := readLogFile(t, path), readLogFile(t, path+".1")
			if !tt.old {
				if !strings.HasPrefix(log, tt.log) || old != "older lines\n" {
					t.Errorf("a log of %d bytes changed: %d bytes, and %d bytes in cliamp.log.1", len(tt.log), len(log), len(old))
				}
				return
			}
			if lines := strings.Split(log, "\n"); len(lines) != 3 || !strings.Contains(lines[0], "a line of this process") || lines[1] != "a line of the other process" {
				t.Errorf("cliamp.log has %d bytes, want the 2 new lines:\n%.300s", len(log), log)
			}
			if len(old) > maxLogSize || len(old) < maxLogSize-200 || !strings.HasPrefix(old, "line ") || !strings.HasSuffix(tt.log, old) {
				t.Errorf("cliamp.log.1 has %d bytes, want the last whole lines within %d bytes:\n%.300s", len(old), maxLogSize, old)
			}
		})
	}
}

// The TUI and headless mode can start at the same time. Only 1 of them moves
// the lines.
func TestRotateLogOfTwoStarts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cliamp takes no file lock on Windows")
	}
	path := filepath.Join(t.TempDir(), "cliamp.log")
	log := strings.Repeat("a line\n", maxLogSize/7+1)
	writeLogFile(t, path, log)
	unlock, err := fileutil.LockFile(path + ".lock") // the first start
	if err != nil {
		t.Fatal(err)
	}
	second := make(chan error)
	go func() { second <- fileutil.RotateLog(path, maxLogSize) }()
	select {
	case err := <-second:
		t.Fatalf("the second start did not wait for the first: %v", err)
	case <-time.After(50 * time.Millisecond): // it sees the large log and waits
	}
	writeLogFile(t, path+".1", log)
	writeLogFile(t, path, "a new line\n")
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	if new, old := readLogFile(t, path), readLogFile(t, path+".1"); new != "a new line\n" || old != log {
		t.Errorf("cliamp.log = %.100q, and cliamp.log.1 has %d bytes, want %d", new, len(old), len(log))
	}
}

// cliamp starts when it cannot move the lines. The log keeps them and names
// the error.
func TestInitLoggingKeepsLogThatCannotMove(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	path := filepath.Join(dir, "cliamp.log")
	log := strings.Repeat("a line\n", maxLogSize/7+1)
	writeLogFile(t, path, log)
	if err := os.MkdirAll(filepath.Join(path+".1", "dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	closeLog, _, err := initLogging("")
	if err != nil {
		t.Fatal(err)
	}
	defer closeLog()
	if rest, ok := strings.CutPrefix(readLogFile(t, path), log); !ok || !strings.Contains(rest, "level=WARN") || !strings.Contains(rest, "cliamp.log.1") {
		t.Errorf("the log lost its lines, or it does not name the error: %.300q", rest)
	}
}

func writeLogFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readLogFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
