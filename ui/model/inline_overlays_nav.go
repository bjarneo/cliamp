package model

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/provider"
)

// — provider browser (nav) —

type navViewKind int

const (
	navViewMenu navViewKind = iota
	navViewArtists
	navViewAlbums
	navViewTracks
	navViewGenres
	navViewGenreSorts
)

// navView collapses the nav browser's mode + screen into the list actually
// shown, so the header, help, and body all agree.
func (m Model) navView() navViewKind {
	switch m.navBrowser.mode {
	case navBrowseModeByAlbum:
		if m.navBrowser.screen == navBrowseScreenTracks {
			return navViewTracks
		}
		return navViewAlbums
	case navBrowseModeByArtist:
		if m.navBrowser.screen == navBrowseScreenTracks {
			return navViewTracks
		}
		return navViewArtists
	case navBrowseModeByArtistAlbum:
		switch m.navBrowser.screen {
		case navBrowseScreenAlbums:
			return navViewAlbums
		case navBrowseScreenTracks:
			return navViewTracks
		default:
			return navViewArtists
		}
	case navBrowseModeByGenre:
		switch m.navBrowser.screen {
		case navBrowseScreenAlbums:
			return navViewGenreSorts
		case navBrowseScreenTracks:
			return navViewTracks
		default:
			return navViewGenres
		}
	default:
		return navViewMenu
	}
}

func (m Model) navHeaderLine() string {
	if m.navBrowser.confirmReplace {
		return sepHeader("Replace playlist?", m.layout.panelWidth)
	}
	if m.navBrowser.searching {
		return m.filterHeader("Filter: "+m.navBreadcrumb(), "nav-search", m.navBrowser.search, "")
	}
	switch m.navView() {
	case navViewArtists:
		return sepHeaderN(m.navBreadcrumb(), m.navBrowser.cursor+1, len(m.navBrowser.artists), m.layout.panelWidth)
	case navViewAlbums:
		return sepHeaderN(m.navBreadcrumb(), m.navBrowser.cursor+1, len(m.navBrowser.albums), m.layout.panelWidth)
	case navViewTracks:
		return sepHeaderN(m.navBreadcrumb(), m.navBrowser.cursor+1, len(m.navBrowser.tracks), m.layout.panelWidth)
	case navViewGenres:
		return sepHeaderN(m.navBreadcrumb(), m.navBrowser.cursor+1, len(m.navBrowser.genres), m.layout.panelWidth)
	case navViewGenreSorts:
		return sepHeaderN(m.navBreadcrumb(), m.navBrowser.cursor+1, len(m.navBrowser.genreSorts), m.layout.panelWidth)
	default:
		return sepHeader(m.navBreadcrumb(), m.layout.panelWidth)
	}
}

func (m Model) replacePrompt(source string, budget int) string {
	lines := dimWrapped("Replace the playlist with "+source+"?", m.helpWidth())
	if m.hideHelpBar {
		lines = append(lines, "  "+m.renderHelp())
	}
	return bodyLines(lines, budget)
}

// renderNavBody renders the list for the active provider-browser route.
func (m Model) renderNavBody() string {
	labels := m.navLabels()
	budget := m.effectivePlaylistVisible()
	if m.navBrowser.confirmReplace {
		return m.replacePrompt("the visible tracks", budget)
	}
	switch m.navView() {
	case navViewArtists:
		if m.navBrowser.loading && len(m.navBrowser.artists) == 0 {
			return bodyLines([]string{loadingLine("Loading " + labels.artistsLower() + "…")}, budget)
		}
		if m.navBrowser.search != "" && len(m.navBrowser.searchIdx) == 0 {
			return bodyMessage("No matches.", budget)
		}
		if len(m.navBrowser.artists) == 0 {
			return bodyMessage("No "+labels.artistsLower()+" found.", budget)
		}
		items := m.navScrollItems(len(m.navBrowser.artists), func(i int) string {
			a := m.navBrowser.artists[i]
			name := fieldText(a.Name)
			if a.AlbumCount > 0 {
				name = fmt.Sprintf("%s (%d %s)", name, a.AlbumCount, fieldText(labels.albumsLower()))
			}
			return truncate(name, m.layout.panelWidth-6)
		})
		return strings.Join(items, "\n")
	case navViewAlbums:
		if (m.navBrowser.loading || m.navBrowser.albumLoading) && len(m.navBrowser.albums) == 0 {
			return bodyLines([]string{loadingLine("Loading " + labels.albumsLower() + "…")}, budget)
		}
		if m.navBrowser.search != "" && len(m.navBrowser.searchIdx) == 0 {
			return bodyMessage("No matches.", budget)
		}
		if len(m.navBrowser.albums) == 0 {
			return bodyMessage("No "+labels.albumsLower()+" found.", budget)
		}
		items := m.navScrollItems(len(m.navBrowser.albums), func(i int) string {
			a := m.navBrowser.albums[i]
			name, artist := titleField(albumViewName(a)), fieldText(a.Artist)
			if a.Year > 0 {
				return truncate(fmt.Sprintf("%s — %s (%d)", name, artist, a.Year), m.layout.panelWidth-6)
			}
			return truncate(fmt.Sprintf("%s — %s", name, artist), m.layout.panelWidth-6)
		})
		return strings.Join(items, "\n")
	case navViewTracks:
		return m.renderNavTrackBody(budget)
	case navViewGenres:
		genres := m.navLabels().genresLower()
		if m.navBrowser.loading && len(m.navBrowser.genres) == 0 {
			return bodyLines([]string{loadingLine("Loading " + genres + "…")}, budget)
		}
		if m.navBrowser.search != "" && len(m.navBrowser.searchIdx) == 0 {
			return bodyMessage("No matches.", budget)
		}
		if len(m.navBrowser.genres) == 0 {
			return bodyMessage("No "+genres+" found.", budget)
		}
		_, canFavorite := provider.As[provider.GenreFavoriteToggler](m.navGenreBrowser())
		items := m.navScrollItems(len(m.navBrowser.genres), func(i int) string {
			genre := m.navBrowser.genres[i]
			mark := ""
			if canFavorite {
				mark = "☆ "
				if genre.Favorite {
					mark = "★ "
				}
			}
			label := mark + fieldText(genre.Name)
			if genre.Group != "" && !strings.EqualFold(genre.Group, "music") {
				label += " — " + fieldText(genre.Group)
			}
			return truncate(label, m.layout.panelWidth-6)
		})
		return strings.Join(items, "\n")
	case navViewGenreSorts:
		if len(m.navBrowser.genreSorts) == 0 {
			return bodyMessage("No views found.", budget)
		}
		items := m.navScrollItems(len(m.navBrowser.genreSorts), func(i int) string {
			return truncate(fieldText(m.navBrowser.genreSorts[i].Label), m.layout.panelWidth-6)
		})
		return strings.Join(items, "\n")
	default:
		menu := m.navMenuItems()
		items := make([]string, len(menu))
		for i := range menu {
			items[i] = menu[i].label
		}
		return m.windowList(items, m.navBrowser.cursor, m.navBrowser.scroll, budget)
	}
}

func (m Model) renderNavTrackBody(budget int) string {
	if m.navBrowser.loading && len(m.navBrowser.tracks) == 0 {
		return bodyLines([]string{loadingLine("Loading tracks…")}, budget)
	}
	if len(m.navBrowser.tracks) == 0 {
		return bodyMessage("No tracks found.", budget)
	}
	if m.navBrowser.search != "" && len(m.navBrowser.searchIdx) == 0 {
		return bodyMessage("No matches.", budget)
	}

	if m.navBrowser.search != "" {
		lines := make([]string, 0, budget)
		digits := len(fmt.Sprint(len(m.navBrowser.tracks)))
		for j := m.navBrowser.scroll; j < len(m.navBrowser.searchIdx) && len(lines) < budget; j++ {
			i := m.navBrowser.searchIdx[j]
			if i >= 0 && i < len(m.navBrowser.tracks) {
				lines = append(lines, m.trackLine(m.navBrowser.tracks[i], trackRow{number: i + 1, digits: digits, selected: j == m.navBrowser.cursor, query: m.navBrowser.search}))
			}
		}
		return bodyLines(lines, budget)
	}

	return m.renderTrackRowsBody(m.navBrowser.tracks, m.navBrowser.cursor, m.navBrowser.scroll, budget, m.navBrowser.showAlbumHeaders)
}

// — file browser —

func (m Model) fbHeaderLine() string {
	if m.fileBrowser.confirmReplace {
		return sepHeader("Replace playlist?", m.layout.panelWidth)
	}
	if m.fileBrowser.filtering {
		return m.filterHeader("Filter: Files", "file-browser-search", m.fileBrowser.filter, "")
	}
	selection := ""
	if n := len(m.fileBrowser.selected); n > 0 {
		selection = fmt.Sprintf("  [%d selected]", n)
	}
	// sectionHeader takes 6 cells around the label.
	room := m.layout.panelWidth - 6 - len("Files: ") - len(selection)
	dir := truncateLeft(terminalText(fbDirLabel(m.fileBrowser.dir)), room)
	return sepHeader("Files: "+bidi.Field(dir)+selection, m.layout.panelWidth)
}

// fbDirLabel writes the home folder in the path of dir as ~.
func fbDirLabel(dir string) string {
	home, _ := os.UserHomeDir()
	if rel, err := filepath.Rel(home, dir); err == nil && home != "" && filepath.IsLocal(rel) {
		return filepath.Join("~", rel)
	}
	return dir
}

func (m Model) renderFileBrowserBody() string {
	budget := m.effectivePlaylistVisible()
	if budget <= 0 {
		return ""
	}
	if m.fileBrowser.confirmReplace {
		return m.replacePrompt("the selected files", budget)
	}
	if m.fileBrowser.loading != "" {
		return bodyLines([]string{loadingLine("Loading folder…")}, budget)
	}

	var lines []string
	if m.fileBrowser.err != "" {
		lines = append(lines, errorStyle.Render("  "+terminalText(m.fileBrowser.err)))
	}

	count := m.fbCount()
	if count == 0 {
		if m.fileBrowser.filter != "" {
			lines = append(lines, dimStyle.Render("  No matches"))
		} else {
			lines = append(lines, dimStyle.Render("  (empty)"))
		}
		return bodyLines(lines, budget)
	}

	scroll := max(m.fileBrowser.scroll, 0)
	if scroll > count-1 {
		scroll = max(0, count-1)
	}
	for i := scroll; i < count && len(lines) < budget; i++ {
		e := m.fbEntry(i)
		check := "  "
		if !e.isParent && m.fileBrowser.selected[e.path] {
			check = "✓ "
		}
		suffix := ""
		if e.isAudio {
			suffix = " ♫"
		}
		label := truncate(check+fieldText(e.name)+suffix, max(1, m.layout.panelWidth-2))
		label = markMatches(label, m.fileBrowser.filter)

		switch {
		case m.fileBrowser.filtering:
			lines = append(lines, dimStyle.Render("  "+label))
		case i == m.fileBrowser.cursor:
			lines = append(lines, m.cursorLine(label, true))
		case e.isDir:
			lines = append(lines, trackStyle.Render("  "+label))
		case e.isAudio:
			lines = append(lines, playlistItemStyle.Render("  "+label))
		default:
			lines = append(lines, dimStyle.Render("  "+label))
		}
	}
	return bodyLines(lines, budget)
}
