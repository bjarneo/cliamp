package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/plugintrust"
	"github.com/bjarneo/cliamp/internal/wasm"
)

// errDisabled marks an installed plugin that config.toml turns off.
var errDisabled = errors.New("plugin is disabled")

// StartHint names the step that starts the installed plugin id. It is empty
// when the plugin runs or is not installed.
func (m *Manager) StartHint(id string) string {
	if m == nil || !wasm.ID.MatchString(id) {
		return ""
	}
	switch err := m.unloaded[id]; {
	case err == nil:
		return m.restartHint(id)
	case errors.Is(err, errDisabled) && m.settings[id]["enabled"] == "false":
		return fmt.Sprintf("%s is disabled. Run `cliamp plugins enable %[1]s`. Then restart cliamp.", id)
	case errors.Is(err, errDisabled):
		return fmt.Sprintf("%s is disabled. Remove it from `disabled` in [plugins] of config.toml. Then restart cliamp.", id)
	case errors.Is(err, plugintrust.ErrUntrusted):
		return fmt.Sprintf("%s is not trusted. Run `cliamp plugins trust %[1]s`. Then restart cliamp.", id)
	case errors.Is(err, plugintrust.ErrHashMismatch):
		return fmt.Sprintf("%s changed since approval. Run `cliamp plugins trust %[1]s`. Then restart cliamp.", id)
	default:
		return fmt.Sprintf("%s did not start: %v", id, err)
	}
}

// restartHint reports a plugin file that is newer than the start of cliamp.
func (m *Manager) restartHint(id string) string {
	if slices.ContainsFunc(m.plugins, func(p *guest) bool { return p.ID == id }) {
		return ""
	}
	dir, err := appdir.PluginDir()
	if err != nil {
		return ""
	}
	if info, err := os.Lstat(filepath.Join(dir, id+".wasm")); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return id + " is installed. Restart cliamp to use it."
}
