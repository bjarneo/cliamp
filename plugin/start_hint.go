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
// when the plugin runs or is not installed. A command comes first, because a
// narrow terminal cuts the end of the text.
func (m *Manager) StartHint(id string) string {
	if m == nil || !wasm.ID.MatchString(id) {
		return ""
	}
	switch err := m.unloaded[id]; {
	case err == nil:
		return m.restartHint(id)
	case errors.Is(err, errDisabled) && m.settings[id]["enabled"] == "false":
		return fmt.Sprintf("Run `cliamp plugins enable %s`. Then restart cliamp. %[1]s is disabled.", id)
	case errors.Is(err, errDisabled):
		return fmt.Sprintf("%s is disabled. Remove it from `disabled` in [plugins] of config.toml. Then restart cliamp.", id)
	case errors.Is(err, plugintrust.ErrUntrusted):
		return fmt.Sprintf("Run `cliamp plugins trust %s`. Then restart cliamp. %[1]s is not trusted.", id)
	case errors.Is(err, plugintrust.ErrHashMismatch):
		return fmt.Sprintf("Run `cliamp plugins trust %s`. Then restart cliamp. %[1]s changed since approval.", id)
	default:
		return fmt.Sprintf("%s did not start: %v", id, err)
	}
}

// MissingError reports a track whose plugin does not run. Reason fits in a
// status line. Step is what the user does next.
type MissingError struct{ Reason, Step string }

func (e *MissingError) Error() string { return e.Reason + ". " + e.Step }

// TrackError returns the error of a track of the plugin id that has no
// resolver.
func (m *Manager) TrackError(id string) error {
	name := fmt.Sprintf("plugin %q", id)
	known, ok := FindProviderPlugin(id)
	if ok {
		name = known.Name
	}
	hint := m.StartHint(id)
	switch {
	case hint != "":
		return &MissingError{Reason: name + " does not run", Step: hint}
	case m != nil && m.runs(id):
		return fmt.Errorf("%s does not play this track", name)
	case ok:
		return &MissingError{Reason: name + " is not installed", Step: known.InstallHint()}
	default:
		return &MissingError{Reason: name + " is not installed", Step: "Install the " + name + " to play this track."}
	}
}

func (m *Manager) runs(id string) bool {
	return slices.ContainsFunc(m.plugins, func(p *guest) bool { return p.ID == id })
}

// restartHint reports a plugin file that is newer than the start of cliamp.
func (m *Manager) restartHint(id string) string {
	if m.runs(id) {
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
