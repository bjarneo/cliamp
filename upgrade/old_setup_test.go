package upgrade

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeSetup writes config and an empty file for each name to a new config
// directory. Without config, there is no config.toml.
func writeSetup(t *testing.T, config string, plugins ...string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	files := map[string]string{}
	if config != "" {
		files["config.toml"] = config
	}
	for _, name := range plugins {
		files[filepath.Join("plugins", filepath.FromSlash(name))] = ""
	}
	for name, data := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOldSetupHint(t *testing.T) {
	for _, tt := range []struct {
		name, config string
		plugins      []string
		sections     string
		lua          string
	}{
		{name: "no setup"},
		{name: "cliamp 3 setup", config: "theme = \"nord\"\n# [qobuz]\n[spotify]\n[plugins.lyrion]\nurl = \"http://nas\"\n", plugins: []string{"lyrion.wasm"}},
		{name: "old sections", config: "[lyrion]\nurl = \"http://nas\"\n\n [Qobuz]\r\n[yt]\n[lyrion]\n", sections: "[lyrion], [Qobuz], [yt]"},
		{name: "replaced sections", config: "[tidal]\n[yt]\ncookies_from = \"firefox\"\n[youtube]\n[ytmusic]\n", plugins: []string{"tidal.wasm", "ytmusic.wasm"}},
		{name: "disabled section", config: "[tidal]\nenabled = false\n[qobuz]\nenabled = true\n", sections: "[qobuz]"},
		{name: "Lua plugins", plugins: []string{"lastfm.lua", "webhook/init.lua", "webhook/util.lua", "auto-eq.lua", "auto-eq.wasm"}, lua: "lastfm, webhook"},
		{name: "both", config: "[bandcamp]\n", plugins: []string{"lastfm.lua"}, sections: "[bandcamp]", lua: "lastfm"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			writeSetup(t, tt.config, tt.plugins...)
			want := ""
			if tt.sections != "" {
				want += "  Sections in config.toml: " + tt.sections + "\n"
			}
			if tt.lua != "" {
				want += "  Lua plugins: " + tt.lua + "\n"
			}
			if want != "" {
				want = "cliamp 3 does not use these parts of your cliamp 2 setup:\n" + want + "To replace them, see " + guideURL + "\n"
			}
			if got := oldSetupHint(); got != want {
				t.Errorf("hint:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// The guide has a search for the same sections.
func TestOldProvidersMatchGuide(t *testing.T) {
	guide, err := os.ReadFile(filepath.Join("..", "docs", "upgrading-to-v3.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(guide), "("+oldProviders+")") {
		t.Errorf("docs/upgrading-to-v3.md does not search for %s", oldProviders)
	}
}

func TestRunNamesOldSetup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"tag_name":"v3.2.0"}`)
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)
	writeSetup(t, "[qobuz]\n", "tidal.wasm", ".tidal.source")

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	stdout := os.Stdout
	os.Stdout = w
	err = Run("v3.2.0", false)
	os.Stdout = stdout
	w.Close()
	out, readErr := io.ReadAll(r)
	if err != nil || readErr != nil {
		t.Fatal(err, readErr)
	}
	want := "Already up to date (v3.2.0)\n" + oldSetupHint() + "To update your plugins, run: cliamp plugins update --all\n"
	if string(out) != want || !strings.Contains(want, "[qobuz]") {
		t.Errorf("output = %q, want %q", out, want)
	}
}

// The hint needs a plugin that cliamp plugins update can update.
func TestPluginUpdateHint(t *testing.T) {
	for _, tt := range []struct {
		name  string
		files []string
		want  bool
	}{
		{"no plugins", nil, false},
		{"installed plugin", []string{"tidal.wasm", ".tidal.source"}, true},
		{"copied plugin", []string{"tidal.wasm", ".qobuz.source"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			writeSetup(t, "", tt.files...)
			if got := pluginUpdateHint(); (got != "") != tt.want {
				t.Errorf("hint = %q, want one = %v", got, tt.want)
			}
		})
	}
}
