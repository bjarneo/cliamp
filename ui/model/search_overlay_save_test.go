package model

import (
	"context"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
)

// addOnlySearchProvider takes tracks in its playlists but creates none.
type addOnlySearchProvider struct{ stubSearchProvider }

func (*addOnlySearchProvider) AddTrackToPlaylist(context.Context, string, playlist.Track) error {
	return nil
}

func savingSearchModel(prov playlist.Provider, results ...playlist.Track) Model {
	m := keybindingTestModel()
	m.width, m.height = 200, 30
	m.recomputeLayout()
	m.searchOverlay = searchOverlayState{visible: true, screen: searchOverlayResults, prov: prov, results: results}
	return m
}

// w opens the playlist picker only for a provider that can add a track to a
// playlist, and p does the same. The hint bar and the keymap list w only then.
func TestSearchResultsSaveOnlyWhereTheProviderCan(t *testing.T) {
	for _, tt := range []struct {
		name    string
		prov    playlist.Provider
		result  playlist.Track
		wantRow bool
		wantErr string
	}{
		{"writer", &addOnlySearchProvider{stubSearchProvider{name: "Navidrome"}}, trackResult("Song"), true, ""},
		{"no writer", &stubSearchProvider{name: "Jellyfin"}, trackResult("Song"), false, "Jellyfin cannot save a track to a playlist."},
		{"show of a provider with no writer", &stubSearchProvider{name: "Podcasts"}, albumResult("Show"), false, "Podcasts cannot save a track to a playlist."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := savingSearchModel(tt.prov, tt.result)
			const row = "w Save to playlist"
			if got := strings.Contains(stripAnsi(m.commandHelp(commandModeSearchOverlay)), row); got != tt.wantRow {
				t.Errorf("%q in the hint bar = %v, want %v", row, got, tt.wantRow)
			}
			for _, key := range []string{"w", "p"} {
				m := savingSearchModel(tt.prov, tt.result)
				if _, listed := m.findCommand(commandModeSearchOverlay, key); listed != tt.wantRow {
					t.Errorf("%s in the keymap = %v, want %v", key, listed, tt.wantRow)
				}
				cmd := press(t, &m, key)
				if m.searchOverlay.err != tt.wantErr || m.searchOverlay.loading != (tt.wantErr == "") || (cmd != nil) != (tt.wantErr == "") {
					t.Fatalf("%s: error %q, loading %v, command %v, want the error %q", key, m.searchOverlay.err, m.searchOverlay.loading, cmd != nil, tt.wantErr)
				}
				if tt.wantErr != "" && !strings.Contains(stripAnsi(m.renderSearchOverlayBody()), tt.wantErr) {
					t.Fatalf("%s: the body does not show %q", key, tt.wantErr)
				}
			}
		})
	}
}

// A provider that cannot create a playlist says so before the user types a
// name.
func TestSearchResultsNewPlaylistNeedsACreator(t *testing.T) {
	m := savingSearchModel(&addOnlySearchProvider{stubSearchProvider{name: "Notes"}}, trackResult("Song"))
	sendMsg(&m, runCmd(press(t, &m, "w"))[0])
	if m.searchOverlay.screen != searchOverlayPlaylist {
		t.Fatalf("screen = %v after w, want the picker", m.searchOverlay.screen)
	}
	cmd := press(t, &m, "enter")
	if cmd != nil || m.searchOverlay.screen != searchOverlayPlaylist || m.searchOverlay.err != "Notes cannot create a playlist. Select one from the list." {
		t.Fatalf("screen = %v, error = %q, want the picker with the reason", m.searchOverlay.screen, m.searchOverlay.err)
	}
}
