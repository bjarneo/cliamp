package model

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/external/local"
	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/ui"
)

// queueOpState is the part of the Model that a queue edit changes.
type queueOpState struct {
	queue, saved   string // the paths of the queue and of the saved Mix
	cursor, index  int
	loaded         string
	headers        bool
	headerSegments int
	// undo is true when the edit records a Ctrl+Z undo, and undoHint when
	// the status line offers it.
	undo, undoHint bool
	stops          int
	// preload is true when an armed or loading preload holds the track that
	// plays next.
	preload bool
}

// A queue edit follows one rule, whether a key, IPC or a Wasm plugin starts
// it. Each row runs one edit through a key press, runIPC and PluginQueueMsg
// and expects the same end state. Only the x key records an undo. A remote
// or plugin removal records none.
func TestQueueEditsFollowOneRule(t *testing.T) {
	d := playlist.Track{Path: "/music/d.mp3"}
	for _, tc := range []struct {
		name    string
		shuffle bool
		// loaded is the list that the queue mirrors. It is Mix when empty.
		loaded string
		cursor int
		setup  func(m *Model)
		// key, the IPC method and plugin run the edit from each entry point.
		key    func(m *Model) tea.Msg
		method string
		params ipc.Params
		plugin PluginQueueMsg
		// wantCode is the error code of the IPC job, or "" when it succeeds.
		wantCode string
		want     func(s queueOpState) bool
	}{
		{
			name:   "move",
			cursor: 1,
			key:    func(*Model) tea.Msg { return tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift} },
			method: "queue.move", params: ipc.Params{From: ptr(1), To: ptr(2)},
			plugin: PluginQueueMsg{Op: "move", Index: 1, To: 2},
			want: func(s queueOpState) bool {
				return s.queue == "a c b" && s.saved == "a c b" && s.cursor == 2 && s.loaded == "Mix" && s.headerSegments == 3 && s.preload
			},
		},
		{
			name:    "move under shuffle",
			shuffle: true,
			cursor:  1,
			key:     func(*Model) tea.Msg { return tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift} },
			method:  "queue.move", params: ipc.Params{From: ptr(1), To: ptr(2)},
			plugin:   PluginQueueMsg{Op: "move", Index: 1, To: 2},
			wantCode: ipc.CodeConflict,
			want: func(s queueOpState) bool {
				return s.queue == "a b c" && s.saved == "a b c" && s.cursor == 1 && s.preload
			},
		},
		{
			// The file is gone, so the save fails and the queue keeps its
			// order, as a failed removal does.
			name:   "move when the save fails",
			cursor: 1,
			setup: func(m *Model) {
				// want checks that Mix is gone.
				_ = m.localProvider.(*local.Provider).DeletePlaylist("Mix")
			},
			key:    func(*Model) tea.Msg { return tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift} },
			method: "queue.move", params: ipc.Params{From: ptr(1), To: ptr(2)},
			plugin:   PluginQueueMsg{Op: "move", Index: 1, To: 2},
			wantCode: ipc.CodeFailed,
			want: func(s queueOpState) bool {
				return s.queue == "a b c" && s.saved == "" && s.cursor == 1 && s.loaded == "Mix" && s.headerSegments == 2 && s.preload
			},
		},
		{
			name:   "remove",
			cursor: 1,
			key:    func(*Model) tea.Msg { return tea.KeyPressMsg{Text: "x"} },
			method: "queue.remove", params: ipc.Params{Index: ptr(1)},
			plugin: PluginQueueMsg{Op: "remove", Index: 1},
			want: func(s queueOpState) bool {
				return s.queue == "a c" && s.saved == "a c" && s.cursor == 1 && s.loaded == "Mix" && s.undo && s.undoHint && s.headerSegments == 2 && s.preload
			},
		},
		{
			name:   "remove a track of a directory source",
			cursor: 1,
			setup: func(m *Model) {
				track, _ := m.playlist.Track(1)
				track.DirSourced = true
				m.playlist.SetTrack(1, track)
			},
			key:    func(*Model) tea.Msg { return tea.KeyPressMsg{Text: "x"} },
			method: "queue.remove", params: ipc.Params{Index: ptr(1)},
			plugin:   PluginQueueMsg{Op: "remove", Index: 1},
			wantCode: ipc.CodeConflict,
			want: func(s queueOpState) bool {
				return s.queue == "a b c" && s.saved == "a b c" && s.loaded == "Mix" && !s.undo && s.preload
			},
		},
		{
			// After an append the queue mirrors no playlist, so no file
			// keeps the track and the row goes.
			name:   "remove a track of a directory source from an unsaved queue",
			cursor: 1,
			setup: func(m *Model) {
				track, _ := m.playlist.Track(1)
				track.DirSourced = true
				m.playlist.SetTrack(1, track)
				m.appendTracks(d)
			},
			key:    func(*Model) tea.Msg { return tea.KeyPressMsg{Text: "x"} },
			method: "queue.remove", params: ipc.Params{Index: ptr(1)},
			plugin: PluginQueueMsg{Op: "remove", Index: 1},
			want: func(s queueOpState) bool {
				return s.queue == "a c d" && s.saved == "a b c" && s.cursor == 1 && s.loaded == "" && s.undo && s.undoHint && s.preload
			},
		},
		{
			// Favorites is not a playlist file, so only the queue changes.
			name:   "remove from a loaded Favorites",
			loaded: favorites.PlaylistName,
			cursor: 1,
			key:    func(*Model) tea.Msg { return tea.KeyPressMsg{Text: "x"} },
			method: "queue.remove", params: ipc.Params{Index: ptr(1)},
			plugin: PluginQueueMsg{Op: "remove", Index: 1},
			want: func(s queueOpState) bool {
				return s.queue == "a c" && s.saved == "a b c" && s.loaded == favorites.PlaylistName && s.undo && s.undoHint && s.preload
			},
		},
		{
			name:   "remove the playing track",
			cursor: 0,
			key:    func(*Model) tea.Msg { return tea.KeyPressMsg{Text: "x"} },
			method: "queue.remove", params: ipc.Params{Index: ptr(0)},
			plugin: PluginQueueMsg{Op: "remove", Index: 0},
			want: func(s queueOpState) bool {
				return s.queue == "b c" && s.saved == "b c" && s.stops == 1 && s.undo && s.undoHint && !s.preload
			},
		},
		{
			// A provider list replaced the queue while a.mp3 plays, so a.mp3
			// plays detached from the new list. Its selected row is not the
			// playing track, so the removal does not stop playback.
			name:   "remove the selected row while a detached track plays",
			cursor: 0,
			setup: func(m *Model) {
				m.replacePlayerPlaylist([]playlist.Track{{Path: "/music/p.mp3"}, {Path: "/music/q.mp3"}}, queueOrigin{})
			},
			key:    func(*Model) tea.Msg { return tea.KeyPressMsg{Text: "x"} },
			method: "queue.remove", params: ipc.Params{Index: ptr(0)},
			plugin: PluginQueueMsg{Op: "remove", Index: 0},
			want: func(s queueOpState) bool {
				return s.queue == "q" && s.saved == "a b c" && s.loaded == "" && s.stops == 0 && s.undo && s.undoHint && s.preload
			},
		},
		{
			name:   "append",
			cursor: 1,
			key: func(m *Model) tea.Msg {
				m.plManager = plManagerState{visible: true, screen: plMgrScreenTracks, selPlaylist: "Other", tracks: []playlist.Track{d}}
				return tea.KeyPressMsg{Text: "A"}
			},
			method: "queue.add", params: ipc.Params{Tracks: []ipc.Track{{Path: d.Path}}},
			plugin: PluginQueueMsg{Op: "add_track", Track: d},
			want: func(s queueOpState) bool {
				return s.queue == "a b c d" && s.saved == "a b c" && s.cursor == 1 && s.loaded == "" && s.headerSegments == 3 && s.preload
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			states := map[string]queueOpState{}
			for _, entry := range []string{"key", "IPC", "plugin"} {
				m, lp, engine := queueOpModel(t, tc.shuffle, cmp.Or(tc.loaded, "Mix"), tc.cursor)
				if tc.setup != nil {
					tc.setup(&m)
				}
				switch entry {
				case "key":
					msg := tc.key(&m)
					next, _ := m.Update(msg)
					m = next.(Model)
				case "IPC":
					outcome := runIPC(t, &m, tc.method, tc.params)
					if outcome.code() != tc.wantCode {
						t.Fatalf("IPC %s: code %q (%s), want %q", tc.method, outcome.code(), outcome.message(), tc.wantCode)
					}
				case "plugin":
					next, _ := m.Update(tc.plugin)
					m = next.(Model)
				}
				states[entry] = queueOpStateOf(t, m, lp, engine)
			}
			want := states["key"]
			if !tc.want(want) {
				t.Fatalf("key state = %+v, want the edit done by the rule", want)
			}
			for entry, got := range states {
				wantEntry := want
				if entry != "key" {
					wantEntry.undo, wantEntry.undoHint = false, false
				}
				if got != wantEntry {
					t.Errorf("%s: state = %+v, want %+v", entry, got, wantEntry)
				}
			}
		})
	}
}

// queueOpModel returns a Model whose queue holds the tracks of the saved
// playlist Mix of a real local provider and mirrors the list loaded. It
// plays a.mp3, and the preload holds the next track.
func queueOpModel(t *testing.T, shuffle bool, loaded string, cursor int) (Model, *local.Provider, *playbackFakeEngine) {
	t.Helper()
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	tracks := []playlist.Track{
		{Path: "/music/a.mp3", Title: "A", Album: "X", DurationSecs: 180},
		{Path: "/music/b.mp3", Title: "B", Album: "X", DurationSecs: 180},
		{Path: "/music/c.mp3", Title: "C", Album: "Y", DurationSecs: 180},
	}
	lp := local.New(nil, nil)
	if err := lp.SavePlaylist("Mix", tracks); err != nil {
		t.Fatal(err)
	}
	engine := &playbackFakeEngine{playing: true, duration: 180 * time.Second, position: 179 * time.Second, hasPreload: true}
	m := Model{
		player:        engine,
		playlist:      playlist.New(),
		vis:           ui.NewVisualizer(44100),
		focus:         focusPlaylist,
		provider:      lp,
		localProvider: lp,
		providers:     []provider.Entry{{Key: "local", Name: "Local", Provider: lp}},
	}
	m.playlist.Replace(tracks)
	m.playlist.SetIndex(0)
	if shuffle {
		m.playlist.ToggleShuffle()
	}
	m.SetLoadedPlaylist(loaded)
	m.setHeaderStateFromTracks(tracks)
	m.playingTrack, m.playingTrackActive, m.playingTrackStarted = tracks[0], true, true
	next, _ := m.playlist.PeekNext()
	m.preloadFor = next.Path
	m.plCursor = cursor
	return m, lp, engine
}

func queueOpStateOf(t *testing.T, m Model, lp *local.Provider, engine *playbackFakeEngine) queueOpState {
	t.Helper()
	// A deleted Mix reads as no tracks.
	saved, err := lp.Tracks("Mix")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	state := queueOpState{
		queue:          queueOpPaths(m.playlist.Tracks()),
		saved:          queueOpPaths(saved),
		cursor:         m.plCursor,
		index:          m.playlist.Index(),
		loaded:         m.loadedPlaylist,
		headers:        m.showAlbumHeaders,
		headerSegments: m.headerSegments,
		undo:           m.playlistUndo != nil && m.playlistUndo.active,
		undoHint:       strings.Contains(m.status.text, "Ctrl+Z"),
		stops:          engine.stopCalls,
	}
	if next, ok := m.preloadTarget(); ok && (m.preloading || engine.hasPreload) {
		state.preload = m.preloadFor == next.Path
	}
	return state
}

// queueOpPaths returns the base names of the track paths without the .mp3
// extension, joined by spaces.
func queueOpPaths(tracks []playlist.Track) string {
	names := make([]string, len(tracks))
	for i, track := range tracks {
		names[i] = strings.TrimSuffix(strings.TrimPrefix(track.Path, "/music/"), ".mp3")
	}
	return strings.Join(names, " ")
}

// Ctrl+Z restores the row of the last x only while nobody edits the queue or
// loads another playlist after it. A track change, shuffle and repeat are no
// edits. After a later edit, a load or a remote removal, the undo is refused
// and changes nothing.
func TestPlaylistUndoRestoresOnlyTheLastEdit(t *testing.T) {
	d := playlist.Track{Path: "/music/d.mp3"}
	for _, tc := range []struct {
		name string
		// between runs after the x on b and before Ctrl+Z.
		between func(t *testing.T, m *Model, lp *local.Provider)
		refused bool
		// keepsUndo is true when a failed undo stays for a later Ctrl+Z.
		keepsUndo bool
		want      func(s queueOpState) bool
	}{
		{
			name: "right after the edit",
			want: func(s queueOpState) bool {
				return s.queue == "a b c" && s.saved == "a b c" && s.loaded == "Mix"
			},
		},
		{
			// The cursor follows the track change to c, and the row that
			// returns takes the view row of the cursor.
			name: "after a track change",
			between: func(t *testing.T, m *Model, _ *local.Provider) {
				runIPC(t, m, "player.next", ipc.Params{}).mustOK(t)
			},
			want: func(s queueOpState) bool {
				return s.queue == "a b c" && s.saved == "a b c" && s.loaded == "Mix" && s.index == 2 && s.cursor == 1
			},
		},
		{
			name: "after a repeat and a shuffle change",
			between: func(_ *testing.T, m *Model, _ *local.Provider) {
				m.playlist.SetRepeat(playlist.RepeatAll)
				m.playlist.ToggleShuffle()
			},
			want: func(s queueOpState) bool {
				return s.queue == "a b c" && s.saved == "a b c" && s.loaded == "Mix" && s.index == 0
			},
		},
		{
			// A track that starts stores its length in the file.
			name: "after a new length in the file",
			between: func(t *testing.T, _ *Model, lp *local.Provider) {
				if err := lp.UpdatePlaylist("Mix", func(tracks []playlist.Track) ([]playlist.Track, error) {
					tracks[1].DurationSecs = 200
					return tracks, nil
				}); err != nil {
					t.Fatal(err)
				}
			},
			want: func(s queueOpState) bool {
				return s.queue == "a b c" && s.saved == "a b c" && s.loaded == "Mix"
			},
		},
		{
			// The undo puts back only the removed track, so a track that
			// another writer added to the file is kept.
			name: "after another writer added to the file",
			between: func(t *testing.T, _ *Model, _ *local.Provider) {
				if err := local.New(nil, nil).AddTrack("Mix", d); err != nil {
					t.Fatal(err)
				}
			},
			want: func(s queueOpState) bool {
				return s.queue == "a b c" && s.saved == "a b c d" && s.loaded == "Mix"
			},
		},
		{
			name: "after the file was deleted",
			between: func(t *testing.T, _ *Model, lp *local.Provider) {
				if err := lp.DeletePlaylist("Mix"); err != nil {
					t.Fatal(err)
				}
			},
			refused:   true,
			keepsUndo: true,
			want: func(s queueOpState) bool {
				return s.queue == "a c" && s.saved == "" && s.loaded == "Mix"
			},
		},
		{
			name: "after a Plugin append",
			between: func(t *testing.T, m *Model, _ *local.Provider) {
				next, _ := m.Update(PluginQueueMsg{Op: "add_track", Track: d})
				*m = next.(Model)
			},
			refused: true,
			want: func(s queueOpState) bool {
				return s.queue == "a c d" && s.saved == "a c" && s.loaded == ""
			},
		},
		{
			name: "after an IPC removal",
			between: func(t *testing.T, m *Model, _ *local.Provider) {
				runIPC(t, m, "queue.remove", ipc.Params{Index: ptr(1)}).mustOK(t)
			},
			refused: true,
			want: func(s queueOpState) bool {
				return s.queue == "a" && s.saved == "a" && s.loaded == "Mix"
			},
		},
		{
			name: "after an IPC move",
			between: func(t *testing.T, m *Model, _ *local.Provider) {
				runIPC(t, m, "queue.move", ipc.Params{From: ptr(0), To: ptr(1)}).mustOK(t)
			},
			refused: true,
			want: func(s queueOpState) bool {
				return s.queue == "c a" && s.saved == "c a" && s.loaded == "Mix"
			},
		},
		{
			name: "after a load of another playlist",
			between: func(t *testing.T, m *Model, lp *local.Provider) {
				other := []playlist.Track{{Path: "/music/b.mp3"}, {Path: "/music/q.mp3"}}
				if err := lp.SavePlaylist("Other", other); err != nil {
					t.Fatal(err)
				}
				m.plManager = plManagerState{selPlaylist: "Other", tracks: other}
				m.plMgrLoadAndPlay(0)
			},
			refused: true,
			want: func(s queueOpState) bool {
				return s.queue == "b q" && s.saved == "a c" && s.loaded == "Other"
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, lp, engine := queueOpModel(t, false, "Mix", 1)
			next, _ := m.Update(tea.KeyPressMsg{Text: "x"})
			m = next.(Model)
			if m.playlistUndo == nil || !m.playlistUndo.active {
				t.Fatal("x recorded no undo")
			}
			if tc.between != nil {
				tc.between(t, &m, lp)
			}
			next, _ = m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
			m = next.(Model)
			got := queueOpStateOf(t, m, lp, engine)
			if got.undo != tc.keepsUndo || !tc.want(got) {
				t.Fatalf("state after Ctrl+Z = %+v", got)
			}
			if restored := strings.HasPrefix(m.status.text, "Restored"); restored == tc.refused {
				t.Fatalf("status = %q, want refused %v", m.status.text, tc.refused)
			}
			if tc.refused {
				other, err := lp.Tracks("Other")
				if err == nil && queueOpPaths(other) != "b q" {
					t.Fatalf("Other = %q, want b q", queueOpPaths(other))
				}
			}
		})
	}
}

// x on the playing track stops playback and makes the next row the current one.
// Once that row plays, Ctrl+Z puts the removed track back above it.
func TestUndoAfterTheNextRowStarts(t *testing.T) {
	for _, tc := range []struct {
		key     string // the key between x and Ctrl+Z
		playing string
		next    string // the track that plays after the current one
	}{
		{key: "down", next: "/music/b.mp3"},
		{key: "enter", playing: "/music/b.mp3", next: "/music/c.mp3"},
		{key: "space", playing: "/music/b.mp3", next: "/music/c.mp3"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			m, _, _ := queueOpModel(t, false, "", 0)
			pressKeys(t, &m, "x", tc.key, "ctrl+z")
			if got := queueOpPaths(m.playlist.Tracks()); got != "a b c" {
				t.Fatalf("queue = %q, want the removed track back", got)
			}
			next, _ := m.playlist.PeekNext()
			if m.playingTrack.Path != tc.playing || next.Path != tc.next {
				t.Errorf("%q plays and %q is next, want %q and %q", m.playingTrack.Path, next.Path, tc.playing, tc.next)
			}
		})
	}
}

// With shuffle on, a play-now action must not skip the tracks that wait in
// the play order. An action that adds a track starts it after the current
// one. An action that replaces the queue puts its start track first.
func TestPlayNowKeepsTheShuffledTracksThatWait(t *testing.T) {
	old := make([]playlist.Track, 300)
	for i := range old {
		old[i] = playlist.Track{Path: fmt.Sprintf("/music/old%d.mp3", i), DurationSecs: 180}
	}
	added := []playlist.Track{{Path: "/music/new0.mp3"}, {Path: "/music/new1.mp3"}}
	for _, tc := range []struct {
		name string
		// idle is true when the action starts the track only while no track
		// plays.
		idle bool
		// replaces is the index of the start track in a new queue, or -1
		// when the action adds tracks to the queue.
		replaces int
		start    func(t *testing.T, m *Model)
	}{
		{name: "play a search result", replaces: -1, start: func(_ *testing.T, m *Model) { m.playTrackImmediate(added[0]) }},
		{name: "play an album", replaces: -1, start: func(_ *testing.T, m *Model) { m.playAlbumImmediate(playlist.Track{}, added) }},
		{name: "append a search result while stopped", idle: true, replaces: -1, start: func(_ *testing.T, m *Model) { m.appendTrack(added[0]) }},
		{name: "append an album while stopped", idle: true, replaces: -1, start: func(_ *testing.T, m *Model) { m.appendAlbum(playlist.Track{}, added) }},
		{name: "play in the browser", replaces: -1, start: func(t *testing.T, m *Model) {
			m.navBrowser = navBrowserState{visible: true, tracks: added}
			m.handleNavTrackListKey(tea.KeyPressMsg{Code: tea.KeyEnter})
		}},
		{name: "append in the browser while stopped", idle: true, replaces: -1, start: func(t *testing.T, m *Model) {
			m.navBrowser = navBrowserState{visible: true, tracks: added}
			m.handleNavTrackListKey(tea.KeyPressMsg{Text: "a"})
		}},
		{name: "play the episodes of a show", replaces: -1, start: func(_ *testing.T, m *Model) {
			m.appendSubscriptionTracks(added, subsLoadPlay, "Show")
		}},
		{name: "open a URL while stopped", idle: true, replaces: -1, start: func(_ *testing.T, m *Model) {
			m.feedRequest = 1
			m.handleFeedsLoaded(feedsLoadedMsg{tracks: added, autoPlay: true, gen: 1})
		}},
		{name: "add files while stopped", idle: true, replaces: -1, start: func(_ *testing.T, m *Model) {
			m.handleFBTracksResolved(fbTracksResolvedMsg{tracks: added})
		}},
		{name: "queue.add with play", replaces: -1, start: func(t *testing.T, m *Model) {
			tracks := []ipc.Track{{Path: added[0].Path}, {Path: added[1].Path}}
			runIPC(t, m, "queue.add", ipc.Params{Tracks: tracks, Play: true}).mustOK(t)
		}},
		{name: "play a row of the playlist manager", replaces: 7, start: func(_ *testing.T, m *Model) {
			m.plManager = plManagerState{selPlaylist: "Other", tracks: old}
			m.plMgrLoadAndPlay(7)
		}},
		{name: "resume the last list of a source", replaces: 7, start: func(_ *testing.T, m *Model) {
			name := providerName(m.provider)
			m.listening.bookmarks = map[string]sourceBookmark{name: {tracks: old, index: 7}}
			m.listening.restoreName = name
			m.finishSourceResume(true)
		}},
		{name: "restore the track of the last session", replaces: 7, start: func(_ *testing.T, m *Model) {
			m.SetInitialTrack(7)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := keybindingTestModel()
			m.player.(*playbackFakeEngine).playing = !tc.idle
			m.playlist.Add(old...)
			m.playlist.ToggleShuffle()
			for range 3 {
				m.playlist.Next()
			}
			current := m.playlist.OrderPosition(m.playlist.Index())
			order, _ := m.playlist.OrderWindow(0, m.playlist.Len())
			tc.start(t, &m)

			if tc.replaces >= 0 {
				if got := m.playlist.Index(); got != tc.replaces || m.playlist.OrderPosition(got) != 0 {
					t.Fatalf("track %d plays at position %d of the play order, want track %d at position 0", got, m.playlist.OrderPosition(got), tc.replaces)
				}
				return
			}
			if got := m.playlist.Index(); got != len(old) {
				t.Fatalf("track %d plays, want the first added track %d", got, len(old))
			}
			if got := m.playlist.OrderPosition(len(old)); got != current+1 {
				t.Fatalf("the added track has position %d in the play order, want %d after the current one", got, current+1)
			}
			after, _ := m.playlist.OrderWindow(0, m.playlist.Len())
			if !slices.Equal(after[:current+1], order[:current+1]) {
				t.Fatalf("the tracks that played are %v, want %v", after[:current+1], order[:current+1])
			}
		})
	}
}

// A play-next edit has the same undo rule. An entry that played since the
// edit does not come back.
func TestPlayNextUndoAfterATrackChange(t *testing.T) {
	for _, tc := range []struct {
		name   string
		queue  []int // the play-next tracks before the edit
		key    string
		status string
		want   []int // the play-next tracks after the undo
	}{
		{name: "a dequeued track returns", queue: []int{1, 2}, key: "a", status: "Restored previous playlist state", want: []int{1}},
		{name: "a queued track plays", key: "a", status: "Can't undo: the track already played"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _, _ := queueOpModel(t, false, "Mix", 1)
			for _, i := range tc.queue {
				m.playlist.Queue(i)
			}
			pressKeys(t, &m, tc.key)
			runIPC(t, &m, "player.next", ipc.Params{}).mustOK(t)
			playing := m.playlist.Index()
			pressKeys(t, &m, "ctrl+z")
			if m.status.text != tc.status {
				t.Fatalf("status = %q, want %q", m.status.text, tc.status)
			}
			var got []int
			for _, entry := range m.playlist.QueueEntries() {
				got = append(got, entry.TrackIndex)
			}
			if !slices.Equal(got, tc.want) || m.playlist.Index() != playing {
				t.Fatalf("play-next = %v with track %d playing, want %v with track %d", got, m.playlist.Index(), tc.want, playing)
			}
		})
	}
}

// When no track after the one that played starts, the queue goes back to the first
// of them. That is no edit, so Ctrl+Z still undoes the edit before it.
func TestUndoAfterTheQueueWentBack(t *testing.T) {
	for _, tt := range []struct {
		name     string
		playNext []int // the play-next tracks before the edit
		row      int
		key      string
		current  int   // the track that is current after the undo
		want     []int // the play-next tracks after the undo
	}{
		{name: "a removed track returns", row: 1, key: "x", current: 2},
		{name: "a dequeued track returns", playNext: []int{1, 2}, row: 2, key: "a", current: 1, want: []int{2}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			missing := errors.New("no such file or directory")
			engine := &flakyEngine{play: playsUnless(map[string]error{"/music/b.mp3": missing, "/music/c.mp3": missing, "/music/d.mp3": missing}, "/music/a.mp3")}
			m := newHeadlessModel(t, engine, nil,
				playlist.Track{Path: "/music/a.mp3"}, playlist.Track{Path: "/music/b.mp3"},
				playlist.Track{Path: "/music/c.mp3"}, playlist.Track{Path: "/music/d.mp3"})
			m.headless, m.focus = false, focusPlaylist
			playFor(t, &m, 0)
			for _, i := range tt.playNext {
				m.playlist.Queue(i)
			}
			m.plCursor = tt.row
			pressKeys(t, &m, tt.key)
			tickFor(t, &m, 20)
			if engine.playing || len(engine.playCalls) < 3 {
				t.Fatalf("playing = %v, starts = %v, want a stop after each track failed", engine.playing, engine.playCalls)
			}

			pressKeys(t, &m, "ctrl+z")
			if got := queueOpPaths(m.playlist.Tracks()); got != "a b c d" || m.playlist.Index() != tt.current || m.status.text != "Restored previous playlist state" {
				t.Fatalf("queue = %q, current = %d, status = %q, want each track and track %d", got, m.playlist.Index(), m.status.text, tt.current)
			}
			var next []int
			for _, entry := range m.playlist.QueueEntries() {
				next = append(next, entry.TrackIndex)
			}
			if !slices.Equal(next, tt.want) {
				t.Fatalf("play-next = %v, want %v", next, tt.want)
			}
		})
	}
}

// The player and the playlist manager keep separate undo records. The status
// line offers Ctrl+Z only while the key undoes the edit that it names.
func TestUndoHintFollowsTheScreen(t *testing.T) {
	for _, tc := range []struct {
		name string
		// keys runs from the player. The queue mirrors Mix.
		keys []string
		// want is the status after keys, and undone the status after Ctrl+Z.
		want, undone string
	}{
		{name: "a removal in the player", keys: []string{"x"}, want: `Ctrl+Z to undo. Playback stopped. Removed from "Mix": A`, undone: "Restored previous playlist state"},
		{name: "a removal in the player, then the manager", keys: []string{"x", "p"}, want: `Playback stopped. Removed from "Mix": A`, undone: "Nothing to undo"},
		{name: "a queue edit in the player, then the manager", keys: []string{"a", "p"}, want: "Queued at 1.", undone: "Nothing to undo"},
		{name: "a delete in the manager", keys: []string{"p", "x", "y"}, want: `Ctrl+Z to undo. Deleted "Mix"`, undone: `Restored "Mix"`},
		{name: "a delete in the manager, then the player", keys: []string{"p", "x", "y", "esc"}, want: `Deleted "Mix"`, undone: "Nothing to undo"},
		{name: "a delete in the manager, then its filter", keys: []string{"p", "x", "y", "/"}, want: `Ctrl+Z to undo. Deleted "Mix"`, undone: `Restored "Mix"`},
		{name: "a delete in the manager, then the device picker", keys: []string{"p", "x", "y", "d"}, want: `Ctrl+Z to undo. Deleted "Mix"`, undone: `Restored "Mix"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, lp, _ := queueOpModel(t, false, "Mix", 0)
			press := func(keys ...string) {
				for _, key := range keys {
					msg, ok := keyPressFor(key)
					if !ok {
						t.Fatalf("unknown key %q", key)
					}
					next, _ := m.Update(msg)
					m = next.(Model)
				}
			}
			press(tc.keys...)
			if m.status.text != tc.want {
				t.Fatalf("status = %q, want %q", m.status.text, tc.want)
			}
			press("ctrl+z")
			if m.status.text != tc.undone {
				t.Fatalf("status after Ctrl+Z = %q, want %q", m.status.text, tc.undone)
			}
			if tracks, err := lp.Tracks("Mix"); strings.HasPrefix(tc.undone, "Restored") && (err != nil || len(tracks) != 3) {
				t.Fatalf("Mix holds %d tracks, error %v, want 3", len(tracks), err)
			}
		})
	}
}

// Some replaces of the queue ask no question. Ctrl+Z brings a queue back that
// no saved playlist holds, and the track that plays goes on.
func TestUndoBringsTheReplacedQueueBack(t *testing.T) {
	list := []playlist.Track{{Path: "/music/x.mp3", Title: "X"}, {Path: "/music/y.mp3", Title: "Y"}}
	update := func(m *Model, msg tea.Msg) tea.Cmd {
		next, cmd := m.Update(msg)
		*m = next.(Model)
		return cmd
	}
	press := func(m *Model, keys ...string) {
		for _, key := range keys {
			msg, _ := keyPressFor(key)
			update(m, msg)
		}
	}
	openList := func(_ *testing.T, m *Model) {
		update(m, tracksLoadedMsg{tracks: list, playlistID: "list", providerName: m.provider.Name(), gen: m.requests.tracks})
	}
	playSaved := func(t *testing.T, m *Model) {
		if err := m.localProvider.(*local.Provider).SavePlaylist("Road Trip", list); err != nil {
			t.Fatal(err)
		}
		press(m, "p")
		m.plManager.cursor = slices.IndexFunc(m.plManager.playlists, func(p playlist.PlaylistInfo) bool { return p.Name == "Road Trip" })
		enter, _ := keyPressFor("enter")
		for _, msg := range runCmd(update(m, enter)) {
			update(m, msg)
		}
		press(m, "p")
	}
	feed := playlist.Track{Path: "https://example.com/feed.xml", Title: "Feed", Feed: true}
	for _, tc := range []struct {
		name string
		// loaded is the list that the old queue mirrors, and setup changes
		// that queue.
		loaded  string
		setup   func(m *Model)
		replace func(t *testing.T, m *Model)
		// then runs between the replace and Ctrl+Z.
		then func(m *Model)
		// want is the status after the replace, and undone the status after
		// Ctrl+Z.
		want, undone string
		// queue holds the paths after Ctrl+Z, and next the track that plays
		// after the current one.
		queue, next string
	}{
		{
			name: "a list of the source", replace: openList,
			want: "Ctrl+Z to undo. Replaced the queue", undone: "Restored previous playlist state", queue: "a b c", next: "c",
		},
		{
			name: "an album of the browser",
			replace: func(_ *testing.T, m *Model) {
				m.navBrowser = navBrowserState{visible: true, openInPlaylist: true, prov: m.provider}
				update(m, navTracksLoadedMsg{tracks: list, gen: m.requests.nav})
			},
			want: "Ctrl+Z to undo. Replaced queue with 2 tracks", undone: "Restored previous playlist state", queue: "a b c", next: "c",
		},
		{
			name: "a playlist of the manager", replace: playSaved,
			want: "Ctrl+Z to undo. Replaced the queue", undone: "Restored previous playlist state", queue: "a b c", next: "a",
		},
		{
			name: "a feed row",
			setup: func(m *Model) {
				tracks := m.playlist.Tracks()
				tracks[1] = feed
				m.playlist.ReplaceAt(tracks, 1)
			},
			replace: func(_ *testing.T, m *Model) {
				update(m, feedTrackResolvedMsg{tracks: list, gen: m.requests.stream, queue: m.requests.queue})
			},
			want: "Ctrl+Z to undo. Loaded 2 episodes", undone: "Restored previous playlist state", queue: "a " + feed.Path + " c", next: "c",
		},
		{
			name: "a list, then the next track", replace: openList,
			then: func(m *Model) { settlePlay(t, m, m.nextTrack()) },
			want: "Ctrl+Z to undo. Replaced the queue", undone: "Restored previous playlist state", queue: "a b c", next: "a",
		},
		{
			name: "a list, then a removal", replace: openList,
			then: func(m *Model) { m.removeTrack(0, false) },
			want: "Ctrl+Z to undo. Replaced the queue", undone: "Can't undo: the playlist changed since the edit", queue: "y", next: "y",
		},
		{
			name: "a list, then a new track", replace: openList,
			then: func(m *Model) { m.appendTracks(playlist.Track{Path: "/music/z.mp3"}) },
			want: "Ctrl+Z to undo. Replaced the queue", undone: "Nothing to undo", queue: "x y z", next: "x",
		},
		{
			name: "a list while the queue loads", replace: openList,
			setup: func(m *Model) { m.tracksPaging = true },
			want:  "Ctrl+Z to undo. Replaced the queue", undone: "Restored only the tracks that had loaded", queue: "a b c", next: "c",
		},
		{
			name: "a list over a saved playlist", loaded: "Mix", replace: openList,
			undone: "Nothing to undo", queue: "x y", next: "x",
		},
		{
			name: "a remote load",
			replace: func(t *testing.T, m *Model) {
				runIPC(t, m, "queue.load", ipc.Params{Provider: "local", Playlist: "Mix"}).mustOK(t)
			},
			undone: "Nothing to undo", queue: "a b c", next: "b",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _, _ := queueOpModel(t, false, tc.loaded, 1)
			m.playlist.Queue(2)
			if tc.setup != nil {
				tc.setup(&m)
			}
			playNext, cursor := m.playlist.QueueTracks(), m.plCursor
			tc.replace(t, &m)
			if m.status.text != tc.want {
				t.Fatalf("status = %q, want %q", m.status.text, tc.want)
			}
			if tc.then != nil {
				tc.then(&m)
			}
			playing, _ := m.currentPlaybackTrack()

			press(&m, "ctrl+z")
			if m.status.text != tc.undone {
				t.Fatalf("status after Ctrl+Z = %q, want %q", m.status.text, tc.undone)
			}
			if got := queueOpPaths(m.playlist.Tracks()); got != tc.queue {
				t.Fatalf("queue = %q, want %q", got, tc.queue)
			}
			if now, _ := m.currentPlaybackTrack(); now.Path != playing.Path {
				t.Errorf("Ctrl+Z changed the track that plays from %s to %s", playing.Path, now.Path)
			}
			if strings.HasPrefix(tc.undone, "Restored") {
				if got := m.playlist.QueueTracks(); queueOpPaths(got) != queueOpPaths(playNext) {
					t.Errorf("play-next = %q, want %q", queueOpPaths(got), queueOpPaths(playNext))
				}
				if m.plCursor != cursor {
					t.Errorf("cursor = %d, want %d", m.plCursor, cursor)
				}
			}
			if next, _ := m.preloadTarget(); queueOpPaths([]playlist.Track{next}) != tc.next {
				t.Errorf("next track = %s, want %s", next.Path, tc.next)
			}
		})
	}
}

// Shuffle and repeat are settings and no part of the queue, so the undo of a
// replace keeps them. Later pages of the new list do not reach the old queue.
func TestUndoOfAReplaceKeepsTheModes(t *testing.T) {
	m, _, _ := queueOpModel(t, false, "", 1)
	prov := &pagerProv{name: "Pager", pages: [][]playlist.Track{pageOf("x"), pageOf("y")}}
	m.provider = prov
	page := loadPages(t, &m, m.fetchProviderTracks("list"), 1)
	m.setShuffle(true)
	m.setRepeat(playlist.RepeatAll)

	undo, _ := keyPressFor("ctrl+z")
	updated, _ := m.Update(undo)
	m = updated.(Model)
	loadPages(t, &m, page, 1)
	got := strings.Fields(queueOpPaths(m.playlist.Tracks()))
	slices.Sort(got)
	if want := []string{"a", "b", "c"}; !slices.Equal(got, want) {
		t.Errorf("queue = %v, want %v", got, want)
	}
	if current, _ := m.playlist.Current(); current.Title != "A" || m.playbackDetached {
		t.Errorf("current track = %q, detached %v, want A", current.Title, m.playbackDetached)
	}
	if !m.playlist.Shuffled() || m.playlist.Repeat() != playlist.RepeatAll {
		t.Errorf("shuffle = %v, repeat = %v, want both on", m.playlist.Shuffled(), m.playlist.Repeat())
	}
}

// A move to the same index is no error and changes nothing.
func TestMoveToTheSameIndex(t *testing.T) {
	for _, method := range []string{"queue.move", "playnext.move"} {
		t.Run(method, func(t *testing.T) {
			m, lp, engine := queueOpModel(t, false, "Mix", 1)
			m.playlist.Queue(1)
			m.playlist.Queue(2)
			before, revision := queueOpStateOf(t, m, lp, engine), m.playlist.Revision()
			runIPC(t, &m, method, ipc.Params{From: ptr(1), To: ptr(1)}).mustOK(t)
			if got := queueOpStateOf(t, m, lp, engine); got != before || m.playlist.Revision() != revision {
				t.Errorf("state = %+v at revision %d, want %+v at %d", got, m.playlist.Revision(), before, revision)
			}
		})
	}
}
