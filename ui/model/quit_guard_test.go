package model

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bjarneo/cliamp/playlist"
)

// playNextModel returns a model that plays a track, with open results.
func playNextModel(open func(*Model), keepOpen bool) *Model {
	m := keybindingTestModel()
	m.player = &playbackFakeEngine{playing: true}
	m.playlist.Add(playlist.Track{Title: "Playing"}, playlist.Track{Title: "Other"})
	m.width, m.height = 100, 30
	m.SetKeepSearchOpen(keepOpen)
	m.recomputeLayout()
	open(&m)
	return &m
}

func openNetResults(m *Model) {
	m.netSearch = netSearchState{active: true, screen: netSearchResults, results: []playlist.Track{trackResult("First"), trackResult("Second")}}
}

// q in the search results queues a track and closes the results. The next q
// then reaches the player, where it must not end cliamp at once.
func TestSecondPlayNextDoesNotQuit(t *testing.T) {
	providerResults := func(m *Model) {
		m.searchOverlay = searchOverlayState{visible: true, screen: searchOverlayResults, results: []playlist.Track{trackResult("First"), trackResult("Second")}}
	}
	for _, tt := range []struct {
		name string
		open func(*Model)
		add  func(*testing.T, *Model)
	}{
		{"YouTube result", openNetResults, func(t *testing.T, m *Model) { press(t, m, "q") }},
		{"provider result", providerResults, func(t *testing.T, m *Model) { press(t, m, "q") }},
		{"album result", providerResults, func(_ *testing.T, m *Model) {
			sendMsg(m, searchOverlayAlbumTracksMsg{gen: m.requests.searchOverlayAlbum, action: searchOverlayAlbumQueueNext, album: albumResult("Album"), tracks: []playlist.Track{{Title: "A1"}}})
		}},
	} {
		for name, focus := range map[string]focusArea{"playlist": focusPlaylist, "provider pane": focusProvider, "Source": focusProvPill, "Speed": focusSpeed} {
			t.Run(tt.name+", "+name, func(t *testing.T) {
				m := playNextModel(tt.open, false)
				tt.add(t, m)
				if m.playlist.QueueLen() != 1 || m.activeScreen() != screenMain {
					t.Fatalf("%d queued on screen %v, want 1 and the player", m.playlist.QueueLen(), m.activeScreen())
				}
				m.focus = focus

				press(t, m, "q")
				if m.quitting || !strings.Contains(m.status.text, "Press q again to quit.") {
					t.Fatalf("quitting = %v with the message %q, want a question", m.quitting, m.status.text)
				}
				press(t, m, "q")
				if !m.quitting {
					t.Fatal("the next q does not quit")
				}
			})
		}
	}
}

// q quits at once when no search closed a moment ago, and ctrl+c always does.
func TestQuitKeysStayDirect(t *testing.T) {
	for _, tt := range []struct {
		name     string
		keepOpen bool
		wait     time.Duration
		keys     []string
	}{
		{"no search", false, 0, []string{"q"}},
		{"10 seconds after Play next", false, 10 * time.Second, []string{"q"}},
		{"results stay open", true, 0, []string{"esc", "esc", "q"}},
		{"ctrl+c after Play next", false, 0, []string{"ctrl+c"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := playNextModel(openNetResults, tt.keepOpen)
				if tt.name == "no search" {
					m.closeNetSearch()
				} else {
					press(t, m, "q")
				}
				time.Sleep(tt.wait)
				press(t, m, tt.keys...)
				if !m.quitting {
					t.Fatalf("%q does not quit: %q", tt.keys, m.status.text)
				}
			})
		})
	}
}

// The podcast list names each key that adds episodes, because q queues there
// and closes most other lists.
func TestSubscribedShowsHintQueueKey(t *testing.T) {
	m := stubSubsModel()
	m.width, m.height = 80, 24
	m.recomputeLayout()
	m.openSubsOverlay()
	if help := stripAnsi(m.commandHelp(commandModeSubs)); !strings.Contains(help, "q Queue") {
		t.Fatalf("hint bar = %q, want q Queue", help)
	}
}
