package model

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/ui"
)

// playerKeyModel returns a model that plays the second of 3 tracks, with the
// focus on area.
func playerKeyModel(t *testing.T, area focusArea) (*Model, *playbackFakeEngine) {
	t.Helper()
	useHome(t, t.TempDir())
	engine := &playbackFakeEngine{playing: true, seekable: true, position: time.Second, duration: time.Minute}
	m := keybindingTestModel()
	m.player, m.vis, m.configSaver = engine, ui.NewVisualizer(44100), &recordingSaver{}
	m.eqPresetIdx, m.seekStepLarge = -1, 30*time.Second
	for i := range 3 {
		m.playlist.Add(playlist.Track{Path: fmt.Sprintf("/music/%d.mp3", i), Title: fmt.Sprint(i)})
	}
	m.playlist.SetIndex(1)
	m.width, m.height, m.focus = 100, 30, area
	m.provPane.lists = []playlist.PlaylistInfo{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}
	m.recomputeLayout()
	return &m, engine
}

// playerState describes what the player keys can change.
func playerState(m *Model, e *playbackFakeEngine) string {
	return fmt.Sprintf("track %d, playing %t, paused %t, seeks %v, stops %d, volume %v, speed %v, mono %t, EQ %q %v, shuffle %t, repeat %v, visualizer %v, full %t, pickers %t %t",
		m.playlist.Index(), e.playing, e.paused, e.seekCalls, e.stopCalls, e.volume, e.Speed(), e.mono, m.EQPresetName(), e.eqBands,
		m.playlist.Shuffled(), m.playlist.Repeat(), m.vis.Mode, m.fullVis, m.themePicker.visible, m.visPicker.visible)
}

// A key of the player does the same in the provider pane and on the Source and
// Speed controls as in the playlist. Only the keys that move in these controls
// differ.
func TestPlayerKeysWorkInEveryFocusedArea(t *testing.T) {
	keys := []string{"space", "s", ">", ".", "<", ",", "left", "right", "shift+left", "shift+right", "+", "=", "-",
		"]", "[", "m", "z", "r", "e", "alt+e", "t", "v", "ctrl+v", "V"}
	for _, area := range []struct {
		name  string
		focus focusArea
		own   []string
	}{
		{"provider pane", focusProvider, nil},
		{"Source", focusProvPill, []string{"left", "right"}},
		{"Speed", focusSpeed, []string{"left", "right"}},
	} {
		for _, key := range keys {
			if slices.Contains(area.own, key) {
				continue
			}
			t.Run(area.name+" "+key, func(t *testing.T) {
				want, wantEngine := playerKeyModel(t, focusPlaylist)
				before := playerState(want, wantEngine)
				pressKey(t, want, key)
				if playerState(want, wantEngine) == before {
					t.Fatal("the key does nothing in the playlist")
				}

				m, engine := playerKeyModel(t, area.focus)
				pressKey(t, m, key)
				if got, want := playerState(m, engine), playerState(want, wantEngine); got != want {
					t.Fatalf("state = %s\nwant    %s", got, want)
				}
				if m.focus != area.focus {
					t.Fatalf("the focus moved to %v", m.focus)
				}
			})
		}
	}
}

// The provider pane hides the settings, so a message shows the new value.
func TestProviderPaneShowsTheSettingThatAKeyChanges(t *testing.T) {
	for _, tt := range []struct{ key, want string }{
		{"+", "Volume +1 dB"},
		{"-", "Volume -1 dB"},
		{"]", "Speed 1.25x"},
		{"[", "Speed 0.75x"},
		{"m", "Mono on"},
		{"z", "Shuffle"},
		{"r", "Repeat: All"},
		{"e", "EQ " + eqPresets[0].Name},
		{"alt+e", "EQ " + eqPresets[len(eqPresets)-1].Name},
		{"v", "Visualizer: BarsDot"},
		{"s", ""},
		{"t", ""},
	} {
		t.Run(tt.key, func(t *testing.T) {
			m, _ := playerKeyModel(t, focusProvider)
			pressKey(t, m, tt.key)
			if m.status.text != tt.want {
				t.Fatalf("status = %q, want %q", m.status.text, tt.want)
			}
		})
	}
}

// A track that plays only at 1.0x keeps that speed, so the message names the new
// speed as the one for other tracks.
func TestSpeedKeyDuringRealTimeTrack(t *testing.T) {
	m, engine := playerKeyModel(t, focusProvider)
	engine.realTime = true
	for _, tt := range []struct{ key, want string }{
		{"]", "This track plays only at 1.0x. Speed for other tracks: 1.25x"},
		{"[", "Speed 1x"},
	} {
		pressKey(t, m, tt.key)
		if m.status.text != tt.want {
			t.Errorf("%s: status = %q, want %q", tt.key, m.status.text, tt.want)
		}
	}
}

// The error of a failed save says more than the new value, so it stays.
func TestProviderPaneKeepsTheErrorOfAFailedSave(t *testing.T) {
	for _, key := range []string{"z", "r", "v", "m"} {
		m, _ := playerKeyModel(t, focusProvider)
		m.configSaver = &recordingSaver{err: errors.New("disk full")}
		pressKey(t, m, key)
		if m.status.kind != feedbackError || !strings.Contains(m.status.text, "disk full") {
			t.Errorf("%s: status = %q, want the error of the save", key, m.status.text)
		}
	}
}

func TestReconnectNamesTheStopKeyWhereItWorks(t *testing.T) {
	for _, tt := range []struct {
		name  string
		focus focusArea
		setup func(*Model)
		want  bool
	}{
		{"playlist", focusPlaylist, func(*Model) {}, true},
		{"provider pane", focusProvider, func(*Model) {}, true},
		{"Source", focusProvPill, func(*Model) {}, true},
		{"provider filter", focusProvider, func(m *Model) { m.provSearch.active = true }, false},
		{"file browser", focusPlaylist, func(m *Model) { m.fileBrowser.visible = true }, false},
	} {
		m, _ := playerKeyModel(t, tt.focus)
		m.reconnect.at = time.Now().Add(time.Minute)
		tt.setup(m)
		if got := ansi.Strip(m.renderTransient()); strings.Contains(got, "s stops") != tt.want {
			t.Errorf("%s: message = %q, want the stop key = %t", tt.name, got, tt.want)
		}
	}
}

// The EQ and visualizer keys are off in the simplified view, so no message
// claims a change.
func TestProviderPaneIgnoresTheKeysOfHiddenSettings(t *testing.T) {
	for _, key := range []string{"e", "alt+e", "v", "ctrl+v", "V"} {
		m, engine := playerKeyModel(t, focusProvider)
		m.simplified = true
		before := playerState(m, engine)
		pressKey(t, m, key)
		if got := playerState(m, engine); got != before || m.status.text != "" {
			t.Errorf("%s: state = %s with the status %q, want no change", key, got, m.status.text)
		}
	}
}

func TestProviderPaneInputsKeepThePlayerKeys(t *testing.T) {
	for _, tt := range []struct {
		name  string
		setup func(*Model)
		check func(*Model) bool
	}{
		{"filter", func(m *Model) { m.provSearch.active = true }, func(m *Model) bool { return m.provSearch.query == "+m>" }},
		{"location question", func(m *Model) { m.provPane.askLoc = true }, func(m *Model) bool { return strings.Contains(m.status.text, "Answer y") }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, engine := playerKeyModel(t, focusProvider)
			tt.setup(m)
			before := playerState(m, engine)
			for _, key := range []string{"+", "m", ">"} {
				pressKey(t, m, key)
			}
			if got := playerState(m, engine); got != before || !tt.check(m) {
				t.Fatalf("state = %s with the query %q and the status %q", got, m.provSearch.query, m.status.text)
			}
		})
	}
}
