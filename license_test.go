package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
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

// writeLicenseTexts runs the script that writes the license texts of a release,
// and returns the texts. The script reads the modules from the module cache.
// It downloads none here, so the test skips when 1 of them is not there.
func writeLicenseTexts(t *testing.T, env ...string) (string, error) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the workflows run the script on Linux only")
	}
	out := filepath.Join(t.TempDir(), "cliamp-licenses.txt")
	cmd := exec.Command("bash", ".github/scripts/licenses.sh", "v9.9.9", out)
	cmd.Env = append(append(os.Environ(), "GOPROXY=off"), env...)
	msg, err := cmd.CombinedOutput()
	if strings.Contains(string(msg), "GOPROXY=off") {
		t.Skip("the module cache does not hold the modules of all systems")
	}
	if err != nil {
		return "", fmt.Errorf("licenses.sh: %w\n%s", err, msg)
	}
	text, err := os.ReadFile(out)
	return string(text), err
}

// TestLicenseTexts checks the license texts that each release uploads. The
// script fails when a module has no license file.
func TestLicenseTexts(t *testing.T) {
	text, err := writeLicenseTexts(t)
	if err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(text, "\n====")
	for _, want := range []string{"The GPL-3.0 applies to each cliamp binary as a whole", "\nhttps://github.com/bjarneo/cliamp/tree/v9.9.9\n"} {
		if !strings.Contains(head, want) {
			t.Errorf("the head does not hold %q:\n%s", want, head)
		}
	}
	_, librespot, _ := strings.Cut(text, "\ngithub.com/devgianlu/go-librespot v")
	librespot, _, _ = strings.Cut(librespot, "\ncharm.land/")
	for _, want := range []string{"GNU GENERAL PUBLIC LICENSE\n", "Version 3, 29 June 2007", "END OF TERMS AND CONDITIONS"} {
		if !strings.Contains(librespot, want) {
			t.Errorf("the part of go-librespot does not hold %q", want)
		}
	}
	recorded, err := filepath.Glob(".github/scripts/licenses/*.txt")
	if err != nil || len(recorded) == 0 {
		t.Fatalf("no recorded texts: %v", err)
	}
	for _, path := range append(recorded, "LICENSE") {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(text, string(data)) {
			t.Errorf("the output does not hold the text of %s", path)
		}
	}
	// No license file holds these notices. The script reads them in source files.
	for _, want := range []string{"github.com/tebeka/atexit", "Copyright 2008 Google Inc.", "libkern/memmove-386.s"} {
		if !strings.Contains(text, want) {
			t.Errorf("the output does not hold the notice with %q", want)
		}
	}
	build, err := os.ReadFile(".github/scripts/build-darwin-amd64-codecs.sh")
	if err != nil {
		t.Fatal(err)
	}
	archives := regexp.MustCompile(`(?m)^fetch (\S+)`).FindAllStringSubmatch(string(build), -1)
	if len(archives) == 0 {
		t.Fatal("build-darwin-amd64-codecs.sh fetches no archive")
	}
	for _, m := range archives {
		if !strings.Contains(text, "\n"+m[1]+"\n") {
			t.Errorf("the output has no part for the C library %s", m[1])
		}
	}
}

// TestLicenseTextsCoverReleaseTargets checks that the script reads the modules
// of each target that the release workflow builds.
func TestLicenseTextsCoverReleaseTargets(t *testing.T) {
	script, err := os.ReadFile(".github/scripts/licenses.sh")
	if err != nil {
		t.Fatal(err)
	}
	release, err := os.ReadFile(".github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	targets := regexp.MustCompile(`- goos: (\w+)\r?\n +goarch: (\w+)`).FindAllStringSubmatch(string(release), -1)
	if len(targets) == 0 {
		t.Fatal("release.yml has no targets")
	}
	for _, m := range targets {
		if target := m[1] + "/" + m[2]; !strings.Contains(string(script), target) {
			t.Errorf("licenses.sh does not name the target %s of release.yml", target)
		}
	}
}

// TestLicenseTextsNeedLicenseFile checks that a module without a license file
// stops the script. A copy of 1 module without its file replaces that module.
func TestLicenseTextsNeedLicenseFile(t *testing.T) {
	const module = "github.com/urfave/cli/v3"
	src, err := exec.Command("go", "list", "-mod=readonly", "-m", "-f", "{{.Dir}}", module).Output()
	if err != nil || len(strings.TrimSpace(string(src))) == 0 {
		t.Skipf("the module cache does not hold %s: %v", module, err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "module"), os.DirFS(strings.TrimSpace(string(src)))); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "module", "LICENSE")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if name == "go.mod" {
			data = append(data, "\nreplace "+module+" => "+filepath.Join(dir, "module")+"\n"...)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, err = writeLicenseTexts(t, "GOFLAGS=-modfile="+filepath.Join(dir, "go.mod"))
	if err == nil || !strings.Contains(err.Error(), module+" ") || !strings.Contains(err.Error(), "has no license file") {
		t.Fatalf("a module without a license file gives the error %v, want the name of the module", err)
	}
}
