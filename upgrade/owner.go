package upgrade

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// packageOwner returns the package manager that owns the program file exe, and
// the command that upgrades its cliamp. The owner is empty for a file that no
// package manager owns. exe holds no symlinks.
func packageOwner(exe string) (owner, command string) {
	path := filepath.ToSlash(exe)
	switch {
	case strings.Contains(path, "/Cellar/"):
		return "Homebrew", "brew upgrade cliamp"
	case strings.HasPrefix(path, "/nix/store/"):
		return "Nix", "nix profile upgrade cliamp, or update the cliamp input of your flake"
	}
	// Someone can copy a release file to /usr/bin, so ask the package database
	// and do not derive the owner from the directory.
	if name := queryPackage("/usr/bin/pacman", "-Qqo", exe); name != "" {
		return "pacman", "yay -S " + name
	}
	// dpkg prints the packages and the path: "cliamp: /usr/bin/cliamp".
	if name, _, ok := strings.Cut(queryPackage("/usr/bin/dpkg", "-S", exe), ": "); ok {
		return "dpkg", "sudo apt install --only-upgrade " + name
	}
	return "", ""
}

// queryPackage runs a package tool and returns what it prints. It returns
// nothing when the tool is not installed or fails, as for a file without an
// owner. Tests replace it.
var queryPackage = func(tool string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, tool, args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
