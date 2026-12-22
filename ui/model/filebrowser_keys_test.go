package model

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// These keys are what Bubbletea decodes when the terminal sends the typed
// text along with Enter, Esc and Backspace under the Kitty keyboard protocol,
// e.g. "\x1b[13;1;13u" for Enter.
var (
	kittyEnter     = tea.KeyPressMsg{Code: tea.KeyEnter, Text: "\r"}
	kittyEsc       = tea.KeyPressMsg{Code: tea.KeyEscape, Text: "\x1b"}
	kittyBackspace = tea.KeyPressMsg{Code: tea.KeyBackspace, Text: "\x7f"}
	kittySpace     = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
)

// fileBrowserTestModel opens the file browser on a temp dir that holds one
// subfolder, with the cursor on that subfolder.
func fileBrowserTestModel(t *testing.T) (m *Model, root, sub string) {
	t.Helper()
	root = t.TempDir()
	sub = filepath.Join(root, "album")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	m = &Model{initialDir: root}
	deliver(m, m.openFileBrowser())
	if m.fileBrowser.dir != root {
		t.Fatalf("browser dir = %q, want %q", m.fileBrowser.dir, root)
	}
	if m.fbCount() != 2 || m.fbEntry(1).path != sub {
		t.Fatalf("entries = %+v, want .. and %q", m.fileBrowser.entries, sub)
	}
	m.fileBrowser.cursor = 1
	return m, root, sub
}

func TestFileBrowserEnterOpensDirectory(t *testing.T) {
	for _, tt := range []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{"enter", tea.KeyPressMsg{Code: tea.KeyEnter}},
		{"enter with its text", kittyEnter},
		{"right", tea.KeyPressMsg{Code: tea.KeyRight}},
		{"l", tea.KeyPressMsg{Code: 'l', Text: "l"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, _, sub := fileBrowserTestModel(t)
			m.handleKey(tt.key)
			if !m.fileBrowser.visible {
				t.Fatal("file browser closed")
			}
			if m.fileBrowser.dir != sub {
				t.Fatalf("browser dir = %q, want %q", m.fileBrowser.dir, sub)
			}
		})
	}
}

// The listing has the order of a folder scan, with the folders first.
func TestFileBrowserOrder(t *testing.T) {
	dir := t.TempDir()
	want := []string{"..", "CD 2/", "cd 10/", "Track 1.mp3", "track 2.mp3", "Track 10.mp3"}
	for _, name := range want[1:] {
		path := filepath.Join(dir, name)
		if folder, ok := strings.CutSuffix(name, "/"); ok {
			if err := os.Mkdir(filepath.Join(dir, folder), 0o755); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := &Model{initialDir: dir}
	deliver(m, m.openFileBrowser())
	var got []string
	for _, e := range m.fileBrowser.entries {
		got = append(got, e.name)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("entries = %q, want %q", got, want)
	}
}

func TestFileBrowserSpaceSelectsDirectory(t *testing.T) {
	m, root, sub := fileBrowserTestModel(t)
	m.handleKey(kittySpace)
	if m.fileBrowser.dir != root {
		t.Fatalf("browser dir = %q, want %q", m.fileBrowser.dir, root)
	}
	if !m.fileBrowser.selected[sub] {
		t.Fatalf("selected = %v, want %q", m.fileBrowser.selected, sub)
	}
}

func TestFileBrowserBackspaceWithTextGoesUp(t *testing.T) {
	m, root, sub := fileBrowserTestModel(t)
	deliver(m, m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter}))
	if m.fileBrowser.dir != sub {
		t.Fatalf("browser dir = %q, want %q", m.fileBrowser.dir, sub)
	}
	deliver(m, m.handleKey(kittyBackspace))
	if m.fileBrowser.dir != root {
		t.Fatalf("browser dir = %q, want %q", m.fileBrowser.dir, root)
	}
	if m.fbEntry(m.fileBrowser.cursor).path != sub {
		t.Fatalf("cursor on %q, want %q", m.fbEntry(m.fileBrowser.cursor).path, sub)
	}
}

func TestFileBrowserEscWithTextCloses(t *testing.T) {
	m, _, _ := fileBrowserTestModel(t)
	m.handleKey(kittyEsc)
	if m.fileBrowser.visible {
		t.Fatal("file browser still open")
	}
}
