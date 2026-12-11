package main

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// goModVersion matches the toolchain line of go.mod.
var goModVersion = regexp.MustCompile(`(?m)^go (\d+\.\d+(?:\.\d+)?)\s*$`)

// siteGoVersion matches the Go version the website names in the hero.
var siteGoVersion = regexp.MustCompile(`Go (\d+\.\d+(?:\.\d+)?)`)

// TestSiteGoVersion checks that the website names the Go release that go.mod
// builds with. The hero chip is hand-written, so a toolchain bump has to reach
// the site in the same change, as the visualizer, theme and preset counts do.
func TestSiteGoVersion(t *testing.T) {
	mod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	m := goModVersion.FindStringSubmatch(string(mod))
	if m == nil {
		t.Fatal("go.mod has no go directive")
	}
	site, err := os.ReadFile(filepath.Join("site", "index.html"))
	if err != nil {
		t.Fatalf("read site/index.html: %v", err)
	}
	matches := siteGoVersion.FindAllStringSubmatch(string(site), -1)
	if len(matches) == 0 {
		t.Fatal("site/index.html names no Go version")
	}
	for _, got := range matches {
		if got[1] != m[1] {
			t.Errorf("site/index.html says %q, want Go %s from go.mod", got[0], m[1])
		}
	}
}
