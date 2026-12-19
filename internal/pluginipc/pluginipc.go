// Package pluginipc validates and matches manifest-scoped local IPC grants.
//
// A grant has the form "ipc:<pattern>". Patterns name a Unix socket under a
// per-user runtime or temp directory, a direct child of such a directory, or a
// Windows named pipe. A bare pattern matches a direct child of any allowed Unix
// root, and on Windows also a single-component named pipe, case-insensitively.
// Only the last path segment may contain '*'. The package never grants TCP.
package pluginipc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode"
)

const (
	// Prefix starts every local IPC manifest permission.
	Prefix = "ipc:"

	maxPermissionLen = 256
	maxSegmentLen    = 128
	maxSegments      = 8
	maxSymlinkHops   = 40

	pipePrefix = `\\.\pipe\`
)

var unixRootTokens = []string{"$XDG_RUNTIME_DIR", "$TMPDIR", "$TMP", "$TEMP", "/tmp"}

var envRootNames = map[string]string{
	"$XDG_RUNTIME_DIR": "XDG_RUNTIME_DIR",
	"$TMPDIR":          "TMPDIR",
	"$TMP":             "TMP",
	"$TEMP":            "TEMP",
}

type patternKind uint8

const (
	kindAnyRoot patternKind = iota
	kindRoot
	kindPipe
)

// Pattern is a parsed ipc:<pattern> grant.
type Pattern struct {
	raw      string
	kind     patternKind
	root     string
	segments []string
}

// Endpoint is a resolved local IPC endpoint.
type Endpoint struct {
	// Path is the canonical absolute Unix socket path, or the Windows pipe
	// name including the \\.\pipe\ prefix.
	Path string
	root string
	pipe bool
	segs []string
}

// IsPipe reports whether the endpoint is a Windows named pipe.
func (e Endpoint) IsPipe() bool { return e.pipe }

// Root returns the canonical allowed root that contains a Unix endpoint. It is
// empty for named pipes.
func (e Endpoint) Root() string { return e.root }

// ParsePermission parses and validates a full manifest permission.
func ParsePermission(permission string) (Pattern, error) {
	if permission == Prefix {
		return Pattern{}, errors.New("ipc permission needs an endpoint pattern")
	}
	raw, ok := strings.CutPrefix(permission, Prefix)
	if !ok {
		return Pattern{}, fmt.Errorf("permission %q is not an ipc permission", permission)
	}
	return ParsePattern(raw)
}

// ValidatePermission validates a full manifest permission.
func ValidatePermission(permission string) error {
	_, err := ParsePermission(permission)
	return err
}

// ParsePattern parses the pattern after "ipc:".
func ParsePattern(raw string) (Pattern, error) {
	if raw == "" {
		return Pattern{}, errors.New("empty ipc pattern")
	}
	if len(raw) > maxPermissionLen {
		return Pattern{}, fmt.Errorf("ipc pattern exceeds %d bytes", maxPermissionLen)
	}
	if strings.TrimSpace(raw) != raw || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return Pattern{}, errors.New("ipc pattern has whitespace or control characters")
	}
	if strings.HasPrefix(raw, pipePrefix) {
		rest := strings.TrimPrefix(raw, pipePrefix)
		if rest == "" || strings.Contains(rest, "/") {
			return Pattern{}, errors.New("invalid named pipe pattern")
		}
		segments, err := parseSegments(rest, `\`)
		if err != nil {
			return Pattern{}, err
		}
		return Pattern{raw: raw, kind: kindPipe, segments: segments}, nil
	}
	if strings.HasPrefix(raw, "$") || strings.HasPrefix(raw, "/") {
		root, rest, ok := cutRoot(raw)
		if !ok {
			return Pattern{}, errors.New("ipc path must start with $XDG_RUNTIME_DIR/, $TMPDIR/, $TMP/, $TEMP/, /tmp/ or \\\\.\\pipe\\")
		}
		if rest == "" || strings.Contains(rest, `\`) {
			return Pattern{}, errors.New("invalid ipc path pattern")
		}
		segments, err := parseSegments(rest, "/")
		if err != nil {
			return Pattern{}, err
		}
		return Pattern{raw: raw, kind: kindRoot, root: root, segments: segments}, nil
	}
	if strings.ContainsAny(raw, `/\`) {
		return Pattern{}, errors.New("relative ipc patterns cannot contain path separators")
	}
	segments, err := parseSegments(raw, "/")
	if err != nil {
		return Pattern{}, err
	}
	return Pattern{raw: raw, kind: kindAnyRoot, segments: segments}, nil
}

func cutRoot(raw string) (string, string, bool) {
	for _, token := range unixRootTokens {
		if rest, ok := strings.CutPrefix(raw, token+"/"); ok {
			return token, rest, true
		}
	}
	return "", "", false
}

func parseSegments(raw, sep string) ([]string, error) {
	parts := strings.Split(raw, sep)
	if len(parts) > maxSegments {
		return nil, fmt.Errorf("ipc pattern has more than %d path segments", maxSegments)
	}
	for i, part := range parts {
		if err := validateSegment(part, i == len(parts)-1); err != nil {
			return nil, err
		}
	}
	return parts, nil
}

func validateSegment(seg string, final bool) error {
	if seg == "" || seg == "." || seg == ".." {
		return errors.New("invalid empty or relative ipc path segment")
	}
	if len(seg) > maxSegmentLen {
		return fmt.Errorf("ipc path segment exceeds %d bytes", maxSegmentLen)
	}
	literal := false
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		switch {
		case c == '*':
			if !final {
				return errors.New("wildcard is only allowed in the final path segment")
			}
		case isNameByte(c):
			literal = true
		default:
			return fmt.Errorf("invalid character %q in ipc pattern", c)
		}
	}
	if final && !literal {
		return errors.New("ipc wildcard needs a literal character")
	}
	return nil
}

func isNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.'
}

type denyRule struct {
	path string
	fold bool
}

// Policy is the host policy for resolving endpoint expressions. It is captured
// when a plugin service starts and does not change when the environment does.
type Policy struct {
	roots     map[string]string
	rootFold  map[string]bool
	deny      []denyRule
	denyBases []string
	// foldPath overrides the filesystem path case probe in tests.
	foldPath func(string) (bool, bool)
}

// NewPolicy captures the current runtime and temp roots. Every denyPath and
// its subtree is refused; denyBases are refused wherever they appear under a
// root.
func NewPolicy(denyPaths []string, denyBases ...string) *Policy {
	p := &Policy{
		roots:    make(map[string]string),
		rootFold: make(map[string]bool),
	}
	if runtime.GOOS != "windows" {
		for token, name := range envRootNames {
			value := os.Getenv(name)
			if value == "" || !filepath.IsAbs(value) {
				continue
			}
			if root, ok := canonicalExistingPath(value); ok && root != string(filepath.Separator) {
				p.roots[token] = root
				p.rootFold[token] = filesystemCaseFold(root)
			}
		}
		if root, ok := canonicalExistingPath("/tmp"); ok && root != string(filepath.Separator) {
			p.roots["/tmp"] = root
			p.rootFold["/tmp"] = filesystemCaseFold(root)
		}
	}
	for _, path := range denyPaths {
		if path == "" {
			continue
		}
		if canonical, ok := canonicalExistingPath(path); ok {
			p.deny = append(p.deny, denyRule{canonical, filesystemCaseFold(canonical)})
		} else if filepath.IsAbs(path) {
			cleaned := filepath.Clean(path)
			p.deny = append(p.deny, denyRule{cleaned, filesystemCaseFold(cleaned)})
		}
	}
	for _, base := range denyBases {
		if base != "" {
			p.denyBases = append(p.denyBases, base)
		}
	}
	return p
}

// Resolve expands an endpoint expression and checks that it is under an
// allowed root and not reserved by cliamp. It does not check a manifest grant.
func (p *Policy) Resolve(raw string) (Endpoint, error) {
	if raw == "" {
		return Endpoint{}, errors.New("empty ipc path")
	}
	if len(raw) > 4096 || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return Endpoint{}, errors.New("invalid ipc path")
	}
	if runtime.GOOS == "windows" {
		return p.resolvePipe(raw)
	}
	if strings.HasPrefix(raw, pipePrefix) {
		return Endpoint{}, errors.New("named pipes are only available on Windows")
	}
	if strings.Contains(raw, "*") {
		return Endpoint{}, errors.New("wildcards are not allowed in ipc endpoints")
	}
	if strings.Contains(raw, `\`) {
		return Endpoint{}, errors.New("invalid character in ipc path")
	}
	var expanded string
	if strings.HasPrefix(raw, "$") {
		token, rest, ok := cutRoot(raw)
		if !ok {
			return Endpoint{}, errors.New("ipc path must start with $XDG_RUNTIME_DIR/, $TMPDIR/, $TMP/, $TEMP/ or /tmp/")
		}
		root, ok := p.roots[token]
		if !ok {
			return Endpoint{}, fmt.Errorf("ipc root %s is not available", token)
		}
		if err := validateEndpointRelative(rest); err != nil {
			return Endpoint{}, err
		}
		expanded = filepath.Join(root, filepath.FromSlash(rest))
	} else if strings.HasPrefix(raw, "/") {
		if err := validateEndpointAbsolute(raw); err != nil {
			return Endpoint{}, err
		}
		expanded = raw
	} else {
		return Endpoint{}, errors.New("ipc path must be absolute or start with $XDG_RUNTIME_DIR/, $TMPDIR/, $TMP/, $TEMP/ or /tmp/")
	}
	canon, ok := canonicalExistingPath(expanded)
	if !ok {
		return Endpoint{}, errors.New("invalid ipc path")
	}
	root, ok := p.allowedRoot(canon)
	if !ok {
		return Endpoint{}, errors.New("ipc path is outside the allowed runtime and temp directories")
	}
	if p.denied(canon, root) {
		return Endpoint{}, errors.New("ipc path is reserved by cliamp or not allowed")
	}
	return Endpoint{Path: canon, root: root}, nil
}

func (p *Policy) resolvePipe(raw string) (Endpoint, error) {
	if !strings.HasPrefix(raw, pipePrefix) {
		return Endpoint{}, errors.New("on Windows ipc paths must be named pipes under \\\\.\\pipe\\")
	}
	rest := strings.TrimPrefix(raw, pipePrefix)
	if rest == "" || strings.ContainsAny(rest, `/*`) {
		return Endpoint{}, errors.New("invalid named pipe path")
	}
	segments, err := parseEndpointPipeSegments(rest)
	if err != nil {
		return Endpoint{}, err
	}
	canon := pipePrefix + strings.Join(segments, `\`)
	for _, deny := range p.deny {
		if pipePathWithin(canon, deny.path) {
			return Endpoint{}, errors.New("ipc path is reserved by cliamp or not allowed")
		}
	}
	for _, seg := range segments {
		for _, deniedBase := range p.denyBases {
			if reservedNameEqual(seg, deniedBase, true, true) {
				return Endpoint{}, errors.New("ipc path is reserved by cliamp or not allowed")
			}
		}
	}
	return Endpoint{Path: canon, pipe: true, segs: segments}, nil
}

func pipePathWithin(path, dir string) bool {
	pathParts := strings.Split(path, `\`)
	dirParts := strings.Split(dir, `\`)
	if len(pathParts) < len(dirParts) {
		return false
	}
	for i, part := range dirParts {
		if !equal(pathParts[i], part, true) {
			return false
		}
	}
	return true
}

func parseEndpointPipeSegments(rest string) ([]string, error) {
	parts := strings.Split(rest, `\`)
	if len(parts) > maxSegments {
		return nil, fmt.Errorf("named pipe path has more than %d segments", maxSegments)
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || len(part) > maxSegmentLen {
			return nil, errors.New("invalid named pipe segment")
		}
		for i := 0; i < len(part); i++ {
			if !isNameByte(part[i]) {
				return nil, fmt.Errorf("invalid character %q in named pipe path", part[i])
			}
		}
	}
	return parts, nil
}

func validateEndpointRelative(rest string) error {
	if rest == "" || strings.HasSuffix(rest, "/") || strings.HasPrefix(rest, "/") || strings.Contains(rest, "//") {
		return errors.New("invalid ipc path")
	}
	for _, part := range strings.Split(rest, "/") {
		if part == "" || part == "." || part == ".." {
			return errors.New("invalid relative segment in ipc path")
		}
	}
	return nil
}

func validateEndpointAbsolute(raw string) error {
	if raw == "/" || strings.HasSuffix(raw, "/") || strings.Contains(raw, "//") {
		return errors.New("invalid ipc path")
	}
	for _, part := range strings.Split(strings.TrimPrefix(raw, "/"), "/") {
		if part == "" || part == "." || part == ".." {
			return errors.New("invalid relative segment in ipc path")
		}
	}
	return nil
}

func (p *Policy) allowedRoot(path string) (string, bool) {
	root, _, ok := p.outermostRoot(path, false)
	return root, ok
}

// outermostRoot selects the containing root that is furthest up the path tree.
// All containing roots lie on one ancestor chain, so walking to the outermost
// root validates the parent chain of every nested root deterministically.
func (p *Policy) outermostRoot(path string, includeRoot bool) (string, bool, bool) {
	var bestRoot, bestToken string
	var bestFold bool
	bestLen := -1
	for token, root := range p.roots {
		fold := p.rootFold[token]
		if path == root && !includeRoot {
			continue
		}
		if !p.isWithin(path, root, fold, false) {
			continue
		}
		if bestLen < 0 || len(root) < bestLen || (len(root) == bestLen && (root < bestRoot || (root == bestRoot && token < bestToken))) {
			bestRoot, bestToken, bestFold, bestLen = root, token, fold, len(root)
		}
	}
	return bestRoot, bestFold, bestLen >= 0
}

func (p *Policy) caseFoldProbe(path string) (bool, bool) {
	if runtime.GOOS == "windows" {
		return true, true
	}
	if p.foldPath != nil {
		return p.foldPath(path)
	}
	return filesystemCaseFoldPath(path)
}

func (p *Policy) pathCaseFold(path string) bool {
	if fold, ok := p.caseFoldProbe(path); ok {
		return fold
	}
	_, fold, ok := p.outermostRoot(path, true)
	return ok && fold
}

func (p *Policy) denied(path, root string) bool {
	for _, deny := range p.deny {
		if p.isWithin(path, deny.path, deny.fold, true) {
			return true
		}
	}
	if len(p.denyBases) == 0 {
		return false
	}
	sep := string(os.PathSeparator)
	pathParts := strings.Split(path, sep)
	rootParts := strings.Split(root, sep)
	if len(pathParts) < len(rootParts) {
		return false
	}
	// Another configured root may contain the selected root. Scan from the
	// outermost configured root that contains path under fail-closed case
	// rules: known case-sensitive distinct roots are ignored, while unknown or
	// aliased roots keep the reserved-name scan covering segments between
	// overlapping roots.
	for token, candidate := range p.roots {
		parts := splitPathSegments(candidate)
		if len(parts) >= len(rootParts) || len(parts) > len(pathParts) {
			continue
		}
		if p.isWithin(path, candidate, p.rootFold[token], true) {
			rootParts = parts
		}
	}
	// Refuse the reserved basename anywhere under the allowed root, including
	// a directory with that name and anything below it. Each descendant segment
	// uses the case rule of the directory that contains it.
	for i := len(rootParts); i < len(pathParts); i++ {
		seg := pathParts[i]
		if seg == "" {
			continue
		}
		fold, known := p.caseFoldProbe(strings.Join(pathParts[:i+1], sep))
		for _, deniedBase := range p.denyBases {
			if reservedNameEqual(seg, deniedBase, fold, known) {
				return true
			}
		}
	}
	return false
}

var (
	errIPCPermissionRequired = errors.New("ipc permission required")
	errIPCPermissionDenied   = errors.New("ipc permission does not allow this endpoint")
	errIPCAllowlistRequired  = errors.New("ipc allowlist required")
	errIPCAllowlistDenied    = errors.New("ipc allowlist does not allow this endpoint")
)

// Allow resolves raw and checks it against one pattern list.
func (p *Policy) Allow(patterns []Pattern, raw string) (Endpoint, error) {
	if len(patterns) == 0 {
		return Endpoint{}, errIPCPermissionRequired
	}
	endpoint, err := p.Resolve(raw)
	if err != nil {
		return Endpoint{}, err
	}
	if !p.matchAny(patterns, endpoint) {
		return Endpoint{}, errIPCPermissionDenied
	}
	return endpoint, nil
}

// Authorize resolves raw and requires the endpoint to match both the manifest
// grants and the user allowlist.
func (p *Policy) Authorize(manifest, allowed []Pattern, raw string) (Endpoint, error) {
	if len(manifest) == 0 {
		return Endpoint{}, errIPCPermissionRequired
	}
	if len(allowed) == 0 {
		return Endpoint{}, errIPCAllowlistRequired
	}
	endpoint, err := p.Resolve(raw)
	if err != nil {
		return Endpoint{}, err
	}
	if !p.matchAny(manifest, endpoint) {
		return Endpoint{}, errIPCPermissionDenied
	}
	if !p.matchAny(allowed, endpoint) {
		return Endpoint{}, errIPCAllowlistDenied
	}
	return endpoint, nil
}

func (p *Policy) matchAny(patterns []Pattern, endpoint Endpoint) bool {
	for _, pattern := range patterns {
		if p.Match(pattern, endpoint) {
			return true
		}
	}
	return false
}

// Match reports whether endpoint falls under pattern.
func (p *Policy) Match(pattern Pattern, endpoint Endpoint) bool {
	switch pattern.kind {
	case kindAnyRoot:
		if len(pattern.segments) != 1 {
			return false
		}
		if endpoint.pipe {
			if len(endpoint.segs) != 1 {
				return false
			}
			return matchGlob(pattern.segments[0], endpoint.segs[0], true)
		}
		fold := p.matchCaseFold(endpoint.Path)
		for _, root := range p.roots {
			rel, ok := p.relativeComponents(endpoint.Path, root)
			if !ok || len(rel) != 1 {
				continue
			}
			if matchGlob(pattern.segments[0], rel[0], fold) {
				return true
			}
		}
		return false
	case kindPipe:
		if !endpoint.pipe || len(pattern.segments) != len(endpoint.segs) {
			return false
		}
		return matchSegments(pattern.segments, endpoint.segs, true)
	case kindRoot:
		if endpoint.pipe {
			return false
		}
		root, ok := p.roots[pattern.root]
		if !ok {
			return false
		}
		rel, ok := p.relativeComponents(endpoint.Path, root)
		if !ok || len(rel) != len(pattern.segments) {
			return false
		}
		return p.matchRootSegments(pattern.segments, rel, endpoint.Path, len(splitPathSegments(root)))
	}
	return false
}

func (p *Policy) relativeComponents(path, root string) ([]string, bool) {
	if !p.isWithin(path, root, false, false) {
		return nil, false
	}
	pathParts := splitPathSegments(path)
	rootParts := splitPathSegments(root)
	if len(pathParts) <= len(rootParts) {
		return nil, false
	}
	return pathParts[len(rootParts):], true
}

// matchCaseFold returns the endpoint directory's case-insensitive rule only
// when it can be determined. Unknown rules compare case-sensitively rather
// than inheriting an ancestor's rule.
func (p *Policy) matchCaseFold(path string) bool {
	fold, ok := p.caseFoldProbe(path)
	return ok && fold
}

// matchRootSegments compares literal components with the case rule of their
// containing directory, and the final glob with the endpoint's directory rule.
// Unknown directory rules compare case-sensitively so authorization never
// grants case-insensitive equivalence from an ancestor's rule alone.
func (p *Policy) matchRootSegments(pattern, rel []string, endpointPath string, rootParts int) bool {
	sep := string(os.PathSeparator)
	pathParts := splitPathSegments(endpointPath)
	last := len(pattern) - 1
	for i := range pattern {
		if i == last {
			return matchGlob(pattern[i], rel[i], p.matchCaseFold(endpointPath))
		}
		fold := false
		if probed, ok := p.caseFoldProbe(strings.Join(pathParts[:rootParts+i+1], sep)); ok {
			fold = probed
		}
		if !equal(pattern[i], rel[i], fold) {
			return false
		}
	}
	return true
}

func matchSegments(pattern, path []string, fold bool) bool {
	if len(pattern) != len(path) {
		return false
	}
	last := len(pattern) - 1
	for i := range pattern {
		if i == last {
			if !matchGlob(pattern[i], path[i], fold) {
				return false
			}
		} else if !equal(pattern[i], path[i], fold) {
			return false
		}
	}
	return true
}

func matchGlob(pattern, name string, fold bool) bool {
	// Iterative backtracking wildcard match with '*' matching any sequence.
	// Folding is ASCII-only: non-ASCII endpoint bytes never fold to an ASCII
	// grant character.
	pi, ni := 0, 0
	star, match := -1, 0
	for ni < len(name) {
		if pi < len(pattern) && pattern[pi] == '*' {
			star = pi
			match = ni
			pi++
			continue
		}
		if pi < len(pattern) && asciiEqualByte(pattern[pi], name[ni], fold) {
			pi++
			ni++
			continue
		}
		if star >= 0 {
			pi = star + 1
			match++
			ni = match
			continue
		}
		return false
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}

func equal(a, b string, fold bool) bool {
	if !fold {
		return a == b
	}
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		if asciiLowerByte(a[i]) != asciiLowerByte(b[i]) {
			return false
		}
	}
	return true
}

func asciiEqualByte(a, b byte, fold bool) bool {
	if !fold {
		return a == b
	}
	return asciiLowerByte(a) == asciiLowerByte(b)
}

func asciiLowerByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

// reservedNameEqual compares a host-reserved basename conservatively. Grants
// fold only ASCII bytes, but reserved names fail closed: on case-insensitive or
// unknown filesystems a non-ASCII spelling that Unicode-folds to an ASCII
// reserved name is refused as well.
func reservedNameEqual(name, reserved string, fold, known bool) bool {
	if known && !fold {
		return name == reserved
	}
	if equal(name, reserved, true) {
		return true
	}
	return strings.EqualFold(strings.ToLower(name), strings.ToLower(reserved))
}

func filesystemCaseFold(path string) bool {
	if runtime.GOOS == "windows" {
		return true
	}
	if fold, ok := darwinCaseFoldAt(path); ok {
		return fold
	}
	return probeCaseFolded(path)
}

// probeCaseFolded is the non-native fallback for filesystemCaseFold. It reports
// case-sensitive when a distinct case variant exists, but never infers case
// folding from same-inode variants because they may be hardlinks or lookups
// split by a rename. Callers fail closed to case-sensitive matching.
func probeCaseFolded(path string) bool {
	existing := path
	for {
		if _, err := os.Stat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return false
		}
		existing = parent
	}
	for candidate := existing; ; candidate = filepath.Dir(candidate) {
		base := filepath.Base(candidate)
		alt := swapASCIILetterCase(base)
		if alt != base {
			_, errA := os.Lstat(candidate)
			_, errB := os.Lstat(filepath.Join(filepath.Dir(candidate), alt))
			if errA == nil && errB == nil {
				// Same-inode variants may be distinct hardlinks or a rename
				// between lookups, so they do not prove case folding without
				// native metadata.
				return false
			}
			if errA == nil && os.IsNotExist(errB) {
				return false
			}
		}
		parent := filepath.Dir(candidate)
		if parent == candidate {
			return false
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

// filesystemCaseFoldPath returns the lookup case rule of the directory that
// contains path. The per-root probe can reflect the parent volume when a root
// is a mount point and cannot describe a case-sensitive mount nested under a
// case-insensitive root, so matching asks the endpoint's own directory on every
// non-Windows host. Native case metadata is authoritative; elsewhere the probe
// only reports case-sensitivity when a distinct variant exists, and returns
// unknown for same-inode variants because a rename between lookups could
// explain them. Callers require exact spelling for grants when the rule is
// unknown and fail closed when denying reserved names.
func filesystemCaseFoldPath(path string) (bool, bool) {
	return probePathCaseFolded(path)
}

func probePathCaseFolded(path string) (bool, bool) {
	dir := filepath.Dir(path)
	if fold, ok := darwinCaseFoldAt(dir); ok {
		return fold, true
	}
	base := filepath.Base(path)
	alt := swapASCIILetterCase(base)
	if alt == base {
		return false, false
	}
	a, errA := os.Lstat(path)
	b, errB := os.Lstat(filepath.Join(dir, alt))
	if errA == nil && errB == nil {
		if !os.SameFile(a, b) {
			return false, true
		}
		// Same-inode variants can be distinct hardlinks or a directory renamed
		// between the two lookups. Without native case metadata they do not
		// prove case folding.
		return false, false
	}
	if errA == nil && os.IsNotExist(errB) {
		return false, true
	}
	if os.IsNotExist(errA) && errB == nil {
		return false, true
	}
	return false, false
}

func (p *Policy) isWithin(path, dir string, fallback, failClosed bool) bool {
	sep := string(os.PathSeparator)
	pathParts := strings.Split(path, sep)
	dirParts := strings.Split(dir, sep)
	if len(pathParts) < len(dirParts) {
		return false
	}
	for i, part := range dirParts {
		if part == "" {
			continue
		}
		fold := fallback
		if probed, ok := p.caseFoldProbe(strings.Join(pathParts[:i+1], sep)); ok {
			fold = probed
		} else if failClosed {
			fold = true
		}
		if !equal(pathParts[i], part, fold) {
			return false
		}
	}
	return true
}

// canonicalExistingPath resolves symlinks along path, including dangling
// symlinks, and re-attaches any non-existent trailing path segments. It shares
// one symlink-expansion budget across the complete resolution so a branching
// symlink tree cannot force exponential filesystem work.
func canonicalExistingPath(path string) (string, bool) {
	budget := maxSymlinkHops
	return canonicalExistingPathBudget(path, &budget)
}

func canonicalExistingPathBudget(rawPath string, budget *int) (string, bool) {
	if rawPath == "" {
		return "", false
	}
	full := rawPath
	if !filepath.IsAbs(full) {
		wd, err := os.Getwd()
		if err != nil {
			return "", false
		}
		full = wd + string(os.PathSeparator) + full
	}
	vol := filepath.VolumeName(full)
	rest := full[len(vol):]
	cur := vol + string(os.PathSeparator)
	for _, seg := range splitPathSegments(rest) {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, seg)
		info, err := os.Lstat(next)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			target, rerr := os.Readlink(next)
			if rerr != nil {
				return "", false
			}
			if !filepath.IsAbs(target) {
				target = cur + string(os.PathSeparator) + target
			}
			if *budget <= 0 {
				return "", false
			}
			*budget--
			resolved, ok := canonicalExistingPathBudget(target, budget)
			if !ok {
				return "", false
			}
			cur = resolved
			continue
		}
		if err != nil && !os.IsNotExist(err) && !errors.Is(err, syscall.ENOTDIR) {
			return "", false
		}
		cur = next
	}
	return filepath.Clean(cur), true
}

func splitPathSegments(p string) []string {
	if os.PathSeparator == '\\' {
		return strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' })
	}
	return strings.Split(p, "/")
}
