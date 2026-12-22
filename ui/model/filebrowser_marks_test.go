package model

import (
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// browse sends keys to the file browser and shows each folder that they open.
func browse(t *testing.T, m *Model, keys ...string) {
	t.Helper()
	for _, key := range keys {
		deliver(m, pressKey(t, m, key))
	}
}

// markTestModel opens the file browser on a folder with the folders A, B and C
// and the file top.mp3. A target is the playlist that gets the files.
func markTestModel(t *testing.T, target string) (*Model, *dirSourceTestProvider, string) {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"A/1.mp3", "A/2.mp3", "A/CD/9.mp3", "B/3.mp3", "C/4.mp3", "top.mp3"} {
		writeFiles(t, filepath.Join(root, filepath.FromSlash(name)))
	}
	prov := &dirSourceTestProvider{}
	m := newDirsScreenTestModel(t, prov)
	m.initialDir = root
	m.width, m.height = 100, 40
	m.recomputeLayout()
	deliver(&m, m.openFileBrowserForPlaylist(target))
	return &m, prov, root
}

// fbResult runs the command of a confirm key and returns its tracks, as paths
// in root.
func fbResult(t *testing.T, m *Model, root, key string) (fbTracksResolvedMsg, []string) {
	t.Helper()
	msgs := runCmd(pressKey(t, m, key))
	if len(msgs) != 1 {
		t.Fatalf("%s returned %d messages, want the tracks", key, len(msgs))
	}
	msg, ok := msgs[0].(fbTracksResolvedMsg)
	if !ok || msg.err != nil {
		t.Fatalf("%s returned %+v", key, msgs[0])
	}
	var paths []string
	for _, track := range msg.tracks {
		paths = append(paths, relPath(t, root, track.Path))
	}
	return msg, paths
}

func relPath(t *testing.T, root, path string) string {
	t.Helper()
	rel, err := filepath.Rel(root, path)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(rel)
}

// markFolders marks the 2 files of A in reverse order, the file of B and the
// folder C.
var markFolders = []string{
	"down", "right", "end", "space", "up", "space", "h",
	"down", "right", "end", "space", "h",
	"down", "space",
}

func TestFileBrowserMarksStayInOtherFolders(t *testing.T) {
	m, _, _ := markTestModel(t, "")
	browse(t, m, markFolders...)
	if got := len(m.fileBrowser.selected); got != 4 {
		t.Fatalf("%d marks, want 4", got)
	}
	browse(t, m, "home", "down", "right")
	for _, want := range []string{"✓ 1.mp3", "✓ 2.mp3"} {
		if body := ansi.Strip(m.renderFileBrowserBody()); !strings.Contains(body, want) {
			t.Fatalf("body = %q, want %q", body, want)
		}
	}

	browse(t, m, "esc")
	deliver(m, m.openFileBrowser())
	if got := len(m.fileBrowser.selected); got != 0 {
		t.Fatalf("%d marks after the browser opened again, want none", got)
	}
}

func TestFileBrowserAddsTheMarksOfEveryFolder(t *testing.T) {
	files := []string{"A/1.mp3", "A/2.mp3", "B/3.mp3"}
	all := append([]string{"C/4.mp3"}, files...)
	for _, tt := range []struct {
		name, target, key string
		want              []string
		check             func(fbTracksResolvedMsg) bool
	}{
		{"add to the queue", "", "enter", all, func(r fbTracksResolvedMsg) bool { return !r.replace && !r.toPlaylist }},
		{"replace the queue", "", "R", all, func(r fbTracksResolvedMsg) bool { return r.replace }},
		{"save to a playlist", "", "w", all, func(r fbTracksResolvedMsg) bool { return r.toPlaylist }},
		{"add to the open playlist", "music", "enter", files, func(r fbTracksResolvedMsg) bool { return r.targetPlaylist == "music" }},
		{"leave the open playlist", "music", "esc", files, func(r fbTracksResolvedMsg) bool { return r.targetPlaylist == "music" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, prov, root := markTestModel(t, tt.target)
			browse(t, m, markFolders...)
			msg, got := fbResult(t, m, root, tt.key)
			if !slices.Equal(got, tt.want) || !tt.check(msg) {
				t.Fatalf("tracks = %v with %+v, want %v", got, msg, tt.want)
			}
			if tt.target != "" && !slices.Equal(prov.added, []string{filepath.Join(root, "C")}) {
				t.Fatalf("directory sources = %v, want the folder C", prov.added)
			}
			if m.fileBrowser.visible {
				t.Fatal("the browser is still open")
			}
		})
	}
}

// D adds the marked folders of every folder and unmarks them, so the next D
// and Esc do not add them again. A folder that fails keeps its mark.
func TestFileBrowserAddsMarkedFoldersOnce(t *testing.T) {
	m, prov, root := markTestModel(t, "music")
	a, b, c := filepath.Join(root, "A"), filepath.Join(root, "B"), filepath.Join(root, "C")
	prov.failOn = map[string]error{c: errors.New("no")}
	browse(t, m, "down", "right", "a", "h", "space", "down", "space", "up", "up", "right", "end", "space", "D")
	if !slices.Equal(prov.added, []string{a}) || len(m.fileBrowser.selected) != 2 || !m.fileBrowser.selected[c] {
		t.Fatalf("added %v with the marks %v, want A without its marks, and the marks of C and the file of B", prov.added, m.fileBrowser.selected)
	}

	prov.failOn = nil
	browse(t, m, "D", "home", "D")
	if !slices.Equal(prov.added, []string{a, c, b}) {
		t.Fatalf("added = %v, want A, C and then the open folder B", prov.added)
	}
	if _, got := fbResult(t, m, root, "esc"); !slices.Equal(got, []string{"B/3.mp3"}) {
		t.Fatalf("tracks = %v, want the marked file", got)
	}
	if len(prov.added) != 3 {
		t.Fatalf("Esc added the folders again: %v", prov.added)
	}
}

// A marked folder brings all its files. The marks inside it count only when
// the folder has no mark.
func TestFileBrowserMarksInsideAMarkedFolder(t *testing.T) {
	for _, tt := range []struct {
		name string
		keys []string
		want []string
	}{
		{"folder and files", nil, []string{"A/1.mp3", "A/2.mp3", "A/CD/9.mp3"}},
		{"files after the folder lost its mark", []string{"h", "space"}, []string{"A/CD/9.mp3", "A/1.mp3", "A/2.mp3"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, _, root := markTestModel(t, "")
			browse(t, m, "down", "space", "up", "right", "a", "down", "space")
			browse(t, m, "home", "down", "right")
			if body := ansi.Strip(m.renderFileBrowserBody()); strings.Contains(body, "✓") {
				t.Fatalf("body = %q, want no mark on the parent row", body)
			}
			browse(t, m, "h")
			browse(t, m, tt.keys...)
			if _, got := fbResult(t, m, root, "enter"); !slices.Equal(got, tt.want) {
				t.Fatalf("tracks = %v, want %v", got, tt.want)
			}
		})
	}
}

// Esc in the browser of a playlist adds the marks before it closes, so the
// hint bar and the keymap call it Done.
func TestFileBrowserEscIsDoneForAPlaylist(t *testing.T) {
	for target, want := range map[string]string{"": "Back", "Mix": "Done"} {
		t.Run(want, func(t *testing.T) {
			m, _, _ := markTestModel(t, target)
			browse(t, m, "space")
			mode, _ := m.commandContext()
			if help := stripAnsi(m.commandHelp(mode)); !strings.HasPrefix(help, "Esc "+want+" ") {
				t.Errorf("hint bar = %q, want Esc %s", help, want)
			}
			rows := m.keymapRows()
			i := slices.IndexFunc(rows, func(r keymapRow) bool { return r.label == "Esc" })
			if i < 0 || rows[i].action != want {
				t.Errorf("the keymap does not list Esc as %s", want)
			}
		})
	}
}

// The header keeps the name of the open folder and the count of the marks when
// the path is too long for the panel. It writes the home folder as ~.
func TestFileBrowserHeaderNamesTheOpenFolder(t *testing.T) {
	useHome(t, filepath.FromSlash("/home/user"))
	deep := strings.Repeat("/a folder with a long name", 4) + "/music"
	for _, tt := range []struct {
		dir   string
		marks int
		want  string
	}{
		{"/home/user", 0, "── Files: ~ ─"},
		{"/home/user/Music", 0, "── Files: ~/Music ─"},
		{"/home/user/Music", 1, "── Files: ~/Music  [1 selected] ─"},
		{"/home/user2/Music", 0, "── Files: /home/user2/Music ─"},
		{"/home", 0, "── Files: /home ─"},
		{deep, 0, "/music ──"},
		{"/home/user" + deep, 1, "/music  [1 selected] ──"},
		{deep, 120, "/music  [120 selected] ──"},
	} {
		m := newLayoutTestModel(80, 24)
		m.fileBrowser = fileBrowserState{visible: true, dir: filepath.FromSlash(tt.dir), selected: map[string]bool{}}
		for i := range tt.marks {
			m.fileBrowser.selected[strconv.Itoa(i)] = true
		}
		header := ansi.Strip(m.fbHeaderLine())
		if !strings.Contains(header, filepath.FromSlash(tt.want)) {
			t.Errorf("header of %s with %d marks = %q, want %q", tt.dir, tt.marks, header, tt.want)
		}
		if got := ansi.StringWidth(header); got != m.layout.panelWidth {
			t.Errorf("header of %s is %d cells wide, want %d", tt.dir, got, m.layout.panelWidth)
		}
	}
}

// Each key that adds, plays or marks the row under the cursor says why it does
// nothing on a file that is not audio.
func TestFileBrowserKeysNameAFileThatIsNotAudio(t *testing.T) {
	for _, key := range []string{"enter", "right", "l", "space", "w"} {
		for _, name := range []string{"notes.txt", "song.mp3"} {
			t.Run(key+" "+name, func(t *testing.T) {
				root := t.TempDir()
				writeFiles(t, filepath.Join(root, name))
				m := newLayoutTestModel(80, 24)
				m.initialDir = root
				deliver(&m, m.openFileBrowser())
				pressKey(t, &m, "down")
				pressKey(t, &m, key)
				want := ""
				if name == "notes.txt" {
					want = "Not an audio file: notes.txt"
				}
				if m.status.text != want {
					t.Errorf("status = %q, want %q", m.status.text, want)
				}
				if acted := !m.fileBrowser.visible || len(m.fileBrowser.selected) > 0; acted != (want == "") {
					t.Errorf("the key acts on the file = %t, want %t", acted, want == "")
				}
			})
		}
	}
}
