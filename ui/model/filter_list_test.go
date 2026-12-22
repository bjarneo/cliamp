package model

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
)

func TestFilterListViewCountAndRawIndex(t *testing.T) {
	tests := []struct {
		name      string
		list      filterList
		n         int
		wantCount int
		view      int
		wantRaw   int
		wantOK    bool
	}{
		{name: "unfiltered shows every row", list: filterList{}, n: 4, wantCount: 4, view: 3, wantRaw: 3, wantOK: true},
		{name: "unfiltered row past the end", list: filterList{}, n: 4, wantCount: 4, view: 4},
		{name: "filter maps the view", list: filterList{filter: "a", filtered: []int{1, 3}}, n: 4, wantCount: 2, view: 1, wantRaw: 3, wantOK: true},
		{name: "empty filter field shows its view", list: filterList{filtering: true, filtered: []int{0, 2}}, n: 4, wantCount: 2, view: 1, wantRaw: 2, wantOK: true},
		{name: "filter with no match", list: filterList{filter: "zzz"}, n: 4, wantCount: 0, view: 0},
		{name: "negative view row", list: filterList{filter: "a", filtered: []int{1}}, n: 4, wantCount: 1, view: -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.list.viewCount(tt.n); got != tt.wantCount {
				t.Errorf("viewCount(%d) = %d, want %d", tt.n, got, tt.wantCount)
			}
			raw, ok := tt.list.rawIndex(tt.view, tt.n)
			if ok != tt.wantOK || (ok && raw != tt.wantRaw) {
				t.Errorf("rawIndex(%d, %d) = %d, %t; want %d, %t", tt.view, tt.n, raw, ok, tt.wantRaw, tt.wantOK)
			}
			items := make([]int, tt.n)
			for i := range items {
				items[i] = i
			}
			rows := shownRows(&tt.list, items)
			if len(rows) != tt.wantCount {
				t.Errorf("shownRows = %v, want %d rows", rows, tt.wantCount)
			}
			for view, row := range rows {
				if raw, ok := tt.list.rawIndex(view, tt.n); !ok || raw != row {
					t.Errorf("shownRows[%d] = %d, rawIndex = %d, %t", view, row, raw, ok)
				}
			}
		})
	}
}

func TestFilterListRecomputeKeepsOrderAndResetsCursor(t *testing.T) {
	l := filterList{cursor: 3, scroll: 2, filter: "x"}
	l.recompute(5, func(raw int) bool { return raw%2 == 1 })
	if len(l.filtered) != 2 || l.filtered[0] != 1 || l.filtered[1] != 3 {
		t.Fatalf("filtered = %v, want [1 3]", l.filtered)
	}
	if l.cursor != 0 || l.scroll != 0 {
		t.Fatalf("cursor, scroll = %d, %d; want 0, 0", l.cursor, l.scroll)
	}
}

// filterOverlay opens one overlay that embeds filterList, with 3 rows and the
// cursor on the last row.
type filterOverlay struct {
	name string
	open func() Model
	key  func(*Model, tea.KeyPressMsg) tea.Cmd
	list func(*Model) *filterList
}

func filterOverlays() []filterOverlay {
	return []filterOverlay{
		{
			name: "theme picker",
			open: func() Model {
				m := Model{themes: []theme.Theme{{Name: "Ayu"}, {Name: "Midnight"}}}
				m.themePicker.visible = true
				m.themePicker.cursor = 2
				return m
			},
			key:  (*Model).handleThemeKey,
			list: func(m *Model) *filterList { return &m.themePicker.filterList },
		},
		{
			name: "visualizer picker",
			open: func() Model {
				m := Model{vis: ui.NewVisualizer(44_100)}
				m.visPicker.visible = true
				m.visPicker.modes = []string{"Bars", "Wave", "Scope"}
				m.visPicker.cursor = 2
				return m
			},
			key:  (*Model).handleVisPickerKey,
			list: func(m *Model) *filterList { return &m.visPicker.filterList },
		},
		{
			name: "keymap",
			open: func() Model {
				m := Model{}
				m.keymap.visible = true
				m.keymap.entries = []keymapEntry{{key: "a", action: "One"}, {key: "b", action: "Two"}, {key: "c", action: "Three"}}
				m.keymap.cursor = 2
				return m
			},
			key:  (*Model).handleKeymapKey,
			list: func(m *Model) *filterList { return &m.keymap.filterList },
		},
		{
			name: "file browser",
			open: func() Model {
				m := Model{}
				m.fileBrowser.visible = true
				m.fileBrowser.selected = map[string]bool{}
				m.fileBrowser.entries = []fbEntry{{name: "..", isDir: true, isParent: true}, {name: "a.mp3", isAudio: true}, {name: "b.mp3", isAudio: true}}
				m.fileBrowser.cursor = 2
				return m
			},
			key:  (*Model).handleFileBrowserKey,
			list: func(m *Model) *filterList { return &m.fileBrowser.filterList },
		},
	}
}

func TestFilterKeysMatchAcrossOverlays(t *testing.T) {
	press := func(key string) tea.KeyPressMsg {
		msg, ok := keyPressFor(key)
		if !ok {
			t.Fatalf("keyPressFor(%q) failed", key)
		}
		return msg
	}
	tests := []struct {
		name          string
		keys          []tea.KeyPressMsg
		wantFiltering bool
		wantFilter    string
		wantCursor    int
	}{
		{name: "esc restores the place", keys: []tea.KeyPressMsg{press("/"), press("z"), press("esc")}, wantCursor: 2},
		{name: "enter on an empty filter restores the place", keys: []tea.KeyPressMsg{press("/"), press("enter")}, wantCursor: 2},
		{name: "backspace on an empty filter restores the place", keys: []tea.KeyPressMsg{press("/"), press("backspace")}, wantCursor: 2},
		{name: "enter keeps a query", keys: []tea.KeyPressMsg{press("/"), press("z"), press("enter")}, wantFilter: "z", wantCursor: 0},
		{name: "typed text stays in the field", keys: []tea.KeyPressMsg{press("/"), press("z")}, wantFiltering: true, wantFilter: "z", wantCursor: 0},
		{name: "a space with no text is typed", keys: []tea.KeyPressMsg{press("/"), {Code: tea.KeySpace}}, wantFiltering: true, wantFilter: " ", wantCursor: 0},
		{name: "down leaves the field on the first row", keys: []tea.KeyPressMsg{press("/"), press("down")}, wantCursor: 0},
	}
	for _, overlay := range filterOverlays() {
		for _, tt := range tests {
			t.Run(overlay.name+"/"+tt.name, func(t *testing.T) {
				t.Cleanup(func() { applyThemeAll(theme.Default()) })
				m := overlay.open()
				for _, msg := range tt.keys {
					overlay.key(&m, msg)
				}
				l := overlay.list(&m)
				if l.filtering != tt.wantFiltering || l.filter != tt.wantFilter || l.cursor != tt.wantCursor {
					t.Fatalf("filtering, filter, cursor = %t, %q, %d; want %t, %q, %d",
						l.filtering, l.filter, l.cursor, tt.wantFiltering, tt.wantFilter, tt.wantCursor)
				}
			})
		}
	}
}

// An empty filter field shows every row, so its count matches the rows.
func TestEmptyFilterFieldCountsEveryRow(t *testing.T) {
	for _, overlay := range filterOverlays() {
		t.Run(overlay.name, func(t *testing.T) {
			m := overlay.open()
			slash, _ := keyPressFor("/")
			overlay.key(&m, slash)
			l := overlay.list(&m)
			if !l.filtering {
				t.Fatal("filter field did not open")
			}
			want := 3
			if overlay.name == "file browser" {
				want = 2 // the filter never shows the ".." row
			}
			if got := len(l.filtered); got != want {
				t.Fatalf("rows in the empty filter = %d, want %d", got, want)
			}
		})
	}
}

// shownRows returns the rows of items that l shows, in view order.
func shownRows[T any](l *filterList, items []T) []T {
	if !l.isFiltered() {
		return items
	}
	rows := make([]T, 0, len(l.filtered))
	for _, raw := range l.filtered {
		if raw >= 0 && raw < len(items) {
			rows = append(rows, items[raw])
		}
	}
	return rows
}

// The filter of the provider browser matches as the filter of the playlist does,
// with the best match first.
func TestNavFilterIsFuzzy(t *testing.T) {
	tracks := []playlist.Track{{Title: "Cherry", Artist: "Halo"}, {Title: "Sakura", Artist: "Yuki"}, {Title: "Skirt", Artist: "Halo"}}
	artists := []provider.ArtistInfo{{Name: "Musk"}, {Name: "Pink Floyd"}, {Name: "Skunk"}}
	albums := []provider.AlbumInfo{{Name: "Animals", Artist: "Pink Floyd"}, {Name: "The Wall", Artist: "Pink Floyd"}}
	for _, tt := range []struct {
		name, query string
		state       navBrowserState
		want        []int
	}{
		{"track", "skr", navBrowserState{mode: navBrowseModeByAlbum, screen: navBrowseScreenTracks, tracks: tracks}, []int{2, 1}},
		{"artist and title", "yuki sak", navBrowserState{mode: navBrowseModeByAlbum, screen: navBrowseScreenTracks, tracks: tracks}, []int{1}},
		{"artist", "sk", navBrowserState{mode: navBrowseModeByArtist, screen: navBrowseScreenList, artists: artists}, []int{2, 0}},
		{"album of an artist", "floyd wall", navBrowserState{mode: navBrowseModeByAlbum, screen: navBrowseScreenList, albums: albums}, []int{1}},
		{"no match", "zzz", navBrowserState{mode: navBrowseModeByAlbum, screen: navBrowseScreenList, albums: albums}, nil},
		{"no filter", "", navBrowserState{mode: navBrowseModeByAlbum, screen: navBrowseScreenList, albums: albums}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := Model{navBrowser: tt.state}
			m.navBrowser.search = tt.query
			m.navUpdateSearch()
			if !slices.Equal(m.navBrowser.searchIdx, tt.want) {
				t.Fatalf("filter %q finds %v, want %v", tt.query, m.navBrowser.searchIdx, tt.want)
			}
		})
	}
}

// Each filter with `/` finds a name with accents from plain letters. The split
// form of an accent is a letter and a separate mark, as macOS writes file names.
func TestFiltersIgnoreAccents(t *testing.T) {
	const other, name = "Halo", "Sigur Ro\u0301s"
	nav := func(mode navBrowseModeType, screen navBrowseScreenType, state navBrowserState) func(string) []int {
		return func(query string) []int {
			m := Model{navBrowser: state}
			m.navBrowser.mode, m.navBrowser.screen, m.navBrowser.search = mode, screen, query
			m.navUpdateSearch()
			return m.navBrowser.searchIdx
		}
	}
	artists := navBrowserState{artists: []provider.ArtistInfo{{Name: other}, {Name: name}}}
	lists := []playlist.PlaylistInfo{{Name: other}, {Name: name}}
	filter := func(query string) filterList { return filterList{filtering: true, filter: query} }

	for _, tt := range []struct {
		name string
		rows func(query string) []int // the rows that match, of [other, name]
	}{
		{"playlist", func(query string) []int {
			m := Model{playlist: playlist.New()}
			m.playlist.Add(playlist.Track{Path: "/a.mp3", Title: other}, playlist.Track{Path: "/b.mp3", Title: name})
			m.search.query = query
			m.updateSearch()
			return m.search.results
		}},
		{"provider lists", func(query string) []int {
			m := Model{provPane: providerPane{lists: lists}}
			m.provSearch.query = query
			m.updateProvSearch()
			return m.provSearch.results
		}},
		{"file browser", func(query string) []int {
			m := Model{fileBrowser: fileBrowserState{filterList: filter(query), entries: []fbEntry{{name: other}, {name: name}}}}
			m.fbUpdateFilter()
			return m.fileBrowser.filtered
		}},
		{"shows", func(query string) []int {
			m := Model{subs: subsOverlay{shows: []provider.SubscriptionInfo{{Name: other}, {Name: other, Author: name}}}}
			m.subs.filter = query
			m.updateSubsFilter()
			return m.subs.filtered
		}},
		{"artists", nav(navBrowseModeByArtist, navBrowseScreenList, artists)},
		{"artists with albums", nav(navBrowseModeByArtistAlbum, navBrowseScreenList, artists)},
		{"album titles", nav(navBrowseModeByAlbum, navBrowseScreenList,
			navBrowserState{albums: []provider.AlbumInfo{{Name: other}, {Name: name}}})},
		{"album artists", nav(navBrowseModeByArtistAlbum, navBrowseScreenAlbums,
			navBrowserState{albums: []provider.AlbumInfo{{Name: other}, {Name: other, Artist: name}}})},
		{"genres", nav(navBrowseModeByGenre, navBrowseScreenList,
			navBrowserState{genres: []provider.GenreInfo{{Name: other}, {Name: name}}})},
		{"genre groups", nav(navBrowseModeByGenre, navBrowseScreenList,
			navBrowserState{genres: []provider.GenreInfo{{Name: other}, {Name: other, Group: name}}})},
		{"genre sorts", nav(navBrowseModeByGenre, navBrowseScreenAlbums,
			navBrowserState{genreSorts: []provider.SortType{{Label: other}, {Label: name}}})},
		{"track titles", nav(navBrowseModeByAlbum, navBrowseScreenTracks,
			navBrowserState{tracks: []playlist.Track{{Title: other}, {Title: name}}})},
		{"track artists", nav(navBrowseModeByAlbum, navBrowseScreenTracks,
			navBrowserState{tracks: []playlist.Track{{Title: other}, {Title: other, Artist: name}}})},
		{"track albums", nav(navBrowseModeByAlbum, navBrowseScreenTracks,
			navBrowserState{tracks: []playlist.Track{{Title: other}, {Title: other, Album: name}}})},
		{"playlist manager", func(query string) []int {
			m := Model{plManager: plManagerState{screen: plMgrScreenList, filter: query, playlists: lists}}
			m.plMgrRecomputeFilter()
			return m.plManager.filtered
		}},
		{"playlist manager tracks", func(query string) []int {
			m := Model{plManager: plManagerState{screen: plMgrScreenTracks, filter: query,
				tracks: []playlist.Track{{Title: other}, {Title: other, Album: name}}}}
			m.plMgrRecomputeFilter()
			return m.plManager.filtered
		}},
		{"playlist picker", func(query string) []int {
			m := Model{plPicker: playlistPickerState{filterList: filter(query), playlists: lists}}
			m.plPickerRecomputeFilter()
			return m.plPicker.filtered
		}},
		{"themes", func(query string) []int {
			// Row 0 is the default theme.
			m := Model{themes: []theme.Theme{{Name: name}}, themePicker: themePickerState{filterList: filter(query)}}
			m.themePickerRecomputeFilter()
			return m.themePicker.filtered
		}},
		{"visualizers", func(query string) []int {
			m := Model{visPicker: visPickerState{filterList: filter(query), modes: []string{other, name}}}
			m.visPickerRecomputeFilter()
			return m.visPicker.filtered
		}},
		{"keymap", func(query string) []int {
			m := Model{keymap: keymapOverlay{filterList: filter(query), entries: []keymapEntry{{action: other}, {action: name}}}}
			m.updateKeymapFilter()
			return m.keymap.filtered
		}},
		{"plugin screen", func(query string) []int {
			s := &pluginScreen{Screen: plugin.Screen{Rows: [][]string{{other}, {other, name}}}, query: query}
			s.filter()
			return s.visible
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, query := range []string{"sigur ros", "Sigur Rós", name} {
				if got := tt.rows(query); !slices.Equal(got, []int{1}) {
					t.Errorf("%+q shows the rows %v, want [1]", query, got)
				}
			}
		})
	}
}

// An underline code between a letter and its mark would break the character.
func TestMarkMatchesKeepsAnAccentOnItsLetter(t *testing.T) {
	got := markMatches("Bjo\u0308rk — Joga", "bjo")
	if want := "\x1b[4mBjo\u0308\x1b[24mrk — Joga"; got != want {
		t.Errorf("markMatches = %q, want %q", got, want)
	}
}
