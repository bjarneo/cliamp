package model

import (
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/player"
)

func (m *Model) handleThemeFilterKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.filterKey(&m.themePicker.filterList, "theme-picker-filter", msg, m.themeCount(), m.themePickerRecomputeFilter) {
		m.themePickerApply()
		m.themePickerMaybeAdjustScroll(m.effectivePlaylistVisible())
	}
	return nil
}

// handleThemeKey processes key presses while the theme picker is open.
func (m *Model) handleThemeKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.themePicker.filtering {
		return m.handleThemeFilterKey(msg)
	}
	if msg.String() == "esc" && m.themePicker.filter != "" {
		m.themePicker.cancelFilter()
		m.themePickerApply()
		m.themePickerMaybeAdjustScroll(m.effectivePlaylistVisible())
		return nil
	}

	visible := m.effectivePlaylistVisible()
	if stepListCursor(msg.String(), &m.themePicker.cursor, m.themePickerViewCount(), visible) {
		m.themePickerApply()
		m.themePickerMaybeAdjustScroll(visible)
		return nil
	}
	switch msg.String() {
	case "ctrl+x":
		m.toggleExpandedView()
		m.themePickerMaybeAdjustScroll(m.effectivePlaylistVisible())

	case "enter":
		m.themePickerSelect()

	case "/":
		m.themePicker.beginFilter()
		m.themePickerRecomputeFilter()
		return nil

	case "esc", "q", "t":
		m.themePickerCancel()
	}
	return nil
}

func (m *Model) handleVisPickerFilterKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.filterKey(&m.visPicker.filterList, "visualizer-picker-filter", msg, len(m.visPicker.modes), m.visPickerRecomputeFilter) {
		m.visPickerApply()
		m.visPickerMaybeAdjustScroll(m.effectivePlaylistVisible())
	}
	return nil
}

// handleVisPickerKey processes key presses while the visualizer picker is open.
func (m *Model) handleVisPickerKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.visPicker.filtering {
		return m.handleVisPickerFilterKey(msg)
	}
	if msg.String() == "esc" && m.visPicker.filter != "" {
		m.visPicker.cancelFilter()
		m.visPickerApply()
		m.visPickerMaybeAdjustScroll(m.effectivePlaylistVisible())
		return nil
	}

	// The apply can cross VisNone and resize the rows, so fit the scroll after it.
	if stepListCursor(msg.String(), &m.visPicker.cursor, m.visPickerViewCount(), m.effectivePlaylistVisible()) {
		m.visPickerApply()
		m.visPickerMaybeAdjustScroll(m.effectivePlaylistVisible())
		return nil
	}
	switch msg.String() {
	case "ctrl+x":
		m.toggleExpandedView()
		m.visPickerMaybeAdjustScroll(m.effectivePlaylistVisible())

	case "enter":
		m.visPickerSelect()

	case "/":
		m.visPicker.beginFilter()
		m.visPickerRecomputeFilter()
		return nil

	case "esc", "q", "ctrl+v":
		m.visPickerCancel()
	}
	return nil
}

// showDevices lists devices in the picker with the cursor on the active one.
func (m *Model) showDevices(devices []player.AudioDevice) {
	m.devicePicker.devices = devices
	m.devicePicker.cursor = max(slices.IndexFunc(devices, func(d player.AudioDevice) bool { return d.Active }), 0)
	m.deviceMaybeAdjustScroll(m.effectivePlaylistVisible())
}

func (m *Model) deviceMaybeAdjustScroll(visible int) {
	clampScroll(&m.devicePicker.cursor, &m.devicePicker.scroll, len(m.devicePicker.devices), visible)
}

// handleDeviceKey processes key presses while the audio device picker is open.
func (m *Model) handleDeviceKey(msg tea.KeyPressMsg) tea.Cmd {
	visible := m.effectivePlaylistVisible()
	if stepListCursor(msg.String(), &m.devicePicker.cursor, len(m.devicePicker.devices), visible) {
		m.deviceMaybeAdjustScroll(visible)
		return nil
	}
	switch msg.String() {
	case "ctrl+x":
		m.toggleExpandedView()
		m.deviceMaybeAdjustScroll(m.effectivePlaylistVisible())
	case "enter":
		if len(m.devicePicker.devices) > 0 && m.devicePicker.cursor < len(m.devicePicker.devices) {
			dev := m.devicePicker.devices[m.devicePicker.cursor]
			m.devicePicker.visible = false
			return m.switchDevice(dev.Name, nil)
		}
	case "esc", "d", "q":
		m.devicePicker.visible = false
	}
	return nil
}
