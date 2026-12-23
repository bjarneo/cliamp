package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/pluginservice"
	"github.com/bjarneo/cliamp/internal/plugintrust"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/plugin"
)

func setupGuest(t *testing.T, md wasm.Manifest) (*setupModel, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", home)
	wasmtest.Install(t, filepath.Join(home, "plugins"), md)
	m := newSetupModel()
	m.canLaunch = true
	if err := m.openTarget(md.ID); err != nil {
		t.Fatal(err)
	}
	return m, home
}

func TestSetupPluginProvider(t *testing.T) {
	m, dir := setupGuest(t, wasm.Manifest{ID: "demo", Name: "Demo library", Provider: &wasm.Provider{Views: []wasm.View{{ID: "video", Name: "Videos"}}}, Permissions: []string{"provider", "credentials"},
		Fields: []wasm.Field{{Key: "url", Label: "Server URL"}, {Key: "token", Label: "Token", Secret: true}, {Key: "quality", Label: "Quality"}},
		Setup:  wasm.Setup{Intro: "Connect a library.", Shortcut: "Q", Fields: map[string]wasm.FieldHint{"url": {Required: true, Help: "Enter your server URL."}, "token": {Required: true}, "quality": {Default: "low", Choices: []string{"low", "high"}}}}})
	spec := m.provs[m.pidx]
	if spec.category != catProviderPlugins || spec.canStart(m.cfg) || !strings.Contains(ansi.Strip(m.View().Content), "Enter your server URL.") {
		t.Fatalf("new provider: %s", m.View().Content)
	}
	m.submitForm()
	if m.formErrKey != "url" {
		t.Fatal("missing URL accepted")
	}
	t.Setenv("DEMO_SERVER", "https://example.org/")
	m.handlePaste("$DEMO_SERVER")
	m.submitForm()
	if m.formErrKey != "token" {
		t.Fatalf("missing token: %v", m.formErr)
	}
	m.handlePaste("secret-value")
	m.handleKey(keyPress(tea.KeyTab, ""))
	m.handleKey(keyPress(tea.KeyRight, ""))
	m.handleKey(keyPress(tea.KeyEnter, ""))
	if m.stage != stageResult || !m.canOpenProvider() {
		t.Fatalf("save: %v %v", m.saveFailed, m.formErr)
	}
	data, err := os.ReadFile(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "secret-value") || !strings.Contains(string(data), "$DEMO_SERVER") || m.cfg.Plugins["demo"]["quality"] != "high" {
		t.Fatal("bad config or secret in config file")
	}
	m.handleKey(keyPress('d', "d"))
	if m.cfg.Provider != "demo" {
		t.Fatal("startup did not change")
	}
	m.handleKey(keyPress(tea.KeyEnter, ""))
	m.handleKey(keyPress('Q', "Q"))
	if m.stage != stageForm || m.values["url"] != "$DEMO_SERVER" || m.values["token"] != "" {
		t.Fatal("bad prefill")
	}
	m.handleKey(keyPress(tea.KeyTab, ""))
	m.handleKey(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if text := ansi.Strip(m.View().Content); strings.Contains(text, "secret-value") || !strings.Contains(text, "Saved") {
		t.Fatal("stored token should be present but never displayed")
	}
	m.submitForm()
	svc := pluginservice.New("demo", nil, nil, nil)
	defer svc.Close()
	value, err := svc.Call(t.Context(), "credentials.get", []byte(`{"key":"token"}`))
	if err != nil || value != "secret-value" {
		t.Fatal("blank secret overwrote the saved one")
	}
	m.handleKey(keyPress('p', "p"))
	if !m.launch {
		t.Fatal("p did not open the saved provider")
	}
	m.openStartup()
	if !hasSetupOption(m, "video") || !hasSetupOption(m, "demo") {
		t.Fatal("expected both provider views in startup")
	}
}

func hasSetupOption(m *setupModel, id string) bool {
	for _, opt := range m.startupProviderOptions() {
		if opt.key == id {
			return true
		}
	}
	return false
}

func TestSetupPluginWithoutFields(t *testing.T) {
	m, _ := setupGuest(t, wasm.Manifest{ID: "prism", Name: "Prism", Visualizer: true})
	if m.stage != stageResult || m.canOpenProvider() || !strings.Contains(m.View().Content, "No settings required") {
		t.Fatal("missing fieldless plugin guidance")
	}
	m.handleKey(keyPress('d', "d"))
	if m.cfg.Provider == "prism" || hasSetupOption(m, "prism") {
		t.Fatal("visualizer presented as a provider")
	}
	m.handleKey(keyPress(tea.KeyEnter, ""))
	m.handleKey(keyPress('x', "x"))
	m.handleKey(keyPress('y', "y"))
	if m.cfg.Plugins["prism"]["enabled"] != "false" {
		t.Fatal("plugin not disabled")
	}
	m.handleKey(keyPress(tea.KeyEnter, ""))
	m.handleKey(keyPress('y', "y"))
	if m.cfg.Plugins["prism"]["enabled"] != "true" {
		t.Fatal("plugin not enabled")
	}
	m.openAppearance()
	if m.appearance.visModes[len(m.appearance.visModes)-1] != "Prism" {
		t.Fatal("installed visualizer missing from Appearance")
	}
}

// A provider plugin with a sign-in is not ready before the user signs in. It
// can already be the startup source, because the player asks for the sign-in.
func TestSetupPluginSignIn(t *testing.T) {
	m, dir := setupGuest(t, wasm.Manifest{ID: "demo", Name: "Demo library", Provider: &wasm.Provider{Features: []string{"auth"}}, Permissions: []string{"provider", "credentials"},
		Fields: []wasm.Field{{Key: "client_secret", Label: "Secret", Secret: true}, {Key: "cookies_from", Label: "Browser"}},
		Setup:  wasm.Setup{Next: "Open Demo library and press Enter to sign in."}})
	svc := pluginservice.New("demo", nil, nil, nil)
	defer svc.Close()
	for _, tt := range []struct {
		name       string
		credential string // the plugin saves it
		config     string
		want       string
		configured int
	}{
		{"new", "", "", "Not signed in", 0},
		{"secret of the form", "client_secret", "", "Not signed in", 0},
		{"cookies of a browser", "", "[plugins.demo]\ncookies_from = \"firefox\"\n", "Ready", 1},
		{"after the sign-in", "account", "", "Ready", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.credential != "" {
				if _, err := svc.Call(t.Context(), "credentials.set", []byte(`{"key":"`+tt.credential+`","value":"x"}`)); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(tt.config), 0o600); err != nil {
				t.Fatal(err)
			}
			m = newSetupModel()
			m.w, m.h = 80, 24
			for i, entry := range m.menuEntries {
				if entry.id == "demo" {
					m.menuCursor = i
				}
			}
			spec := m.provs[m.menuEntries[m.menuCursor].provIdx]
			if got := spec.status(m.cfg); got != tt.want || m.configuredProviderCount() != tt.configured {
				t.Errorf("status = %q with %d configured, want %q with %d", got, m.configuredProviderCount(), tt.want, tt.configured)
			}
			view := ansi.Strip(m.View().Content)
			signIn := tt.configured == 0
			for _, text := range []string{"○ Not signed in", "Sign in", "Open Demo library and press Enter", "● Ready to play"} {
				if strings.Contains(view, text) != signIn {
					t.Errorf("%q on the screen = %v, want %v:\n%s", text, !signIn, signIn, view)
				}
			}
			if !spec.canStart(m.cfg) || !hasSetupOption(m, "demo") {
				t.Error("the plugin cannot be the startup source")
			}
		})
	}
}

func TestSetupPluginRejectsChangedFile(t *testing.T) {
	m, dir := setupGuest(t, wasm.Manifest{ID: "change", Fields: []wasm.Field{{Key: "label", Label: "Original label"}}})
	m.handlePaste("new value")
	if err := os.WriteFile(filepath.Join(dir, "plugins", "change.wasm"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	m.submitForm()
	if m.saveFailed == nil {
		t.Fatal("saved after replacement")
	}
	if cfg, err := config.Load(); err != nil || cfg.Plugins["change"]["label"] != "" {
		t.Fatal("unexpected config write")
	}
	m = newSetupModel()
	if err := m.openTarget("change"); err != nil {
		t.Fatal(err)
	}
	if m.stage != stageResult || m.resultErr == nil || !strings.Contains(m.resultErr.Error(), "cliamp plugins trust change") {
		t.Fatal("changed module presented its form")
	}
}

func TestProviderSetupDistributions(t *testing.T) {
	root := os.Getenv("CLIAMP_TEST_PROVIDER_ROOT")
	if root == "" {
		t.Skip("set CLIAMP_TEST_PROVIDER_ROOT to the parent directory of the provider checkouts")
	}
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	files, err := filepath.Glob(filepath.Join(root, "provider-*", "*.wasm"))
	if err != nil || len(files) != 12 {
		t.Fatalf("expected 12 provider files: %v %v", files, err)
	}
	for _, path := range files {
		installSetupDistribution(t, dir, path)
	}
	m := newSetupModel()
	m.canLaunch = true
	for _, path := range files {
		id := strings.TrimSuffix(filepath.Base(path), ".wasm")
		t.Run(id, func(t *testing.T) {
			if err := m.openTarget(id); err != nil {
				t.Fatal(err)
			}
			spec := m.provs[m.pidx]
			if spec.plugin == nil || len(spec.fields) == 0 || len(spec.fields) != len(spec.plugin.Setup.Fields) || m.stage != stageForm {
				t.Fatalf("missing plugin form for %s", id)
			}
			for _, size := range [][2]int{{40, 10}, {80, 24}, {120, 42}} {
				m.w, m.h = size[0], size[1]
				for i, f := range spec.fields {
					m.fcursor = i
					content := ansi.Strip(m.View().Content)
					if !strings.Contains(content, f.label) {
						t.Fatalf("field %s missing from %dx%d: %s", f.label, m.w, m.h, content)
					}
				}
			}
			for _, f := range spec.fields {
				if !f.required {
					continue
				}
				v := "demo"
				switch f.key {
				case "url":
					v = "https://server.example"
				case "api_id":
					v = "123"
				}
				m.values[f.key] = v
			}
			if id == "audiobookshelf" {
				m.values["token"] = "test"
			}
			m.submitForm()
			if !m.canOpenProvider() {
				t.Fatalf("%s: %v %v", id, m.formErr, m.saveFailed)
			}
		})
	}
}

func installSetupDistribution(t *testing.T, dir, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pluginDir := filepath.Join(dir, "plugins")
	if err := os.MkdirAll(pluginDir, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(pluginDir, filepath.Base(path))
	if err := os.WriteFile(target, data, 0600); err != nil {
		t.Fatal(err)
	}
	md, ok := wasm.ApprovedManifest(data)
	if !ok {
		t.Fatal("missing manifest")
	}
	if err := plugintrust.ApproveHash(pluginDir, md.ID, target, plugintrust.Hash(data), md.Permissions); err != nil {
		t.Fatal(err)
	}
}

// The wizard names the install command of a provider plugin that the user does
// not have, as a target and in the menu filter.
func TestSetupNamesTheInstallCommand(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	for target, id := range map[string]string{
		"tidal": "tidal", "plugins.qobuz": "qobuz", "yt": "ytmusic", "youtube": "ytmusic", "abs": "audiobookshelf",
	} {
		err := newSetupModel().openTarget(target)
		if err == nil || !strings.Contains(err.Error(), "`cliamp plugins install cliamp/provider-"+id+"`") {
			t.Errorf("openTarget(%q) = %v", target, err)
		}
	}
	for _, size := range [][2]int{{120, 40}, {80, 24}, {60, 24}, {60, 16}, {40, 14}} {
		for filter, id := range map[string]string{"tidal": "tidal", "YouTube": "ytmusic", "plugin": "audiobookshelf", "radio station": ""} {
			m := newSetupModel()
			m.w, m.h = size[0], size[1]
			m.handleKey(keyPress('/', "/"))
			m.handlePaste(filter)
			view := ansi.Strip(m.View().Content)
			if got := strings.Contains(view, "cliamp plugins install") && strings.Contains(view, "cliamp/provider-"+id); got != (id != "") {
				t.Errorf("%v: filter %q names the command = %v:\n%s", size, filter, got, view)
			}
		}
	}
	m := newSetupModel()
	m.w, m.h = 80, 24
	if err := m.openTarget("plugins"); err != nil {
		t.Fatal(err)
	}
	for _, p := range plugin.ProviderPlugins {
		if view := ansi.Strip(m.View().Content); !strings.Contains(view, p.ID) {
			t.Errorf("the plugins target does not name %q:\n%s", p.ID, view)
		}
	}
	m.handleKey(keyPress(tea.KeyEscape, ""))
	if m.menuFiltering || len(m.visibleMenuEntries()) != len(m.menuEntries) {
		t.Error("Esc does not show the full menu")
	}
}

// The plugin directory can hold a plugin that cliamp cannot read. The wizard
// then shows the error and not an install command.
func TestSetupKeepsThePluginError(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{ID: "tidal", Provider: &wasm.Provider{}, Permissions: []string{"provider"}})
	if err := os.WriteFile(filepath.Join(dir, "plugins", ".trust.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newSetupModel()
	if m.pluginErr == nil {
		t.Fatal("no error for a damaged approval file")
	}
	if err := m.openTarget("tidal"); err != m.pluginErr {
		t.Errorf("openTarget = %v, want %v", err, m.pluginErr)
	}
	if err := m.openTarget("plugins"); err != nil || m.menuFiltering {
		t.Errorf("the plugins target hides the error: %v, filter %v", err, m.menuFiltering)
	}
	for _, size := range [][2]int{{120, 40}, {80, 24}, {40, 14}} {
		m := newSetupModel()
		m.w, m.h = size[0], size[1]
		m.handleKey(keyPress(tea.KeyDown, ""))
		if view := ansi.Strip(m.View().Content); !strings.Contains(view, "✗ ") {
			t.Errorf("%v: a key hides the error:\n%s", size, view)
		}
		m.handleKey(keyPress('/', "/"))
		m.handlePaste("tidal")
		if view := ansi.Strip(m.View().Content); strings.Contains(view, "To install it") || !strings.Contains(view, "delete") {
			t.Errorf("%v: the filter does not show the error:\n%s", size, view)
		}
	}
}

// Each name of an installed plugin finds it. cliamp does not read the manifest of
// a file without approval, and the wizard then names the trust command.
func TestSetupFindsAPluginWithoutApproval(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	for _, id := range []string{"ytmusic", "audiobookshelf"} {
		wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{ID: id, Provider: &wasm.Provider{}, Permissions: []string{"provider"}})
	}
	m := newSetupModel()
	if err := m.openTarget("plugins.yt"); err != nil || m.provs[m.pidx].key != "ytmusic" {
		t.Errorf("openTarget(plugins.yt) of an approved plugin = %v", err)
	}
	if err := os.Remove(plugintrust.ManifestPath(filepath.Join(dir, "plugins"))); err != nil {
		t.Fatal(err)
	}
	for target, id := range map[string]string{
		"ytmusic": "ytmusic", "yt": "ytmusic", "youtube": "ytmusic", "plugins.yt": "ytmusic", "audiobookshelf": "audiobookshelf", "abs": "audiobookshelf",
	} {
		m := newSetupModel()
		if err := m.openTarget(target); err != nil || m.resultErr == nil || !strings.HasSuffix(m.resultErr.Error(), "Run cliamp plugins trust "+id) {
			t.Errorf("openTarget(%q) = %v and shows %v", target, err, m.resultErr)
		}
	}
	for filter, id := range map[string]string{
		"ytmusic": "ytmusic", "youtube": "ytmusic", "YouTube Music": "ytmusic", "Audiobookshelf": "audiobookshelf", "abs": "audiobookshelf",
	} {
		m := newSetupModel()
		m.handleKey(keyPress('/', "/"))
		m.handlePaste(filter)
		if !slices.ContainsFunc(m.visibleMenuEntries(), func(e menuEntry) bool { return e.id == id }) {
			t.Errorf("the filter %q does not find %s", filter, id)
		}
	}
}
