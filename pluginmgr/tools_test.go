package pluginmgr

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/pluginservice"
	"github.com/bjarneo/cliamp/internal/plugintrust"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/plugin"
)

func TestFreshSDKProject(t *testing.T) {
	for _, lang := range []string{"go", "rust"} {
		t.Run(lang, func(t *testing.T) {
			if lang == "rust" && os.Getenv("CLIAMP_TEST_RUST") == "" {
				t.Skip("set CLIAMP_TEST_RUST after installing wasm32-unknown-unknown")
			}
			if lang == "rust" {
				t.Setenv("XDG_CACHE_HOME", t.TempDir()) // for the target directory
				cmd := exec.CommandContext(t.Context(), "cargo", "test", "--locked", "--manifest-path", "../sdk/rust/Cargo.toml", "--target-dir", t.TempDir())
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Errorf("tests of the SDK: %v\n%s", err, out)
				}
			}
			t.Chdir(t.TempDir())
			out := silenceOutput(t)
			if err := Scaffold("hello", lang); err != nil {
				t.Fatal(err)
			}
			if got, want := out.String(), "Created hello. To build it, run cliamp plugins build hello.\n"; got != want {
				t.Errorf("output = %q, want %q", got, want)
			}
			if err := os.Chmod("hello", 0o755); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat("hello")
			if err != nil {
				t.Fatal(err)
			}
			path, err := Build(t.Context(), "hello")
			if err != nil {
				t.Fatal(err)
			}
			if after, err := os.Stat("hello"); err != nil || after.Mode() != before.Mode() {
				t.Errorf("mode of the project directory after the build = %v (%v), want %v", after.Mode(), err, before.Mode())
			}
			if err := Test(t.Context(), path); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), `command.ping: "pong"`) {
				t.Fatalf("guest did not reply: %s", out)
			}
		})
	}
}

// The diagnostic host runs the first-party example, and it skips a callback that
// needs a refused host call.
func TestDiagnosticHost(t *testing.T) {
	out := silenceOutput(t)
	for _, tt := range []struct {
		id     string
		module []byte
		want   string
	}{
		{"now-playing", wasmtest.Example(t, "now-playing"), "app.quit: null in "},
		{"skip", wasmtest.Module(t, wasm.Manifest{ID: "skip", Commands: []string{"test"}}), "command.test: skipped: test is unavailable in the test host\n"},
	} {
		t.Run(tt.id, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tt.id+".wasm")
			if err := os.WriteFile(path, tt.module, 0o600); err != nil {
				t.Fatal(err)
			}
			out.Reset()
			if err := Test(t.Context(), path); err != nil || !strings.Contains(out.String(), tt.want) {
				t.Errorf("test = %v, output:\n%s\nwant %q", err, out, tt.want)
			}
		})
	}
}

// The files and the stored values live as long as the diagnostic host.
func TestDiagnosticHostKeepsData(t *testing.T) {
	silenceOutput(t)
	host := testHost()
	for _, tt := range []struct{ method, params, want string }{
		{"store.get", `{"key":"a"}`, "null"},
		{"store.keys", `{}`, "[]"},
		{"store.set", `{"key":"b","value":2}`, "true"},
		{"store.set", `{"key":"a","value":{"n":1}}`, "true"},
		{"store.get", `{"key":"a"}`, `{"n":1}`},
		{"store.keys", `{}`, `["a","b"]`},
		{"store.delete", `{"key":"a"}`, "true"},
		{"store.keys", `{}`, `["b"]`},
		{"store.clear", `{}`, "true"},
		{"store.get", `{"key":"b"}`, "null"},
		{"fs.exists", `{"path":"x"}`, "false"},
		{"fs.read", `{"path":"x"}`, "open x: file does not exist"},
		{"fs.write", `{"path":"x","content":"one"}`, "true"},
		{"fs.append", `{"path":"x","content":" two"}`, "true"},
		{"fs.read", `{"path":"x"}`, `"one two"`},
		{"fs.remove", `{"path":"x"}`, "true"},
		{"fs.exists", `{"path":"x"}`, "false"},
		{"timer.every", `{"id":"t","seconds":1}`, "true"},
		{"http.get", `{"url":"https://example.org"}`, "http.get is unavailable in the test host"},
	} {
		value, err := host(t.Context(), tt.method, json.RawMessage(tt.params))
		got, _ := json.Marshal(value)
		if err != nil {
			got = []byte(err.Error())
		}
		if string(got) != tt.want {
			t.Errorf("%s %s = %s, want %s", tt.method, tt.params, got, tt.want)
		}
	}
}

// The builds of a Rust project share 1 target directory, so cargo compiles only
// the changed crates. A script stands for cargo. It prints cached when it finds
// the files of an earlier build.
func TestRustBuildKeepsTargetDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands for cargo")
	}
	home := withTempHome(t)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	out := silenceOutput(t)
	bin := t.TempDir()
	module := filepath.Join(bin, "module.wasm")
	if err := os.WriteFile(module, wasmtest.Reactor(t), 0o600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
while [ "$1" != --target-dir ]; do shift; done
release=$2/wasm32-unknown-unknown/release
[ -e "$2/crates" ] && echo cached
mkdir -p "$release" && : > "$2/crates" && cp "$TEST_MODULE" "$release/$TEST_CRATE.wasm"
`
	if err := os.WriteFile(filepath.Join(bin, "cargo"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_MODULE", module)

	first, second := filepath.Join(home, "a", "[p]"), filepath.Join(home, "b", "[p]")
	for _, dir := range []string{first, second} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string]string{"Cargo.toml": "", "plugin.json": `{"abi":1,"id":"p"}`} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tt := range []struct {
		name, dir, crate string
		cached           bool
	}{
		{"first build", first, "guest", false},
		{"next build", first, "guest", true},
		{"renamed crate", first, "other", true},
		{"project with the same name", second, "guest", false},
	} {
		t.Setenv("TEST_CRATE", tt.crate)
		out.Reset()
		if _, err := Build(t.Context(), tt.dir); err != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
		if cached := strings.Contains(out.String(), "cached\n"); cached != tt.cached {
			t.Errorf("%s: cargo found the earlier files: %v, want %v", tt.name, cached, tt.cached)
		}
	}

	// A cache directory that does not work costs only the cached crates.
	t.Setenv("XDG_CACHE_HOME", module)
	if runtime.GOOS == "linux" {
		if _, err := Build(t.Context(), first); err != nil {
			t.Errorf("build without a cache directory: %v", err)
		}
	}
}

func TestLocalPluginLifecycle(t *testing.T) {
	home := withTempHome(t)
	out := silenceOutput(t)
	path := filepath.Join(home, "localtest.wasm")
	md := wasm.Manifest{ID: "localtest", Version: "1", Commands: []string{"ping"}, Permissions: []string{"credentials"}, Fields: []wasm.Field{{Key: "url", Label: "Server"}, {Key: "password", Secret: true}}}
	write := func() {
		t.Helper()
		if err := os.WriteFile(path, wasmtest.Module(t, md), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	previous := input
	defer func() { input = previous }()
	input = strings.NewReader("n\n")
	if err := Install(path, false); err == nil {
		t.Fatal("installation accepted after a decline")
	}
	if warning, prompt := strings.Index(out.String(), "at your own risk"), strings.Index(out.String(), "[y/N]"); warning < 0 || warning >= prompt {
		t.Fatalf("notice must precede approval: %s", out)
	}
	out.Reset()
	if err := Install(path, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "at your own risk") || !strings.Contains(out.String(), "cliamp setup plugins.localtest") {
		t.Fatalf("install guidance: %s", out)
	}
	input = strings.NewReader("https://example.org\nprivate-value\n")
	if err := Setup(t.Context(), md.ID); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Plugins[md.ID]["url"] != "https://example.org" || cfg.Plugins[md.ID]["password"] != "" {
		t.Fatal("setup did not separate credentials from config")
	}
	m, err := plugin.New(cfg.Plugins, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	md.Version = "2"
	write()
	if err := Update(md.ID, false, true); err != nil {
		t.Fatal(err)
	}
	if err := m.Reload(t.Context(), md.ID); err != nil {
		t.Fatal(err)
	}
	md.Permissions = append(md.Permissions, "fs")
	write()
	if err := Update(md.ID, false, true); err != nil {
		t.Fatal(err)
	}
	if err := m.Reload(t.Context(), md.ID); err == nil {
		t.Fatal("changed permissions require a restart")
	}
	if out, err := m.EmitCommand(t.Context(), md.ID, "ping", nil); err != nil || out != "pong" {
		t.Fatalf("previous instance unavailable: %s %v", out, err)
	}
	if err := Manage("disable", md.ID); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load()
	if err != nil || cfg.Plugins[md.ID]["enabled"] != "false" {
		t.Fatal("plugin remains enabled")
	}
}

// setup reads 1 line of the piped input for each field. The last line needs no
// line break. When a line is missing, setup saves nothing.
func TestSetupReadsPipedInput(t *testing.T) {
	md := wasm.Manifest{ID: "p", Permissions: []string{"credentials"}, Fields: []wasm.Field{{Key: "url"}, {Key: "password", Secret: true}, {Key: "user"}}}
	for _, tt := range []struct {
		name, input, url, user string
		password               bool
		wantErr                string
	}{
		{"all lines", "https://example.org\nsecret\nguest\n", "https://example.org", "guest", true, ""},
		{"no last line break", "https://example.org\nsecret\nguest", "https://example.org", "guest", true, ""},
		{"CRLF", "https://example.org\r\nsecret\r\nguest\r\n", "https://example.org", "guest", true, ""},
		{"blank line", "https://example.org\n\nguest", "https://example.org", "guest", false, ""},
		{"missing line", "https://example.org\nsecret\n", "", "", false, "before the field user"},
		{"no input", "", "", "", false, "before the field url"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			withTempHome(t)
			silenceOutput(t)
			dir, err := appdir.PluginDir()
			if err != nil {
				t.Fatal(err)
			}
			wasmtest.Install(t, dir, md)
			setInput(t, tt.input)
			if err := Setup(t.Context(), "p"); tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("Setup = %v, want %q", err, tt.wantErr)
			}
			cfg, err := config.Load()
			if err != nil {
				t.Fatal(err)
			}
			saved, err := pluginservice.CredentialFields("p")
			if err != nil {
				t.Fatal(err)
			}
			if p := cfg.Plugins["p"]; p["url"] != tt.url || p["user"] != tt.user || saved["password"] != tt.password {
				t.Errorf("saved %v and password %v, want url %q, user %q and password %v", p, saved, tt.url, tt.user, tt.password)
			}
		})
	}
}

// writeModules writes 1 module for each ID to dir and returns their paths.
func writeModules(t *testing.T, dir, version string, ids ...string) (paths []string) {
	t.Helper()
	for _, id := range ids {
		path := filepath.Join(dir, id+".wasm")
		if err := os.WriteFile(path, wasmtest.Module(t, wasm.Manifest{ID: id, Version: version}), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	return paths
}

// No command shows the error of a file read for an unknown ID, for a plugin
// without log lines or for a manual copy.
func TestMessagesForPluginStates(t *testing.T) {
	home := withTempHome(t)
	out := silenceOutput(t)
	unknown := func(when string) {
		t.Helper()
		for name, err := range map[string]error{
			"check": Manage("check", "nosuch"), "info": Manage("info", "nosuch"), "permissions": Manage("permissions", "nosuch"),
			"enable": Manage("enable", "nosuch"), "disable": Manage("disable", "nosuch"), "logs": Manage("logs", "nosuch"),
			"update": Update("nosuch", false, true), "setup": Setup(t.Context(), "nosuch"),
			"trust": Trust("nosuch", true), "remove": Remove("nosuch"),
		} {
			if err == nil || err.Error() != `plugin "nosuch" is not installed` {
				t.Errorf("%s of an unknown ID %s = %v", name, when, err)
			}
		}
	}
	unknown("without a plugin directory")
	if err := Update("", true, true); err != nil || out.String() != "No plugins installed.\n" {
		t.Errorf("update --all without a plugin directory = %v, output %q", err, out)
	}

	if err := Install(writeModules(t, home, "1", "p")[0], true); err != nil {
		t.Fatal(err)
	}
	unknown("with a plugin directory")

	configDir := filepath.Join(home, ".config", "cliamp")
	logs := func(id string) string {
		t.Helper()
		out.Reset()
		if err := Manage("logs", id); err != nil {
			t.Errorf("logs %s: %v", id, err)
		}
		return out.String()
	}
	if got := logs("p"); got != "No log entries.\n" {
		t.Errorf("logs without a log file = %q", got)
	}
	for name, lines := range map[string]string{"plugins.log.1": "[removed] info: old\n", "plugins.log": "[removed] info: hello [p]\n"} {
		if err := os.WriteFile(filepath.Join(configDir, name), []byte(lines), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := logs("p"); got != "No log entries.\n" {
		t.Errorf("logs of a plugin without lines = %q", got)
	}
	if got := logs("removed"); got != "[removed] info: old\n[removed] info: hello [p]\n" {
		t.Errorf("logs of a removed plugin = %q", got)
	}

	writeModules(t, filepath.Join(configDir, "plugins"), "1", "manual")
	if err := Update("manual", false, true); err == nil || !strings.Contains(err.Error(), "no install source") || !strings.Contains(err.Error(), "cliamp plugins trust manual") {
		t.Errorf("update of a manual copy = %v, want the step for it", err)
	}
	out.Reset()
	if err := Update("", true, true); err != nil || !strings.Contains(out.String(), "p is up to date") || !strings.Contains(out.String(), "Skipped: no install source is recorded for manual") {
		t.Errorf("update --all with a manual copy = %v, output %q", err, out)
	}
}

// The switch of a plugin stays in config.toml after a removal, so the list, the
// install and the enable command show the state.
func TestStateOfDisabledPlugin(t *testing.T) {
	home := withTempHome(t)
	out := silenceOutput(t)
	paths := writeModules(t, home, "1", "global", "off", "on")
	for _, path := range paths {
		if err := Install(path, true); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Contains(out.String(), "disabled") {
		t.Errorf("install of enabled plugins: %s", out)
	}
	configPath := filepath.Join(home, ".config", "cliamp", "config.toml")
	if err := os.WriteFile(configPath, []byte("[plugins]\ndisabled = [\"global\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantOutput := func(want string, err error) {
		t.Helper()
		if err != nil || !strings.HasSuffix(out.String(), want+"\n") {
			t.Errorf("output = %q (%v), want %q at the end", out, err, want)
		}
		out.Reset()
	}
	wantList := func(want string) {
		t.Helper()
		var got []string
		for line := range strings.Lines(out.String()) {
			if f := strings.Fields(line); len(f) > 4 && f[3] == "trusted" {
				got = append(got, f[0]+"="+f[4])
			}
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("list shows %q, want %q:\n%s", s, want, out)
		}
		out.Reset()
	}

	wantOutput("off is disabled at the next start of cliamp.", Manage("disable", "off"))
	if err := List(); err != nil {
		t.Error(err)
	}
	wantList("global=no off=no on=yes")
	if err := Remove("off"); err != nil {
		t.Fatal(err)
	}
	wantOutput("off is disabled. To enable it, run cliamp plugins enable off.", Install(paths[1], true))
	wantOutput("off is enabled at the next start of cliamp.", Manage("enable", "off"))
	wantOutput("global is disabled. To enable it, remove it from disabled in [plugins] of config.toml.", Manage("enable", "global"))

	// The list also helps when config.toml does not load.
	if err := os.Remove(configPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(configPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := List(); err == nil {
		t.Error("list returned no error for a config.toml that does not load")
	}
	wantList("global=unknown off=unknown on=unknown")
}

// check takes a file or the ID of an installed plugin. A project directory with
// the name of the plugin is no file.
func TestCheckTakesFileOrID(t *testing.T) {
	home := withTempHome(t)
	out := silenceOutput(t)
	if err := Install(writeModules(t, home, "installed", "p")[0], true); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	file := writeModules(t, t.TempDir(), "file", "p")[0]
	module, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	check := func(name, arg, want string) {
		t.Helper()
		out.Reset()
		if err := Manage("check", arg); err != nil || !strings.Contains(out.String(), `"version": "`+want+`"`) {
			t.Errorf("%s: check %s = %v, output %q, want version %q", name, arg, err, out, want)
		}
	}
	check("ID", "p", "installed")
	if err := os.Mkdir("p", 0o700); err != nil {
		t.Fatal(err)
	}
	check("ID with a project directory", "p", "installed")
	if err := os.Remove("p"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("p", module, 0o600); err != nil {
		t.Fatal(err)
	}
	check("file without an extension", "p", "file")
	check("file", file, "file")

	// cliamp does not load an installed file whose name is not its ID.
	if err := os.Rename(filepath.Join(home, ".config", "cliamp", "plugins", "p.wasm"), filepath.Join(home, ".config", "cliamp", "plugins", "q.wasm")); err != nil {
		t.Fatal(err)
	}
	if err := Manage("check", "q"); err == nil || !strings.Contains(err.Error(), `manifest ID "p" does not match "q"`) {
		t.Errorf("check of a renamed plugin = %v, want an error", err)
	}
}

// update asks nothing when the file is the same. For a new build, the prompt
// shows both versions and marks the permissions that the last approval lacks.
func TestUpdateShowsWhatChanged(t *testing.T) {
	home := withTempHome(t)
	out := silenceOutput(t)
	path := filepath.Join(home, "p.wasm")
	installed := filepath.Join(home, ".config", "cliamp", "plugins", "p.wasm")
	write := func(version string, permissions ...string) {
		t.Helper()
		if err := os.WriteFile(path, wasmtest.Module(t, wasm.Manifest{ID: "p", Version: version, Permissions: permissions}), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("1.0.0", "ui")
	if err := Install(path, true); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out.String(), "\nIf cliamp runs, restart it to load the plugin.\n") {
		t.Errorf("install names no step for a running cliamp:\n%s", out)
	}

	setInput(t, "")
	out.Reset()
	if err := Update("p", false, false); err != nil || out.String() != "p is up to date. Version: 1.0.0\n" {
		t.Errorf("update of an unchanged plugin = %v, output %q", err, out)
	}

	// The source did not change, but the installed file did.
	if err := os.WriteFile(installed, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := Update("p", false, true); err != nil || strings.Contains(out.String(), "up to date") {
		t.Errorf("update of a changed file = %v, output %q", err, out)
	}
	if data, err := os.ReadFile(installed); err != nil || string(data) == "changed" {
		t.Errorf("update kept the changed file (%v)", err)
	}

	// The version is text of the plugin. It must not add a line to the prompt.
	write("1.1.0\nDeclared permissions: none", "ui", "exec", "fs")
	setInput(t, "y\n")
	out.Reset()
	if err := Update("p", false, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Version: 1.0.0 → 1.1.0", "\nDeclared permissions: ui, exec, fs\n", "\nNew since your last approval: exec, fs\n", "cliamp plugins reload p\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("prompt lacks %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out.String(), "\nDeclared permissions:"); n != 1 {
		t.Errorf("prompt has %d lines with permissions:\n%s", n, out)
	}

	// The last approval can have no permissions.
	write("1.2.0")
	if err := Update("p", false, true); err != nil {
		t.Fatal(err)
	}
	write("1.3.0", "fs")
	out.Reset()
	if err := Update("p", false, true); err != nil || !strings.Contains(out.String(), "\nNew since your last approval: fs\n") {
		t.Errorf("update with a first permission = %v, output %q", err, out)
	}
}

// A check names a new version, asks nothing and keeps the installed file.
func TestCheckUpdates(t *testing.T) {
	home := withTempHome(t)
	out := silenceOutput(t)
	for _, path := range writeModules(t, home, "1", "a", "b") {
		if err := Install(path, true); err != nil {
			t.Fatal(err)
		}
	}
	installed := filepath.Join(home, ".config", "cliamp", "plugins", "b.wasm")
	before, err := os.ReadFile(installed)
	if err != nil {
		t.Fatal(err)
	}
	writeModules(t, home, "2", "b")
	setInput(t, "")

	const update = "b has an update. Version: 1 → 2. To install it, run: cliamp plugins update b\n"
	for _, tt := range []struct {
		id   string
		all  bool
		want string
	}{
		{"", true, "a is up to date. Version: 1\n" + update},
		{"b", false, update},
	} {
		out.Reset()
		if err := CheckUpdates(tt.id, tt.all); err != nil || out.String() != tt.want {
			t.Errorf("CheckUpdates(%q, %v) = %v, output %q, want %q", tt.id, tt.all, err, out, tt.want)
		}
	}
	if after, err := os.ReadFile(installed); err != nil || !slices.Equal(after, before) {
		t.Errorf("the check changed the installed plugin (%v)", err)
	}

	// A plugin without an approval still has the file of its source.
	if err := plugintrust.Revoke(filepath.Dir(installed), "a"); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	want := "a is up to date, but it is not trusted. To approve it, run: cliamp plugins trust a\n"
	if err := CheckUpdates("a", false); err != nil || out.String() != want {
		t.Errorf("CheckUpdates of a plugin without approval = %v, output %q, want %q", err, out, want)
	}
}

// Each prompt of update --all takes 1 line of the piped input and leaves the
// rest for the next plugin.
func TestUpdateAllReadsOneAnswerForEachPlugin(t *testing.T) {
	home := withTempHome(t)
	silenceOutput(t)
	for _, path := range writeModules(t, home, "1", "a", "b", "c") {
		if err := Install(path, true); err != nil {
			t.Fatal(err)
		}
	}
	writeModules(t, home, "2", "a", "b", "c")
	setInput(t, "y\nn\nyes")

	err := Update("", true, false)
	if err == nil || !strings.Contains(err.Error(), "b: plugin installation not approved") || strings.Contains(err.Error(), "\n") {
		t.Fatalf("Update() error = %v, want only the refusal of b", err)
	}
	plugins, err := scanPlugins(filepath.Join(home, ".config", "cliamp", "plugins"), plugintrust.Manifest{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range plugins {
		got = append(got, p.id+" "+p.Version)
	}
	if want := []string{"a 2", "b 1", "c 2"}; !slices.Equal(got, want) {
		t.Fatalf("installed versions = %q, want %q", got, want)
	}
}
