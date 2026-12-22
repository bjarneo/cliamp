package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/internal/ytdlbin"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
)

func TestFieldEditorEditing(t *testing.T) {
	var ed fieldEditor
	plain := fieldSpec{key: "url"}
	val := "https://exmaple.com"

	// Move cursor left and fix typo in the middle.
	ed.begin(plain.key, val)
	for range 8 { // before "aple.com" -> after "exm"
		ed.applyKey(plain, &val, nil, keyPress(tea.KeyLeft, ""))
	}
	// Delete 'a' after cursor, insert 'a' before 'm'? Just test left/right/delete/insert cleanly.
	val = "helo"
	ed.reset()
	ed.begin(plain.key, val)
	ed.applyKey(plain, &val, nil, keyPress(tea.KeyLeft, "")) // hel|o
	ed.applyKey(plain, &val, nil, keyPress('l', "l"))        // hell|o
	if val != "hello" {
		t.Fatalf("mid-string insert = %q, want hello", val)
	}

	ed.applyKey(plain, &val, nil, keyPress(tea.KeyHome, "")) // |hello
	ed.applyKey(plain, &val, nil, keyPress(tea.KeyDelete, ""))
	if val != "ello" {
		t.Fatalf("home+delete = %q, want ello", val)
	}

	ed.applyKey(plain, &val, nil, keyPress(tea.KeyEnd, ""))
	ed.insertPaste(plain, &val, nil, " world\n")
	if val != "ello world" {
		t.Fatalf("end+paste = %q, want %q", val, "ello world")
	}

	// ctrl+w removes the previous word.
	ed.applyKey(plain, &val, nil, tea.KeyPressMsg(tea.Key{Code: 'w', Mod: tea.ModCtrl}))
	if val != "ello " {
		t.Fatalf("ctrl+w = %q, want %q", val, "ello ")
	}

	// ctrl+u clears to start of line.
	ed.applyKey(plain, &val, nil, tea.KeyPressMsg(tea.Key{Code: 'u', Mod: tea.ModCtrl}))
	if val != "" {
		t.Fatalf("ctrl+u = %q, want empty", val)
	}
}

func TestFieldEditorPrefilledSecretReplacedOnFirstEdit(t *testing.T) {
	var ed fieldEditor
	secret := fieldSpec{key: "password", secret: true}
	prefilled := map[string]string{"password": "saved-secret"}
	val := "saved-secret"

	ed.applyKey(secret, &val, prefilled, keyPress('a', "a"))
	if val != "a" {
		t.Fatalf("first keystroke = %q, want %q", val, "a")
	}
	ed.applyKey(secret, &val, prefilled, keyPress('b', "b"))
	if val != "ab" {
		t.Fatalf("second keystroke = %q, want %q", val, "ab")
	}

	// Backspace on untouched prefilled secret clears it completely.
	val = "saved-secret"
	ed.reset()
	ed.applyKey(secret, &val, prefilled, keyPress(tea.KeyBackspace, ""))
	if val != "" {
		t.Fatalf("backspace on untouched secret = %q, want empty", val)
	}
}

func TestPrefillPreservesEnvRefsAndSelectsPicker(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	t.Setenv("CLIAMP_TEST_JF_PASS", "real-password")

	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgText := strings.Join([]string{
		`[navidrome]`,
		`url = "https://music.example.com"`,
		`user = "alice"`,
		`password = "$CLIAMP_TEST_JF_PASS"`,
		``,
		`[jellyfin]`,
		`url = "https://jf.example.com"`,
		`user = "bob"`,
		`password = "${CLIAMP_TEST_JF_PASS}"`,
		``,
		`[spotify]`,
		`bitrate = 160`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(cfgText), 0o600); err != nil {
		t.Fatal(err)
	}

	m := newSetupModel()

	// Navidrome keeps $ENV ref verbatim.
	m.menuCursor = menuIndexForSection(t, m, "navidrome")
	m.handleKey(keyPress(tea.KeyEnter, ""))
	if m.values["url"] != "https://music.example.com" || m.values["password"] != "$CLIAMP_TEST_JF_PASS" {
		t.Fatalf("navidrome prefill = %v", m.values)
	}
	// Untouched form Esc returns straight to menu without asking to save.
	m.handleKey(keyPress(tea.KeyEscape, ""))
	if m.stage != stageMenu {
		t.Fatalf("stage = %v, want stageMenu", m.stage)
	}

	// Jellyfin preselects password option (index 1) and keeps ${ENV}.
	m.menuCursor = menuIndexForSection(t, m, "jellyfin")
	m.handleKey(keyPress(tea.KeyEnter, ""))
	if m.stage != stagePicker || m.pickerCursor != 1 {
		t.Fatalf("jellyfin stage=%v pickerCursor=%d, want stagePicker / 1", m.stage, m.pickerCursor)
	}
	if m.values["password"] != "${CLIAMP_TEST_JF_PASS}" {
		t.Fatalf("jellyfin password prefill = %q", m.values["password"])
	}

	// Spotify selects the shared client ID when no custom ID is set.
	m.stage = stageMenu
	m.menuCursor = menuIndexForSection(t, m, "spotify")
	m.handleKey(keyPress(tea.KeyEnter, ""))
	if m.stage != stagePicker || m.pickerOpts[m.pickerCursor].value != "default" || m.values["bitrate"] != "160" {
		t.Fatalf("Spotify picker = %d, bitrate = %q", m.pickerCursor, m.values["bitrate"])
	}
}

func TestValidationFailureEditAndRetryAndCancel(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	m := newSetupModel()
	m.menuCursor = menuIndexForSection(t, m, "navidrome")
	m.handleKey(keyPress(tea.KeyEnter, ""))

	calls := 0
	m.provs[m.pidx].validate = func(v map[string]string) error {
		calls++
		return errors.New("connection refused")
	}
	m.values["url"] = "https://music.example.com"
	m.values["user"] = "alice"
	m.values["password"] = "wrong"

	// Submit starts validation.
	_, cmd := m.submitForm()
	if m.stage != stageValidating || cmd == nil {
		t.Fatalf("stage = %v cmd=%v, want stageValidating/non-nil", m.stage, cmd != nil)
	}
	gen1 := m.validateGen

	// Pressing Esc cancels validation and ignores the stale result.
	m.handleKey(keyPress(tea.KeyEscape, ""))
	if m.stage != stageForm {
		t.Fatalf("after esc stage = %v, want stageForm", m.stage)
	}
	m.Update(validateDoneMsg{gen: gen1, err: errors.New("stale")})
	if m.stage != stageForm {
		t.Fatalf("stale validateDoneMsg changed stage to %v", m.stage)
	}

	// Resubmit and let failure arrive.
	_, cmd = m.submitForm()
	for _, c := range cmd().(tea.BatchMsg) {
		if msg, ok := c().(validateDoneMsg); ok {
			m.Update(msg)
		}
	}
	if m.stage != stageResult || !m.awaitingSave {
		t.Fatalf("stage=%v awaitingSave=%v, want stageResult/true", m.stage, m.awaitingSave)
	}

	// Pressing 'e' returns to the form with typed values intact.
	m.handleKey(keyPress('e', "e"))
	if m.stage != stageForm || m.values["url"] != "https://music.example.com" {
		t.Fatalf("after edit stage=%v url=%q", m.stage, m.values["url"])
	}

	// Fail again, then press 'r' to retry.
	m.onValidateDone(errors.New("temporary"))
	beforeCalls := calls
	_, retryCmd := m.handleKey(keyPress('r', "r"))
	if m.stage != stageValidating || retryCmd == nil {
		t.Fatalf("retry stage=%v cmd=%v, want stageValidating/non-nil", m.stage, retryCmd != nil)
	}
	for _, c := range retryCmd().(tea.BatchMsg) {
		if msg, ok := c().(validateDoneMsg); ok {
			m.Update(msg)
		}
	}
	if calls != beforeCalls+1 {
		t.Fatalf("calls = %d, want %d", calls, beforeCalls+1)
	}
}

func TestMenuFilterAndDefaultAndDisable(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	saveSetup(t, "spotify", map[string]string{keySpotifyMode: "default", "bitrate": "320"})

	m := newSetupModel()
	if m.configuredProviderCount() != 1 {
		t.Fatalf("configuredProviderCount = %d, want 1", m.configuredProviderCount())
	}

	// Filter for "spot" narrows menu to Spotify.
	m.handleKey(keyPress('/', "/"))
	for _, r := range "spot" {
		m.handleKey(keyPress(r, string(r)))
	}
	vis := m.visibleMenuEntries()
	if len(vis) != 1 || vis[0].id != "spotify" {
		t.Fatalf("filtered entries = %+v, want only spotify", vis)
	}

	// Exit filter and select Spotify in full menu.
	m.handleKey(keyPress(tea.KeyEscape, ""))
	m.menuCursor = menuIndexForSection(t, m, "spotify")

	// Press 'd' to set Spotify as default startup provider.
	m.handleKey(keyPress('d', "d"))
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "spotify" {
		t.Fatalf("cfg.Provider = %q, want spotify", cfg.Provider)
	}

	// Press 'x' then 'y' to disable Spotify while keeping its bitrate.
	m.handleKey(keyPress('x', "x"))
	if m.stage != stageDisableConfirm {
		t.Fatalf("stage = %v, want stageDisableConfirm", m.stage)
	}
	m.handleKey(keyPress('y', "y"))
	if m.stage != stageMenu {
		t.Fatalf("stage = %v, want stageMenu", m.stage)
	}
	cfg, err = config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Spotify.IsSet() {
		t.Fatal("Spotify should be disabled after pressing x -> y")
	}
	if cfg.Spotify.Bitrate != 320 {
		t.Fatalf("Spotify.Bitrate = %d, want 320 preserved", cfg.Spotify.Bitrate)
	}
}

func TestAppearanceLivePreviewCancelAndSave(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	m := newSetupModel()
	if !m.activeTheme.IsDefault() {
		t.Fatalf("initial theme = %q, want default", m.activeTheme.Name)
	}

	// Open Appearance (entry 0).
	m.menuCursor = 0
	m.handleKey(keyPress(tea.KeyEnter, ""))
	if m.stage != stageAppearance {
		t.Fatalf("stage = %v, want stageAppearance", m.stage)
	}

	// Move down to preview a built-in theme.
	m.handleKey(keyPress(tea.KeyDown, ""))
	previewed := m.activeTheme.Name
	if m.activeTheme.IsDefault() {
		t.Fatal("moving down should preview a non-default theme live")
	}

	// Esc reverts back to original default theme.
	m.handleKey(keyPress(tea.KeyEscape, ""))
	if m.stage != stageMenu || !m.activeTheme.IsDefault() {
		t.Fatalf("after esc: stage=%v theme=%q, want stageMenu/default", m.stage, m.activeTheme.Name)
	}

	// Reopen, pick theme + switch to Visualizer tab + pick second mode + Enter to save.
	m.handleKey(keyPress(tea.KeyEnter, ""))
	m.handleKey(keyPress(tea.KeyDown, ""))
	m.handleKey(keyPress(tea.KeyTab, ""))
	m.handleKey(keyPress(tea.KeyDown, ""))
	wantVis := m.appearance.selectedVis()
	m.handleKey(keyPress(tea.KeyEnter, ""))

	if m.stage != stageMenu {
		t.Fatalf("after save: stage = %v, want stageMenu", m.stage)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme != previewed {
		t.Fatalf("saved theme = %q, want %q", cfg.Theme, previewed)
	}
	if cfg.Visualizer != wantVis {
		t.Fatalf("saved visualizer = %q, want %q", cfg.Visualizer, wantVis)
	}
}

func TestStartupAndFoldersSave(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	m := newSetupModel()
	if err := m.openTarget("startup"); err != nil {
		t.Fatal(err)
	}
	if m.stage != stageStartup {
		t.Fatalf("stage = %v, want stageStartup", m.stage)
	}

	// Cycle startup provider to "radio".
	m.handleKey(keyPress(tea.KeyRight, ""))
	m.startup.initialDir = "~/Music"
	m.startup.downloadsDir = "~/Music/saved"
	m.startup.podcastCtry = "NO"

	// Save with ctrl+s.
	m.handleKey(tea.KeyPressMsg(tea.Key{Code: 's', Mod: tea.ModCtrl}))
	if m.stage != stageMenu {
		t.Fatalf("stage = %v, err = %v", m.stage, m.startup.err)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "radio" || cfg.InitialDirectory != "~/Music" || cfg.Downloads.Directory != "~/Music/saved" || cfg.Podcast.Country != "no" {
		t.Fatalf("saved startup cfg = provider:%q init:%q dl:%q pod:%q",
			cfg.Provider, cfg.InitialDirectory, cfg.Downloads.Directory, cfg.Podcast.Country)
	}
}

// Esc asks before it drops a typed value in Startup & Folders and in System &
// Tools, as the provider forms do.
func TestEscapeInGeneralScreensAsksToSave(t *testing.T) {
	esc, right := keyPress(tea.KeyEscape, ""), keyPress(tea.KeyRight, "")
	yes, no := keyPress('y', "y"), keyPress('n', "n")
	for _, tt := range []struct {
		name   string
		target string
		edit   func(m *setupModel)
		wrong  func(m *setupModel) // a value that does not save
		screen stage
		title  string
		want   string // the line that the save writes
	}{
		{"startup source", "startup", func(m *setupModel) { m.handleKey(right) }, func(m *setupModel) { m.startup.podcastCtry = "xyz" }, stageStartup, "Startup & Folders", `provider = "radio"`},
		{"folder", "startup", func(m *setupModel) { m.startup.cursor = 1; m.handlePaste("/music") }, func(m *setupModel) { m.startup.podcastCtry = "xyz" }, stageStartup, "Startup & Folders", `initial_directory = "/music"`},
		{"yt-dlp", "tools", func(m *setupModel) { m.handlePaste(os.Args[0]) }, func(m *setupModel) { m.toolsView.ytdlpPath = "/no/such/yt-dlp" }, stageTools, "System & Tools", "ytdlp_path = " + config.QuoteString(os.Args[0])},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("CLIAMP_CONFIG_DIR", dir)
			t.Setenv("CLIAMP_YTDLP", "")
			t.Cleanup(func() { ytdlbin.Configure("") })
			open := func() *setupModel {
				t.Helper()
				m := newSetupModel()
				m.w, m.h = 80, 24
				if err := m.openTarget(tt.target); err != nil {
					t.Fatal(err)
				}
				return m
			}
			stageIs := func(m *setupModel, after string, want stage) {
				t.Helper()
				if m.stage != want {
					t.Fatalf("stage after %s = %v, want %v", after, m.stage, want)
				}
			}

			m := open()
			m.handleKey(esc)
			stageIs(m, "Esc without a change", stageMenu)

			m = open()
			tt.edit(m)
			m.handleKey(esc)
			stageIs(m, "Esc", stageConfirm)
			view := ansi.Strip(m.View().Content)
			for _, want := range []string{tt.title + " › Save Changes", "Save the changes to config.toml?"} {
				if !strings.Contains(view, want) {
					t.Errorf("the question lacks %q:\n%s", want, view)
				}
			}
			m.handleKey(esc)
			stageIs(m, "a second Esc", tt.screen)
			m.handleKey(esc)
			m.handleKey(no)
			stageIs(m, "n", stageMenu)
			if _, err := os.Stat(filepath.Join(dir, "config.toml")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("config.toml after n: %v, want no file", err)
			}

			m = open()
			tt.wrong(m)
			m.handleKey(esc)
			m.handleKey(yes)
			stageIs(m, "y with a wrong value", tt.screen)
			if m.startup.err == nil && m.toolsView.err == nil {
				t.Error("no error for the wrong value")
			}

			m = open()
			tt.edit(m)
			m.handleKey(esc)
			m.handleKey(yes)
			stageIs(m, "y", stageMenu)
			data, err := os.ReadFile(filepath.Join(dir, "config.toml"))
			if err != nil || !strings.Contains(string(data), tt.want) {
				t.Errorf("config.toml = %q, %v, want %q", data, err, tt.want)
			}
		})
	}
}

// The form refuses a downloads folder that every save refuses, and it saves
// nothing then.
func TestStartupChecksDownloadsFolder(t *testing.T) {
	absolute := t.TempDir()
	t.Setenv("CLIAMP_TEST_ABSOLUTE", absolute)
	t.Setenv("CLIAMP_TEST_RELATIVE", "Music")
	for _, tt := range []struct {
		dir  string
		want bool // the form saves it
	}{
		{"", true},
		{absolute, true},
		{" ~/Music/saved ", true},
		{"$CLIAMP_TEST_ABSOLUTE", true},
		{"$CLIAMP_TEST_UNSET", true},
		{"Music/saved", false},
		{"~music/saved", false},
		{"$CLIAMP_TEST_RELATIVE", false},
	} {
		t.Run(tt.dir, func(t *testing.T) {
			t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
			m := newSetupModel()
			m.openStartup()
			m.handleKey(keyPress(tea.KeyRight, ""))
			m.startup.downloadsDir = tt.dir
			m.handleKey(tea.KeyPressMsg(tea.Key{Code: 's', Mod: tea.ModCtrl}))

			raw, err := config.LoadRawSection("downloads")
			if err != nil {
				t.Fatal(err)
			}
			if tt.want {
				if m.stage != stageMenu || m.startup.err != nil || raw["directory"] != strings.TrimSpace(tt.dir) {
					t.Fatalf("stage = %v, error %v, saved %q", m.stage, m.startup.err, raw)
				}
				return
			}
			top, err := config.LoadRawSection("")
			if err != nil {
				t.Fatal(err)
			}
			if m.stage != stageStartup || m.startup.err == nil || m.startup.cursor != 2 || len(raw)+len(top) != 0 {
				t.Fatalf("stage = %v, error %v, field %d, saved %q and %q", m.stage, m.startup.err, m.startup.cursor, top, raw)
			}
			if view := m.View().Content; !strings.Contains(ansi.Strip(view), "must be an absolute path") {
				t.Errorf("the form does not show the error:\n%s", ansi.Strip(view))
			}
		})
	}
}

func TestStartupKeepsOnlyInstalledWasmProvider(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	if err := config.SaveString("provider", "example"); err != nil {
		t.Fatal(err)
	}
	m := newSetupModel()
	m.openStartup()
	for _, opt := range m.startup.options {
		if opt.key == "example" {
			t.Fatal("setup offers a missing plugin")
		}
	}
	wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{
		ID: "example", Permissions: []string{"provider"}, Provider: &wasm.Provider{},
	})
	m.openStartup()
	if got := m.startup.options[m.startup.provIdx].key; got != "example" {
		t.Fatalf("startup provider = %q, want example", got)
	}
}

func TestMissingYtdlpHint(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	for _, tc := range []struct {
		name, env, path, source string
	}{
		{"default", "", "", ""},
		{"config", "", filepath.Join(dir, "configured"), "ytdlp_path"},
		{"environment", filepath.Join(dir, "override"), filepath.Join(dir, "configured"), "CLIAMP_YTDLP"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLIAMP_YTDLP", tc.env)
			tools := detectTools(config.Config{YtdlpPath: tc.path})
			if tools.ytdlpFound || tools.ytdlpSource != tc.source {
				t.Fatalf("unexpected yt-dlp status: %+v", tools)
			}
			if tc.source == "" {
				if !strings.Contains(tools.ytdlpHint, "install") {
					t.Errorf("missing install hint: %q", tools.ytdlpHint)
				}
			} else if !strings.Contains(tools.ytdlpHint, tc.source) || !strings.Contains(tools.ytdlpHint, firstSet(tc.env, tc.path)) {
				t.Errorf("hint must identify the selected binary: %q", tools.ytdlpHint)
			}
		})
	}
}

func TestToolsSaveYtdlpPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("executable shell stub")
	}
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(dir, "config"))
	t.Setenv("CLIAMP_YTDLP", "")
	bin := filepath.Join(dir, "custom-yt-dlp")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	m := newSetupModel()
	if err := m.openTarget("tools"); err != nil {
		t.Fatal(err)
	}
	m.toolsView.ytdlpPath = filepath.Join(dir, "missing-bin")
	m.handleKey(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if m.tools.ytdlpFound || m.toolsView.err == nil {
		t.Fatal("the tool check ignored the edited path")
	}
	m.handleKey(keyPress(tea.KeyEnter, ""))
	if m.stage != stageTools || m.toolsView.err == nil {
		t.Fatalf("missing binary should keep user on stageTools with error; stage=%v err=%v", m.stage, m.toolsView.err)
	}

	m.toolsView.ytdlpPath = bin
	m.handleKey(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if !m.tools.ytdlpFound || m.tools.ytdlpPath != bin || m.cfg.YtdlpPath != "" {
		t.Fatal("the tool check must test the draft without a save")
	}
	m.handleKey(keyPress(tea.KeyEnter, ""))
	if m.stage != stageMenu {
		t.Fatalf("stage = %v, err = %v", m.stage, m.toolsView.err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.YtdlpPath != bin {
		t.Fatalf("YtdlpPath = %q, want %q", cfg.YtdlpPath, bin)
	}
}

func TestSetupSearchReturnsToSelectedItem(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	for _, target := range []string{"appearance", "startup", "tools", "spotify"} {
		m := newSetupModel()
		m.canLaunch = true
		m.handleKey(keyPress(tea.KeyEnd, ""))
		m.handleKey(keyPress('/', "/"))
		m.handlePaste(target)
		m.handleKey(keyPress(tea.KeyEnter, ""))
		if m.stage == stageMenu || m.launch {
			t.Fatalf("filter %q did not open a setting", target)
		}
		m.handleKey(keyPress(tea.KeyEscape, ""))
		if e, ok := m.selectedMenuEntry(); !ok || e.id != target || m.menuFilter != "" || m.stage != stageMenu {
			t.Fatalf("return from %s lost the full list or the selection", target)
		}
		m.handleKey(keyPress('/', "/"))
		m.handleKey(keyPress('p', "p"))
		m.handleKey(keyPress(tea.KeyEscape, ""))
		if e, _ := m.selectedMenuEntry(); e.id != target || m.launch {
			t.Fatalf("cancel lost %s or opened the player", target)
		}
	}
}

func TestSetupProviderLaunchAndFailedValidation(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	m := newSetupModel()
	m.canLaunch = true
	m.handleKey(keyPress('S', "S"))
	if m.stage != stagePicker || m.provs[m.pidx].key != "spotify" {
		t.Fatal("S did not open Spotify")
	}
	m.handleKey(keyPress(tea.KeyEnd, ""))
	m.handleKey(keyPress(tea.KeyEnter, ""))
	m.submitForm()
	if m.formErr == nil || m.formDirty() {
		t.Fatal("a missing API key created unsaved changes")
	}
	m.handlePaste("example")
	m.handleKey(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	m.handleKey(keyPress(tea.KeyTab, ""))
	if m.revealSecrets || strings.Contains(m.viewForm(), "example") {
		t.Fatal("the key must hide again when focus changes")
	}
	m.handleKey(keyPress(tea.KeyEscape, ""))
	m.handleKey(keyPress('n', "n"))
	m.handleKey(keyPress('S', "S"))
	m.handleKey(keyPress(tea.KeyDown, ""))
	m.handleKey(keyPress(tea.KeyEnter, ""))
	m.submitForm()
	if m.stage != stageResult || !m.canOpenProvider() {
		t.Fatal("saved provider has no direct path to playback")
	}
	m.handleKey(keyPress('p', "p"))
	if !m.launch || m.cfg.Provider == "spotify" {
		t.Fatal("open the provider once without changing the startup source")
	}
}

func TestAppearancePreviewAndFilter(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	t.Cleanup(func() { ui.ApplyThemeColors(theme.Default()) })
	m := newSetupModel()
	m.w, m.h = 80, 24
	m.openAppearance()
	m.handleKey(keyPress('/', "/"))
	m.handlePaste("dracula")
	m.handleKey(keyPress(tea.KeyTab, ""))
	m.handleKey(keyPress('/', "/"))
	m.handlePaste("mirror")
	m.handleKey(keyPress(tea.KeyEnter, ""))
	m.handleKey(keyPress('/', "/"))
	m.handlePaste("no matches")
	m.handleKey(keyPress(tea.KeyEscape, ""))
	a := &m.appearance
	if a.selectedVis() != "Mirror" || a.selectedTheme().Name != "dracula" {
		t.Fatal("switch or cancel changed the selected theme or visualizer")
	}
	first := ansi.Strip(m.View().Content)
	if !strings.ContainsFunc(first, func(r rune) bool { return r > 0x2800 && r <= 0x28ff }) || strings.Count(first, "▸") != 1 {
		t.Fatalf("expected a visible Mirror preview and one cursor:\n%s", first)
	}
	for _, dims := range [][2]int{{40, 10}, {72, 17}, {80, 24}, {104, 30}} {
		m.w, m.h = dims[0], dims[1]
		for i, mode := range a.visModes {
			a.visCursor = i
			view := m.View().Content
			if strings.Count(view, "\n") >= m.h || !strings.Contains(ansi.Strip(view), "▸ "+mode) {
				t.Fatalf("lost %s at %dx%d:\n%s", mode, m.w, m.h, ansi.Strip(view))
			}
		}
	}
}

func TestSetupFiltersIgnoreAccents(t *testing.T) {
	names := []string{"Mirror", "Été"}
	a := appearanceState{themes: []theme.Theme{{Name: names[0]}, {Name: names[1]}}, visModes: names, filter: "ete"}
	a.rebuildFilters()
	a.focus = 1
	a.rebuildFilters()
	if !slices.Equal(a.filteredTheme, []int{1}) || !slices.Equal(a.filteredVis, []int{1}) {
		t.Errorf("themes %v and visualizers %v, want [1] for both", a.filteredTheme, a.filteredVis)
	}

	m := setupModel{menuEntries: buildMenuEntries([]providerSpec{{name: names[1]}}), menuFilter: "ete"}
	m.rebuildMenuFilter()
	if e, ok := m.selectedMenuEntry(); !ok || e.title != names[1] || len(m.menuFiltered) != 1 {
		t.Errorf("menu entry = %q of %d, want %q alone", e.title, len(m.menuFiltered), names[1])
	}
}

func TestOpenTarget(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	tests := []struct {
		target    string
		wantStage stage
		wantErr   string
	}{
		{"appearance", stageAppearance, ""},
		{"theme", stageAppearance, ""},
		{"startup", stageStartup, ""},
		{"tools", stageTools, ""},
		{"navidrome", stageForm, ""},
		{"subsonic", stageForm, ""},
		{"plex", stagePicker, ""},
		{"spotify", stagePicker, ""},
		{"jellyfin", stagePicker, ""},
		{"emby", stagePicker, ""},
		{"abs", stageMenu, "Audiobookshelf is a plugin."},
		{"sc", stageMenu, `unknown setup target "sc"`},
		{"yandex", stageMenu, "Yandex Music is a plugin."},
		{"unknown-service", stageMenu, `unknown setup target "unknown-service"`},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			m := newSetupModel()
			err := m.openTarget(tt.target)
			if (err != nil) != (tt.wantErr != "") || err != nil && !strings.HasPrefix(err.Error(), tt.wantErr) {
				t.Fatalf("openTarget(%q) error = %v, want %q", tt.target, err, tt.wantErr)
			}
			// The name of a plugin that is not installed is correct usage.
			if usage := errors.As(err, new(*UsageError)); usage != strings.HasPrefix(tt.wantErr, "unknown") {
				t.Fatalf("openTarget(%q) gives a usage error: %v", tt.target, usage)
			}
			if tt.wantErr == "" && m.stage != tt.wantStage {
				t.Fatalf("openTarget(%q) stage = %v, want %v", tt.target, m.stage, tt.wantStage)
			}
		})
	}
}

func TestResultScreenSetAsDefaultProvider(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	m := newSetupModel()
	if err := m.openTarget("navidrome"); err != nil {
		t.Fatal(err)
	}
	m.values = map[string]string{"url": "https://music.example.com", "user": "user", "password": "pw"}
	m.persistAndDone(false)
	if m.stage != stageResult || m.resultErr != nil {
		t.Fatalf("stage=%v err=%v", m.stage, m.resultErr)
	}

	m.handleKey(keyPress('d', "d"))
	if !m.resultDefaultSet {
		t.Fatal("pressing d on result screen should set default startup provider")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "navidrome" {
		t.Fatalf("cfg.Provider = %q, want navidrome", cfg.Provider)
	}
}

func TestSecretRevealToggle(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	m := newSetupModel()
	if err := m.openTarget("navidrome"); err != nil {
		t.Fatal(err)
	}
	m.w, m.h = 100, 30
	m.fcursor = 2
	m.values["password"] = "super-secret-tok"

	maskedView := m.viewForm()
	if strings.Contains(maskedView, "super-secret-tok") {
		t.Fatal("secret should be masked by default")
	}
	m.handleKey(tea.KeyPressMsg(tea.Key{Code: 't', Mod: tea.ModCtrl}))
	if !m.revealSecrets {
		t.Fatal("ctrl+t should toggle revealSecrets")
	}
	revealedView := m.viewForm()
	if !strings.Contains(revealedView, "super-secret-tok") {
		t.Fatalf("revealed form should display secret; view = %q", revealedView)
	}
}

// No screen can save a setting while config.toml does not load, so setup ends
// with the error before it draws a screen.
func TestSetupNeedsAConfigThatLoads(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	path := filepath.Join(dir, "config.toml")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"", "navidrome"} {
		if err := SetupWithPlayer(target, "", nil); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("SetupWithPlayer(%q) = %v, want an error that names %s", target, err, path)
		}
	}
}

// The menu names a line of config.toml that cliamp does not use, until the line
// is gone.
func TestSetupMenuNamesIgnoredLine(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[navidrom]\nurl = \"x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const want = "config.toml line 1: unknown section"
	m := newSetupModel()
	for _, size := range [][2]int{{40, 10}, {60, 16}, {80, 24}, {140, 40}} {
		m.w, m.h = size[0], size[1]
		m.handleKey(keyPress('j', "j"))
		view := ansi.Strip(m.View().Content)
		if rows := strings.Count(view, "\n") + 1; !strings.Contains(view, want) || rows > m.h {
			t.Errorf("%dx%d: want %q in at most %d rows, got %d:\n%s", m.w, m.h, want, m.h, rows, view)
		}
	}
	if err := os.WriteFile(path, []byte("[navidrome]\nurl = \"x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.reloadSnapshot()
	if view := ansi.Strip(m.View().Content); strings.Contains(view, "config.toml line") {
		t.Errorf("the menu keeps the message:\n%s", view)
	}
}

// A detail panel shows a sentence as a whole or not at all, and no heading
// without its text. An 80x24 terminal has room for each sentence, and the strip
// of a 60x24 terminal shows the whole summary.
func TestSetupPanelsShowWholeSentences(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	const width, height = 34, 15 // the panel at 80x24
	general := map[string][]string{
		"appearance": {"Start with cliamp radio, podcasts, or local files. Add a service at any time."},
		"startup":    {"Choose the source that opens at start, and your folders.", "Press R for radio, O for podcasts or o for local files."},
		"tools":      {"Optional tools support more audio formats and web URLs.", "Press Enter to inspect or set a custom ytdlp_path binary."},
	}
	// The rows of a panel break a sentence at a space or after a hyphen.
	compact := strings.NewReplacer(" ", "", "\n", "", "•", "").Replace
	m := newSetupModel()
	m.tools = toolStatus{ffmpegFound: true, ffmpegPath: "/usr/bin/ffmpeg", ytdlpFound: true, ytdlpPath: "/usr/bin/yt-dlp"}
	for i, entry := range m.menuEntries {
		m.menuCursor = i
		sentences := general[entry.id]
		if entry.kind == menuProvider {
			spec := m.provs[entry.provIdx]
			sentences = append([]string{spec.summaryLine}, spec.needs...)
		}
		if len(sentences) == 0 {
			t.Fatalf("no sentence for the screen %q", entry.id)
		}
		for rows := 7; rows <= 40; rows++ { // a terminal of 18 rows with a notice has 7
			view := ansi.Strip(m.renderMenuDetail(width, rows))
			panel := compact(view)
			for _, s := range sentences {
				s = compact(s)
				if whole := strings.Contains(panel, s); strings.Contains(panel, s[:15]) != whole || rows >= height && !whole {
					t.Errorf("%d rows cut %q:\n%s", rows, s, view)
				}
			}
			lines := strings.Split(view, "\n")
			text := strings.Split(strings.TrimRight(strings.Join(lines[:len(lines)-1], "\n"), "\n "), "\n")
			if last := text[len(text)-1]; len(text) > 1 && last == strings.ToUpper(last) {
				t.Errorf("%d rows end with the heading %q:\n%s", rows, last, view)
			}
			if rows == height && strings.Contains(view, "…") {
				t.Errorf("the panel cuts a value:\n%s", view)
			}
		}
		if entry.kind == menuProvider {
			m.w, m.h = 60, 24
			if view := ansi.Strip(m.View().Content); !strings.Contains(compact(view), compact(sentences[0])) {
				t.Errorf("the strip cuts %q:\n%s", sentences[0], view)
			}
		}
	}
	// A missing tool adds rows with its install hint to the panel and to the
	// form at 60x16.
	missing := toolStatus{ffmpegHint: "install ffmpeg with your package manager", ytdlpHint: "pip install yt-dlp"}
	m.openTools()
	m.tools, m.w, m.h = missing, 60, 16
	for _, view := range []string{m.renderGeneralDetail("tools", width, height), m.View().Content} {
		view = ansi.Strip(view)
		for _, s := range []string{"System & Tools ⚠ 0/2 tools ready", missing.ffmpegHint, missing.ytdlpHint} {
			if !strings.Contains(compact(view), compact(s)) {
				t.Errorf("the screen cuts %q:\n%s", s, view)
			}
		}
	}
	// The error of a plugin can be longer than the panel. Its first rows stay.
	if got := wholeBlocks([]string{"Demo", "", "a", "long", "error", "text"}, 4); len(got) != 4 {
		t.Errorf("the panel shows %q of a long error", got)
	}
}

// The file browser opens in the home directory without initial_directory.
func TestStartupNamesTheDefaultMusicFolder(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	m := newSetupModel()
	if err := m.openTarget("startup"); err != nil {
		t.Fatal(err)
	}
	m.w, m.h = 80, 24
	for _, tt := range []struct{ screen, view, want string }{
		{"panel", m.renderMenuDetail(34, 15), "Music dir: ~ Downloads:"},
		{"form", m.View().Content, "Music folder (file browser) ~ Downloads folder"},
	} {
		text := strings.ReplaceAll(ansi.Strip(tt.view), "│", " ")
		if !strings.Contains(strings.Join(strings.Fields(text), " "), tt.want) {
			t.Errorf("the %s lacks %q:\n%s", tt.screen, tt.want, text)
		}
	}
}

func TestSetupViewsFitViewport(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	sizes := []struct {
		name string
		w, h int
	}{
		{"minimal", 40, 10},
		{"short", 56, 16},
		{"small", 64, 18},
		{"standard", 80, 24},
		{"split", 104, 30},
		{"wide", 140, 40},
	}

	for _, sz := range sizes {
		t.Run(sz.name, func(t *testing.T) {
			setupModelForStage := func(target string) *setupModel {
				m := newSetupModel()
				m.w, m.h = sz.w, sz.h
				if target != "" {
					if err := m.openTarget(target); err != nil {
						t.Fatalf("openTarget(%q): %v", target, err)
					}
				}
				return m
			}

			cases := []struct {
				label string
				build func() *setupModel
			}{
				{"menu", func() *setupModel { return setupModelForStage("") }},
				{"appearance", func() *setupModel { return setupModelForStage("appearance") }},
				{"startup", func() *setupModel { return setupModelForStage("startup") }},
				{"tools", func() *setupModel { return setupModelForStage("tools") }},
				{"picker_spotify", func() *setupModel { return setupModelForStage("spotify") }},
				{"form_navidrome", func() *setupModel { return setupModelForStage("navidrome") }},
				{"form_error", func() *setupModel {
					m := setupModelForStage("navidrome")
					m.submitForm()
					return m
				}},
				{"validating", func() *setupModel {
					m := setupModelForStage("navidrome")
					m.stage = stageValidating
					return m
				}},
				{"result_ok", func() *setupModel {
					m := setupModelForStage("spotify")
					m.values[keySpotifyMode] = "default"
					m.persistAndDone(false)
					return m
				}},
				{"result_fail", func() *setupModel {
					m := setupModelForStage("navidrome")
					m.onValidateDone(errors.New("dial tcp 192.168.1.10:4533: connect: connection refused"))
					return m
				}},
				{"confirm", func() *setupModel {
					m := setupModelForStage("navidrome")
					m.stage = stageConfirm
					return m
				}},
				{"disable_confirm", func() *setupModel {
					m := setupModelForStage("spotify")
					m.stage = stageDisableConfirm
					return m
				}},
			}

			for _, tc := range cases {
				t.Run(tc.label, func(t *testing.T) {
					m := tc.build()
					content := m.View().Content
					lines := strings.Split(content, "\n")
					if len(lines) > sz.h {
						t.Errorf("height overflow: got %d lines, max %d\n%s", len(lines), sz.h, content)
					}
					for i, l := range lines {
						if w := ansi.StringWidth(l); w > sz.w {
							t.Errorf("line %d width overflow: got %d cols, max %d: %q", i+1, w, sz.w, ansi.Strip(l))
						}
					}
				})
			}
		})
	}
}

func TestSetupSmallTerminalKeepsFocusAndActions(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	m := newSetupModel()
	m.w, m.h = 40, 10
	m.handleKey(tea.KeyPressMsg{Code: '?', Text: "?"})
	if !strings.Contains(ansi.Strip(m.View().Content), "Keyboard shortcuts") {
		t.Fatal("? did not show the setup shortcuts")
	}
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.handleKey(tea.KeyPressMsg{Code: '/', Text: "/"})
	m.handlePaste("navdrome")
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyHome})
	for range 3 {
		m.handleKey(tea.KeyPressMsg{Code: tea.KeyRight})
	}
	m.handleKey(tea.KeyPressMsg{Code: 'i', Text: "i"})
	m.handleKey(tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
	m.handlePaste("ignored")
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.menuFilter != "navidrome" || !m.menuFiltering {
		t.Fatal("help changed the active filter")
	}
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.stage != stageForm {
		t.Fatalf("edited filter did not open the form: %s", m.View().Content)
	}
	m.handleKey(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	for _, field := range []string{"Server URL", "Username", "Password"} {
		view := ansi.Strip(m.View().Content)
		for _, want := range []string{"┃ " + field, "▎", "Ctrl+S", "Esc"} {
			if !strings.Contains(view, want) {
				t.Fatalf("missing %q:\n%s", want, view)
			}
		}
		m.handleKey(tea.KeyPressMsg{Code: tea.KeyDown})
	}
}
