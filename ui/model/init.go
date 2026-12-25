package model

import (
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
)

type openDefaultProviderBrowserMsg struct{}

// applyThemeAll updates colors, spectrum styles, and model-specific styles.
func applyThemeAll(t theme.Theme) {
	ui.ApplyThemeColors(t)
	rebuildModelStyles()
}

// New creates a Model wired to the given player and playlist.
// providers is the ordered list of available providers (Radio, Navidrome, Spotify, Jellyfin, etc.).
// defaultProvider is the config key of the provider to select initially.
// localProv is an optional direct reference to the local provider for write ops.
// favs and hist are the favorites and history stores that the local provider
// also reads. Each can be nil.
func New(p player.Engine, pl *playlist.Playlist, providers []provider.Entry, defaultProvider string, localProv playlist.Provider, favs *favorites.Store, hist *history.Store, themes []theme.Theme, pluginMgr *plugin.Manager, cs ConfigSaver) Model {
	m := Model{
		caches:           &renderCaches{},
		rt:               newRuntimeServices(),
		player:           p,
		playlist:         pl,
		configSaver:      cs,
		vis:              ui.NewVisualizer(float64(p.SampleRate())),
		seekStepLarge:    30 * time.Second,
		plVisible:        5,
		eqPresetIdx:      -1, // custom until a preset is selected
		eqCustomBands:    p.EQBands(),
		themes:           themes,
		themeIdx:         -1, // Default (ANSI)
		localProvider:    localProv,
		providers:        providers,
		navBrowser:       navBrowserState{},
		pluginMgr:        pluginMgr,
		historyStore:     hist,
		favStore:         favs,
		showAlbumHeaders: false,
	}
	m.refreshFavSet()
	if pl != nil && pl.Len() > 0 {
		_, tracks := pl.OrderWindowShallow(0, pl.Len())
		m.setHeaderStateFromTracks(tracks)
	}
	if pluginMgr != nil {
		m.rt.pluginEmit = &pluginEmitState{}
		if pluginMgr.PluginCount() > 0 {
			m.rt.pluginState = new(atomic.Pointer[PluginState])
			m.publishPluginState()
		}
	}
	m.termTitle = initialTerminalTitleState()
	// Select the default provider pill.
	for i, pe := range providers {
		if pe.Key == defaultProvider {
			m.provPillIdx = i
			m.provider = pe.Provider
			break
		}
	}
	// Fallback: select first available provider. When the default names no
	// registered provider, such as --provider qobuz with no [qobuz] section,
	// show the setup hint of the provider shortcuts. See issue #428.
	if m.provider == nil && len(providers) > 0 {
		m.provPillIdx = 0
		m.provider = providers[0].Provider
		if defaultProvider != "" && !m.hasProvider(defaultProvider) {
			m.warnMissingProvider(defaultProvider)
		}
	}
	return m
}

// WarnAtStart shows text in the status line of the first screen. It replaces
// the hint about a provider that is not configured, because a line of
// config.toml that cliamp does not use can be the cause.
func (m *Model) WarnAtStart(text string) { m.status.Warning(text, statusTTLLong) }

// SetVisVolumeLinked controls whether the visualizer scales samples by the
// current volume before FFT analysis, making bar height follow volume.
func (m *Model) SetVisVolumeLinked(linked bool) {
	m.visVolumeLinked = linked
}

// SetVisRows sets the visualizer height in rows for the full layout tier.
// Zero keeps the built-in default. The layout caps it at what the terminal
// can spare.
func (m *Model) SetVisRows(rows int) {
	m.visRows = rows
	m.recomputeLayout()
}

// SetPadding sets the frame padding in columns left and right and in rows
// above and below. The layout clamps it to the terminal size.
func (m *Model) SetPadding(h, v int) {
	m.paddingH, m.paddingV, m.paddingSet = h, v, true
	m.recomputeLayout()
}

// findCapable returns the first provider that is a T and that ok accepts,
// with the name to show for it. It prefers the active provider. With no
// match, it returns the zero T.
func findCapable[T any](m *Model, ok func(T) bool) (T, string) {
	if c, is := provider.As[T](m.provider); is && ok(c) {
		return c, m.provider.Name()
	}
	for _, pe := range m.providers {
		if c, is := provider.As[T](pe.Provider); is && ok(c) {
			return c, pe.Name
		}
	}
	var zero T
	return zero, ""
}

// SetAutoPlay makes the player start playback immediately on Init.
func (m *Model) SetAutoPlay(v bool) { m.autoPlay = v }

// SetWelcomeTrack marks path as the first-launch welcome track. It plays once
// on the normal start view, then stops instead of following repeat.
func (m *Model) SetWelcomeTrack(path string) { m.welcomePath = path }

// SetOnTrackStart sets f to run each time a track starts playing, until it
// returns true.
func (m *Model) SetOnTrackStart(f func(playlist.Track) bool) { m.onTrackStart = f }

// SetLowPower lowers UI cadences without affecting normal mode.
func (m *Model) SetLowPower(v bool) { m.lowPower = v }

// SetHeadless runs the Model with no screen, as cliamp --daemon does. View
// returns an empty view, Init does not ask for the window size, and the tick
// uses the low-power cadence. The layout is the one of an 80x24 terminal
// with the focus on the playlist, so the visualizer keeps a size and stays
// in the layout for spectrum.get.
func (m *Model) SetHeadless(v bool) {
	m.headless = v
	if v {
		m.lowPower = true
		m.termTitle.introActive = false
		m.focus = focusPlaylist
		m.recomputeLayout()
	}
}

// SetSimplified enables the sparse playback view without a visualizer.
func (m *Model) SetSimplified(v bool) {
	m.simplified = v
	if v {
		m.fullVis = false
	}
	m.refreshChrome()
	m.normalizeMainFocus()
}

// SetKeepSearchOpen keeps the Ctrl+F results open after q (queue next) and a
// (append), so several results can be queued from one search.
func (m *Model) SetKeepSearchOpen(v bool) {
	m.keepSearchOpen = v
}

// SetHideHelpBar hides the key-binding hint bar and gives the row back to the
// body. The full keymap stays reachable with "?".
func (m *Model) SetHideHelpBar(v bool) {
	m.hideHelpBar = v
	m.refreshChrome()
}

// SetHideSettingsPane closes the settings pane beside the playlist, returning
// the playback screen to its single-column layout where the same settings are
// drawn as stacked rows.
func (m *Model) SetHideSettingsPane(v bool) {
	m.hideSettings = v
	m.refreshChrome()
}

// SetShowMetadata expands the highlighted-track details below Settings.
func (m *Model) SetShowMetadata(v bool) {
	m.showMetadata = v
	m.refreshChrome()
}

// SetExpanded starts the UI in the expanded playlist height, the state the
// Ctrl+X binding toggles. It sets the same field toggleExpandedView does and
// takes no view into account: usesSimplifiedLayout() is transient (it drops as
// soon as the provider or an overlay takes focus), and recomputeLayout already
// ignores the height while it holds, so a guard here would only make the flag
// differ from the key.
func (m *Model) SetExpanded(v bool) {
	m.heightExpanded = v
	m.applyHeightMode()
	m.adjustScroll()
}

// SetAlbumHeaders sets the start rule of the album headers: "always" shows
// them, "never" hides them, and any other value keeps the automatic rule.
// Ctrl+H still toggles them for the session. Nothing saves the toggle.
func (m *Model) SetAlbumHeaders(pref string) {
	m.headerPref = pref
	if m.playlist != nil {
		m.setHeaderStateFromTracks(m.playlist.Tracks())
	}
}

// SetBidi controls whether View puts right-to-left text in the order of the
// screen and joins its letters. It is off for a terminal that does both.
func (m *Model) SetBidi(on bool) { m.bidi = on }

// SetPlaylistFilenames shows local file names in track rows instead of the
// artist and title tags.
func (m *Model) SetPlaylistFilenames(on bool) { m.showFilenames = on }

// SetInitialDirectory sets the initial directory for the file browser.
func (m *Model) SetInitialDirectory(dir string) { m.initialDir = dir }

// SetSeekStepLarge configures the Shift+Left/Right seek jump amount.
func (m *Model) SetSeekStepLarge(d time.Duration) {
	switch {
	case d <= 0:
		m.seekStepLarge = 30 * time.Second
	case d <= 5*time.Second:
		m.seekStepLarge = 6 * time.Second
	default:
		m.seekStepLarge = d
	}
}

// SetTheme finds a theme by name and applies it. Returns true if found.
func (m *Model) SetTheme(name string) bool {
	if theme.IsDefaultName(name) {
		m.themeIdx = -1
		applyThemeAll(theme.Default())
		return true
	}
	for i, t := range m.themes {
		if strings.EqualFold(t.Name, name) {
			m.themeIdx = i
			applyThemeAll(t)
			return true
		}
	}
	return false
}

// SetVisualizer sets the visualizer mode by name (case-insensitive).
// Returns true if a valid mode name was recognized. Does not modify state
// if the name is not found, matching the SetTheme guard pattern.
func (m *Model) SetVisualizer(name string) bool {
	mode, ok := m.vis.ModeByName(name)
	if !ok {
		return false
	}
	m.vis.Mode = mode
	m.vis.RequestRefresh()
	m.refreshChrome()
	// Skip the terminal-title intro animation when the visualizer is disabled
	// (e.g. low-power mode); the user opted out of visual flair, so the 3-second
	// TickFast intro burn (~20 FPS UI rendering) is just wasted CPU.
	if mode == ui.VisNone {
		m.termTitle.introActive = false
	}
	return true
}

// VisualizerName returns the current visualizer mode's display name.
func (m *Model) VisualizerName() string {
	return m.vis.ModeName()
}

// RegisterPluginVisualizers adds Plugin visualizer plugins to the visualizer cycle.
func (m *Model) RegisterPluginVisualizers(names []string, host ui.PluginVisHost) {
	m.vis.RegisterPluginVisualizers(names, host)
}

// SetResume registers a path+position to seek to when that track first plays.
func (m *Model) SetResume(path string, secs int) {
	m.resume.path = path
	m.resume.secs = secs
}

// SetResumeSaver enables continuous playback-context persistence.
func (m *Model) SetResumeSaver(save ResumeSaver) {
	m.resumeSaver = save
	if save != nil && m.playlist != nil {
		// Updating entries preserves selection, shuffle order, and queued playback.
		for i, track := range playlist.WithPlaybackContext(m.playlist.Tracks()) {
			m.playlist.SetTrack(i, track)
		}
	}
}

// SetExitSaver sets save to run when the Model quits with a position to
// resume. ResumeState and ResumeContext then return that position.
func (m *Model) SetExitSaver(save func(Model)) { m.exitSaver = save }

// SetInitialTrack selects the restored track without starting playback.
func (m *Model) SetInitialTrack(index int) {
	if m.playlist == nil || index < 0 || index >= m.playlist.Len() {
		return
	}
	// With shuffle on, the replace puts the track first in the play order.
	tracks := m.playlist.Tracks()
	m.playlist.ReplaceAt(tracks, index)
	m.plCursor = index
	m.setPlaybackContext(tracks, index)
	m.setHeaderStateFromTracks(tracks)
}

// ResumePlaylist loads a playlist into the model for session resume.
func (m *Model) ResumePlaylist(name string, tracks []playlist.Track) {
	m.replacePlaylistAt(tracks, 0, queueOrigin{local: name})
}

// ResumeState returns the track path and the playback position captured at
// exit. The exit saver reads it while the Model quits.
func (m Model) ResumeState() (path string, secs int) {
	if m.exitResume == nil {
		return "", 0
	}
	return m.exitResume.path, m.exitResume.secs
}

// ResumeContext returns the complete list the active track was selected from.
func (m Model) ResumeContext() ([]playlist.Track, int) {
	if m.exitResume == nil {
		return nil, 0
	}
	return cloneTracks(m.exitResume.context), m.exitResume.contextIndex
}

// ThemeName returns the current theme name.
func (m Model) ThemeName() string {
	if m.themeIdx < 0 || m.themeIdx >= len(m.themes) {
		return theme.DefaultName
	}
	return m.themes[m.themeIdx].Name
}

// Init starts the tick timer and requests the terminal size. A headless
// Model skips the size and the provider pane, which only a screen shows.
// main.go configures the Model after New, so app.start publishes the plugin
// state again before its hooks run.
func (m Model) Init() tea.Cmd {
	m.emitPlugin(plugin.EventAppStart, nil)
	cmds := []tea.Cmd{tickCmd()}
	if !m.headless {
		cmds = append(cmds, func() tea.Msg { return tea.RequestWindowSize() })
		cmds = append(cmds, m.askTerminalColors())
		if m.provider != nil {
			// Init has a value receiver, so it must not advance a request generation
			// on its private model copy. The initial zero generation is current until
			// the user starts another provider request.
			cmds = append(cmds, fetchPlaylistsCmd(m.listsContext(), m.provider, m.requests.provider))
		}
		if m.openDefaultProviderOnce {
			cmds = append(cmds, func() tea.Msg { return openDefaultProviderBrowserMsg{} })
		}
	}
	if len(m.pendingURLs) > 0 {
		cmds = append(cmds, resolveRemoteCmd(m.pendingURLs, m.autoPlay))
	}
	if m.autoPlay && m.playlist.Len() > 0 {
		cmds = append(cmds, func() tea.Msg { return autoPlayMsg{} })
	}
	return tea.Batch(cmds...)
}

// refreshFavSet rebuilds the in-memory set of favorited paths from the
// favorites store. Call after every toggle and on init so the render path
// never hits disk.
func (m *Model) refreshFavSet() {
	m.favGen++
	m.favSet = nil
	if m.favStore == nil {
		return
	}
	tracks, err := m.favStore.Tracks()
	if err != nil || len(tracks) == 0 {
		return
	}
	m.favSet = make(map[string]struct{}, len(tracks))
	for _, t := range tracks {
		m.favSet[t.Path] = struct{}{}
	}
}

// SetRadioFavorites shares the Radio provider's local station favorites store.
func (m *Model) SetRadioFavorites(favorites provider.StationFavoriteStore) {
	m.radioFavorites = favorites
	m.favGen++
}

// SetDownloadsDirectory selects the destination for saved tracks.
func (m *Model) SetDownloadsDirectory(dir string) { m.downloadsDirectory = dir }

// SetAudioDevice names the output device that the player opened. An empty name
// is the system default output.
func (m *Model) SetAudioDevice(name string) { m.audioDevice = name }
