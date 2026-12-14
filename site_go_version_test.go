package main

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// goModVersion matches the toolchain line of go.mod.
var goModVersion = regexp.MustCompile(`(?m)^go (\d+\.\d+(?:\.\d+)?)\s*$`)

// siteGoVersion matches the Go version in the site footer.
var siteGoVersion = regexp.MustCompile(`Go (\d+\.\d+(?:\.\d+)?)`)

// TestSiteGoVersion checks that the website names the Go release that go.mod
// builds with. The footer is hand-written, so a toolchain bump has to reach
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
	path := filepath.Join("site", "src", "layouts", "Layout.astro")
	site, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	matches := siteGoVersion.FindAllStringSubmatch(string(site), -1)
	if len(matches) == 0 {
		t.Fatalf("%s names no Go version", path)
	}
	for _, got := range matches {
		if got[1] != m[1] {
			t.Errorf("%s says %q, want Go %s from go.mod", path, got[0], m[1])
		}
	}
}
