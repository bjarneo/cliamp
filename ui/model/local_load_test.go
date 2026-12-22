package model

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
)

// Run the same command and completion as Enter in the playlist manager.
func (m *Model) plMgrEnterTrackList(name string) {
	cmd := m.requestLocalTracks(name, false)
	m.finishLocalTracks(cmd().(localTracksMsg))
}

// plMgrLoadTracks puts tracks on the tracks screen and checks their files, as a
// load does.
func (m *Model) plMgrLoadTracks(tracks []playlist.Track) {
	m.plManager.tracks = tracks
	m.plMgrRefreshMissingLocal()
}

func (m *Model) plMgrRefreshMissingLocal() {
	m.plManager.missingLocal = missingLocalTracks(m.plManager.tracks)
}

func TestLocalLoadIgnoresCancelledResults(t *testing.T) {
	m, _, _ := queueOpModel(t, false, "Mix", 0)
	m.openPlaylistManager()
	appendCmd := m.handlePlaylistManagerKey(tea.KeyPressMsg{Text: "A"})
	if appendCmd == nil || m.playlist.Len() != 3 {
		t.Fatal("append must wait for the track read")
	}
	m.handlePlaylistManagerKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	openCmd := m.handlePlaylistManagerKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if openCmd == nil || m.plManager.screen != plMgrScreenList {
		t.Fatal("open must wait for the track read")
	}
	m.finishLocalTracks(appendCmd().(localTracksMsg))
	if m.playlist.Len() != 3 || !m.plManager.visible {
		t.Fatal("a cancelled append changed playback")
	}
	m.finishLocalTracks(openCmd().(localTracksMsg))
	if m.plManager.screen != plMgrScreenTracks || len(m.plManager.tracks) != 3 || len(m.plManager.missingLocal) != 3 {
		t.Fatal("the current open did not populate the track screen")
	}
}
