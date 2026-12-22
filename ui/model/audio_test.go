package model

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
)

func newEQTestModel(custom [eqBandCount]float64, saver ConfigSaver) Model {
	player := &playbackFakeEngine{eqBands: custom}
	m := New(player, playlist.New(), nil, "", nil, nil, nil, nil, nil, saver)
	m.layout.tier = layoutFull
	m.focus = focusEQ
	return m
}

func TestCycleEQPresetReturnsToCustomCurve(t *testing.T) {
	custom := [eqBandCount]float64{6, 4, 2, 0, -2, 1, 3, 5, 4, 2}
	m := newEQTestModel(custom, &recordingSaver{})

	for range len(eqPresets) + 1 {
		m.handleKey(tea.KeyPressMsg{Text: "e"})
	}

	if got := m.EQPresetName(); got != "Custom" {
		t.Fatalf("EQ preset = %q, want Custom", got)
	}
	if got := m.player.EQBands(); got != custom {
		t.Fatalf("EQ bands = %v, want custom curve %v", got, custom)
	}
}

func TestAltECyclesEQPresetsBackward(t *testing.T) {
	custom := [eqBandCount]float64{6, 4, 2, 0, -2, 1, 3, 5, 4, 2}
	tests := []struct {
		name      string
		start     int
		wantIndex int
		wantBands [eqBandCount]float64
	}{
		{name: "previous built-in", start: 1, wantIndex: 0, wantBands: eqPresets[0].Bands},
		{name: "first preset returns to custom", start: 0, wantIndex: -1, wantBands: custom},
		{name: "custom wraps to final preset", start: -1, wantIndex: len(eqPresets) - 1, wantBands: eqPresets[len(eqPresets)-1].Bands},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newEQTestModel(custom, &recordingSaver{})
			m.eqPresetIdx = tt.start
			if tt.start >= 0 {
				m.applyEQPreset()
			}

			m.handleKey(tea.KeyPressMsg{Code: 'e', Mod: tea.ModAlt})

			if m.eqPresetIdx != tt.wantIndex {
				t.Fatalf("EQ preset index = %d, want %d", m.eqPresetIdx, tt.wantIndex)
			}
			if got := m.player.EQBands(); got != tt.wantBands {
				t.Fatalf("EQ bands = %v, want %v", got, tt.wantBands)
			}
		})
	}
}

func TestAltESchedulesEQSave(t *testing.T) {
	m := newEQTestModel([eqBandCount]float64{}, &recordingSaver{})
	m.eqPresetIdx = 1
	m.applyEQPreset()

	m.handleKey(tea.KeyPressMsg{Code: 'e', Mod: tea.ModAlt})

	if got := m.eqPresetIdx; got != 0 {
		t.Fatalf("EQ preset index = %d, want 0", got)
	}
	if got := m.eqSaveAfter; got != eqSaveDebounce {
		t.Fatalf("EQ save delay = %s, want %s", got, eqSaveDebounce)
	}
}

func TestBuiltInPresetSavePreservesCustomCurve(t *testing.T) {
	custom := [eqBandCount]float64{6, 4, 2, 0, -2, 1, 3, 5, 4, 2}
	saver := &recordingSaver{}
	m := newEQTestModel(custom, saver)

	m.handleKey(tea.KeyPressMsg{Text: "e"})
	m.saveEQ()

	if got := saver.saved["eq_preset"]; got != `"Flat"` {
		t.Fatalf("saved eq_preset = %q, want %q", got, `"Flat"`)
	}
	if got := saver.saved["eq"]; got != "[6, 4, 2, 0, -2, 1, 3, 5, 4, 2]" {
		t.Fatalf("saved eq = %q, want custom curve %v", got, custom)
	}
}

func TestLoadedCustomCurveSurvivesActiveBuiltInPreset(t *testing.T) {
	custom := [eqBandCount]float64{6, 4, 2, 0, -2, 1, 3, 5, 4, 2}
	m := newEQTestModel(eqPresets[0].Bands, &recordingSaver{})
	m.RestoreEQ("Flat", custom)

	m.SetEQPreset("Custom", nil)

	if got := m.player.EQBands(); got != custom {
		t.Fatalf("EQ bands = %v, want loaded custom curve %v", got, custom)
	}
}

func TestBandChangeReplacesCustomCurve(t *testing.T) {
	m := newEQTestModel([eqBandCount]float64{}, &recordingSaver{})
	m.SetEQPreset("Flat", nil)
	want := eqPresets[0].Bands
	want[2] = 5

	m.setCustomEQBand(2, 5)
	m.SetEQPreset("Rock", nil)
	m.SetEQPreset("Custom", nil)

	if got := m.player.EQBands(); got != want {
		t.Fatalf("EQ bands = %v, want updated custom curve %v", got, want)
	}
}

// The start applies the preset name and the curve of the config. A curve that
// a plugin saved under its own name must keep its bands.
func TestRestoreEQ(t *testing.T) {
	flat, custom := [eqBandCount]float64{}, [eqBandCount]float64{6, 5, 4, 3, 2, 1, 0, -1, -2, -3}
	for _, tt := range []struct {
		name, preset string
		custom       [eqBandCount]float64
		wantName     string
		wantBands    [eqBandCount]float64
	}{
		{"new install", "", flat, "Flat", flat},
		{"curve without a name", "", custom, "Custom", custom},
		{"custom curve", "Custom", custom, "Custom", custom},
		{"built-in preset", "rock", custom, "Rock", eqPresets[1].Bands},
		{"curve of a plugin", "Studio", custom, "Studio", custom},
	} {
		t.Run(tt.name, func(t *testing.T) {
			saver := &recordingSaver{}
			m := newEQTestModel(flat, saver)
			m.RestoreEQ(tt.preset, tt.custom)
			if name, bands := m.EQPresetName(), m.player.EQBands(); name != tt.wantName || bands != tt.wantBands {
				t.Fatalf("EQ = %s %v, want %s %v", name, bands, tt.wantName, tt.wantBands)
			}
			if m.eqCustomBands != tt.custom {
				t.Fatalf("Custom curve = %v, want %v", m.eqCustomBands, tt.custom)
			}
		})
	}
}

// A band key on a preset replaces the curve that the user made by hand. The
// message must say so, and Ctrl+Z must bring the curve back.
func TestUndoBringsTheCustomCurveBack(t *testing.T) {
	custom := [eqBandCount]float64{6, 4, 2, 0, -2, 1, 3, 5, 4, 2}
	saver := &recordingSaver{}
	m := newEQTestModel(custom, saver)
	m.RestoreEQ("Rock", custom)

	for range 3 {
		m.handleKey(tea.KeyPressMsg{Code: tea.KeyUp})
	}
	if want := "Ctrl+Z to undo. Rock replaced your Custom EQ curve."; m.status.text != want {
		t.Fatalf("status = %q, want %q", m.status.text, want)
	}
	if m.EQPresetName() != "Custom" || m.eqCustomBands == custom {
		t.Fatalf("EQ = %s %v, want the changed preset as Custom", m.EQPresetName(), m.eqCustomBands)
	}

	m.handleKey(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	m.saveEQ()
	if m.EQPresetName() != "Rock" || m.player.EQBands() != eqPresets[1].Bands {
		t.Fatalf("EQ after the undo = %s %v, want Rock", m.EQPresetName(), m.player.EQBands())
	}
	if got := saver.saved["eq"]; got != "[6, 4, 2, 0, -2, 1, 3, 5, 4, 2]" {
		t.Fatalf("saved eq = %s, want the curve of the user", got)
	}
}

// Without a curve that the user can lose, a band key needs no undo.
func TestBandKeyWithoutACustomCurveHasNoUndo(t *testing.T) {
	m := newEQTestModel([eqBandCount]float64{}, &recordingSaver{})
	m.RestoreEQ("Rock", [eqBandCount]float64{})
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.eqUndo != nil || m.status.text != "" {
		t.Fatalf("undo %v and status %q, want none", m.eqUndo, m.status.text)
	}
}

// Ctrl+Z undoes a queue edit again when the EQ loses the focus, so the hint
// for the EQ curve must go.
func TestEQUndoHintEndsWithTheFocus(t *testing.T) {
	custom := [eqBandCount]float64{6, 4, 2, 0, -2, 1, 3, 5, 4, 2}
	m := newEQTestModel(custom, &recordingSaver{})
	m.RestoreEQ("Rock", custom)
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	m = next.(Model)
	if !strings.HasPrefix(m.status.text, undoKeyHint) {
		t.Fatalf("status = %q, want the undo hint", m.status.text)
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = next.(Model)
	if want := "Rock replaced your Custom EQ curve."; m.focus == focusEQ || m.status.text != want {
		t.Fatalf("status = %q with the focus on %s, want %q", m.status.text, m.focus.label(), want)
	}
}
