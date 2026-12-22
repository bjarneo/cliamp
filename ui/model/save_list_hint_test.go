package model

import (
	"slices"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
)

// The list screen of the manager names the key that saves the loaded list, in
// the hint bar at 80 columns and in the keymap. The player says that its own
// w saves 1 track.
func TestSaveKeysNameWhatTheySave(t *testing.T) {
	manager := func(screen plMgrScreenType) func(*Model) {
		return func(m *Model) {
			m.plManager = plManagerState{visible: true, screen: screen, selPlaylist: "Mix", playlists: []playlist.PlaylistInfo{{Name: "Mix"}}, tracks: []playlist.Track{{Path: "/a.mp3"}}}
		}
	}
	for _, tt := range []struct {
		name       string
		setup      func(*Model)
		wantHint   bool
		wantAction string
	}{
		{"player", func(*Model) {}, false, "Save track to playlist"},
		{"manager list", manager(plMgrScreenList), true, "Save the loaded list"},
		{"manager list with an empty queue", func(m *Model) { manager(plMgrScreenList)(m); m.playlist = playlist.New() }, false, ""},
		{"manager tracks", manager(plMgrScreenTracks), false, "Save to playlist"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newLayoutTestModel(80, 24)
			tt.setup(&m)
			m.recomputeLayout()

			mode, _ := m.commandContext()
			if help := stripAnsi(m.commandHelp(mode)); strings.Contains(help, "w Save list") != tt.wantHint {
				t.Errorf("hint bar = %q, w Save list = %v, want %v", help, !tt.wantHint, tt.wantHint)
			}
			rows := m.keymapRows()
			i := slices.IndexFunc(rows, func(r keymapRow) bool { return r.label == "w" && r.run != "" })
			if tt.wantAction == "" {
				if i >= 0 {
					t.Errorf("the keymap lists w as %q", rows[i].action)
				}
			} else if i < 0 || rows[i].action != tt.wantAction {
				t.Errorf("the keymap does not list w as %q", tt.wantAction)
			}
		})
	}
}
