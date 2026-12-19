package pluginipc

import (
	"errors"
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

// newRoot returns a canonical temp directory that every Unix root token uses.
func newRoot(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Unix root test")
	}
	root, err := os.MkdirTemp("", "pluginipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	canon, ok := canonicalExistingPath(root)
	if !ok {
		t.Fatal("could not canonicalize root")
	}
	t.Setenv("TMPDIR", canon)
	t.Setenv("XDG_RUNTIME_DIR", canon)
	return canon
}

func TestAuthorizeMatchesGrants(t *testing.T) {
	newRoot(t)
	p := NewPolicy(nil)
	cases := []struct {
		name     string
		grants   []string
		raw      string
		wantErr  string
		wantRoot bool
	}{
		{"tmpdir wildcard", []string{`ipc:$TMPDIR/discord-ipc-*`}, `$TMPDIR/discord-ipc-0`, "", true},
		{"xdg wildcard", []string{`ipc:$XDG_RUNTIME_DIR/discord-ipc-*`}, `$XDG_RUNTIME_DIR/discord-ipc-9`, "", true},
		{"slash tmp", []string{`ipc:/tmp/discord-ipc-*`}, `/tmp/discord-ipc-0`, "", true},
		{"bare pattern", []string{`ipc:aurora-ipc-*`}, `$TMPDIR/aurora-ipc-2`, "", true},
		{"nested pattern", []string{`ipc:$TMPDIR/inner/discord-ipc-*`}, `$TMPDIR/inner/discord-ipc-1`, "", true},
		{"nested pattern misses root child", []string{`ipc:$TMPDIR/inner/discord-ipc-*`}, `$TMPDIR/discord-ipc-1`, errIPCPermissionDenied.Error(), false},
		{"no match", []string{`ipc:$TMPDIR/discord-ipc-*`}, `$TMPDIR/other.sock`, errIPCPermissionDenied.Error(), false},
		{"bare pattern skips nested", []string{`ipc:discord-ipc-*`}, `$TMPDIR/sub/discord-ipc-0`, errIPCPermissionDenied.Error(), false},
		{"case differs", []string{`ipc:$TMPDIR/discord-ipc-*`}, `$TMPDIR/Discord-IPC-0`, errIPCPermissionDenied.Error(), false},
		{"non-ascii sibling", []string{`ipc:$TMPDIR/discord-ipc-*`}, "$TMPDIR/d\u0130scord-ipc-0", errIPCPermissionDenied.Error(), false},
		{"wildcard in endpoint", []string{`ipc:$TMPDIR/discord-ipc-*`}, `$TMPDIR/*`, "wildcards are not allowed in ipc endpoints", false},
		{"dot dot", []string{`ipc:$TMPDIR/discord-ipc-*`}, `$TMPDIR/../etc/passwd`, "invalid relative segment in ipc path", false},
		{"backslash", []string{`ipc:$TMPDIR/discord-ipc-*`}, `$TMPDIR/a\b`, "invalid character in ipc path", false},
		{"outside roots", []string{`ipc:$TMPDIR/discord-ipc-*`}, `/etc/passwd`, "ipc path is outside the allowed runtime and temp directories", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			grants := mustPatterns(t, tc.grants...)
			endpoint, err := p.Authorize(grants, grants, tc.raw)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Authorize(%q) = %v, want nil", tc.raw, err)
				}
				if endpoint.Root() == "" {
					t.Fatalf("Authorize(%q) endpoint has no root", tc.raw)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("Authorize(%q) error = %v, want %q", tc.raw, err, tc.wantErr)
			}
		})
	}
}

func TestAuthorizeRequiresManifestAndAllowlist(t *testing.T) {
	newRoot(t)
	p := NewPolicy(nil)
	wide := mustPatterns(t, `ipc:$TMPDIR/discord-ipc-*`)
	narrow := mustPatterns(t, `ipc:$TMPDIR/discord-ipc-0`)
	cases := []struct {
		name     string
		manifest []Pattern
		allowed  []Pattern
		raw      string
		want     error
	}{
		{"both match", wide, narrow, `$TMPDIR/discord-ipc-0`, nil},
		{"missing manifest", nil, narrow, `$TMPDIR/discord-ipc-0`, errIPCPermissionRequired},
		{"missing allowlist", wide, nil, `$TMPDIR/discord-ipc-0`, errIPCAllowlistRequired},
		{"allowlist mismatch", wide, narrow, `$TMPDIR/discord-ipc-1`, errIPCAllowlistDenied},
		{"manifest mismatch", narrow, wide, `$TMPDIR/discord-ipc-1`, errIPCPermissionDenied},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := p.Authorize(tc.manifest, tc.allowed, tc.raw)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Authorize error = %v, want %v", err, tc.want)
			}
		})
	}
	if _, err := p.Authorize(wide, nil, `$TMPDIR/discord-ipc-0`); err == nil || err.Error() != "ipc allowlist required" {
		t.Fatalf("missing allowlist error = %v, want ipc allowlist required", err)
	}
}

func TestAuthorizeDeniesReservedAndEscapes(t *testing.T) {
	root := newRoot(t)
	if err := os.Symlink("/etc/passwd", filepath.Join(root, "escape")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := NewPolicy([]string{filepath.Join(root, "cliamp.sock")}, "cliamp.sock", "cliamp.sock.pid", "cliamp.sock.lock")
	grants := mustPatterns(t,
		`ipc:$TMPDIR/escape`,
		`ipc:$TMPDIR/cliamp.sock`,
		`ipc:$TMPDIR/CLIAMP.SOCK`,
		`ipc:$TMPDIR/nested/cliamp.sock`,
		`ipc:$TMPDIR/nested/cliamp.sock.pid`,
		`ipc:$TMPDIR/nested/cliamp.sock.lock`,
		`ipc:$TMPDIR/nested/CLIAMP.sock.Lock`,
	)
	const reserved = "ipc path is reserved by cliamp or not allowed"
	for _, raw := range []string{
		`$TMPDIR/cliamp.sock`,
		`$TMPDIR/CLIAMP.SOCK`,
		`$TMPDIR/Cliamp.Sock/child`,
		`$TMPDIR/nested/cliamp.sock`,
		`$TMPDIR/nested/cliamp.sock.pid`,
		`$TMPDIR/nested/cliamp.sock.lock`,
		`$TMPDIR/nested/CLIAMP.sock.Lock`,
		`$TMPDIR/nested/cliamp.sock.lock/child`,
		"$TMPDIR/nested/cliamp.soc\u212a", // Kelvin sign folds to k
	} {
		if _, err := p.Authorize(grants, grants, raw); err == nil || err.Error() != reserved {
			t.Errorf("Authorize(%q) error = %v, want %q", raw, err, reserved)
		}
	}
	// A symlink out of the roots resolves before matching and is refused.
	if _, err := p.Authorize(grants, grants, `$TMPDIR/escape`); err == nil || !strings.Contains(err.Error(), "outside the allowed") {
		t.Errorf("symlink escape error = %v, want outside the allowed directories", err)
	}
}

func TestResolveDeniesReservedBetweenOverlappingRoots(t *testing.T) {
	base := newRoot(t)
	innerRoot := filepath.Join(base, "outer", "cliamp.sock", "private")
	if err := os.MkdirAll(innerRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(innerRoot, "discord-ipc-0")
	if err := os.WriteFile(endpoint, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &Policy{
		roots:     map[string]string{"$TMPDIR": innerRoot, "/tmp": base},
		denyBases: []string{"cliamp.sock"},
	}
	if _, err := p.Resolve(endpoint); err == nil {
		t.Fatal("reserved name between overlapping roots allowed")
	}
	p.denyBases = nil
	got, err := p.Resolve(endpoint)
	if err != nil || got.Root() != base {
		t.Fatalf("Resolve = %+v, %v; want outermost root %q", got, err, base)
	}
}

func TestResolveDeniesReservedBetweenCaseOverlappingRoots(t *testing.T) {
	base := newRoot(t)
	innerRoot := filepath.Join(base, "outer", "cliamp.sock", "private")
	if err := os.MkdirAll(innerRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(innerRoot, "discord-ipc-0")
	if err := os.WriteFile(endpoint, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The outer root is spelled in another case, as on a case-insensitive
	// filesystem. Exact containment ignores it, so only the deny scan sees it.
	p := &Policy{
		roots:     map[string]string{"$TMPDIR": innerRoot, "/tmp": filepath.Join(base, "OUTER")},
		denyBases: []string{"cliamp.sock"},
	}
	if _, err := p.Resolve(endpoint); err == nil {
		t.Fatal("reserved name between case-overlapping roots allowed")
	}
	p.denyBases = nil
	got, err := p.Resolve(endpoint)
	if err != nil || got.Root() != innerRoot {
		t.Fatalf("Resolve = %+v, %v; want exact root %q", got, err, innerRoot)
	}
}

func TestMatchPipe(t *testing.T) {
	p := &Policy{}
	pipe := func(name string) Endpoint {
		segs := strings.Split(name, `\`)
		return Endpoint{Path: pipePrefix + name, pipe: true, segs: segs}
	}
	cases := []struct {
		name     string
		grant    string
		endpoint Endpoint
		want     bool
	}{
		{"wildcard", `ipc:\\.\pipe\discord-ipc-*`, pipe("discord-ipc-0"), true},
		{"ascii case fold", `ipc:\\.\pipe\discord-ipc-*`, pipe("DISCORD-IPC-0"), true},
		{"literal", `ipc:\\.\pipe\discord-ipc-0`, pipe("Discord-IPC-0"), true},
		{"other name", `ipc:\\.\pipe\discord-ipc-*`, pipe("other"), false},
		{"non-ascii no fold", `ipc:\\.\pipe\discord-ipc-*`, pipe("d\u0130scord-ipc-0"), false},
		{"nested pattern", `ipc:\\.\pipe\app\ipc-*`, pipe(`app\ipc-1`), true},
		{"depth mismatch", `ipc:\\.\pipe\app\ipc-*`, pipe("ipc-1"), false},
		{"bare pattern", `ipc:aurora-ipc-*`, pipe("aurora-ipc-3"), true},
		{"bare pattern nested pipe", `ipc:aurora-ipc-*`, pipe(`a\aurora-ipc-3`), false},
		{"unix root grant", `ipc:$TMPDIR/discord-ipc-*`, pipe("discord-ipc-0"), false},
		{"pipe grant on unix path", `ipc:\\.\pipe\discord-ipc-*`, Endpoint{Path: "/tmp/discord-ipc-0"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			grant := mustPatterns(t, tc.grant)[0]
			if got := p.match(grant, tc.endpoint); got != tc.want {
				t.Errorf("match(%q, %q) = %v, want %v", tc.grant, tc.endpoint.Path, got, tc.want)
			}
		})
	}
}

func TestAuthorizeResolvedPipe(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("named pipes resolve only on Windows")
	}
	p := &Policy{denyBases: []string{"cliamp.sock"}}
	cases := []struct {
		name     string
		manifest string
		allowed  string
		raw      string
		wantErr  bool
	}{
		{"match", `ipc:\\.\pipe\discord-ipc-*`, `ipc:\\.\pipe\discord-ipc-*`, `\\.\pipe\discord-ipc-0`, false},
		{"ascii case fold", `ipc:\\.\pipe\discord-ipc-*`, `ipc:\\.\pipe\discord-ipc-0`, `\\.\pipe\DISCORD-IPC-0`, false},
		{"nested", `ipc:\\.\pipe\app\ipc-*`, `ipc:\\.\pipe\app\ipc-*`, `\\.\pipe\app\ipc-1`, false},
		{"allowlist misses", `ipc:\\.\pipe\discord-ipc-*`, `ipc:\\.\pipe\other-*`, `\\.\pipe\discord-ipc-0`, true},
		{"manifest misses", `ipc:\\.\pipe\other-*`, `ipc:\\.\pipe\discord-ipc-*`, `\\.\pipe\discord-ipc-0`, true},
		{"reserved name", `ipc:\\.\pipe\cliamp*`, `ipc:\\.\pipe\cliamp*`, `\\.\pipe\cliamp.sock`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := p.Authorize(mustPatterns(t, tc.manifest), mustPatterns(t, tc.allowed), tc.raw)
			if (err != nil) != tc.wantErr {
				t.Errorf("Authorize(%q) error = %v, wantErr %v", tc.raw, err, tc.wantErr)
			}
		})
	}
}

func TestMatchUnixIsCaseExact(t *testing.T) {
	p := &Policy{roots: map[string]string{"$TMPDIR": "/run/user/1", "/tmp": "/tmp"}}
	cases := []struct {
		name  string
		grant string
		path  string
		want  bool
	}{
		{"exact", `ipc:$TMPDIR/discord-ipc-*`, "/run/user/1/discord-ipc-0", true},
		{"name case", `ipc:$TMPDIR/discord-ipc-*`, "/run/user/1/Discord-IPC-0", false},
		{"root case", `ipc:$TMPDIR/discord-ipc-*`, "/run/User/1/discord-ipc-0", false},
		{"nested literal case", `ipc:$TMPDIR/App/ipc-*`, "/run/user/1/app/ipc-0", false},
		{"nested literal exact", `ipc:$TMPDIR/App/ipc-*`, "/run/user/1/App/ipc-0", true},
		{"bare pattern case", `ipc:discord-ipc-*`, "/tmp/DISCORD-ipc-0", false},
		{"bare pattern exact", `ipc:discord-ipc-*`, "/tmp/discord-ipc-0", true},
		{"missing root token", `ipc:$TEMP/discord-ipc-*`, "/tmp/discord-ipc-0", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			grant := mustPatterns(t, tc.grant)[0]
			if got := p.match(grant, Endpoint{Path: tc.path}); got != tc.want {
				t.Errorf("match(%q, %q) = %v, want %v", tc.grant, tc.path, got, tc.want)
			}
		})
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
		t.Skip("Resolve accepts named pipes only on Windows")
	}
	p := NewPolicy([]string{`\\.\pipe\cliamp.sock`, `\\.\pipe\sql`}, "cliamp.sock")
	endpoint, err := p.Resolve(`\\.\pipe\discord-ipc-0`)
	if err != nil || !endpoint.IsPipe() || endpoint.Path != `\\.\pipe\discord-ipc-0` {
		t.Fatalf("pipe endpoint = %+v, %v", endpoint, err)
	}
	for _, raw := range []string{`\\.\pipe\cliamp.sock`, `\\.\pipe\CLIAMP.SOCK`, `\\.\pipe\sql\query`, `\\.\pipe\SQL\Query`} {
		if _, err := p.Resolve(raw); err == nil {
			t.Errorf("Resolve(%q) allowed a reserved pipe", raw)
		}
	}
	if _, err := p.Resolve(`\\.\pipe\sql-other`); err != nil {
		t.Fatalf("sibling pipe rejected: %v", err)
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
		{"discord-ipc-*", "dİscord-ipc-0", true, false},
		{"discord-ipc-*", "dſscord-ipc-0", true, false},
	} {
		if got := matchGlob(tc.pattern, tc.name, tc.fold); got != tc.want {
			t.Errorf("matchGlob(%q, %q, %v) = %v, want %v", tc.pattern, tc.name, tc.fold, got, tc.want)
		}
	}
}

func TestEqualUsesASCIIOnlyCaseFolding(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		fold bool
		want bool
	}{
		{"discord-ipc-0", "DISCORD-IPC-0", true, true},
		{"discord-ipc-0", "DISCORD-IPC-0", false, false},
		{"discord-ipc-0", "dİscord-ipc-0", true, false},
		{"discord-ipc-0", "dſscord-ipc-0", true, false},
	} {
		if got := equal(tc.a, tc.b, tc.fold); got != tc.want {
			t.Errorf("equal(%q, %q, %v) = %v, want %v", tc.a, tc.b, tc.fold, got, tc.want)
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
