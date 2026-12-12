package ui

// PluginVisHost runs the Plugin visualizers. *plugin.Manager implements it.
// The Visualizer calls it on the UI goroutine, so no method may wait for a
// plugin.
type PluginVisHost interface {
	RenderVis(name string, bands [DefaultSpectrumBands]float64, rows, cols int, frame uint64) string
	InitVis(name string, rows, cols int)
	DestroyVis(name string)
}

// RegisterPluginVisualizers adds Plugin visualizer names so they can be cycled
// through with the v key and selected with ModeByName. host renders the
// active Plugin visualizer, and it runs init and destroy when a Plugin mode is
// selected and deselected. A second registration replaces the first.
func (v *Visualizer) RegisterPluginVisualizers(names []string, host PluginVisHost) {
	// The active Plugin mode leaves the old plugin and enters the new one, so
	// the old plugin gets its destroy and the new one its init.
	activePlugin := v.activeModeSet && v.activeMode >= VisCount
	if activePlugin {
		if driver, ok := v.pluginDriverCache[int(v.activeMode-VisCount)]; ok {
			driver.OnLeave(v)
		}
	}
	v.pluginVisNames = names
	v.pluginHost = host
	clear(v.pluginDriverCache)
	if activePlugin {
		if driver := v.driverFor(v.activeMode); driver != nil {
			driver.OnEnter(v)
		}
	}
}

// pluginModeDriver draws a Plugin visualizer. It runs the init of the plugin
// before the first render after the mode is selected, when the size is
// known, and the destroy when the mode is left after an init.
type pluginModeDriver struct {
	spectrumDriverBase
	index       int
	initPending bool // the mode was selected, and init has not run
	initialized bool // init ran, so the mode needs a destroy when it is left
}

// name returns the plugin name of the driver, or false when the host or the
// name is missing.
func (d *pluginModeDriver) name(v *Visualizer) (string, bool) {
	if v == nil || d.index < 0 || d.index >= len(v.pluginVisNames) || v.pluginHost == nil {
		return "", false
	}
	return v.pluginVisNames[d.index], true
}

func (d *pluginModeDriver) Render(v *Visualizer) string {
	name, ok := d.name(v)
	if !ok {
		return ""
	}
	if d.initPending {
		d.initPending = false
		d.initialized = true
		v.pluginHost.InitVis(name, v.Rows, v.columns())
	}
	return v.pluginHost.RenderVis(name, pluginBands(v.SmoothedBands()), v.Rows, v.columns(), v.frame)
}

// AnalysisSpec reads the audible tap. The latest tap moves only when the
// device takes samples, in jumps of half the speaker buffer, and it runs
// ahead of the sound. A plugin would see a kick early, or miss it between
// two jumps.
func (*pluginModeDriver) AnalysisSpec(*Visualizer) VisAnalysisSpec {
	spec := spectrumAnalysisSpec(DefaultSpectrumBands)
	spec.Tap = VisTapAudible
	return spec
}

func (d *pluginModeDriver) Tick(v *Visualizer, ctx VisTickContext) {
	defaultDriverTick(v, ctx, d.AnalysisSpec(v))
}

func (d *pluginModeDriver) OnEnter(*Visualizer) {
	d.initPending = true
}

func (d *pluginModeDriver) OnLeave(v *Visualizer) {
	d.initPending = false
	if !d.initialized {
		return
	}
	d.initialized = false
	if name, ok := d.name(v); ok {
		v.pluginHost.DestroyVis(name)
	}
}

func pluginBands(src []float64) [DefaultSpectrumBands]float64 {
	var bands [DefaultSpectrumBands]float64
	copy(bands[:], src)
	return bands
}
