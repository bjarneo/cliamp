package model

import (
	"go/ast"
	"go/parser"
	"go/token"
	"math/bits"
	"slices"
	"testing"

	"github.com/bjarneo/cliamp/ipc"
)

// TestCommandModesHaveScreenIDs is a drift guard. Each commandMode needs a
// stable screen id, and no two modes share one.
func TestCommandModesHaveScreenIDs(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "command_registry.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST || len(gen.Specs) == 0 {
			continue
		}
		if first := gen.Specs[0].(*ast.ValueSpec); first.Names[0].Name != "commandModeMain" {
			continue
		}
		count = len(gen.Specs)
	}
	if count == 0 {
		t.Fatal("the const block of commandMode is not in command_registry.go")
	}
	if len(commandModeIDs) != count {
		t.Errorf("commandModeIDs has %d ids, but commandMode has %d values", len(commandModeIDs), count)
	}
	for bit := range count {
		mode := commandMode(1) << bit
		if commandModeIDs[mode] == "" {
			t.Errorf("commandMode %#x (bit %d) has no screen id", uint64(mode), bit)
		}
	}
	seen := map[string]bool{}
	for mode, id := range commandModeIDs {
		if bits.OnesCount64(uint64(mode)) != 1 || bits.Len64(uint64(mode)) > count {
			t.Errorf("commandModeIDs has the key %#x, which is not a commandMode", uint64(mode))
		}
		if seen[id] {
			t.Errorf("screen id %q is used twice", id)
		}
		seen[id] = true
	}
}

func TestIPCScreen(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*Model)
		want  ipc.Screen
	}{
		{name: "main screen", want: ipc.Screen{ID: "playlist", Label: "Playlist"}},
		{name: "file browser", setup: func(m *Model) { m.fileBrowser.visible = true }, want: ipc.Screen{ID: "file_browser", Label: "Files"}},
		{name: "equalizer focus", setup: func(m *Model) { m.focus = focusEQ }, want: ipc.Screen{ID: "equalizer", Label: "Equalizer"}},
		{name: "keymap overlay", setup: func(m *Model) { m.openKeymap() }, want: ipc.Screen{ID: "keymap", Label: "Keymap"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := keybindingTestModel()
			if tt.setup != nil {
				tt.setup(&m)
			}
			state := ipcResult[ipc.State](t, handleIPC(t, &m, "state.get", ipc.Params{}))
			if state.Screen == nil || *state.Screen != tt.want {
				t.Fatalf("state screen = %+v, want %+v", state.Screen, tt.want)
			}
		})
	}
}

func TestIPCScreenChangePublishesState(t *testing.T) {
	m := keybindingTestModel()
	m.ipcRuntime = &ipcRuntimeState{}
	before := m.runtimeFingerprint()
	m.fileBrowser.visible = true
	if after := m.runtimeFingerprint(); after == before {
		t.Fatal("the fingerprint did not change when the screen changed")
	}
}

func TestHeadlessHasNoScreen(t *testing.T) {
	m := keybindingTestModel()
	m.headless = true
	state := ipcResult[ipc.State](t, handleIPC(t, &m, "state.get", ipc.Params{}))
	if state.Screen != nil {
		t.Errorf("headless screen = %+v, want none", state.Screen)
	}
}

// TestIPCKeymapMatchesTheOverlay checks that keymap.get and the Ctrl+K
// overlay list the same rows in the same order.
func TestIPCKeymapMatchesTheOverlay(t *testing.T) {
	tests := []struct {
		name       string
		setup      func(*Model)
		wantScreen ipc.Screen
		wantKey    string
	}{
		{name: "main screen", wantScreen: ipc.Screen{ID: "playlist", Label: "Playlist"}, wantKey: "space"},
		{name: "file browser", setup: func(m *Model) { m.fileBrowser.visible = true }, wantScreen: ipc.Screen{ID: "file_browser", Label: "Files"}},
		{name: "equalizer focus", setup: func(m *Model) { m.focus = focusEQ }, wantScreen: ipc.Screen{ID: "equalizer", Label: "Equalizer"}},
		{name: "queue confirm prompt", setup: func(m *Model) { m.queue.visible = true; m.queue.confirmClear = true }, wantScreen: ipc.Screen{ID: "queue", Label: "Queue"}, wantKey: "esc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := keybindingTestModel()
			if tt.setup != nil {
				tt.setup(&m)
			}
			got := ipcResult[ipc.Keymap](t, handleIPC(t, &m, "keymap.get", ipc.Params{}))
			if got.Screen != tt.wantScreen {
				t.Fatalf("screen = %+v, want %+v", got.Screen, tt.wantScreen)
			}
			if len(got.Items) == 0 {
				t.Fatal("keymap.get returned no rows")
			}
			if tt.wantKey != "" && !slices.ContainsFunc(got.Items, func(r ipc.KeymapRow) bool { return slices.Contains(r.Keys, tt.wantKey) }) {
				t.Errorf("no row has the key %q: %+v", tt.wantKey, got.Items)
			}
			// The overlay opens on the same screen, and its entries have the
			// rows of keymap.get once the section titles are left out.
			m.openKeymap()
			var overlay []ipc.KeymapRow
			for _, entry := range m.keymap.entries {
				if !entry.divider {
					overlay = append(overlay, ipc.KeymapRow{Label: entry.key, Action: entry.action})
				}
			}
			if len(overlay) != len(got.Items) {
				t.Fatalf("the overlay has %d rows and keymap.get has %d", len(overlay), len(got.Items))
			}
			for i, row := range got.Items {
				if row.Label != overlay[i].Label || row.Action != overlay[i].Action {
					t.Errorf("row %d: keymap.get has %q %q, the overlay has %q %q", i, row.Label, row.Action, overlay[i].Label, overlay[i].Action)
				}
				if len(row.Keys) == 0 || row.Section == "" {
					t.Errorf("row %d has no keys or no section: %+v", i, row)
				}
			}
			// With the overlay open, keymap.get still names the screen under it.
			again := ipcResult[ipc.Keymap](t, handleIPC(t, &m, "keymap.get", ipc.Params{}))
			if again.Screen != tt.wantScreen {
				t.Errorf("keymap.get with the overlay open names %+v, want %+v", again.Screen, tt.wantScreen)
			}
		})
	}
}

func TestIPCKeymapSections(t *testing.T) {
	m := keybindingTestModel()
	m.fileBrowser.visible = true
	got := ipcResult[ipc.Keymap](t, handleIPC(t, &m, "keymap.get", ipc.Params{}))
	var sections []string
	for _, row := range got.Items {
		if len(sections) == 0 || sections[len(sections)-1] != row.Section {
			sections = append(sections, row.Section)
		}
	}
	if want := []string{"current", "main"}; !slices.Equal(sections, want) {
		t.Fatalf("sections = %v, want %v", sections, want)
	}
	m = keybindingTestModel()
	for _, row := range ipcResult[ipc.Keymap](t, handleIPC(t, &m, "keymap.get", ipc.Params{})).Items {
		if row.Section != "main" {
			t.Fatalf("main screen row %+v is not in the main section", row)
		}
	}
}

func TestIPCKeymapListsPluginKeys(t *testing.T) {
	mgr, _ := newKeyTestPlugin(t, "alt+h")
	m := keybindingTestModel()
	m.pluginMgr = mgr
	got := ipcResult[ipc.Keymap](t, handleIPC(t, &m, "keymap.get", ipc.Params{}))
	last := got.Items[len(got.Items)-1]
	if last.Section != "plugins" || !slices.Equal(last.Keys, []string{"alt+h"}) || last.Label != "alt+h" {
		t.Fatalf("last row = %+v, want the plugin key in the plugins section", last)
	}
	// A key that the overlay shows is a key that a client can send.
	for _, row := range got.Items {
		for _, key := range row.Keys {
			if _, ok := keyPressFor(key); !ok {
				t.Errorf("key %q of row %q is not a key name that a client can send", key, row.Action)
			}
		}
	}
}
