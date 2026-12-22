package model

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/playlist"
)

const fbLoadingText = "Loading folder…"

// deliver runs cmd and gives its messages to the model, as the program does.
func deliver(m *Model, cmd tea.Cmd) {
	for _, msg := range runCmd(cmd) {
		m.handleUIMsg(msg)
	}
}

// pressKey sends one key to the model and returns the command of the key.
func pressKey(t *testing.T, m *Model, key string) tea.Cmd {
	t.Helper()
	msg, ok := keyPressFor(key)
	if !ok {
		t.Fatalf("unknown key %q", key)
	}
	cmd := m.handleKey(msg)
	m.recomputeLayout()
	return cmd
}

// writeFiles makes empty files, and the folders that hold them.
func writeFiles(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// useHome makes dir the home folder of the test.
func useHome(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}

func fbNames(m *Model) []string {
	names := make([]string, 0, m.fbCount())
	for i := range m.fbCount() {
		names = append(names, m.fbEntry(i).name)
	}
	return names
}

// A folder on a slow disk must not stop the keys and the screen. Each key that
// opens a folder shows it at once and lets a command read it.
func TestFileBrowserReadsFoldersInACommand(t *testing.T) {
	root, home, work := t.TempDir(), t.TempDir(), t.TempDir()
	album := filepath.Join(root, "album")
	writeFiles(t, filepath.Join(album, "song.mp3"), filepath.Join(root, "a.mp3"),
		filepath.Join(home, "home.mp3"), filepath.Join(work, "work.mp3"))
	useHome(t, home)
	t.Chdir(work)
	work, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	m := newLayoutTestModel(80, 24)
	m.initialDir = root

	inRoot, inAlbum := []string{"..", "album/", "a.mp3"}, []string{"..", "song.mp3"}
	for _, step := range []struct {
		name, key, dir string
		rows           []string
		cursor         int
	}{
		{"open the browser", "o", root, inRoot, 0},
		{"open a folder", "enter", album, inAlbum, 0},
		{"open the parent row", "enter", root, inRoot, 1},
		{"open a folder with an arrow", "right", album, inAlbum, 0},
		{"go to the parent", "h", root, inRoot, 1},
		{"go home", "~", home, []string{"..", "home.mp3"}, 0},
		{"go to the working folder", ".", work, []string{"..", "work.mp3"}, 0},
	} {
		cmd := pressKey(t, &m, step.key)
		if cmd == nil || len(m.fileBrowser.entries) != 0 {
			t.Fatalf("%s: the key read the folder itself: %v", step.name, fbNames(&m))
		}
		if body := ansi.Strip(m.renderFileBrowserBody()); !strings.Contains(body, fbLoadingText) {
			t.Fatalf("%s: body = %q, want %q", step.name, body, fbLoadingText)
		}
		if m.fileBrowser.dir != step.dir {
			t.Fatalf("%s: dir = %q, want %q while the folder loads", step.name, m.fileBrowser.dir, step.dir)
		}

		deliver(&m, cmd)
		if got := fbNames(&m); !slices.Equal(got, step.rows) || m.fileBrowser.dir != step.dir {
			t.Fatalf("%s: %q holds %v, want %q with %v", step.name, m.fileBrowser.dir, got, step.dir, step.rows)
		}
		if m.fileBrowser.cursor != step.cursor {
			t.Fatalf("%s: cursor = %d, want %d", step.name, m.fileBrowser.cursor, step.cursor)
		}
		if body := ansi.Strip(m.renderFileBrowserBody()); strings.Contains(body, fbLoadingText) {
			t.Fatalf("%s: body = %q after the load", step.name, body)
		}
		if step.dir == root {
			m.fileBrowser.cursor = 1
		}
	}
}

func TestEveryFileBrowserOpenReadsInACommand(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, filepath.Join(root, "a.mp3"))
	useHome(t, root)
	manager := func(screen plMgrScreenType) func(*testing.T) Model {
		return func(t *testing.T) Model {
			m := newDirsScreenTestModel(t, &creatingDirSourceProvider{})
			m.plManager.screen = screen
			m.plManager.playlists = []playlist.PlaylistInfo{{ID: "music", Name: "music"}}
			m.plManager.newName = "fresh"
			return m
		}
	}
	for _, tt := range []struct {
		name  string
		model func(*testing.T) Model
		key   string
	}{
		{"main view", func(*testing.T) Model { return newLayoutTestModel(80, 24) }, "o"},
		{"provider pane", func(*testing.T) Model {
			m := keybindingTestModel()
			m.focus = focusProvider
			return m
		}, "o"},
		{"playlist list", manager(plMgrScreenList), "D"},
		{"playlist tracks", manager(plMgrScreenTracks), "o"},
		{"folder sources", manager(plMgrScreenDirs), "a"},
		{"new playlist", manager(plMgrScreenNewName), "enter"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := tt.model(t)
			m.initialDir = root
			cmd := pressKey(t, &m, tt.key)
			if !m.fileBrowser.visible || len(m.fileBrowser.entries) != 0 {
				t.Fatalf("visible = %t with rows %v, want an open browser that loads", m.fileBrowser.visible, fbNames(&m))
			}
			deliver(&m, cmd)
			if got := fbNames(&m); !slices.Equal(got, []string{"..", "a.mp3"}) {
				t.Fatalf("rows = %v", got)
			}
		})
	}
}

// Two folders can load at the same time. Only the one that the user opened
// last counts, whichever ends first.
func TestFileBrowserIgnoresTheRowsOfAnEarlierFolder(t *testing.T) {
	for _, late := range []bool{false, true} {
		root := t.TempDir()
		writeFiles(t, filepath.Join(root, "album", "song.mp3"), filepath.Join(root, "a.mp3"))
		m := newLayoutTestModel(80, 24)
		m.initialDir = root
		deliver(&m, pressKey(t, &m, "o"))
		pressKey(t, &m, "down")
		album := pressKey(t, &m, "enter")
		back := pressKey(t, &m, "h")
		if late {
			album, back = back, album
		}
		deliver(&m, album)
		deliver(&m, back)
		if got := fbNames(&m); m.fileBrowser.dir != root || !slices.Equal(got, []string{"..", "album/", "a.mp3"}) {
			t.Fatalf("late = %t: %q holds %v, want the parent folder", late, m.fileBrowser.dir, got)
		}
		if m.fileBrowser.cursor != 1 {
			t.Fatalf("late = %t: cursor = %d, want the album row", late, m.fileBrowser.cursor)
		}
	}
}

func TestFileBrowserKeysWhileAFolderLoads(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, filepath.Join(root, "a.mp3"))
	prov := &dirSourceTestProvider{}
	m := newDirsScreenTestModel(t, prov)
	m.initialDir = root
	load := pressKey(t, &m, "o")

	// No row is on the screen yet, so no key can act on one.
	for _, key := range []string{"enter", "right", "space", "a", "w", "R", "D", "down", "end"} {
		if cmd := pressKey(t, &m, key); cmd != nil {
			t.Errorf("%s returned a command", key)
		}
		if m.fileBrowser.dir != root || !m.fileBrowser.visible || len(m.fileBrowser.selected) != 0 || len(prov.added) != 0 {
			t.Fatalf("%s: dir %q, visible %t, marks %v, added %v", key, m.fileBrowser.dir, m.fileBrowser.visible, m.fileBrowser.selected, prov.added)
		}
	}

	pressKey(t, &m, "esc")
	if m.fileBrowser.visible {
		t.Fatal("Esc did not close the browser")
	}
	// The same folder still loads, so a second open waits for that result.
	if cmd := pressKey(t, &m, "o"); cmd != nil || !m.fileBrowser.visible {
		t.Fatalf("second open: command %t, visible %t", cmd != nil, m.fileBrowser.visible)
	}
	pressKey(t, &m, "esc")
	deliver(&m, load)
	if m.fileBrowser.visible {
		t.Fatal("the result opened the browser again")
	}
	pressKey(t, &m, "o")
	if m.fileBrowser.dir != root {
		t.Fatalf("dir = %q, want %q", m.fileBrowser.dir, root)
	}
}

func TestFileBrowserFilterTypedWhileAFolderLoads(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, filepath.Join(root, "alpha.mp3"), filepath.Join(root, "beta.mp3"))
	m := newLayoutTestModel(80, 24)
	m.initialDir = root
	load := pressKey(t, &m, "o")
	for _, key := range []string{"/", "b", "e"} {
		pressKey(t, &m, key)
	}
	deliver(&m, load)
	if got := fbNames(&m); !slices.Equal(got, []string{"beta.mp3"}) {
		t.Fatalf("rows = %v, want the filtered file", got)
	}
	pressKey(t, &m, "esc")
	if got := fbNames(&m); len(got) != 3 || m.fileBrowser.cursor != 0 {
		t.Fatalf("rows = %v at %d after Esc, want all rows from the top", got, m.fileBrowser.cursor)
	}
}

// Esc in the filter shows the folder that the user left, also when the filter
// opened before the rows of the parent folder arrived.
func TestFileBrowserFilterKeepsThePlaceOfALateFolder(t *testing.T) {
	root := t.TempDir()
	for i := range 40 {
		writeFiles(t, filepath.Join(root, fmt.Sprintf("album%02d", i), "song.mp3"))
	}
	m := newLayoutTestModel(80, 24)
	m.initialDir = filepath.Join(root, "album30")
	deliver(&m, pressKey(t, &m, "o"))
	load := pressKey(t, &m, "h")
	pressKey(t, &m, "/")
	deliver(&m, load)
	pressKey(t, &m, "esc")
	if body := ansi.Strip(m.renderFileBrowserBody()); !strings.Contains(body, "album30/") {
		t.Fatalf("body = %q, want the row of the folder that the user left", body)
	}
}

func TestFileBrowserStartFolder(t *testing.T) {
	home := t.TempDir()
	music, file := filepath.Join(home, "Music"), filepath.Join(home, "file.mp3")
	writeFiles(t, filepath.Join(music, "a.mp3"), file)
	useHome(t, home)
	for _, tt := range []struct{ name, start, want string }{
		{"none", "", home},
		{"a folder", music, music},
		{"below the home folder", "~/Music", music},
		{"missing", filepath.Join(home, "missing"), home},
		{"a file", file, home},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newLayoutTestModel(80, 24)
			m.initialDir = tt.start
			deliver(&m, pressKey(t, &m, "o"))
			if m.fileBrowser.dir != tt.want || m.fileBrowser.err != "" || len(m.fileBrowser.entries) < 2 {
				t.Fatalf("dir = %q with rows %v and error %q, want %q", m.fileBrowser.dir, fbNames(&m), m.fileBrowser.err, tt.want)
			}
		})
	}
}

// A folder that cannot load shows its error and the way back.
func TestFileBrowserShowsTheErrorOfAFolder(t *testing.T) {
	root := t.TempDir()
	gone := filepath.Join(root, "gone")
	writeFiles(t, filepath.Join(gone, "a.mp3"))
	m := newLayoutTestModel(80, 24)
	m.initialDir = root
	deliver(&m, pressKey(t, &m, "o"))
	pressKey(t, &m, "down")
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	deliver(&m, pressKey(t, &m, "enter"))
	if got := fbNames(&m); m.fileBrowser.err == "" || !slices.Equal(got, []string{".."}) {
		t.Fatalf("error = %q with rows %v, want an error and the parent row", m.fileBrowser.err, got)
	}
	deliver(&m, pressKey(t, &m, "enter"))
	if m.fileBrowser.dir != root || m.fileBrowser.err != "" {
		t.Fatalf("dir = %q, error = %q, want the parent folder without an error", m.fileBrowser.dir, m.fileBrowser.err)
	}
}

// The keymap of the file browser lists the keys that open another folder, and
// Enter on the row runs the key.
func TestFileBrowserKeymapListsTheFolderKeys(t *testing.T) {
	root := t.TempDir()
	home, work, music := filepath.Join(root, "home"), filepath.Join(root, "work"), filepath.Join(root, "music", "album")
	writeFiles(t, filepath.Join(home, "1.mp3"), filepath.Join(work, "2.mp3"), filepath.Join(music, "3.mp3"))
	useHome(t, home)
	t.Chdir(work)
	work, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ label, action, want string }{
		{"Left / h", "Parent folder", filepath.Dir(music)},
		{"~", "Home folder", home},
		{".", "Current working directory", work},
	} {
		t.Run(tt.action, func(t *testing.T) {
			m := newLayoutTestModel(80, 24)
			m.initialDir = music
			deliver(&m, m.openFileBrowser())
			rows := m.keymapRows()
			i := slices.IndexFunc(rows, func(r keymapRow) bool { return r.section == keymapSectionCurrent && r.action == tt.action })
			if i < 0 || rows[i].label != tt.label {
				t.Fatalf("the keymap of the file browser does not list %s as %q", tt.label, tt.action)
			}
			deliver(&m, pressKey(t, &m, rows[i].run))
			if m.fileBrowser.dir != tt.want {
				t.Errorf("%s opens %q, want %q", rows[i].run, m.fileBrowser.dir, tt.want)
			}
		})
	}
}

// Marked rows get added in the order that the browser shows, which ignores
// letter case and reads digits as numbers.
func TestFileBrowserAddsMarksInTheListOrder(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"Teresa Teng/1.mp3", "misc/2.mp3", "Miles Davis/3.mp3", "Metallica/4.mp3", "zulu 10.mp3", "Zulu 2.mp3", "Beta.mp3", "alpha.mp3"} {
		writeFiles(t, filepath.Join(root, filepath.FromSlash(name)))
	}
	m := newLayoutTestModel(80, 24)
	m.initialDir = root
	deliver(&m, m.openFileBrowser())
	want := []string{"..", "Metallica/", "Miles Davis/", "misc/", "Teresa Teng/", "alpha.mp3", "Beta.mp3", "Zulu 2.mp3", "zulu 10.mp3"}
	if got := fbNames(&m); !slices.Equal(got, want) {
		t.Errorf("rows = %q, want %q", got, want)
	}

	for range want {
		pressKey(t, &m, "space")
	}
	var marked []string
	for _, e := range m.fbMarkedToAdd() {
		marked = append(marked, e.name)
	}
	if !slices.Equal(marked, want[1:]) {
		t.Errorf("marked rows = %q, want %q", marked, want[1:])
	}
}
