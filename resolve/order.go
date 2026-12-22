package resolve

import (
	"cmp"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ComparePaths is the order of the files that a folder scan or a pattern
// finds. It compares the paths name by name, so each folder stays together. It
// ignores case and reads digits as numbers, so track 2 comes before track 10.
func ComparePaths(a, b string) int {
	for a != "" && b != "" {
		var x, y string
		x, a = cutName(a)
		y, b = cutName(b)
		if c := compareNames(x, y); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a), len(b))
}

// cutName splits path after its first name.
func cutName(path string) (name, rest string) {
	for i := range len(path) {
		if os.IsPathSeparator(path[i]) {
			return path[:i], path[i+1:]
		}
	}
	return path, ""
}

// compareNames returns 0 only for equal names. The bytes decide between 2 names
// that differ only in case or in leading zeros.
func compareNames(a, b string) int {
	if a == b {
		return 0
	}
	x, y := a, b
	for x != "" && y != "" {
		if isDigit(x[0]) && isDigit(y[0]) {
			var m, n string
			m, x = cutNumber(x)
			n, y = cutNumber(y)
			if c := cmp.Or(cmp.Compare(len(m), len(n)), strings.Compare(m, n)); c != 0 {
				return c
			}
			continue
		}
		r, i := utf8.DecodeRuneInString(x)
		s, j := utf8.DecodeRuneInString(y)
		if c := cmp.Compare(unicode.ToUpper(r), unicode.ToUpper(s)); c != 0 {
			return c
		}
		x, y = x[i:], y[j:]
	}
	return cmp.Or(cmp.Compare(len(x), len(y)), strings.Compare(a, b))
}

// cutNumber splits s after its first digits and drops the leading zeros.
func cutNumber(s string) (number, rest string) {
	i := 0
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	return strings.TrimLeft(s[:i], "0"), s[i:]
}

func isDigit(c byte) bool {
	return '0' <= c && c <= '9'
}
