package model

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/bjarneo/cliamp/internal/fuzzy"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/charmbracelet/x/ansi"
)

// keymapEntry is a row in the Ctrl+K overlay. Rows with `divider = true` are
// unselectable section headers (e.g. "— plugins —").
type keymapEntry struct {
	key, action string
	divider     bool
	// run is the key that Enter sends to run the entry. When run is empty,
	// Enter shows hint instead.
	run, hint string
}

// keyCodes holds the named keys that commands and plugins bind.
var keyCodes = map[string]rune{
	"enter": tea.KeyEnter, "esc": tea.KeyEscape, "tab": tea.KeyTab, "space": tea.KeySpace,
	"backspace": tea.KeyBackspace, "delete": tea.KeyDelete, "insert": tea.KeyInsert,
	"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight,
	"home": tea.KeyHome, "end": tea.KeyEnd, "pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown,
	"f1": tea.KeyF1, "f2": tea.KeyF2, "f3": tea.KeyF3, "f4": tea.KeyF4, "f5": tea.KeyF5, "f6": tea.KeyF6,
	"f7": tea.KeyF7, "f8": tea.KeyF8, "f9": tea.KeyF9, "f10": tea.KeyF10, "f11": tea.KeyF11, "f12": tea.KeyF12,
}

// keyPressFor builds a key press whose String value is key, such as "a",
// "ctrl+x" or "shift+left". It returns false when it cannot build one.
func keyPressFor(key string) (tea.KeyPressMsg, bool) {
	var msg tea.KeyPressMsg
	name := key
	for {
		mod, rest, found := strings.Cut(name, "+")
		if !found || mod == "" || rest == "" {
			break
		}
		switch mod {
		case "ctrl":
			msg.Mod |= tea.ModCtrl
		case "alt":
			msg.Mod |= tea.ModAlt
		case "shift":
			msg.Mod |= tea.ModShift
		default:
			return tea.KeyPressMsg{}, false
		}
		name = rest
	}
	if code, ok := keyCodes[name]; ok {
		msg.Code = code
		if code == tea.KeySpace && msg.Mod == 0 {
			msg.Text = " "
		}
	} else if r, size := utf8.DecodeRuneInString(name); r != utf8.RuneError && size == len(name) {
		msg.Code = r
		if msg.Mod == 0 {
			msg.Text = name
		}
	} else {
		return tea.KeyPressMsg{}, false
	}
	return msg, msg.String() == key
}

// ReservedKeys returns a fresh copy of every key described by commandRegistry.
// It is handed to the Wasm plugin manager at startup so plugins cannot shadow
// a core action or an active text field.
func ReservedKeys() map[string]bool {
	out := make(map[string]bool)
	for _, command := range commandRegistry {
		for _, key := range command.Keys {
			out[key] = true
		}
	}
	return out
}

// The sections of a keymap row. The overlay groups its rows by them.
const (
	keymapSectionCurrent = "current"
	keymapSectionMain    = "main"
	keymapSectionPlugins = "plugins"
)

// keymapRow is one command of the keymap, in the form that the overlay and
// keymap.get share. keys are the key names that a client can send. run is
// the key that Enter sends. When run is empty, Enter shows hint instead.
type keymapRow struct {
	keys      []string
	label     string
	action    string
	section   string
	run, hint string
}

// keymapRows is the one walk over the commands that the keymap lists. It
// returns the rows of the screen that opened Ctrl+K, then the global player
// and library commands, then the plugin key bindings. The overlay and
// keymap.get both read it, so they cannot drift.
func (m Model) keymapRows() []keymapRow {
	if _, rows, ok := m.pluginUI(); ok {
		return rows
	}
	m = m.underKeymap()
	if prompt := m.promptCommands(); prompt != nil {
		rows := make([]keymapRow, 0, len(prompt))
		for _, command := range prompt {
			rows = append(rows, keymapRow{keys: command.Keys, label: command.KeyLabel, action: command.Label, section: keymapSectionCurrent, run: command.runKey()})
		}
		return rows
	}
	rows := make([]keymapRow, 0, len(commandRegistry)+6)
	seen := make(map[string]bool)
	mode, screen := m.keymapContext()
	add := func(command commandSpec, section string) {
		label := command.label(&m)
		id := command.KeyLabel + "\x00" + label
		if seen[id] {
			return
		}
		seen[id] = true
		row := keymapRow{keys: command.Keys, label: command.KeyLabel, action: label, section: section}
		switch run := command.runKey(); {
		case command.Mode&mode == 0:
			row.hint = label + " is not available in " + screen + "."
		case run == "":
			row.hint = "Close the keymap. Then press " + command.KeyLabel + "."
		default:
			row.run = run
		}
		rows = append(rows, row)
	}

	if mode != commandModeMain {
		for _, command := range commandRegistry {
			if command.Mode != commandModeAny && (command.Keymap || command.ContextHelp) && command.enabled(&m) && command.Mode&mode != 0 {
				add(command, keymapSectionCurrent)
			}
		}
	}
	for _, command := range commandRegistry {
		if command.Keymap && command.Mode&commandModeMain != 0 && command.enabled(&m) {
			add(command, keymapSectionMain)
		}
	}
	if mode != commandModeMain || m.pluginMgr == nil {
		return rows
	}
	for _, b := range m.pluginMgr.KeyBindings() {
		action := b.Description
		if b.Plugin != "" {
			action += "  (" + b.Plugin + ")"
		}
		rows = append(rows, keymapRow{keys: []string{b.Key}, label: b.Key, action: action, section: keymapSectionPlugins, run: b.Key})
	}
	return rows
}

// buildKeymapEntries lays the keymap rows out for the Ctrl+K overlay, with a
// title before each section. The result is cached on open so navigation
// (which calls keymapCount many times per frame) is allocation-free.
func (m Model) buildKeymapEntries() []keymapEntry {
	rows := m.keymapRows()
	mode, screen := m.keymapContext()
	_, _, plugin := m.pluginUI()
	prompt := plugin || m.underKeymap().promptCommands() != nil
	out := make([]keymapEntry, 0, len(rows)+3)
	if !prompt && mode != commandModeMain {
		out = append(out, keymapEntry{action: "— current: " + screen + " —", divider: true})
	}
	section := keymapSectionCurrent
	for _, row := range rows {
		if row.section != section {
			section = row.section
			switch {
			case prompt:
			case section == keymapSectionMain && mode != commandModeMain:
				out = append(out, keymapEntry{action: "— player & library —", divider: true})
			case section == keymapSectionPlugins:
				out = append(out, keymapEntry{action: "— plugins —", divider: true})
			}
		}
		out = append(out, keymapEntry{key: row.label, action: row.action, run: row.run, hint: row.hint})
	}
	if !prompt && mode != commandModeMain && section == keymapSectionCurrent {
		// No main row followed, but the overlay still shows its second title.
		out = append(out, keymapEntry{action: "— player & library —", divider: true})
	}
	return out
}

// keymapContext returns the command context that the keymap lists: the one
// under the keymap itself.
func (m Model) keymapContext() (commandMode, string) {
	under := m.underKeymap()
	return under.commandContext()
}

// underKeymap returns a copy of the model as it was when the keymap opened.
// The copy has no keymap, so the prompts and the contexts are the ones that
// the user saw before Ctrl+K.
func (m Model) underKeymap() Model {
	if m.keymap.returnFullVis {
		m.fullVis = true
	}
	m.keymap.visible = false
	return m
}

// The ids and labels of the screens that a Wasm plugin opens. A plugin can
// set its own title, so the labels are fixed text.
const (
	pluginScreenID    = "plugin_screen"
	pluginSelectID    = "plugin_selector"
	pluginScreenLabel = "Plugin Screen"
	pluginSelectLabel = "Plugin Selector"
)

// pluginUIIDs maps each Model field that holds a plugin screen to its id. A
// test fails when a new plugin screen field has no id here.
var pluginUIIDs = map[string]string{
	"pluginScreen": pluginScreenID,
	"pluginSelect": pluginSelectID,
}

// pluginUI reports an open plugin screen or selector. handleKey sends every
// key to it before the global keys, except Ctrl+C, which quits cliamp. So
// the rows are the keys that the plugin screen handles and nothing else.
func (m *Model) pluginUI() (ipc.Screen, []keymapRow, bool) {
	row := func(label, action string, keys ...string) keymapRow {
		return keymapRow{keys: keys, label: label, action: action, section: keymapSectionCurrent}
	}
	quit := row("Ctrl+C", "Quit", "ctrl+c")
	switch {
	case m.pluginScreen != nil:
		return ipc.Screen{ID: pluginScreenID, Label: pluginScreenLabel}, []keymapRow{
			row("Esc", "Cancel", "esc"),
			row("Tab", "Next field", "tab"),
			row("Shift+Tab", "Previous field", "shift+tab"),
			row("Enter", "Next field or submit", "enter"),
			row("Up", "Previous row", "up"),
			row("Down", "Next row", "down"),
			quit,
		}, true
	case m.pluginSelect != nil:
		return ipc.Screen{ID: pluginSelectID, Label: pluginSelectLabel}, []keymapRow{
			row("Esc", "Cancel", "esc", "q"),
			row("Enter", "Select", "enter", "space"),
			row("Up", "Previous option", "up", "k"),
			row("Down", "Next option", "down", "j"),
			row("Home", "First option", "home"),
			row("End", "Last option", "end"),
			quit,
		}, true
	}
	return ipc.Screen{}, nil, false
}

// The printable help key belongs to the active text field or confirmation.
// Ctrl+K is available even there.
func (m Model) questionHelpAvailable() bool {
	if m.promptCommands() != nil {
		return false
	}
	mode, _ := m.commandContext()
	switch mode {
	case commandModeNetSearch:
		return m.netSearch.screen == netSearchResults
	case commandModeSearchOverlay:
		return m.searchOverlay.screen == searchOverlayResults || m.searchOverlay.screen == searchOverlayPlaylist
	case commandModeFileBrowser, commandModeNavBrowser, commandModePlaylistManager, commandModePlaylistManagerDirs, commandModeQueue:
		return true
	case commandModeMain, commandModeEQ, commandModeVolume, commandModeShuffle, commandModeRepeat, commandModeSort, commandModeSpeed,
		commandModeProvider, commandModeProviderPill, commandModePlaylistPicker, commandModeLyrics, commandModeThemePicker, commandModeVisPicker,
		commandModeDevicePicker, commandModeInfo, commandModeSubs, commandModeFullVis:
		return true
	}
	return false
}

// commandContext returns the command mode and the screen name of what owns
// the keys: the top overlay, or else the focused control of the main screen.
// The help line and the keymap both use it.
func (m *Model) commandContext() (commandMode, string) {
	if spec, ok := m.topOverlay(); ok && spec.context != nil {
		return spec.context(m)
	}

	switch m.focus {
	case focusProvider:
		if m.provSearch.active {
			return commandModeProviderSearch, "Provider Filter"
		}
		return commandModeProvider, "Provider"
	case focusEQ:
		return commandModeEQ, "Equalizer"
	case focusVolume:
		return commandModeVolume, "Volume"
	case focusShuffle:
		return commandModeShuffle, "Shuffle"
	case focusRepeat:
		return commandModeRepeat, "Repeat"
	case focusSort:
		return commandModeSort, "Sort"
	case focusSpeed:
		return commandModeSpeed, "Speed"
	case focusProvPill:
		return commandModeProviderPill, "Source"
	default:
		return commandModeMain, "Playlist"
	}
}

// ipcScreen returns the screen or overlay that owns the keyboard now, for
// the IPC state. While the keymap is open, the keymap owns the keyboard.
func (m *Model) ipcScreen() ipc.Screen {
	if screen, _, ok := m.pluginUI(); ok {
		return screen
	}
	mode, label := m.commandContext()
	return ipc.Screen{ID: commandModeIDs[mode], Label: label}
}

// ipcKeymap returns the keymap.get result: the screen that the keymap lists
// and its rows. When the keymap is open, that is the screen under it.
func (m Model) ipcKeymap() ipc.Keymap {
	mode, label := m.keymapContext()
	screen := ipc.Screen{ID: commandModeIDs[mode], Label: label}
	if plugin, _, ok := m.pluginUI(); ok {
		screen = plugin
	}
	result := ipc.Keymap{Screen: screen, Items: []ipc.KeymapRow{}}
	for _, row := range m.keymapRows() {
		result.Items = append(result.Items, ipc.KeymapRow{Keys: slices.Clone(row.keys), Label: row.label, Action: row.action, Section: row.section})
	}
	return result
}

func (m *Model) keymapCount() int {
	return m.keymap.viewCount(len(m.keymap.entries))
}

// keymapHeaderLine renders the keymap's single-line header for the playlist
// region: the filter prompt while searching/filtered, otherwise a labeled
// separator with the match count.
func (m Model) keymapHeaderLine() string {
	if m.keymap.isFiltered() {
		return m.filterHeader("Filter: Keymap", "keymap", m.keymap.filter, fmt.Sprintf("%d/%d", m.keymapCount(), len(m.keymap.entries)))
	}
	return sepHeaderN("Keymap", m.keymap.cursor+1, len(m.keymap.entries), m.layout.panelWidth)
}

// keymapMaybeAdjustScroll keeps the cursor visible in the current keymap window.
func (m *Model) keymapMaybeAdjustScroll(visible int) {
	m.skipKeymapDividers(1)
	clampScroll(&m.keymap.cursor, &m.keymap.scroll, m.keymapCount(), visible)
}

// Section titles take up space but cannot receive focus or run a command.
func (m *Model) skipKeymapDividers(step int) {
	n := m.keymapCount()
	for range n {
		entry, ok := m.selectedKeymapEntry()
		if !ok || !entry.divider {
			return
		}
		m.keymap.cursor = (m.keymap.cursor + step + n) % n
	}
}

// openKeymap resets the keymap state and shows it. Snapshots plugin bindings
// once so the render/navigation code doesn't re-query the plugin manager.
func (m *Model) openKeymap() {
	m.keymap.filterList = filterList{}
	m.keymap.returnFullVis = m.fullVis
	m.keymap.entries = m.buildKeymapEntries()
	m.fullVis = false
	m.keymap.visible = true
	// The keymap now renders in the playlist region; recompute chrome so its
	// header/help are reflected in the visible-row budget, then fit the cursor.
	m.refreshChrome()
	m.applyHeightMode()
	m.keymapMaybeAdjustScroll(m.effectivePlaylistVisible())
}

// closeKeymap hides the keymap, clears its filter state, and restores playlist
// sizing after the inline header and help line are dismissed.
func (m *Model) closeKeymap() {
	m.keymap.visible = false
	m.fullVis = m.keymap.returnFullVis
	m.keymap.returnFullVis = false
	m.keymap.clearFilter()
	m.refreshChrome()
	m.applyHeightMode()
	m.adjustScroll()
}

func (m *Model) handleKeymapSearchKey(msg tea.KeyPressMsg) tea.Cmd {
	m.filterKey(&m.keymap.filterList, "keymap", msg, len(m.keymap.entries), m.updateKeymapFilter)
	m.keymapMaybeAdjustScroll(m.effectivePlaylistVisible())
	return nil
}

// handleKeymapKey processes key presses while the keymap overlay is open.
func (m *Model) handleKeymapKey(msg tea.KeyPressMsg) tea.Cmd {
	if msg.String() == "ctrl+k" {
		m.closeKeymap()
		return nil
	}
	if m.keymap.filtering {
		return m.handleKeymapSearchKey(msg)
	}

	key := msg.String()
	if key == "esc" && m.keymap.filter != "" {
		m.keymap.cancelFilter()
		m.keymapMaybeAdjustScroll(m.effectivePlaylistVisible())
		return nil
	}
	if (key == "up" || key == "k") && m.keymap.filter != "" && m.keymap.cursor == 0 {
		m.keymap.filtering = true
		return nil
	}
	visible := m.effectivePlaylistVisible()
	if stepListCursor(key, &m.keymap.cursor, m.keymapCount(), visible) {
		if key == "up" || key == "k" || key == "ctrl+p" || ((key == "pgup" || key == "ctrl+u") && m.keymap.cursor > 0) {
			m.skipKeymapDividers(-1)
		}
		m.keymapMaybeAdjustScroll(visible)
		return nil
	}
	switch key {
	case "esc", "?", "q":
		m.closeKeymap()

	case "/":
		m.keymap.beginFilter()
		m.updateKeymapFilter()
		return nil

	case "ctrl+x":
		m.toggleExpandedView()
		m.keymapMaybeAdjustScroll(m.effectivePlaylistVisible())

	case "backspace", "h":
		if m.keymap.filter != "" {
			m.keymap.cancelFilter()
			m.keymapMaybeAdjustScroll(visible)
		} else {
			m.closeKeymap()
		}

	case "enter", "l":
		return m.runKeymapEntry()
	}

	return nil
}

// selectedKeymapEntry returns the entry under the keymap cursor.
func (m *Model) selectedKeymapEntry() (keymapEntry, bool) {
	idx, ok := m.keymap.rawIndex(m.keymap.cursor, len(m.keymap.entries))
	if !ok {
		return keymapEntry{}, false
	}
	return m.keymap.entries[idx], true
}

// runKeymapEntry runs the selected command. It closes the keymap and sends
// the command key to handleKey, so the command acts as if the user pressed
// the key on the screen that opened the keymap. An entry that one key press
// cannot run keeps the keymap open and shows its hint.
func (m *Model) runKeymapEntry() tea.Cmd {
	entry, ok := m.selectedKeymapEntry()
	if !ok || entry.divider {
		return nil
	}
	msg, ok := keyPressFor(entry.run)
	if !ok {
		hint := entry.hint
		if hint == "" {
			hint = "Close the keymap. Then press " + entry.key + "."
		}
		m.status.Warning(hint, statusTTLMedium)
		return nil
	}
	m.closeKeymap()
	return m.handleKey(msg)
}

// updateKeymapFilter rebuilds the filtered indices and clamps the cursor. An
// empty query keeps every entry. A query skips the section dividers.
func (m *Model) updateKeymapFilter() {
	query := fuzzy.Fold(m.keymap.filter)
	m.keymap.recompute(len(m.keymap.entries), func(i int) bool {
		e := m.keymap.entries[i]
		if query == "" {
			return true
		}
		return !e.divider && (strings.Contains(fuzzy.Fold(e.key), query) ||
			strings.Contains(fuzzy.Fold(e.action), query))
	})
}

// renderKeymapList renders the keymap entries for the playlist region while the
// keymap is open. The header and help line are supplied by the main layout
// (renderPlaylistHeader / renderHelp), mirroring renderVisPickerList.
func (m Model) renderKeymapList() string {
	budget := m.effectivePlaylistVisible()
	if budget <= 0 {
		return ""
	}

	total := len(m.keymap.entries)
	count := m.keymap.viewCount(total)
	if count == 0 {
		msg := "(empty)"
		if m.keymap.filter != "" {
			msg = "No matches"
		}
		return strings.Join(fitLines([]string{dimStyle.Render("  " + msg)}, budget), "\n")
	}

	lines := make([]string, 0, budget)
	for i := m.keymap.scroll; i < count && len(lines) < budget; i++ {
		raw, ok := m.keymap.rawIndex(i, total)
		if !ok {
			continue
		}
		entry := m.keymap.entries[raw]
		if entry.divider {
			lines = append(lines, dimStyle.Render("  "+entry.action))
			continue
		}
		// Align actions by terminal cells, also for plugin keys.
		keyWidth := min(20, max(10, m.helpWidth()/3))
		key := terminalText(entry.key)
		gap := max(1, keyWidth-ansi.StringWidth(key)+1)
		line := truncate(key+repeatSpaces(gap)+terminalText(entry.action), m.helpWidth()-2)
		line = markMatches(line, m.keymap.filter)
		if m.keymap.filtering {
			lines = append(lines, dimStyle.Render("  "+line))
		} else {
			lines = append(lines, m.cursorLine(line, i == m.keymap.cursor))
		}
	}
	return strings.Join(padLines(lines, budget, len(lines)), "\n")
}
