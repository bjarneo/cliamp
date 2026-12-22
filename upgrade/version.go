package upgrade

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// version is a parsed SemVer release tag such as v1.5.0 or v1.5.0-rc.1.
type version struct {
	core [3]uint64
	pre  []string // prerelease identifiers, empty for a stable release
}

// parseVersion parses a vMAJOR.MINOR.PATCH tag with an optional prerelease
// and build suffix. The leading v is optional. Build metadata does not
// change the order, so parseVersion drops it.
func parseVersion(tag string) (version, bool) {
	s, _, _ := strings.Cut(strings.TrimPrefix(tag, "v"), "+")
	core, pre, hasPre := strings.Cut(s, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return version{}, false
	}
	var v version
	for i, p := range parts {
		if !isNumeric(p) {
			return version{}, false
		}
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return version{}, false
		}
		v.core[i] = n
	}
	if hasPre {
		v.pre = strings.Split(pre, ".")
		if slices.Contains(v.pre, "") {
			return version{}, false
		}
	}
	return v, true
}

// compare returns -1, 0 or +1 by SemVer precedence. A stable release ranks
// above its own prereleases.
func (v version) compare(w version) int {
	if c := slices.Compare(v.core[:], w.core[:]); c != 0 {
		return c
	}
	switch {
	case len(v.pre) == 0 && len(w.pre) == 0:
		return 0
	case len(v.pre) == 0:
		return 1
	case len(w.pre) == 0:
		return -1
	}
	return slices.CompareFunc(v.pre, w.pre, comparePrerelease)
}

// comparePrerelease compares two prerelease identifiers. Numeric identifiers
// compare by value and rank below alphanumeric ones.
func comparePrerelease(a, b string) int {
	an, bn := isNumeric(a), isNumeric(b)
	switch {
	case an && bn:
		a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
		if c := cmp.Compare(len(a), len(b)); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	case an:
		return -1
	case bn:
		return 1
	}
	return strings.Compare(a, b)
}

func isNumeric(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// describeSuffix matches what git describe adds to a tag for the commits after
// it. make build sets such a version.
var describeSuffix = regexp.MustCompile(`-[0-9]+-g[0-9a-f]+$`)

// sourceBuild matches the version of a go build. It holds the commit time.
var sourceBuild = regexp.MustCompile(`^dev-([0-9]{14})-[0-9a-f]{12}$`)

func isSourceBuild(installed string) bool {
	return sourceBuild.MatchString(strings.TrimSuffix(installed, "-dirty"))
}

// compareInstalled compares the installed version with a release. It returns
// -1, 0 or +1. A build after a tag, such as v3.1.0-14-gabcdef0, is newer than
// the tag. A go build has no tag, so the commit times decide. ok is false when
// the order is not known.
func compareInstalled(installed string, latest release) (order int, ok bool) {
	base := strings.TrimSuffix(installed, "-dirty")
	if commit := sourceBuild.FindStringSubmatch(base); commit != nil {
		built, err := time.Parse("20060102150405", commit[1])
		if err != nil || latest.committed.IsZero() {
			return 0, false
		}
		order = built.Compare(latest.committed)
	} else {
		base = describeSuffix.ReplaceAllString(base, "")
		i, iok := parseVersion(base)
		l, lok := parseVersion(latest.TagName)
		if !iok || !lok {
			return 0, false
		}
		order = i.compare(l)
	}
	if order == 0 && base != installed {
		order = 1
	}
	return order, true
}
