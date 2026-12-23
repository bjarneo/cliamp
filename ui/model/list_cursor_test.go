package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/external/local"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/theme"
)

// longListModel has more rows in each list than a small terminal shows.
func longListModel(t *testing.T, width, height int) (*Model, *perfStreamBytesEngine) {
	t.Helper()
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	const rows = 20
	tracks := make([]playlist.Track, rows)
	devices := make([]player.AudioDevice, rows)
	lists := local.New(nil, nil)
	dir := t.TempDir()
	for i := range rows {
		tracks[i] = playlist.Track{Path: fmt.Sprintf("/music/%02d.mp3", i), Title: fmt.Sprintf("Track %02d", i)}
		devices[i].Name = fmt.Sprintf("Device %02d", i)
		if err := os.Mkdir(filepath.Join(dir, fmt.Sprintf("Folder %02d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for i := range rows {
		if err := lists.SavePlaylist(fmt.Sprintf("List %02d", i), tracks); err != nil {
			t.Fatal(err)
		}
	}
	engine := &perfStreamBytesEngine{}
	m := newLayoutTestModel(width, height)
	m.player = engine
	m.playlist.Replace(tracks)
	m.themes, m.themeIdx = theme.LoadAll(), -1
	m.provider, m.localProvider = lists, lists
	m.providers = []provider.Entry{{Key: "local", Name: "Local", Provider: lists}}
	m.devicePicker.devices = devices
	m.SetInitialDirectory(dir)
	return &m, engine
}

// longLists opens each list screen of a longListModel.
var longLists = []struct {
	name string
	open func(t *testing.T, m *Model)
}{
	{"keymap", func(t *testing.T, m *Model) { press(t, m, "ctrl+k") }},
	{"themes", func(t *testing.T, m *Model) { press(t, m, "t") }},
	{"visualizers", func(t *testing.T, m *Model) { press(t, m, "ctrl+v") }},
	{"files", func(t *testing.T, m *Model) { run(m, press(t, m, "o")) }},
	{"devices", func(t *testing.T, m *Model) {
		m.devicePicker.visible = true
		sendMsg(m, devicesListedMsg{devices: m.devicePicker.devices})
	}},
	{"playlist picker", func(t *testing.T, m *Model) { press(t, m, "w") }},
	{"playlists", func(t *testing.T, m *Model) { run(m, press(t, m, "p")) }},
	{"playlist tracks", func(t *testing.T, m *Model) {
		run(m, press(t, m, "p"))
		run(m, press(t, m, "end", "up", "enter"))
	}},
}

// cursorLine returns the row of the list that has the cursor.
func cursorLine(m *Model) string {
	for line := range strings.SplitSeq(ansi.Strip(m.View().Content), "\n") {
		if i := strings.Index(line, cursorMarker+" "); i >= 0 {
			return strings.TrimSpace(line[i:])
		}
	}
	return ""
}

// TestStatusRowKeepsTheSelectedRow checks that a list scrolls to its selected
// row when the status line takes the last row of the list.
func TestStatusRowKeepsTheSelectedRow(t *testing.T) {
	speed := 1.25
	for _, size := range [][2]int{{40, 10}, {56, 16}, {80, 24}} {
		for _, list := range longLists {
			for name, change := range map[string]func(*Model, *perfStreamBytesEngine){
				"stream": func(m *Model, engine *perfStreamBytesEngine) {
					engine.downloaded = 2048
					sendMsg(m, tickMsg(time.Now()))
				},
				"speed": func(m *Model, _ *perfStreamBytesEngine) {
					sendMsg(m, ipcCall(t, "player.speed", ipc.Params{Ratio: &speed}))
				},
			} {
				t.Run(fmt.Sprintf("%dx%d %s %s", size[0], size[1], list.name, name), func(t *testing.T) {
					m, engine := longListModel(t, size[0], size[1])
					list.open(t, m)
					press(t, m, "end")
					want, rows := cursorLine(m), m.effectivePlaylistVisible()
					if want == "" {
						t.Fatalf("no selected row before the status line:\n%s", ansi.Strip(m.View().Content))
					}

					change(m, engine)
					if got := m.effectivePlaylistVisible(); got != rows-1 {
						t.Fatalf("list rows = %d, want %d", got, rows-1)
					}
					if got := cursorLine(m); got != want {
						t.Fatalf("selected row = %q, want %q:\n%s", got, want, ansi.Strip(m.View().Content))
					}
				})
			}
		}
	}
}

// TestPickerErrorKeepsTheSelectedRow checks that the playlist picker scrolls to
// its selected row when the error of a write takes the last row of the list.
func TestPickerErrorKeepsTheSelectedRow(t *testing.T) {
	for _, key := range []string{"enter", "p"} {
		m, _ := longListModel(t, 80, 24)
		press(t, m, "w")
		press(t, m, slices.Repeat([]string{"down"}, m.plPickerVisible()-1)...)
		want := cursorLine(m)
		m.localProvider = brokenListWriter{m.localProvider.(*local.Provider)}

		press(t, m, key)
		if view := ansi.Strip(m.View().Content); !strings.Contains(view, "Write failed: disk full") || cursorLine(m) != want {
			t.Fatalf("after %s, the selected row = %q, want %q and an error:\n%s", key, cursorLine(m), want, view)
		}
	}
}

type brokenListWriter struct{ *local.Provider }

func (brokenListWriter) AddTracksToPlaylist(context.Context, string, []playlist.Track) (int, int, error) {
	return 0, 0, errors.New("disk full")
}

func (brokenListWriter) PrependTracksToPlaylist(context.Context, string, []playlist.Track) (int, int, int, error) {
	return 0, 0, 0, errors.New("disk full")
}

// TestResizeBehindAScreenKeepsTheSelectedRow checks that a list shows its
// selected row after the window got smaller while a filter, a name field or
// another screen covered the list.
func TestResizeBehindAScreenKeepsTheSelectedRow(t *testing.T) {
	filters := [][2]string{{"/", "esc"}, {"/", "enter"}, {"/", "backspace"}}
	keymap := [][2]string{{"ctrl+k", "esc"}}
	for _, list := range longLists {
		covers := append(filters[:3:3], keymap...) // the keys that cover the list and show it again
		switch list.name {
		case "keymap":
			covers = filters
		case "devices":
			covers = keymap
		case "playlists":
			covers = append(covers, [][2]string{{"a", "esc"}, {"r", "esc"}, {"r", "enter"}, {"d", "esc"}, {"w", "esc"}, {"enter", "esc"}}...)
		}
		for _, cover := range covers {
			t.Run(fmt.Sprintf("%s %s %s", list.name, cover[0], cover[1]), func(t *testing.T) {
				m, _ := longListModel(t, 80, 40)
				list.open(t, m)
				press(t, m, "end", "up")
				want, rows := cursorLine(m), m.effectivePlaylistVisible()

				cmd := press(t, m, cover[0])
				if cover[0] == "enter" {
					run(m, cmd) // opens the playlist
				}
				sendMsg(m, tea.WindowSizeMsg{Width: 80, Height: 12})
				press(t, m, cover[1])
				if got := m.effectivePlaylistVisible(); got >= rows {
					t.Fatalf("list rows = %d, want fewer than %d", got, rows)
				}
				if got := cursorLine(m); got != want {
					t.Fatalf("selected row = %q, want %q:\n%s", got, want, ansi.Strip(m.View().Content))
				}
			})
		}
	}
}
