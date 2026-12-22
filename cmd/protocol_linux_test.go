//go:build linux

package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProtocolRoundTrip(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_DATA_DIRS", t.TempDir()) // no real system entries
	t.Setenv("PATH", t.TempDir())          // no update-desktop-database or xdg-mime

	var out bytes.Buffer
	if locations, err := handlerStatus(); err != nil || len(locations) != 0 {
		t.Fatalf("status before register = (%v, %v), want (none, nil)", locations, err)
	}
	if err := ProtocolStatus(&out); err != nil {
		t.Fatalf("ProtocolStatus: %v", err)
	}
	if !strings.Contains(out.String(), "is not registered") {
		t.Errorf("status output = %q, want it to report an unregistered scheme", out.String())
	}

	out.Reset()
	if err := ProtocolRegister(&out); err != nil {
		t.Fatalf("ProtocolRegister: %v", err)
	}
	locations, err := handlerStatus()
	if err != nil || len(locations) != 1 {
		t.Fatalf("status after register = (%v, %v), want one location", locations, err)
	}
	path := locations[0]

	entry, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the handler entry: %v", err)
	}
	body := string(entry)
	for _, want := range []string{
		"MimeType=x-scheme-handler/cliamp;",
		" open -- %u",
		"Terminal=true",
		"NoDisplay=true",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("handler entry is missing %q:\n%s", want, body)
		}
	}
	// %u passes a single URL. %U would pass a list, and the open command
	// takes exactly one argument.
	if strings.Contains(body, "%U") {
		t.Errorf("handler entry uses %%U, want %%u:\n%s", body)
	}

	out.Reset()
	if err := ProtocolUnregister(&out); err != nil {
		t.Fatalf("ProtocolUnregister: %v", err)
	}
	if locations, _ := handlerStatus(); len(locations) != 0 {
		t.Errorf("scheme still registered after unregister: %v", locations)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("handler entry still present after unregister: %v", err)
	}
}

// TestProtocolUnregisterWhenAbsent confirms removing a registration that was
// never made is a no-op rather than an error, so the command is safe to run
// twice or to run defensively.
func TestProtocolUnregisterWhenAbsent(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_DATA_DIRS", t.TempDir())

	var out bytes.Buffer
	if err := ProtocolUnregister(&out); err != nil {
		t.Fatalf("ProtocolUnregister on an unregistered scheme: %v", err)
	}
	if !strings.Contains(out.String(), "nothing to do") {
		t.Errorf("output = %q, want it to report nothing to do", out.String())
	}
}

// TestProtocolRegisterIsIdempotent covers re-running register, which happens
// whenever someone reinstalls cliamp to a new path.
func TestProtocolRegisterIsIdempotent(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())

	var out bytes.Buffer
	for i := range 2 {
		if err := ProtocolRegister(&out); err != nil {
			t.Fatalf("ProtocolRegister call %d: %v", i+1, err)
		}
	}
	dir, err := applicationsDir()
	if err != nil {
		t.Fatalf("applicationsDir: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading %s: %v", dir, err)
	}
	if len(entries) != 1 {
		t.Errorf("registering twice produced %d entries, want 1", len(entries))
	}
}

// TestHandlerEntryEscapesNothingUnexpected documents that the executable path
// is interpolated into a Desktop Entry Exec line verbatim. Desktop files have
// their own quoting rules, so a path with a space would need escaping; this
// asserts the common case stays intact and fails loudly if the format changes.
func TestHandlerEntryUsesAbsoluteExecutable(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())

	var out bytes.Buffer
	if err := ProtocolRegister(&out); err != nil {
		t.Fatalf("ProtocolRegister: %v", err)
	}
	locations, err := handlerStatus()
	if err != nil || len(locations) == 0 {
		t.Fatalf("handlerStatus = (%v, %v), want a location", locations, err)
	}
	entry, err := os.ReadFile(locations[0])
	if err != nil {
		t.Fatalf("reading the handler entry: %v", err)
	}
	for _, line := range strings.Split(string(entry), "\n") {
		after, ok := strings.CutPrefix(line, "Exec=")
		if !ok {
			continue
		}
		exe, err := handlerExecutable()
		if err != nil {
			t.Fatal(err)
		}
		arg, err := desktopExecArg(exe)
		if err != nil {
			t.Fatal(err)
		}
		// Field codes must sit outside the quotes to be expanded.
		if want := arg + " open -- %u"; after != want {
			t.Errorf("Exec = %q, want %q", after, want)
		}
		return
	}
	t.Errorf("handler entry has no Exec line:\n%s", entry)
}

// TestHandlerExecutablePrefersStableLink covers a package manager that links
// bin/cliamp to a directory with the version in its name.
func TestHandlerExecutablePrefersStableLink(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	link := filepath.Join(bin, "cliamp")
	if err := os.Symlink(resolved, link); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "cliamp"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, path, want string }{
		{"link to this program", bin, link},
		{"another cliamp", other, resolved},
		{"no cliamp", t.TempDir(), resolved},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("PATH", tt.path)
			got, err := handlerExecutable()
			if err != nil || got != tt.want {
				t.Errorf("handlerExecutable = %q, %v, want %q", got, err, tt.want)
			}
		})
	}
}

// TestDesktopExecArgQuoting covers a plain path, which xdg-open runs only
// without quotes, and the paths that break an unquoted Exec line.
func TestDesktopExecArgQuoting(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		want    string
		wantErr bool
	}{
		{name: "plain", path: "/usr/bin/cliamp", want: "/usr/bin/cliamp"},
		{name: "space", path: "/home/a b/cliamp", want: `"/home/a b/cliamp"`},
		{name: "quote", path: "/home/a\"b/cliamp", want: `"/home/a\\"b/cliamp"`},
		{name: "backslash", path: `/home/a\b/cliamp`, want: `"/home/a\\\\b/cliamp"`},
		{name: "dollar", path: "/home/a$b/cliamp", want: `"/home/a\\$b/cliamp"`},
		{name: "backtick", path: "/home/a`b/cliamp", want: "\"/home/a\\\\`b/cliamp\""},
		{name: "percent", path: "/home/100%u/cliamp", want: "/home/100%%u/cliamp"},
		{name: "percent and space", path: "/home/100% a/cliamp", want: `"/home/100%% a/cliamp"`},
		{name: "letters", path: "/home/bjørn/cliamp", want: "/home/bjørn/cliamp"},
		{name: "newline rejected", path: "/home/a\nExec=evil/cliamp", wantErr: true},
		{name: "carriage return rejected", path: "/home/a\rExec=evil/cliamp", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := desktopExecArg(tt.path)
			if (err != nil) != tt.wantErr {
				t.Fatalf("desktopExecArg(%q) error = %v, wantErr %v", tt.path, err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("desktopExecArg(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

// TestProtocolStatusFindsSystemWideEntry covers the install.sh case: for an
// install outside the home directory the handler entry lands in a system
// applications directory. Status must see it, or a user would be told the
// scheme is unregistered while links still open cliamp.
func TestProtocolStatusFindsSystemWideEntry(t *testing.T) {
	systemShare := t.TempDir()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_DATA_DIRS", systemShare)

	systemApps := filepath.Join(systemShare, "applications")
	if err := os.MkdirAll(systemApps, 0o755); err != nil {
		t.Fatalf("creating %s: %v", systemApps, err)
	}
	systemEntry := filepath.Join(systemApps, desktopFileName)
	if err := os.WriteFile(systemEntry, []byte("[Desktop Entry]\n"), 0o644); err != nil {
		t.Fatalf("writing %s: %v", systemEntry, err)
	}

	locations, err := handlerStatus()
	if err != nil {
		t.Fatalf("handlerStatus: %v", err)
	}
	if len(locations) != 1 || locations[0] != systemEntry {
		t.Fatalf("handlerStatus = %v, want [%s]", locations, systemEntry)
	}

	var out bytes.Buffer
	if err := ProtocolStatus(&out); err != nil {
		t.Fatalf("ProtocolStatus: %v", err)
	}
	if !strings.Contains(out.String(), "is registered") {
		t.Errorf("status output = %q, want it to report a registered scheme", out.String())
	}
}

// TestProtocolStatusOrdersUserEntryFirst confirms the precedence note is
// accurate: XDG_DATA_HOME shadows the system directories.
func TestProtocolStatusOrdersUserEntryFirst(t *testing.T) {
	systemShare := t.TempDir()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_DATA_DIRS", systemShare)
	t.Setenv("PATH", t.TempDir())

	systemApps := filepath.Join(systemShare, "applications")
	if err := os.MkdirAll(systemApps, 0o755); err != nil {
		t.Fatalf("creating %s: %v", systemApps, err)
	}
	if err := os.WriteFile(filepath.Join(systemApps, desktopFileName), []byte("[Desktop Entry]\n"), 0o644); err != nil {
		t.Fatalf("writing the system entry: %v", err)
	}

	var out bytes.Buffer
	if err := ProtocolRegister(&out); err != nil {
		t.Fatalf("ProtocolRegister: %v", err)
	}
	locations, err := handlerStatus()
	if err != nil {
		t.Fatalf("handlerStatus: %v", err)
	}
	if len(locations) != 2 {
		t.Fatalf("handlerStatus = %v, want two locations", locations)
	}
	userDir, _ := applicationsDir()
	if filepath.Dir(locations[0]) != userDir {
		t.Errorf("locations[0] = %s, want the user entry under %s", locations[0], userDir)
	}

	// Unregister removes the writable ones; both are writable here.
	removed, blocked, err := unregisterHandler()
	if err != nil {
		t.Fatalf("unregisterHandler: %v", err)
	}
	if len(removed) != 2 || len(blocked) != 0 {
		t.Errorf("unregisterHandler removed %v, blocked %v; want both removed", removed, blocked)
	}
}
