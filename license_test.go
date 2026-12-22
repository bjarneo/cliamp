package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestLicenseLabels checks that each label of a binary or a package names the
// right license. The source code has the MIT license. Each binary contains
// go-librespot, so the GPL-3.0 applies to the binary as a whole.
func TestLicenseLabels(t *testing.T) {
	tests := []struct {
		name  string
		path  string
		label string   // matches the label in the file
		want  []string // the label holds each of these names
	}{
		{"README", "README.md", `(?s)\n## License\r?\n.*?(?:\n## |$)`, []string{"MIT", "GPL-3.0-only", "go-librespot"}},
		{"Arch package", ".github/workflows/aur.yml", `license=\(.*\)`, []string{"MIT", "GPL-3.0-only"}},
		{"Homebrew formula", ".github/workflows/release.yml", `(?m)^ *license .*$`, []string{"MIT", "GPL-3.0-only"}},
		{"Nix package", "nix/package.nix", `(?s)license = .*?;\r?\n`, []string{"mit", "gpl3Only"}},
		{"Windows version data", "cliamp_windows.rc", `"LegalCopyright", .*`, []string{"MIT", "GPL-3.0-only"}},
		{"site footer", "site/src/layouts/Layout.astro", `<div>cliamp .*</div>`, []string{"MIT", "GPL-3.0-only"}},
		{"structured data of the app", "site/src/pages/index.astro", `(?s)'SoftwareApplication'.*?license: '[^']*'`, []string{"GPL-3.0-only"}},
		{"structured data of the source code", "site/src/pages/index.astro", `(?s)'SoftwareSourceCode'.*?license: '[^']*'`, []string{"MIT"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := os.ReadFile(tt.path)
			if err != nil {
				t.Fatal(err)
			}
			label := regexp.MustCompile(tt.label).FindString(string(data))
			if label == "" {
				t.Fatalf("%s has no license label", tt.path)
			}
			for _, want := range tt.want {
				if !strings.Contains(label, want) {
					t.Errorf("%s does not name %s in its license label:\n%s", tt.path, want, label)
				}
			}
		})
	}
}
