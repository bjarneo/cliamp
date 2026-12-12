package pluginmgr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/plugin"
)

func TestLocalPluginLifecycle(t *testing.T) {
	home := withTempHome(t)
	silenceOutput(t)
	path := filepath.Join(home, "localtest.wasm")
	md := wasm.Manifest{ID: "localtest", Version: "1", Commands: []string{"ping"}, Permissions: []string{"credentials"}, Fields: []wasm.Field{{Key: "url", Label: "Server"}, {Key: "password", Secret: true}}}
	write := func() {
		t.Helper()
		if err := os.WriteFile(path, wasmtest.Module(t, md), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	if err := Install(path, true); err != nil {
		t.Fatal(err)
	}
	previous := input
	defer func() { input = previous }()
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
