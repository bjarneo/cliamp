package pluginipc

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestParsePattern(t *testing.T) {
	valid := []string{
		`ipc:$XDG_RUNTIME_DIR/discord-ipc-*`,
		`ipc:$TMPDIR/discord-ipc-*`,
		`ipc:$TMP/discord-ipc-0`,
		`ipc:$TEMP/app/discord-ipc-*`,
		`ipc:/tmp/discord-ipc-*`,
		`ipc:/tmp/foo.sock`,
		`ipc:$TMPDIR/app/com.discordapp.Discord/discord-ipc-*`,
		`ipc:discord-ipc-*`,
		`ipc:\\.\pipe\discord-ipc-*`,
		`ipc:\\.\pipe\discord-ipc-0`,
	}
	for _, permission := range valid {
		if err := ValidatePermission(permission); err != nil {
			t.Errorf("ValidatePermission(%q) = %v, want nil", permission, err)
		}
	}

	invalid := []string{
		`ipc`,
		`ipc:`,
		`ipc:$HOME/discord-ipc-*`,
		`ipc:/var/run/discord-ipc-*`,
		`ipc:/etc/passwd`,
		`ipc:/tmp/../etc/passwd`,
		`ipc:/tmp/*/discord-ipc-*`,
		`ipc:/tmp/*`,
		`ipc:/tmp/`,
		`ipc:/tmp//foo`,
		`ipc:http://127.0.0.1:6463`,
		`ipc:\\.\pipe\`,
		`ipc:\\.\pipe\foo/bar`,
		`ipc:\\.\pipe\foo*bar\baz`,
		`ipc:/tmp/foo\bar`,
		`ipc:/tmp/foo sock`,
		"ipc:/tmp/foo\n",
		`ipc:$TMPDIR` + "/" + strings.Repeat("a", maxSegmentLen+1),
	}
	for _, permission := range invalid {
		if err := ValidatePermission(permission); err == nil {
			t.Errorf("ValidatePermission(%q) = nil, want error", permission)
		}
	}
}

func TestPolicyAllowMatchesRootsAndFinalWildcard(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix root matching test")
	}
	root, err := os.MkdirTemp("", "pluginipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	t.Setenv("TMPDIR", root)
	t.Setenv("XDG_RUNTIME_DIR", root)
	p := NewPolicy(nil)
	patterns := mustPatterns(t,
		`ipc:$TMPDIR/discord-ipc-*`,
		`ipc:$XDG_RUNTIME_DIR/discord-ipc-*`,
		`ipc:/tmp/discord-ipc-*`,
		`ipc:aurora-ipc-*`,
	)
	if _, err := p.Allow(patterns, `$TMPDIR/discord-ipc-0`); err != nil {
		t.Fatalf("TMPDIR endpoint denied: %v", err)
	}
	if _, err := p.Allow(patterns, `$XDG_RUNTIME_DIR/discord-ipc-9`); err != nil {
		t.Fatalf("XDG_RUNTIME_DIR endpoint denied: %v", err)
	}
	if _, err := p.Allow(patterns, `/tmp/discord-ipc-0`); err != nil {
		t.Fatalf("/tmp endpoint denied: %v", err)
	}
	if _, err := p.Allow(patterns, `$TMPDIR/aurora-ipc-2`); err != nil {
		t.Fatalf("bare pattern endpoint denied: %v", err)
	}
	if _, err := p.Allow(patterns, `$TMPDIR/other.sock`); err == nil {
		t.Fatal("unmatched endpoint allowed")
	}
	if _, err := p.Allow(patterns, `$TMPDIR/sub/discord-ipc-0`); err == nil {
		t.Fatal("nested endpoint allowed")
	}

	onlyRoot := mustPatterns(t, `ipc:$TMPDIR/inner/discord-ipc-*`)
	if _, err := p.Allow(onlyRoot, `$TMPDIR/inner/discord-ipc-1`); err != nil {
		t.Fatalf("nested pattern denied: %v", err)
	}
	if _, err := p.Allow(onlyRoot, `$TMPDIR/discord-ipc-1`); err == nil {
		t.Fatal("endpoint outside nested pattern allowed")
	}
}

func TestPolicyRejectsEscapesAndReservedPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink reservation test uses Unix paths")
	}
	root, err := os.MkdirTemp("", "pluginipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	t.Setenv("TMPDIR", root)
	t.Setenv("XDG_RUNTIME_DIR", root)

	link := filepath.Join(root, "escape")
	if err := os.Symlink("/etc/passwd", link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	reserved := filepath.Join(root, "cliamp.sock")
	sock := filepath.Join(root, "nested")
	if err := os.MkdirAll(sock, 0o755); err != nil {
		t.Fatal(err)
	}
	policy := NewPolicy([]string{reserved}, "cliamp.sock", "cliamp.sock.pid", "cliamp.sock.lock")
	patterns := mustPatterns(t,
		`ipc:$TMPDIR/escape`,
		`ipc:$TMPDIR/cliamp.sock`,
		`ipc:$TMPDIR/nested/cliamp.sock`,
		`ipc:$TMPDIR/nested/cliamp.sock.pid`,
		`ipc:$TMPDIR/nested/cliamp.sock.lock`,
	)
	for _, raw := range []string{`$TMPDIR/escape`, `$TMPDIR/cliamp.sock`, `$TMPDIR/nested/cliamp.sock`, `$TMPDIR/nested/cliamp.sock.pid`, `$TMPDIR/nested/cliamp.sock.lock`, `$TMPDIR/cliamp.sock/child`, `$TMPDIR/nested/cliamp.sock.lock/child`} {
		if _, err := policy.Allow(patterns, raw); err == nil {
			t.Errorf("Allow(%q) allowed a forbidden endpoint", raw)
		}
	}
	if _, err := policy.Allow(patterns, `/etc/passwd`); err == nil {
		t.Fatal("outside-root absolute path allowed")
	}
	if _, err := policy.Allow(patterns, `$TMPDIR/../etc/passwd`); err == nil {
		t.Fatal("dot-dot endpoint allowed")
	}
	if _, err := policy.Allow(patterns, `$TMPDIR/*`); err == nil {
		t.Fatal("wildcard endpoint allowed")
	}
	if _, err := policy.Allow(patterns, `$TMPDIR/a\b`); err == nil {
		t.Fatal("backslash endpoint allowed")
	}
}

func TestPolicyPipeMatches(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("named pipes are only available on Windows")
	}
	p := NewPolicy([]string{`\\.\pipe\cliamp.sock`}, "cliamp.sock")
	patterns := mustPatterns(t, `ipc:\\.\pipe\discord-ipc-*`, `ipc:aurora-ipc-*`)
	endpoint, err := p.Allow(patterns, `\\.\pipe\discord-ipc-0`)
	if err != nil || !endpoint.IsPipe() || endpoint.Path != `\\.\pipe\discord-ipc-0` {
		t.Fatalf("pipe endpoint = %+v, %v", endpoint, err)
	}
	if _, err := p.Allow(patterns, `\\.\pipe\aurora-ipc-3`); err != nil {
		t.Fatalf("bare pipe pattern denied: %v", err)
	}
	if _, err := p.Allow(patterns, `\\.\pipe\other`); err == nil {
		t.Fatal("unmatched pipe allowed")
	}
	reserved := mustPatterns(t, `ipc:\\.\pipe\cliamp.sock`)
	if _, err := p.Allow(reserved, `\\.\pipe\cliamp.sock`); err == nil {
		t.Fatal("reserved pipe allowed")
	}
}

func TestPolicyUsesRootCaseSensitivity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix root matching test")
	}
	root, err := os.MkdirTemp("", "pluginipc-case-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	root, ok := canonicalExistingPath(root)
	if !ok {
		t.Fatal("could not canonicalize temp root")
	}
	p := &Policy{
		roots:    map[string]string{"$TMPDIR": root},
		rootFold: map[string]bool{"$TMPDIR": false},
	}
	// This fixture simulates both root kinds, so do not let a real Darwin
	// filesystem probe override the synthetic rule.
	p.foldPath = func(string) (bool, bool) { return false, true }
	patterns := mustPatterns(t, `ipc:$TMPDIR/discord-ipc-*`)
	if _, err := p.Allow(patterns, `$TMPDIR/Discord-IPC-0`); err == nil {
		t.Fatal("case-sensitive root matched a differently cased socket")
	}
	p.rootFold["$TMPDIR"] = true
	p.foldPath = func(string) (bool, bool) { return true, true }
	if _, err := p.Allow(patterns, `$TMPDIR/Discord-IPC-0`); err != nil {
		t.Fatalf("case-insensitive root denied equivalent spelling: %v", err)
	}
}

func TestPolicyUsesEndpointCaseRuleForNestedMount(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix root matching test")
	}
	root, err := os.MkdirTemp("", "pluginipc-nested-mount-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	root, ok := canonicalExistingPath(root)
	if !ok {
		t.Fatal("could not canonicalize temp root")
	}
	p := &Policy{
		roots:    map[string]string{"$TMPDIR": root},
		rootFold: map[string]bool{"$TMPDIR": true},
	}
	patterns := mustPatterns(t, `ipc:$TMPDIR/mounted/discord-ipc-*`)
	raw := `$TMPDIR/mounted/Discord-ipc-0`

	p.foldPath = func(string) (bool, bool) { return false, true }
	if _, err := p.Allow(patterns, raw); err == nil {
		t.Fatal("case-sensitive nested mount matched a differently cased socket")
	}
	p.foldPath = func(string) (bool, bool) { return true, true }
	if _, err := p.Allow(patterns, raw); err != nil {
		t.Fatalf("case-insensitive nested mount denied equivalent spelling: %v", err)
	}
}

func TestFilesystemCaseFoldPathMatchesActualLookup(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS pathconf test")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "MixedCase.sock")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	alt := filepath.Join(dir, swapASCIILetterCase("MixedCase.sock"))
	a, err := os.Lstat(file)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.Lstat(alt)
	want := err == nil && os.SameFile(a, b)
	got, ok := filesystemCaseFoldPath(file)
	if !ok || got != want {
		t.Fatalf("filesystemCaseFoldPath(%q) = %v, %v; want %v", file, got, ok, want)
	}
}

func TestPolicyUsesOutermostContainingRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix root matching test")
	}
	outer, err := os.MkdirTemp("", "pluginipc-outer-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(outer) })
	outer, ok := canonicalExistingPath(outer)
	if !ok {
		t.Fatal("could not canonicalize outer root")
	}
	inner := filepath.Join(outer, "shared", "private")
	if err := os.MkdirAll(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	p := &Policy{
		roots: map[string]string{
			"$TMPDIR": inner,
			"/tmp":    outer,
		},
		rootFold: map[string]bool{
			"$TMPDIR": true,
			"/tmp":    false,
		},
	}
	// Exercise the per-root fallback when no platform path rule is available.
	p.foldPath = func(string) (bool, bool) { return false, false }
	path := filepath.Join(inner, "discord-ipc-0")
	patterns := mustPatterns(t, `ipc:$TMPDIR/discord-ipc-0`)
	for range 100 {
		root, ok := p.allowedRoot(path)
		if !ok || root != outer {
			t.Fatalf("allowedRoot(%q) = %q, %v; want %q", path, root, ok, outer)
		}
		if p.pathCaseFold(path) {
			t.Fatalf("pathCaseFold(%q) = true, want outermost root rule false", path)
		}
		endpoint, err := p.Allow(patterns, path)
		if err != nil || endpoint.Root() != outer {
			t.Fatalf("Allow(%q) = %+v, %v; want root %q", path, endpoint, err, outer)
		}
	}
}

func TestCanonicalExistingPathLimitsTotalSymlinkExpansions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test uses Unix paths")
	}
	base := t.TempDir()
	base, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	for i := range maxSymlinkHops + 1 {
		if err := os.Symlink(".", filepath.Join(base, "s"+strconv.Itoa(i))); err != nil {
			t.Skipf("symlink: %v", err)
		}
	}
	within := base
	for i := range maxSymlinkHops {
		within = filepath.Join(within, "s"+strconv.Itoa(i))
	}
	if got, ok := canonicalExistingPath(within); !ok || got != base {
		t.Fatalf("canonicalExistingPath(within budget) = %q, %v; want %q", got, ok, base)
	}
	over := filepath.Join(within, "s"+strconv.Itoa(maxSymlinkHops))
	if got, ok := canonicalExistingPath(over); ok {
		t.Fatalf("canonicalExistingPath(over budget) = %q, %v; want rejection", got, ok)
	}
}

func TestMatchGlobHandlesWildcardBeforeLiteralStar(t *testing.T) {
	for _, tc := range []struct {
		pattern string
		name    string
		fold    bool
		want    bool
	}{
		{"a*b", "a*xb", false, true},
		{"a*b", "axb", false, true},
		{"a*b", "a*x*yb", false, true},
		{"a*b", "ac", false, false},
		{"DISCORD-*", "discord-ipc-0", true, true},
		{"DISCORD-*", "discord-ipc-0", false, false},
	} {
		if got := matchGlob(tc.pattern, tc.name, tc.fold); got != tc.want {
			t.Errorf("matchGlob(%q, %q, %v) = %v, want %v", tc.pattern, tc.name, tc.fold, got, tc.want)
		}
	}
}

func mustPatterns(t *testing.T, permissions ...string) []Pattern {
	t.Helper()
	patterns := make([]Pattern, 0, len(permissions))
	for _, permission := range permissions {
		pattern, err := ParsePermission(permission)
		if err != nil {
			t.Fatalf("ParsePermission(%q): %v", permission, err)
		}
		patterns = append(patterns, pattern)
	}
	return patterns
}
