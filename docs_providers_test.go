package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/local"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// everyProviderConfig enables all native providers.
func everyProviderConfig() config.Config {
	return config.Config{
		Navidrome: config.NavidromeConfig{URL: "https://nd.example.com", User: "user", Password: "secret"},
		Plex:      config.PlexConfig{URL: "https://plex.example.com", Token: "token"},
		Jellyfin:  config.JellyfinConfig{URL: "https://jf.example.com", Token: "token", UserID: "user-1"},
		Emby:      config.EmbyConfig{URL: "https://emby.example.com", Token: "token", UserID: "user-1"},
		Spotify:   config.SpotifyConfig{Enabled: true},
	}
}

// docList returns the names in a list such as "A, B, and C".
func docList(s string) []string {
	s = strings.ReplaceAll(s, ", and ", ", ")
	s = strings.ReplaceAll(s, " and ", ", ")
	return strings.Split(s, ", ")
}

// isSearcher reports whether Ctrl+F opens the search overlay of p.
func isSearcher(p playlist.Provider) bool {
	_, ok := p.(provider.Searcher)
	return ok
}

// TestProviderGuideListsInterfaces checks the interface table of the provider
// guide against provider/interfaces.go.
func TestProviderGuideListsInterfaces(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("provider", "interfaces.go"))
	if err != nil {
		t.Fatal(err)
	}
	guide, err := os.ReadFile(filepath.Join("docs", "provider-development.md"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range regexp.MustCompile(`(?m)^type (\w+) interface`).FindAllStringSubmatch(string(source), -1) {
		// The radio favorites store implements this one, not a provider.
		if m[1] != "StationFavoriteStore" {
			names = append(names, m[1])
		}
	}
	text := strings.ReplaceAll(string(guide), "\r\n", "\n")
	_, section, ok := strings.Cut(text, "\n## Capability Interfaces (optional)\n")
	if !ok {
		t.Fatal("docs/provider-development.md has no Capability Interfaces section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	var rows []string
	for _, m := range regexp.MustCompile("(?m)^\\| `(\\w+)` \\|").FindAllStringSubmatch(section, -1) {
		rows = append(rows, m[1])
	}
	for _, name := range names {
		if !slices.Contains(rows, name) {
			t.Errorf("docs/provider-development.md has no table row for %s", name)
		}
	}
	for _, row := range rows {
		if !slices.Contains(names, row) {
			t.Errorf("docs/provider-development.md has a row for %s, which provider/interfaces.go does not declare", row)
		}
	}
}

// TestDocsNameProviderCapabilities checks the provider lists of the docs
// against the interfaces that each registered provider implements.
func TestDocsNameProviderCapabilities(t *testing.T) {
	isolateProviderEnv(t)
	set := buildProviders(everyProviderConfig())
	t.Cleanup(set.Close)

	var keys []string
	for _, e := range set.entries {
		keys = append(keys, e.Key)
	}
	for _, pk := range providerKeys {
		if !slices.Contains(keys, pk.key) {
			t.Fatalf("everyProviderConfig does not enable %s", pk.key)
		}
	}

	tests := []struct {
		name    string
		file    string
		list    *regexp.Regexp // captures the list of provider names
		capable func(playlist.Provider) bool
		skip    []string // provider keys that the list leaves out on purpose
	}{
		{
			name: "playback reports",
			file: "headless.md",
			list: regexp.MustCompile(`(?m)^- (.+) get now-playing and scrobble reports\.`),
			capable: func(p playlist.Provider) bool {
				_, ok := p.(provider.PlaybackReporter)
				return ok
			},
			// Podcasts keep the listening position on this computer.
			skip: []string{"podcast"},
		},
		{
			name:    "Ctrl+F search",
			file:    "keybindings.md",
			list:    regexp.MustCompile(`Search with the active provider \(([^)]+)\)`),
			capable: isSearcher,
		},
		{
			name:    "Ctrl+F search API",
			file:    "keybindings.md",
			list:    regexp.MustCompile("Other `Ctrl\\+F` providers, including ([^.]+), send the"),
			capable: isSearcher,
			skip:    []string{"local"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("docs", tt.file))
			if err != nil {
				t.Fatalf("read docs/%s: %v", tt.file, err)
			}
			m := tt.list.FindStringSubmatch(string(data))
			if m == nil {
				t.Fatalf("docs/%s has no match for %q", tt.file, tt.list)
			}
			documented := docList(strings.Join(strings.Fields(m[1]), " "))
			var want []string
			for _, e := range set.entries {
				if !slices.Contains(tt.skip, e.Key) && tt.capable(e.Provider) {
					want = append(want, e.Name)
				}
			}
			slices.Sort(documented)
			slices.Sort(want)
			if !slices.Equal(documented, want) {
				t.Errorf("docs/%s names %v, want %v", tt.file, documented, want)
			}
		})
	}
}

// TestRateHelpNamesProviders checks the help of cliamp rate against the native
// providers that rate tracks.
func TestRateHelpNamesProviders(t *testing.T) {
	isolateProviderEnv(t)
	set := buildProviders(everyProviderConfig())
	t.Cleanup(set.Close)
	help := rateCommand().Description
	for _, e := range set.entries {
		_, rates := provider.As[provider.TrackRater](e.Provider)
		if named := strings.Contains(help, e.Name); named != rates {
			t.Errorf("the help names %s: %v, want %v\n%s", e.Name, named, rates, help)
		}
	}
}

// TestDocsNameLocalProvider checks that the guides and the help of cliamp
// history name the local provider as the player does.
func TestDocsNameLocalProvider(t *testing.T) {
	read := func(file string) string {
		data, err := os.ReadFile(filepath.Join("docs", file))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	name := local.New(nil, nil).Name()
	for _, tt := range []struct{ where, text, want string }{
		{"docs/history.md", read("history.md"), "Open the **" + name + "** provider."},
		{"docs/keybindings.md", read("keybindings.md"), "Navidrome, Podcasts, or " + name + ":"},
		{"the help of cliamp history", historyCommand().Description, "inside the TUI under " + name + " →"},
	} {
		if !strings.Contains(strings.Join(strings.Fields(tt.text), " "), tt.want) {
			t.Errorf("%s does not say %q", tt.where, tt.want)
		}
	}
}

// TestDocsProviderKeys checks the provider values that the example config
// and configuration.md list against providerKeys.
func TestDocsProviderKeys(t *testing.T) {
	var want []string
	for _, pk := range providerKeys {
		want = append(want, pk.key)
	}
	slices.Sort(want)
	tests := []struct {
		file string
		list *regexp.Regexp // captures the list of provider values
		name *regexp.Regexp // captures one value of the list
	}{
		{"config.toml.example", regexp.MustCompile(`(?m)^# Default provider on startup: (.+)$`), regexp.MustCompile(`"([a-z]+)"`)},
		{filepath.Join("docs", "configuration.md"), regexp.MustCompile(`(?m)^Valid values: (.+?)\. `), regexp.MustCompile("`([a-z]+)`")},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			data, err := os.ReadFile(tt.file)
			if err != nil {
				t.Fatalf("read %s: %v", tt.file, err)
			}
			m := tt.list.FindStringSubmatch(string(data))
			if m == nil {
				t.Fatalf("%s has no match for %q", tt.file, tt.list)
			}
			var got []string
			for _, v := range tt.name.FindAllStringSubmatch(m[1], -1) {
				got = append(got, v[1])
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("%s lists %v, want %v", tt.file, got, want)
			}
		})
	}
}
