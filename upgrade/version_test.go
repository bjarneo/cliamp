package upgrade

import (
	"testing"
	"time"
)

func TestVersionCompare(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{a: "v1.2.3", b: "v1.2.3", want: 0},
		{a: "v1.2.3", b: "1.2.3", want: 0},
		{a: "v1.2.3+build.5", b: "v1.2.3", want: 0},
		{a: "v1.10.0", b: "v1.9.0", want: 1},
		{a: "v2.0.0", b: "v2.0.0-rc.1", want: 1},
		{a: "v2.0.0-rc.1", b: "v1.9.9", want: 1},
		{a: "v2.0.0-rc.10", b: "v2.0.0-rc.2", want: 1},
		{a: "v2.0.0-rc.1", b: "v2.0.0-beta.9", want: 1},
		{a: "v2.0.0-alpha", b: "v2.0.0-alpha.1", want: -1},
		{a: "v2.0.0-alpha.1", b: "v2.0.0-alpha.beta", want: -1},
		{a: "v2.0.0-1", b: "v2.0.0-alpha", want: -1},
	} {
		t.Run(tc.a+" vs "+tc.b, func(t *testing.T) {
			a, ok := parseVersion(tc.a)
			if !ok {
				t.Fatalf("parseVersion(%q) failed", tc.a)
			}
			b, ok := parseVersion(tc.b)
			if !ok {
				t.Fatalf("parseVersion(%q) failed", tc.b)
			}
			if got := a.compare(b); got != tc.want {
				t.Errorf("compare = %d, want %d", got, tc.want)
			}
			if got := b.compare(a); got != -tc.want {
				t.Errorf("reverse compare = %d, want %d", got, -tc.want)
			}
		})
	}
}

func TestParseVersionRejects(t *testing.T) {
	for _, tag := range []string{"", "dev", "nightly", "v1.2", "v1.2.3.4", "v1.x.3", "v1.2.3-", "v1.2.3-rc..1", "v-1.2.3"} {
		if _, ok := parseVersion(tag); ok {
			t.Errorf("parseVersion(%q) succeeded, want failure", tag)
		}
	}
}

func TestCompareInstalled(t *testing.T) {
	committed := time.Date(2026, 12, 20, 19, 23, 31, 0, time.UTC)
	for _, tc := range []struct {
		installed, tag string
		want           int
		ok             bool
	}{
		{"v2.3.0", "v2.3.0", 0, true},
		{"2.3.0", "v2.3.0", 0, true},
		{"v2.3.0", "v2.0.0-rc.2", 1, true},
		{"v2.4.0-beta.1", "v2.3.0", 1, true},
		{"v2.4.0-rc.2", "v2.4.0", -1, true},
		{"v2.3.0-14-gabcdef0", "v2.3.0", 1, true},
		{"v2.3.0-14-gabcdef0-dirty", "v2.3.0", 1, true},
		{"v2.3.0-dirty", "v2.3.0", 1, true},
		{"v2.3.0-14-gabcdef0", "v2.3.1", -1, true},
		{"v2.4.0-rc.1-5-gabcdef0", "v2.4.0-rc.1", 1, true},
		{"v2.4.0-rc.1-5-gabcdef0", "v2.4.0-rc.2", -1, true},
		{"v2.4.0-rc.1-5-gabcdef0", "v2.4.0", -1, true},
		{"dev-20261220192331-a10f10f5f082", "v2.3.0", 0, true},
		{"dev-20261220192331-a10f10f5f082-dirty", "v2.3.0", 1, true},
		{"dev-20261220192332-a10f10f5f082", "v2.3.0", 1, true},
		{"dev-20261220192330-a10f10f5f082", "v2.3.0", -1, true},
		{"dev", "v2.3.0", 0, false},
		{"a10f10f", "v2.3.0", 0, false},
		{"v2.3.0", "nightly", 0, false},
	} {
		got, ok := compareInstalled(tc.installed, release{TagName: tc.tag, committed: committed})
		if got != tc.want || ok != tc.ok {
			t.Errorf("compareInstalled(%q, %q) = %d, %v, want %d, %v", tc.installed, tc.tag, got, ok, tc.want, tc.ok)
		}
	}
	// A release without a time gives no order for a source build.
	if _, ok := compareInstalled("dev-20261220192331-a10f10f5f082", release{TagName: "v2.3.0"}); ok {
		t.Error("compareInstalled orders a source build and a release without a time")
	}
}
