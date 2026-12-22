package pluginservice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestNotifyUsesCallDeadline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX sh for fake notify-send")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notify-send"), []byte("#!/bin/sh\nexec sleep 5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	s := testService(t, "test", nil, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := s.Call(ctx, "notify", []byte(`{"title":"test"}`)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("notify error = %v, context error = %v", err, ctx.Err())
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("notify took %v, want less than one second", elapsed)
	}
}

// macOS and Windows supply no notify-send. The error tells the plugin author
// what the call needs.
func TestNotifyWithoutProgram(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	s := testService(t, "test", nil, nil)
	if _, err := s.Call(t.Context(), "notify", []byte(`{"title":"test"}`)); err == nil || !strings.Contains(err.Error(), "needs the program notify-send") {
		t.Fatalf("notify error = %v, want the program that it needs", err)
	}
}

func TestNotifyPassesEndOfOptionsAndMinimalEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX sh for fake notify-send")
	}

	tests := []struct {
		name     string
		title    string
		body     string
		wantArgs []string
	}{
		{"title only", "Now Playing", "", []string{"--", "Now Playing"}},
		{"title and body", "Song", "Artist", []string{"--", "Song", "Artist"}},
		{"flag-like title", "--icon=/etc/passwd", "-u", []string{"--", "--icon=/etc/passwd", "-u"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			argsOut := filepath.Join(dir, "args.txt")
			envOut := filepath.Join(dir, "env.txt")

			script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$@\" > %q\nenv > %q\n", argsOut, envOut)
			bin := filepath.Join(dir, "notify-send")
			if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}

			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/run/user/1000/bus")
			t.Setenv("DISPLAY", ":0")
			t.Setenv("WAYLAND_DISPLAY", "wayland-0")
			t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
			t.Setenv("LD_PRELOAD", "/tmp/evil.so")
			t.Setenv("CLIAMP_TEST_SECRET", "supersecret")
			s := testService(t, "notify-test", nil, nil)
			call(t, s, "notify", args{"title": tt.title, "body": tt.body})

			gotArgsRaw, err := os.ReadFile(argsOut)
			if err != nil {
				t.Fatalf("read args: %v", err)
			}
			gotArgs := strings.Split(strings.TrimSuffix(string(gotArgsRaw), "\n"), "\n")
			if len(gotArgs) != len(tt.wantArgs) {
				t.Fatalf("args = %q, want %q", gotArgs, tt.wantArgs)
			}
			for i := range tt.wantArgs {
				if gotArgs[i] != tt.wantArgs[i] {
					t.Errorf("arg[%d] = %q, want %q", i, gotArgs[i], tt.wantArgs[i])
				}
			}

			gotEnvRaw, err := os.ReadFile(envOut)
			if err != nil {
				t.Fatalf("read env: %v", err)
			}
			gotEnv := string(gotEnvRaw)
			for _, want := range []string{
				"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
				"DISPLAY=:0",
				"WAYLAND_DISPLAY=wayland-0",
				"XDG_RUNTIME_DIR=/run/user/1000",
			} {
				if !strings.Contains(gotEnv, want) {
					t.Errorf("notify-send env missing %q", want)
				}
			}
			for _, forbidden := range []string{"LD_PRELOAD=", "CLIAMP_TEST_SECRET="} {
				if strings.Contains(gotEnv, forbidden) {
					t.Errorf("notify-send env leaked %q", forbidden)
				}
			}
		})
	}
}
