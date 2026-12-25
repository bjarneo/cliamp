package model

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// TestHideHelpBarReleasesFixedRow checks that hiding the hint bar hands its row
// back to the body on every tier that draws it. bodyRows is asserted in
// TestToggleHelpBar, where the terminal is large enough that the row is not
// clamped by the one-row floor.
func TestHideHelpBarReleasesFixedRow(t *testing.T) {
	tests := []struct {
		name   string
		width  int
		height int
	}{
		{name: "minimal", width: 40, height: 10},
		{name: "compact", width: 56, height: 16},
		{name: "full", width: 80, height: 24},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shown := newLayoutTestModel(tt.width, tt.height)
			hidden := newLayoutTestModel(tt.width, tt.height)
			hidden.SetHideHelpBar(true)

			if got, want := hidden.layout.fixedRows, shown.layout.fixedRows-1; got != want {
				t.Fatalf("fixed rows with hidden hint bar = %d, want %d", got, want)
			}
			if hidden.layout.bodyRows < shown.layout.bodyRows {
				t.Fatalf("body rows shrank from %d to %d", shown.layout.bodyRows, hidden.layout.bodyRows)
			}
		})
	}
}

// TestHideHelpBarLeavesSimplifiedLayoutAlone checks that the simplified view,
// which never draws the hint bar, keeps its row budget when the option is set.
func TestHideHelpBarLeavesSimplifiedLayoutAlone(t *testing.T) {
	shown := newLayoutTestModel(80, 24)
	shown.simplified = true
	shown.recomputeLayout()

	hidden := newLayoutTestModel(80, 24)
	hidden.simplified = true
	hidden.SetHideHelpBar(true)

	if got, want := hidden.layout.fixedRows, shown.layout.fixedRows; got != want {
		t.Fatalf("simplified fixed rows = %d, want %d", got, want)
	}
}

// TestHideHelpBarOmitsHelpSection checks that the hint bar is absent from the
// rendered sections, rather than rendered as a blank row.
func TestHideHelpBarOmitsHelpSection(t *testing.T) {
	shown := newLayoutTestModel(80, 24)
	hidden := newLayoutTestModel(80, 24)
	hidden.SetHideHelpBar(true)

	help := shown.renderHelp()
	if help == "" {
		t.Fatal("expected the test model to render a hint bar")
	}

	for _, section := range hidden.mainSections("", false, false) {
		if section == help {
			t.Fatal("hint bar rendered while hide_help_bar is set")
		}
	}

	shownSections := shown.mainSections("", false, false)
	hiddenSections := hidden.mainSections("", false, false)
	if got, want := len(hiddenSections), len(shownSections)-1; got != want {
		t.Fatalf("sections with hidden hint bar = %d, want %d", got, want)
	}
}

// TestCtrlGTogglesHelpBar checks that Ctrl+G reaches the toggle through the
// main key path, not just through the helper.
func TestCtrlGTogglesHelpBar(t *testing.T) {
	m := newLayoutTestModel(80, 24)
	m.handleKey(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	if !m.hideHelpBar {
		t.Fatal("ctrl+g did not hide the hint bar")
	}
	m.handleKey(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	if m.hideHelpBar {
		t.Fatal("ctrl+g did not restore the hint bar")
	}
}

// TestToggleHelpBar checks that toggling restores both the hint bar and the
// row it borrowed from the body.
func TestToggleHelpBar(t *testing.T) {
	m := newLayoutTestModel(80, 24)
	rows := m.layout.bodyRows

	m.toggleHelpBar()
	if !m.hideHelpBar {
		t.Fatal("toggle did not hide the hint bar")
	}
	if m.layout.bodyRows != rows+1 {
		t.Fatalf("body rows after hiding = %d, want %d", m.layout.bodyRows, rows+1)
	}

	m.toggleHelpBar()
	if m.hideHelpBar {
		t.Fatal("toggle did not restore the hint bar")
	}
	if m.layout.bodyRows != rows {
		t.Fatalf("body rows after restoring = %d, want %d", m.layout.bodyRows, rows)
	}
}

// TestToggleHelpBarPersists checks that the runtime toggle writes the choice to
// the config, so the hint bar comes back the way it was left.
func TestToggleHelpBarPersists(t *testing.T) {
	saver := &recordingSaver{}
	m := newColumnTestModel(80, 24)
	m.configSaver = saver

	m.toggleHelpBar()
	if got := saver.saved["hide_help_bar"]; got != "true" {
		t.Fatalf("saved hide_help_bar = %q, want %q", got, "true")
	}

	m.toggleHelpBar()
	if got := saver.saved["hide_help_bar"]; got != "false" {
		t.Fatalf("saved hide_help_bar = %q, want %q", got, "false")
	}
}

// TestHintBarFollowsFocusOnEveryTier checks that the hint bar shows the keys
// of what owns them on each tier that draws it. On the minimal tier the
// provider list owns the keys after Esc, so the bar shows the provider hints.
func TestHintBarFollowsFocusOnEveryTier(t *testing.T) {
	tiers := []struct {
		name          string
		width, height int
	}{
		{"minimal", 40, 10},
		{"compact", 56, 16},
		{"full", 80, 24},
	}
	focuses := []struct {
		name       string
		focus      focusArea
		provSearch bool
		want       commandMode
	}{
		{"playlist", focusPlaylist, false, commandModeMain},
		{"provider", focusProvider, false, commandModeProvider},
		{"provider filter", focusProvider, true, commandModeProviderSearch},
	}
	for _, tier := range tiers {
		for _, tc := range focuses {
			t.Run(tier.name+" "+tc.name, func(t *testing.T) {
				m := newLayoutTestModel(tier.width, tier.height)
				m.provider = &readOnlyGenreProvider{}
				m.focus = tc.focus
				m.provSearch.active = tc.provSearch
				want := m.commandHelp(tc.want)
				if tc.want != commandModeMain && want == m.commandHelp(commandModeMain) {
					t.Fatalf("the %s hints equal the main hints, so the test proves nothing", tc.name)
				}
				if !slices.Contains(m.mainSections("", false, false), want) {
					t.Errorf("hint bar does not show the %s hints %q", tc.name, want)
				}
			})
		}
	}
}

// TestHelpBarNamesRadioDirectory checks that the hint bar names R while the
// cliamp radio view is active, so a user who opens on the channels can find
// the Radio Browser directory. The Radio provider is the directory, so it
// names the toggle back to the previous source instead.
func TestHelpBarNamesRadioDirectory(t *testing.T) {
	cliampRadio := provider.Entry{Key: "cliamp", Name: "cliamp radio", Provider: commandsTestProvider{name: "cliamp radio"}}
	radio := provider.Entry{Key: "radio", Name: "Radio", Provider: commandsTestProvider{name: "Radio"}}
	tests := []struct {
		name     string
		entries  []provider.Entry
		provider string
		mode     commandMode
		want     bool
	}{
		{name: "cliamp radio playlist", entries: []provider.Entry{cliampRadio, radio}, provider: "cliamp", mode: commandModeMain, want: true},
		{name: "cliamp radio pane", entries: []provider.Entry{cliampRadio, radio}, provider: "cliamp", mode: commandModeProvider, want: true},
		{name: "radio playlist", entries: []provider.Entry{cliampRadio, radio}, provider: "radio", mode: commandModeMain},
		{name: "radio pane", entries: []provider.Entry{cliampRadio, radio}, provider: "radio", mode: commandModeProvider},
		{name: "no radio provider", entries: []provider.Entry{cliampRadio}, provider: "cliamp", mode: commandModeMain},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
			m := New(&playbackFakeEngine{}, playlist.New(), tt.entries, tt.provider, nil, nil, nil, nil, nil, nil)
			help := stripAnsi(m.buildCommandHelp(tt.mode, 400))
			if got := strings.Contains(help, "R Radio directory"); got != tt.want {
				t.Fatalf("R Radio directory in %q = %v, want %v", help, got, tt.want)
			}
		})
	}
}

// TestHelpBarNamesRadioToggle checks the R hint while Radio is open from
// cliamp radio: it names the previous source, and the keymap follows.
func TestHelpBarNamesRadioToggle(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	cliampRadio := provider.Entry{Key: "cliamp", Name: "cliamp radio", Provider: commandsTestProvider{name: "cliamp radio"}}
	radio := provider.Entry{Key: "radio", Name: "Radio", Provider: commandsTestProvider{name: "Radio"}}
	m := New(&playbackFakeEngine{}, playlist.New(), []provider.Entry{cliampRadio, radio}, "cliamp", nil, nil, nil, nil, nil, nil)

	m.switchToProvider("radio")

	help := stripAnsi(m.buildCommandHelp(commandModeMain, 400))
	if !strings.Contains(help, "R Previous source") {
		t.Fatalf("help = %q, want R Previous source", help)
	}
	if strings.Contains(help, "R Radio directory") {
		t.Fatalf("help = %q, still names the directory on Radio", help)
	}
	cmd, ok := m.findCommand(commandModeMain, "R")
	if !ok {
		t.Fatal("keymap has no R command")
	}
	if got := cmd.label(&m); got != "Previous source" {
		t.Fatalf("keymap label = %q, want Previous source", got)
	}
}
