package plugin

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
)

// The docs and the website list the same provider plugins as the hints. A new
// provider plugin needs a row in each list.
func TestProviderPluginsMatchTheDocs(t *testing.T) {
	var want []string
	for _, p := range ProviderPlugins {
		want = append(want, p.ID+" "+p.Name)
	}
	for _, tt := range []struct {
		file string
		row  *regexp.Regexp // captures the name and the ID
	}{
		{filepath.Join("..", "docs", "providers.md"),
			regexp.MustCompile("(?m)^\\| \\[([^\\]]+)\\]\\([a-z-]+\\.md\\) \\| `([a-z]+)` \\| \\[cliamp/provider-")},
		{filepath.Join("..", "site", "src", "data", "providers.ts"),
			regexp.MustCompile(`\{ name: '([^']+)', id: '([^']+)'`)},
	} {
		data, err := os.ReadFile(tt.file)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range tt.row.FindAllStringSubmatch(string(data), -1) {
			got = append(got, m[2]+" "+m[1])
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s lists %q, want %q", tt.file, got, want)
		}
	}
}

func TestFindProviderPlugin(t *testing.T) {
	for id, want := range map[string]string{
		"tidal": "Tidal", "yt": "YouTube Music", "youtube": "YouTube Music", "ytmusic": "YouTube Music",
		"spotify": "", "": "",
	} {
		if p, ok := FindProviderPlugin(id); p.Name != want || ok != (want != "") {
			t.Errorf("FindProviderPlugin(%q) = %q, %v, want %q", id, p.Name, ok, want)
		}
	}
}

// The playlist package keeps its own list of the legacy prefixes.
func TestLegacyPrefixesStartProviderURIs(t *testing.T) {
	for _, p := range ProviderPlugins {
		if path := p.LegacyPrefix + "1:42"; p.LegacyPrefix != "" && !playlist.IsProviderURI(path) {
			t.Errorf("IsProviderURI(%q) = false, want true", path)
		}
	}
}
