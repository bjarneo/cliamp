package model

import (
	"fmt"
	"slices"
	"strings"
	"testing"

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

// The playlist filter and the source filter move through the matches while the
// query is open, so the page keys work there as they do in a list.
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
			m.replacePlayerPlaylist(tracks)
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
