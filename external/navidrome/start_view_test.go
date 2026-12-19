package navidrome

import (
	"testing"

	"github.com/bjarneo/cliamp/provider"
)

func TestWithStartView(t *testing.T) {
	tests := []struct {
		view string
		want provider.BrowseMode
		ok   bool
	}{
		{"", 0, false},
		{"playlists", 0, false},
		{"unknown", 0, false},
		{"Artist", 0, false},
		{"artist", provider.BrowseArtists, true},
		{"album", provider.BrowseAlbums, true},
		{"artist_album", provider.BrowseArtistAlbums, true},
	}
	for _, tt := range tests {
		t.Run(tt.view, func(t *testing.T) {
			c := New("http://x", "u", "p")
			p, isDefault := WithStartView(c, tt.view).(provider.DefaultBrowseModeProvider)
			if isDefault != tt.ok {
				t.Fatalf("DefaultBrowseModeProvider = %v, want %v", isDefault, tt.ok)
			}
			if tt.ok && p.DefaultBrowseMode() != tt.want {
				t.Errorf("mode = %v, want %v", p.DefaultBrowseMode(), tt.want)
			}
			if !tt.ok && WithStartView(c, tt.view) != any(c) {
				t.Error("provider without a start view must be the client itself")
			}
		})
	}
}

func TestStartViewKeepsCapabilities(t *testing.T) {
	p := WithStartView(New("http://x", "u", "p"), "artist")
	if _, ok := provider.As[provider.ArtistBrowser](p); !ok {
		t.Error("wrapped provider lost ArtistBrowser")
	}
	if _, ok := provider.As[provider.AlbumBrowser](p); !ok {
		t.Error("wrapped provider lost AlbumBrowser")
	}
}
