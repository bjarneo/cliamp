package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/internal/plugintrust"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
)

// Each installed plugin that does not run has a hint with the step that
// starts it.
func TestStartHint(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	plugins := filepath.Join(dir, "plugins")
	for _, id := range []string{"runs", "off", "listed", "changed", "refused"} {
		wasmtest.Install(t, plugins, wasm.Manifest{ID: id, Permissions: []string{"ui"}})
	}
	write := func(id string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(plugins, id+".wasm"), []byte("other module"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("changed")
	write("unapproved")
	trust, err := plugintrust.Load(plugins)
	if err != nil {
		t.Fatal(err)
	}
	trust.Permissions["refused"] = nil
	if err := plugintrust.Save(plugins, trust); err != nil {
		t.Fatal(err)
	}

	m, err := New(map[string]map[string]string{"": {"disabled": "other, listed"}, "off": {"enabled": "false"}}, nil, nil)
	t.Cleanup(m.Close)
	if err == nil || m.PluginCount() != 1 {
		t.Fatalf("count %d: %v", m.PluginCount(), err)
	}
	write("later")

	for _, tc := range []struct {
		id   string
		want []string // empty when the plugin needs no step
	}{
		{"runs", nil},
		{"missing", nil},
		{"../plugins/off", nil},
		{"off", []string{"off is disabled", "`cliamp plugins enable off`"}},
		{"listed", []string{"listed is disabled", "`disabled` in [plugins]"}},
		{"unapproved", []string{"unapproved is not trusted", "`cliamp plugins trust unapproved`"}},
		{"changed", []string{"changed since approval", "`cliamp plugins trust changed`"}},
		{"refused", []string{"refused did not start", "permissions do not match"}},
		{"later", []string{"later is installed", "Restart cliamp"}},
	} {
		got := m.StartHint(tc.id)
		if (got == "") != (len(tc.want) == 0) {
			t.Errorf("StartHint(%s) = %q, want %q", tc.id, got, tc.want)
		}
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("StartHint(%s) = %q, want %q", tc.id, got, want)
			}
		}
	}

	if got := (*Manager)(nil).StartHint("off"); got != "" {
		t.Errorf("StartHint without a manager = %q, want none", got)
	}
}

// A trust manifest that does not load stops each plugin.
func TestStartHintForBrokenTrustManifest(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	plugins := filepath.Join(dir, "plugins")
	if err := os.Mkdir(plugins, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"one.wasm": "module", ".trust.json": "{"} {
		if err := os.WriteFile(filepath.Join(plugins, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m, err := New(nil, nil, nil)
	t.Cleanup(m.Close)
	if err == nil {
		t.Fatal("a broken trust manifest loaded")
	}
	if got := m.StartHint("one"); !strings.Contains(got, "one did not start") || !strings.Contains(got, "trust manifest") {
		t.Errorf("StartHint(one) = %q, want the manifest error", got)
	}
}
