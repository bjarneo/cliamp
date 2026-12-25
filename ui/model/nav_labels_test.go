package model

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// labelProv supplies non-music browse vocabulary.
type labelProv struct{ plainProv }

func (p *labelProv) BrowseLabels() (string, string) { return "Author", "Book" }

func TestNavLabelsDefaultsToMusic(t *testing.T) {
	m := Model{navBrowser: navBrowserState{prov: &plainProv{}}}

	l := m.navLabels()
	if l.artistsTitle() != "Artists" || l.albumsTitle() != "Albums" {
		t.Fatalf("labels = %q/%q, want Artists/Albums", l.artistsTitle(), l.albumsTitle())
	}
	if l.artistsLower() != "artists" || l.albumsLower() != "albums" {
		t.Fatalf("lower labels = %q/%q", l.artistsLower(), l.albumsLower())
	}
}

func TestNavLabelsFromProvider(t *testing.T) {
	m := Model{navBrowser: navBrowserState{prov: &labelProv{}}}

	l := m.navLabels()
	if l.artistsTitle() != "Authors" || l.albumsTitle() != "Books" {
		t.Fatalf("labels = %q/%q, want Authors/Books", l.artistsTitle(), l.albumsTitle())
	}
	if l.artist != "Author" || l.album != "Book" {
		t.Fatalf("singular labels = %q/%q", l.artist, l.album)
	}
}

// rawLabelProv sends labels with control characters.
type rawLabelProv struct{ plainProv }

func (p *rawLabelProv) BrowseLabels() (string, string) { return "Auth\x1b[2Jor", "Book\nChapter" }

func TestNavLabelsAreCleanText(t *testing.T) {
	m := newInlineOverlayModel(t, 80, 24)
	m.navBrowser.visible = true
	m.navBrowser.mode = navBrowseModeByArtist
	m.navBrowser.prov = &rawLabelProv{}
	m.navBrowser.artists = []provider.ArtistInfo{{Name: "Name", AlbumCount: 3}}

	l := m.navLabels()
	if l.artist != terminalText(l.artist) || l.album != "Book Chapter" {
		t.Errorf("labels = %q/%q", l.artist, l.album)
	}
	if body := ansi.Strip(m.renderNavBody()); !strings.Contains(body, "Name (3 book chapters)") {
		t.Errorf("body = %q", body)
	}
}

func TestNavLabelsNilProvider(t *testing.T) {
	m := Model{}

	l := m.navLabels()
	if l.artistsTitle() != "Artists" {
		t.Fatalf("labels with nil provider = %q, want Artists", l.artistsTitle())
	}
}

var _ playlist.Provider = (*labelProv)(nil)
