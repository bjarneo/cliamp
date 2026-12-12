package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/config"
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
