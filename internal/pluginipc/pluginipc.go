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
	"strings"
	"unicode"
)

const (
	// Prefix starts every local IPC manifest permission.
	Prefix = "ipc:"

	maxPermissionLen = 256
	maxSegmentLen    = 128
	maxSegments      = 8

	pipePrefix = `\\.\pipe\`
)

var unixRootTokens = []string{"$XDG_RUNTIME_DIR", "$TMPDIR", "$TMP", "$TEMP", "/tmp"}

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
