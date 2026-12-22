package model

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/ui"
)

// A key that changes a setting must show the new value in each layout: in the
// row of the setting, or as a message in the layouts that leave the row out.
func TestSettingKeysShowTheNewValue(t *testing.T) {
	for _, layout := range []struct {
		name          string
		width, height int
		setup         func(*Model)
		skip          string // keys that do nothing in this layout
	}{
		{name: "settings pane", width: 80, height: 24},
		{name: "settings pane closed", width: 80, height: 24, setup: func(m *Model) { m.hideSettings = true }},
		{name: "compact", width: 60, height: 16},
		{name: "minimal", width: 55, height: 20, skip: "e"},
		{name: "simplified", width: 80, height: 24, setup: func(m *Model) { m.simplified = true }, skip: "ev"},
		{name: "lyrics", width: 80, height: 24, setup: func(m *Model) { m.lyrics.visible = true }, skip: "em]vzr"},
		{name: "full-screen visualizer", width: 80, height: 24, setup: func(m *Model) { m.fullVis = true }, skip: "em]zr"},
		{name: "full-screen visualizer without hints", width: 80, height: 24, setup: func(m *Model) { m.fullVis, m.hideHelpBar = true, true }, skip: "em]zr"},
	} {
		t.Run(layout.name, func(t *testing.T) {
			for key, want := range map[string]string{"+": "+1 dB", "m": "Mono on", "e": eqPresets[0].Name, "]": "1.25x", "v": "Visualizer: ", "z": "Shuffle", "r": "Repeat"} {
				if strings.Contains(layout.skip, key) {
					continue
				}
				m := keybindingTestModel()
				local := &commandsTestProvider{name: "Local"}
				m.provider, m.providers = local, []provider.Entry{{Key: "local", Name: "Local", Provider: local}}
				m.vis = ui.NewVisualizer(44100)
				m.player = &playbackFakeEngine{playing: true, speed: 1}
				m.playlist.Add(playlist.Track{Path: "/music/a.mp3", Title: "A", DurationSecs: 60})
				m.eqPresetIdx = -1
				m.width, m.height = layout.width, layout.height
				if layout.setup != nil {
					layout.setup(&m)
				}
				m.recomputeLayout()

				m.handleKey(tea.KeyPressMsg{Text: key})

				if row := map[string]string{"z": "SHF   On", "r": "RPT   All"}[key]; row != "" && m.layout.twoColumn {
					want = row
				}
				if view := ansi.Strip(m.View().Content); !strings.Contains(view, want) {
					t.Errorf("no %q on the screen after %s:\n%s", want, key, view)
				}
			}
		})
	}
}

func TestMonoIsSaved(t *testing.T) {
	saver := &recordingSaver{}
	m := keybindingTestModel()
	m.configSaver = saver
	for _, want := range []string{"true", "false"} {
		m.handleKey(tea.KeyPressMsg{Text: "m"})
		if got := saver.saved["mono"]; got != want {
			t.Fatalf("mono = %q in the config, want %q", got, want)
		}
	}
}

// The message of a removal must say that playback stopped.
func TestRemoveNamesTheStop(t *testing.T) {
	for _, tt := range []struct {
		name    string
		playing bool
		cursor  int
		want    string
	}{
		{"the track that plays", true, 0, "Ctrl+Z to undo. Playback stopped. Removed: A"},
		{"another track", true, 1, "Ctrl+Z to undo. Removed: B"},
		{"no playback", false, 0, "Ctrl+Z to undo. Removed: A"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := keybindingTestModel()
			m.player = &playbackFakeEngine{playing: tt.playing}
			m.playlist.Add(playlist.Track{Path: "/a.mp3", Title: "A"}, playlist.Track{Path: "/b.mp3", Title: "B"})
			m.plCursor = tt.cursor
			m.handleKey(tea.KeyPressMsg{Text: "x"})
			if m.status.text != tt.want {
				t.Fatalf("status = %q, want %q", m.status.text, tt.want)
			}
		})
	}
}
