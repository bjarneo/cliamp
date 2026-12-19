package navidrome

import (
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

var _ provider.DefaultBrowseModeProvider = (*StartViewClient)(nil)

// StartViewClient is a NavidromeClient that opens the browser in a fixed mode
// when it becomes the active provider. It follows the Jellyfin precedent of
// provider.DefaultBrowseModeProvider.
type StartViewClient struct {
	*NavidromeClient
	mode provider.BrowseMode
}

// DefaultBrowseMode returns the mode that the start_view key names.
func (c *StartViewClient) DefaultBrowseMode() provider.BrowseMode { return c.mode }

// StartBrowseMode maps a start_view value to a browse mode. It reports false
// for "playlists", for an empty value and for an unknown value.
func StartBrowseMode(view string) (provider.BrowseMode, bool) {
	switch view {
	case "artist":
		return provider.BrowseArtists, true
	case "album":
		return provider.BrowseAlbums, true
	case "artist_album":
		return provider.BrowseArtistAlbums, true
	}
	return 0, false
}

// WithStartView returns c wrapped to open the browser in the mode that view
// names. It returns c unchanged when view names no mode.
func WithStartView(c *NavidromeClient, view string) playlist.Provider {
	mode, ok := StartBrowseMode(view)
	if !ok {
		return c
	}
	return &StartViewClient{NavidromeClient: c, mode: mode}
}
