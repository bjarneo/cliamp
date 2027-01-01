package jellyfin

import (
	"testing"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// The shared provider body is tested in internal/embyapi. These tests cover
// what the Jellyfin package adds.

func TestProviderName(t *testing.T) {
	p := newProvider(NewClient("https://jf.example.com", "tok", "user-1", "", ""))
	if p.Name() != "Jellyfin" {
		t.Fatalf("Name() = %q, want Jellyfin", p.Name())
	}
}

func TestProviderDefaultBrowseMode(t *testing.T) {
	p := newProvider(NewClient("https://jf.example.com", "tok", "user-1", "", ""))
	if got := p.DefaultBrowseMode(); got != provider.BrowseArtistAlbums {
		t.Fatalf("DefaultBrowseMode() = %d, want BrowseArtistAlbums", got)
	}
}

func TestWithStartView(t *testing.T) {
	tests := []struct {
		view string
		mode provider.BrowseMode
		ok   bool
	}{
		{"", provider.BrowseArtistAlbums, true},
		{"artist_album", provider.BrowseArtistAlbums, true},
		{"artist", provider.BrowseArtists, true},
		{"album", provider.BrowseAlbums, true},
		{"unknown", provider.BrowseArtistAlbums, true},
		{"playlists", 0, false},
	}
	for _, tt := range tests {
		t.Run("view="+tt.view, func(t *testing.T) {
			p := NewFromConfig(config.JellyfinConfig{
				URL: "https://jf.example.com", Token: "tok", StartView: tt.view,
			})
			got := WithStartView(p, tt.view)
			d, ok := got.(provider.DefaultBrowseModeProvider)
			if ok != tt.ok {
				t.Fatalf("DefaultBrowseModeProvider = %v, want %v", ok, tt.ok)
			}
			if ok && d.DefaultBrowseMode() != tt.mode {
				t.Fatalf("DefaultBrowseMode() = %d, want %d", d.DefaultBrowseMode(), tt.mode)
			}
			if _, ok := got.(provider.ArtistBrowser); !ok {
				t.Fatal("WithStartView lost ArtistBrowser capability")
			}
			if _, ok := got.(provider.PlaybackReporter); !ok {
				t.Fatal("WithStartView lost PlaybackReporter capability")
			}
		})
	}
}

func TestProviderCanReportPlayback(t *testing.T) {
	p := newProvider(NewClient("https://jf.example.com", "tok", "user-1", "", ""))
	tests := []struct {
		key  string
		want bool
	}{
		{provider.MetaJellyfinID, true},
		{provider.MetaEmbyID, false},
		{provider.MetaNavidromeID, false},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			track := playlist.Track{ProviderMeta: map[string]string{tt.key: "track-1"}}
			if got := p.CanReportPlayback(track); got != tt.want {
				t.Fatalf("CanReportPlayback() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNewFromConfig(t *testing.T) {
	tests := []struct {
		name string
		cfg  config.JellyfinConfig
		want bool
	}{
		{"empty", config.JellyfinConfig{}, false},
		{"token", config.JellyfinConfig{URL: "https://jf.example.com", Token: "tok"}, true},
		{"password", config.JellyfinConfig{URL: "https://jf.example.com", User: "u", Password: "p"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NewFromConfig(tt.cfg) != nil; got != tt.want {
				t.Fatalf("NewFromConfig() returned a provider = %v, want %v", got, tt.want)
			}
		})
	}
}
