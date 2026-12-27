package model

import (
	"errors"
	"fmt"
	"iter"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/internal/fuzzy"
	"github.com/bjarneo/cliamp/internal/termtext"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

const restrictedViewSuffix = " [E]"

const spaces64 = "                                                                "

func repeatSpaces(n int) string {
	if n <= 0 {
		return ""
	}
	if n <= len(spaces64) {
		return spaces64[:n]
	}
	return strings.Repeat(" ", n)
}

// ansiASCIIWidth returns the cell width of s when s contains only printable
// ASCII bytes and CSI escape sequences. It returns false for any other byte.
func ansiASCIIWidth(s string) (int, bool) {
	w := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c >= 0x20 && c <= 0x7e {
			w++
			i++
			continue
		}
		if c == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && s[j] >= 0x20 && s[j] <= 0x3f {
				j++
			}
			if j < len(s) && s[j] >= 0x40 && s[j] <= 0x7e {
				i = j + 1
				continue
			}
		}
		return 0, false
	}
	return w, true
}

func singleLineWidth(s string) int {
	if w, ok := ansiASCIIWidth(s); ok {
		return w
	}
	return ansi.StringWidth(s)
}

// terminalText makes untrusted text inert before it is combined with the
// application's own terminal styling. ANSI-aware layout helpers deliberately
// preserve escape sequences, so network metadata must cross this boundary
// first.
func terminalText(value string) string { return termtext.Clean(value) }

// fieldText is terminalText for a value that stands in a row with other text,
// such as a number, a label or a count. Right-to-left text then keeps to its own
// place in the row. Do not clean the row again: that removes the marks.
func fieldText(value string) string { return bidi.Field(terminalText(value)) }

// titleField is bidi.Field for a name from trackViewName or albumViewName. It
// keeps the restricted mark after the title.
func titleField(name string) string {
	title, suffix := cutRestricted(name)
	return bidi.Field(title) + suffix
}

// cutRestricted splits the restricted mark from a name.
func cutRestricted(name string) (title, suffix string) {
	if title, ok := strings.CutSuffix(name, restrictedViewSuffix); ok {
		return title, restrictedViewSuffix
	}
	return name, ""
}

// trackFilename returns the base name of a local file when
// playlist_filenames is on, or "" when track keeps its usual name.
func (m Model) trackFilename(track playlist.Track) string {
	if !m.showFilenames || track.IsAlbum() || track.IsPodcastShow() || track.Stream || !plainLocalPath(track.Path) {
		return ""
	}
	name := filepath.Base(track.Path)
	if stem := strings.TrimSuffix(name, filepath.Ext(name)); stem != "" {
		name = stem
	}
	if name == "" || name == "." || name == string(filepath.Separator) {
		return ""
	}
	return terminalText(name)
}

// trackRowName is the name of a track in a track list row.
func (m Model) trackRowName(track playlist.Track) string {
	if name := m.trackFilename(track); name != "" {
		return name
	}
	return trackViewName(track)
}

// trackViewName decorates provider-specific presentation metadata without
// mutating the title used by playlist export, IPC, or media-session metadata.
func trackViewName(track playlist.Track) string {
	name := track.DisplayName()
	if track.Meta(provider.MetaPodcastFeed) != "" && track.Title != "" {
		name = podcastEpisodeViewName(track)
	}
	if track.Restricted {
		name = strings.TrimSpace(name) + restrictedViewSuffix
	}
	return terminalText(name)
}

// podcastEpisodeViewName avoids repeating the show name in episode rows. Some
// publishers also include it in the RSS title, so trim that prefix as well.
func podcastEpisodeViewName(track playlist.Track) string {
	for _, show := range []string{track.Album, track.Artist} {
		if show == "" {
			continue
		}
		for _, separator := range []string{" - ", " — ", " – ", ": ", " | "} {
			if suffix, ok := strings.CutPrefix(track.Title, show+separator); ok && strings.TrimSpace(suffix) != "" {
				return strings.TrimSpace(suffix)
			}
		}
	}
	return track.Title
}

func albumViewName(album provider.AlbumInfo) string {
	name := album.Name
	if album.Restricted {
		name = strings.TrimSpace(name) + restrictedViewSuffix
	}
	return terminalText(name)
}

// countOf returns n with its noun, such as "1 track" or "2 tracks".
func countOf(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return strconv.Itoa(n) + " " + noun
}

// formatListMatchCount returns a human-readable "matches of total" summary
// for filtered lists.
func (m Model) formatListMatchCount(matches, total int) string {
	if matches < 0 {
		matches = 0
	}
	if total < 0 {
		total = 0
	}
	return fmt.Sprintf("%d matches of %d total", matches, total)
}

// formatTrackTime formats a duration in seconds as M:SS or H:MM:SS for tracks.
// Returns "" when secs is non-positive so callers can skip rendering entirely.
func formatTrackTime(secs int) string {
	if secs <= 0 {
		return ""
	}
	h := secs / 3600
	m := (secs % 3600) / 60
	s := secs % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// formatPlaylistDuration formats a total runtime for a playlist as "1h 23m"
// or "12m" or "45s". Returns "" when secs is non-positive.
func formatPlaylistDuration(secs int) string {
	if secs <= 0 {
		return ""
	}
	h := secs / 3600
	m := (secs % 3600) / 60
	if h > 0 {
		if m == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh %dm", h, m)
	}
	if m > 0 {
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%ds", secs)
}

// truncate shortens s to maxW terminal cells, preserving ANSI escapes and
// avoiding splits inside wide characters.
func truncate(s string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= maxW {
		return s
	}
	return bidi.Truncate(s, maxW, "…")
}

// errorLine fits prefix and an error into maxW cells. A long error loses its
// middle part, because the innermost error at the end names the cause. When a
// step of the user helps, that step gets the line.
func errorLine(prefix string, err error, maxW int) string {
	text := terminalText(prefix + err.Error())
	if e, ok := errors.AsType[*playlist.StepError](err); ok && lipgloss.Width(text) > maxW {
		return truncate(terminalText(prefix+e.Step), maxW)
	}
	cause := terminalText(": " + rootCause(err))
	room := maxW - lipgloss.Width(cause)
	if room < maxW/3 || !strings.HasSuffix(text, cause) {
		return truncate(text, maxW)
	}
	if lipgloss.Width(text) <= maxW {
		return text
	}
	return truncate(strings.TrimSuffix(text, cause), room) + cause
}

// wrapText breaks s into lines no wider than maxW, splitting on spaces.
// Widths are measured with lipgloss so wide glyphs and accents count once.
// A single word longer than maxW is truncated rather than left to overflow
// the panel.
func wrapText(s string, maxW int) []string {
	if maxW <= 0 {
		return nil
	}
	var lines []string
	line := ""
	for _, word := range strings.Fields(s) {
		switch {
		case line == "":
			line = word
		case lipgloss.Width(line)+1+lipgloss.Width(word) <= maxW:
			line += " " + word
		default:
			lines = append(lines, truncate(line, maxW))
			line = word
		}
	}
	if line != "" {
		lines = append(lines, truncate(line, maxW))
	}
	return lines
}

// Keep a slot for Q1 and a favorite even before the first queue edit.
type markerColumns struct {
	queueWidth int
	played     bool
}

func trackColumns(queueLen int, played bool) markerColumns {
	width := 2
	for n := queueLen; n >= 10; n /= 10 {
		width++
	}
	return markerColumns{queueWidth: width, played: played}
}

func (m Model) markerColumns() markerColumns {
	return trackColumns(m.playlist.QueueLen(), m.hasPlaybackState())
}

// Underline only the matching runes. Keep the foreground and selection tint.
func markMatches(label, query string) string {
	if query == "" || label == "" || strings.ContainsRune(label, '\x1b') {
		return label
	}
	mask := fuzzy.Highlights(query, bidi.Strip(label))
	if len(mask) == 0 {
		return label
	}
	var b strings.Builder
	on, i := false, 0
	for _, r := range label {
		if bidi.IsMark(r) {
			b.WriteRune(r)
			continue
		}
		if mask[i] != on {
			on = mask[i]
			if on {
				b.WriteString("\x1b[4m")
			} else {
				b.WriteString("\x1b[24m")
			}
		}
		b.WriteRune(r)
		i++
	}
	if on {
		b.WriteString("\x1b[24m")
	}
	return b.String()
}

// cursorLine keeps the text aligned as the cursor moves.
func (m *Model) cursorLine(label string, active bool) string {
	if m.layout.panelWidth > 0 {
		label = truncate(label, max(1, m.layout.panelWidth-2))
	}
	switch m.activeScreen() {
	case screenMain:
		if m.provSearch.active {
			label = markMatches(label, m.provSearch.query)
		}
	case screenPlaylistManager:
		label = markMatches(label, m.plManager.filter)
	case screenThemePicker:
		label = markMatches(label, m.themePicker.filter)
	case screenVisPicker:
		label = markMatches(label, m.visPicker.filter)
	case screenNavBrowser:
		label = markMatches(label, m.navBrowser.search)
	case screenSubs:
		label = markMatches(label, m.subs.filter)
	}
	if active {
		return selectedRow(playlistSelectedStyle.Render(cursorMarker+" "+label), m.layout.panelWidth)
	}
	return playlistItemStyle.Render("  " + label)
}

// spinnerFrames is the braille-dot animation used to indicate loading. The
// view re-renders on the model tick so the spinner advances on its own.
var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// spinnerInterval is how long each spinner frame stays on the screen. While
// a spinner shows, the view redraws at least this often.
const spinnerInterval = 100 * time.Millisecond

// spinnerFrame returns the current animation frame, time-driven so the caller
// doesn't need to track an animation index.
func spinnerFrame() string {
	idx := (time.Now().UnixMilli() / spinnerInterval.Milliseconds()) % int64(len(spinnerFrames))
	return spinnerFrames[idx]
}

// loadingLine renders a single styled "<spinner> <label>" line for use as a
// loading indicator inside a list pane.
func loadingLine(label string) string {
	return activeToggle.Render("  "+spinnerFrame()) + dimStyle.Render(" "+label)
}

// padLines appends empty strings so that rendered items fill maxVisible rows.
func padLines(lines []string, maxVisible, rendered int) []string {
	for range maxVisible - rendered {
		lines = append(lines, "")
	}
	return lines
}

// fitLines truncates lines to budget then pads with empty strings to exactly budget rows.
func fitLines(lines []string, budget int) []string {
	if len(lines) > budget {
		lines = lines[:budget]
	}
	return padLines(lines, budget, len(lines))
}

// helpKey pairs a bold key with a muted action in an inline prompt.
func helpKey(key, label string) string {
	return helpKeyStyle.Render(" "+key+" ") + helpStyle.Render(" "+label)
}

// fitHelpLine keeps a hint line to a single row width cells wide. A longer
// line would wrap to two rows and shift the layout height, so this clips it
// (ANSI-aware) to one row.
func fitHelpLine(s string, width int) string {
	if width <= 0 || lipgloss.Width(s) <= width {
		return s
	}
	return ansi.Truncate(s, width, "")
}

// toggleAlbumHeadersManual flips header visibility and pins the choice so
// later Adds don't re-run the cohesion heuristic over the user.
func (m *Model) toggleAlbumHeadersManual() {
	m.showAlbumHeaders = !m.showAlbumHeaders
	m.headerManual = true
}

// toggleHelpBar shows or hides the key-binding hint bar and persists the
// choice to the hide_help_bar config key, so the bar comes back the way the
// listener left it on the next launch.
func (m *Model) toggleHelpBar() {
	m.SetHideHelpBar(!m.hideHelpBar)
	_ = m.saveConfigBool("hide_help_bar", m.hideHelpBar)
}

// toggleSettingsPane opens or closes the settings pane beside the playlist and
// persists the choice to the hide_settings_pane config key, so the pane comes
// back the way it was left. Closing it hands the playlist the full frame width
// and keeps a source and volume row above it.
func (m *Model) toggleSettingsPane() {
	m.SetHideSettingsPane(!m.hideSettings)
	_ = m.saveConfigBool("hide_settings_pane", m.hideSettings)
}

// minTracksPerAlbum is the threshold at which a list is considered cohesive
// enough to default to showing album headers; below this average tracks/album,
// the list looks like a fragmented mixtape and headers add noise.
const minTracksPerAlbum = 3.0

// tracksHaveAlbumCohesion reports whether tracks average at least
// minTracksPerAlbum tracks in each contiguous album run.
func tracksHaveAlbumCohesion(tracks []playlist.Track) bool {
	if len(tracks) == 0 {
		return false
	}
	segments := 0
	lastAlbum := ""
	for i, t := range tracks {
		if i == 0 || t.Album != lastAlbum {
			segments++
		}
		lastAlbum = t.Album
	}
	return float64(len(tracks))/float64(segments) >= minTracksPerAlbum
}

// headersFor reports whether a track list shows album headers at load. The
// album_headers key decides first, then the cohesion rule.
func (m *Model) headersFor(tracks []playlist.Track) bool {
	switch m.headerPref {
	case "always":
		return len(tracks) > 0
	case "never":
		return false
	}
	return tracksHaveAlbumCohesion(tracks)
}

// setHeaderStateFromTracks resets the running counters and re-runs the
// cohesion heuristic. A fresh load also clears any manual override.
func (m *Model) setHeaderStateFromTracks(tracks []playlist.Track) {
	m.headerManual = false
	m.recountHeaderState(tracks)
}

// recountHeaderState resets the running counters and counts tracks again,
// after a queue edit that moved or removed tracks. A manual override stays.
func (m *Model) recountHeaderState(tracks []playlist.Track) {
	m.headerLastAlbum = ""
	m.headerArtist = ""
	m.hasArtists = false
	m.headerSegments = 0
	m.headerTracks = 0
	m.addToHeaderState(tracks)
}

// addToHeaderState advances the cohesion counters by the newly added tracks
// (O(k)) and refreshes header visibility, unless the user has pinned it.
func (m *Model) addToHeaderState(tracks []playlist.Track) {
	for _, t := range tracks {
		if m.headerTracks == 0 {
			m.headerArtist = t.Artist
		} else if t.Artist != m.headerArtist {
			m.headerArtist = ""
		}
		m.hasArtists = m.hasArtists || t.Artist != ""
		if m.headerTracks == 0 || t.Album != m.headerLastAlbum {
			m.headerSegments++
		}
		m.headerLastAlbum = t.Album
		m.headerTracks++
	}

	if m.headerManual {
		return
	}
	if m.headerSegments == 0 {
		m.showAlbumHeaders = false
		return
	}
	switch m.headerPref {
	case "always":
		m.showAlbumHeaders = true
		return
	case "never":
		m.showAlbumHeaders = false
		return
	}
	m.showAlbumHeaders = float64(m.headerTracks)/float64(m.headerSegments) >= minTracksPerAlbum ||
		(m.headerTracks > 1 && m.headerSegments == 1 && m.headerLastAlbum != "")
}

// playlistRow represents a single line in a track list, which can be either
// an album separator header or an actual track.
type playlistRow struct {
	Index int            // index into the original track list; -1 for headers
	Track playlist.Track // only populated if Index >= 0
	Album string         // only populated for headers (Index == -1)
	Year  int            // only populated for headers (Index == -1)
}

// playlistRows returns an iterator over tracks and their injected album headers,
// starting from the given scroll position. It accounts for "sticky" headers
// (showing the header for an album even if we scrolled into the middle of it).
func (m Model) playlistRows(tracks []playlist.Track, scroll int, showHeaders bool) iter.Seq[playlistRow] {
	return func(yield func(playlistRow) bool) {
		if len(tracks) == 0 || scroll < 0 || scroll >= len(tracks) {
			return
		}

		prevAlbum := ""
		if scroll > 0 {
			prevAlbum = tracks[scroll-1].Album
		}

		for i := scroll; i < len(tracks); i++ {
			t := tracks[i]

			if showHeaders {
				// Sticky header when the viewport opens mid-album.
				if i == scroll && t.Album != "" && t.Album == prevAlbum {
					if !yield(playlistRow{Index: -1, Album: t.Album, Year: t.Year}) {
						return
					}
				}

				// Suppress a blank closing separator at the very top of the view.
				if t.Album != prevAlbum && (t.Album != "" || i > scroll) {
					if !yield(playlistRow{Index: -1, Album: t.Album, Year: t.Year}) {
						return
					}
				}
			}

			if !yield(playlistRow{Index: i, Track: t}) {
				return
			}
			prevAlbum = t.Album
		}
	}
}

// searchOverlayRow is one rendered row of the provider search results: a section
// separator when Index is negative, otherwise the result at Index.
type searchOverlayRow struct {
	Index   int
	Track   playlist.Track
	Section string
}

// searchOverlaySection names the section a search result belongs to. Albums are
// placeholders that expand into a record, and the feed of a podcast is a show;
// everything else plays as-is.
func searchOverlaySection(t playlist.Track) string {
	switch {
	case t.IsPodcastShow():
		return "Podcasts"
	case t.IsAlbum() && t.Feed:
		return "Shows"
	case t.IsAlbum():
		return "Albums"
	}
	return "Tracks"
}

// albumNoun names one album of a provider search in a message.
func albumNoun(album playlist.Track) string {
	if album.Feed || album.IsPodcastShow() {
		return "show"
	}
	return "album"
}

// searchOverlayRows walks the search results from scroll, emitting a separator
// whenever the section changes, plus a sticky one at the top of the viewport so
// the section stays named while scrolling through a long run of results.
func searchOverlayRows(results []playlist.Track, scroll int) iter.Seq[searchOverlayRow] {
	return func(yield func(searchOverlayRow) bool) {
		if len(results) == 0 || scroll < 0 || scroll >= len(results) {
			return
		}

		prev := ""
		for i := scroll; i < len(results); i++ {
			section := searchOverlaySection(results[i])
			if section != prev {
				if !yield(searchOverlayRow{Index: -1, Section: section}) {
					return
				}
			}
			if !yield(searchOverlayRow{Index: i, Track: results[i]}) {
				return
			}
			prev = section
		}
	}
}

// searchOverlayRowsToCursor counts rendered rows from scroll to cursor inclusive,
// separators included, so scrolling can account for the space they take.
func searchOverlayRowsToCursor(results []playlist.Track, scroll, cursor int) int {
	if len(results) == 0 || scroll < 0 || cursor < scroll || cursor >= len(results) {
		return 0
	}
	rows := 0
	for row := range searchOverlayRows(results, scroll) {
		rows++
		if row.Index == cursor {
			break
		}
	}
	return rows
}

// albumSeparatorRows counts rendered rows between scroll and cursor (inclusive)
// in a playlist view that emits an album-separator row whenever the album
// changes. Streaming tracks are treated as not contributing a separator,
// matching the renderer.
func (m Model) albumSeparatorRows(tracks []playlist.Track, scroll, cursor int, showHeaders bool) int {
	if len(tracks) == 0 || scroll < 0 || cursor < scroll || cursor >= len(tracks) {
		return 0
	}
	if !showHeaders {
		return cursor - scroll + 1
	}

	rows := 0
	for row := range m.playlistRows(tracks, scroll, showHeaders) {
		rows++
		if row.Index == cursor {
			break
		}
	}
	return rows
}

// separatorLine pads or truncates an unstyled separator to exactly width
// cells. The caller styles the result, so the "─" fill is added bare; use
// fillSeparator for a line that is already rendered.
func separatorLine(line string, width int) string {
	if width <= 0 {
		return ""
	}
	switch w := lipgloss.Width(line); {
	case w < width:
		return line + strings.Repeat("─", width-w)
	case w > width:
		return bidi.Truncate(line, width, "")
	default:
		return line
	}
}

// fillSeparator extends an already-styled separator with dim "─" fill to
// exactly width cells, clipping it instead when it is longer. separatorLine
// cannot do this job: it appends bare runes, which on a pre-rendered line show
// up in the terminal's default foreground rather than continuing the dim rule
// they are extending.
func fillSeparator(line string, width int) string {
	if width <= 0 {
		return ""
	}
	w := lipgloss.Width(line)
	if w < width {
		return line + dimStyle.Render(strings.Repeat("─", width-w))
	}
	if w == width {
		return line
	}
	return ansi.Truncate(line, width, "")
}

// labeledSeparator builds a labeled separator line width cells wide.
func labeledSeparator(indent, label string, width int) string {
	return separatorLine(indent+"── "+fieldText(label)+" ", width)
}

// albumSeparator builds an album separator line.
func (m Model) albumSeparator(album string, year int) string {
	if album == "" {
		return dimStyle.Render(strings.Repeat("─", m.layout.panelWidth))
	}
	label := fieldText(album)
	if year != 0 {
		label += fmt.Sprintf(" (%d)", year)
	}
	return dimStyle.Render(separatorLine("── "+label+" ", m.layout.panelWidth))
}

// navScrollItems renders a filtered or unfiltered scrolled list for nav browsers.
// labelFn returns clean text.
func (m Model) navScrollItems(total int, labelFn func(int) string) []string {
	maxVisible := m.effectivePlaylistVisible()

	useFilter := len(m.navBrowser.searchIdx) > 0 || m.navBrowser.search != ""
	scroll := m.navBrowser.scroll

	var lines []string
	rendered := 0

	if useFilter {
		for j := scroll; j < len(m.navBrowser.searchIdx) && rendered < maxVisible; j++ {
			idx := m.navBrowser.searchIdx[j]
			if idx < 0 || idx >= total {
				continue
			}
			label := labelFn(idx)
			lines = append(lines, m.cursorLine(label, j == m.navBrowser.cursor))
			rendered++
		}
	} else {
		for i := scroll; i < total && rendered < maxVisible; i++ {
			label := labelFn(i)
			lines = append(lines, m.cursorLine(label, i == m.navBrowser.cursor))
			rendered++
		}
	}

	return padLines(lines, maxVisible, rendered)
}
