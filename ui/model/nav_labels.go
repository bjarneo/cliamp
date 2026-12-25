package model

import (
	"regexp"
	"strings"

	"github.com/bjarneo/cliamp/provider"
)

// navLabels holds the vocabulary the browse overlay uses for the catalog
// levels. Music providers keep the defaults; others supply their own via
// provider.BrowseLabeler and provider.GenreLabeler.
type navLabels struct {
	artist string
	album  string
	genre  string
}

const defaultGenreLabel = "Genres"

// navLabels returns provider-specific vocabulary for the active browse route,
// as clean text.
func (m Model) navLabels() navLabels {
	l := navLabels{artist: "Artist", album: "Album", genre: defaultGenreLabel}
	if bl, ok := provider.As[provider.BrowseLabeler](m.navBrowser.prov); ok {
		if artist, album := bl.BrowseLabels(); artist != "" && album != "" {
			l.artist, l.album = terminalText(artist), terminalText(album)
		}
	}
	genreSource := any(m.navBrowser.prov)
	if browser := m.navGenreBrowser(); browser != nil {
		genreSource = browser
	}
	if gl, ok := provider.As[provider.GenreLabeler](genreSource); ok {
		if genre := gl.GenreLabel(); genre != "" {
			l.genre = terminalText(genre)
		}
	}
	return l
}

func (l navLabels) artistsTitle() string { return l.artist + "s" }

func (l navLabels) albumsTitle() string { return l.album + "s" }

func (l navLabels) artistsLower() string { return strings.ToLower(l.artistsTitle()) }

func (l navLabels) albumsLower() string { return strings.ToLower(l.albumsTitle()) }

// genresTitle is already plural: providers name the level, not one item.
func (l navLabels) genresTitle() string { return l.genre }

func (l navLabels) genresLower() string { return strings.ToLower(l.genre) }

// genreFavoriteAction names what f does to a genre. A level with its own name,
// such as Countries, holds no genres, so f pins the row.
func (l navLabels) genreFavoriteAction(favorite bool) string {
	switch {
	case l.genre != defaultGenreLabel && favorite:
		return "Unpin"
	case l.genre != defaultGenreLabel:
		return "Pin"
	case favorite:
		return "Unfavorite genre"
	}
	return "Favorite genre"
}

// genreCount is the number of items that a provider adds to a genre name, as in
// "Norway (213)".
var genreCount = regexp.MustCompile(` \(\d+\)$`)
