package model

import (
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/theme"
)

// pluginEmitState is the last player/queue state emitted to plugins. It lets
// emitPluginEvents diff against the previous Update and fire an event only when
// a value actually changed, regardless of which code path mutated it.
type pluginEmitState struct {
	ready    bool
	shuffle  bool
	repeat   string
	volume   float64
	eqBands  [10]float64
	plCount  int
	plIndex  int
	queueLen int
	theme    theme.Theme
}

// emitPlugin sends a single event to plugins, guarding the nil/has-hooks case
// so callers don't repeat it. Safe to call when no plugins are loaded. It
// publishes the plugin state first, so a hook that reads cliamp.* sees the
// change that the event reports.
func (m *Model) emitPlugin(event string, data map[string]any) {
	if m.pluginMgr == nil || !m.pluginMgr.HasHook(event) {
		return
	}
	m.publishPluginState()
	m.pluginMgr.Emit(event, data)
}

// emitPluginEvents diffs current player/queue state against the last emission
// and fires the corresponding delta events. Called once per Update (after the
// message is handled) so every mutation path is covered from a single site.
//
// Each branch is gated on HasHook so the live-state reads (some of which take
// the speaker lock, e.g. Volume/EQBands) only happen when a plugin is actually
// listening for that event.
func (m *Model) emitPluginEvents() {
	if m.pluginMgr == nil || m.rt == nil || m.rt.pluginEmit == nil {
		return
	}
	pe := m.rt.pluginEmit

	// First call: snapshot current state without emitting so a freshly started
	// app doesn't fire spurious "changed" events.
	if !pe.ready {
		pe.shuffle = m.playlist.Shuffled()
		pe.repeat = m.playlist.Repeat().String()
		pe.volume = m.player.Volume()
		pe.eqBands = m.player.EQBands()
		pe.plCount = m.playlist.Len()
		pe.plIndex = m.playlist.Index()
		pe.queueLen = m.playlist.QueueLen()
		pe.theme = m.activeTheme()
		pe.ready = true
		return
	}

	if m.pluginMgr.HasHook(plugin.EventPlayerMode) {
		shuffle := m.playlist.Shuffled()
		repeat := m.playlist.Repeat().String()
		if shuffle != pe.shuffle || repeat != pe.repeat {
			pe.shuffle, pe.repeat = shuffle, repeat
			m.emitPlugin(plugin.EventPlayerMode, map[string]any{
				"shuffle": shuffle,
				"repeat":  repeat,
			})
		}
	}

	if m.pluginMgr.HasHook(plugin.EventPlayerVolume) {
		if v := m.player.Volume(); v != pe.volume {
			pe.volume = v
			m.emitPlugin(plugin.EventPlayerVolume, map[string]any{"db": v})
		}
	}

	if m.pluginMgr.HasHook(plugin.EventPlayerEQ) {
		if bands := m.player.EQBands(); bands != pe.eqBands {
			pe.eqBands = bands
			m.emitPlugin(plugin.EventPlayerEQ, map[string]any{
				"bands":  bands[:],
				"preset": m.EQPresetName(),
			})
		}
	}

	if m.pluginMgr.HasHook(plugin.EventQueueChange) {
		count, index, qlen := m.playlist.Len(), m.playlist.Index(), m.playlist.QueueLen()
		if count != pe.plCount || index != pe.plIndex || qlen != pe.queueLen {
			pe.plCount, pe.plIndex, pe.queueLen = count, index, qlen
			m.emitPlugin(plugin.EventQueueChange, map[string]any{
				"count":  count,
				"index":  index,
				"queued": qlen,
			})
		}
	}

	// The theme picker previews a theme on each cursor move. Compare after it
	// closes, so a preview and a cancel send no event.
	if !m.themePicker.visible && m.pluginMgr.HasHook(plugin.EventThemeChange) {
		if t := m.activeTheme(); t != pe.theme {
			pe.theme = t
			m.emitPlugin(plugin.EventThemeChange, themeEventData(t))
		}
	}
}

// themeEventData returns the theme.change payload. It has the keys of the
// theme.get result, which are the field names of theme.Theme.
func themeEventData(t theme.Theme) map[string]any {
	return map[string]any{
		"Name":     t.Name,
		"BG":       t.BG,
		"Accent":   t.Accent,
		"BrightFG": t.BrightFG,
		"FG":       t.FG,
		"Green":    t.Green,
		"Yellow":   t.Yellow,
		"Red":      t.Red,
	}
}
