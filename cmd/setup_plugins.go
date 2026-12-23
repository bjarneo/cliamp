package cmd

import (
	"fmt"
	"slices"
	"strings"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/fuzzy"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/pluginmgr"
)

// Keep the native menu order. A module with multiple views has one account
// form, but each of its views can be a startup source.
func setupProviders() ([]providerSpec, error) {
	specs := providers()
	installed, err := pluginmgr.SetupPlugins()
	if err != nil {
		return specs, err
	}
	shortcuts := map[string]bool{"G": true}
	for _, spec := range specs {
		shortcuts[spec.shortcut] = true
	}
	for _, isProvider := range []bool{true, false} {
		for _, p := range installed {
			if (p.Provider != nil) != isProvider {
				continue
			}
			spec := pluginSpec(p)
			if shortcuts[spec.shortcut] {
				spec.shortcut = ""
			}
			shortcuts[spec.shortcut] = true
			specs = append(specs, spec)
		}
	}
	return specs, nil
}

// findProviderPlugin returns the provider plugin that the setup target names.
func findProviderPlugin(target string) (plugin.ProviderPlugin, bool) {
	if target == "abs" {
		target = "audiobookshelf"
	}
	return plugin.FindProviderPlugin(strings.TrimPrefix(target, "plugins."))
}

// missingPluginRows tells how to install the provider plugins that the menu
// filter finds. It has no rows when each of them is installed.
func (m *setupModel) missingPluginRows(width int) []string {
	query := fuzzy.Fold(strings.TrimSpace(m.menuFilter))
	if query == "" {
		return nil
	}
	var found []plugin.ProviderPlugin
	var ids []string
	for _, p := range plugin.ProviderPlugins {
		words := p.ID + " " + p.Name + " " + strings.Join(p.Views, " ") + " " + catProviderPlugins.label()
		installed := slices.ContainsFunc(m.provs, func(s providerSpec) bool { return s.plugin != nil && s.key == p.ID })
		if !installed && strings.Contains(fuzzy.Fold(words), query) {
			found, ids = append(found, p), append(ids, p.ID)
		}
	}
	if len(found) == 0 {
		return nil
	}
	if m.pluginErr != nil {
		// The wizard cannot know which plugins are installed.
		return wrapPlain(m.styles.err, m.pluginErr.Error(), width)
	}
	command := found[0].InstallCommand()
	if len(command) > width {
		// A wrap at the width can break the name of the repository.
		command = strings.Replace(command, " cliamp/", "\ncliamp/", 1)
	}
	rows := wrapPlain(m.styles.text, found[0].Name+" is a plugin. To install it, run:", width)
	rows = append(rows, wrapPlain(m.styles.textBold, command, width)...)
	if len(ids) > 1 {
		rows = append(rows, wrapPlain(m.styles.text, "Other matches: "+strings.Join(ids[1:], ", ")+".", width)...)
	}
	return rows
}

func pluginSpec(p *pluginmgr.SetupPlugin) providerSpec {
	spec := providerSpec{key: p.ID, section: "plugins." + p.ID, name: p.Name, category: catPlugins, plugin: p, configured: p.Ready, canDisable: p.Issue == nil, shortcut: p.Setup.Shortcut, summaryLine: p.Description, needs: p.Setup.Needs, nextStep: p.Setup.Next}
	if p.ID == "audiobookshelf" {
		spec.aliases = []string{"abs"}
	}
	if p.Issue != nil {
		spec.summaryLine = p.Issue.Error()
		// The manifest of this file does not count, so take the known names.
		if known, ok := plugin.FindProviderPlugin(p.ID); ok && known.ID == p.ID {
			spec.name, spec.aliases = known.Name, append(spec.aliases, known.Views...)
		}
		return spec
	}
	if p.Provider != nil {
		spec.category = catProviderPlugins
		for _, view := range p.Provider.Views {
			spec.aliases = append(spec.aliases, view.ID)
		}
		if spec.nextStep == "" {
			spec.nextStep = "Open this source with cliamp --provider " + p.ID + "."
		}
	} else if spec.nextStep == "" {
		switch {
		case p.Visualizer:
			spec.nextStep = "Select " + p.Name + " in Appearance & Theme. Press v in the player to cycle visualizers."
		case len(p.Commands) > 0:
			spec.nextStep = "With cliamp running, try cliamp plugins call " + p.ID + " " + p.Commands[0] + "."
		default:
			spec.nextStep = "Start cliamp to use the plugin."
		}
	}
	if spec.summaryLine == "" {
		spec.summaryLine = "Installed plugin: " + p.ID
	}
	if p.Setup.Intro != "" {
		spec.intro = []string{p.Setup.Intro}
	} else {
		spec.intro = []string{spec.summaryLine}
	}
	for _, f := range p.Fields {
		h := p.Setup.Fields[f.Key]
		spec.fields = append(spec.fields, fieldSpec{key: f.Key, label: f.Label, secret: f.Secret, required: h.Required, help: h.Help, defaultV: h.Default, choices: h.Choices})
	}
	spec.statusDetails = func(config.Config, map[string]string) []string {
		return nonEmptyLines(kvLine("Plugin", p.ID), kvLine("Version", p.Version), kvLine("Commands", strings.Join(p.Commands, ", ")))
	}
	return spec
}

func (s providerSpec) isProvider() bool { return s.plugin == nil || s.plugin.Provider != nil }
func (s providerSpec) isDefault(key string) bool {
	return s.isProvider() && (strings.EqualFold(key, s.key) || s.plugin != nil && slices.Contains(s.aliases, key))
}
func (s providerSpec) canStart(cfg config.Config) bool {
	return s.isProvider() && s.configured != nil && s.configured(cfg)
}

// isReady reports whether s needs nothing more before it plays. A plugin that
// waits for its sign-in can start, because the player asks for the sign-in.
func (s providerSpec) isReady(cfg config.Config) bool {
	return s.configured != nil && s.configured(cfg) && (s.plugin == nil || s.plugin.SignedIn(cfg))
}
func (s providerSpec) toggleAction(cfg config.Config) string {
	if !s.canDisable {
		return ""
	}
	if p := s.plugin; p != nil {
		if p.GloballyDisabled(cfg) {
			return ""
		}
		if !p.Enabled(cfg) {
			return "enable"
		}
		return "disable"
	}
	if s.canStart(cfg) {
		return "disable"
	}
	return ""
}

func (s providerSpec) status(cfg config.Config) string {
	if p := s.plugin; p != nil {
		switch {
		case p.Issue != nil:
			return "Unavailable"
		case !p.Enabled(cfg):
			return "Disabled"
		case !p.Ready(cfg):
			return "Needs setup"
		case !p.SignedIn(cfg):
			return "Not signed in"
		case p.Provider == nil:
			return "Enabled"
		default:
			return "Ready"
		}
	}
	if s.canStart(cfg) {
		return "Configured"
	}
	return "Not set"
}

// Load ordinary values without expanding environment references. Saved secrets
// are represented by presence alone, including on the reveal shortcut.
func (m *setupModel) startPlugin(spec providerSpec) bool {
	p := spec.plugin
	if p.Issue != nil {
		m.resultErr = p.Issue
		m.stage = stageResult
		return true
	}
	if p.GloballyDisabled(m.cfg) {
		m.resultErr = fmt.Errorf("remove %s from disabled in [plugins] to enable this plugin", p.ID)
		m.stage = stageResult
		return true
	}
	if !p.Enabled(m.cfg) {
		m.stage = stageDisableConfirm
		return true
	}
	if len(spec.fields) == 0 {
		m.resultText = "No settings required."
		m.stage = stageResult
		return true
	}
	raw := m.rawCache[spec.section]
	for i := range spec.fields {
		f := &spec.fields[i]
		if f.secret {
			f.savedSecret = p.Saved[f.key] || m.cfg.Plugins[p.ID][f.key] != ""
			continue
		}
		m.values[f.key] = raw[f.key]
		m.prefilled[f.key] = raw[f.key]
	}
	return false
}

func (m *setupModel) checkPluginFields(spec providerSpec, values map[string]string) bool {
	saved := map[string]bool{}
	for _, f := range spec.fields {
		saved[f.key] = f.savedSecret
	}
	key, err := spec.plugin.Check(envResolved(values), saved)
	if err == nil {
		return true
	}
	for i, idx := range m.visible {
		if spec.fields[idx].key == key {
			m.fcursor = i
			break
		}
	}
	m.formErr = err
	m.formErrKey = key
	m.stage = stageForm
	return false
}
