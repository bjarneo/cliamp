package model

import (
	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/ui"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestHandleSpeedKeyUsesArrowKeysWhenSpeedFocused(t *testing.T) {
	p := &playbackFakeEngine{}
	m := Model{
		player:      p,
		configSaver: config.SaveFunc{},
		focus:       focusSpeed,
	}

	if cmd := m.handleKey(tea.KeyPressMsg{Code: tea.KeyRight}); cmd != nil {
		t.Fatalf("handleKey(right) cmd = %v, want nil", cmd)
	}
	if got := p.Speed(); got != 1.25 {
		t.Fatalf("speed after right = %.2f, want 1.25", got)
	}
	if got := m.speedSaveAfter; got != speedSaveDebounce {
		t.Fatalf("speedSaveAfter after right = %v, want %v", got, speedSaveDebounce)
	}

	if cmd := m.handleKey(tea.KeyPressMsg{Code: tea.KeyLeft}); cmd != nil {
		t.Fatalf("handleKey(left) cmd = %v, want nil", cmd)
	}
	if got := p.Speed(); got != 1.0 {
		t.Fatalf("speed after left = %.2f, want 1.00", got)
	}
	if got := m.speedSaveAfter; got != speedSaveDebounce {
		t.Fatalf("speedSaveAfter after left = %v, want %v", got, speedSaveDebounce)
	}
}

func TestTickPendingSpeedSaveUsesElapsedTime(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", home)

	m := Model{player: &playbackFakeEngine{}, configSaver: config.SaveFunc{}}
	m.changeSpeed(0.5)

	configPath := filepath.Join(home, ".config", "cliamp", "config.toml")
	for i := range 4 {
		m.tickPendingSpeedSave(ui.TickSlow)
		if _, err := os.Stat(configPath); !os.IsNotExist(err) {
			t.Fatalf("config created after %d slow ticks, want no save before %v", i+1, speedSaveDebounce)
		}
	}

	m.tickPendingSpeedSave(ui.TickSlow)

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", configPath, err)
	}
	if got := string(data); !strings.Contains(got, "speed = 1.50") {
		t.Fatalf("config contents = %q, want speed = 1.50", got)
	}
	if got := m.speedSaveAfter; got != 0 {
		t.Fatalf("speedSaveAfter after save = %v, want 0", got)
	}
}

func TestFlushPendingSpeedSavePersistsImmediately(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", home)

	m := Model{player: &playbackFakeEngine{}, configSaver: config.SaveFunc{}}
	m.changeSpeed(0.25)
	m.flushPendingSpeedSave()

	configPath := filepath.Join(home, ".config", "cliamp", "config.toml")
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", configPath, err)
	}
	if got := string(data); !strings.Contains(got, "speed = 1.25") {
		t.Fatalf("config contents = %q, want speed = 1.25", got)
	}
	if got := m.speedSaveAfter; got != 0 {
		t.Fatalf("speedSaveAfter after flush = %v, want 0", got)
	}
}

// A track that plays only at 1.0x shows that speed. A new speed is then for
// the other tracks, so cliamp saves it and tells the user.
func TestSpeedDuringRealTimeTrack(t *testing.T) {
	p := &playbackFakeEngine{playing: true}
	saver := &recordingSaver{}
	m := newColumnTestModel(100, 30)
	m.player, m.configSaver, m.caches = p, saver, &renderCaches{}
	if m.setSpeed(1.5); m.status.text != "" {
		t.Errorf("status of a normal track = %q, want none", m.status.text)
	}
	p.realTime = true
	m.changeSpeed(0.25)
	m.flushPendingSpeedSave()
	if got := saver.saved["speed"]; got != "1.75" {
		t.Errorf("saved speed = %q, want 1.75", got)
	}
	if want := "This track plays only at 1.0x. Speed for other tracks: 1.75x"; m.status.text != want {
		t.Errorf("status = %q, want %q", m.status.text, want)
	}
	if _, state := m.playbackState(); state.Speed != 1 {
		t.Errorf("speed for the media controls = %v, want 1", state.Speed)
	}
	for _, realTime := range []bool{true, false} {
		p.realTime = realTime
		want := map[bool]string{true: "SPD   1.0x", false: "SPD   1.75x"}[realTime]
		if got := ansi.Strip(m.renderSettingsBuiltin(settingsPaneMaxRows)); !strings.Contains(got, want) {
			t.Errorf("settings with realTime %v miss %q:\n%s", realTime, want, got)
		}
	}
}
