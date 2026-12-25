package model

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/ui"
)

// helpCacheKey holds every input that affects the cached command help line.
type helpCacheKey struct {
	mode           commandMode
	filtered       bool
	width          int
	themeIdx       int
	styleGen       uint64
	focus          focusArea
	plCursor       int
	plPtr          *playlist.Playlist
	playlistRev    uint64
	providerName   string
	providerCount  int
	canBrowse      bool
	hasFavStore    bool
	hasRadioFavs   bool
	loadedPlaylist string
	heightExpanded bool
	simplified     bool
	hideHelpBar    bool
	hideSettings   bool
	fullVis        bool
	pureVis        bool
	showMetadata   bool
	distinctKeys   bool
	playing        bool
	paused         bool
	loadFailed     bool
	listFilter     bool
	layoutTier     layoutTier
}

type helpRenderCache struct {
	key   helpCacheKey
	value string
	valid bool
}

// playlistCacheKey holds every input that affects the cached playlist body.
type playlistCacheKey struct {
	plPtr            *playlist.Playlist
	playlistRev      uint64
	currentIdx       int
	durationSecs     int
	isPlaying        bool
	paused           bool
	playbackDetached bool
	plCursor         int
	plScroll         int
	focus            focusArea
	showHeaders      bool
	panelWidth       int
	budget           int
	themeIdx         int
	styleGen         uint64
	favGen           uint64
	favSetLen        int
	radioFavRev      uint64
	hasRadioFavs     bool
	savedPlaylist    bool
	hasPlayed        bool
	queueLen         int
	showFilenames    bool
}

type playlistRenderCache struct {
	key   playlistCacheKey
	value string
	valid bool
}

// settingsCacheKey holds every input that affects the cached settings column.
type settingsCacheKey struct {
	muted, detached, queueOpen, details bool
	rows                                int
	width                               int
	focus                               focusArea
	volume                              float64
	volumeMin                           float64
	mono                                bool
	speed                               float64
	eqBands                             [eqBandCount]float64
	eqPreset                            string
	eqCursor                            int
	shuffle                             bool
	repeat                              playlist.RepeatMode
	provPillIdx                         int
	providerCount                       int
	providerName                        string
	networkText                         string
	showMetadata, distinctKeys          bool
	plPtr                               *playlist.Playlist
	playlistRev                         uint64
	metadata                            string
	themeIdx                            int
	styleGen                            uint64
}

type settingsRenderCache struct {
	key   settingsCacheKey
	value string
	valid bool
}

// titleCacheKey holds every input that affects the sanitized terminal title.
type titleCacheKey struct {
	width       int
	trackPath   string
	title       string
	artist      string
	stream      bool
	status      uint8
	streamTitle string
	introActive bool
	introOffset int
}

type titleRenderCache struct {
	key   titleCacheKey
	value string
	valid bool
}

type bodyCacheKey struct {
	left          string
	right         string
	playlistWidth int
	settingsWidth int
	rows          int
}

type bodyRenderCache struct {
	key   bodyCacheKey
	value string
	valid bool
}

// renderCaches groups the pointer-backed render and per-frame UI caches behind
// one pointer on Model so New allocates them together and value copies of
// Model carry a single pointer instead of twelve.
type renderCaches struct {
	spectrum spectrumFrame
	help     helpRenderCache
	playlist playlistRenderCache
	settings settingsRenderCache
	title    titleRenderCache
	body     bodyRenderCache
	preview  previewCache
	visTick  visTickScratch
	artwork  artworkCache
	mediaURL mediaURLCache
	pane     *paneCache
	slotVis  *slotVisualizers
	artRef   *artRef
}

func (m *Model) ensureCaches() *renderCaches {
	if m.caches == nil {
		m.caches = &renderCaches{}
	}
	return m.caches
}

// Keep the last visible frame separate from the audio analysis. On pause
// the player still lets the live bands decay for IPC and plugin consumers.
type spectrumFrame struct {
	mode          ui.VisMode
	cols, rows    int
	styleGen      uint64
	track         string
	frame, paused string
}

// Render from the original frame after every resize, even after the audio
// analysis has settled. Keep the bottom of a spectrum visible on short screens.
func (s *spectrumFrame) dimmed(cols, rows int) string {
	gen := styleGen.Load()
	if s.paused != "" && s.cols == cols && s.rows == rows && s.styleGen == gen {
		return s.paused
	}
	s.cols, s.rows, s.styleGen = cols, rows, gen
	lines := strings.Split(ansi.Strip(s.frame), "\n")
	lines = lines[max(0, len(lines)-rows):]
	var b strings.Builder
	b.WriteString(strings.Repeat(repeatSpaces(cols)+"\n", rows-len(lines)))
	for i, line := range lines {
		if i != 0 {
			b.WriteByte('\n')
		}
		line = ansi.Truncate(line, cols, "")
		pad := cols - singleLineWidth(line)
		b.WriteString(repeatSpaces(pad / 2))
		b.WriteString(line)
		b.WriteString(repeatSpaces(pad - pad/2))
	}
	s.paused = dimStyle.Render(b.String())
	return s.paused
}

type visAnalysisEntry struct {
	spec  ui.VisAnalysisSpec
	bands []float64
}

// visTickScratch stores per-tick visualizer analysis results without a map
// allocation in the common case of at most four specs per tick.
type visTickScratch struct {
	entries [4]visAnalysisEntry
	count   int
	extra   map[ui.VisAnalysisSpec][]float64
}

func (s *visTickScratch) reset() {
	s.count = 0
	if len(s.extra) > 0 {
		clear(s.extra)
	}
}

func (s *visTickScratch) get(spec ui.VisAnalysisSpec) ([]float64, bool) {
	for i := range s.count {
		if s.entries[i].spec == spec {
			return s.entries[i].bands, true
		}
	}
	if len(s.extra) > 0 {
		bands, ok := s.extra[spec]
		return bands, ok
	}
	return nil, false
}

func (s *visTickScratch) put(spec ui.VisAnalysisSpec, bands []float64) {
	if s.count < len(s.entries) {
		s.entries[s.count] = visAnalysisEntry{spec: spec, bands: bands}
		s.count++
		return
	}
	if s.extra == nil {
		s.extra = make(map[ui.VisAnalysisSpec][]float64)
	}
	s.extra[spec] = bands
}

func helpModeCacheable(mode commandMode) bool {
	switch mode {
	case commandModeProvider,
		commandModeKeymap,
		commandModeSearchOverlay,
		commandModeNetSearch,
		commandModeNavBrowser,
		commandModeLyrics,
		commandModePlaylistManager,
		commandModeFileBrowser:
		return false
	default:
		return true
	}
}

func (m Model) helpCacheKey(mode commandMode, width int) helpCacheKey {
	var plRev uint64
	if m.playlist != nil {
		plRev = m.playlist.Revision()
	}
	return helpCacheKey{
		mode:           mode,
		filtered:       m.appliedFilter() != "",
		width:          width,
		themeIdx:       m.themeIdx,
		styleGen:       styleGen.Load(),
		focus:          m.focus,
		plCursor:       m.plCursor,
		plPtr:          m.playlist,
		playlistRev:    plRev,
		providerName:   providerName(m.provider),
		providerCount:  len(m.providers),
		canBrowse:      providerSupportsBrowse(m.provider),
		hasFavStore:    m.favStore != nil,
		hasRadioFavs:   m.radioFavorites != nil,
		loadedPlaylist: m.loadedPlaylist,
		heightExpanded: m.heightExpanded,
		simplified:     m.simplified,
		hideHelpBar:    m.hideHelpBar,
		hideSettings:   m.hideSettings,
		fullVis:        m.fullVis,
		pureVis:        m.pureVis,
		showMetadata:   m.showMetadata,
		distinctKeys:   m.distinctKeys,
		playing:        m.isPlaying() || m.startPending(),
		paused:         m.isPaused(),
		loadFailed:     m.retryableLoad() != nil,
		listFilter:     m.filtersPlaylists(),
		layoutTier:     m.layout.tier,
	}
}
