package pluginipc

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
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
		`ipc:$TMPDIR` + "/" + `aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa`,
	}
	for _, permission := range invalid {
		if err := ValidatePermission(permission); err == nil {
			t.Errorf("ValidatePermission(%q) = nil, want error", permission)
		}
	}
}

func TestResolveRejectsEscapesAndReservedPaths(t *testing.T) {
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
	for _, raw := range []string{`$TMPDIR/escape`, `$TMPDIR/cliamp.sock`, `$TMPDIR/nested/cliamp.sock`, `$TMPDIR/nested/cliamp.sock.pid`, `$TMPDIR/nested/cliamp.sock.lock`, `$TMPDIR/cliamp.sock/child`, `$TMPDIR/nested/cliamp.sock.lock/child`} {
		if _, err := policy.Resolve(raw); err == nil {
			t.Errorf("Resolve(%q) allowed a forbidden endpoint", raw)
		}
	}
	for _, raw := range []string{`/etc/passwd`, `$TMPDIR/../etc/passwd`, `$TMPDIR/*`, `$TMPDIR/a\b`} {
		if _, err := policy.Resolve(raw); err == nil {
			t.Errorf("Resolve(%q) = nil error, want rejection", raw)
		}
	}
}

func TestPipePathWithin(t *testing.T) {
	cases := []struct {
		path string
		dir  string
		want bool
	}{
		{`\\.\pipe\sql`, `\\.\pipe\sql`, true},
		{`\\.\pipe\sql\query`, `\\.\pipe\sql`, true},
		{`\\.\pipe\SQL\Query`, `\\.\pipe\sql`, true},
		{`\\.\pipe\sql-other`, `\\.\pipe\sql`, false},
		{`\\.\pipe\other\sql`, `\\.\pipe\sql`, false},
	}
	for _, tc := range cases {
		if got := pipePathWithin(tc.path, tc.dir); got != tc.want {
			t.Errorf("pipePathWithin(%q, %q) = %v, want %v", tc.path, tc.dir, got, tc.want)
		}
	}
}

func TestPolicyPipeResolve(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("named pipes are only available on Windows")
	}
	p := NewPolicy([]string{`\\.\pipe\cliamp.sock`, `\\.\pipe\sql`}, "cliamp.sock")
	endpoint, err := p.Resolve(`\\.\pipe\discord-ipc-0`)
	if err != nil || !endpoint.IsPipe() || endpoint.Path != `\\.\pipe\discord-ipc-0` {
		t.Fatalf("pipe endpoint = %+v, %v", endpoint, err)
	}
	if _, err := p.Resolve(`\\.\pipe\cliamp.sock`); err == nil {
		t.Fatal("reserved pipe allowed")
	}
	for _, raw := range []string{`\\.\pipe\sql\query`, `\\.\pipe\SQL\Query`} {
		if _, err := p.Resolve(raw); err == nil {
			t.Errorf("Resolve(%q) allowed a reserved pipe subtree", raw)
		}
	}
	if _, err := p.Resolve(`\\.\pipe\sql-other`); err != nil {
		t.Fatalf("sibling pipe rejected: %v", err)
	}
}

func TestFilesystemCaseFoldPathMatchesActualLookup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix case probe test")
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
	missing := filepath.Join(dir, "Missing.sock")
	got, ok = filesystemCaseFoldPath(missing)
	if runtime.GOOS == "darwin" {
		// pathconf reports the directory rule even when the entry is missing.
		if !ok || got != want {
			t.Fatalf("filesystemCaseFoldPath(%q) = %v, %v; want %v", missing, got, ok, want)
		}
	} else if ok {
		t.Fatalf("filesystemCaseFoldPath(%q) = %v, true; want unknown", missing, got)
	}
	if fold := filesystemCaseFold(dir); fold != want {
		t.Fatalf("filesystemCaseFold(%q) = %v, want %v", dir, fold, want)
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
	for range 100 {
		root, ok := p.allowedRoot(path)
		if !ok || root != outer {
			t.Fatalf("allowedRoot(%q) = %q, %v; want %q", path, root, ok, outer)
		}
		if p.pathCaseFold(path) {
			t.Fatalf("pathCaseFold(%q) = true, want outermost root rule false", path)
		}
	}
}

func TestPolicyIsWithinUsesContainingDirectoryCaseRule(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix root matching test")
	}
	foldPath := func(path string) (bool, bool) {
		switch path {
		case "/parent", "/parent/Allowed":
			return false, true
		case "/parent/allowed":
			return false, true
		case "/users", "/users/me", "/users/me/Allowed":
			return true, true
		default:
			return false, true
		}
	}
	caseSensitiveParent := &Policy{
		roots:    map[string]string{"$TMPDIR": "/parent/Allowed"},
		rootFold: map[string]bool{"$TMPDIR": true},
		foldPath: foldPath,
	}
	if _, ok := caseSensitiveParent.allowedRoot("/parent/Allowed/sock"); !ok {
		t.Fatal("descendant of real root rejected")
	}
	if _, ok := caseSensitiveParent.allowedRoot("/parent/allowed/sock"); ok {
		t.Fatal("sibling under case-sensitive parent accepted")
	}
	caseInsensitiveParent := &Policy{
		roots:    map[string]string{"$TMPDIR": "/Users/me/Allowed"},
		rootFold: map[string]bool{"$TMPDIR": false},
		foldPath: foldPath,
	}
	if _, ok := caseInsensitiveParent.allowedRoot("/users/me/Allowed/sock"); !ok {
		t.Fatal("case-folded ancestor of real root rejected")
	}
}

func TestPolicyDeniedUsesAncestorCaseRule(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix root matching test")
	}
	root, ok := canonicalExistingPath(t.TempDir())
	if !ok {
		t.Fatal("could not canonicalize root")
	}
	p := &Policy{
		roots:     map[string]string{"/tmp": root},
		rootFold:  map[string]bool{"/tmp": true},
		denyBases: []string{"cliamp.sock"},
		foldPath: func(path string) (bool, bool) {
			switch path {
			case root, filepath.Join(root, "CLIAMP.SOCK"), filepath.Join(root, "data"):
				return true, true
			default:
				return false, true
			}
		},
	}
	if _, err := p.Resolve(filepath.Join(root, "CLIAMP.SOCK", "child")); err == nil {
		t.Fatal("reserved basename under case-insensitive ancestor allowed")
	}
	if _, err := p.Resolve(filepath.Join(root, "data", "child")); err != nil {
		t.Fatalf("unrelated endpoint on case-sensitive volume rejected: %v", err)
	}
	reservedRoot := filepath.Join(root, "Volumes", "cliamp.sock", "run")
	ancestorPolicy := &Policy{
		roots:     map[string]string{"$TMPDIR": reservedRoot},
		rootFold:  map[string]bool{"$TMPDIR": true},
		denyBases: []string{"cliamp.sock"},
		foldPath:  func(string) (bool, bool) { return true, true },
	}
	if _, err := ancestorPolicy.Resolve(filepath.Join(reservedRoot, "service.sock")); err != nil {
		t.Fatalf("reserved-name ancestor of allowed root rejected: %v", err)
	}
}

func TestPolicyDeniedFailsClosedOnUnknownCaseRule(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix root matching test")
	}
	root, ok := canonicalExistingPath(t.TempDir())
	if !ok {
		t.Fatal("could not canonicalize root")
	}
	p := &Policy{
		roots:     map[string]string{"/tmp": root},
		rootFold:  map[string]bool{"/tmp": true},
		denyBases: []string{"cliamp.sock"},
		foldPath:  func(string) (bool, bool) { return false, false },
	}
	if _, err := p.Resolve(filepath.Join(root, "CLIAMP.SOCK")); err == nil {
		t.Fatal("reserved basename with unknown case rule allowed")
	}
	if _, err := p.Resolve(filepath.Join(root, "service.sock")); err != nil {
		t.Fatalf("unrelated endpoint with unknown case rule rejected: %v", err)
	}
}

func TestPolicyDenyPathFailsClosedOnUnknownCaseRule(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix root matching test")
	}
	root, ok := canonicalExistingPath(t.TempDir())
	if !ok {
		t.Fatal("could not canonicalize root")
	}
	deniedPath := filepath.Join(root, "cliamp.sock")
	p := &Policy{
		roots:    map[string]string{"/tmp": root},
		rootFold: map[string]bool{"/tmp": true},
		deny:     []denyRule{{path: deniedPath, fold: false}},
		foldPath: func(path string) (bool, bool) {
			if path == filepath.Join(root, "CLIAMP.SOCK") {
				return false, false
			}
			return false, true
		},
	}
	if _, err := p.Resolve(filepath.Join(root, "CLIAMP.SOCK")); err == nil {
		t.Fatal("deny path with unknown case rule allowed reserved case variant")
	}
	if _, err := p.Resolve(filepath.Join(root, "service.sock")); err != nil {
		t.Fatalf("unrelated endpoint with unknown case rule rejected: %v", err)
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
