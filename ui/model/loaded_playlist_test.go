package model

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/external/local"
	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/ui"
)

// The queue edits, the playlist manager and the duration backfill save
// through playlistUpdater. A changed method set would make them skip the save.
var _ playlistUpdater = (*local.Provider)(nil)
var _ playlistRowEditor = (*local.Provider)(nil)

func TestPlaylistPickerFilterTargetsVisibleRow(t *testing.T) {
	for _, key := range []string{"enter", "p"} {
		t.Run(key, func(t *testing.T) {
			m, lp, _ := queueOpModel(t, false, "Mix", 0)
			if err := lp.AddTrack("Rock", playlist.Track{Path: "/old.mp3", Title: "Old"}); err != nil {
				t.Fatal(err)
			}
			m.openPlaylistPicker([]playlist.Track{{Path: "/new.mp3", Title: "New"}}, "")
			m.handlePlaylistPickerKey(tea.KeyPressMsg{Text: "/"})
			m.handlePaste("roc")
			m.handlePlaylistPickerKey(tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.plPickerCount() != 2 || !m.plPicker.visible {
				t.Fatal("filter did not keep Rock and New playlist")
			}
			m.handlePlaylistPickerKey(tea.KeyPressMsg{Text: key})
			got, err := lp.Tracks("Rock")
			want := []string{"Old", "New"}
			if key == "p" {
				slices.Reverse(want)
			}
			if err != nil || !slices.Equal(trackTitles(got), want) || m.loadedPlaylist != "Mix" {
				t.Fatalf("saved %v, loaded %s, err %v", trackTitles(got), m.loadedPlaylist, err)
			}
		})
	}
}

func TestPlaybackHeaderShowsWriteTarget(t *testing.T) {
	m, _, _ := queueOpModel(t, false, "Mix", 0)
	m.layout.panelWidth = 72
	if header := stripAnsi(m.renderPlaybackHeader()); !strings.Contains(header, "[Auto-save: Mix]") {
		t.Fatal(header)
	}
	m.appendTracks(playlist.Track{Path: "/new.mp3"})
	if header := stripAnsi(m.renderPlaybackHeader()); !strings.Contains(header, "[Temporary]") || strings.Contains(header, "Auto-save") {
		t.Fatal(header)
	}
}

func TestManagerUndoProtectsLaterWrites(t *testing.T) {
	for _, tc := range []struct {
		name       string
		deleteList bool
		replace    bool
		want       []string
	}{
		{"append", false, false, []string{"A", "B", "C", "New"}},
		{"replace", false, true, []string{"New"}},
		{"recreate", true, true, []string{"New"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, lp, _ := queueOpModel(t, false, "Mix", 0)
			m.openPlaylistManager()
			if !tc.deleteList {
				m.plMgrEnterTrackList("Mix")
			}
			m.handlePlaylistManagerKey(tea.KeyPressMsg{Text: "x"})
			if tc.deleteList {
				m.handlePlaylistManagerKey(tea.KeyPressMsg{Text: "y"})
			}
			if m.loadedPlaylist != "" || m.playlist.Len() != 3 {
				t.Fatalf("expected temporary playback copy, got %q with %d tracks", m.loadedPlaylist, m.playlist.Len())
			}
			other := local.New(nil, nil)
			track := playlist.Track{Path: "/new.mp3", Title: "New"}
			var err error
			if tc.replace {
				err = other.SavePlaylist("Mix", []playlist.Track{track})
			} else {
				err = other.AddTrack("Mix", track)
			}
			if err != nil {
				t.Fatal(err)
			}
			m.handlePlaylistManagerKey(tea.KeyPressMsg{Text: "u"})
			got, err := lp.Tracks("Mix")
			if err != nil || !slices.Equal(trackTitles(got), tc.want) || (m.status.kind == feedbackError) != tc.replace {
				t.Fatalf("after undo: %v, %v, status %s", trackTitles(got), err, m.status.text)
			}
		})
	}
}

// Each press of s sorts and saves the playlist. The presses in a row are one
// edit, so one undo returns to the order that the user made.
func TestManagerUndoReturnsToTheOrderBeforeTheSorts(t *testing.T) {
	added := playlist.Track{Path: "/music/added.mp3", Title: "Added", TrackNumber: 9}
	for _, tc := range []struct {
		name string
		keys []string
		// between runs after the first key.
		between func(t *testing.T, other *local.Provider)
		want    []string
	}{
		{name: "one sort", keys: []string{"s"}, want: []string{"A3", "B2", "A1", "B5", "A2"}},
		{name: "three sorts", keys: []string{"s", "s", "s"}, want: []string{"A3", "B2", "A1", "B5", "A2"}},
		{name: "a sort in each mode", keys: []string{"s", "s", "s", "s", "s", "s", "s"}, want: []string{"A3", "B2", "A1", "B5", "A2"}},
		{
			name: "a track that another writer adds stays",
			keys: []string{"s", "s"},
			between: func(t *testing.T, other *local.Provider) {
				if err := other.AddTrack("Trip", added); err != nil {
					t.Fatal(err)
				}
			},
			want: []string{"A3", "B2", "A1", "B5", "A2", "Added"},
		},
		{
			// The first sort can no longer be undone, so the order before
			// the last sort returns.
			name: "a change of another writer stays",
			keys: []string{"s", "s"},
			between: func(t *testing.T, other *local.Provider) {
				if err := other.SavePlaylist("Trip", []playlist.Track{{Path: "/music/B2.mp3", Title: "B2"}, {Path: "/music/A1.mp3", Title: "A1"}}); err != nil {
					t.Fatal(err)
				}
			},
			want: []string{"B2", "A1"},
		},
		{
			// A move ends the row of sorts, so the undo returns to the last
			// sorted order.
			name: "a move after the sorts",
			keys: []string{"s", "s", "]"},
			want: []string{"A1", "A2", "A3", "B2", "B5"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
			lp := local.New(nil, nil)
			tracks := []playlist.Track{
				{Path: "/music/A3.mp3", Title: "A3", TrackNumber: 3, Artist: "Alpha", Album: "Z"},
				{Path: "/music/B2.mp3", Title: "B2", TrackNumber: 2, Artist: "Beta", Album: "Y"},
				{Path: "/music/A1.mp3", Title: "A1", TrackNumber: 1, Artist: "Alpha", Album: "Z"},
				{Path: "/music/B5.mp3", Title: "B5", TrackNumber: 5, Artist: "Beta", Album: "X"},
				{Path: "/music/A2.mp3", Title: "A2", TrackNumber: 2, Artist: "Alpha", Album: "Z"},
			}
			if err := lp.SavePlaylist("Trip", tracks); err != nil {
				t.Fatal(err)
			}
			m := Model{player: &playbackFakeEngine{}, playlist: playlist.New(), vis: ui.NewVisualizer(44100), provider: lp, localProvider: lp}
			m.plManager.visible = true
			m.plMgrEnterTrackList("Trip")
			for i, key := range tc.keys {
				m.handlePlaylistManagerKey(tea.KeyPressMsg{Text: key})
				if m.status.kind == feedbackError || m.status.kind == feedbackWarning {
					t.Fatalf("status after %s: %s", key, m.status.text)
				}
				if i == 0 && tc.between != nil {
					tc.between(t, local.New(nil, nil))
				}
			}
			m.handlePlaylistManagerKey(tea.KeyPressMsg{Text: "u"})
			deliver(&m, m.reloadLocalTracks())
			got, err := lp.Tracks("Trip")
			if err != nil || !slices.Equal(trackTitles(got), tc.want) || !slices.Equal(trackTitles(m.plManager.tracks), tc.want) {
				t.Fatalf("after undo: file %v, screen %v, error %v, status %q, want %v", trackTitles(got), trackTitles(m.plManager.tracks), err, m.status.text, tc.want)
			}
			m.handlePlaylistManagerKey(tea.KeyPressMsg{Text: "u"})
			if m.status.text != "Nothing to undo" {
				t.Fatalf("status after a second undo = %q", m.status.text)
			}
		})
	}
}

// The header of the tracks screen names a sort key only while the rows have
// that order.
func TestManagerHeaderNamesTheSortOfTheRows(t *testing.T) {
	for _, tc := range []struct {
		keys []string
		want string // the sort key in the header, or "" for none
	}{
		{[]string{"s"}, "track"},
		{[]string{"s", "s"}, "title"},
		{[]string{"s", "u"}, ""},
		{[]string{"s", "s", "u"}, ""},
		{[]string{"s", "]"}, ""},
		{[]string{"s", "]", "u"}, "track"},
		{[]string{"s", "]", "s", "u"}, ""},
		{[]string{"s", "x"}, "track"},
		{[]string{"s", "x", "u"}, "track"},
		{[]string{"s", "add"}, ""},
		{[]string{"s", "dir"}, ""},
		{[]string{"s", "down", "w", "p"}, ""},
	} {
		t.Run(strings.Join(tc.keys, " "), func(t *testing.T) {
			m, _, _ := queueOpModel(t, false, "", 0)
			m.layout.panelWidth = 80
			m.plManager.visible = true
			m.plMgrEnterTrackList("Mix")
			for _, key := range tc.keys {
				switch key {
				case "add":
					if _, _, err := m.writeTracksToPlaylist("Mix", []playlist.Track{{Path: "/music/0.mp3", Title: "0"}}); err != nil {
						t.Fatal(err)
					}
					m.refreshPlaylistManagerAfterWrite("Mix")
				case "dir":
					dir := t.TempDir()
					if err := os.WriteFile(filepath.Join(dir, "0.mp3"), nil, 0o600); err != nil {
						t.Fatal(err)
					}
					m.plMgrAddDirSources("Mix", []string{dir})
				default:
					msg, _ := keyPressFor(key)
					m.handleKey(msg)
				}
				deliver(&m, m.reloadLocalTracks())
			}
			_, got, _ := strings.Cut(ansi.Strip(m.plMgrHeaderLine()), "sort: ")
			if got, _, _ = strings.Cut(got, " "); got != tc.want {
				t.Errorf("header %q names the sort %q, want %q", ansi.Strip(m.plMgrHeaderLine()), got, tc.want)
			}
		})
	}
}

func TestQueueEditKeepsDuplicateIdentityAndDirectorySlots(t *testing.T) {
	m, lp, _ := queueOpModel(t, false, "Mix", 0)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "D.mp3"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := lp.SavePlaylist("Mix", []playlist.Track{{Path: "/a.mp3", Title: "A1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := lp.AddDirSource("Mix", dir); err != nil {
		t.Fatal(err)
	}
	if err := lp.UpdatePlaylist("Mix", func(ts []playlist.Track) ([]playlist.Track, error) {
		return append(ts, playlist.Track{Path: "/a.mp3", Title: "A2"}, playlist.Track{Path: "/b.mp3", Title: "B"}), nil
	}); err != nil {
		t.Fatal(err)
	}
	tracks, err := lp.Tracks("Mix")
	if err != nil {
		t.Fatal(err)
	}
	m.playlist.Replace(tracks)
	check := func(want ...string) {
		t.Helper()
		saved, err := lp.Tracks("Mix")
		live := trackTitles(m.playlist.Tracks())
		if err != nil || !slices.Equal(trackTitles(saved), want) || !slices.Equal(live, want) {
			t.Fatalf("disk %v, live %v, want %v, err %v", trackTitles(saved), live, want, err)
		}
	}
	if _, err := m.moveTrack(0, 1); err != errQueueDirTrack {
		t.Fatalf("move directory: %v", err)
	}
	check("A1", "D", "A2", "B")
	if _, err := m.removeTrack(2, true); err != nil {
		t.Fatal(err)
	}
	check("A1", "D", "B")
	m.undoPlaylistMutation()
	check("A1", "D", "A2", "B")
	if _, err := m.removeTrack(0, true); err != nil {
		t.Fatal(err)
	}
	check("D", "A2", "B")
	m.undoPlaylistMutation()
	check("A1", "D", "A2", "B")
	// A move shifts the rows between the two positions, so a move across
	// a directory row would move that row too.
	if _, err := m.moveTrack(0, 2); err != errQueueDirTrack {
		t.Fatalf("move across the directory: %v", err)
	}
	check("A1", "D", "A2", "B")
	if _, err := m.moveTrack(2, 3); err != nil {
		t.Fatal(err)
	}
	check("A1", "D", "B", "A2")
	if _, err := m.reverseTracks(); err != nil {
		t.Fatal(err)
	}
	check("A2", "D", "B", "A1")
}

func TestManagerMarkFollowsPrepend(t *testing.T) {
	m, p, _ := queueOpModel(t, false, "Mix", 0)
	m.openPlaylistManager()
	m.plMgrEnterTrackList("Mix")
	m.plManager.cursor = 2
	m.handlePlaylistManagerKey(tea.KeyPressMsg{Code: tea.KeySpace})
	m.handlePlaylistManagerKey(tea.KeyPressMsg{Text: "w"})
	m.handlePlaylistPickerKey(tea.KeyPressMsg{Text: "p"})
	m.handlePlaylistManagerKey(tea.KeyPressMsg{Text: "x"})
	got, err := p.Tracks("Mix")
	if err != nil || !slices.Equal(trackTitles(got), []string{"A", "B"}) {
		t.Fatalf("remaining tracks: %v, %v", got, err)
	}
}

// An undo of a removal puts the cursor back on the track that returns.
func TestManagerUndoReturnsToTheRemovedRow(t *testing.T) {
	m, _, _ := queueOpModel(t, false, "", 0)
	m.openPlaylistManager()
	m.plMgrEnterTrackList("Mix")
	for _, key := range []string{"down", "x", "u"} {
		msg, _ := keyPressFor(key)
		m.handleKey(msg)
		deliver(&m, m.reloadLocalTracks())
	}
	if got := trackTitles(m.plMgrSelectedTracks()); !slices.Equal(got, []string{"B"}) {
		t.Fatalf("the cursor is on %v, want B", got)
	}
}

// A reload of the open tracks screen can put a new row first. The cursor, the
// marks and the place from before a filter stay on their tracks.
func TestManagerReloadFollowsTheTracks(t *testing.T) {
	for _, tc := range []struct {
		list      string
		steps     string // keys, and play:X for a track X that starts
		cursor    string
		wantMarks string
	}{
		{history.PlaylistName, "down space play:N", "C", "B"},
		{history.PlaylistName, "down space play:D", "C", "B"},
		{history.PlaylistName, "down space play:C", "C", "B"},
		{history.PlaylistName, "space space play:B play:N", "C", "BA"},
		{history.PlaylistName, "/ b a n d enter down space play:N", "C", "B"},
		{history.PlaylistName, "down down / b a n d play:N esc", "C", ""},
		{favorites.PlaylistName, "down space f", "D", "B"},
		{favorites.PlaylistName, "space end f", "C", "A"},
	} {
		t.Run(tc.list+" "+tc.steps, func(t *testing.T) {
			m, _, _ := queueOpModel(t, false, "", 0)
			m.favStore, m.historyStore = favorites.New(), history.New()
			m.localProvider = local.New(m.favStore, m.historyStore)
			band := func(title string) playlist.Track {
				return playlist.Track{Path: "/music/" + title + ".mp3", Title: title, Artist: "Band"}
			}
			for i, title := range []string{"D", "C", "B", "A"} {
				if err := m.historyStore.Record(band(title), time.Unix(int64(1000+i), 0)); err != nil {
					t.Fatal(err)
				}
				if _, err := m.favStore.Toggle(band(title)); err != nil {
					t.Fatal(err)
				}
			}
			m.openPlaylistManager()
			m.plMgrEnterTrackList(tc.list)
			for _, step := range strings.Fields(tc.steps) {
				if title, ok := strings.CutPrefix(step, "play:"); ok {
					m.nowPlaying(band(title))
				} else {
					msg, _ := keyPressFor(step)
					m.handleKey(msg)
				}
				deliver(&m, m.reloadLocalTracks())
			}
			cursor, marks := "", ""
			for i, track := range m.plManager.tracks {
				if i == m.plMgrTrackRealIndex(m.plManager.cursor) {
					cursor = track.Title
				}
				if m.plManager.marked[i] {
					marks += track.Title
				}
			}
			if cursor != tc.cursor || marks != tc.wantMarks {
				t.Errorf("rows %v: cursor on %q with the marks %q, want %q and %q", trackTitles(m.plManager.tracks), cursor, marks, tc.cursor, tc.wantMarks)
			}
		})
	}
}

func TestSavedPlaylistChangesDetachPlayback(t *testing.T) {
	first := 0
	for _, tc := range []struct {
		op     string
		params ipc.Params
	}{
		{op: "manager"},
		{op: "playlist.remove", params: ipc.Params{Provider: "local", Playlist: "Mix", Index: &first}},
		{op: "playlist.delete", params: ipc.Params{Provider: "local", Playlist: "Mix"}},
		{op: "playlist.replace", params: ipc.Params{Provider: "local", Playlist: "Mix", Tracks: []ipc.Track{{Path: "/new.mp3"}}}},
	} {
		op := tc.op
		t.Run(op, func(t *testing.T) {
			m, p, _ := queueOpModel(t, false, "Mix", 1)
			if op == "manager" {
				m.openPlaylistManager()
				m.plMgrEnterTrackList("Mix")
				m.plMgrMoveTrack(1)
			} else {
				runIPC(t, &m, op, tc.params).mustOK(t)
			}
			if m.loadedPlaylist != "" {
				t.Fatalf("still linked to %q", m.loadedPlaylist)
			}
			before, _ := p.PlaylistDocument("Mix")
			if _, err := m.removeTrack(1, true); err != nil {
				t.Fatal(err)
			}
			after, _ := p.PlaylistDocument("Mix")
			if m.playlist.Len() != 2 || !slices.Equal(before, after) {
				t.Fatalf("queue edit changed file: %s", after)
			}
		})
	}
}

func TestIPCReplaceCopiesDirectoryTracks(t *testing.T) {
	m, lp, _ := queueOpModel(t, false, "", 0)
	dir := t.TempDir()
	path := filepath.Join(dir, "song.mp3")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := lp.CreateDirPlaylist("Source", []string{dir}); err != nil {
		t.Fatal(err)
	}
	source := ipcResult[ipc.Page[ipc.Track]](t, runIPC(t, &m, "provider.tracks", ipc.Params{Provider: "local", Playlist: "Source"}))
	if len(source.Items) != 1 || !source.Items[0].DirSourced {
		t.Fatalf("provider.tracks = %+v", source)
	}
	runIPC(t, &m, "playlist.replace", ipc.Params{Provider: "local", Playlist: "Mix", Tracks: source.Items}).mustOK(t)
	got, err := lp.Tracks("Mix")
	if err != nil || len(got) != 1 || got[0].Path != path || got[0].DirSourced {
		t.Fatalf("saved rows: %+v, %v", got, err)
	}
}

// remoteListProvider serves the same tracks for every playlist and album, as
// a Navidrome server does for one list.
type remoteListProvider struct {
	commandsTestProvider
	tracks []playlist.Track
}

func (p remoteListProvider) Tracks(string) ([]playlist.Track, error)      { return p.tracks, nil }
func (p remoteListProvider) AlbumTracks(string) ([]playlist.Track, error) { return p.tracks, nil }

// dirFiles returns the names of the files in dir.
func dirFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// trackPaths returns the paths of tracks in order.
func trackPaths(tracks []playlist.Track) []string {
	paths := make([]string, len(tracks))
	for i, track := range tracks {
		paths[i] = track.Path
	}
	return paths
}

// An IPC queue.load marks only a saved local playlist as the loaded list.
// shift+down then writes the new order to that playlist file only. Favorites
// stays the loaded list for the ♥ rule, but it is not a playlist file.
func TestIPCQueueLoadKeepsWriteBacksLocal(t *testing.T) {
	a := playlist.Track{Path: "/music/a.mp3", Title: "A"}
	b := playlist.Track{Path: "/music/b.mp3", Title: "B"}
	remote := []playlist.Track{{Path: "/navidrome/1.flac", Title: "One"}, {Path: "/navidrome/2.flac", Title: "Two"}}
	for _, tc := range []struct {
		name       string
		params     ipc.Params
		wantLoaded string
		wantMix    []string
	}{
		{name: "local playlist", params: ipc.Params{Provider: "local", Playlist: "Mix"}, wantLoaded: "Mix", wantMix: []string{b.Path, a.Path}},
		{name: "local favorites", params: ipc.Params{Provider: "local", Playlist: favorites.PlaylistName}, wantLoaded: favorites.PlaylistName, wantMix: []string{a.Path, b.Path}},
		{name: "local history", params: ipc.Params{Provider: "local", Playlist: history.PlaylistName}, wantMix: []string{a.Path, b.Path}},
		{name: "navidrome playlist", params: ipc.Params{Provider: "navidrome", Playlist: "42"}, wantMix: []string{a.Path, b.Path}},
		{name: "navidrome album", params: ipc.Params{Provider: "navidrome", Album: "7"}, wantMix: []string{a.Path, b.Path}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("CLIAMP_CONFIG_DIR", dir)
			favs, hist := favorites.New(), history.New()
			lp := local.New(favs, hist)
			if err := lp.SavePlaylist("Mix", []playlist.Track{a, b}); err != nil {
				t.Fatal(err)
			}
			for i, track := range []playlist.Track{b, a} {
				if err := hist.Record(track, time.Unix(int64(1000+i), 0)); err != nil {
					t.Fatal(err)
				}
				if _, err := favs.Toggle(track); err != nil {
					t.Fatal(err)
				}
			}
			navidrome := remoteListProvider{commandsTestProvider{name: "Navidrome"}, remote}
			m := Model{
				player:        &playbackFakeEngine{},
				playlist:      playlist.New(),
				vis:           ui.NewVisualizer(44100),
				provider:      lp,
				localProvider: lp,
				providers: []provider.Entry{
					{Key: "local", Name: "Local", Provider: lp},
					{Key: "navidrome", Name: "Navidrome", Provider: navidrome},
				},
			}

			if result := ipcResult[ipc.AddResult](t, runIPC(t, &m, "queue.load", tc.params)); result.Added != 2 {
				t.Fatalf("result = %+v, want 2 loaded tracks", result)
			}
			if m.loadedPlaylist != tc.wantLoaded {
				t.Fatalf("loadedPlaylist = %q, want %q", m.loadedPlaylist, tc.wantLoaded)
			}

			m.focus = focusPlaylist
			m.plCursor = 0
			m.handleKey(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift})
			if m.plCursor != 1 {
				t.Fatalf("plCursor = %d, want 1 after the move", m.plCursor)
			}
			if m.status.kind == feedbackError {
				t.Fatalf("unexpected error: %s", m.status.text)
			}
			if got := dirFiles(t, filepath.Join(dir, "playlists")); !reflect.DeepEqual(got, []string{"Mix.toml"}) {
				t.Fatalf("playlist files = %v, want only Mix.toml", got)
			}
			mix, err := lp.Tracks("Mix")
			if err != nil {
				t.Fatal(err)
			}
			if got := trackPaths(mix); !reflect.DeepEqual(got, tc.wantMix) {
				t.Fatalf("Mix order = %v, want %v", got, tc.wantMix)
			}
		})
	}
}

// x on a row of a loaded playlist removes the track from the playlist file
// in one locked update. A track that another writer added after the load
// survives the removal, and Ctrl+Z puts the removed track back.
func TestQueueRemoveUpdatesTheLoadedPlaylistFile(t *testing.T) {
	a := playlist.Track{Path: "/music/a.mp3", Title: "A"}
	b := playlist.Track{Path: "/music/b.mp3", Title: "B"}
	added := playlist.Track{Path: "/music/added.mp3", Title: "Added"}
	for _, tc := range []struct {
		name      string
		otherAdds bool // another writer adds a track after the load
		wantMix   []string
		wantUndo  []string
	}{
		{name: "only this writer", wantMix: []string{a.Path}, wantUndo: []string{a.Path, b.Path}},
		// The undo puts the removed track back at its place in the file.
		{name: "another writer added a track", otherAdds: true, wantMix: []string{a.Path, added.Path}, wantUndo: []string{a.Path, b.Path, added.Path}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
			lp := local.New(nil, nil)
			if err := lp.SavePlaylist("Mix", []playlist.Track{a, b}); err != nil {
				t.Fatal(err)
			}
			m := Model{
				player:        &playbackFakeEngine{},
				playlist:      playlist.New(),
				vis:           ui.NewVisualizer(44100),
				provider:      lp,
				localProvider: lp,
				providers:     []provider.Entry{{Key: "local", Name: "Local", Provider: lp}},
			}
			runIPC(t, &m, "queue.load", ipc.Params{Provider: "local", Playlist: "Mix"}).mustOK(t)
			if tc.otherAdds {
				if _, _, err := local.New(nil, nil).AddTracks("Mix", []playlist.Track{added}); err != nil {
					t.Fatal(err)
				}
			}

			m.focus = focusPlaylist
			m.plCursor = 1
			m.handleKey(tea.KeyPressMsg{Text: "x"})
			if m.status.kind == feedbackError {
				t.Fatalf("unexpected error: %s", m.status.text)
			}
			mix, err := lp.Tracks("Mix")
			if err != nil {
				t.Fatal(err)
			}
			if got := trackPaths(mix); !reflect.DeepEqual(got, tc.wantMix) {
				t.Fatalf("Mix after x = %v, want %v", got, tc.wantMix)
			}

			m.handleKey(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
			if mix, err = lp.Tracks("Mix"); err != nil {
				t.Fatal(err)
			}
			if got := trackPaths(mix); !reflect.DeepEqual(got, tc.wantUndo) {
				t.Fatalf("Mix after undo = %v, want %v", got, tc.wantUndo)
			}
		})
	}
}

// shift+down on a row of a loaded playlist writes the new order in one locked
// update. A track or a tag that another writer added after the load
// survives the move, and a duration that only the queue knows fills the file.
func TestQueueMoveKeepsOtherWriters(t *testing.T) {
	a := playlist.Track{Path: "/music/a.mp3", Title: "A"}
	b := playlist.Track{Path: "/music/b.mp3", Title: "B"}
	added := playlist.Track{Path: "/music/added.mp3", Title: "Added"}
	for _, tc := range []struct {
		name string
		// other runs after the load as a second writer of the file.
		other     func(t *testing.T, other *local.Provider)
		queue     func(m *Model) // edits the queue after the load
		wantMix   []string
		wantAlbum string // the album of a in the file after the move
		wantSecs  int    // the duration of a in the file after the move
	}{
		{name: "only this writer", wantMix: []string{b.Path, a.Path}},
		{
			name: "another writer added a track",
			other: func(t *testing.T, other *local.Provider) {
				if _, _, err := other.AddTracks("Mix", []playlist.Track{added}); err != nil {
					t.Fatal(err)
				}
			},
			wantMix: []string{b.Path, a.Path, added.Path},
		},
		{
			name: "another writer set an album",
			other: func(t *testing.T, other *local.Provider) {
				err := other.UpdatePlaylist("Mix", func(tracks []playlist.Track) ([]playlist.Track, error) {
					tracks[0].Album = "Enriched"
					return tracks, nil
				})
				if err != nil {
					t.Fatal(err)
				}
			},
			wantMix:   []string{b.Path, a.Path},
			wantAlbum: "Enriched",
		},
		{
			name: "the queue knows a duration",
			queue: func(m *Model) {
				track, _ := m.playlist.Track(0)
				track.DurationSecs = 200
				m.playlist.SetTrack(0, track)
			},
			wantMix:  []string{b.Path, a.Path},
			wantSecs: 200,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
			lp := local.New(nil, nil)
			if err := lp.SavePlaylist("Mix", []playlist.Track{a, b}); err != nil {
				t.Fatal(err)
			}
			m := Model{
				player:        &playbackFakeEngine{},
				playlist:      playlist.New(),
				vis:           ui.NewVisualizer(44100),
				provider:      lp,
				localProvider: lp,
				providers:     []provider.Entry{{Key: "local", Name: "Local", Provider: lp}},
			}
			runIPC(t, &m, "queue.load", ipc.Params{Provider: "local", Playlist: "Mix"}).mustOK(t)
			if tc.other != nil {
				tc.other(t, local.New(nil, nil))
			}
			if tc.queue != nil {
				tc.queue(&m)
			}

			m.focus = focusPlaylist
			m.plCursor = 0
			m.handleKey(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift})
			if m.status.kind == feedbackError {
				t.Fatalf("unexpected error: %s", m.status.text)
			}
			mix, err := lp.Tracks("Mix")
			if err != nil {
				t.Fatal(err)
			}
			if got := trackPaths(mix); !reflect.DeepEqual(got, tc.wantMix) {
				t.Fatalf("Mix after the move = %v, want %v", got, tc.wantMix)
			}
			if got := mix[1]; got.Album != tc.wantAlbum || got.DurationSecs != tc.wantSecs {
				t.Fatalf("a in the file = album %q, duration %d; want %q, %d", got.Album, got.DurationSecs, tc.wantAlbum, tc.wantSecs)
			}
		})
	}
}

// Ctrl+O writes the reversed order to the loaded playlist file. Two rows of
// one path keep the saved rows they were loaded from, so the file and the
// queue agree. A track that another writer added stays last in the file.
func TestQueueReverseSavesTheLoadedPlaylist(t *testing.T) {
	a1 := playlist.Track{Path: "/music/a.mp3", Title: "A1"}
	b := playlist.Track{Path: "/music/b.mp3", Title: "B"}
	a2 := playlist.Track{Path: "/music/a.mp3", Title: "A2"}
	added := playlist.Track{Path: "/music/added.mp3", Title: "Added"}
	for _, tc := range []struct {
		name string
		// other runs after the load as a second writer of the file.
		other     func(t *testing.T, other *local.Provider)
		wantFile  []string
		wantQueue []string
	}{
		{
			name:      "only this writer",
			wantFile:  []string{"A2", "B", "A1"},
			wantQueue: []string{"A2", "B", "A1"},
		},
		{
			name: "another writer added a track",
			other: func(t *testing.T, other *local.Provider) {
				if _, _, err := other.AddTracks("Mix", []playlist.Track{added}); err != nil {
					t.Fatal(err)
				}
			},
			wantFile:  []string{"A2", "B", "A1", "Added"},
			wantQueue: []string{"A2", "B", "A1"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
			lp := local.New(nil, nil)
			if err := lp.SavePlaylist("Mix", []playlist.Track{a1, b, a2}); err != nil {
				t.Fatal(err)
			}
			m := Model{
				player:        &playbackFakeEngine{},
				playlist:      playlist.New(),
				vis:           ui.NewVisualizer(44100),
				provider:      lp,
				localProvider: lp,
				providers:     []provider.Entry{{Key: "local", Name: "Local", Provider: lp}},
			}
			runIPC(t, &m, "queue.load", ipc.Params{Provider: "local", Playlist: "Mix"}).mustOK(t)
			if tc.other != nil {
				tc.other(t, local.New(nil, nil))
			}

			m.focus = focusPlaylist
			m.plCursor = 0
			m.handleKey(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
			if m.status.kind == feedbackError {
				t.Fatalf("unexpected error: %s", m.status.text)
			}
			mix, err := lp.Tracks("Mix")
			if err != nil {
				t.Fatal(err)
			}
			if got := trackTitles(mix); !reflect.DeepEqual(got, tc.wantFile) {
				t.Fatalf("Mix after the reverse = %v, want %v", got, tc.wantFile)
			}
			if got := trackTitles(m.playlist.Tracks()); !reflect.DeepEqual(got, tc.wantQueue) {
				t.Fatalf("queue after the reverse = %v, want %v", got, tc.wantQueue)
			}
			if m.plCursor != 2 {
				t.Fatalf("plCursor = %d, want 2", m.plCursor)
			}
		})
	}
}

// Ctrl+O is refused with a warning while shuffle is on or while tracks are
// still loading. The queue and the loaded playlist file keep their order.
func TestQueueReverseRefusedWhileLoading(t *testing.T) {
	a := playlist.Track{Path: "/music/a.mp3", Title: "A"}
	b := playlist.Track{Path: "/music/b.mp3", Title: "B"}
	for _, tc := range []struct {
		name  string
		setup func(m *Model)
		want  string
	}{
		{name: "shuffle", setup: func(m *Model) { m.playlist.ToggleShuffle() }, want: shuffleReverseWarning},
		{name: "provider pages", setup: func(m *Model) { m.tracksPaging = true }, want: pagingReverseWarning},
		{name: "yt-dlp batch", setup: func(m *Model) { m.ytdlBatch.loading = true }, want: pagingReverseWarning},
		{name: "provider playlist", setup: func(m *Model) { m.provPane.loading = true; m.fetchProviderTracks("Mix") }, want: pagingReverseWarning},
		{name: "feed", setup: func(m *Model) { m.feedLoading = true }, want: pagingReverseWarning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
			lp := local.New(nil, nil)
			if err := lp.SavePlaylist("Mix", []playlist.Track{a, b}); err != nil {
				t.Fatal(err)
			}
			m := Model{
				player:        &playbackFakeEngine{},
				playlist:      playlist.New(),
				vis:           ui.NewVisualizer(44100),
				provider:      lp,
				localProvider: lp,
				providers:     []provider.Entry{{Key: "local", Name: "Local", Provider: lp}},
			}
			runIPC(t, &m, "queue.load", ipc.Params{Provider: "local", Playlist: "Mix"}).mustOK(t)
			order := trackTitles(m.playlist.Tracks())
			tc.setup(&m)

			m.focus = focusPlaylist
			m.handleKey(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
			if m.status.kind != feedbackWarning || m.status.text != tc.want {
				t.Fatalf("status = %v %q, want warning %q", m.status.kind, m.status.text, tc.want)
			}
			if got := trackTitles(m.playlist.Tracks()); !reflect.DeepEqual(got, order) {
				t.Fatalf("queue = %v, want %v", got, order)
			}
			mix, err := lp.Tracks("Mix")
			if err != nil {
				t.Fatal(err)
			}
			if got := trackTitles(mix); !reflect.DeepEqual(got, []string{"A", "B"}) {
				t.Fatalf("Mix = %v, want [A B]", got)
			}
		})
	}
}

// A source that loads its lists does not change the queue, so a reverse works.
func TestQueueReverseWhileTheSourceLoads(t *testing.T) {
	for name, reverse := range map[string]func(t *testing.T, m *Model){
		"key": func(_ *testing.T, m *Model) { m.handleKey(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl}) },
		"IPC": func(t *testing.T, m *Model) { runIPC(t, m, "queue.reverse", ipc.Params{}).mustOK(t) },
	} {
		t.Run(name, func(t *testing.T) {
			m, lp, _ := queueOpModel(t, false, "Mix", 0)
			if m.refreshActiveProvider(false) == nil || !m.provPane.loading {
				t.Fatal("the source does not load")
			}
			reverse(t, &m)
			want := []string{"C", "B", "A"}
			saved, err := lp.Tracks("Mix")
			if err != nil || !slices.Equal(trackTitles(saved), want) || !slices.Equal(trackTitles(m.playlist.Tracks()), want) {
				t.Errorf("queue %v, file %v, error %v, status %q, want %v", trackTitles(m.playlist.Tracks()), trackTitles(saved), err, m.status.text, want)
			}
		})
	}
}

// trackTitles returns the titles of tracks in order.
func trackTitles(tracks []playlist.Track) []string {
	titles := make([]string, len(tracks))
	for i, track := range tracks {
		titles[i] = track.Title
	}
	return titles
}

func TestOrderByRows(t *testing.T) {
	track := func(path, title string, secs int) playlist.Track {
		return playlist.Track{Path: path, Title: title, DurationSecs: secs}
	}
	for _, tc := range []struct {
		name  string
		saved []playlist.Track
		order []playlist.Track
		want  []playlist.Track
	}{
		{
			name:  "order wins",
			saved: []playlist.Track{track("/a", "A", 0), track("/b", "B", 0)},
			order: []playlist.Track{track("/b", "B", 0), track("/a", "A", 0)},
			want:  []playlist.Track{track("/b", "B", 0), track("/a", "A", 0)},
		},
		{
			name:  "saved tracks without a row go last",
			saved: []playlist.Track{track("/a", "A", 0), track("/new", "New", 0), track("/b", "B", 0)},
			order: []playlist.Track{track("/b", "B", 0), track("/a", "A", 0)},
			want:  []playlist.Track{track("/b", "B", 0), track("/a", "A", 0), track("/new", "New", 0)},
		},
		{
			name:  "rows the file lacks are left out",
			saved: []playlist.Track{track("/a", "A", 0)},
			order: []playlist.Track{track("/gone", "Gone", 0), track("/a", "A", 0)},
			want:  []playlist.Track{track("/a", "A", 0)},
		},
		{
			name:  "saved fields win",
			saved: []playlist.Track{track("/a", "Saved", 0), track("/b", "B", 90)},
			order: []playlist.Track{track("/b", "Queue", 200), track("/a", "Queue", 200)},
			want:  []playlist.Track{track("/b", "B", 90), track("/a", "Saved", 200)},
		},
		{
			name:  "one path twice keeps its rows apart",
			saved: []playlist.Track{track("/a", "A1", 0), track("/b", "B", 0), track("/a", "A2", 0)},
			order: []playlist.Track{track("/b", "B", 0), track("/a", "A1", 0), track("/a", "A2", 0)},
			want:  []playlist.Track{track("/b", "B", 0), track("/a", "A1", 0), track("/a", "A2", 0)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := orderByRowKeys(tc.saved, tc.order, pathRowsOf(tc.order)); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("orderByRows = %+v, want %+v", got, tc.want)
			}
		})
	}

	// A reverse names the rows before it flips the queue, so each row keeps
	// the saved row it came from even when a path repeats.
	saved := []playlist.Track{track("/a", "A1", 0), track("/b", "B", 0), track("/a", "A2", 0)}
	order := []playlist.Track{track("/a", "A2", 0), track("/b", "B", 0), track("/a", "A1", 0)}
	rows := pathRowsOf(saved)
	slices.Reverse(rows)
	want := []playlist.Track{track("/a", "A2", 0), track("/b", "B", 0), track("/a", "A1", 0)}
	if got := orderByRowKeys(saved, order, rows); !reflect.DeepEqual(got, want) {
		t.Fatalf("orderByRowKeys with reversed rows = %+v, want %+v", got, want)
	}
}

// d, ] and s in the playlist manager write the playlist in one locked update.
// A track or a tag that another writer added after the manager opened the
// playlist survives the edit. d matches a row by its path and by the count
// of earlier rows with that path.
func TestPlaylistManagerEditsKeepOtherWriters(t *testing.T) {
	a := playlist.Track{Path: "/music/a.mp3", Title: "A"}
	b := playlist.Track{Path: "/music/b.mp3", Title: "B"}
	added := playlist.Track{Path: "/music/added.mp3", Title: "Added"}
	addTrack := func(t *testing.T, other *local.Provider) {
		if _, _, err := other.AddTracks("Mix", []playlist.Track{added}); err != nil {
			t.Fatal(err)
		}
	}
	setAlbum := func(t *testing.T, other *local.Provider) {
		err := other.UpdatePlaylist("Mix", func(tracks []playlist.Track) ([]playlist.Track, error) {
			for i := range tracks {
				if tracks[i].Path == a.Path {
					tracks[i].Album = "Enriched"
				}
			}
			return tracks, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	remove := func(m *Model) { m.plManager.cursor = 0; m.handlePlaylistManagerKey(tea.KeyPressMsg{Text: "x"}) }
	move := func(m *Model) { m.plManager.cursor = 0; m.handlePlaylistManagerKey(tea.KeyPressMsg{Text: "]"}) }
	sortTitle := func(m *Model) { m.handlePlaylistManagerKey(tea.KeyPressMsg{Text: "s"}) }
	for _, tc := range []struct {
		name      string
		file      []playlist.Track
		other     func(t *testing.T, other *local.Provider)
		edit      func(m *Model)
		wantMix   []string
		wantTitle []string
		wantAlbum string // the album of a in the file after the edit
	}{
		{name: "remove", file: []playlist.Track{b, a}, edit: remove, wantMix: []string{a.Path}},
		{name: "remove after an add", file: []playlist.Track{b, a}, other: addTrack, edit: remove, wantMix: []string{a.Path, added.Path}},
		{name: "remove after an album", file: []playlist.Track{b, a}, other: setAlbum, edit: remove, wantMix: []string{a.Path}, wantAlbum: "Enriched"},
		{
			name:      "remove the second row of one path",
			file:      []playlist.Track{{Path: a.Path, Title: "A1"}, b, {Path: a.Path, Title: "A2"}},
			edit:      func(m *Model) { m.plManager.cursor = 2; m.handlePlaylistManagerKey(tea.KeyPressMsg{Text: "x"}) },
			wantMix:   []string{a.Path, b.Path},
			wantTitle: []string{"A1", "B"},
		},
		{name: "move", file: []playlist.Track{b, a}, edit: move, wantMix: []string{a.Path, b.Path}},
		{name: "move after an add", file: []playlist.Track{b, a}, other: addTrack, edit: move, wantMix: []string{a.Path, b.Path, added.Path}},
		{name: "move after an album", file: []playlist.Track{b, a}, other: setAlbum, edit: move, wantMix: []string{a.Path, b.Path}, wantAlbum: "Enriched"},
		{name: "sort", file: []playlist.Track{b, a}, edit: sortTitle, wantMix: []string{a.Path, b.Path}},
		{name: "sort after an add", file: []playlist.Track{b, a}, other: addTrack, edit: sortTitle, wantMix: []string{a.Path, b.Path, added.Path}},
		{name: "sort after an album", file: []playlist.Track{b, a}, other: setAlbum, edit: sortTitle, wantMix: []string{a.Path, b.Path}, wantAlbum: "Enriched"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
			lp := local.New(nil, nil)
			if err := lp.SavePlaylist("Mix", tc.file); err != nil {
				t.Fatal(err)
			}
			tracks, err := lp.Tracks("Mix")
			if err != nil {
				t.Fatal(err)
			}
			m := Model{
				player:        &playbackFakeEngine{},
				playlist:      playlist.New(),
				vis:           ui.NewVisualizer(44100),
				provider:      lp,
				localProvider: lp,
				plManager: plManagerState{
					visible:     true,
					screen:      plMgrScreenTracks,
					selPlaylist: "Mix",
				},
			}
			m.plMgrLoadTracks(tracks)
			if tc.other != nil {
				tc.other(t, local.New(nil, nil))
			}

			tc.edit(&m)
			if m.status.kind == feedbackError || m.status.kind == feedbackWarning {
				t.Fatalf("unexpected status: %s", m.status.text)
			}
			mix, err := lp.Tracks("Mix")
			if err != nil {
				t.Fatal(err)
			}
			if got := trackPaths(mix); !reflect.DeepEqual(got, tc.wantMix) {
				t.Fatalf("Mix after the edit = %v, want %v", got, tc.wantMix)
			}
			if tc.wantTitle != nil {
				var titles []string
				for _, track := range mix {
					titles = append(titles, track.Title)
				}
				if !reflect.DeepEqual(titles, tc.wantTitle) {
					t.Fatalf("Mix titles = %v, want %v", titles, tc.wantTitle)
				}
			}
			for _, track := range mix {
				if track.Path == a.Path && track.Album != tc.wantAlbum {
					t.Fatalf("album of a = %q, want %q", track.Album, tc.wantAlbum)
				}
			}
		})
	}
}

// Favorites can hold a radio station, because f on a station row in a saved
// playlist adds it there. A key load of Favorites keeps the list as the saved
// list of the ♥ rule, so f on that row removes it from Favorites and does not
// toggle the station favorite. Favorites is still no playlist file.
func TestStationRowInFavoritesTogglesTrackFavorite(t *testing.T) {
	m, _, tracks := radioFavoriteTestModel(t)
	station := tracks[0]
	favs := favorites.New()
	lp := local.New(favs, nil)
	if _, err := favs.Toggle(station); err != nil {
		t.Fatal(err)
	}
	m.provider, m.localProvider, m.favStore = lp, lp, favs
	m.refreshFavSet()

	m.requests.tracks = 1
	updated, _ := m.Update(fetchTracksCmd(t.Context(), lp, favorites.PlaylistName, 1)())
	m = updated.(Model)
	row, ok := m.playlist.Track(0)
	if !ok || row.Path != station.Path || !row.Realtime || row.Meta("radio.name") == "" {
		t.Fatalf("Favorites row = %+v, want the station with its radio metadata", row)
	}
	if m.loadedPlaylist != favorites.PlaylistName || m.writableLoadedPlaylist() != "" {
		t.Fatalf("loaded %q, writable %q; want Favorites as the saved list and no writable name", m.loadedPlaylist, m.writableLoadedPlaylist())
	}
	if !m.playlistTrackFavorited(row) {
		t.Fatal("the station row in Favorites shows no ♥")
	}

	m.focus = focusPlaylist
	m.plCursor = 0
	m.handleKey(tea.KeyPressMsg{Text: "f"})
	if favs.IsFavorited(station.Path) {
		t.Fatal("f did not remove the station from Favorites")
	}
	if testRadioFavs(m).Count() != 0 {
		t.Fatal("f toggled the station favorite for a row in Favorites")
	}
	if m.playlistTrackFavorited(row) {
		t.Fatal("the row still shows a ♥ after f")
	}
}

// The queue source in the state names the loaded local list, or else the
// provider list of the last IPC load as key:id. cliamp status shows it. A
// queue change that drops the loaded list drops the name too.
func TestIPCStateNamesTheQueueSource(t *testing.T) {
	type step struct {
		op     string
		params ipc.Params
	}
	loadRemote := step{"queue.load", ipc.Params{Provider: "navidrome", Playlist: "42"}}
	loadMix := step{"queue.load", ipc.Params{Playlist: "Mix"}}
	for _, tc := range []struct {
		name  string
		steps []step
		want  string
	}{
		{name: "default provider", steps: []step{loadMix}, want: "Mix"},
		{name: "local playlist", steps: []step{{"queue.load", ipc.Params{Provider: "local", Playlist: "Mix"}}}, want: "Mix"},
		{name: "local history", steps: []step{{"queue.load", ipc.Params{Provider: "local", Playlist: history.PlaylistName}}}, want: "local:" + history.PlaylistName},
		{name: "remote playlist", steps: []step{loadRemote}, want: "navidrome:42"},
		{name: "remote album", steps: []step{{"queue.load", ipc.Params{Provider: "navidrome", Album: "7"}}}, want: "navidrome:album:7"},
		{name: "remote then local", steps: []step{loadRemote, loadMix}, want: "Mix"},
		{name: "local then remote", steps: []step{loadMix, loadRemote}, want: "navidrome:42"},
		{name: "remote then add", steps: []step{loadRemote, {"queue.add", ipc.Params{Tracks: []ipc.Track{{Path: "/music/c.mp3"}}}}}},
		{name: "remote then clear", steps: []step{loadRemote, {"queue.clear", ipc.Params{}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracks := []playlist.Track{{Path: "/music/a.mp3", Title: "A"}, {Path: "/music/b.mp3", Title: "B"}}
			local := fixedTracksProvider{commandsTestProvider{name: "Local"}, tracks}
			navidrome := remoteListProvider{commandsTestProvider{name: "Navidrome"}, tracks}
			m := Model{
				player:        &playbackFakeEngine{},
				playlist:      playlist.New(),
				vis:           ui.NewVisualizer(44100),
				localProvider: local,
				providers: []provider.Entry{
					{Key: "local", Name: "Local", Provider: local},
					{Key: "navidrome", Name: "Navidrome", Provider: navidrome},
				},
			}

			for _, s := range tc.steps {
				runIPC(t, &m, s.op, s.params).mustOK(t)
			}
			if got := m.ipcState().Queue.Source; got != tc.want {
				t.Fatalf("queue source = %q, want %q", got, tc.want)
			}
			if got := m.runtimeFingerprint().playlist; got != tc.want {
				t.Fatalf("fingerprint playlist = %q, want %q", got, tc.want)
			}
		})
	}
}

// A rename of the loaded playlist, by the manager key or by IPC, moves the
// loaded list to the new name. Ctrl+Z and later queue edits then write to
// the renamed file and create no file under the old name. An IPC client
// that leaves after the file moved does not stop the loaded list from
// following the file.
func TestRenameMovesTheLoadedPlaylist(t *testing.T) {
	for _, tc := range []struct {
		name   string
		rename func(t *testing.T, m *Model)
	}{
		{name: "manager key", rename: func(t *testing.T, m *Model) {
			m.plManager.renameOldName, m.plManager.renameName = "Mix", "New"
			if !m.plMgrCommitRename() {
				t.Fatalf("rename failed: %s", m.plManager.inputErr)
			}
		}},
		{name: "IPC", rename: func(t *testing.T, m *Model) {
			runIPC(t, m, "playlist.rename", ipc.Params{Provider: "local", Playlist: "Mix", Name: "New"}).mustOK(t)
		}},
		{name: "IPC canceled after the rename", rename: func(t *testing.T, m *Model) {
			msg := ipcCall(t, "playlist.rename", ipc.Params{Provider: "local", Playlist: "Mix", Name: "New"})
			for _, result := range runCmd(m.handleIPCCall(msg)) {
				_ = msg.Call.Jobs.Cancel(msg.Call.JobID)
				next, _ := m.Update(result)
				*m = next.(Model)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, lp, _ := queueOpModel(t, false, "Mix", 1)
			next, _ := m.Update(tea.KeyPressMsg{Text: "x"})
			m = next.(Model)
			tc.rename(t, &m)
			if m.loadedPlaylist != "New" {
				t.Fatalf("loadedPlaylist = %q, want New", m.loadedPlaylist)
			}
			next, _ = m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
			m = next.(Model)
			next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift})
			m = next.(Model)
			if m.status.kind == feedbackError {
				t.Fatalf("unexpected error: %s", m.status.text)
			}
			if got := queueOpPaths(m.playlist.Tracks()); got != "a c b" {
				t.Fatalf("queue = %q, want a c b", got)
			}
			saved, err := lp.Tracks("New")
			if err != nil {
				t.Fatal(err)
			}
			if got := queueOpPaths(saved); got != "a c b" {
				t.Fatalf("New = %q, want a c b", got)
			}
			if got := dirFiles(t, filepath.Join(os.Getenv("CLIAMP_CONFIG_DIR"), "playlists")); !reflect.DeepEqual(got, []string{"New.toml"}) {
				t.Fatalf("playlist files = %v, want only New.toml", got)
			}
		})
	}
}

// A load from the playlist manager marks the loaded list as the provider
// pane and IPC queue.load do. Recently Played is no saved list, so the ♥
// rule and the IPC state do not read it as one.
func TestPlaylistManagerLoadMarksTheLoadedList(t *testing.T) {
	for _, tc := range []struct {
		list, want string
	}{
		{list: "Mix", want: "Mix"},
		{list: favorites.PlaylistName, want: favorites.PlaylistName},
		{list: history.PlaylistName},
	} {
		t.Run(tc.list, func(t *testing.T) {
			m, _, _ := queueOpModel(t, false, "Other", 0)
			m.plManager = plManagerState{visible: true, selPlaylist: tc.list, tracks: []playlist.Track{{Path: "/music/b.mp3"}}}
			m.plMgrLoadAndPlay(0)
			if m.loadedPlaylist != tc.want {
				t.Fatalf("loadedPlaylist = %q, want %q", m.loadedPlaylist, tc.want)
			}
			if got := m.ipcState().Queue.Source; got != tc.want {
				t.Fatalf("queue source = %q, want %q", got, tc.want)
			}
		})
	}
}
