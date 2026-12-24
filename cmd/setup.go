// Package cmd implements interactive subcommands invoked from the CLI.
// setup.go contains the onboarding and provider configuration wizard reachable
// via `cliamp setup [target]`. It guides users through appearance, startup and
// folder preferences, runtime tool checks (ffmpeg and yt-dlp), and native
// providers, validating connections where supported and writing updates to
// ~/.config/cliamp/config.toml.
//
// The UI is a standalone Bubbletea+Lipgloss program — separate from the main
// player Model — because setup runs to completion and exits.
package cmd

import (
	"fmt"
	"image/color"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/internal/fuzzy"
	"github.com/bjarneo/cliamp/internal/ytdlbin"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
)

// SetupWithPlayer launches the interactive onboarding wizard. A non-empty
// target jumps directly to a provider or essentials screen, such as
// "navidrome", "spotify", "appearance", "startup" or "tools". A non-empty
// themeName applies that theme. start lets the CLI start the player after
// setup releases the terminal. An empty provider selects the saved startup
// source.
func SetupWithPlayer(target, themeName string, start func(string) error) error {
	// No screen can save a setting while config.toml does not load.
	if _, err := config.Load(); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	m := newSetupModelWithTheme(themeName)
	m.canLaunch = start != nil
	ytdlbin.Configure(m.cfg.YtdlpPath)
	if strings.TrimSpace(target) != "" {
		if err := m.openTarget(target); err != nil {
			return err
		}
	}
	final, err := tea.NewProgram(m).Run()
	if err != nil {
		return err
	}
	sm, ok := final.(*setupModel)
	if ok && sm.launch && start != nil {
		source := ""
		if sm.stage == stageResult {
			source = sm.provs[sm.pidx].key
		}
		return start(source)
	}
	return nil
}

// ----- Stages and menu entries -------------------------------------------

type stage int

const (
	stageMenu stage = iota
	stageAppearance
	stageStartup
	stageTools
	stagePicker
	stageForm
	stageConfirm
	stageDisableConfirm
	stageValidating
	stagePlexServer
	stageSoloistPrompt
	stageResult
)

type menuEntryKind int

const (
	menuGeneral menuEntryKind = iota
	menuProvider
)

type menuEntry struct {
	kind     menuEntryKind
	category setupCategory
	id       string
	title    string
	keywords string
	provIdx  int // index into provs, or -1 for general entries
}

// ----- Bubbletea model ---------------------------------------------------

type setupModel struct {
	provs []providerSpec
	w, h  int

	// live config + tool snapshot for badges and detail views
	cfg      config.Config
	rawCache map[string]map[string]string
	tools    toolStatus
	cfgPath  string

	// theme + styles (rebuilt live during appearance preview)
	activeTheme theme.Theme
	savedTheme  theme.Theme
	styles      setupStyles
	bidi        bool // View orders and joins right-to-left text

	stage     stage
	showHelp  bool
	canLaunch bool
	launch    bool

	// menu state
	menuEntries      []menuEntry
	menuFiltered     []int
	menuCursor       int
	menuScroll       int
	menuFiltering    bool
	menuFilter       string
	menuNotice       string
	menuError        error
	pluginErr        error // why the wizard could not read the installed plugins
	menuBeforeFilter int

	// general onboarding screens
	appearance appearanceState
	startup    startupState
	toolsView  toolsState

	// the screen that asks to save its changes in stageConfirm
	confirmFrom stage

	// active provider (index into provs); -1 means none
	pidx int

	// picker state (within a provider)
	pickerCursor int
	pickerScroll int
	pickerOpts   []pickerOption // the picker options shown for this provider

	// form state
	values        map[string]string
	prefilled     map[string]string // values a second run started from
	visible       []int             // indices into provs[pidx].fields that are currently visible
	fcursor       int
	editor        fieldEditor
	revealSecrets bool
	formErr       error
	formErrKey    string

	// validating
	spinFrame   int
	validateGen uint64

	// result state
	resultErr        error
	resultWarning    bool   // validation failed but config still valid
	resultText       string // overall message (e.g. "Saved [navidrome] section.")
	warnText         string // replaces the default warning title when set
	resultNote       string // extra lines under the result title
	resultDisabled   bool   // true when the provider was turned off
	resultDefaultSet bool   // true after pressing 'd' on the result screen
	saveFailed       error  // io error writing config (rare; shown as error result)
	awaitingSave     bool   // true after a failed validate: waiting for y/n/e/r

	// Plex browser sign-in, server list and sign-out
	plex plexState

	// Spotify Soloist download and Connect pairing
	soloist soloistState
}

func newSetupModelWithTheme(themeName string) *setupModel {
	cfgPath, _ := config.Path()
	provs, err := setupProviders()
	m := &setupModel{
		provs:     provs,
		stage:     stageMenu,
		pidx:      -1,
		values:    map[string]string{},
		rawCache:  map[string]map[string]string{},
		cfgPath:   cfgPath,
		pluginErr: err,
	}
	m.menuEntries = buildMenuEntries(provs)
	m.reloadSnapshot()

	m.bidi = bidi.Enabled(bidi.Mode(m.cfg.Bidi), os.Getenv)
	m.editor.bidi = m.bidi

	t := setupResolveTheme(themeName, m.cfg.Theme)
	m.savedTheme = t
	m.applyTheme(t)
	return m
}

func buildMenuEntries(provs []providerSpec) []menuEntry {
	entries := make([]menuEntry, 0, len(provs)+3)
	entries = append(entries,
		menuEntry{kind: menuGeneral, category: catEssentials, id: "appearance", title: "Appearance & Theme", keywords: "theme colors visualizer look", provIdx: -1},
		menuEntry{kind: menuGeneral, category: catEssentials, id: "startup", title: "Startup & Folders", keywords: "default provider music directory downloads podcast region", provIdx: -1},
		menuEntry{kind: menuGeneral, category: catEssentials, id: "tools", title: "System & Tools", keywords: "ffmpeg yt-dlp ytdlp_path codecs binary", provIdx: -1},
	)
	for i := range entries {
		entries[i].keywords += " " + fuzzy.Fold(entries[i].title)
	}
	for i, p := range provs {
		kw := fuzzy.Fold(p.key + " " + p.section + " " + p.name + " " + p.category.label() + " " + strings.Join(p.aliases, " ") + " " + p.summaryLine)
		entries = append(entries, menuEntry{
			kind:     menuProvider,
			category: p.category,
			id:       p.key,
			title:    p.name,
			keywords: kw,
			provIdx:  i,
		})
	}
	return entries
}

func setupResolveTheme(override, configured string) theme.Theme {
	name := override
	if name == "" {
		name = configured
	}
	if t, ok := theme.Find(name); ok {
		return t
	}
	return theme.Default()
}

func (m *setupModel) applyTheme(t theme.Theme) {
	m.activeTheme = t
	m.styles = setupStylesFromTheme(t)
	if m.stage == stageAppearance {
		ui.ApplyThemeColors(t)
	}
}

// terminalColorReported records a default color that the terminal reported
// and rebuilds the styles of the default theme. It drops an answer that
// arrives under another theme, because a theme with a background sets the
// default colors of the terminal.
func (m *setupModel) terminalColorReported(c color.Color, record func(color.Color) bool) {
	if c != nil && m.activeTheme.IsDefault() && record(c) {
		m.applyTheme(m.activeTheme)
	}
}

func (m *setupModel) reloadSnapshot() {
	if cfg, err := config.Load(); err == nil {
		m.cfg = cfg
	}
	m.rawCache = make(map[string]map[string]string, len(m.provs))
	for _, p := range m.provs {
		m.rawCache[p.section] = rawSection(p.section)
	}
	m.tools = detectTools(m.cfg)
}

func (m *setupModel) configuredProviderCount() int {
	n := 0
	for _, p := range m.provs {
		if p.isProvider() && p.isReady(m.cfg) {
			n++
		}
	}
	return n
}

// openTarget jumps straight into the named provider or essentials screen.
func (m *setupModel) openTarget(target string) error {
	key := strings.ToLower(strings.TrimSpace(target))
	switch key {
	case "plugins":
		for i, entry := range m.menuEntries {
			if entry.category == catProviderPlugins || entry.category == catPlugins {
				m.menuCursor = i
				return nil
			}
		}
		if m.pluginErr == nil {
			// No plugin is installed. This filter names the provider plugins.
			m.menuFiltering, m.menuFilter = true, "plugin"
			m.rebuildMenuFilter()
		}
		return nil
	case "appearance", "theme", "visualizer", "vis":
		m.menuCursor = 0
		m.openAppearance()
		return nil
	case "startup", "folders", "directories", "general", "preferences":
		m.menuCursor = 1
		m.openStartup()
		return nil
	case "tools", "system", "yt-dlp", "ytdlp", "ffmpeg":
		m.menuCursor = 2
		m.openTools()
		return nil
	}
	// Prefer an exact ID over an alias. plugins.<id> always selects the plugin.
	for _, aliases := range []bool{false, true} {
		for mi, e := range m.menuEntries {
			if e.kind != menuProvider {
				continue
			}
			p := m.provs[e.provIdx]
			if key == p.key || key == p.section || aliases && slices.Contains(p.aliases, key) {
				m.menuCursor = mi
				m.startProvider(e.provIdx)
				return nil
			}
		}
	}
	if p, ok := findProviderPlugin(key); ok {
		if m.pluginErr != nil {
			return m.pluginErr
		}
		if slices.ContainsFunc(m.provs, func(s providerSpec) bool { return s.key == p.ID }) {
			return m.openTarget(p.ID) // The target is another name, such as plugins.yt.
		}
		return fmt.Errorf("%s is a plugin. %s Then run `cliamp setup %s`", p.Name, p.InstallHint(), p.ID)
	}
	var names []string
	names = append(names, "appearance", "startup", "tools")
	for _, p := range m.provs {
		names = append(names, p.key)
	}
	return usageErrorf("unknown setup target %q (available: %s)", target, strings.Join(names, ", "))
}

func (m *setupModel) Init() tea.Cmd {
	cmds := []tea.Cmd{func() tea.Msg { return tea.RequestWindowSize() }}
	if m.activeTheme.IsDefault() {
		// The default theme derives its muted color from the terminal colors.
		// A wizard that starts under another theme does not ask, so its
		// preview of the default theme keeps ANSI color 8.
		cmds = append(cmds, tea.RequestForegroundColor, tea.RequestBackgroundColor)
	}
	if m.stage == stageAppearance {
		cmds = append(cmds, m.appearance.tick())
	}
	return tea.Batch(cmds...)
}

// ----- Messages ----------------------------------------------------------

type validateDoneMsg struct {
	gen uint64
	err error
}

type spinTickMsg struct{}

func spinTickCmd() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg { return spinTickMsg{} })
}

func runValidateCmd(gen uint64, spec providerSpec, values map[string]string) tea.Cmd {
	return func() tea.Msg {
		return validateDoneMsg{gen: gen, err: spec.validate(values)}
	}
}

// ----- Update ------------------------------------------------------------

func (m *setupModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		return m, nil

	case tea.KeyPressMsg:
		if m.tooSmall() && msg.String() != "ctrl+c" {
			return m, nil
		}
		previous := m.stage
		model, command := m.handleKey(msg)
		if previous != stageAppearance && m.stage == stageAppearance {
			return model, tea.Batch(command, m.appearance.tick())
		}
		return model, command

	case tea.ForegroundColorMsg:
		m.terminalColorReported(msg.Color, ui.SetTerminalForeground)
		return m, nil

	case tea.BackgroundColorMsg:
		m.terminalColorReported(msg.Color, ui.SetTerminalBackground)
		return m, nil

	case previewTickMsg:
		if m.stage == stageAppearance && msg.vis == m.appearance.preview {
			m.appearance.now = msg.at
			return m, m.appearance.tick()
		}
		return m, nil

	case tea.PasteMsg:
		if m.tooSmall() {
			return m, nil
		}
		return m.handlePaste(msg.Content)

	case spinTickMsg:
		if m.stage == stageValidating {
			m.spinFrame++
			return m, spinTickCmd()
		}
		return m, nil

	case validateDoneMsg:
		if m.stage != stageValidating || msg.gen != m.validateGen {
			return m, nil
		}
		return m.onValidateDone(msg.err)

	case plexAuthStartedMsg, plexAuthApprovedMsg, plexAuthDoneMsg, plexSignOutDoneMsg, plexDiscardDoneMsg:
		return m.plexUpdate(msg)

	case soloistCheckDoneMsg, soloistInstallDoneMsg, soloistPairDoneMsg:
		return m.soloistUpdate(msg)
	}
	return m, nil
}

// handlePaste inserts bracketed-paste content into the active text field.
func (m *setupModel) handlePaste(content string) (tea.Model, tea.Cmd) {
	if content == "" || m.showHelp {
		return m, nil
	}
	switch m.stage {
	case stageMenu:
		if m.menuFiltering && m.editor.insertPaste(setupFilter, &m.menuFilter, nil, content) {
			m.rebuildMenuFilter()
		}
	case stageAppearance:
		if m.appearance.filtering && m.editor.insertPaste(setupFilter, &m.appearance.filter, nil, content) {
			m.refreshAppearanceFilter()
		}
	case stageStartup:
		m.startupPaste(content)
		return m, nil
	case stageTools:
		m.toolsPaste(content)
		return m, nil
	case stageForm:
		if len(m.visible) == 0 {
			return m, nil
		}
		field := m.provs[m.pidx].fields[m.visible[m.fcursor]]
		val := m.values[field.key]
		if m.editor.insertPaste(field, &val, m.prefilled, content) {
			m.values[field.key] = val
			m.clearFormErr()
		}
		return m, nil
	}
	return m, nil
}

func (m *setupModel) editingText() bool {
	switch m.stage {
	case stageMenu:
		return m.menuFiltering
	case stageAppearance:
		return m.appearance.filtering
	case stageStartup:
		return m.startup.cursor != 0
	case stageForm, stageTools:
		return true
	}
	return false
}

func (m *setupModel) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		m.stopSoloistWork()
		if model, cmd, handled := m.quitPlex(); handled {
			return model, cmd
		}
		return m, tea.Quit
	}
	if m.showHelp {
		switch msg.String() {
		case "?", "ctrl+k", "esc", "q":
			m.showHelp = false
		}
		return m, nil
	}
	if msg.String() == "ctrl+k" || (msg.String() == "?" && !m.editingText()) {
		m.revealSecrets = false
		m.showHelp = true
		return m, nil
	}

	switch m.stage {
	case stageMenu:
		return m.menuKey(msg)
	case stageAppearance:
		return m.appearanceKey(msg)
	case stageStartup:
		return m.startupKey(msg)
	case stageTools:
		return m.toolsKey(msg)
	case stagePicker:
		return m.pickerKey(msg)
	case stageForm:
		return m.formKey(msg)
	case stageConfirm:
		return m.confirmKey(msg)
	case stageDisableConfirm:
		return m.disableConfirmKey(msg)
	case stageValidating:
		if m.plexRunning() {
			return m.plexRunningKey(msg)
		}
		if m.soloistRunning() {
			return m.soloistRunningKey(msg)
		}
		if msg.Code == tea.KeyEscape {
			m.validateGen++
			if len(m.visible) > 0 {
				m.stage = stageForm
			} else if m.provs[m.pidx].picker != nil {
				m.stage = stagePicker
			} else {
				m.stage = stageMenu
			}
		}
		return m, nil
	case stagePlexServer:
		return m.plexServerKey(msg)
	case stageSoloistPrompt:
		return m.soloistPromptKey(msg)
	case stageResult:
		return m.resultKey(msg)
	}
	return m, nil
}

// ----- Menu Navigation & Filtering ---------------------------------------

func (m *setupModel) visibleMenuEntries() []menuEntry {
	if m.menuFilter == "" {
		return m.menuEntries
	}
	out := make([]menuEntry, 0, len(m.menuFiltered))
	for _, idx := range m.menuFiltered {
		if idx >= 0 && idx < len(m.menuEntries) {
			out = append(out, m.menuEntries[idx])
		}
	}
	return out
}

func (m *setupModel) rebuildMenuFilter() {
	q := fuzzy.Fold(strings.TrimSpace(m.menuFilter))
	m.menuFiltered = m.menuFiltered[:0]
	for i, e := range m.menuEntries {
		if q == "" || strings.Contains(e.keywords, q) {
			m.menuFiltered = append(m.menuFiltered, i)
		}
	}
	if len(m.menuFiltered) == 0 {
		m.menuCursor = 0
	} else if m.menuCursor >= len(m.menuFiltered) {
		m.menuCursor = len(m.menuFiltered) - 1
	}
	m.menuScroll = 0
}

func (m *setupModel) selectedMenuEntry() (menuEntry, bool) {
	entries := m.visibleMenuEntries()
	if len(entries) == 0 || m.menuCursor < 0 || m.menuCursor >= len(entries) {
		return menuEntry{}, false
	}
	return entries[m.menuCursor], true
}

func (m *setupModel) menuKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	m.menuError = nil
	m.menuNotice = ""
	if m.menuFiltering {
		switch msg.String() {
		case "esc":
			m.menuFiltering = false
			m.menuFilter = ""
			m.menuCursor = m.menuBeforeFilter
			m.rebuildMenuFilter()
			return m, nil
		case "enter":
			if entry, ok := m.selectedMenuEntry(); ok {
				m.menuFiltering = false
				if m.menuFilter != "" {
					m.menuCursor = m.menuFiltered[m.menuCursor]
					m.menuFilter = ""
					m.menuScroll = 0
				}
				m.activateMenuEntry(entry)
			}
			return m, nil
		case "up", "ctrl+p":
			m.moveMenuCursor(-1)
			return m, nil
		case "down", "ctrl+n":
			m.moveMenuCursor(1)
			return m, nil
		}
		if _, changed := m.editor.applyKey(setupFilter, &m.menuFilter, nil, msg); changed {
			m.rebuildMenuFilter()
		}
		return m, nil
	}

	switch msg.String() {
	case "p":
		if m.canLaunch {
			m.launch = true
			return m, tea.Quit
		}
	case "q", "esc":
		return m, tea.Quit
	case "/":
		m.menuBeforeFilter = m.menuCursor
		m.menuFiltering = true
		m.editor.reset()
		m.rebuildMenuFilter()
		return m, nil
	case "up", "k", "ctrl+p":
		m.moveMenuCursor(-1)
	case "down", "j", "ctrl+n":
		m.moveMenuCursor(1)
	case "pgup", "ctrl+u":
		m.moveMenuCursor(-6)
	case "pgdown", "ctrl+d":
		m.moveMenuCursor(6)
	case "home", "g":
		m.menuCursor = 0
		m.menuScroll = 0
	case "end", "G":
		if n := len(m.visibleMenuEntries()); n > 0 {
			m.menuCursor = n - 1
		}
	case "d":
		if entry, ok := m.selectedMenuEntry(); ok && entry.kind == menuProvider {
			spec := m.provs[entry.provIdx]
			if spec.canStart(m.cfg) {
				if err := config.SaveString("provider", spec.key); err != nil {
					m.menuError = fmt.Errorf("set startup: %w", err)
				} else {
					m.reloadSnapshot()
					m.menuNotice = "Startup: " + spec.name
				}
			}
		}
	case "x":
		if entry, ok := m.selectedMenuEntry(); ok && entry.kind == menuProvider {
			spec := m.provs[entry.provIdx]
			if spec.toggleAction(m.cfg) != "" {
				m.pidx = entry.provIdx
				m.stage = stageDisableConfirm
			}
		}
	case "enter":
		if entry, ok := m.selectedMenuEntry(); ok {
			m.activateMenuEntry(entry)
		}
	default:
		// The letters beside provider names also open those sources in the player.
		for i, entry := range m.menuEntries {
			if entry.kind == menuProvider && msg.Text != "" && m.provs[entry.provIdx].shortcut == msg.Text {
				m.menuCursor = i
				m.activateMenuEntry(entry)
				break
			}
		}
	}
	return m, nil
}

func (m *setupModel) moveMenuCursor(delta int) {
	entries := m.visibleMenuEntries()
	if len(entries) == 0 {
		m.menuCursor = 0
		return
	}
	m.menuCursor = clampIndex(m.menuCursor+delta, len(entries))
}

func (m *setupModel) activateMenuEntry(entry menuEntry) {
	if entry.kind == menuGeneral {
		switch entry.id {
		case "appearance":
			m.openAppearance()
		case "startup":
			m.openStartup()
		case "tools":
			m.openTools()
		}
		return
	}
	m.startProvider(entry.provIdx)
}

// ----- Provider Flow -----------------------------------------------------

func (m *setupModel) startProvider(idx int) {
	m.pidx = idx
	m.values = map[string]string{}
	spec := m.provs[idx]
	if spec.prefill != nil {
		maps.Copy(m.values, spec.prefill())
	}
	m.prefilled = maps.Clone(m.values)
	m.fcursor = 0
	m.pickerCursor = 0
	m.pickerScroll = 0
	m.editor.reset()
	m.revealSecrets = false
	m.formErr = nil
	m.formErrKey = ""
	m.resultErr = nil
	m.resultText = ""
	m.warnText = ""
	m.resultNote = ""
	m.resultWarning = false
	m.resultDisabled = false
	m.resultDefaultSet = false
	m.awaitingSave = false
	m.saveFailed = nil
	m.resetPlex()
	m.resetSoloist()
	if spec.plugin != nil && m.startPlugin(spec) {
		return
	}

	if spec.picker != nil {
		m.pickerOpts = m.pickerOpts[:0]
		// One snapshot for every option, so the options agree with each
		// other. A config that does not load shows every option without
		// a rule and the signed-out options of Plex.
		cfg, _ := config.Load()
		for _, opt := range spec.picker.options {
			if opt.show == nil || opt.show(cfg) {
				m.pickerOpts = append(m.pickerOpts, opt)
			}
		}
		if savedChoice := m.values[spec.picker.key]; savedChoice != "" {
			for i, opt := range m.pickerOpts {
				if opt.value == savedChoice {
					m.pickerCursor = i
					break
				}
			}
		}
		m.stage = stagePicker
	} else {
		m.refreshVisibleFields()
		m.stage = stageForm
	}
}

func (m *setupModel) pickerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	p := m.provs[m.pidx].picker
	switch msg.String() {
	case "esc":
		m.stage = stageMenu
		return m, nil
	case "up", "k", "ctrl+p":
		if m.pickerCursor > 0 {
			m.pickerCursor--
		}
	case "down", "j", "ctrl+n":
		if m.pickerCursor < len(m.pickerOpts)-1 {
			m.pickerCursor++
		}
	case "pgup", "ctrl+u":
		m.pickerCursor = clampIndex(m.pickerCursor-6, len(m.pickerOpts))
	case "pgdown", "ctrl+d":
		m.pickerCursor = clampIndex(m.pickerCursor+6, len(m.pickerOpts))
	case "home", "g":
		m.pickerCursor = 0
	case "end", "G":
		m.pickerCursor = max(0, len(m.pickerOpts)-1)
	case "enter":
		if m.pickerCursor >= len(m.pickerOpts) {
			return m, nil
		}
		m.values[p.key] = m.pickerOpts[m.pickerCursor].value
		m.clearFormErr()
		m.editor.reset()
		m.fcursor = 0
		m.refreshVisibleFields()
		if len(m.visible) == 0 {
			return m.submitForm()
		}
		m.stage = stageForm
	}
	return m, nil
}

func (m *setupModel) clearFormErr() {
	m.formErr = nil
	m.formErrKey = ""
}

func (m *setupModel) formKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if len(m.visible) == 0 {
		return m.submitForm()
	}
	field := m.provs[m.pidx].fields[m.visible[m.fcursor]]
	cur := m.values[field.key]
	if len(field.choices) > 0 && (msg.Code == tea.KeyLeft || msg.Code == tea.KeyRight || msg.Code == tea.KeySpace) {
		if cur == "" {
			cur = field.defaultV
		}
		idx := slices.Index(field.choices, cur)
		step := 1
		if msg.Code == tea.KeyLeft {
			step = -1
		}
		m.values[field.key] = field.choices[(idx+step+len(field.choices))%len(field.choices)]
		m.clearFormErr()
		m.editor.reset()
		return m, nil
	}

	if msg.String() == "ctrl+t" {
		m.revealSecrets = field.secret && !m.revealSecrets
		return m, nil
	}
	if msg.Code == tea.KeyUp || msg.Code == tea.KeyDown || msg.Code == tea.KeyTab || msg.Code == tea.KeyEscape || msg.Code == tea.KeyEnter {
		m.revealSecrets = false
	}

	switch msg.Code {
	case tea.KeyEscape:
		if m.formDirty() {
			m.askToSave()
			return m, nil
		}
		m.revealSecrets = false
		m.clearFormErr()
		if m.provs[m.pidx].picker != nil {
			m.stage = stagePicker
			return m, nil
		}
		m.stage = stageMenu
		return m, nil
	case tea.KeyUp:
		if m.fcursor > 0 {
			m.fcursor--
		}
		return m, nil
	case tea.KeyTab, tea.KeyDown:
		if msg.Mod&tea.ModShift != 0 {
			if m.fcursor > 0 {
				m.fcursor--
			}
			return m, nil
		}
		if m.fcursor < len(m.visible)-1 {
			m.fcursor++
		}
		return m, nil
	case tea.KeyEnter:
		if m.fcursor < len(m.visible)-1 {
			m.fcursor++
			return m, nil
		}
		return m.submitForm()
	}

	// Treat ctrl+s / ctrl+d as submit shortcuts from any field.
	if s := msg.String(); s == "ctrl+s" || s == "ctrl+d" {
		return m.submitForm()
	}

	if _, changed := m.editor.applyKey(field, &cur, m.prefilled, msg); changed {
		m.values[field.key] = cur
		m.clearFormErr()
	}
	return m, nil
}

// formDirty reports whether any real (non-picker) field differs from the
// prefilled values it started from.
func (m *setupModel) formDirty() bool {
	for k, v := range m.values {
		if strings.HasPrefix(k, "_") {
			continue
		}
		if m.prefilled[k] != v {
			return true
		}
	}
	for k, v := range m.prefilled {
		if strings.HasPrefix(k, "_") {
			continue
		}
		if m.values[k] != v {
			return true
		}
	}
	return false
}

// askToSave opens the save-on-exit question for the current screen.
func (m *setupModel) askToSave() {
	m.confirmFrom, m.stage = m.stage, stageConfirm
}

// confirmKey handles the save-on-exit question.
func (m *setupModel) confirmKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y", "enter":
		// A value that does not save keeps its screen open.
		m.stage = m.confirmFrom
		switch m.confirmFrom {
		case stageStartup:
			return m.saveStartup()
		case stageTools:
			return m.saveTools()
		}
		return m.submitForm()
	case "n", "N":
		m.revealSecrets = false
		m.clearFormErr()
		m.tools = detectTools(m.cfg)
		m.stage = stageMenu
		return m, nil
	case "esc":
		m.stage = m.confirmFrom
	}
	return m, nil
}

// confirmText returns the title and the place of the changes for the
// save-on-exit question.
func (m *setupModel) confirmText() (title, place string) {
	switch m.confirmFrom {
	case stageStartup:
		return "Startup & Folders", "config.toml"
	case stageTools:
		return "System & Tools", "config.toml"
	}
	spec := m.provs[m.pidx]
	return spec.name, "[" + spec.section + "]"
}

// disableConfirmKey handles disabling a configured opt-in/section provider.
func (m *setupModel) disableConfirmKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch strings.ToLower(msg.String()) {
	case "y", "enter":
		spec := m.provs[m.pidx]
		action := spec.toggleAction(m.cfg)
		if action == "" {
			m.stage = stageMenu
			return m, nil
		}
		if spec.plugin != nil {
			if err := spec.plugin.Verify(); err != nil {
				m.menuError = err
				m.stage = stageMenu
				return m, nil
			}
		}
		if err := config.SaveSection(spec.section, []config.KeyValue{rawKV("enabled", fmt.Sprint(action == "enable"))}, nil); err != nil {
			m.menuError = fmt.Errorf("%s %s: %w", action, spec.name, err)
		} else {
			m.reloadSnapshot()
			if action == "enable" {
				m.menuNotice = "Enabled " + spec.name
				m.startProvider(m.pidx)
				return m, nil
			}
			m.menuNotice = "Disabled " + spec.name
		}
		m.stage = stageMenu
	case "n", "esc":
		m.stage = stageMenu
	}
	return m, nil
}

func (m *setupModel) submitForm() (tea.Model, tea.Cmd) {
	spec := m.provs[m.pidx]
	m.revealSecrets = false
	m.clearFormErr()

	// A failed field check must not make a clean form dirty.
	values := maps.Clone(m.values)
	for i, idx := range m.visible {
		f := spec.fields[idx]
		if values[f.key] == "" && f.defaultV != "" {
			values[f.key] = f.defaultV
		}
		v := values[f.key]
		var err error
		if f.required && !f.savedSecret && strings.TrimSpace(v) == "" {
			err = fmt.Errorf("%s is required", f.label)
		} else if name, ok := config.EnvRef(v); ok && (spec.plugin == nil || !f.secret) && os.Getenv(name) == "" {
			err = fmt.Errorf("%s names an unset or empty environment variable. cliamp reads a $NAME or ${NAME} value from the environment", f.label)
		}
		if err != nil {
			m.fcursor = i
			m.formErr = err
			m.formErrKey = f.key
			m.stage = stageForm
			return m, nil
		}
	}

	if spec.plugin != nil && !m.checkPluginFields(spec, values) {
		return m, nil
	}
	if spec.extraValidate != nil {
		if err := spec.extraValidate(values); err != nil {
			m.formErr = err
			m.formErrKey = ""
			m.stage = stageForm
			return m, nil
		}
	}

	m.values = values
	if spec.section == "plex" {
		if model, cmd, done := m.submitPlex(); done {
			return model, cmd
		}
	}
	if spec.section == "spotify" {
		if model, cmd, done := m.submitSoloist(); done {
			return model, cmd
		}
	}

	// Light URL sanity check before any network call.
	if u, ok := m.values["url"]; ok && u != "" {
		name, isRef := config.EnvRef(u)
		if isRef {
			u = os.Getenv(name)
		}
		clean := strings.TrimRight(u, "/")
		if !looksLikeHTTPURL(clean) {
			for i, idx := range m.visible {
				if spec.fields[idx].key == "url" {
					m.fcursor = i
					break
				}
			}
			m.formErr = fmt.Errorf("URL must start with http:// or https://")
			m.formErrKey = "url"
			m.stage = stageForm
			return m, nil
		}
		if !isRef && spec.plugin == nil {
			m.values["url"] = clean
		}
	}

	if spec.validate == nil {
		return m, m.persistAndDone(false)
	}

	m.validateGen++
	m.stage = stageValidating
	m.spinFrame = 0
	return m, tea.Batch(spinTickCmd(), runValidateCmd(m.validateGen, spec, envResolved(m.values)))
}

// envResolved returns a copy of values in which each $NAME or ${NAME} value
// holds the value of that environment variable.
func envResolved(values map[string]string) map[string]string {
	out := make(map[string]string, len(values))
	for k, v := range values {
		if name, ok := config.EnvRef(v); ok {
			v = os.Getenv(name)
		}
		out[k] = v
	}
	return out
}

func (m *setupModel) onValidateDone(err error) (tea.Model, tea.Cmd) {
	if err == nil {
		return m, m.persistAndDone(false)
	}
	m.resultErr = err
	m.awaitingSave = true
	m.stage = stageResult
	return m, nil
}

// persistAndDone writes the section and transitions to result. warn=true
// indicates the user opted to save despite a failed probe.
func (m *setupModel) persistAndDone(warn bool) tea.Cmd {
	spec := m.provs[m.pidx]
	var err error
	if spec.plugin != nil {
		err = spec.plugin.Save(m.values)
	} else {
		err = config.SaveSection(spec.section, spec.body(m.values), spec.owned)
	}
	if err != nil {
		m.saveFailed = err
		m.stage = stageResult
		m.awaitingSave = false
		return nil
	}
	m.reloadSnapshot()
	m.stage = stageResult
	m.awaitingSave = false
	m.resultErr = nil
	m.resultWarning = warn
	m.resultDefaultSet = false
	m.resultText = fmt.Sprintf("Saved [%s] section.", spec.section)
	if spec.plugin != nil {
		m.resultText = "Saved settings for " + spec.name + "."
		clear(m.values)
		clear(m.prefilled)
	}
	return nil
}

func (m *setupModel) canOpenProvider() bool {
	return m.canLaunch && !m.resultDisabled && !m.awaitingSave && !m.resultWarning && m.resultNote == "" && m.resultErr == nil && m.saveFailed == nil &&
		m.pidx >= 0 && m.provs[m.pidx].canStart(m.cfg)
}

func (m *setupModel) resultKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "p" && m.canOpenProvider() {
		m.launch = true
		return m, tea.Quit
	}
	if m.awaitingSave {
		switch strings.ToLower(msg.String()) {
		case "q":
			return m, tea.Quit
		case "y":
			m.persistAndDone(true)
			return m, nil
		case "e", "esc":
			m.awaitingSave = false
			m.resultErr = nil
			if len(m.visible) > 0 {
				m.stage = stageForm
			} else if m.provs[m.pidx].picker != nil {
				m.stage = stagePicker
			} else {
				m.stage = stageMenu
			}
			return m, nil
		case "r":
			m.awaitingSave = false
			m.resultErr = nil
			return m.submitForm()
		case "n":
			m.awaitingSave = false
			m.resultErr = nil
			m.stage = stageMenu
			return m, nil
		}
		return m, nil
	}

	if strings.ToLower(msg.String()) == "d" &&
		!m.resultDisabled && !m.resultDefaultSet && m.resultErr == nil && m.saveFailed == nil && m.pidx >= 0 {
		spec := m.provs[m.pidx]
		if spec.isProvider() && !spec.isDefault(m.cfg.Provider) {
			if err := config.SaveString("provider", spec.key); err != nil {
				m.saveFailed = err
			} else {
				m.reloadSnapshot()
				m.resultDefaultSet = true
			}
		}
		return m, nil
	}

	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "enter", "esc", " ":
		m.stage = stageMenu
		return m, nil
	}
	return m, nil
}

// refreshVisibleFields recomputes the visible-field index list based on
// the current values map, then keeps the cursor in bounds.
func (m *setupModel) refreshVisibleFields() {
	spec := m.provs[m.pidx]
	m.visible = m.visible[:0]
	for i, f := range spec.fields {
		if f.onlyIf == nil || f.onlyIf(m.values) {
			m.visible = append(m.visible, i)
		}
	}
	if m.fcursor >= len(m.visible) {
		m.fcursor = 0
	}
}

func looksLikeHTTPURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}
