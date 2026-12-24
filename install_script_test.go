package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// The install script runs in a private HOME, with a PATH that holds only the
// tools that it needs. curl copies the files of a stand-in release. There is
// no sudo, so the script cannot write to a system directory.
func TestInstallScriptKeepsAPackagedFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test uses a shell script as the release file")
	}
	script, err := filepath.Abs("site/public/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	const release = "#!/bin/sh\necho cliamp version v9.9.9\n"
	for _, tt := range []struct {
		name    string
		other   string // a cliamp in another directory of PATH
		target  string // the file that ~/.local/bin/cliamp links to
		pacman  string // the owner of each file, for pacman and dpkg
		dpkg    string
		want    string
		refused bool
	}{
		{name: "new install"},
		{name: "a second cliamp", other: "usr/bin/cliamp", want: "Another cliamp is at $ROOT/usr/bin/cliamp. The first one in your PATH starts.\n"},
		{name: "a second cliamp of a package", other: "usr/bin/cliamp", dpkg: "cliamp", want: "To upgrade that one, run: sudo apt install --only-upgrade cliamp\n"},
		{name: "a file of another program", target: "opt/cliamp"},
		{name: "a file of Homebrew", target: "homebrew/Cellar/cliamp/3.1.0/bin/cliamp", want: "To upgrade cliamp, run: brew upgrade cliamp\n", refused: true},
		{name: "a file of dpkg", target: "usr/lib/cliamp", dpkg: "cliamp", want: "To upgrade cliamp, run: sudo apt install --only-upgrade cliamp\n", refused: true},
		{name: "a file of pacman", target: "usr/lib/cliamp", pacman: "cliamp-git", want: "To upgrade cliamp, run: yay -S cliamp-git\n", refused: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.pacman != "" && !fileExists("/etc/pacman.conf") {
				t.Skip("the script asks pacman only on a system that has it")
			}
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			write := func(name, data string) string {
				path := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0o755); err != nil {
					t.Fatal(err)
				}
				return path
			}
			for _, tool := range []string{"awk", "cat", "chmod", "cp", "install", "mkdir", "mktemp", "mv", "readlink", "rm", "sha256sum", "shasum", "tr", "uname"} {
				// A wrapper earlier in PATH can look for the next tool of its name.
				// The Nix build sandbox has its tools only in PATH.
				dirs := append([]string{"/usr/bin", "/bin", "/run/current-system/sw/bin"}, filepath.SplitList(os.Getenv("PATH"))...)
				for _, dir := range dirs {
					// The script runs in another directory, so skip a relative path.
					path, err := exec.LookPath(filepath.Join(dir, tool))
					if err != nil || !filepath.IsAbs(path) {
						continue
					}
					write("tools/"+tool, "#!/bin/sh\nexec '"+strings.ReplaceAll(path, "'", `'\''`)+"' \"$@\"\n")
					break
				}
			}
			write("tools/curl", "#!/bin/sh\n[ \"$2\" = -o ] && cp '"+root+"/release/'\"${4##*/}\" \"$3\"\n")
			if tt.pacman != "" {
				write("tools/pacman", "#!/bin/sh\necho "+tt.pacman+"\n")
			}
			if tt.dpkg != "" {
				write("tools/dpkg", "#!/bin/sh\necho \""+tt.dpkg+": $2\"\n")
			}
			asset := "cliamp-" + runtime.GOOS + "-" + runtime.GOARCH
			write("release/"+asset, release)
			write("release/checksums.txt", fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(release)), asset))
			installed := filepath.Join(root, "home/.local/bin/cliamp")
			path := []string{filepath.Join(root, "tools"), filepath.Dir(installed)}
			if tt.other != "" {
				path = append(path, filepath.Dir(write(tt.other, "other")))
			}
			if tt.target != "" {
				if err := os.MkdirAll(filepath.Dir(installed), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(write(tt.target, "packaged"), installed); err != nil {
					t.Fatal(err)
				}
			}

			cmd := exec.Command("/bin/sh", script)
			cmd.Dir = root
			cmd.Env = []string{"HOME=" + filepath.Join(root, "home"), "TMPDIR=" + root, "PATH=" + strings.Join(path, ":")}
			out, err := cmd.CombinedOutput()
			if refused := err != nil; refused != tt.refused {
				t.Fatalf("install.sh: %v\n%s", err, out)
			}
			if want := strings.ReplaceAll(tt.want, "$ROOT", root); !strings.Contains(string(out), want) || want == "" && strings.Contains(string(out), "nother cliamp") {
				t.Errorf("install.sh prints\n%swant %q", out, want)
			}
			file := release
			if tt.refused {
				file = "packaged"
			}
			if got, err := os.ReadFile(installed); err != nil || string(got) != file {
				t.Errorf("%s = %q, %v, want %q", installed, got, err, file)
			}
		})
	}
}
