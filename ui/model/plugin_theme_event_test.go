package model

import (
	"testing"
	"time"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/theme"
)

func TestThemeEventData(t *testing.T) {
	th := theme.Theme{Name: "N", BG: "#000001", Accent: "#000002", BrightFG: "#000003", FG: "#000004", Green: "#000005", Yellow: "#000006", Red: "#000007"}
	got := themeEventData(th)
	want := map[string]any{"Name": "N", "BG": "#000001", "Accent": "#000002", "BrightFG": "#000003", "FG": "#000004", "Green": "#000005", "Yellow": "#000006", "Red": "#000007"}
	if len(got) != len(want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
}

// Each case runs a list of steps. After the steps, the plugin must have got
// the listed reports, in order.
func TestThemeChangeEvent(t *testing.T) {
	// The picker loads the themes from disk, so the test uses the same list.
	// An empty config directory keeps the user themes of the developer out.
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	themes := theme.LoadAll()
	if len(themes) < 2 {
		t.Fatalf("got %d themes, want at least 2", len(themes))
	}
	one, two := themes[0], themes[1]
	report := func(th theme.Theme) string { return th.Name + "|" + th.BG + "|" + th.Accent }
	type step func(m *Model)
	pick := func(raw int) step { // raw index in the picker list, 0 is Default
		return func(m *Model) {
			m.themePicker.cursor = raw
			m.themePickerApply()
		}
	}
	open := func(m *Model) { m.openThemePicker() }
	closeSelect := func(m *Model) { m.themePickerSelect() }
	cancel := func(m *Model) { m.themePickerCancel() }
	emit := func(m *Model) { m.emitPluginEvents() }

	// Raw picker index 1 is one, and 2 is two. The start theme is one.
	tests := []struct {
		name  string
		steps []step
		want  []string
	}{
		{"picker select sends one event", []step{open, emit, pick(1), emit, pick(2), emit, closeSelect, emit, emit}, []string{report(two)}},
		{"preview sends none", []step{open, emit, pick(2), emit, pick(1), emit}, nil},
		{"cancel sends none", []step{open, emit, pick(2), emit, cancel, emit}, nil},
		{"select of the active theme sends none", []step{open, emit, closeSelect, emit}, nil},
		{"ipc theme.set sends one event", []step{func(m *Model) { m.SetTheme(two.Name) }, emit, emit}, []string{report(two)}},
		{"set of the active theme sends none", []step{func(m *Model) { m.SetTheme(one.Name) }, emit}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mgr, reports, _ := newReportTestPlugin(t, plugin.EventThemeChange, "theme")
			engine := &playbackFakeEngine{}
			m := newPluginStateModel(engine, playlist.Track{Title: "A", Path: "a.mp3"})
			m.pluginMgr = mgr
			m.ensureRuntime().pluginEmit = &pluginEmitState{}
			m.themes = themes
			m.SetTheme(one.Name)
			m.emitPluginEvents() // the first call snapshots
			for _, s := range tt.steps {
				s(&m)
			}
			for _, w := range tt.want {
				select {
				case got := <-reports:
					if got != w {
						t.Fatalf("report = %q, want %q", got, w)
					}
				case <-time.After(3 * time.Second):
					t.Fatalf("no report, want %q", w)
				}
			}
			select {
			case got := <-reports:
				t.Fatalf("extra report %q", got)
			case <-time.After(300 * time.Millisecond):
			}
		})
	}
}
