package model

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
)

// TestHeadlessRuntimeBoundary verifies that headless mode processes session
// runtime messages (playback, IPC, plugin controls) while ignoring TUI-only
// presentation messages (keys, paste, window resize, plugin screens, spinner).
func TestHeadlessRuntimeBoundary(t *testing.T) {
	engine := &headlessEngine{}
	m := newHeadlessModel(t, engine, nil,
		playlist.Track{Path: "/music/one.flac", Title: "One"},
		playlist.Track{Path: "/music/two.flac", Title: "Two"},
	)
	m.SetIPCBroker(ipc.NewBroker())

	origWidth, origHeight := m.width, m.height
	origMode := m.vis.Mode

	// TUI-only messages must be ignored in headless mode without mutating UI
	// overlays, terminal dimensions, or starting spinner ticks.
	uiMsgs := []tea.Msg{
		tea.WindowSizeMsg{Width: 120, Height: 40},
		tea.KeyPressMsg{Text: "o"},
		tea.PasteMsg{Content: "ignored"},
		plugin.Screen{Title: "Plugin Modal"},
		SetVisMsg{Name: "Wave"},
		spinnerTickMsg{},
	}
	for _, msg := range uiMsgs {
		next, cmd := m.Update(msg)
		m = next.(Model)
		if cmd != nil {
			t.Fatalf("headless Update(%T) unexpectedly returned a cmd", msg)
		}
	}

	if m.width != origWidth || m.height != origHeight {
		t.Fatalf("headless resize changed dimensions to %dx%d, want %dx%d", m.width, m.height, origWidth, origHeight)
	}
	if m.fileBrowser.visible || m.pluginScreen != nil {
		t.Fatal("headless mode opened a TUI overlay")
	}
	if m.vis.Mode != origMode {
		t.Fatalf("headless SetVisMsg changed mode to %v, want %v", m.vis.Mode, origMode)
	}

	// Runtime messages still drive playback and publish IPC state.
	next, cmd := m.Update(playback.PlayMsg{})
	m = next.(Model)
	settlePlay(t, &m, cmd)
	if !engine.playing {
		t.Fatal("headless mode did not process playback.PlayMsg")
	}
	if m.rt == nil || m.rt.ipc == nil || m.rt.ipc.revision == 0 {
		t.Fatal("headless mode did not publish IPC runtime state")
	}
}
