//go:build linux

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// buildPlugin builds the Go plugin in pkg with the normal Go environment,
// then packages it with `cliamp plugins package`. It returns the path of the
// packaged module, which is named after the plugin ID.
func buildPlugin(t *testing.T, e *env, pkg string) string {
	t.Helper()
	dir := filepath.Join(e.root, "build", filepath.Base(pkg))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"plugin.json", "setup.json"} {
		if _, err := os.Stat(filepath.Join(moduleRoot, pkg, name)); err == nil {
			copyFile(t, filepath.Join(moduleRoot, pkg, name), filepath.Join(dir, name))
		}
	}
	module := filepath.Join(dir, "module.wasm")
	cmd := exec.Command("go", "build", "-trimpath", "-buildmode=c-shared", "-ldflags=-s -w", "-o", module, "./"+pkg)
	cmd.Dir = moduleRoot
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v: %s", pkg, err, out)
	}
	out := strings.TrimSpace(e.ok("plugins", "package", module, filepath.Join(dir, "plugin.json")))
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("plugins package printed %q: %v", out, err)
	}
	return out
}

// TestWasmPlugins installs a bundled plugin and a test plugin, and checks
// events, commands, control calls, reload and removal.
func TestWasmPlugins(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	e := newEnv(t)
	lib := fx.library
	nowPlaying := buildPlugin(t, e, "plugins/now-playing")
	testPlugin := buildPlugin(t, e, "e2e/testdata/e2eplug")

	t.Log("install with --yes approves the plugins")
	e.ok("plugins", "install", nowPlaying, "--yes")
	e.ok("plugins", "install", testPlugin, "--yes")
	r := e.fails("plugins", "install", testPlugin, "--yes")
	if !strings.Contains(r.stderr, "already exists") {
		t.Errorf("a second install:\n%s", r)
	}
	list := e.ok("plugins", "list")
	for _, id := range []string{"now-playing", "e2e"} {
		if !strings.Contains(list, id) {
			t.Fatalf("plugins list lacks %s:\n%s", id, list)
		}
	}
	if out := e.ok("plugins", "check", nowPlaying); !strings.Contains(out, "now-playing") {
		t.Errorf("plugins check:\n%s", out)
	}

	statusFile := filepath.Join(e.tmp, "now-playing.txt")
	e.writeConfig("[plugins.now-playing]\npath = \"" + statusFile + "\"\n")
	readStatus := func() (string, bool) {
		b, err := os.ReadFile(statusFile)
		return string(b), err == nil
	}

	t.Log("the now-playing plugin writes the title of each track")
	p := e.startDaemon("--auto-play", lib[0].path, lib[1].path)
	waitFor(t, 15*time.Second, "the first title in the status file", func() (bool, string) {
		got, _ := readStatus()
		return got == lib[0].title, got
	})
	e.ok("next")
	waitFor(t, 10*time.Second, "the second title in the status file", func() (bool, string) {
		got, _ := readStatus()
		return got == lib[1].title, got
	})
	e.ok("stop")
	waitFor(t, 10*time.Second, "an empty status file after stop", func() (bool, string) {
		got, ok := readStatus()
		return ok && got == "", got
	})

	t.Log("plugin commands run in the player")
	if out := e.ok("plugins", "commands"); !strings.Contains(out, "e2e ping") || !strings.Contains(out, "e2e toggle") || !strings.Contains(out, "e2e call") {
		t.Fatalf("plugins commands:\n%s", out)
	}
	if out := e.ok("plugins", "call", "e2e", "ping", "a", "b"); strings.TrimSpace(out) != "pong a b" {
		t.Fatalf("plugins call e2e ping a b = %q", out)
	}
	e.fails("plugins", "call", "e2e", "missing")
	e.fails("plugins", "call", "nobody", "ping")
	e.ok("play")
	e.waitState("playing", func(s state) bool { return s.Player.State == "playing" })
	e.ok("plugins", "call", "e2e", "toggle")
	e.waitState("paused by the plugin", func(s state) bool { return s.Player.State == "paused" })
	e.ok("plugins", "reload")
	if out := e.ok("plugins", "call", "e2e", "ping", "again"); strings.TrimSpace(out) != "pong again" {
		t.Fatalf("ping after reload = %q", out)
	}

	t.Log("a plugin calls the protocol methods as ipc.<method> and library.<method>")
	if out := e.ok("plugins", "call", "e2e", "call", "ipc.player.volume", `{"db":-7}`); !strings.Contains(out, `"volume":-7`) {
		t.Fatalf("ipc.player.volume from a plugin = %q, want the new state", out)
	}
	if v := e.state().Settings.Volume; v != -7 {
		t.Fatalf("volume after ipc.player.volume from a plugin = %v, want -7", v)
	}
	if out := e.ok("plugins", "call", "e2e", "call", "library.provider.list", `{}`); !strings.Contains(out, `"key":"local"`) {
		t.Fatalf("library.provider.list from a plugin = %q", out)
	}
	for _, tc := range []struct {
		method, params, want string
	}{
		// A method of the other group is refused.
		{"ipc.provider.list", `{}`, "not available to plugins"},
		// The registry checks the params, as for a socket client.
		{"ipc.player.volume", `{"db":"loud"}`, "db"},
		// Headless mode refuses the appearance methods for a plugin too.
		{"ipc.theme.set", `{"name":"nord"}`, "headless mode has no theme or visualizer"},
	} {
		if r := e.fails("plugins", "call", "e2e", "call", tc.method, tc.params); !strings.Contains(r.stderr, tc.want) {
			t.Errorf("%s %s from a plugin, want %q:\n%s", tc.method, tc.params, tc.want, r)
		}
	}
	e.ok("volume", "0")

	t.Log("app.quit removes the status file")
	e.ok("play")
	waitFor(t, 10*time.Second, "a title after play", func() (bool, string) {
		got, _ := readStatus()
		return got != "", got
	})
	if code := p.stop(syscall.SIGTERM); code != 0 {
		t.Fatalf("exit status = %d", code)
	}
	if _, ok := readStatus(); ok {
		t.Fatal("the status file remains after quit")
	}

	t.Log("remove uninstalls a plugin")
	e.ok("plugins", "remove", "e2e")
	if list := e.ok("plugins", "list"); strings.Contains(list, "e2e ") || strings.Contains(list, "e2e\n") {
		t.Fatalf("plugins list after remove:\n%s", list)
	}
	if _, err := os.Stat(filepath.Join(e.config, "plugins", "e2e.wasm")); err == nil {
		t.Fatal("e2e.wasm remains after remove")
	}
}
