package model

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/plugin"
)

// newKeyTestPlugin loads a plugin that reports the key it was given. The
// manager reserves the core keys, as main.go does.
func newKeyTestPlugin(t *testing.T, key string) (*plugin.Manager, <-chan string) {
	t.Helper()
	configDir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", configDir)
	pluginDir := filepath.Join(configDir, "plugins")
	wasmtest.Install(t, pluginDir, wasm.Manifest{ID: "key-spy", Permissions: []string{"keymap"}, Keys: map[string]string{strings.ToLower(key): "spy"}})
	mgr, err := plugin.New(nil, nil, ReservedKeys())
	if err != nil {
		t.Fatalf("loading plugins: %v", err)
	}
	t.Cleanup(mgr.Close)

	pressed := make(chan string, 4)
	ctx := t.Context()
	mgr.SetUIProvider(plugin.UIProvider{
		ShowMessage: func(text string, _ time.Duration) {
			select {
			case pressed <- text:
			case <-ctx.Done():
			}
		},
	})
	return mgr, pressed
}

// The full-screen visualizer is where a plugin visualizer is actually
// watched, so the plugin's own keys have to keep working there.
func TestFullVisualizerForwardsUnhandledKeysToPlugins(t *testing.T) {
	// Bare letters are not plugin keys: lowercase belongs to the core and
	// uppercase to providers (#547). Use a key a plugin can own.
	mgr, pressed := newKeyTestPlugin(t, "alt+h")
	m := Model{pluginMgr: mgr}

	m.handleFullVisualizerKey(tea.KeyPressMsg{Code: 'h', Mod: tea.ModAlt})

	select {
	case <-pressed:
	case <-time.After(2 * time.Second):
		t.Fatal("the plugin never saw the key")
	}
}

// The core owns F and ctrl+r, so a plugin bind of either is refused and the
// key handlers have nothing to forward.
func TestPluginsCannotBindCoreKeys(t *testing.T) {
	for _, key := range []string{"F", "ctrl+r"} {
		t.Run(key, func(t *testing.T) {
			mgr, _ := newKeyTestPlugin(t, key)
			if got := mgr.KeyBindings(); len(got) != 0 {
				t.Fatalf("KeyBindings = %+v, want the bind refused", got)
			}
		})
	}
}
