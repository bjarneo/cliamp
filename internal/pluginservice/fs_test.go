package pluginservice

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/ipc"
)

func fsAllowedPath(name string) string {
	return filepath.Join(os.TempDir(), name)
}

func fsDisallowedPath() string {
	if runtime.GOOS == "windows" {
		if root := os.Getenv("WINDIR"); root != "" {
			return filepath.Join(root, "System32", "drivers", "etc", "hosts")
		}
		return `C:\Windows\System32\drivers\etc\hosts`
	}
	return "/etc/passwd"
}

func TestIsWriteAllowed(t *testing.T) {
	layouts := []struct {
		name       string
		linkConfig bool // ~/.config/cliamp is a symlink to a dotfiles dir
	}{
		{name: "real config dir"},
		{name: "symlinked config dir", linkConfig: true},
	}
	for _, layout := range layouts {
		t.Run(layout.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home) // os.UserHomeDir reads it on Windows
			cfg := filepath.Join(home, ".config", "cliamp")
			t.Setenv("CLIAMP_CONFIG_DIR", cfg)
			if layout.linkConfig {
				target := filepath.Join(home, "dotfiles", "cliamp")
				mustMkdirAll(t, target)
				mustMkdirAll(t, filepath.Dir(cfg))
				if err := os.Symlink(target, cfg); err != nil {
					t.Skipf("symlink: %v", err)
				}
			}
			plugins := filepath.Join(cfg, "plugins")
			data := filepath.Join(home, ".local", "share", "cliamp")
			mustMkdirAll(t, filepath.Join(plugins, "pkg"))
			mustMkdirAll(t, data)
			for _, f := range []string{
				filepath.Join(plugins, ".trust.json"),
				filepath.Join(plugins, "hello.wasm"),
				filepath.Join(plugins, "pkg", "init.wasm"),
				filepath.Join(cfg, "config.toml"),
				filepath.Join(cfg, "radios.toml"),
				filepath.Join(cfg, "favorites.toml"),
				filepath.Join(cfg, "history.toml"),
				filepath.Join(cfg, "resume.json"),
				filepath.Join(cfg, "cliamp.log"),
				filepath.Join(cfg, "spotify_credentials.json"),
				filepath.Join(cfg, "plugins.log"),
			} {
				if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			// Symlinks inside an allowed dir that point at denied paths,
			// including dangling symlinks and a symlink loop.
			linked := true
			for name, target := range map[string]string{
				"to-plugins":          plugins,
				"to-config.toml":      filepath.Join(cfg, "config.toml"),
				"to-etc":              filepath.Dir(fsDisallowedPath()),
				"dangling-plugin":     filepath.Join(plugins, "new.wasm"),
				"dangling-outside":    filepath.Join(home, "nonexistent-secret.txt"),
				"dangling-dir":        filepath.Join(home, "nonexistent-dir"),
				"dangling-rel":        filepath.Join("..", "..", "..", "rel-escape.txt"),
				"dangling-chain":      filepath.Join(data, "dangling-plugin"),
				"loop-a":              filepath.Join(data, "loop-b"),
				"loop-b":              filepath.Join(data, "loop-a"),
				"dangling-creds-file": filepath.Join(cfg, "tidal_credentials.json"),
			} {
				if err := os.Symlink(target, filepath.Join(data, name)); err != nil {
					linked = false
				}
			}

			// A hard link stands in for a name that the file system maps to
			// a denied path but that isWithin does not match.
			hardLinked := os.Link(filepath.Join(cfg, "config.toml"), filepath.Join(data, "config-link.toml")) == nil &&
				os.Link(filepath.Join(cfg, "spotify_credentials.json"), filepath.Join(data, "creds-link.json")) == nil

			rules := loadWriteRules()
			if tmp := fsAllowedPath("test.txt"); !rules.allows(tmp) {
				t.Errorf("allows(%q) = false, want true", tmp)
			}
			// HOME is in the temp dir. Drop the temp roots, so that only the
			// cliamp roots can make a path under HOME writable.
			var tempRoots []string
			for _, tmp := range []string{"/tmp", os.TempDir()} {
				if canon, ok := canonicalExistingPath(tmp); ok {
					tempRoots = append(tempRoots, canon)
				}
			}
			rules.allow = slices.DeleteFunc(rules.allow, func(dir string) bool {
				return slices.Contains(tempRoots, dir)
			})

			tests := []struct {
				name     string
				path     string
				want     bool
				link     bool // the path goes through a symlink in data
				hardLink bool // the path is a hard link in data
			}{
				{name: "system file", path: fsDisallowedPath()},
				{name: "home dotfile", path: filepath.Join(home, ".bashrc")},
				{name: "config dir", path: cfg, want: true},
				{name: "new file in config dir", path: filepath.Join(cfg, "notes.txt"), want: true},
				{name: "theme file", path: filepath.Join(cfg, "themes", "mine.toml"), want: true},
				{name: "own data dir", path: filepath.Join(data, "plugins", "hello", "store.json"), want: true},
				{name: "plugin store file", path: newPluginStore("hello").path, want: true},
				{name: "music dir", path: filepath.Join(home, "Music", "cliamp", "album", "01.mp3"), want: true},
				{name: "plugins dir", path: plugins},
				{name: "trust manifest", path: filepath.Join(plugins, ".trust.json")},
				{name: "existing plugin", path: filepath.Join(plugins, "hello.wasm")},
				{name: "new plugin", path: filepath.Join(plugins, "new.wasm")},
				{name: "dir plugin", path: filepath.Join(plugins, "pkg", "init.wasm")},
				{name: "new dir plugin", path: filepath.Join(plugins, "new", "init.wasm")},
				{name: "config.toml", path: filepath.Join(cfg, "config.toml")},
				{name: "config.toml through traversal", path: filepath.Join(cfg, "themes", "..", "config.toml")},
				{name: "config.toml lock file", path: filepath.Join(cfg, "config.toml.lock")},
				{name: "favorites.toml lock file", path: filepath.Join(cfg, "favorites.toml.lock")},
				{name: "history.toml lock file", path: filepath.Join(cfg, "history.toml.lock")},
				{name: "radio_favorites.toml lock file", path: filepath.Join(cfg, "radio_favorites.toml.lock")},
				{name: "radio_countries.toml lock file", path: filepath.Join(cfg, "radio_countries.toml.lock")},
				{name: "playlists lock file", path: filepath.Join(cfg, "playlists.lock")},
				{name: "spotify credentials lock file", path: filepath.Join(cfg, "spotify_credentials.json.lock")},
				{name: "radios.toml", path: filepath.Join(cfg, "radios.toml")},
				{name: "IPC socket", path: filepath.Join(cfg, "cliamp.sock")},
				{name: "IPC PID file", path: filepath.Join(cfg, "cliamp.sock.pid")},
				{name: "IPC socket lock", path: filepath.Join(cfg, "cliamp.sock.lock")},
				{name: "IPC socket lock subtree", path: filepath.Join(cfg, "cliamp.sock.lock", "blocking")},
				{name: "plugin log", path: filepath.Join(cfg, "plugins.log")},
				{name: "old plugin log", path: filepath.Join(cfg, "plugins.log.1")},
				{name: "plugin log lock file", path: filepath.Join(cfg, "plugins.log.lock")},
				{name: "cliamp log", path: filepath.Join(cfg, "cliamp.log")},
				{name: "old cliamp log", path: filepath.Join(cfg, "cliamp.log.1")},
				{name: "cliamp log lock file", path: filepath.Join(cfg, "cliamp.log.lock")},
				{name: "favorites.toml", path: filepath.Join(cfg, "favorites.toml")},
				{name: "history.toml", path: filepath.Join(cfg, "history.toml")},
				{name: "resume.json", path: filepath.Join(cfg, "resume.json")},
				{name: "resume_position.json", path: filepath.Join(cfg, "resume_position.json")},
				{name: "spotify credentials", path: filepath.Join(cfg, "spotify_credentials.json")},
				{name: "new qobuz credentials", path: filepath.Join(cfg, "qobuz_credentials.json")},
				{name: "new ytmusic credentials", path: filepath.Join(cfg, "ytmusic_credentials.json")},
				{name: "credentials with other case", path: filepath.Join(cfg, "Spotify_Credentials.JSON"), want: !caseFolded},
				{name: "plugins dir with other case", path: filepath.Join(cfg, "PLUGINS", "new.wasm"), want: !caseFolded},
				{name: "config.toml with other case", path: filepath.Join(cfg, "Config.toml"), want: !caseFolded},
				{name: "plugins dir with long s", path: filepath.Join(cfg, "plugin\u017f", "new.wasm"), want: !caseFolded},
				{name: "trust manifest with long s", path: filepath.Join(cfg, "plugin\u017f", ".trust.json"), want: !caseFolded},
				{name: "radios.toml with long s", path: filepath.Join(cfg, "radio\u017f.toml"), want: !caseFolded},
				{name: "IPC socket with Kelvin sign", path: filepath.Join(cfg, "cliamp.soc\u212a"), want: !caseFolded},
				{name: "config.toml stream", path: filepath.Join(cfg, "config.toml::$DATA"), want: runtime.GOOS != "windows"},
				{name: "symlink to plugins dir", path: filepath.Join(data, "to-plugins", "new.wasm"), link: true},
				{name: "symlink to config.toml", path: filepath.Join(data, "to-config.toml"), link: true},
				{name: "symlink out of allowed dir", path: filepath.Join(data, "to-etc", "new.txt"), link: true},
				{name: "dangling symlink to plugin", path: filepath.Join(data, "dangling-plugin"), link: true},
				{name: "dangling symlink outside allowlist", path: filepath.Join(data, "dangling-outside"), link: true},
				{name: "dangling directory symlink child", path: filepath.Join(data, "dangling-dir", "child.txt"), link: true},
				{name: "relative dangling symlink", path: filepath.Join(data, "dangling-rel"), link: true},
				{name: "chained dangling symlink", path: filepath.Join(data, "dangling-chain"), link: true},
				{name: "dangling symlink to credentials", path: filepath.Join(data, "dangling-creds-file"), link: true},
				{name: "symlink loop", path: filepath.Join(data, "loop-a"), link: true},
				{name: "hard link to config.toml", path: filepath.Join(data, "config-link.toml"), hardLink: true},
				{name: "hard link to credentials", path: filepath.Join(data, "creds-link.json"), hardLink: true},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					if tt.link && !linked {
						t.Skip("symlinks are not available")
					}
					if tt.hardLink && !hardLinked {
						t.Skip("hard links are not available")
					}
					if got := rules.allows(tt.path); got != tt.want {
						t.Errorf("allows(%q) = %v, want %v", tt.path, got, tt.want)
					}
				})
			}
		})
	}
}

func TestIsWithin(t *testing.T) {
	sep := string(os.PathSeparator)
	dir := filepath.Join(sep+"cfg", "plugins")
	tests := []struct {
		name       string
		path       string
		want       bool
		wantFolded bool
	}{
		{name: "same path", path: dir, want: true, wantFolded: true},
		{name: "child", path: filepath.Join(dir, "a.wasm"), want: true, wantFolded: true},
		{name: "parent", path: filepath.Dir(dir)},
		{name: "sibling with the same prefix", path: dir + "2"},
		{name: "other case", path: filepath.Join(sep+"cfg", "PLUGINS", "a.wasm"), wantFolded: true},
		{name: "long s", path: filepath.Join(sep+"cfg", "plugin\u017f", "a.wasm"), wantFolded: true},
		{name: "other name", path: filepath.Join(sep+"cfg", "plugin", "a.wasm")},
	}
	defer func(v bool) { caseFolded = v }(caseFolded)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, folded := range []bool{false, true} {
				caseFolded = folded
				want := tt.want
				if folded {
					want = tt.wantFolded
				}
				if got := isWithin(tt.path, dir); got != want {
					t.Errorf("isWithin(%q, %q) with caseFolded %v = %v, want %v", tt.path, dir, folded, got, want)
				}
			}
		})
	}
}

func mustMkdirAll(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestFSWriteAndRead(t *testing.T) {
	s := testService(t, "test", nil, nil)
	base := t.TempDir()
	path := filepath.Join(base, "a.txt")
	p := args{"path": path}
	if call(t, s, "fs.exists", p) != false {
		t.Fatal("file already exists")
	}
	for _, tt := range []struct{ method, content, want string }{
		{"fs.write", "hello", "hello"},
		{"fs.append", " world", "hello world"},
		{"fs.write", "hi", "hi"},
	} {
		if call(t, s, tt.method, args{"path": path, "content": tt.content}) != true {
			t.Fatal(tt.method)
		}
		if got := call(t, s, "fs.read", p); got != tt.want {
			t.Fatalf("after %s: got %q, want %q", tt.method, got, tt.want)
		}
	}
	if call(t, s, "fs.exists", p) != true {
		t.Fatal("file missing")
	}
	callError(t, s, "fs.write", p)
	call(t, s, "fs.mkdir", args{"path": filepath.Join(base, "sub", "deep")})
	call(t, s, "fs.write", args{"path": filepath.Join(base, "b.txt"), "content": "b"})
	if got := call(t, s, "fs.listdir", args{"path": base}).([]string); !slices.Equal(got, []string{"a.txt", "b.txt", "sub"}) {
		t.Fatalf("directory entries: %v", got)
	}
	if call(t, s, "fs.remove", p) != true || call(t, s, "fs.exists", p) != false {
		t.Fatal("file still exists after remove")
	}
}

func TestFSCwdAndAbs(t *testing.T) {
	t.Chdir(t.TempDir())
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	s := testService(t, "test", nil, nil)
	if got := call(t, s, "fs.cwd", nil); got != wd {
		t.Fatalf("cwd = %q, want %q", got, wd)
	}
	want := filepath.Join(wd, "music", "song.mp3")
	for _, path := range []string{want, "album/../music/song.mp3"} {
		if got := call(t, s, "fs.abs", args{"path": path}); got != want {
			t.Errorf("abs = %q, want %q", got, want)
		}
	}
	callError(t, s, "fs.abs", args{"path": ""})
}

func TestNewInitializesWriteRulesEagerly(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "cliamp")
	t.Setenv("CLIAMP_CONFIG_DIR", cfg)
	s := testService(t, "test", nil, nil)
	lock := ipc.DefaultSocketPath() + ".lock"
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	want, ok := canonicalExistingPath(cfg)
	if !ok || s.rules.configDir != want || s.rules.allows(lock) {
		t.Fatalf("unexpected rules for %s: %+v", cfg, s.rules)
	}
	for _, path := range []string{lock, fsDisallowedPath()} {
		if got := callError(t, s, "fs.mkdir", args{"path": path}); !strings.Contains(got, "mkdir not allowed") {
			t.Fatalf("unexpected mkdir error: %s", got)
		}
	}
}

func TestFSWriteAndAppendSafety(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "big.txt")
	big := strings.Repeat("a", maxFSWriteBytes+1)
	for _, appendMode := range []bool{false, true} {
		if err := writeFile(path, big, appendMode); err == nil || !strings.Contains(err.Error(), "limit") {
			t.Fatalf("oversized write, append %v: %v", appendMode, err)
		}
	}
	s := testService(t, "test", nil, nil)
	call(t, s, "fs.write", args{"path": path, "content": ""})
	if err := os.Truncate(path, maxFSWriteBytes-10); err != nil {
		t.Fatal(err)
	}
	if got := callError(t, s, "fs.append", args{"path": path, "content": "01234567890"}); !strings.Contains(got, "limit") {
		t.Fatalf("append: %s", got)
	}
	callError(t, s, "fs.read", args{"path": path})
	if runtime.GOOS == "windows" {
		return
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"fs.write", "fs.append"} {
		callError(t, s, method, args{"path": link, "content": "x"})
	}
	call(t, s, "fs.remove", args{"path": link})
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestReadRegular(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test")
	if err := os.WriteFile(path, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []int64{3, 4, 1<<63 - 1} {
		if got, err := ReadRegular(path, limit); err != nil || string(got) != "abc" {
			t.Fatalf("limit %d: got %q, %v", limit, got, err)
		}
	}
	for _, limit := range []int64{-1, 0, 2} {
		if got, err := ReadRegular(path, limit); err == nil || got != nil {
			t.Fatalf("limit %d: got %q, %v", limit, got, err)
		}
	}
	if _, err := ReadRegular(dir, 8); err == nil {
		t.Fatal("read a directory")
	}
}

func TestFSRejectsFIFO(t *testing.T) {
	mkfifo, err := exec.LookPath("mkfifo")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("requires mkfifo")
	}
	path := filepath.Join(t.TempDir(), "pipe")
	if out, err := exec.Command(mkfifo, path).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %s: %v", out, err)
	}
	if _, err := ReadRegular(path, 1); err == nil {
		t.Fatal("read a FIFO")
	}
	s := testService(t, "test", nil, nil)
	for _, method := range []string{"fs.read", "fs.write", "fs.append"} {
		callError(t, s, method, args{"path": path, "content": "x"})
	}
}
