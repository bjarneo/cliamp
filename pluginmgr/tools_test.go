package pluginmgr

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/config"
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
			t.Chdir(t.TempDir())
			out := silenceOutput(t)
			if err := Scaffold("hello", lang); err != nil {
				t.Fatal(err)
			}
			path, err := Build(t.Context(), "hello")
			if err != nil {
				t.Fatal(err)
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
	plugins, err := scanPlugins(filepath.Join(home, ".config", "cliamp", "plugins"))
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
