// Package cmd implements interactive subcommands invoked from the CLI.
// setup.go contains the onboarding and provider configuration wizard reachable
// via `cliamp setup [target]`. It guides users through appearance, startup and
// folder preferences, runtime tool checks (ffmpeg and yt-dlp), and all remote
// providers, validating connections where supported and writing updates to
// ~/.config/cliamp/config.toml.
//
// The UI is a standalone Bubbletea+Lipgloss program — separate from the main
// player Model — because setup runs to completion and exits.
package cmd

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/ytdlbin"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
)

// Setup launches the interactive onboarding wizard. Returns nil on clean exit.
func Setup() error {
	return SetupTarget("", "")
}

// SetupTarget launches the interactive onboarding wizard, optionally jumping
// directly to a provider or essentials screen (such as "navidrome", "spotify",
// "appearance", "startup", or "tools") and applying themeName if non-empty.
func SetupTarget(target, themeName string) error {
	return SetupWithPlayer(target, themeName, nil)
}

// SetupWithPlayer lets the CLI start the player after setup releases the terminal.
// An empty provider selects the saved startup source.
func SetupWithPlayer(target, themeName string, start func(string) error) error {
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
	// The sign-in prompts on the terminal, so it runs after the wizard exits
	// and gives the terminal back.
	sm, ok := final.(*setupModel)
	if ok && sm.launch && start != nil {
		source := ""
		if sm.stage == stageResult {
			source = sm.provs[sm.pidx].key
		}
		return start(source)
	}
	if !ok || !sm.signInRequested || sm.signInAction == nil {
		return nil
	}
	fmt.Fprintln(os.Stderr, "Connecting to Telegram...")
	if err := sm.signInAction(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "Sign-in failed: %v\nRun cliamp and it will ask again.\n", err)
		return nil
	}
	fmt.Fprintln(os.Stderr, "Signed in. Start cliamp when you are ready.")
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
	stageChats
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
	menuBeforeFilter int

	// general onboarding screens
	appearance appearanceState
	startup    startupState
	toolsView  toolsState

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

	// chat picker
	chatItems   []chatOption
	chatChecked map[int]bool
	chatCursor  int
	chatErr     error
	chatWarn    error
	chatLoading bool
	chatLoadGen uint64            // identifies the active chat load request
	chatTouched bool              // the user toggled something in the checklist
	chatNote    string            // one-line feedback about the selection
	chatNames   map[string]string // peer key -> title, for the form summary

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

	// sign-in offered after a successful save (Telegram)
	signInLabel     string
	signInAction    func(context.Context) error
	signInRequested bool
}

func newSetupModel() *setupModel {
	return newSetupModelWithTheme("")
}

func newSetupModelWithTheme(themeName string) *setupModel {
	cfgPath, _ := config.Path()
	provs := providers()
	m := &setupModel{
		provs:    provs,
		stage:    stageMenu,
		pidx:     -1,
		values:   map[string]string{},
		rawCache: map[string]map[string]string{},
		cfgPath:  cfgPath,
	}
	m.menuEntries = buildMenuEntries(provs)
	m.reloadSnapshot()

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
		entries[i].keywords += " " + strings.ToLower(entries[i].title)
	}
	for i, p := range provs {
		kw := strings.ToLower(p.key + " " + p.section + " " + p.name + " " + p.category.label() + " " + strings.Join(p.aliases, " ") + " " + p.summaryLine)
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
		if p.configured != nil && p.configured(m.cfg) {
			n++
		}
	}
	return n
}

// openTarget jumps straight into the named provider or essentials screen.
func (m *setupModel) openTarget(target string) error {
	key := strings.ToLower(strings.TrimSpace(target))
	switch key {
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
	for i, p := range m.provs {
		if key == p.key || key == p.section || slices.Contains(p.aliases, key) {
			for mi, e := range m.menuEntries {
				if e.kind == menuProvider && e.provIdx == i {
					m.menuCursor = mi
					break
				}
			}
			m.startProvider(i)
			return nil
		}
	}
	var names []string
	names = append(names, "appearance", "startup", "tools")
	for _, p := range m.provs {
		names = append(names, p.key)
	}
	return fmt.Errorf("unknown setup target %q (available: %s)", target, strings.Join(names, ", "))
}

func (m *setupModel) Init() tea.Cmd {
	size := func() tea.Msg { return tea.RequestWindowSize() }
	if m.stage == stageAppearance {
		return tea.Batch(size, m.appearance.tick())
	}
	return size
}

// ----- Messages ----------------------------------------------------------

// validateDoneMsg is the result of a probe. found holds each key that the
// probe added or changed in its copy of the form values, such as the NetEase
// user_id.
type validateDoneMsg struct {
	gen   uint64
	err   error
	found map[string]string
}

type spinTickMsg struct{}

func spinTickCmd() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg { return spinTickMsg{} })
}

func runValidateCmd(gen uint64, spec providerSpec, values map[string]string) tea.Cmd {
	return func() tea.Msg {
		if spec.validate == nil {
			return validateDoneMsg{gen: gen}
		}
		before := maps.Clone(values)
		err := spec.validate(values)
		found := make(map[string]string)
		for k, v := range values {
			if old, ok := before[k]; !ok || old != v {
				found[k] = v
			}
		}
		return validateDoneMsg{gen: gen, err: err, found: found}
	}
}

type chatsLoadedMsg struct {
	gen     uint64
	options []chatOption
	checked map[int]bool
	err     error
	warn    error
}

func loadChatsCmd(gen uint64, spec providerSpec, values map[string]string) tea.Cmd {
	return func() tea.Msg {
		pick, err := spec.pickChats(values)
		if err != nil {
			return chatsLoadedMsg{gen: gen, err: err}
		}
		return chatsLoadedMsg{gen: gen, options: pick.options, checked: checkedChats(pick.options, pick.selected), warn: pick.warn}
	}
}

// checkedChats marks the options that the configured ids select. It matches
// by kind and number, so a stored access hash that went stale still matches.
func checkedChats(options []chatOption, selected []string) map[int]bool {
	wanted := make(map[string]struct{}, len(selected))
	for _, id := range selected {
		if key := chatKey(id); key != "" {
			wanted[key] = struct{}{}
		}
	}
	checked := make(map[int]bool, len(wanted))
	for i, option := range options {
		if key := chatKey(option.ID); key != "" {
			if _, ok := wanted[key]; ok {
				checked[i] = true
			}
		}
	}
	return checked
}

// chatKey reduces a peer id to kind:number, ignoring a stale access hash.
func chatKey(id string) string {
	parts := strings.Split(strings.TrimSpace(id), ":")
	if len(parts) < 2 {
		return ""
	}
	switch parts[0] {
	case "u", "ch":
		if len(parts) != 3 {
			return ""
		}
	case "c":
		if len(parts) != 2 {
			return ""
		}
	default:
		return ""
	}
	for _, part := range parts[1:] {
		if _, err := strconv.ParseInt(part, 10, 64); err != nil {
			return ""
		}
	}
	return parts[0] + ":" + parts[1]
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
		if m.stage == stageValidating || (m.stage == stageChats && m.chatLoading) {
			m.spinFrame++
			return m, spinTickCmd()
		}
		return m, nil

	case chatsLoadedMsg:
		if m.stage != stageChats || msg.gen != m.chatLoadGen {
			return m, nil
		}
		m.chatLoading = false
		m.chatItems = msg.options
		m.chatChecked = msg.checked
		if m.chatChecked == nil {
			m.chatChecked = map[int]bool{}
		}
		m.chatErr, m.chatWarn = msg.err, msg.warn
		m.chatCursor = 0
		m.chatNames = make(map[string]string, len(msg.options))
		for _, option := range msg.options {
			if key := chatKey(option.ID); key != "" {
				m.chatNames[key] = option.Name
			}
		}
		return m, nil

	case validateDoneMsg:
		if m.stage != stageValidating || msg.gen != m.validateGen {
			return m, nil
		}
		return m.onValidateDone(msg.err, msg.found)

	case plexAuthStartedMsg, plexAuthApprovedMsg, plexAuthDoneMsg, plexSignOutDoneMsg, plexDiscardDoneMsg:
		return m.plexUpdate(msg)

	case soloistInstallDoneMsg, soloistPairDoneMsg:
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
		if field.key == keyPickChats {
			return m, nil
		}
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
	case stageChats:
		return m.chatsKey(msg)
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
	q := strings.ToLower(strings.TrimSpace(m.menuFilter))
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
			if spec.configured != nil && spec.configured(m.cfg) {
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
			if spec.canDisable && spec.configured != nil && spec.configured(m.cfg) {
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
	m.signInLabel, m.signInAction, m.signInRequested = "", nil, false
	m.chatLoadGen++
	m.chatItems, m.chatChecked, m.chatCursor, m.chatErr, m.chatWarn, m.chatLoading = nil, nil, 0, nil, nil, false
	m.chatTouched, m.chatNote = false, ""
	m.chatNames = nil
	m.resetPlex()
	m.resetSoloist()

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

	// The chats field can open a checklist of the account dialogs.
	if field.key == "chats" && m.provs[m.pidx].pickChats != nil && msg.String() == "ctrl+p" {
		return m.openChats()
	}
	if field.key == keyPickChats {
		switch {
		case msg.Code == tea.KeyEnter:
			return m.openChats()
		case msg.Code == tea.KeySpace, msg.Code == tea.KeyBackspace, len(msg.Text) > 0:
			return m, nil
		}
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
			m.stage = stageConfirm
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

const chatPageSize = 12

// chatsKey drives the chat checklist: space toggles, a and n mark everything
// or nothing, and enter writes the picked ids into the chats field.
func (m *setupModel) chatsKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.chatLoading {
		if msg.String() == "esc" {
			m.chatLoadGen++
			m.chatLoading = false
			m.stage = stageForm
		}
		return m, nil
	}
	switch msg.String() {
	case "esc", "q":
		m.stage = stageForm
	case "up", "k", "ctrl+p":
		if m.chatCursor > 0 {
			m.chatCursor--
		}
	case "down", "j", "ctrl+n":
		if m.chatCursor < len(m.chatItems)-1 {
			m.chatCursor++
		}
	case "pgup", "ctrl+u":
		m.chatCursor = max(0, m.chatCursor-chatPageSize)
	case "pgdown", "ctrl+d":
		if n := len(m.chatItems); n > 0 {
			m.chatCursor = min(n-1, m.chatCursor+chatPageSize)
		}
	case "home", "g":
		m.chatCursor = 0
	case "end", "G":
		if n := len(m.chatItems); n > 0 {
			m.chatCursor = n - 1
		}
	case " ", "space":
		if len(m.chatItems) > 0 {
			m.chatChecked[m.chatCursor] = !m.chatChecked[m.chatCursor]
			m.chatTouched = true
			m.chatNote = ""
		}
	case "a":
		for i := range m.chatItems {
			m.chatChecked[i] = true
		}
		m.chatTouched = true
		m.chatNote = ""
	case "n":
		m.chatChecked = map[int]bool{}
		m.chatTouched = true
		m.chatNote = ""
	case "enter":
		m.applyChats()
	}
	return m, nil
}

// applyChats writes the checked ids into the chats field. Picking every chat
// means no filter, so the field stays empty and chats created later appear too.
func (m *setupModel) applyChats() {
	if len(m.chatItems) == 0 {
		m.stage = stageForm
		return
	}
	if !m.chatTouched {
		m.chatNote = "Nothing selected yet: space marks a chat, a marks all, n removes the filter."
		return
	}
	m.chatNote = ""
	selected := make([]string, 0, len(m.chatChecked))
	for i, option := range m.chatItems {
		if m.chatChecked[i] {
			selected = append(selected, option.ID)
		}
	}
	if len(selected) == len(m.chatItems) {
		m.values["chats"] = ""
	} else {
		m.values["chats"] = strings.Join(selected, ", ")
	}
	if err := m.saveSection(); err != nil {
		m.chatNote = "Not saved: " + err.Error()
	} else {
		m.chatNote = "Selection saved."
		m.prefilled = maps.Clone(m.values)
		m.reloadSnapshot()
	}
	spec := m.provs[m.pidx]
	if m.fcursor < len(m.visible)-1 && spec.fields[m.visible[m.fcursor]].key == keyPickChats {
		m.fcursor++
	}
	m.stage = stageForm
}

// openChats starts the chat checklist.
func (m *setupModel) openChats() (tea.Model, tea.Cmd) {
	spec := m.provs[m.pidx]
	if spec.pickChats == nil {
		return m, nil
	}
	m.chatLoadGen++
	gen := m.chatLoadGen
	m.stage = stageChats
	m.chatLoading = true
	m.chatErr, m.chatWarn = nil, nil
	m.chatCursor = 0
	m.chatTouched = false
	return m, tea.Batch(spinTickCmd(), loadChatsCmd(gen, spec, maps.Clone(m.values)))
}

// chatsSummary says how many chats the field will keep.
func (m *setupModel) chatsSummary() string {
	note := m.chatNote
	summary := m.chatsSelection()
	if note == "" {
		return summary
	}
	if summary == "" {
		return note
	}
	return note + " " + summary
}

// chatsSelection describes the chats the field holds.
func (m *setupModel) chatsSelection() string {
	chats := setupChats(m.values["chats"])
	if len(chats) == 0 {
		return "No filter: every chat, group and bot."
	}
	if len(chats) == 1 {
		if name := m.chatNames[chatKey(chats[0])]; name != "" {
			return "1 chat selected: " + name + "."
		}
		return "1 chat selected."
	}
	names := make([]string, 0, len(chats))
	for _, chat := range chats {
		name := m.chatNames[chatKey(chat)]
		if name == "" {
			return fmt.Sprintf("%d chats selected.", len(chats))
		}
		names = append(names, name)
	}
	if len(names) <= 3 {
		return fmt.Sprintf("%d chats selected: %s.", len(names), strings.Join(names, ", "))
	}
	return fmt.Sprintf("%d chats selected.", len(names))
}

func (m *setupModel) saveSection() error {
	spec := m.provs[m.pidx]
	if spec.extraValidate != nil {
		if err := spec.extraValidate(m.values); err != nil {
			return err
		}
	}
	return config.SaveSection(spec.section, spec.body(m.values), spec.owned)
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

// confirmKey handles the save-on-exit question.
func (m *setupModel) confirmKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y", "enter":
		return m.submitForm()
	case "n", "N":
		m.revealSecrets = false
		m.clearFormErr()
		m.stage = stageMenu
		return m, nil
	case "esc":
		m.stage = stageForm
	}
	return m, nil
}

// disableConfirmKey handles disabling a configured opt-in/section provider.
func (m *setupModel) disableConfirmKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch strings.ToLower(msg.String()) {
	case "y", "enter":
		spec := m.provs[m.pidx]
		if err := config.SaveSection(spec.section, []config.KeyValue{rawKV("enabled", "false")}, nil); err != nil {
			m.menuError = fmt.Errorf("disable %s: %w", spec.name, err)
		} else {
			m.reloadSnapshot()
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
		if f.required && strings.TrimSpace(v) == "" {
			err = fmt.Errorf("%s is required", f.label)
		} else if name, ok := config.EnvRef(v); ok && os.Getenv(name) == "" {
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
		if !isRef {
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

// onValidateDone takes the keys that the probe found into the form values,
// so the save writes them. A key that holds a $NAME or ${NAME} value keeps
// that reference.
func (m *setupModel) onValidateDone(err error, found map[string]string) (tea.Model, tea.Cmd) {
	for k, v := range found {
		if _, ok := config.EnvRef(m.values[k]); !ok {
			m.values[k] = v
		}
	}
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
	body := spec.body(m.values)
	if err := config.SaveSection(spec.section, body, spec.owned); err != nil {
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
	m.resultDisabled = isDisabledBody(body)
	m.resultText = fmt.Sprintf("Saved [%s] section.", spec.section)
	if m.resultDisabled {
		m.resultText = fmt.Sprintf("Disabled [%s] section.", spec.section)
	} else if spec.summary != nil {
		if note := spec.summary(m.values); note != "" {
			m.resultText = fmt.Sprintf("Saved [%s] section (%s).", spec.section, note)
		}
	}
	m.signInLabel, m.signInAction = "", nil
	if spec.signIn != nil && !warn && !m.resultDisabled {
		m.signInLabel, m.signInAction = spec.signIn(m.values)
	}
	return nil
}

func isDisabledBody(body []config.KeyValue) bool {
	for _, kv := range body {
		if kv.Key == "enabled" && strings.EqualFold(strings.TrimSpace(kv.Value), "false") {
			return true
		}
	}
	return false
}

func (m *setupModel) canOpenProvider() bool {
	return m.canLaunch && !m.resultDisabled && !m.awaitingSave && !m.resultWarning && m.resultNote == "" && m.resultErr == nil && m.saveFailed == nil &&
		m.signInAction == nil && m.pidx >= 0 && m.provs[m.pidx].configured != nil && m.provs[m.pidx].configured(m.cfg)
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

	if m.signInAction != nil && strings.ToLower(msg.String()) == "s" {
		m.signInRequested = true
		return m, tea.Quit
	}

	if strings.ToLower(msg.String()) == "d" &&
		!m.resultDisabled && !m.resultDefaultSet && m.resultErr == nil && m.saveFailed == nil && m.pidx >= 0 {
		spec := m.provs[m.pidx]
		if !strings.EqualFold(m.cfg.Provider, spec.key) {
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
	return u.Scheme == "http" || u.Scheme == "https"
}
