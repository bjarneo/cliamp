package model

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/playlist"
)

func TestUpdateProvSearchFuzzy(t *testing.T) {
	lists := []playlist.PlaylistInfo{
		{Name: "Megadeth — Rust in Peace (1990)"},
		{Name: "Metallica — Reload (1997)"},
		{Name: "Metallica — Load (1996)"},
		{Name: "Mr. Big — Bump Ahead (1993)"},
	}
	tests := []struct {
		query string
		want  []string
	}{
		{query: "metallica reload", want: []string{"Metallica — Reload (1997)"}},
		// The l of "mtl" starts the word Load, so Load ranks first.
		{query: "mtl", want: []string{"Metallica — Load (1996)", "Metallica — Reload (1997)"}},
		{query: "RELOAD", want: []string{"Metallica — Reload (1997)"}},
		{query: "zzz"},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			m := Model{}
			m.provPane.lists = lists
			m.provSearch.query = tt.query
			m.updateProvSearch()
			var got []string
			for _, i := range m.provSearch.results {
				got = append(got, lists[i].Name)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("results = %q, want %q", got, tt.want)
			}
		})
	}
}

// The cursor moves through the matches while the query of the playlist filter or
// of the source filter is open. The page keys work there as they do in a list.
func TestFilterPageKeysMoveThroughTheMatches(t *testing.T) {
	tracks, lists := make([]playlist.Track, 60), make([]playlist.PlaylistInfo, 60)
	for i := range 60 {
		name := fmt.Sprintf("Song %02d", i)
		tracks[i], lists[i] = playlist.Track{Path: name, Title: name}, playlist.PlaylistInfo{ID: name, Name: name}
	}
	for _, tt := range []struct {
		name  string
		focus focusArea
		state func(m *Model) (cursor, scroll, matches, rows int)
	}{
		{"playlist", focusPlaylist, func(m *Model) (int, int, int, int) {
			return m.search.cursor, m.search.scroll, len(m.search.results), m.effectivePlaylistVisible()
		}},
		{"source", focusProvider, func(m *Model) (int, int, int, int) {
			return m.provSearch.cursor, m.provSearch.scroll, len(m.provSearch.results), m.effectivePlaylistVisible() - 1
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newLayoutTestModel(80, 24)
			m.replacePlayerPlaylist(tracks, queueOrigin{})
			m.provider = commandsTestProvider{name: "Music", lists: lists}
			m.provPane.lists = lists
			m.focus = tt.focus
			m.recomputeLayout()
			for _, key := range []string{"/", "s"} {
				pressKey(t, &m, key)
			}
			_, _, _, page := tt.state(&m)
			for _, step := range []struct {
				keys string
				want int
			}{
				{"pgup", 0}, {"pgdown", page}, {"pgdown", 2 * page}, {"pgup", page},
				{strings.Repeat("pgdown ", 60), 59}, {"pgup", 59 - page},
			} {
				for key := range strings.FieldsSeq(step.keys) {
					pressKey(t, &m, key)
				}
				cursor, scroll, matches, rows := tt.state(&m)
				if cursor != step.want || matches != 60 {
					t.Fatalf("after %s the cursor is on match %d of %d, want %d of 60", step.keys, cursor, matches, step.want)
				}
				if cursor < scroll || cursor >= scroll+rows {
					t.Fatalf("after %s the list shows %d rows from %d, without the cursor on %d", step.keys, rows, scroll, cursor)
				}
			}
		})
	}
}

// A filter keeps the rows of its list until the user types. The cursor stays on
// the selected row, and Enter acts on that row as it does in the list.
func TestFilterKeepsEveryRowWithoutAQuery(t *testing.T) {
	tracks, lists := make([]playlist.Track, 4), make([]playlist.PlaylistInfo, 4)
	for i := range 4 {
		name := fmt.Sprintf("Song %d", i)
		tracks[i], lists[i] = playlist.Track{Path: name, Title: name}, playlist.PlaylistInfo{ID: name, Name: name}
	}
	name := regexp.MustCompile(`Song \d`)
	onTrack := func(m *Model) int { return m.search.results[m.search.cursor] }
	played := func(m *Model) bool { return m.playlist.Index() == 2 && !m.search.active }
	for _, tt := range []struct {
		name     string
		setup    func(m *Model)
		selected func(m *Model) int
		entered  func(m *Model) bool
	}{
		{"playlist", func(m *Model) {}, onTrack, played},
		{"shuffled playlist", func(m *Model) { m.playlist.ToggleShuffle() }, onTrack, played},
		{"source list", func(m *Model) { m.focus = focusProvider },
			func(m *Model) int { return m.provSearch.results[m.provSearch.cursor] },
			func(m *Model) bool { return m.provPane.opening == "Song 2" && !m.provSearch.active }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newLayoutTestModel(80, 24)
			m.replacePlayerPlaylist(tracks, queueOrigin{})
			m.provider = commandsTestProvider{name: "Music", lists: lists}
			m.provPane.lists = lists
			tt.setup(&m)
			m.plCursor, m.provPane.cursor = 2, 2
			m.recomputeLayout()
			rows := func() []string { return name.FindAllString(ansi.Strip(m.renderMainBody()), -1) }
			all := rows()
			if len(all) != 4 {
				t.Fatalf("rows = %q, want 4", all)
			}
			for _, step := range []struct {
				key      string
				want     []string
				selected int
			}{{"/", all, 2}, {"3", []string{"Song 3"}, 3}, {"backspace", all, 2}} {
				pressKey(t, &m, step.key)
				if got := rows(); !slices.Equal(got, step.want) {
					t.Fatalf("rows after %s = %q, want %q", step.key, got, step.want)
				}
				if got := tt.selected(&m); got != step.selected {
					t.Fatalf("selected row after %s = %d, want %d", step.key, got, step.selected)
				}
			}
			pressKey(t, &m, "enter")
			if !tt.entered(&m) {
				t.Error("Enter does not act on the selected row")
			}
		})
	}
}

// The queue can change under an open filter, as when the rest of a long
// playlist arrives. The filter then shows the rows of the new queue.
func TestFilterFollowsTheQueue(t *testing.T) {
	for _, keys := range [][]string{{"/", "down"}, {"/", "s", "down"}} {
		m := newLayoutTestModel(80, 24)
		m.replacePlayerPlaylist([]playlist.Track{{Path: "1", Title: "Song 1"}, {Path: "2", Title: "Song 2"}}, queueOrigin{})
		m.recomputeLayout()
		pressKeys(t, &m, keys...)
		m.appendTracks(playlist.Track{Path: "3", Title: "Song 3"})
		sendMsg(&m, nil)
		if !slices.Equal(m.search.results, []int{0, 1, 2}) || m.search.cursor != 1 {
			t.Errorf("%v: rows = %v at %d after an append, want 3 rows at 1", keys, m.search.results, m.search.cursor)
		}
		m.replacePlayerPlaylist([]playlist.Track{{Path: "4", Title: "Song 4"}}, queueOrigin{})
		sendMsg(&m, nil)
		if !slices.Equal(m.search.results, []int{0}) || m.search.cursor != 0 {
			t.Errorf("%v: rows = %v at %d in a new queue, want 1 row", keys, m.search.results, m.search.cursor)
		}
	}
}

// Each filter that Enter applies has the same words for Esc and Enter. The
// playlist manager and the playlist picker use the field for names too.
func TestFiltersNameTheirKeysTheSame(t *testing.T) {
	typing := filterList{filtering: true}
	for _, tt := range []struct {
		name  string
		setup func(m *Model)
		field func(m *Model) // the name field that takes the place of the filter
	}{
		{"keymap", func(m *Model) { m.keymap = keymapOverlay{visible: true, filterList: typing} }, nil},
		{"file browser", func(m *Model) { m.fileBrowser = fileBrowserState{visible: true, filterList: typing} }, nil},
		{"provider browser", func(m *Model) {
			m.navBrowser = navBrowserState{visible: true, prov: commandsTestProvider{name: "Music"}, mode: navBrowseModeByAlbum, searching: true}
		}, nil},
		{"theme picker", func(m *Model) { m.themePicker = themePickerState{visible: true, filterList: typing} }, nil},
		{"visualizer picker", func(m *Model) { m.visPicker = visPickerState{visible: true, filterList: typing} }, nil},
		{"subscriptions", func(m *Model) { m.subs.visible, m.subs.filtering = true, true }, nil},
		{"playlist manager", func(m *Model) { m.plManager.visible, m.plManager.filtering = true, true },
			func(m *Model) { m.plManager.filtering, m.plManager.screen = false, plMgrScreenNewName }},
		{"playlist picker", func(m *Model) { m.plPicker = playlistPickerState{visible: true, filterList: typing} },
			func(m *Model) { m.plPicker.filtering, m.plPicker.screen = false, plPickerNewName }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newLayoutTestModel(100, 30)
			m.ensureCaches()
			tt.setup(&m)
			m.recomputeLayout()
			if help := ansi.Strip(m.renderHelp()); !strings.HasPrefix(help, "Esc Cancel  Enter Apply filter") {
				t.Errorf("hint bar = %q, want Esc Cancel and Enter Apply filter", help)
			}
			if tt.field == nil {
				return
			}
			tt.field(&m)
			if help := ansi.Strip(m.renderHelp()); !strings.HasPrefix(help, "Esc Cancel  Enter Confirm") {
				t.Errorf("hint bar of the name field = %q, want Esc Cancel and Enter Confirm", help)
			}
		})
	}
}
