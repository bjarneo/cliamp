// Package provider defines optional capability interfaces for music providers.
// Providers implement the base playlist.Provider interface and may additionally
// implement any of the interfaces here to expose extended features (browsing,
// searching, playback reporting, etc.). The UI discovers capabilities at runtime
// via type assertions.
package provider

import (
	"net/url"
	"strconv"

	"github.com/bjarneo/cliamp/playlist"
)

// Entry pairs a display name with a key and provider implementation. The
// provider list of the UI is a slice of entries in display order.
type Entry struct {
	Key      string            // config key: "radio", "navidrome", "spotify"
	Name     string            // display name: "Radio", "Navidrome", "Spotify"
	Provider playlist.Provider // nil if not configured
}

// ArtistInfo describes an artist in a provider's catalog.
type ArtistInfo struct {
	ID         string
	Name       string
	AlbumCount int
}

// AlbumInfo describes an album in a provider's catalog.
type AlbumInfo struct {
	ID         string
	Name       string
	Artist     string
	ArtistID   string
	Year       int
	TrackCount int
	Genre      string
	// Restricted is presentation metadata for provider items that may require
	// account access. It must not be folded into Name or persisted metadata.
	Restricted bool
}

// GenreInfo describes a provider category and whether it is pinned as a
// favorite. Group is optional (for example "Music" or "Talk").
type GenreInfo struct {
	ID       string
	Name     string
	Group    string
	Favorite bool
}

// SortType describes one sort option for album listing.
type SortType struct {
	ID    string // e.g. "alphabeticalByName"
	Label string // e.g. "By Name"
}

// YearFromDate extracts the year from a "YYYY-MM-DD" (or bare "YYYY") date
// string, as returned by streaming-service APIs. Returns 0 when the string
// does not start with a 4-digit year.
func YearFromDate(date string) int {
	if len(date) < 4 {
		return 0
	}
	y, err := strconv.Atoi(date[:4])
	if err != nil {
		return 0
	}
	return y
}

// ProviderMeta key constants used across providers and the UI.
const (
	MetaNavidromeID = "navidrome.id"
	MetaJellyfinID  = "jellyfin.id"
	MetaEmbyID      = "emby.id"

	// MetaPodcastFeed is the RSS feed URL an episode came from, and marks a
	// track as a podcast episode.
	MetaPodcastFeed = "podcast.feed"
	// MetaPodcastGUID is the episode's RSS GUID, falling back to its audio
	// URL when the feed omits one or repeats it. It identifies an episode
	// across feed reloads, so listening state is keyed on it.
	MetaPodcastGUID = "podcast.guid"
	// MetaPodcastPublished is the episode publication date as YYYY-MM-DD.
	MetaPodcastPublished = "podcast.published"
)

// IsRadioStationTrack reports whether track carries directory radio station
// identity (radio.name and HTTP(S) radio.url and path on a realtime stream).
func IsRadioStationTrack(track playlist.Track) bool {
	if !track.Stream || !track.Realtime || track.Meta("radio.name") == "" {
		return false
	}
	for _, rawURL := range []string{track.Meta("radio.url"), track.Path} {
		u, err := url.Parse(rawURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return false
		}
	}
	return true
}
