package model

import (
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
)

// The file browser and the URL input add tracks to the end of the queue. The
// first added track starts when nothing plays, and the cursor goes to it. The
// load of the start arguments starts the queue at its first row.
func TestAddedTracksStartOnlyWhenNothingPlays(t *testing.T) {
	rows := []playlist.Track{{Path: "/music/1.mp3"}, {Path: "/music/2.mp3"}, {Path: "/music/3.mp3"}}
	added := []playlist.Track{{Path: "/music/new-1.mp3"}, {Path: "/music/new-2.mp3"}}
	files := func(*Model) tea.Msg { return fbTracksResolvedMsg{tracks: added} }
	replace := func(m *Model) tea.Msg {
		return fbTracksResolvedMsg{tracks: added, replace: true, queue: m.requests.queue}
	}
	url := func(m *Model) tea.Msg {
		m.feedRequest = nextRequest(&m.requests.queue)
		return feedsLoadedMsg{tracks: added, autoPlay: true, gen: m.feedRequest}
	}
	arguments := func(*Model) tea.Msg { return feedsLoadedMsg{tracks: added, autoPlay: true} }
	stopped := func(m *Model, _ *headlessEngine) {}
	ended := func(m *Model, _ *headlessEngine) { m.playlist.SetIndex(2) }
	buffers := func(m *Model, _ *headlessEngine) { m.playlist.SetIndex(1); m.playCurrentTrack() }
	plays := func(m *Model, engine *headlessEngine) {
		m.playlist.SetIndex(1)
		settleStarts(m, m.playCurrentTrack())
		engine.playCalls = nil
	}
	// The last restart of a stream failed, so the engine is stopped until the
	// next one.
	waits := func(m *Model, _ *headlessEngine) {
		m.playlist.SetIndex(1)
		startedPlaybackTrack(m, rows[1])
		m.reconnect.attempts, m.reconnect.at = 2, time.Now()
	}
	paused := func(m *Model, engine *headlessEngine) { waits(m, engine); m.pause() }
	feedLoads := func(m *Model, _ *headlessEngine) {
		m.playTrack(playlist.Track{Path: "https://shows.example/feed.xml", Feed: true})
	}
	feedStopped := func(m *Model, engine *headlessEngine) { feedLoads(m, engine); m.stopByUser() }
	shuffled := func(m *Model, _ *headlessEngine) { m.playlist.ToggleShuffle() }
	for _, tc := range []struct {
		name  string
		rows  []playlist.Track
		state func(*Model, *headlessEngine)
		load  func(*Model) tea.Msg
		want  string // the track that the load starts
	}{
		{"file, stopped", rows, stopped, files, added[0].Path},
		{"file, queue ended", rows, ended, files, added[0].Path},
		{"file, shuffled", rows, shuffled, files, added[0].Path},
		{"file, empty queue", nil, stopped, files, added[0].Path},
		{"file, a track buffers", rows, buffers, files, ""},
		{"file, a track plays", rows, plays, files, ""},
		{"file, a restart waits", rows, waits, files, ""},
		{"file, a restart is paused", rows, paused, files, ""},
		{"file, a feed loads", rows, feedLoads, files, ""},
		{"file, a stop drops the feed", rows, feedStopped, files, added[0].Path},
		{"file, replace", rows, plays, replace, added[0].Path},
		{"URL, stopped", rows, stopped, url, added[0].Path},
		{"URL, queue ended", rows, ended, url, added[0].Path},
		{"URL, shuffled", rows, shuffled, url, added[0].Path},
		{"URL, empty queue", nil, stopped, url, added[0].Path},
		{"URL, a track buffers", rows, buffers, url, ""},
		{"URL, a track plays", rows, plays, url, ""},
		{"URL, a restart waits", rows, waits, url, ""},
		{"URL, a restart is paused", rows, paused, url, ""},
		{"URL, the load replaces a feed", rows, feedLoads, url, added[0].Path},
		{"arguments, stopped", rows, stopped, arguments, rows[0].Path},
		{"arguments, empty queue", nil, stopped, arguments, added[0].Path},
		{"arguments, a track buffers", rows, buffers, arguments, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := &headlessEngine{}
			m := newHeadlessModel(t, engine, nil, tc.rows...)
			m.headless = false
			tc.state(&m, engine)
			gen := m.requests.stream

			updated, cmd := m.Update(tc.load(&m))
			m = updated.(Model)
			if tc.want == "" {
				if m.requests.stream != gen {
					t.Fatalf("the load started a track")
				}
				return
			}
			settleStarts(&m, cmd)
			if !slices.Equal(engine.playCalls, []string{tc.want}) {
				t.Fatalf("the player opened %q, want %q", engine.playCalls, tc.want)
			}
			if current, index := m.playlist.Current(); current.Path != tc.want || m.plCursor != index {
				t.Fatalf("row = %q at %d, cursor = %d, want both on %q", current.Path, index, m.plCursor, tc.want)
			}
		})
	}
}
