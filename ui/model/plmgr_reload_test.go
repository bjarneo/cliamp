package model

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/external/local"
	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// readCountingLocal is the local provider with a count of its track reads. A
// read walks the folders of a playlist, so it can be slow.
type readCountingLocal struct {
	*local.Provider
	reads int
}

func (p *readCountingLocal) Tracks(name string) ([]playlist.Track, error) {
	p.reads++
	return p.Provider.Tracks(name)
}

// managerTracksModel opens the saved playlist name in the playlist manager.
// Mix holds the tracks A, B and C, and the favorites and the history hold them
// too.
func managerTracksModel(t *testing.T, name string) (*Model, *readCountingLocal) {
	t.Helper()
	m, _, _ := queueOpModel(t, false, "", 0)
	dir := t.TempDir()
	favs := favorites.NewAt(filepath.Join(dir, "favorites.toml"))
	hist := history.NewAt(filepath.Join(dir, "history.toml"))
	for i, track := range m.playlist.Tracks() {
		if _, err := favs.Toggle(track); err != nil {
			t.Fatal(err)
		}
		if err := hist.Record(track, time.Unix(int64(100+i), 0)); err != nil {
			t.Fatal(err)
		}
	}
	prov := &readCountingLocal{Provider: local.New(favs, hist)}
	m.provider, m.localProvider, m.favStore, m.historyStore = prov, prov, favs, hist
	m.providers = []provider.Entry{{Key: "local", Name: "Local", Provider: prov}}
	m.width, m.height = 80, 24
	m.recomputeLayout()
	m.openPlaylistManager()
	m.plMgrEnterTrackList(name)
	return &m, prov
}

// press sends keys to the model as the program does, and returns the command
// of the last key.
func press(t *testing.T, m *Model, keys ...string) tea.Cmd {
	t.Helper()
	var cmd tea.Cmd
	for _, key := range keys {
		msg, ok := keyPressFor(key)
		if !ok {
			t.Fatalf("unknown key %q", key)
		}
		cmd = sendMsg(m, msg)
	}
	return cmd
}

// run gives the messages of cmd to the model, and returns the commands that
// follow from them.
func run(m *Model, cmd tea.Cmd) tea.Cmd {
	var next []tea.Cmd
	for _, msg := range runCmd(cmd) {
		next = append(next, sendMsg(m, msg))
	}
	return tea.Batch(next...)
}

func plMgrTitles(m *Model) string {
	titles := make([]string, len(m.plManager.tracks))
	for i, track := range m.plManager.tracks {
		titles[i] = track.Title
	}
	return strings.Join(titles, " ")
}

func plMgrMarkedTitles(m *Model) string {
	var titles []string
	for i, track := range m.plManager.tracks {
		if m.plManager.marked[i] {
			titles = append(titles, track.Title)
		}
	}
	return strings.Join(titles, " ")
}

// browseAlbum opens the file browser of the open playlist on a folder with the
// album folder, and puts the cursor on that folder.
func browseAlbum(t *testing.T, m *Model) {
	t.Helper()
	root := t.TempDir()
	writeFiles(t, filepath.Join(root, "album", "new.mp3"))
	m.initialDir = root
	run(m, press(t, m, "o"))
	press(t, m, "down")
}

// The tracks of a saved playlist can come from a slow disk. A write to the open
// playlist keeps its old rows and lets a command read the new ones.
func TestManagerReloadsTracksInACommand(t *testing.T) {
	for _, tt := range []struct {
		name, playlist string
		act            func(*testing.T, *Model) tea.Cmd
		old, want      string
	}{
		{"folder source", "Mix", func(t *testing.T, m *Model) tea.Cmd {
			browseAlbum(t, m)
			return press(t, m, "D")
		}, "A B C", "A B C new"},
		{"marked folder", "Mix", func(t *testing.T, m *Model) tea.Cmd {
			browseAlbum(t, m)
			return press(t, m, "space", "enter")
		}, "A B C", "A B C new"},
		{"undo", "Mix", func(t *testing.T, m *Model) tea.Cmd { return press(t, m, "x", "u") }, "B C", "A B C"},
		{"save from the picker", "Mix", func(t *testing.T, m *Model) tea.Cmd {
			press(t, m, "end", "space", "w")
			m.plPicker.cursor = slices.IndexFunc(m.plPicker.playlists, func(p playlist.PlaylistInfo) bool { return p.Name == "Mix" })
			return press(t, m, "p")
		}, "A B C", "C A B"},
		{"new history entry", history.PlaylistName, func(t *testing.T, m *Model) tea.Cmd {
			cmd := m.nowPlaying(playlist.Track{Path: "/music/d.mp3", Title: "D"})
			return m.postUpdateUI(nil, m.captureUISnapshot(), cmd)
		}, "C B A", "D C B A"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, prov := managerTracksModel(t, tt.playlist)
			reads := prov.reads
			cmd := tt.act(t, m)
			if prov.reads != reads {
				t.Fatal("the update loop read the tracks")
			}
			if got := plMgrTitles(m); got != tt.old {
				t.Fatalf("rows = %q before the read ends, want the old rows %q", got, tt.old)
			}
			run(m, cmd)
			if got := plMgrTitles(m); got != tt.want {
				t.Fatalf("rows = %q, want %q", got, tt.want)
			}
			if len(m.plManager.missingLocal) != len(m.plManager.tracks) {
				t.Fatalf("%d missing file states for %d tracks", len(m.plManager.missingLocal), len(m.plManager.tracks))
			}
		})
	}
}

// The rows move when tracks go to the start of the open playlist. The marks
// follow their tracks, also a mark that the user sets while the read runs.
func TestManagerReloadKeepsTheMarks(t *testing.T) {
	m, _ := managerTracksModel(t, "Mix")
	press(t, m, "end", "space", "w")
	m.plPicker.cursor = 0
	reload := press(t, m, "p")
	press(t, m, "home", "space")
	run(m, reload)
	if rows, marks := plMgrTitles(m), plMgrMarkedTitles(m); rows != "C A B" || marks != "C A" {
		t.Fatalf("rows %q with the marks %q, want C A B with C A", rows, marks)
	}
}

// A read that started before an edit holds the tracks from before the edit.
func TestManagerReloadIgnoresTheTracksFromBeforeAnEdit(t *testing.T) {
	m, _ := managerTracksModel(t, "Mix")
	browseAlbum(t, m)
	old := runCmd(press(t, m, "D"))
	press(t, m, "esc", "home", "x")
	if got := plMgrTitles(m); got != "B C" {
		t.Fatalf("rows = %q after the removal, want B C", got)
	}
	var next []tea.Cmd
	for _, msg := range old {
		next = append(next, sendMsg(m, msg))
	}
	if got := plMgrTitles(m); got != "B C" {
		t.Fatalf("rows = %q, want the late read ignored", got)
	}
	run(m, tea.Batch(next...))
	if got := plMgrTitles(m); got != "B C new" {
		t.Fatalf("rows = %q, want the folder and the removal", got)
	}
}

func TestManagerReloadIgnoresAnotherPlaylist(t *testing.T) {
	m, prov := managerTracksModel(t, "Mix")
	if err := prov.SavePlaylist("Other", []playlist.Track{{Path: "/music/z.mp3", Title: "Z"}}); err != nil {
		t.Fatal(err)
	}
	browseAlbum(t, m)
	old := press(t, m, "D")
	press(t, m, "esc", "esc")
	m.plMgrEnterTrackList("Other")
	run(m, old)
	if got := plMgrTitles(m); got != "Z" {
		t.Fatalf("rows = %q, want the tracks of Other", got)
	}
	press(t, m, "esc")
	run(m, old)
	if m.plManager.screen != plMgrScreenList {
		t.Fatal("a late read left the playlist list")
	}
}

// Two fast presses of f remove two favorites. The second one must not bring
// the first track back.
func TestManagerRemovesFavoriteRowsAtOnce(t *testing.T) {
	m, prov := managerTracksModel(t, favorites.PlaylistName)
	want := strings.Fields(plMgrTitles(m))[2]
	reads := prov.reads
	first := press(t, m, "f")
	second := press(t, m, "f")
	if prov.reads != reads {
		t.Fatal("the update loop read the tracks")
	}
	if got := plMgrTitles(m); got != want {
		t.Fatalf("rows = %q, want %q", got, want)
	}
	run(m, second)
	run(m, first)
	if got := plMgrTitles(m); got != want || m.favStore.Count() != 1 {
		t.Fatalf("rows = %q with %d favorites after the reads, want only %q", got, m.favStore.Count(), want)
	}
}

// Another cliamp process can remove a favorite that the Favorites screen still
// lists. f then drops the row and does not make the track a favorite again.
func TestManagerDropsRowOfRemovedFavorite(t *testing.T) {
	m, _ := managerTracksModel(t, favorites.PlaylistName)
	m.refreshFavSet()
	removed := m.plManager.tracks[0]
	want := strings.Join(strings.Fields(plMgrTitles(m))[1:], " ")
	if _, err := favorites.NewAt(m.favStore.Path()).Toggle(removed); err != nil {
		t.Fatal(err)
	}
	run(m, press(t, m, "f"))
	if got := plMgrTitles(m); got != want || m.favStore.Count() != 2 {
		t.Fatalf("rows = %q with %d favorites, want %q (%s)", got, m.favStore.Count(), want, m.status.text)
	}
}

func TestManagerSaysThatTheFirstTracksLoad(t *testing.T) {
	m, prov := managerTracksModel(t, "Mix")
	if err := prov.SavePlaylist("Fresh", nil); err != nil {
		t.Fatal(err)
	}
	m.plMgrEnterTrackList("Fresh")
	browseAlbum(t, m)
	load := press(t, m, "D")
	press(t, m, "esc")
	if body := stripAnsi(m.renderPlMgrBody()); !strings.Contains(body, "Loading Fresh") {
		t.Fatalf("body = %q, want the load of the playlist", body)
	}
	run(m, load)
	if got := plMgrTitles(m); got != "new" {
		t.Fatalf("rows = %q, want the track of the folder", got)
	}
}

// Ctrl+Z and u bring a removed directory source back, on the screen of the
// sources and after it. Another key at the prompt keeps the source and says so.
func TestManagerUndoesTheRemovalOfADirSource(t *testing.T) {
	for _, tt := range []struct {
		name string
		keys []string
		want []string // the sources on the open screen
		text string
	}{
		{"y", []string{"x", "y"}, []string{"b"}, "Ctrl+Z to undo. Removed"},
		{"another key", []string{"x", "n"}, []string{"a", "b"}, "Removal cancelled."},
		{"ctrl+z", []string{"x", "y", "ctrl+z"}, []string{"a", "b"}, `Restored "Mix"`},
		{"u", []string{"x", "y", "u"}, []string{"a", "b"}, `Restored "Mix"`},
		{"ctrl+z on the tracks screen", []string{"x", "y", "esc", "ctrl+z", "D"}, []string{"a", "b"}, `Restored "Mix"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, prov := managerTracksModel(t, "Mix")
			root := t.TempDir()
			for _, name := range []string{"a", "b"} {
				writeFiles(t, filepath.Join(root, name, name+".mp3"))
				if _, err := prov.AddDirSource("Mix", filepath.Join(root, name)); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := m.removeTrack(0, true); err != nil {
				t.Fatal(err)
			}
			press(t, m, "D")
			for _, key := range tt.keys {
				run(m, press(t, m, key))
			}

			saved, err := prov.DirSources("Mix")
			if err != nil {
				t.Fatal(err)
			}
			for source, dirs := range map[string][]playlist.DirSource{"screen": m.plManager.dirs, "file": saved} {
				var got []string
				for _, dir := range dirs {
					got = append(got, filepath.Base(dir.Path))
				}
				if !slices.Equal(got, tt.want) {
					t.Errorf("sources of the %s = %q, want %q", source, got, tt.want)
				}
			}
			if !strings.Contains(m.status.text, tt.text) {
				t.Errorf("status = %q, want %q", m.status.text, tt.text)
			}
			if m.playlist.Len() != 2 {
				t.Errorf("the queue holds %d tracks, want the 2 from before the manager opened", m.playlist.Len())
			}
		})
	}
}

// The tracks that load during an undo come from before it, so they load again.
func TestManagerUndoWhileTheTracksLoad(t *testing.T) {
	m, prov := managerTracksModel(t, "Mix")
	root := t.TempDir()
	writeFiles(t, filepath.Join(root, "new.mp3"))
	if _, err := prov.AddDirSource("Mix", root); err != nil {
		t.Fatal(err)
	}
	press(t, m, "D", "x", "y")
	old := runCmd(press(t, m, "esc"))
	undo := press(t, m, "ctrl+z")
	for _, msg := range old {
		sendMsg(m, msg)
	}
	run(m, undo)
	if got := plMgrTitles(m); m.plManager.screen != plMgrScreenTracks || got != "A B C new" {
		t.Fatalf("screen %v with the rows %q, want the track of the restored folder", m.plManager.screen, got)
	}
}

// Another process can delete the playlist that the manager shows. The next read
// then says so, and the old rows stay.
func TestManagerShowsTheErrorOfAReload(t *testing.T) {
	m, prov := managerTracksModel(t, "Mix")
	cmd := press(t, m, "x", "u")
	if err := prov.DeletePlaylist("Mix"); err != nil {
		t.Fatal(err)
	}
	run(m, cmd)
	if got := messageLine(m); !strings.Contains(got, `Reload failed: playlist "Mix" not found`) {
		t.Errorf("message = %q, want the error of the read", got)
	}
	if got := plMgrTitles(m); got != "B C" {
		t.Errorf("rows = %q, want the old rows", got)
	}
}

// The list counts the tracks of a folder as soon as the playlist holds it.
func TestManagerListCountsAnAddedFolder(t *testing.T) {
	for _, tt := range []struct {
		name string
		keys []string
		want string
	}{
		{"Enter in the browser", []string{"D", "down", "space", "enter"}, "Mix · 5 tracks · 1 dir"},
		{"Esc in the browser", []string{"D", "down", "space", "esc"}, "Mix · 5 tracks · 1 dir"},
		{"D in the browser", []string{"D", "down", "D"}, "Mix · 5 tracks · 1 dir"},
		{"a new playlist", []string{"a", "N", "e", "w", "enter", "down", "space", "esc"}, "New · 2 tracks · 1 dir"},
	} {
		for _, inline := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, Local is active %t", tt.name, inline), func(t *testing.T) {
				m, _ := managerTracksModel(t, "Mix")
				home := t.TempDir()
				useHome(t, home)
				writeFiles(t, filepath.Join(home, "Album", "1.mp3"), filepath.Join(home, "Album", "2.mp3"))
				if !inline {
					m.provider = commandsTestProvider{name: "Radio"}
				}
				run(m, press(t, m, "esc"))
				m.plManager.selPlaylist = "" // as before the manager shows any tracks
				m.plManager.cursor = slices.IndexFunc(m.plManager.playlists, func(p playlist.PlaylistInfo) bool { return p.Name == "Mix" })
				for _, key := range tt.keys {
					cmd := press(t, m, key)
					for range 3 {
						cmd = run(m, cmd)
					}
				}
				if got := ansi.Strip(m.renderPlMgrListBody()); !strings.Contains(got, tt.want) {
					t.Errorf("the list shows\n%s\nwant a row %q", got, tt.want)
				}
			})
		}
	}
}
