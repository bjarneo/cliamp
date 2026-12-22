package pluginmgr

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/pluginservice"
	"github.com/bjarneo/cliamp/internal/plugintrust"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/plugin"
)

// SetupPlugin describes the exact installation that supplied a setup form.
type SetupPlugin struct {
	wasm.Manifest
	Issue  error
	Saved  map[string]bool
	digest string
}

// SetupPlugins includes disabled plugins. A rejected file contributes its ID
// and recovery instructions only. Discovery never starts a guest.
func SetupPlugins() ([]*SetupPlugin, error) {
	dir, err := appdir.PluginDir()
	if err != nil {
		return nil, err
	}
	files, err := plugin.Discover(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	trust, err := plugintrust.Load(dir)
	if err != nil {
		return nil, manifestError(dir, err)
	}
	var out []*SetupPlugin
	for _, f := range files {
		p, err := setupPlugin(dir, f.Name, trust)
		if err != nil {
			p = &SetupPlugin{Manifest: wasm.Manifest{ID: f.Name, Name: f.Name}, Issue: err}
		}
		out = append(out, p)
	}
	return out, nil
}

func setupPlugin(dir, id string, trust plugintrust.Manifest) (*SetupPlugin, error) {
	data, err := pluginservice.ReadRegular(filepath.Join(dir, id+".wasm"), wasm.MaxFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil, notInstalled(id)
	}
	if err != nil {
		return nil, err
	}
	if err = plugintrust.VerifyBytes(trust, id, data); err != nil {
		return nil, fmt.Errorf("%w. Run cliamp plugins trust %s", err, id)
	}
	m, ok := wasm.ApprovedManifest(data)
	if !ok {
		m, err = wasm.Inspect(data, id)
		if err != nil {
			return nil, err
		}
	}
	if m.ID != id || !slices.Equal(trust.Permissions[id], m.Permissions) {
		return nil, errors.New("plugin approval does not match")
	}
	p := &SetupPlugin{Manifest: m, digest: trust.Plugins[id]}
	p.Name = printable(p.Name)
	p.Description = printable(p.Description)
	for j, f := range p.Fields {
		if f.Key == "enabled" {
			return nil, errors.New("enabled is reserved for the plugin switch")
		}
		p.Fields[j].Label = printable(f.Label)
		if p.Fields[j].Label == "" {
			p.Fields[j].Label = f.Key
		}
	}
	if err := p.refreshSaved(); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *SetupPlugin) refreshSaved() error {
	if !slices.Contains(p.Permissions, "credentials") {
		return nil
	}
	saved, err := pluginservice.CredentialFields(p.ID)
	if err != nil {
		return err
	}
	p.Saved = saved
	return nil
}

func (p *SetupPlugin) GloballyDisabled(cfg config.Config) bool { return globallyDisabled(cfg, p.ID) }

// globallyDisabled reports whether the disabled list in [plugins] names the
// plugin. This list takes precedence over the switch of the plugin.
func globallyDisabled(cfg config.Config, plugin string) bool {
	for id := range strings.SplitSeq(cfg.Plugins[""]["disabled"], ",") {
		if strings.TrimSpace(id) == plugin {
			return true
		}
	}
	return false
}

// disabledHint names the step that enables a plugin. It is empty when the
// plugin is enabled.
func disabledHint(cfg config.Config, id string) string {
	switch {
	case globallyDisabled(cfg, id):
		return fmt.Sprintf("%s is disabled. To enable it, remove it from disabled in [plugins] of config.toml.", id)
	case cfg.Plugins[id]["enabled"] == "false":
		return fmt.Sprintf("%s is disabled. To enable it, run cliamp plugins enable %[1]s.", id)
	}
	return ""
}

func (p *SetupPlugin) Enabled(cfg config.Config) bool {
	return p.Issue == nil && !p.GloballyDisabled(cfg) && cfg.Plugins[p.ID]["enabled"] != "false"
}

// Check returns the first field that needs attention. Config secrets can be
// environment references. Leave the original reference intact on a blank edit.
func (p *SetupPlugin) Check(values map[string]string, saved map[string]bool) (string, error) {
	present := func(k string) bool {
		return saved[k] || strings.TrimSpace(values[k]) != "" || p.Setup.Fields[k].Default != ""
	}
	for _, f := range p.Fields {
		h := p.Setup.Fields[f.Key]
		if (h.Required || h.RequiredUnless != "" && !present(h.RequiredUnless)) && !present(f.Key) {
			return f.Key, fmt.Errorf("%s is required", f.Label)
		}
		if v := values[f.Key]; v != "" && len(h.Choices) > 0 && !slices.Contains(h.Choices, v) {
			return f.Key, fmt.Errorf("%s: choose %s", f.Label, strings.Join(h.Choices, ", "))
		}
		if v := values[f.Key]; v != "" && (h.Min != nil || h.Max != nil) {
			n, err := strconv.Atoi(v)
			if err != nil {
				return f.Key, fmt.Errorf("%s must be a whole number", f.Label)
			}
			if h.Min != nil && n < *h.Min {
				return f.Key, fmt.Errorf("%s must be at least %d", f.Label, *h.Min)
			}
			if h.Max != nil && n > *h.Max {
				return f.Key, fmt.Errorf("%s must be at most %d", f.Label, *h.Max)
			}
		}
	}
	return "", nil
}

func (p *SetupPlugin) Ready(cfg config.Config) bool {
	if !p.Enabled(cfg) {
		return false
	}
	_, err := p.Check(cfg.Plugins[p.ID], p.Saved)
	return err == nil
}

// SignedIn reports whether p has an account to use, or asks for none. A
// sign-in in the player saves its token in the credential store, beside the
// secret fields of the form. cookies_from takes the account of a browser.
func (p *SetupPlugin) SignedIn(cfg config.Config) bool {
	if p.Provider == nil || !slices.Contains(p.Provider.Features, "auth") || cfg.Plugins[p.ID]["cookies_from"] != "" {
		return true
	}
	for key, saved := range p.Saved {
		if saved && !slices.ContainsFunc(p.Fields, func(f wasm.Field) bool { return f.Key == key }) {
			return true
		}
	}
	return false
}

func (p *SetupPlugin) Verify() error {
	if p.Issue != nil {
		return p.Issue
	}
	dir, err := appdir.PluginDir()
	if err != nil {
		return err
	}
	trust, err := plugintrust.Load(dir)
	if err != nil {
		return err
	}
	if p.digest == "" || p.digest != trust.Plugins[p.ID] || !slices.Equal(trust.Permissions[p.ID], p.Permissions) {
		return errors.New("plugin changed. Reopen setup")
	}
	data, err := pluginservice.ReadRegular(filepath.Join(dir, p.ID+".wasm"), wasm.MaxFile)
	if err != nil {
		return err
	}
	return plugintrust.VerifyBytes(trust, p.ID, data)
}

// Save accepts only declared fields. Omitted inputs keep their values. Empty
// ordinary inputs clear a setting. Empty secrets always keep their values.
func (p *SetupPlugin) Save(values map[string]string) error {
	if err := p.Verify(); err != nil {
		return err
	}
	var kv []config.KeyValue
	var owned []string
	secrets := map[string]string{}
	for _, field := range p.Fields {
		value, ok := values[field.Key]
		if !ok || field.Secret && value == "" {
			continue
		}
		owned = append(owned, field.Key)
		if field.Secret {
			secrets[field.Key] = value
		} else if value != "" {
			kv = append(kv, config.KeyValue{Key: field.Key, Value: config.QuoteString(value)})
		}
	}
	if err := pluginservice.SetCredentialFields(p.ID, secrets); err != nil {
		return err
	}
	if len(owned) > 0 {
		if err := config.SaveSection("plugins."+p.ID, kv, owned); err != nil {
			return err
		}
	}
	return p.refreshSaved()
}
