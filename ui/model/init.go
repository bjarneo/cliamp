package model

import (
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/external/radio"
	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/luaplugin"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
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
func New(p player.Engine, pl *playlist.Playlist, providers []provider.Entry, defaultProvider string, localProv playlist.Provider, favs *favorites.Store, hist *history.Store, themes []theme.Theme, luaMgr *luaplugin.Manager, cs ConfigSaver) Model {
	rc := &renderCaches{}
	m := Model{
		helpCache:        &rc.help,
		playlistCache:    &rc.playlist,
		settingsCache:    &rc.settings,
		titleCache:       &rc.title,
		visTick:          &visTickScratch{},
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
		luaMgr:           luaMgr,
		historyStore:     hist,
		favStore:         favs,
		showAlbumHeaders: false,
		reports:          &reportQueue{},
		artworkCache:     &artworkCache{},
		lyricsCancel:     &cancelSlot{},
		navCancel:        &cancelSlot{},
	}
	m.refreshFavSet()
	if luaMgr != nil {
		m.pluginEmit = &pluginEmitState{}
		if luaMgr.PluginCount() > 0 {
			m.pluginState = new(atomic.Pointer[PluginState])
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
	// When a default was requested but did not register, such as --provider qobuz
	// with no [qobuz] section, select the first provider and show the setup hint.
	// With no default configured, stay on the queue and let the user pick a
	// provider. See issue #428.
	if m.provider == nil && defaultProvider != "" && len(providers) > 0 {
		m.provPillIdx = 0
		m.provider = providers[0].Provider
		if !m.hasProvider(defaultProvider) {
			m.status.Warning(unconfiguredProviderHint(defaultProvider), statusTTLLong)
		}
	}
	return m
}

// SetCustomEQBands sets the persistent Custom curve without selecting it.
func (m *Model) SetCustomEQBands(bands [10]float64) {
	m.eqCustomBands = bands
}

// SetVisVolumeLinked controls whether the visualizer scales samples by the
// current volume before FFT analysis, making bar height follow volume.
func (m *Model) SetVisVolumeLinked(linked bool) {
	m.visVolumeLinked = linked
}

// SetVisRows sets the visualizer height in rows. Zero keeps the built-in
// default. The frame is base_height rows plus this height, and a frame cut
// short by the terminal shrinks the visualizer.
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

// SetFrameBase sets the default frame width and height before Ctrl+X
// expansion. Zero width or height keeps the built-in default of 150 or 24.
func (m *Model) SetFrameBase(width, height int) {
	m.frameBaseWidth, m.frameBaseHeight = width, height
	m.recomputeLayout()
}

// findProviderWith returns the first registered provider that satisfies the
// given capability check. This is used for cross-provider shortcuts like "N"
// (browse) and "F" (search) which should work regardless of the active provider.
func (m *Model) findProviderWith(check func(playlist.Provider) bool) playlist.Provider {
	// Prefer the active provider if it matches.
	if check(m.provider) {
		return m.provider
	}
	for _, pe := range m.providers {
		if pe.Provider != nil && check(pe.Provider) {
			return pe.Provider
		}
	}
	return nil
}

// findCapable returns the first provider that is a T and that ok accepts,
// with the name to show for it. Like findProviderWith, it prefers the active
// provider. With no match, it returns the zero T.
func findCapable[T any](m *Model, ok func(T) bool) (T, string) {
	if c, is := m.provider.(T); is && ok(c) {
		return c, m.provider.Name()
	}
	for _, pe := range m.providers {
		if c, is := pe.Provider.(T); is && ok(c) {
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

// SetAlbumHeadersPreference pins album separator headers for the session and
// across playlist loads, as when show_album_headers is set in config.toml.
func (m *Model) SetAlbumHeadersPreference(on bool) {
	m.showAlbumHeaders = on
	m.headerManual = true
}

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

// RegisterLuaVisualizers adds Lua visualizer plugins to the visualizer cycle.
func (m *Model) RegisterLuaVisualizers(names []string, host ui.LuaVisHost) {
	m.vis.RegisterLuaVisualizers(names, host)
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

// SetInitialTrack selects the restored track without starting playback.
func (m *Model) SetInitialTrack(index int) {
	if m.playlist == nil || index < 0 || index >= m.playlist.Len() {
		return
	}
	m.playlist.SetIndex(index)
	m.plCursor = index
	tracks := m.playlist.Tracks()
	m.setPlaybackContext(tracks, index)
	m.setHeaderStateFromTracks(tracks)
}

// ResumePlaylist loads a playlist into the model for session resume.
func (m *Model) ResumePlaylist(name string, tracks []playlist.Track) {
	m.retireTracksPaging()
	m.replacePlaylist(tracks)
	m.setHeaderStateFromTracks(tracks)
	m.SetLoadedPlaylist(name)
}

// ResumeState returns the track path, playback position, and playlist name captured at exit.
// Called after prog.Run() returns (player already closed).
func (m Model) ResumeState() (path string, secs int, playlist string) {
	return m.exitResume.path, m.exitResume.secs, m.exitResume.playlist
}

// ResumeContext returns the complete list the active track was selected from.
func (m Model) ResumeContext() ([]playlist.Track, int) {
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
	m.emitPlugin(luaplugin.EventAppStart, nil)
	cmds := []tea.Cmd{tickCmd()}
	if !m.headless {
		cmds = append(cmds, func() tea.Msg { return tea.RequestWindowSize() })
		if m.provider != nil {
			// Init has a value receiver, so it must not advance a request generation
			// on its private model copy. The initial zero generation is current until
			// the user starts another provider request.
			cmds = append(cmds, fetchPlaylistsCmd(m.provider, m.requests.provider))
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
func (m *Model) SetRadioFavorites(favorites *radio.Favorites) {
	m.radioFavorites = favorites
	m.favGen++
}

// SetDownloadsDirectory selects the destination for saved tracks.
func (m *Model) SetDownloadsDirectory(dir string) { m.downloadsDirectory = dir }
