package model

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/ui"
)

// serverListProvider gives each playlist an ID that differs from its name, as a
// server does.
type serverListProvider struct {
	commandsTestProvider
	calls             []string
	createErr, addErr error
}

func (p *serverListProvider) CreatePlaylist(_ context.Context, name string) (string, error) {
	p.calls = append(p.calls, "create "+name)
	if p.createErr != nil {
		return "", p.createErr
	}
	return "id-new", nil
}

func (p *serverListProvider) AddTrackToPlaylist(_ context.Context, id string, track playlist.Track) error {
	p.calls = append(p.calls, "add "+track.Title+" to "+id)
	return p.addErr
}

// The search window adds the selected result to the chosen playlist, or to a
// new one.
func TestSearchOverlayAddsToAPlaylist(t *testing.T) {
	offline := errors.New("offline")
	for _, tc := range []struct {
		name              string
		keys              []string
		createErr, addErr error
		wantCalls         []string
		wantStatus        string // the window is closed
		wantErr           string // the window stays open
		wantScreen        searchOverlayScreenType
		wantCursor        int
	}{
		{name: "existing playlist", keys: []string{"down", "enter"},
			wantCalls: []string{"add Second to id-b"}, wantStatus: `Added to "B"`},
		{name: "failed add", keys: []string{"enter"}, addErr: offline,
			wantCalls: []string{"add Second to id-a"}, wantErr: "Add failed: offline", wantScreen: searchOverlayPlaylist},
		{name: "new playlist", keys: []string{"up", "enter", "space", "M", "i", "x", "space", "enter"},
			wantCalls: []string{"create Mix", "add Second to id-new"}, wantStatus: `Created "Mix" & added track`},
		{name: "blank name", keys: []string{"up", "enter", "space", "enter"},
			wantErr: "Playlist name is required.", wantScreen: searchOverlayNewName},
		{name: "failed creation", keys: []string{"up", "enter", "M", "enter"}, createErr: offline,
			wantCalls: []string{"create M"}, wantErr: "Create failed: offline", wantScreen: searchOverlayNewName},
		// The next Enter adds the track and creates no second playlist.
		{name: "failed add to a new playlist", keys: []string{"up", "enter", "M", "enter", "enter"}, addErr: offline,
			wantCalls: []string{"create M", "add Second to id-new", "add Second to id-new"},
			wantErr:   "Add failed: offline", wantScreen: searchOverlayPlaylist, wantCursor: 2},
		{name: "back from the name", keys: []string{"up", "enter", "M", "esc"},
			wantScreen: searchOverlayPlaylist, wantCursor: 2},
		{name: "back from a blank name", keys: []string{"up", "enter", "enter", "esc"},
			wantScreen: searchOverlayPlaylist, wantCursor: 2},
		{name: "back from the playlists", keys: []string{"down", "esc"}, wantScreen: searchOverlayResults},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prov := &serverListProvider{
				commandsTestProvider: commandsTestProvider{name: "Server", lists: []playlist.PlaylistInfo{{ID: "id-a", Name: "A"}, {ID: "id-b", Name: "B"}}},
				createErr:            tc.createErr,
				addErr:               tc.addErr,
			}
			m := keybindingTestModel()
			m.vis = ui.NewVisualizer(44100)
			m.searchOverlay = searchOverlayState{
				prov:    prov,
				visible: true,
				screen:  searchOverlayResults,
				results: []playlist.Track{trackResult("First"), trackResult("Second")},
				cursor:  1,
			}

			for _, key := range append([]string{"p"}, tc.keys...) {
				run(&m, press(t, &m, key))
			}

			if !slices.Equal(prov.calls, tc.wantCalls) {
				t.Errorf("provider calls = %q, want %q", prov.calls, tc.wantCalls)
			}
			if tc.wantStatus != "" {
				if m.searchOverlay.visible || m.status.text != tc.wantStatus {
					t.Fatalf("window open = %v with status %q, want it closed with %q", m.searchOverlay.visible, m.status.text, tc.wantStatus)
				}
				return
			}
			o := m.searchOverlay
			if !o.visible || o.loading || o.screen != tc.wantScreen || o.err != tc.wantErr || o.screen == searchOverlayPlaylist && o.cursor != tc.wantCursor {
				t.Fatalf("window = visible %v, loading %v, screen %v, cursor %d, error %q; want screen %v, cursor %d, error %q",
					o.visible, o.loading, o.screen, o.cursor, o.err, tc.wantScreen, tc.wantCursor, tc.wantErr)
			}
		})
	}
}

// A new playlist whose first add failed stays in the list, and the error says
// that it exists.
func TestSearchOverlayShowsAPlaylistWithoutItsTrack(t *testing.T) {
	prov := &serverListProvider{commandsTestProvider: commandsTestProvider{name: "Server"}, addErr: errors.New("offline")}
	m := keybindingTestModel()
	m.vis = ui.NewVisualizer(44100)
	m.searchOverlay = searchOverlayState{prov: prov, visible: true, screen: searchOverlayResults, results: []playlist.Track{trackResult("Song")}}
	for _, key := range []string{"p", "enter", "M", "enter"} {
		run(&m, press(t, &m, key))
	}
	if view := m.renderSearchOverlayBody(); !strings.Contains(view, "▸ M") || !strings.Contains(view, `Created "M". Add failed: offline`) {
		t.Fatalf("window does not show the new playlist and the error:\n%s", view)
	}
	prov.addErr = nil
	run(&m, press(t, &m, "enter"))
	if m.searchOverlay.visible || m.status.text != `Added to "M"` {
		t.Fatalf("window open = %v with status %q after the second add", m.searchOverlay.visible, m.status.text)
	}
}
