package model

import (
	"github.com/bjarneo/cliamp/ui"
)

type layoutTier int

const (
	layoutTooSmall layoutTier = iota
	layoutMinimal
	layoutCompact
	layoutFull
)

type layoutInputs struct {
	width          int
	height         int
	paddingH       int
	paddingV       int
	paddingSet     bool
	fullVis        bool
	pureVis        bool
	visRows        int
	hideSettings   bool
	hideHelpBar    bool
	showMetadata   bool
	heightExpanded bool
	simplified     bool
	headless       bool
	contentFirst   bool
	bottomStatus   bool
	visDisabled    bool
	screen         topLevelScreen
	providerCount  int
	paneGen        uint64
}

type frameLayout struct {
	tier               layoutTier
	frameWidth         int
	panelWidth         int
	paddingH           int
	paddingV           int
	fixedRows          int
	footerRows         int
	bodyRows           int
	visualizerRows     int
	baseVisualizerRows int
	fullVisualizerRows int
	builtinVisCols     int
	// twoColumn splits the body region into the playlist (left) and the
	// settings pane (right); the two widths are zero when it is off.
	twoColumn     bool
	playlistWidth int
	settingsWidth int
	// closedSettings is the same full-tier playback screen with the pane shut:
	// source and volume share one row and the EQ, speed, and download readouts
	// are not drawn at all.
	closedSettings bool
}

// chromeRowsFreed is how many stacked chrome rows the current layout does not
// draw, and therefore hands to the playlist.
func (l frameLayout) chromeRowsFreed() int {
	switch {
	case l.twoColumn:
		return twoColumnChromeRows
	case l.closedSettings:
		return closedSettingsChromeRows
	default:
		return 0
	}
}

// Two-column body geometry. The columns are separated by blank space rather
// than a rule, so the gutter has to be wide enough to read as a break on its
// own. The settings pane is clamped so it never crowds out the playlist, and
// the split is abandoned entirely when the playlist would end up narrower than
// playlistMinWidth.
const (
	// columnGutter is the blank channel between the two columns. It runs
	// unbroken down the body, which is what separates them. Its width is the
	// declared one, not len(): a non-ASCII gutter would make those differ.
	columnGutterWidth = 5
	columnGutter      = "     "
	settingsMinWidth  = 22
	settingsMaxWidth  = 30
	playlistMinWidth  = 40
	// twoColumnChromeRows counts the stacked rows the two-column body does not
	// draw: the EQ/volume row, the source row, and the status line, which all
	// move into the settings pane, plus the blank spacer above the hint bar,
	// which the pane's own blank tail makes redundant.
	twoColumnChromeRows = 4
	// closedSettingsChromeRows counts what the closed-pane layout drops
	// instead: the EQ row (source and volume share one row) and the status
	// line carrying speed and the download counters.
	closedSettingsChromeRows = 2
)

// Chrome heights are counted as "everything but the visualizer" plus the
// visualizer, so changing a visualizer height cannot leave the row budget
// disagreeing with what is drawn.
const (
	// fullBaseRows is the full tier's chrome without the visualizer: title,
	// track line, time, a blank, the seek bar, the EQ/volume row, the source
	// row, the playlist header, a blank, the hint bar, and the status line.
	fullBaseRows = 11
	// compactBaseRows is the same count for the compact tier, which drops the
	// blank spacers and uses one-line controls.
	compactBaseRows = 9
	// compactVisRows is the compact tier's maximum visualizer height.
	compactVisRows = 5
	// Leave room for a selection and its neighbors, even at 40x10.
	minListRows = 3
	// minTextRows is the height below which lyrics and Track Info take the
	// rows of the visualizer.
	minTextRows = 10
)

// The frame padding of a Model that SetPadding did not configure. These
// match the defaults of padding_horizontal and padding_vertical in the config.
const (
	defaultPaddingH = 3
	defaultPaddingV = 1
)

// fullChromeRows is the full tier's chrome height at the default visualizer
// size, the baseline the configurable vis_rows is measured against.
func fullChromeRows() int { return fullBaseRows + ui.DefaultVisRows }

func (l frameLayout) tooSmall() bool {
	return l.tier == layoutTooSmall
}

// builtinVisualizerWidth returns the column width of the built-in visualizer
// pane within panelWidth.
func (m Model) builtinVisualizerWidth(panelWidth int) int {
	if m.panes == nil || panelWidth <= 0 || m.panes.IsBuiltinOnly(ui.RegionVisualizer) {
		return panelWidth
	}
	panes := m.panes.RegionPanes(ui.RegionVisualizer)
	if len(panes) == 1 && panes[0].Pane == ui.PaneBuiltin {
		return panelWidth
	}
	widths := ui.SplitWeights(panelWidth, paneWeights(panes))
	for i, pane := range panes {
		if pane.Pane == ui.PaneBuiltin && pane.Vis == "" {
			return widths[i]
		}
	}
	return panelWidth
}

// SetWindowSize seeds the terminal size before the Bubbletea program starts.
// Bubbletea draws the first frame before its initial WindowSizeMsg, so without
// this seed that frame uses the placeholder layout and flickers into the real
// one. It does what the WindowSizeMsg handler does.
func (m *Model) SetWindowSize(width, height int) {
	if width <= 0 || height <= 0 {
		return
	}
	m.width, m.height = width, height
	m.recomputeLayout()
	m.normalizeMainFocus()
	m.clampActiveScrollState()
}

// recomputeLayout picks the layout tier for the current terminal size and
// derives the row budget from it: fixed chrome, the visualizer, and whatever
// is left for the body.
func (m *Model) recomputeLayout() {
	width, height := m.width, m.height
	if width <= 0 {
		width = 80
	}
	if height <= 0 {
		height = 24
	}

	paddingH, paddingV := defaultPaddingH, defaultPaddingV
	if m.paddingSet {
		paddingH, paddingV = m.paddingH, m.paddingV
	}
	if m.fullVis && m.pureVis {
		paddingH, paddingV = 0, 0
	}
	paddingH = min(paddingH, max(0, (width-1)/2))
	paddingV = min(paddingV, max(0, (height-1)/2))

	panelWidth := max(1, width-2*paddingH)
	contentFirst := m.usesContentFirstLayout()
	simplified := m.usesSimplifiedLayout()
	visDisabled := m.visualizerDisabled()
	screen := m.activeScreen()
	paneGen := m.panes.Generation()

	key := layoutInputs{
		width:          m.width,
		height:         m.height,
		paddingH:       paddingH,
		paddingV:       paddingV,
		paddingSet:     m.paddingSet,
		fullVis:        m.fullVis,
		pureVis:        m.pureVis,
		visRows:        m.visRows,
		hideSettings:   m.hideSettings,
		hideHelpBar:    m.hideHelpBar,
		showMetadata:   m.showMetadata,
		heightExpanded: m.heightExpanded,
		simplified:     simplified,
		headless:       m.headless,
		contentFirst:   contentFirst,
		bottomStatus:   m.showsBottomStatus(),
		visDisabled:    visDisabled,
		screen:         screen,
		providerCount:  len(m.providers),
		paneGen:        paneGen,
	}
	if m.layoutValid && key == m.layoutKey && (m.vis == nil || m.vis.Cols == m.layout.builtinVisCols || (m.width <= 0 && !m.headless && m.vis.Cols == 0)) {
		return
	}
	builtinCols := m.builtinVisualizerWidth(panelWidth)

	layout := frameLayout{
		frameWidth:     width,
		panelWidth:     panelWidth,
		paddingH:       paddingH,
		paddingV:       paddingV,
		footerRows:     1,
		builtinVisCols: builtinCols,
	}
	switch {
	case width < 40 || height < 10:
		layout.tier = layoutTooSmall
	case width >= 80 && height >= 24:
		layout.tier = layoutFull
		// fixedRows counts the default visualizer height, so extra rows come
		// straight out of the playlist below.
		rows := m.visualizerRowsSetting()
		bodyAtDefault := height - 2*paddingV - fullChromeRows() - layout.footerRows
		if extra := rows - ui.DefaultVisRows; extra > 0 {
			rows = ui.DefaultVisRows + min(extra, max(0, bodyAtDefault-1))
		}
		layout.visualizerRows = rows
		layout.fixedRows = fullBaseRows + rows
	case width >= 56 && height >= 16:
		layout.tier = layoutCompact
		layout.visualizerRows = min(compactVisRows, height-compactBaseRows-layout.footerRows-minListRows)
		layout.fixedRows = compactBaseRows + layout.visualizerRows
	default:
		layout.tier = layoutMinimal
		layout.fixedRows = 6
	}
	layout.baseVisualizerRows = layout.visualizerRows
	if contentFirst {
		layout.visualizerRows = 0
		if layout.tier == layoutMinimal {
			layout.fixedRows = 6
		} else {
			layout.fixedRows = 7
		}
	} else if simplified {
		layout.visualizerRows = 0
		layout.fixedRows = 3
	} else if visDisabled {
		layout.visualizerRows = 0
		if layout.tier == layoutFull {
			layout.fixedRows = 10
		} else if layout.tier == layoutCompact {
			layout.fixedRows = 9
		}
	}
	// The settings pane, open or closed, belongs to the full-tier playback
	// screen only: the denser tiers and the list-focused layouts have no room
	// for a column and draw their own controls.
	if layout.tier == layoutFull && !contentFirst && !simplified && (screen == screenMain || screen == screenQueue) {
		if m.hideSettings {
			layout.closedSettings = true
		} else {
			settingsWidth := min(settingsMaxWidth, max(settingsMinWidth, layout.panelWidth/3))
			if playlistWidth := layout.panelWidth - columnGutterWidth - settingsWidth; playlistWidth >= playlistMinWidth {
				layout.twoColumn = true
				layout.playlistWidth = playlistWidth
				layout.settingsWidth = settingsWidth
			}
		}
	}
	// Whatever the chrome gives up goes to the playlist, both as budget and as
	// a higher cap so the reclaimed rows show tracks instead of blank space.
	layout.fixedRows = max(0, layout.fixedRows-layout.chromeRowsFreed())
	// The simplified view never draws the hint bar, so its fixedRows budget
	// does not include that row and must not be reduced here.
	if m.hideHelpBar && !simplified {
		layout.fixedRows = max(0, layout.fixedRows-1)
	}
	if layout.twoColumn && m.showMetadata && !visDisabled {
		// Opening details can borrow visualizer rows, never hide direct settings.
		// The configured height stays intact and returns when details close.
		bodyRows := height - 2*paddingV - layout.fixedRows - layout.footerRows
		needed := 5 + metadataPaneMaxRows
		if len(m.providers) > 1 {
			needed++
		}
		freed := min(max(0, needed-bodyRows), max(0, layout.visualizerRows-1))
		layout.visualizerRows -= freed
		layout.fixedRows -= freed
	}
	// Reduce the margins before a short terminal clips the selection or a
	// status message. The full visualizer has its own row budget.
	if !m.fullVis && !simplified && !layout.tooSmall() {
		room := height - layout.fixedRows - layout.footerRows - minListRows
		layout.paddingV = min(paddingV, max(0, room/2))
	}
	// The row of an empty status line goes to the list, not to the margins.
	if !key.bottomStatus && !simplified && !layout.twoColumn && !layout.closedSettings {
		layout.fixedRows = max(0, layout.fixedRows-1)
	}

	// The track, the time, a blank row, the seek bar, the messages and the
	// hint bar take the other rows.
	layout.fullVisualizerRows = height - 6 - 2*paddingV
	if m.hideHelpBar {
		layout.fullVisualizerRows++
	}
	layout.fullVisualizerRows = max(1, layout.fullVisualizerRows)
	if m.fullVis && m.pureVis {
		layout.fullVisualizerRows = max(1, height)
	}
	if !layout.tooSmall() {
		layout.bodyRows = max(1, height-2*layout.paddingV-layout.fixedRows-layout.footerRows)
		if simplified {
			m.plVisible = 0
		} else {
			limit := maxPlVisible
			if m.heightExpanded {
				limit = layout.bodyRows
			} else if contentFirst {
				limit = maxPlExpandVisible
			} else if freed := layout.chromeRowsFreed(); freed > 0 {
				limit = maxPlVisible + freed
			}
			m.plVisible = min(limit, layout.bodyRows)
		}
	}

	m.layout = layout
	m.layoutKey = key
	m.layoutValid = true
	if m.vis != nil {
		m.vis.Cols = builtinCols
		if m.width <= 0 && !m.headless {
			// Bubbletea draws a frame before the first WindowSizeMsg. The
			// visualizer stays unsized until then, so a mode never starts at
			// the placeholder size. Headless mode keeps it for spectrum.get.
			m.vis.Cols = 0
		}
		if m.simplified {
			m.vis.Rows = 0
		} else if m.fullVis {
			m.vis.Rows = layout.fullVisualizerRows
		} else {
			rows := layout.visualizerRows
			if contentFirst || visDisabled {
				// Keep the normal canvas size cached while visualizer work is paused
				// so modes resume with valid dimensions when the layout returns.
				rows = max(1, layout.baseVisualizerRows)
			}
			m.vis.Rows = rows
		}
	}
}

// visualizerRowsSetting returns the configured visualizer height at the full
// layout tier, falling back to the built-in default when unset.
func (m *Model) visualizerRowsSetting() int {
	if m.visRows > 0 {
		return m.visRows
	}
	return ui.DefaultVisRows
}
