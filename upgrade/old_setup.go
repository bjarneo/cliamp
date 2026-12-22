package upgrade

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/termtext"
)

const (
	guideURL = "https://github.com/" + repo + "/blob/main/docs/upgrading-to-v3.md"

	// oldProviders are the config sections of the providers that are plugins
	// since cliamp 3. youtube and yt are other names of ytmusic.
	oldProviders = "audiobookshelf|bandcamp|lyrion|mixcloud|netease|qobuz|soundcloud|telegram|tidal|yandex|ytmusic|youtube|yt"
)

var oldSection = regexp.MustCompile(`(?mi)^[ \t]*\[(` + oldProviders + `)\]`)

// oldSetupHint names the provider sections and the Lua plugins of cliamp 2 that
// no installed plugin replaces. It is empty when there are none.
func oldSetupHint() string {
	dir, err := appdir.PluginDir()
	if err != nil {
		return ""
	}
	var sections, plugins []string
	add := func(list *[]string, name, id string) {
		if _, err := os.Stat(filepath.Join(dir, id+".wasm")); err != nil && !slices.Contains(*list, name) {
			*list = append(*list, name)
		}
	}

	configPath, _ := config.Path()
	data, _ := os.ReadFile(configPath)
	for _, m := range oldSection.FindAllStringSubmatch(string(data), -1) {
		id := strings.ToLower(m[1])
		if id == "youtube" || id == "yt" {
			id = "ytmusic"
		}
		// cliamp 2 did not use a section with enabled = false.
		if settings, _ := config.LoadRawSection(id); !strings.EqualFold(settings["enabled"], "false") {
			add(&sections, "["+m[1]+"]", id)
		}
	}
	for _, pattern := range []string{"*.lua", "*/init.lua"} {
		files, _ := fs.Glob(os.DirFS(dir), pattern)
		for _, file := range files {
			id := strings.TrimSuffix(strings.TrimSuffix(file, "/init.lua"), ".lua")
			add(&plugins, id, id)
		}
	}

	var hint strings.Builder
	if len(sections) > 0 {
		fmt.Fprintf(&hint, "  Sections in config.toml: %s\n", strings.Join(sections, ", "))
	}
	if len(plugins) > 0 {
		fmt.Fprintf(&hint, "  Lua plugins: %s\n", termtext.Clean(strings.Join(plugins, ", ")))
	}
	if hint.Len() == 0 {
		return ""
	}
	return "cliamp 3 does not use these parts of your cliamp 2 setup:\n" + hint.String() + "To replace them, see " + guideURL + "\n"
}
