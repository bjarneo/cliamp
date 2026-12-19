package pluginipc

import (
	"errors"
	"net"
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

func TestPolicyAuthorizeRequiresManifestAndAllowlist(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix root matching test")
	}
	root, err := os.MkdirTemp("", "pluginipc-authorize-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	t.Setenv("TMPDIR", root)
	p := NewPolicy(nil)
	manifest := mustPatterns(t, `ipc:$TMPDIR/discord-ipc-*`)
	allowed := mustPatterns(t, `ipc:$TMPDIR/discord-ipc-0`)
	if _, err := p.Authorize(manifest, allowed, `$TMPDIR/discord-ipc-0`); err != nil {
		t.Fatalf("matching manifest and allowlist denied: %v", err)
	}
	if _, err := p.Authorize(nil, allowed, `$TMPDIR/discord-ipc-0`); !errors.Is(err, errIPCPermissionRequired) {
		t.Fatalf("missing manifest error = %v, want ipc permission required", err)
	}
	if _, err := p.Authorize(manifest, nil, `$TMPDIR/discord-ipc-0`); err == nil || err.Error() != "ipc allowlist required" {
		t.Fatalf("missing allowlist error = %v, want ipc allowlist required", err)
	}
	if _, err := p.Authorize(manifest, allowed, `$TMPDIR/discord-ipc-1`); !errors.Is(err, errIPCAllowlistDenied) {
		t.Fatalf("allowlist mismatch error = %v", err)
	}
	if _, err := p.Authorize(allowed, manifest, `$TMPDIR/discord-ipc-1`); !errors.Is(err, errIPCPermissionDenied) {
		t.Fatalf("manifest mismatch error = %v", err)
	}
}

func TestPolicyMatchUsesAncestorCaseRule(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix root matching test")
	}
	root, ok := canonicalExistingPath(t.TempDir())
	if !ok {
		t.Fatal("could not canonicalize root")
	}
	p := &Policy{
		roots:    map[string]string{"$TMPDIR": root},
		rootFold: map[string]bool{"$TMPDIR": false},
		foldPath: func(string) (bool, bool) { return true, true },
	}
	patterns := mustPatterns(t, `ipc:$TMPDIR/discord-ipc-*`)
	raw := filepath.Join(swapASCIILetterCase(root), "discord-ipc-0")
	if raw == filepath.Join(root, "discord-ipc-0") {
		t.Fatal("case-folded fixture did not change the root")
	}
	if _, err := p.Allow(patterns, raw); err != nil {
		t.Fatalf("case-folded ancestor of allowed root rejected: %v", err)
	}
}

func TestPolicyMatchUsesEachDirectoryCaseRule(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix root matching test")
	}
	root, ok := canonicalExistingPath(t.TempDir())
	if !ok {
		t.Fatal("could not canonicalize root")
	}
	allowedDir := filepath.Join(root, "allowed")
	if err := os.Mkdir(allowedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := &Policy{
		roots:    map[string]string{"$TMPDIR": root},
		rootFold: map[string]bool{"$TMPDIR": false},
	}
	p.foldPath = func(path string) (bool, bool) {
		if filepath.Dir(path) == allowedDir {
			return true, true
		}
		return false, true
	}
	wrongDir := mustPatterns(t, `ipc:$TMPDIR/Allowed/discord-ipc-*`)
	if _, err := p.Allow(wrongDir, `$TMPDIR/allowed/discord-ipc-0`); err == nil {
		t.Fatal("literal component matched with a different directory's case rule")
	}
	rightDir := mustPatterns(t, `ipc:$TMPDIR/allowed/discord-ipc-*`)
	if _, err := p.Allow(rightDir, `$TMPDIR/allowed/discord-ipc-0`); err != nil {
		t.Fatalf("matching directory rejected: %v", err)
	}
	if _, err := p.Allow(rightDir, `$TMPDIR/allowed/Discord-IPC-0`); err != nil {
		t.Fatalf("final glob did not use endpoint directory case rule: %v", err)
	}
}

func TestPolicyMatchFailsClosedOnUnknownNestedCaseRule(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix root matching test")
	}
	root, ok := canonicalExistingPath(t.TempDir())
	if !ok {
		t.Fatal("could not canonicalize root")
	}
	allowedDir := filepath.Join(root, "Allowed")
	endpoint := filepath.Join(allowedDir, "discord-ipc-0")
	variant := filepath.Join(allowedDir, "Discord-ipc-0")
	p := &Policy{
		roots:    map[string]string{"$TMPDIR": root},
		rootFold: map[string]bool{"$TMPDIR": true},
		foldPath: func(path string) (bool, bool) {
			switch path {
			case allowedDir, endpoint, variant:
				return false, false
			default:
				return true, true
			}
		},
	}
	wrongDir := mustPatterns(t, `ipc:$TMPDIR/allowed/discord-ipc-*`)
	if _, err := p.Allow(wrongDir, `$TMPDIR/Allowed/discord-ipc-0`); err == nil {
		t.Fatal("unknown nested rule inherited the case-insensitive root rule")
	}
	rightDir := mustPatterns(t, `ipc:$TMPDIR/Allowed/discord-ipc-*`)
	if _, err := p.Allow(rightDir, `$TMPDIR/Allowed/Discord-ipc-0`); err == nil {
		t.Fatal("unknown endpoint rule granted case-insensitive equivalence")
	}
	if _, err := p.Allow(rightDir, `$TMPDIR/Allowed/discord-ipc-0`); err != nil {
		t.Fatalf("exact match rejected: %v", err)
	}
}

func TestPolicyMatchRejectsHardlinkCaseAlias(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("hardlink socket alias regression test uses Linux")
	}
	root, ok := canonicalExistingPath(t.TempDir())
	if !ok {
		t.Fatal("could not canonicalize root")
	}
	socketPath := filepath.Join(root, "Discord-IPC-0")
	aliasPath := filepath.Join(root, "discord-IPC-0")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	if aliasInfo, err := os.Lstat(aliasPath); err == nil {
		socketInfo, statErr := os.Lstat(socketPath)
		if statErr != nil {
			t.Fatal(statErr)
		}
		if os.SameFile(aliasInfo, socketInfo) {
			t.Skip("temporary directory folds case; cannot create a distinct hardlink alias")
		}
		t.Fatalf("case-variant alias already exists at %s", aliasPath)
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Link(socketPath, aliasPath); err != nil {
		t.Fatalf("hardlink socket alias: %v", err)
	}
	if fold, ok := filesystemCaseFoldPath(socketPath); ok && fold {
		t.Fatal("hardlink case alias mistaken for case-insensitive directory")
	}
	p := &Policy{
		roots:    map[string]string{"$TMPDIR": root},
		rootFold: map[string]bool{"$TMPDIR": false},
	}
	exact := mustPatterns(t, `ipc:$TMPDIR/discord-ipc-0`)
	if _, err := p.Allow(exact, `$TMPDIR/Discord-IPC-0`); err == nil {
		t.Fatal("hardlink case alias allowed by exact grant")
	}
}

func TestPolicyOverlappingRootsDenyReservedBetweenRoots(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix overlapping-root test")
	}
	base, ok := canonicalExistingPath(t.TempDir())
	if !ok {
		t.Fatal("could not canonicalize root")
	}
	innerRoot := filepath.Join(base, "outer", "cliamp.sock", "private")
	if err := os.MkdirAll(innerRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(innerRoot, "discord-ipc-0")
	if err := os.WriteFile(endpoint, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	aliasComponent := filepath.Join(base, "outer")
	p := &Policy{
		roots: map[string]string{
			"$TMPDIR": innerRoot,
			"/tmp":    filepath.Join(base, "Outer"),
		},
		rootFold:  map[string]bool{"$TMPDIR": false, "/tmp": false},
		denyBases: []string{"cliamp.sock"},
		foldPath: func(path string) (bool, bool) {
			if path == aliasComponent {
				return false, false
			}
			return false, true
		},
	}
	if _, err := p.Resolve(endpoint); err == nil {
		t.Fatal("reserved basename between overlapping roots allowed")
	}
}

func TestPolicyOverlappingRootsKnownCaseDoesNotOverDeny(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix overlapping-root test")
	}
	base, ok := canonicalExistingPath(t.TempDir())
	if !ok {
		t.Fatal("could not canonicalize root")
	}
	upper := filepath.Join(base, "Outer")
	lower := filepath.Join(base, "outer")
	actualRoot := filepath.Join(upper, "cliamp.sock", "private")
	if err := os.MkdirAll(actualRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if upperInfo, err := os.Lstat(upper); err == nil {
		if lowerInfo, lerr := os.Lstat(lower); lerr == nil && os.SameFile(upperInfo, lowerInfo) {
			t.Skip("temporary directory folds case")
		}
	}
	endpoint := filepath.Join(actualRoot, "discord-ipc-0")
	if err := os.WriteFile(endpoint, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &Policy{
		roots: map[string]string{
			"$TMPDIR": actualRoot,
			"/tmp":    lower,
		},
		rootFold:  map[string]bool{"$TMPDIR": false, "/tmp": false},
		denyBases: []string{"cliamp.sock"},
		foldPath:  func(string) (bool, bool) { return false, true },
	}
	if _, err := p.Resolve(endpoint); err != nil {
		t.Fatalf("distinct case-sensitive root over-denied endpoint: %v", err)
	}
}

// probePathCaseFolded has no native metadata on Unix hosts other than Darwin,
// so it must return unknown instead of comparing separate lookups.
func TestProbePathCaseFoldedDoesNotInferFromLookupRace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix case probe test")
	}
	if runtime.GOOS != "darwin" {
		if fold, ok := probePathCaseFolded(t.TempDir()); ok || fold {
			t.Fatalf("probePathCaseFolded without native metadata = %v, %v; want unknown", fold, ok)
		}
		return
	}
	dir := filepath.Join(t.TempDir(), "CaseDir")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	alt := filepath.Join(filepath.Dir(dir), swapASCIILetterCase(filepath.Base(dir)))
	if alt == dir {
		t.Skip("temporary directory has no ASCII letters to case-swap")
	}
	dirInfo, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	altInfo, err := os.Lstat(alt)
	if err != nil || !os.SameFile(dirInfo, altInfo) || !dirInfo.IsDir() {
		t.Skip("host temporary filesystem is case-sensitive")
	}
	fold, ok := probePathCaseFolded(dir)
	// pathconf reports the volume's lookup rule without comparing entries.
	if !ok || !fold {
		t.Fatalf("probePathCaseFolded(%q) = %v, %v; want case-folding", dir, fold, ok)
	}
}

func TestPolicyMatchDoesNotFoldNonASCIIEndpoint(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix root matching test")
	}
	root, ok := canonicalExistingPath(t.TempDir())
	if !ok {
		t.Fatal("could not canonicalize root")
	}
	p := &Policy{
		roots:    map[string]string{"$TMPDIR": root},
		rootFold: map[string]bool{"$TMPDIR": false},
		foldPath: func(string) (bool, bool) { return true, true },
	}
	exact := mustPatterns(t, `ipc:$TMPDIR/discord-ipc-0`)
	for _, raw := range []string{`$TMPDIR/dİscord-ipc-0`, `$TMPDIR/dſscord-ipc-0`} {
		if _, err := p.Allow(exact, raw); err == nil {
			t.Errorf("non-ASCII endpoint %q matched ASCII grant through case folding", raw)
		}
	}
	if _, err := p.Allow(exact, `$TMPDIR/Discord-IPC-0`); err != nil {
		t.Fatalf("ASCII case alias rejected on case-folding path: %v", err)
	}
	wildcard := mustPatterns(t, `ipc:$TMPDIR/discord-ipc-*`)
	if _, err := p.Allow(wildcard, `$TMPDIR/dİscord-ipc-0`); err == nil {
		t.Fatal("non-ASCII endpoint matched ASCII wildcard grant through case folding")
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
	if runtime.GOOS == "darwin" {
		if !ok || got != want {
			t.Fatalf("filesystemCaseFoldPath(%q) = %v, %v; want %v", file, got, ok, want)
		}
	} else if ok {
		t.Fatalf("filesystemCaseFoldPath(%q) = %v, true; want unknown without native metadata", file, got)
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
	if runtime.GOOS == "darwin" {
		if fold := filesystemCaseFold(dir); fold != want {
			t.Fatalf("filesystemCaseFold(%q) = %v, want %v", dir, fold, want)
		}
	} else if filesystemCaseFold(dir) {
		t.Fatalf("filesystemCaseFold(%q) = true without native metadata; want fail-closed false", dir)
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

func TestAllowedRootRequiresConfiguredSpellingWhenCaseRuleUnknown(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix root matching test")
	}
	root, ok := canonicalExistingPath(t.TempDir())
	if !ok {
		t.Fatal("could not canonicalize root")
	}
	alias := swapASCIILetterCase(root)
	if alias == root {
		t.Fatal("temporary root has no ASCII letter to swap")
	}
	path := filepath.Join(alias, "discord-ipc-0")
	unknown := &Policy{
		roots:    map[string]string{"/tmp": root},
		rootFold: map[string]bool{"/tmp": true},
		foldPath: func(string) (bool, bool) { return false, false },
	}
	if got, ok := unknown.allowedRoot(path); ok {
		t.Fatalf("allowedRoot(%q) = %q, true; want rejection when case rule is unknown", path, got)
	}
	known := &Policy{
		roots:    map[string]string{"/tmp": root},
		rootFold: map[string]bool{"/tmp": true},
		foldPath: func(string) (bool, bool) { return true, true },
	}
	if got, ok := known.allowedRoot(path); !ok || got != root {
		t.Fatalf("allowedRoot(%q) = %q, %v; want %q with known case folding", path, got, ok, root)
	}
	p := &Policy{
		roots:    map[string]string{"/tmp": "/tmp/Service"},
		rootFold: map[string]bool{"/tmp": true},
		foldPath: func(string) (bool, bool) { return true, true },
	}
	if root, ok := p.allowedRoot("/tmp/ſervice/sock"); !ok || root != "/tmp/Service" {
		t.Fatalf("allowedRoot with known folding = %q, %v; want Unicode containment", root, ok)
	}
	unknown.foldPath = func(string) (bool, bool) { return false, false }
	unknown.roots["/tmp"] = "/tmp/Service"
	if root, ok := unknown.allowedRoot("/tmp/ſervice/sock"); ok {
		t.Fatalf("allowedRoot with unknown rule = %q, true; want exact spelling", root)
	}
	grants := &Policy{
		roots:    map[string]string{"$TMPDIR": "/tmp/ipc"},
		rootFold: map[string]bool{"$TMPDIR": true},
		foldPath: func(string) (bool, bool) { return true, true },
	}
	patterns := mustPatterns(t, `ipc:$TMPDIR/discord-ipc-0`)
	if !grants.Match(patterns[0], Endpoint{Path: "/tmp/ipc/discord-ipc-0", root: "/tmp/ipc"}) {
		t.Fatal("exact root endpoint rejected")
	}
	if grants.Match(patterns[0], Endpoint{Path: "/tmp/İpc/discord-ipc-0", root: "/tmp/ipc"}) {
		t.Fatal("distinct Unicode sibling accepted by root-based grant")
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
	if _, err := p.Resolve(filepath.Join(root, "clİamp.sock")); err == nil {
		t.Fatal("Unicode-folded reserved basename with unknown case rule allowed")
	}
	if _, err := p.Resolve(filepath.Join(root, "service.sock")); err != nil {
		t.Fatalf("unrelated endpoint with unknown case rule rejected: %v", err)
	}
}

func TestPolicyDenyPathMatchesUnicodeCaseFold(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix root matching test")
	}
	root, ok := canonicalExistingPath(t.TempDir())
	if !ok {
		t.Fatal("could not canonicalize root")
	}
	for _, tc := range []struct {
		name     string
		foldPath func(string) (bool, bool)
	}{
		{"case-insensitive", func(string) (bool, bool) { return true, true }},
		{"unknown", func(string) (bool, bool) { return false, false }},
	} {
		p := &Policy{
			roots:    map[string]string{"/tmp": root},
			rootFold: map[string]bool{"/tmp": true},
			deny:     []denyRule{{path: filepath.Join(root, "cliamp.sock"), fold: true}},
			foldPath: tc.foldPath,
		}
		for _, name := range []string{"CLIAMP.SOCK", "cliamp.ſock", "clİamp.sock"} {
			if _, err := p.Resolve(filepath.Join(root, name)); err == nil {
				t.Errorf("%s: deny path accepted alias %q", tc.name, name)
			}
		}
		if _, err := p.Resolve(filepath.Join(root, "service.sock")); err != nil {
			t.Fatalf("%s: unrelated endpoint rejected: %v", tc.name, err)
		}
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

func swapASCIILetterCase(s string) string {
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] >= 'a' && s[i] <= 'z':
			return s[:i] + string(s[i]-('a'-'A')) + s[i+1:]
		case s[i] >= 'A' && s[i] <= 'Z':
			return s[:i] + string(s[i]+('a'-'A')) + s[i+1:]
		}
	}
	return s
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
