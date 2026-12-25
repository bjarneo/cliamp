package model

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/playlist"
)

func cursorCell(selected bool) string {
	if selected {
		return playlistSelectedStyle.Render(cursorMarker)
	}
	return " "
}

func (m *Model) trackMarkers(index int, track playlist.Track, cols markerColumns, playing bool) string {
	state := " "
	switch {
	case track.Unplayable:
		state = playlistUnavailableStyle.Render("!")
	case playing && m.isPaused():
		state = playlistActiveStyle.Render("⏸")
	case playing:
		state = playlistActiveStyle.Render("▶")
	}
	queue := repeatSpaces(cols.queueWidth)
	if pos := m.playlist.QueuePosition(index); pos > 0 {
		text := "Q" + strconv.Itoa(pos)
		queue = activeToggle.Render(text) + repeatSpaces(cols.queueWidth-len(text))
	}
	favorite := " "
	if m.playlistTrackFavorited(track) {
		favorite = favMarkerStyle.Render(favHeart)
	}
	return state + queue + favorite
}

type trackRow struct {
	markers                        string
	number, digits                 int
	selected, playing, albumHeader bool
	sharedArtist, artistColumn     bool
	query                          string
}

// trackLine keeps the title and duration in the same columns in the playlist,
// filtered results and queue. Give the title priority over a long artist name.
func (m *Model) trackLine(track playlist.Track, row trackRow) string {
	style, artistStyle := playlistItemStyle, playlistItemStyle
	switch {
	case track.Unplayable:
		style, artistStyle = playlistUnavailableStyle, playlistUnavailableStyle
	case row.playing:
		style = playlistActiveStyle
	case row.selected:
		style = playlistSelectedStyle
	}
	w := m.layout.panelWidth
	num := " "
	if row.number > 0 {
		num = fmt.Sprintf(" %0*d. ", row.digits, row.number)
	}
	secs := track.KnownDurationSecs()
	if secs <= 0 {
		secs = playlist.KnownSecs(m.listening.lengths[track.Path])
	}
	if dur := playlist.KnownDuration(m.cachedDur); row.playing && dur > 0 && !m.buffering {
		secs = int(dur / time.Second)
	}
	clock := formatTrackTime(secs)
	room := w - 1 - lipgloss.Width(row.markers) - len(num)
	if clock != "" {
		room -= len(clock) + 1
	}
	name := trackViewName(track)
	filename := false
	if file := m.trackFilename(track); file != "" {
		name, filename = file, true
	}
	// The gap stays outside the field of the artist, so it keeps its place
	// after a right-to-left name.
	artist, gap := "", ""
	column := !filename && w >= 44 && !row.sharedArtist && (row.artistColumn || track.Artist != "")
	artistWidth := min(24, (w-12)/3)
	if !filename && track.Artist != "" && track.Title != "" {
		performer := terminalText(track.Artist)
		if title, ok := strings.CutPrefix(name, performer+" - "); ok {
			available := room - lipgloss.Width(title) - 3
			switch {
			case row.sharedArtist:
			case column:
				artist = truncate(performer, artistWidth)
			case available >= 6 || available >= lipgloss.Width(performer):
				artist, gap = truncate(performer, available), " · "
			}
			name = title
		} else {
			column = false // Episode titles already omit the show name.
		}
	}
	// Without an artist, a long title starts in the artist column.
	if pad := artistWidth + 2 - lipgloss.Width(artist); column && (artist != "" || lipgloss.Width(name) <= room-pad) {
		gap = repeatSpaces(pad)
	}
	room -= lipgloss.Width(artist) + lipgloss.Width(gap)
	name = truncate(name, room)
	remaining := room - lipgloss.Width(name)
	extra := ""
	if track.Unplayable && remaining >= len(" (unavailable)") {
		extra = " (unavailable)"
	} else if !filename && !row.albumHeader && w >= 56 && remaining >= 7 && track.Album != "" && track.Album != track.Artist && track.Album != track.Title {
		extra = " · " + bidi.Field(truncate(terminalText(track.Album), remaining-3))
	}
	line := cursorCell(row.selected) + row.markers + dimStyle.Render(num)
	if artist != "" || gap != "" {
		line += artistStyle.Render(bidi.Field(markMatches(artist, row.query)) + gap)
	}
	line += style.Render(markMatches(titleField(name), row.query))
	if extra != "" {
		extra = markMatches(extra, row.query)
	}
	if clock != "" {
		extra += repeatSpaces(max(1, remaining-lipgloss.Width(extra)+1)) + clock
	}
	if extra != "" {
		line += dimStyle.Render(extra)
	}
	if row.selected {
		return selectedRow(line, w)
	}
	return line
}

// The playlist view lists tracks in play order. While shuffle is on, a view
// row and a track index can differ. m.plCursor holds a track index, so each
// cursor action acts on the track under the cursor. m.plScroll holds a view
// row. The helpers below are the one place that converts between the two.

// shuffleMoveWarning tells the user why Shift+Up and Shift+Down do not move
// a track while shuffle is on.
const shuffleMoveWarning = "Turn off shuffle to move tracks"
const shuffleReverseWarning = "Turn off shuffle to reverse the playlist"
const pagingReverseWarning = "Wait for the playlist to finish loading"

// shuffleHeadersWarning tells the user why Ctrl+H does not show the album
// headers while shuffle is on.
const shuffleHeadersWarning = "Turn off shuffle to show album headers"

// plShowsAlbumHeaders reports whether the playlist view draws album headers.
// In the shuffled play order, the tracks of one album are not next to each
// other, so the headers would split the album. The headers come back when
// shuffle is off.
func (m Model) plShowsAlbumHeaders() bool {
	return m.showAlbumHeaders && !m.playlist.Shuffled()
}

// plCursorRow returns the view row of the playlist cursor.
func (m Model) plCursorRow() int {
	if row := m.playlist.OrderPosition(m.plCursor); row >= 0 {
		return row
	}
	return m.plCursor
}

// setPlCursorRow puts the playlist cursor on the track at the view row and
// scrolls the view to show the cursor.
func (m *Model) setPlCursorRow(row int) {
	if indices, _ := m.playlist.OrderWindow(row, 1); len(indices) == 1 {
		m.plCursor = indices[0]
	} else {
		m.plCursor = row
	}
	m.adjustScroll()
}

// keepPlCursorRow runs change, then puts the playlist cursor back on its
// view row. While shuffle is on, a change to the tracks can move the track
// under the cursor to a different row.
func (m *Model) keepPlCursorRow(change func()) {
	row := m.plCursorRow()
	change()
	if n := m.playlist.Len(); n > 0 {
		m.setPlCursorRow(min(row, n-1))
	}
}
