package jellyfin

import (
	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/embyapi"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

var (
	_ provider.ArtistBrowser             = (*Provider)(nil)
	_ provider.AlbumBrowser              = (*Provider)(nil)
	_ provider.AlbumTrackLoader          = (*Provider)(nil)
	_ provider.DefaultBrowseModeProvider = (*Provider)(nil)
	_ provider.PlaybackReporter          = (*Provider)(nil)
	_ provider.Searcher                  = (*Provider)(nil)
)

// Provider implements playlist.Provider for a Jellyfin server. The shared
// embyapi.Provider holds the provider body.
type Provider struct {
	*embyapi.Provider
	defaultMode provider.BrowseMode
}

func newProvider(client *Client) *Provider {
	return &Provider{
		Provider:    embyapi.NewProvider(client, "Jellyfin"),
		defaultMode: provider.BrowseArtistAlbums,
	}
}

// StartBrowseMode maps a [jellyfin] start_view value to a browse mode.
// Empty, "artist_album" and unknown values default to BrowseArtistAlbums.
// "playlists" reports false so Jellyfin opens on the playlist list instead of
// the hierarchical browser.
func StartBrowseMode(view string) (provider.BrowseMode, bool) {
	switch view {
	case "playlists":
		return 0, false
	case "artist":
		return provider.BrowseArtists, true
	case "album":
		return provider.BrowseAlbums, true
	default:
		return provider.BrowseArtistAlbums, true
	}
}

// NewFromConfig returns a Provider from a JellyfinConfig, or nil if URL or token is missing.
func NewFromConfig(cfg config.JellyfinConfig) *Provider {
	if !cfg.IsSet() {
		return nil
	}
	p := newProvider(NewClient(cfg.URL, cfg.Token, cfg.UserID, cfg.User, cfg.Password))
	if mode, ok := StartBrowseMode(cfg.StartView); ok {
		p.defaultMode = mode
	}
	return p
}

// WithStartView returns p configured for the start_view value. When view is
// "playlists", it returns the embedded embyapi.Provider without
// DefaultBrowseModeProvider so Jellyfin opens on the playlist list.
func WithStartView(p *Provider, view string) playlist.Provider {
	mode, ok := StartBrowseMode(view)
	if !ok {
		return p.Provider
	}
	p.defaultMode = mode
	return p
}

// DefaultBrowseMode returns the configured browse mode for Jellyfin, defaulting
// to artist -> album -> songs.
func (p *Provider) DefaultBrowseMode() provider.BrowseMode {
	if p.defaultMode != 0 {
		return p.defaultMode
	}
	return provider.BrowseArtistAlbums
}
