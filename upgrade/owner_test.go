package upgrade

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakePackages answers the query of one package tool for each file.
func fakePackages(t *testing.T, tool, out string) {
	t.Helper()
	old := queryPackage
	queryPackage = func(name string, args ...string) string {
		if name == tool && len(args) == 2 {
			return out
		}
		return ""
	}
	t.Cleanup(func() { queryPackage = old })
}

func TestPackageOwner(t *testing.T) {
	for _, tc := range []struct {
		name, exe, tool, out string
		owner, command       string
	}{
		{name: "Homebrew on Apple Silicon", exe: "/opt/homebrew/Cellar/cliamp/3.1.0/bin/cliamp", owner: "Homebrew", command: "brew upgrade cliamp"},
		{name: "Homebrew on Linux", exe: "/home/linuxbrew/.linuxbrew/Cellar/cliamp/3.1.0/bin/cliamp", owner: "Homebrew", command: "brew upgrade cliamp"},
		{name: "Nix", exe: "/nix/store/0c0a-cliamp-a10f10f/bin/cliamp", owner: "Nix", command: "nix profile upgrade cliamp, or update the cliamp input of your flake"},
		{name: "pacman", exe: "/usr/bin/cliamp", tool: "/usr/bin/pacman", out: "cliamp-git", owner: "pacman", command: "yay -S cliamp-git"},
		{name: "dpkg", exe: "/usr/bin/cliamp", tool: "/usr/bin/dpkg", out: "cliamp: /usr/bin/cliamp", owner: "dpkg", command: "sudo apt install --only-upgrade cliamp"},
		{name: "a copy in /usr/bin", exe: "/usr/bin/cliamp"},
		{name: "install.sh", exe: "/home/u/.local/bin/cliamp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakePackages(t, tc.tool, tc.out)
			if owner, command := packageOwner(tc.exe); owner != tc.owner || command != tc.command {
				t.Errorf("packageOwner(%q) = %q, %q, want %q, %q", tc.exe, owner, command, tc.owner, tc.command)
			}
		})
	}
}

// Run does not download a release for a file that a package manager owns.
func TestRunKeepsAPackagedFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/releases/latest") {
			t.Errorf("Run requested %q, want no download", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"tag_name":"v3.2.0"}`))
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)
	fakePackages(t, "/usr/bin/pacman", "cliamp")

	out, err := runOutput(t, "v3.1.0", false)
	if err == nil || !strings.Contains(err.Error(), "pacman owns ") || !strings.HasSuffix(err.Error(), "To upgrade cliamp, run: yay -S cliamp") {
		t.Errorf("Run = %v, want the command of pacman", err)
	}
	if out != "" {
		t.Errorf("Run prints %q, want no upgrade", out)
	}
}
