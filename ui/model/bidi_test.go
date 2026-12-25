package model

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/lyrics"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/ui"
)

// arTitle is عمرو دياب and arSong is سلام, which holds a lam-alef. Their visual
// forms are what a terminal without right-to-left support must get.
const (
	arTitle  = "\u0639\u0645\u0631\u0648 \u062F\u064A\u0627\u0628"
	arTitleV = "\uFE8F\uFE8E\uFEF3\uFEA9 \uFEED\uFEAE\uFEE4\uFECB"
	arSong   = "\u0633\u0644\u0627\u0645"
	arSongV  = "\uFEE1\uFEFC\uFEB3"
)

func bidiModel(t *testing.T, w, h int) Model {
	t.Helper()
	m := newInlineOverlayModel(t, w, h)
	m.playlist.Replace([]playlist.Track{
		{Path: "/a", Title: arTitle, Artist: arSong, Album: arSong, Year: 2024, DurationSecs: 225},
		{Path: "/b", Title: arSong, Album: arTitle, DurationSecs: 61},
		{Path: "/c", Title: arTitle + " " + arSong, Restricted: true, DurationSecs: 3700, UserRating: 4},
		{Path: "/d", Title: "2024 " + arTitle, DurationSecs: 75},
		{Path: "/e", Title: "Plain", Artist: arTitle, DurationSecs: 5},
		{Path: "/f", Title: arSong, Unplayable: true},
	})
	m.hasArtists = true
	m.SetBidi(true)
	m.refreshChrome()
	return m
}

func frameLines(m Model) []string { return strings.Split(ansi.Strip(m.View().Content), "\n") }

func hasLine(lines []string, parts ...string) bool {
	return slices.ContainsFunc(lines, func(line string) bool {
		for _, part := range parts {
			_, after, ok := strings.Cut(line, part)
			if !ok {
				return false
			}
			line = after
		}
		return true
	})
}

func TestViewShowsRightToLeftTitles(t *testing.T) {
	m := bidiModel(t, 80, 24)
	lines := frameLines(m)
	for _, parts := range [][]string{
		{" 1. ", arSongV, arTitleV, "3:45"},
		{" 2. ", arSongV, "1:01"},
		{" 3. ", arSongV + " " + arTitleV, " [E]", "1:01:40"},
		{" 4. ", arTitleV + " 2024", "1:15"},
		{" 5. ", arTitleV, "Plain", "0:05"},
		{"♫ ", arTitleV},
	} {
		if !hasLine(lines, parts...) {
			t.Errorf("no line has %q in:\n%s", parts, strings.Join(lines, "\n"))
		}
	}

	m.SetBidi(false)
	if lines := frameLines(m); !hasLine(lines, " 1. ", arTitle, "3:45") {
		t.Errorf("the frame for a terminal that orders text is not logical:\n%s", strings.Join(lines, "\n"))
	}
}

// In a narrow list the artist has no column. The separator must stay between a
// right-to-left artist and the title.
func TestNarrowRowKeepsTheArtistSeparator(t *testing.T) {
	for _, tt := range []struct{ artist, title, want string }{
		{arTitle, arSong, arTitleV + " \u00B7 " + arSongV},
		{arTitle, "Plain", arTitleV + " \u00B7 Plain"},
		{"Plain", arSong, "Plain \u00B7 " + arSongV},
	} {
		for _, query := range []string{"", tt.artist} {
			m := bidiModel(t, 44, 24)
			track := playlist.Track{Path: "/n", Title: tt.title, Artist: tt.artist, DurationSecs: 61}
			row := m.trackLine(track, trackRow{number: 1, digits: 1, query: query})
			got := ansi.Strip(bidi.Frame(row))
			if !strings.Contains(got, " 1. "+tt.want) || !strings.HasSuffix(got, " 1:01") {
				t.Errorf("query %q: row = %+q, want %+q", query, got, tt.want)
			}
		}
	}
}

// chromeColumns finds each word of line that has a Latin letter or a digit,
// with its column. The test titles have none, so these words are UI text.
var chromeWord = regexp.MustCompile(`[!-~]*[A-Za-z0-9][!-~]*`)

func chromeColumns(line string) []string {
	var out []string
	for _, at := range chromeWord.FindAllStringIndex(line, -1) {
		out = append(out, fmt.Sprintf("%d:%s", ansi.StringWidth(line[:at[0]]), line[at[0]:at[1]]))
	}
	return out
}

type bidiScreen struct {
	name string
	set  func(m *Model)
}

// bidiScreens returns the screens that put a name next to a number, a label, a
// count or a key. They show the two names.
func bidiScreens(name, other string) ([]playlist.Track, []bidiScreen) {
	info := []playlist.PlaylistInfo{
		{ID: "1", Name: name, TrackCount: 12, DurationSecs: 3720},
		{ID: "2", Name: other, TrackCount: 1, DirSourceCount: 2},
	}
	tracks := []playlist.Track{
		{Path: "/a", Title: name, Artist: other, Album: other, Year: 1999, DurationSecs: 225},
		{Path: "/b", Title: other, Album: name, DurationSecs: 61, Restricted: true},
		{Path: "/c", Title: name, DurationSecs: 9, Unplayable: true},
	}
	return tracks, []bidiScreen{
		{"playlist", func(m *Model) {}},
		{"playlist with headers", func(m *Model) { m.showAlbumHeaders = true }},
		{"auto-save badge", func(m *Model) { m.loadedPlaylist = name; m.localProvider = m.provider }},
		{"playlist filter", func(m *Model) {
			m.search.active = true
			m.search.query = name
			m.search.results = []int{0, 1, 2}
		}},
		{"queue", func(m *Model) {
			for i := range 3 {
				m.playlist.Queue(i)
			}
			m.queue.visible = true
		}},
		{"track info", func(m *Model) { m.info.visible = true }},
		{"metadata", func(m *Model) { m.showMetadata = true }},
		{"stream title", func(m *Model) {
			m.playlist.Replace([]playlist.Track{{Path: "http://x", Title: name, Stream: true}})
			m.streamTitle = other
		}},
		{"provider list", func(m *Model) {
			m.focus = focusProvider
			m.provPane.setLists(info)
		}},
		{"provider list, active row", func(m *Model) {
			m.focus = focusProvider
			m.provPane.setLists(info)
			m.activeProviderPlaylistID = "2"
		}},
		{"chat picker", func(m *Model) {
			m.focus = focusProvider
			m.provPane.setLists(info)
			m.provPane.picking = true
			m.provPane.picked = map[string]bool{"1": true}
		}},
		{"provider filter", func(m *Model) {
			m.focus = focusProvider
			m.provPane.setLists(info)
			m.provSearch.active = true
			m.provSearch.query = other
			m.provSearch.results = []int{0, 1}
		}},
		{"playlist manager", func(m *Model) {
			m.plManager.visible = true
			m.plManager.playlists = info
		}},
		{"playlist manager, delete", func(m *Model) {
			m.plManager.visible = true
			m.plManager.playlists = info
			m.plManager.confirmDel = true
		}},
		{"playlist manager, filter", func(m *Model) {
			m.plManager.visible = true
			m.plManager.playlists = info
			m.plManager.filter = other
			m.plManager.filtered = []int{1}
		}},
		{"playlist manager, no match", func(m *Model) {
			m.plManager.visible = true
			m.plManager.playlists = info
			m.plManager.filter = other
		}},
		{"playlist manager, no track match", func(m *Model) {
			m.plManager.visible = true
			m.plManager.screen = plMgrScreenTracks
			m.plManager.tracks = tracks
			m.plManager.filter = other
		}},
		{"playlist manager, loading", func(m *Model) {
			m.plManager.visible = true
			m.plManager.loading = name
		}},
		{"playlist manager, reloading", func(m *Model) {
			m.plManager.visible = true
			m.plManager.screen = plMgrScreenTracks
			m.plManager.selPlaylist = name
			m.plManager.reloading = true
		}},
		{"playlist manager, tracks", func(m *Model) {
			m.plManager.visible = true
			m.plManager.screen = plMgrScreenTracks
			m.plManager.selPlaylist = name
			m.plManager.tracks = tracks
			m.plManager.marked = map[int]bool{1: true}
			m.plManager.sortMode = 1
			m.plManager.showAlbumHeaders = true
		}},
		{"playlist manager, folders", func(m *Model) {
			m.plManager.visible = true
			m.plManager.screen = plMgrScreenDirs
			m.plManager.selPlaylist = name
			m.plManager.dirs = []playlist.DirSource{{Path: other, Recursive: true}, {Path: name}}
		}},
		{"playlist manager, rename", func(m *Model) {
			m.plManager.visible = true
			m.plManager.screen = plMgrScreenRename
			m.plManager.renameOldName = name
			m.plManager.renameName = other
		}},
		{"playlist picker", func(m *Model) {
			m.plPicker.visible = true
			m.plPicker.playlists = info
			m.plPicker.tracks = tracks[:1]
		}},
		{"artists", func(m *Model) {
			m.navBrowser.visible = true
			m.navBrowser.mode = navBrowseModeByArtist
			m.navBrowser.artists = []provider.ArtistInfo{{Name: name, AlbumCount: 3}, {Name: other, AlbumCount: 12}}
		}},
		{"albums", func(m *Model) {
			m.navBrowser.visible = true
			m.navBrowser.mode = navBrowseModeByArtistAlbum
			m.navBrowser.screen = navBrowseScreenAlbums
			m.navBrowser.selArtist.Name = other
			m.navBrowser.albums = []provider.AlbumInfo{{Name: name, Artist: other, Year: 2001}, {Name: other, Artist: name}}
		}},
		{"album tracks", func(m *Model) {
			m.navBrowser.visible = true
			m.navBrowser.mode = navBrowseModeByAlbum
			m.navBrowser.screen = navBrowseScreenTracks
			m.navBrowser.selAlbum.Name = name
			m.navBrowser.tracks = tracks
			m.navBrowser.search = other
			m.navBrowser.searchIdx = []int{0, 1, 2}
		}},
		{"browser filter", func(m *Model) {
			m.navBrowser.visible = true
			m.navBrowser.mode = navBrowseModeByArtist
			m.navBrowser.searching = true
			m.navBrowser.search = name
			m.navBrowser.searchIdx = []int{0}
			m.navBrowser.artists = []provider.ArtistInfo{{Name: name, AlbumCount: 3}}
		}},
		{"genres", func(m *Model) {
			m.navBrowser.visible = true
			m.navBrowser.mode = navBrowseModeByGenre
			m.navBrowser.genres = []provider.GenreInfo{{Name: name, Group: other}}
		}},
		{"files", func(m *Model) {
			m.fileBrowser.visible = true
			m.fileBrowser.dir = "/" + name
			m.fileBrowser.selected = map[string]bool{"/x": true}
			m.fileBrowser.entries = []fbEntry{{name: name, path: "/x", isAudio: true}, {name: other, path: "/y", isDir: true}}
		}},
		{"subscriptions", func(m *Model) {
			m.subs.visible = true
			m.subs.shows = []provider.SubscriptionInfo{{Name: name, Author: other}}
		}},
		{"lyrics", func(m *Model) {
			m.lyrics.visible = true
			m.lyrics.lines = []lyrics.Line{{Text: name}, {Text: other}}
		}},
		{"online results", func(m *Model) {
			m.netSearch.active = true
			m.netSearch.screen = netSearchResults
			m.netSearch.results = tracks
		}},
		{"online search", func(m *Model) { m.netSearch.active = true; m.netSearch.query = name }},
		{"catalog results", func(m *Model) {
			m.searchOverlay.visible = true
			m.searchOverlay.screen = searchOverlayResults
			m.searchOverlay.results = tracks
		}},
		{"new playlist", func(m *Model) {
			m.searchOverlay.visible = true
			m.searchOverlay.screen = searchOverlayNewName
			m.searchOverlay.newName = other
		}},
		{"address", func(m *Model) { m.urlInput.active = true; m.urlInput.input = name }},
		{"devices", func(m *Model) {
			m.devicePicker.visible = true
			m.devicePicker.devices = []player.AudioDevice{{Name: name, Active: true}, {Name: other}}
		}},
		{"plugin selector", func(m *Model) {
			m.pluginSelect = newPluginSelectState(PluginSelectMsg{Title: name, Options: []string{other, name}}, 1)
		}},
		{"status", func(m *Model) {
			m.status.Showf(statusTTLLong, "Added %d to %q, skipped %d. Playing: %s (+%d queued)", 3, name, 2, other, 4)
		}},
		{"error", func(m *Model) { m.status.Errorf(statusTTLLong, "%s: %s", name, fmt.Errorf("HTTP 12 %s", other)) }},
		{"restore", func(m *Model) { m.listening.restoreName = name }},
	}
}

func openBidiScreen(t *testing.T, w, h int, tracks []playlist.Track, screen bidiScreen) Model {
	t.Helper()
	m := bidiModel(t, w, h)
	m.provider = &stateProv{}
	m.playlist.Replace(tracks)
	screen.set(&m)
	m.refreshChrome()
	m.recomputeLayout()
	return m
}

// A title that holds two spaces or a separator of the UI is still one text.
func TestTitleWithSeparatorsIsOneText(t *testing.T) {
	const name, other = arTitle + "  \u2502 " + arSong, arSong + " \u00B7 " + arTitle
	tracks, screens := bidiScreens(name, other)
	for _, screen := range screens {
		t.Run(screen.name, func(t *testing.T) {
			m := openBidiScreen(t, 120, 32, tracks, screen)
			got := ansi.Strip(m.View().Content)
			m.SetBidi(false)
			logical := ansi.Strip(m.View().Content)
			shown := 0
			for _, title := range []string{name, other} {
				visual, _ := bidi.Visual(title)
				n := strings.Count(logical, title)
				if screen.name == "metadata" || screen.name == "track info" {
					n = min(n, 1) // These views collapse spaces in a value.
				}
				shown += n
				if g := strings.Count(got, visual); g < n {
					t.Errorf("%d of %d rows show %q:\n%s", g, n, visual, got)
				}
			}
			if shown == 0 {
				t.Fatalf("the screen shows no title:\n%s", logical)
			}
		})
	}
}

// The now-playing row and the list show one title in the same order.
func TestMarqueeAgreesWithTheList(t *testing.T) {
	for _, title := range []string{
		arTitle + "  " + arSong + " \u2502 " + arTitle + " \u00B7 " + arSong,
		arTitle + " \u2500 " + arSong + restrictedViewSuffix,
		"2024 " + arTitle + restrictedViewSuffix,
		"Song  " + arTitle + " \u00B7 12",
	} {
		list := strings.TrimSpace(bidi.Frame(titleField(title)))
		m := Model{bidi: true}
		if got := strings.TrimSpace(bidi.Frame(m.marquee(title, 100))); got != list {
			t.Errorf("fitting row = %+q, want %+q", got, list)
		}
		// Each window of the scrolling row is a part of the same text.
		list = strings.Replace(list, " "+restrictedViewSuffix, restrictedViewSuffix, 1)
		for tick := range 60 {
			m.titleOff = tick
			window := bidi.Strip(m.marquee(title, 8))
			loop := bidi.Strip(list) + marqueeGap
			if !strings.Contains(strings.Repeat(loop, 3), window) {
				t.Errorf("window %+q is no part of %+q", window, loop)
			}
		}
	}
}

// Every screen must keep the numbers, labels, counts and keys beside a name in
// their columns.
func TestRightToLeftTextKeepsColumns(t *testing.T) {
	tracks, screens := bidiScreens(arTitle, arSong)
	for _, size := range [][2]int{{120, 32}, {80, 24}, {56, 16}, {40, 10}} {
		for _, screen := range screens {
			t.Run(fmt.Sprintf("%s %dx%d", screen.name, size[0], size[1]), func(t *testing.T) {
				m := openBidiScreen(t, size[0], size[1], tracks, screen)

				converted := m.View().Content
				got := strings.Split(ansi.Strip(converted), "\n")
				m.SetBidi(false)
				logical := m.View().Content
				want := strings.Split(ansi.Strip(logical), "\n")

				if !bidi.HasRTL(logical) {
					t.Fatalf("the screen shows no title:\n%s", ansi.Strip(logical))
				}
				if strings.ContainsFunc(converted+logical, bidi.IsMark) {
					t.Error("a mark reached the terminal")
				}
				if len(got) != len(want) {
					t.Fatalf("%d lines, want %d", len(got), len(want))
				}
				for i := range got {
					if g, w := ansi.StringWidth(got[i]), ansi.StringWidth(want[i]); g != w {
						t.Errorf("line %d has width %d, want %d: %q", i, g, w, got[i])
					}
					if g, w := chromeColumns(got[i]), chromeColumns(want[i]); !slices.Equal(g, w) {
						t.Errorf("UI text moved\nlogical %q\nvisual  %q\ngot  %v\nwant %v", want[i], got[i], g, w)
					}
				}
			})
		}
	}
}

// Untrusted text cannot make a mark, so a title cannot end its own field.
func TestTitleCannotForgeAField(t *testing.T) {
	plain, forged := bidiModel(t, 80, 24), bidiModel(t, 80, 24)
	title := "2024 " + arTitle
	plain.playlist.Replace([]playlist.Track{{Path: "/a", Title: title, DurationSecs: 9}})
	forged.playlist.Replace([]playlist.Track{{Path: "/a", Title: "2024" + bidi.Boundary + " \u202D" + arTitle + "\u202C", DurationSecs: 9}})
	plain.status.Showf(statusTTLLong, "Playing: %s (%d)", title, 3)
	forged.status.Showf(statusTTLLong, "Playing: %s (%d)", "2024"+bidi.Boundary+" \u202D"+arTitle, 3)
	if got, want := frameLines(forged), frameLines(plain); !slices.Equal(got, want) {
		t.Errorf("frame:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestMarqueeRightToLeft(t *testing.T) {
	const width = 12
	long := arTitle + " " + arSong + " " + arTitle
	// A letter with a mark must stay one cluster in each window.
	marked := strings.ReplaceAll(long, "\u0645", "\u0645\u064E")
	tests := []struct {
		name, title string
		rtl         bool
	}{
		{"right to left", long, true},
		{"marks", marked, true},
		{"digits first", "2024 " + long, true},
		{"mixed", "Amr Diab - " + long + " (Live)", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source, rtl := bidi.Visual(tt.title + marqueeGap)
			if rtl != tt.rtl {
				t.Fatalf("rtl = %t, want %t", rtl, tt.rtl)
			}
			cycle := lipgloss.Width(source)
			window := func(tick int) string {
				m := Model{titleOff: tick, bidi: true}
				raw := m.marquee(tt.title, width)
				if got := lipgloss.Width(raw); got != width {
					t.Fatalf("tick %d: width = %d, want %d: %+q", tick, got, width, raw)
				}
				got := bidi.Frame("♫ " + raw)
				if got != "♫ "+bidi.Strip(raw) {
					t.Fatalf("tick %d: Frame changed the window %+q to %+q", tick, raw, got)
				}
				return bidi.Strip(raw)
			}

			first := window(0)
			if rtl && !strings.HasSuffix(source, first) || !rtl && !strings.HasPrefix(source, first) {
				t.Errorf("the first window %+q is not the start of %+q", first, source)
			}
			for tick := range marqueeHoldTicks + 1 {
				if got := window(tick); got != first {
					t.Errorf("tick %d: window moved during the hold", tick)
				}
			}
			for tick := marqueeHoldTicks; tick < marqueeHoldTicks+cycle; tick++ {
				before, after := window(tick), window(tick+1)
				if tick+1 == marqueeHoldTicks+cycle {
					after = first
				}
				// Each step moves one cell, and the text keeps its order.
				a, b := ansi.Cut(before, 0, width-1), ansi.Cut(after, 1, width)
				if !rtl {
					a, b = ansi.Cut(before, 1, width), ansi.Cut(after, 0, width-1)
				}
				if a != b {
					t.Fatalf("tick %d: %+q does not follow %+q", tick+1, after, before)
				}
				if r := []rune(before); r[0] == '\u064E' {
					t.Fatalf("tick %d: the window starts with a mark: %+q", tick, before)
				}
			}
			if got := window(marqueeHoldTicks + cycle); got != first {
				t.Errorf("the cycle does not restart: %+q, want %+q", got, first)
			}
		})
	}

	t.Run("wide glyph at the edge", func(t *testing.T) {
		title := "\u5929\u4F7F\u306E" + long
		for tick := range 100 {
			if got := lipgloss.Width((Model{titleOff: tick, bidi: true}).marquee(title, width)); got != width {
				t.Fatalf("tick %d: width = %d, want %d", tick, got, width)
			}
		}
	})
	t.Run("fits after joining", func(t *testing.T) {
		if got, want := (Model{bidi: true}).marquee(arSong, 3), bidi.Window(arSongV); got != want {
			t.Errorf("marquee = %+q, want %+q", got, want)
		}
	})
	t.Run("off", func(t *testing.T) {
		if got, want := (Model{}).marquee(long, width), scrollTrackName(long, width, 0); bidi.Strip(got) != want {
			t.Errorf("marquee = %+q, want %+q", got, want)
		}
	})
}

// The cursor stands where the next letter goes: before the text at its right
// end, between two letters, and after the text at its left end.
func TestRightToLeftInputCursor(t *testing.T) {
	const alef, beh, dal = "\u0627", "\u0628", "\u062F"
	value := alef + beh + dal
	tests := []struct {
		name   string
		cursor int
		want   string
	}{
		{"start", 0, "\uFEAA\uFE91\uFE8D_"},
		{"middle", 4, "\uFEA9_\uFE8F\uFE8D"},
		{"end", 6, "_\uFEAA\uFE91\uFE8D"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := bidiModel(t, 80, 24)
			m.urlInput.active, m.urlInput.input = true, value
			m.textInput = textEditor{field: "url", cursor: tt.cursor}
			if lines := frameLines(m); !hasLine(lines, "  Load URL: "+tt.want) {
				t.Errorf("no prompt %q in:\n%s", tt.want, strings.Join(lines, "\n"))
			}
			m.urlInput.active = false
			m.netSearch.active, m.netSearch.query = true, value
			m.textInput = textEditor{field: "net-search", cursor: tt.cursor}
			if lines := frameLines(m); !hasLine(lines, "[Search: YouTube] "+tt.want+"  ", "Esc") {
				t.Errorf("no filter %q in:\n%s", tt.want, strings.Join(lines, "\n"))
			}
		})
	}
}

// A search match underlines the letters that match after they are reordered.
func TestRightToLeftMatchUnderline(t *testing.T) {
	m := bidiModel(t, 80, 24)
	m.search.active, m.search.query, m.search.results = true, "\u062F\u064A", []int{0}
	if got, want := m.View().Content, "\uFE8F\uFE8E\x1b[4m\uFEF3\uFEA9\x1b[24m \uFEED"; !strings.Contains(got, want) {
		t.Errorf("no %+q in %+q", want, got)
	}
}

// A match in the restricted mark leaves the mark after the title.
func TestRestrictedMarkStaysAfterTheTitle(t *testing.T) {
	m := bidiModel(t, 80, 24)
	track := playlist.Track{Path: "/r", Title: arTitle, Artist: "E", Restricted: true, DurationSecs: 61}
	for _, query := range []string{"", "E"} {
		row := ansi.Strip(bidi.Frame(m.trackLine(track, trackRow{number: 1, digits: 1, query: query})))
		if !strings.Contains(row, arTitleV+" [E]") {
			t.Errorf("query %q: row = %+q", query, row)
		}
	}
}

// Only the frame changes. The window title and the state of remote control keep
// the title as the source sent it.
func TestRightToLeftTextStaysLogicalOutsideTheFrame(t *testing.T) {
	m := bidiModel(t, 80, 24)
	engine := m.player.(*playbackFakeEngine)
	engine.playing = true
	m.playlist.Replace([]playlist.Track{{Path: "https://www.youtube.com/watch?v=x", Title: arTitle, Stream: true}})
	m.playingTrack, _ = m.playlist.Track(0)
	m.playingTrackStarted = true
	m.termTitle.introActive = false

	view := m.View()
	if !strings.Contains(view.Content, arTitleV) || bidi.HasRTL(strings.ReplaceAll(view.Content, arTitleV, "")) {
		t.Errorf("the frame does not show the joined title: %+q", view.Content)
	}
	if !strings.Contains(view.WindowTitle, arTitle) {
		t.Errorf("window title = %+q, want %+q in it", view.WindowTitle, arTitle)
	}
	state, err := json.Marshal(m.ipcState())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(state), arTitle) || strings.Contains(string(state), "\uFE8E") {
		t.Errorf("state = %s", state)
	}
	if track, _ := m.playlist.Track(0); track.Title != arTitle {
		t.Errorf("title = %+q", track.Title)
	}
}

func TestViewKeepsOtherTextAsItIs(t *testing.T) {
	m := newInlineOverlayModel(t, 100, 30)
	m.vis.Mode = ui.VisBars
	m.playlist.Replace([]playlist.Track{
		{Path: "/a", Title: "天使のテーゼ", Artist: "高橋洋子", DurationSecs: 245},
		{Path: "/b", Title: "Café \U0001F468\u200D\U0001F469\u200D\U0001F467", DurationSecs: 3},
	})
	m.refreshChrome()
	want := m.View().Content
	m.SetBidi(true)
	if got := m.View().Content; got != want {
		t.Errorf("frame = %+q, want %+q", got, want)
	}
}

// Each row of a value in the track info keeps the order that the complete value
// gives it, also a row without right-to-left text.
func TestInfoRowsKeepTheOrderOfTheValue(t *testing.T) {
	m := bidiModel(t, 80, 24)
	m.layout.panelWidth = len("  Title: ") + 9
	m.playlist.Replace([]playlist.Track{{Path: "/a", Title: arTitle + " 123 Ab"}})
	indent := strings.Repeat(" ", len("  Title: "))
	for _, tt := range []struct {
		bidi bool
		want []string
	}{
		{true, []string{"  Title: " + arTitleV, indent + "Ab 123"}},
		{false, []string{"  Title: " + arTitle, indent + " 123 Ab"}},
	} {
		m.SetBidi(tt.bidi)
		got := strings.Split(ansi.Strip(bidi.Display(strings.Join(m.infoLines(), "\n"), tt.bidi)), "\n")
		if len(got) < 2 || !slices.Equal(got[:2], tt.want) {
			t.Errorf("bidi %v: rows = %+q, want %+q", tt.bidi, got, tt.want)
		}
	}
}

// BenchmarkBidiView compares a complete View with and without the conversion.
// The spectrum changes between two frames, as it does during playback.
func BenchmarkBidiView(b *testing.B) {
	for _, size := range [][2]int{{80, 24}, {160, 48}} {
		for _, content := range []struct {
			name string
			rtl  int
		}{{"plain", 0}, {"rtl_title", 1}, {"rtl_list", 200}} {
			for _, on := range []bool{false, true} {
				b.Run(fmt.Sprintf("%dx%d/%s/on=%t", size[0], size[1], content.name, on), func(b *testing.B) {
					m := newBenchmarkPlaybackModel(200)
					tracks := m.playlist.Tracks()
					for i := range content.rtl {
						tracks[i].Title, tracks[i].Artist = fmt.Sprintf("%s %d", arTitle, i), arSong
					}
					m.playlist.Replace(tracks)
					m.setPlaybackTrack(tracks[0])
					m.width, m.height = size[0], size[1]
					m.SetBidi(on)
					m.recomputeLayout()
					m.refreshChrome()
					if got := bidi.HasRTL(m.View().Content); got != (content.rtl > 0) {
						b.Fatalf("frame has right-to-left text: %t", got)
					}
					b.ReportAllocs()
					for b.Loop() {
						_ = m.View()
					}
				})
			}
		}
	}
}
