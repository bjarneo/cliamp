package model

import (
	"slices"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/bjarneo/cliamp/provider"
)

// commandMode identifies the UI contexts in which a command is available.
// A command may belong to more than one context.
type commandMode uint64

const (
	commandModeMain commandMode = 1 << iota
	commandModeProvider
	commandModeEQ
	commandModeVolume
	commandModeShuffle
	commandModeRepeat
	commandModeSpeed
	commandModeProviderPill
	commandModeKeymap
	commandModeKeymapSearch
	commandModeFileBrowser
	commandModeFileBrowserSearch
	commandModeNavBrowser
	commandModeNavSearch
	commandModePlaylistManager
	commandModePlaylistManagerInput
	commandModePlaylistManagerDirs
	commandModePlaylistPicker
	commandModePlaylistPickerInput
	commandModeQueue
	commandModeSearch
	commandModeNetSearch
	commandModeSearchOverlay
	commandModeJump
	commandModeURL
	commandModeAuthCode
	commandModeLyrics
	commandModeThemePicker
	commandModeVisPicker
	commandModeDevicePicker
	commandModeInfo
	commandModeThemePickerFilter
	commandModeVisPickerFilter
	commandModeProviderSearch
	commandModeSubs
	commandModeSubsFilter
	commandModeFullVis
)

const commandModeAny = ^commandMode(0)

// commandModeIDs gives each commandMode the stable id that the IPC state
// reports in its screen field. A test fails when a commandMode has no id.
// Clients depend on these ids, so do not rename one.
var commandModeIDs = map[commandMode]string{
	commandModeMain:                 "playlist",
	commandModeProvider:             "provider",
	commandModeEQ:                   "equalizer",
	commandModeVolume:               "volume",
	commandModeShuffle:              "shuffle",
	commandModeRepeat:               "repeat",
	commandModeSpeed:                "speed",
	commandModeProviderPill:         "source",
	commandModeKeymap:               "keymap",
	commandModeKeymapSearch:         "keymap_filter",
	commandModeFileBrowser:          "file_browser",
	commandModeFileBrowserSearch:    "file_browser_filter",
	commandModeNavBrowser:           "nav_browser",
	commandModeNavSearch:            "nav_browser_filter",
	commandModePlaylistManager:      "playlist_manager",
	commandModePlaylistManagerInput: "playlist_manager_input",
	commandModePlaylistManagerDirs:  "playlist_manager_dirs",
	commandModePlaylistPicker:       "playlist_picker",
	commandModePlaylistPickerInput:  "playlist_picker_input",
	commandModeQueue:                "queue",
	commandModeSearch:               "playlist_filter",
	commandModeNetSearch:            "online_search",
	commandModeSearchOverlay:        "provider_search",
	commandModeJump:                 "jump",
	commandModeURL:                  "load_url",
	commandModeAuthCode:             "auth_code",
	commandModeLyrics:               "lyrics",
	commandModeThemePicker:          "theme_picker",
	commandModeVisPicker:            "visualizer_picker",
	commandModeDevicePicker:         "audio_device",
	commandModeInfo:                 "track_info",
	commandModeThemePickerFilter:    "theme_picker_filter",
	commandModeVisPickerFilter:      "visualizer_picker_filter",
	commandModeProviderSearch:       "provider_filter",
	commandModeSubs:                 "subscriptions",
	commandModeSubsFilter:           "subscriptions_filter",
	commandModeFullVis:              "full_visualizer",
}

// playerModes are the playlist, its focused controls and the provider pane. The
// keys of the player work the same in all of them.
const playerModes = commandModeMain | commandModeProvider | commandModeProviderPill | commandModeVolume | commandModeEQ | commandModeShuffle | commandModeRepeat | commandModeSpeed

const listeningModes = playerModes | commandModeFullVis

// commandSpec is the single source of metadata for in-app commands. Dispatch
// remains in the focused handlers, while keymap, plugin reservations, and help
// all consume this description.
type commandSpec struct {
	Mode        commandMode
	Keys        []string // Bubbletea KeyPressMsg.String values.
	KeyLabel    string   // Human-readable key label.
	Label       string
	Hint        string // Short label for the single-row hint bar.
	LabelFor    func(*Model) string
	Enabled     func(*Model) bool
	Destructive bool
	Keymap      bool
	ContextHelp bool
	HintWhen    func(*Model) bool // Hides the hint, but not the keymap row.
	Prominent   bool
	Primary     bool
	Cancel      bool
	Help        bool
	// RunKey is the key that the keymap sends to run a command that has more
	// than one key. Set it only when all keys do the same thing. Leave it
	// empty for key pairs and count prefixes: the keymap cannot run those.
	RunKey string
}

func (c commandSpec) enabled(m *Model) bool {
	return c.Enabled == nil || c.Enabled(m)
}

// runKey returns the key that the keymap sends to run the command. It
// returns "" when one key press cannot run the command.
func (c commandSpec) runKey() string {
	if c.RunKey != "" {
		return c.RunKey
	}
	if len(c.Keys) == 1 {
		return c.Keys[0]
	}
	return ""
}

func (c commandSpec) label(m *Model) string {
	if c.Cancel && m.appliedFilter() != "" {
		return "Clear filter"
	}
	if c.LabelFor != nil {
		return c.LabelFor(m)
	}
	return c.Label
}

// commandRegistry deliberately lists every core-reserved key, including text
// editor keys that are not shown in the global keymap. Keep key labels in this
// table so the keymap cannot drift from plugin key reservations.
var commandRegistry = []commandSpec{
	{Mode: commandModeMain | commandModeEQ | commandModeSpeed, Keys: []string{"space"}, KeyLabel: "Space", Label: "Play / Pause", Keymap: true, ContextHelp: true, Primary: true, HintWhen: func(m *Model) bool { return hasTracks(m) || m.isPlaying() }},
	{Mode: commandModeProvider | commandModeProviderPill, Keys: []string{"space"}, KeyLabel: "Space", Label: "Play / Pause", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Play selected track", Hint: "Play", Keymap: true, ContextHelp: true, Prominent: true, HintWhen: hasTracks},
	{Mode: commandModeMain, Keys: []string{"/"}, KeyLabel: "/", Label: "Filter/search list", Hint: "Filter", Keymap: true, ContextHelp: true, Prominent: true, HintWhen: hasTracks},
	{Mode: commandModeProvider, Keys: []string{"/"}, KeyLabel: "/", Label: "Filter", LabelFor: func(m *Model) string {
		if _, ok := provider.As[provider.CatalogSearcher](m.provider); ok {
			return "Search"
		}
		return "Filter"
	}, ContextHelp: true, Prominent: true},
	{Mode: commandModeMain | commandModeProvider, Keys: []string{"o"}, KeyLabel: "o", Label: "Open file browser", Hint: "Files", Keymap: true, ContextHelp: true},
	{Mode: commandModeMain | commandModeProvider, Keys: []string{"u"}, KeyLabel: "u", Label: "Load URL (stream/playlist)", Hint: "URL", Keymap: true, ContextHelp: true},
	{Mode: playerModes, Keys: []string{"s"}, KeyLabel: "s", Label: "Stop", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"alt+n"}, KeyLabel: "Alt+N", Label: "Jump to the playing track", Keymap: true},
	{Mode: listeningModes, Keys: []string{"\\"}, KeyLabel: "\\", Label: "Mute or restore audio", Keymap: true},
	{Mode: listeningModes, Keys: []string{"alt+t"}, KeyLabel: "Alt+T", Label: "Cycle elapsed, remaining and total time", Keymap: true},
	{Mode: listeningModes, Keys: []string{"alt+l"}, KeyLabel: "Alt+L", Label: "Toggle playlist time and gapless status", Keymap: true},
	{Mode: listeningModes, Keys: []string{"Z"}, KeyLabel: "Z", Label: "Sleep timer: 15, 30, 45, 60, 90 min or off", Keymap: true},
	{Mode: commandModeMain | commandModeProvider, Keys: []string{"alt+r"}, KeyLabel: "Alt+R", Label: "Restore this source's last playback", Keymap: true},
	{Mode: commandModePlaylistManager, Keys: []string{"alt+r"}, KeyLabel: "Alt+R", Label: "Restore this source's last playback", Keymap: true, Enabled: (*Model).localManagerInline},
	{Mode: playerModes, Keys: []string{">", "."}, KeyLabel: "> .", RunKey: ">", Label: "Next track", Keymap: true},
	{Mode: playerModes, Keys: []string{"<", ","}, KeyLabel: "< ,", RunKey: "<", Label: "Previous track", Keymap: true},
	{Mode: commandModeMain | commandModeProvider, Keys: []string{"left", "right"}, KeyLabel: "Left Right", Label: "Seek +/-5s", Keymap: true},
	{Mode: playerModes, Keys: []string{"shift+left", "shift+right"}, KeyLabel: "Shift+Left Right", Label: "Seek +/-large step", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "j"}, KeyLabel: "Nj", Label: "Seek to N x 10% of track (e.g. 7j = 70%)", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"*", "0", "1", "2", "3", "4", "5"}, KeyLabel: "* then 0-5", Label: "Rate selected track", Keymap: true},
	{Mode: playerModes, Keys: []string{"+", "=", "-"}, KeyLabel: "+ -", Label: "Volume up/down", Keymap: true},
	{Mode: playerModes, Keys: []string{"]", "["}, KeyLabel: "] [", Label: "Speed up/down (+/-0.25x)", Keymap: true},
	{Mode: playerModes, Keys: []string{"z"}, KeyLabel: "z", Label: "Toggle shuffle", Keymap: true},
	{Mode: playerModes, Keys: []string{"r"}, KeyLabel: "r", Label: "Cycle repeat", Keymap: true},
	{Mode: playerModes, Keys: []string{"m"}, KeyLabel: "m", Label: "Toggle mono", Keymap: true},
	{Mode: playerModes, Keys: []string{"e"}, KeyLabel: "e", Label: "Cycle EQ preset", Enabled: (*Model).eqKeysOn, Keymap: true},
	{Mode: playerModes, Keys: []string{"alt+e"}, KeyLabel: "Alt+E", Label: "Previous EQ preset", Enabled: (*Model).eqKeysOn, Keymap: true},
	{Mode: playerModes, Keys: []string{"t"}, KeyLabel: "t", Label: "Choose theme", Keymap: true},
	{Mode: playerModes, Keys: []string{"v"}, KeyLabel: "v", Label: "Cycle visualizer", Enabled: func(m *Model) bool { return !m.simplified }, Keymap: true},
	{Mode: playerModes, Keys: []string{"ctrl+v"}, KeyLabel: "Ctrl+V", Label: "Choose visualizer", Enabled: func(m *Model) bool { return !m.simplified }, Keymap: true},
	{Mode: playerModes, Keys: []string{"V"}, KeyLabel: "V", Label: "Full-screen visualizer", Enabled: func(m *Model) bool { return !m.simplified }, Keymap: true},
	{Mode: commandModeMain, Keys: []string{"up", "down", "k", "j"}, KeyLabel: "Up Down", Label: "Playlist scroll / EQ adjust (wraps around)", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"pgup", "pgdown", "ctrl+u", "ctrl+d"}, KeyLabel: "PgUp PgDn / Ctrl+U D", Label: "Scroll playlist/browser by page", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"home", "end", "g", "G"}, KeyLabel: "Home End / g G", Label: "Go to top/end of playlist/browser", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"shift+up", "shift+down"}, KeyLabel: "Shift+Up Down", Label: "Move track up/down", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"ctrl+o"}, KeyLabel: "Ctrl+O", Label: "Reverse playlist order", Keymap: true},
	{Mode: commandModeEQ, Keys: []string{"left", "right", "h", "l"}, KeyLabel: "Left Right", Label: "Select band", ContextHelp: true},
	{Mode: commandModeMain, Keys: []string{"f"}, KeyLabel: "f", Label: "Favorite track / station", LabelFor: func(m *Model) string {
		if m.selectedPlaylistStarAction() == starRadioFavorite {
			return "Favorite station"
		}
		return "Favorite track"
	}, Enabled: func(m *Model) bool { return m.selectedPlaylistStarAction() != starUnavailable }, Keymap: true, ContextHelp: true, Prominent: true},
	{Mode: commandModeMain, Keys: []string{"a"}, KeyLabel: "a", Label: "Toggle queue (play next)", Hint: "Queue", Keymap: true, ContextHelp: true},
	{Mode: commandModeMain, Keys: []string{"A"}, KeyLabel: "A", Label: "Queue manager", Keymap: true},
	{Mode: commandModeMain | commandModeProvider, Keys: []string{"F"}, KeyLabel: "F", Label: "Subscribed shows", Enabled: func(m *Model) bool { return m.hasSubscriptions() }, Keymap: true},

	{Mode: commandModeSubs, Keys: []string{"up", "down", "j", "k"}, KeyLabel: "Up Down", Label: "Navigate", Keymap: true},
	{Mode: commandModeSubs, Keys: []string{"/"}, KeyLabel: "/", Label: "Filter", Keymap: true, ContextHelp: true},
	{Mode: commandModeSubs, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Append episodes and play first", Hint: "Play", Keymap: true, ContextHelp: true, Primary: true},
	{Mode: commandModeSubs, Keys: []string{"a"}, KeyLabel: "a", Label: "Append episodes", Hint: "Append", Keymap: true, ContextHelp: true},
	{Mode: commandModeSubs, Keys: []string{"q"}, KeyLabel: "q", Label: "Append and queue episodes", Hint: "Queue", Keymap: true, ContextHelp: true},
	{Mode: commandModeSubs, Keys: []string{"l"}, KeyLabel: "l", Label: "Latest episode, added to the queue", Keymap: true, ContextHelp: true},
	{Mode: commandModeSubs, Keys: []string{"L"}, KeyLabel: "L", Label: "Latest from every show", Keymap: true, ContextHelp: true},
	{Mode: commandModeSubs, Keys: []string{"esc", "F"}, KeyLabel: "Esc", RunKey: "esc", Label: "Close", ContextHelp: true, Cancel: true},
	{Mode: commandModeMain, Keys: []string{"x"}, KeyLabel: "x", Label: "Remove selected track from playlist", Destructive: true, Keymap: true},
	{Mode: commandModeMain, Keys: []string{"w"}, KeyLabel: "w", Label: "Save track to playlist", Keymap: true},
	{Mode: commandModeMain | commandModeProvider, Keys: []string{"N"}, KeyLabel: "N", Label: "Browse provider", LabelFor: func(m *Model) string {
		if _, ok := m.selectedTrackArtistBrowserTarget(); ok {
			return "Browse creator"
		}
		return "Browse provider"
	}, Enabled: func(m *Model) bool { return m.canOpenProviderBrowser() }, Keymap: true, ContextHelp: true, Prominent: true},
	{Mode: commandModeMain, Keys: []string{"L"}, KeyLabel: "L", Label: "Open Local provider", Keymap: true},
	{Mode: commandModeMain | commandModeProvider, Keys: []string{"R"}, KeyLabel: "R", Label: "Open radio provider", LabelFor: (*Model).radioShortcutLabel, Keymap: true, ContextHelp: true, Prominent: true, HintWhen: (*Model).radioShortcutHint},
	{Mode: commandModeMain, Keys: []string{"O"}, KeyLabel: "O", Label: "Open Podcasts provider", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"S"}, KeyLabel: "S", Label: "Open Spotify provider", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"P"}, KeyLabel: "P", Label: "Open Plex provider", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"Y"}, KeyLabel: "Y", Label: "Open YouTube provider, again for YouTube and YouTube Music", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"C"}, KeyLabel: "C", Label: "Open SoundCloud provider", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"X"}, KeyLabel: "X", Label: "Open Mixcloud provider", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"M"}, KeyLabel: "M", Label: "Open NetEase provider", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"J"}, KeyLabel: "J", Label: "Open Jellyfin provider", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"E"}, KeyLabel: "E", Label: "Open Emby provider", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"B"}, KeyLabel: "B", Label: "Open Audiobookshelf provider", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"Q"}, KeyLabel: "Q", Label: "Open Qobuz provider", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"T"}, KeyLabel: "T", Label: "Open Tidal provider", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"I"}, KeyLabel: "I", Label: "Open iBroadcast provider", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"K"}, KeyLabel: "K", Label: "Open Bandcamp provider", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"U"}, KeyLabel: "U", Label: "Open Telegram provider", Keymap: true},
	{Mode: commandModeMain | commandModeProvider, Keys: []string{"ctrl+j"}, KeyLabel: "Ctrl+J", Label: "Jump to time", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"p"}, KeyLabel: "p", Label: "Playlist", Keymap: true},
	{Mode: commandModeProvider, Keys: []string{"p"}, KeyLabel: "p", Label: "Playlist", Keymap: true, ContextHelp: true, Enabled: func(m *Model) bool {
		return m.localProvider != nil
	}},
	{Mode: commandModeProvider, Keys: []string{"ctrl+p"}, KeyLabel: "Ctrl+P", Label: "Pick chats", Keymap: true, Enabled: func(m *Model) bool {
		_, ok := provider.As[provider.ChatFilter](m.provider)
		return ok
	}},
	{Mode: commandModeMain, Keys: []string{"ctrl+h"}, KeyLabel: "Ctrl+H", Label: "Toggle album headers", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"ctrl+g"}, KeyLabel: "Ctrl+G", Label: "Toggle key-binding hint bar", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"ctrl+b"}, KeyLabel: "Ctrl+B", Label: "Open/close the settings pane", Enabled: func(m *Model) bool {
		return !m.simplified && m.layout.tier == layoutFull
	}, Keymap: true},
	{Mode: commandModeMain, Keys: []string{"i"}, KeyLabel: "i", Label: "Track info / metadata", Keymap: true, ContextHelp: true},
	{Mode: commandModeMain | commandModeInfo, Keys: []string{"ctrl+i"}, KeyLabel: "Ctrl+I", Label: "Metadata", Keymap: true, ContextHelp: true, HintWhen: (*Model).ctrlIWorks},
	{Mode: commandModeMain, Keys: []string{"ctrl+s"}, KeyLabel: "Ctrl+S", Label: "Save/download current track", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"ctrl+x"}, KeyLabel: "Ctrl+X", Label: "Expand/collapse view", Enabled: func(m *Model) bool { return !m.simplified }, Keymap: true},
	{Mode: commandModeMain, Keys: []string{"ctrl+x"}, KeyLabel: "Ctrl+X", Label: "Expand", Enabled: func(m *Model) bool {
		return !m.simplified && !m.heightExpanded && m.layout.bodyRows > m.plVisible
	}},
	{Mode: commandModeMain, Keys: []string{"d"}, KeyLabel: "d", Label: "Audio device picker", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"y"}, KeyLabel: "y", Label: "Show lyrics", Keymap: true},
	{Mode: commandModeMain | commandModeProvider | commandModeProviderPill | commandModeVolume | commandModeEQ | commandModeShuffle | commandModeRepeat | commandModeSpeed, Keys: []string{"tab", "shift+tab"}, KeyLabel: "Tab/Shift+Tab", Label: "Focus", Keymap: true, ContextHelp: true},
	{Mode: commandModeMain, Keys: []string{"esc", "backspace", "b"}, KeyLabel: "Esc", RunKey: "esc", Label: "Back to provider", Hint: "Source", Keymap: true, ContextHelp: true, Cancel: true},
	{Mode: commandModeAny, Keys: []string{"ctrl+k"}, KeyLabel: "Ctrl+K", Label: "Help", LabelFor: func(m *Model) string {
		if m.keymap.visible {
			return "Close"
		}
		return "Help"
	}, Keymap: true, ContextHelp: true, Help: true},
	{Mode: commandModeAny, Keys: []string{"?"}, KeyLabel: "?", Label: "Help", Keymap: true, Enabled: (*Model).questionHelpAvailable},
	{Mode: commandModeAny, Keys: []string{"ctrl+c"}, KeyLabel: "Ctrl+C", Label: "Quit", Keymap: true},
	// q quits only from the player and its focused controls. Overlays use it
	// to close or to queue, so the keymap must not run it as quit there.
	{Mode: commandModeMain | commandModeProvider | commandModeProviderPill | commandModeEQ | commandModeVolume | commandModeShuffle | commandModeRepeat | commandModeSpeed, Keys: []string{"q"}, KeyLabel: "q", Label: "Quit", Keymap: true, Enabled: func(m *Model) bool { return !m.subs.visible }},
	{Mode: commandModeAny, Keys: []string{"ctrl+z"}, KeyLabel: "Ctrl+Z", Label: "Undo last edit", Keymap: true},
	{Mode: commandModeMain, Keys: []string{"ctrl+r"}, KeyLabel: "Ctrl+R", Label: "Retry the failed load", Hint: "Retry", Keymap: true, ContextHelp: true, Prominent: true, Enabled: func(m *Model) bool { return m.retryableLoad() != nil }},
	{Mode: commandModeProvider, Keys: []string{"ctrl+r"}, KeyLabel: "Ctrl+R", Label: "Refresh provider", Hint: "Retry", ContextHelp: true, Primary: true, Enabled: func(m *Model) bool {
		return m.provPane.listErr != nil && !m.provPane.loading && len(m.provPane.lists) == 0
	}},
	{Mode: commandModeProvider, Keys: []string{"ctrl+r"}, KeyLabel: "Ctrl+R", Label: "Refresh provider", Hint: "Refresh", Keymap: true, ContextHelp: true, Enabled: func(m *Model) bool {
		return !m.provPane.loading && (m.provPane.listErr == nil || len(m.provPane.lists) > 0)
	}},

	// Shared text editing is reserved even though these are intentionally absent
	// from the global keymap, where they would be misleading outside a field.
	{Mode: commandModeKeymapSearch | commandModeFileBrowserSearch | commandModeNavSearch | commandModePlaylistManagerInput | commandModePlaylistPickerInput | commandModeSearch | commandModeNetSearch | commandModeSearchOverlay | commandModeJump | commandModeURL | commandModeAuthCode | commandModeThemePickerFilter | commandModeVisPickerFilter | commandModeProviderSearch, Keys: []string{"left", "right", "home", "end", "ctrl+a", "ctrl+e", "backspace", "delete", "ctrl+w", "ctrl+u"}, KeyLabel: "Text editor", Label: "Move cursor and delete text"},

	{Mode: commandModeProvider, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Load", LabelFor: func(m *Model) string {
		if m.provPane.signIn {
			return "Sign in"
		}
		if m.selectedProviderListIsBrowseEntry() {
			return "Open"
		}
		return "Load"
	}, ContextHelp: true, Primary: true, Enabled: func(m *Model) bool {
		return m.provPane.signIn || m.canOpenProviderList(m.provPane.cursor) || (!m.provPane.loading && (m.provPane.listErr == nil || len(m.provPane.lists) > 0))
	}},
	{Mode: commandModeProvider, Keys: []string{"esc", "backspace", "b"}, KeyLabel: "Esc", RunKey: "esc", Label: "Back", LabelFor: func(m *Model) string {
		if m.providerCatalogSearching() {
			return "Clear search"
		}
		return "Back"
	}, ContextHelp: true, Cancel: true},
	{Mode: commandModeProvider, Keys: []string{"l"}, KeyLabel: "l", Label: "Latest episode, added to the queue", Keymap: true, ContextHelp: true, Enabled: func(m *Model) bool {
		_, _, ok := m.selectedProviderShow()
		return ok
	}},
	{Mode: commandModeProvider, Keys: []string{"a"}, KeyLabel: "a", Label: "Append every episode", Keymap: true, Enabled: func(m *Model) bool {
		_, _, ok := m.selectedProviderShow()
		return ok
	}},
	{Mode: commandModeProvider, Keys: []string{"f"}, KeyLabel: "f", Label: "Favorite", LabelFor: func(m *Model) string {
		return favoriteLabel(m.provider, m.provPane.lists[m.provPane.cursor].ID, "Favorite")
	}, ContextHelp: true, Prominent: true, Enabled: func(m *Model) bool {
		_, ok := provider.As[provider.FavoriteToggler](m.provider)
		if !ok || m.provPane.loading || m.provPane.cursor < 0 || m.provPane.cursor >= len(m.provPane.lists) || m.selectedProviderListIsBrowseEntry() {
			return false
		}
		if sl, ok := provider.As[provider.SectionedList](m.provider); ok {
			return sl.IsFavoritableID(m.provPane.lists[m.provPane.cursor].ID)
		}
		return true
	}},
	{Mode: commandModeNetSearch | commandModeSearchOverlay, Keys: []string{"a"}, KeyLabel: "a", Label: "Add to end", ContextHelp: true, Prominent: true, Enabled: hasSearchSelection},
	{Mode: commandModeNetSearch | commandModeSearchOverlay, Keys: []string{"q"}, KeyLabel: "q", Label: "Play next", ContextHelp: true, Prominent: true, Enabled: hasSearchSelection},
	{Mode: commandModeSearchOverlay, Keys: []string{"f"}, KeyLabel: "f", Label: "Favorite album", LabelFor: func(m *Model) string {
		return favoriteLabel(m.searchOverlay.prov, m.searchOverlay.results[m.searchOverlay.cursor].AlbumID(), "Favorite album")
	}, ContextHelp: true, Prominent: true, Enabled: func(m *Model) bool {
		_, ok := provider.As[provider.FavoriteToggler](m.searchOverlay.prov)
		return ok && m.searchOverlay.screen == searchOverlayResults && !m.searchOverlayBusy() && !m.searchOverlay.confirmReplace &&
			m.searchOverlay.cursor >= 0 && m.searchOverlay.cursor < len(m.searchOverlay.results) &&
			m.searchOverlay.results[m.searchOverlay.cursor].IsAlbum() && m.searchOverlay.results[m.searchOverlay.cursor].AlbumID() != ""
	}},
	{Mode: commandModeSearchOverlay, Keys: []string{"f"}, KeyLabel: "f", Label: "Favorite track", ContextHelp: true, Prominent: true, Enabled: func(m *Model) bool {
		return m.favStore != nil && m.searchOverlay.screen == searchOverlayResults && !m.searchOverlayBusy() && !m.searchOverlay.confirmReplace &&
			m.searchOverlay.cursor >= 0 && m.searchOverlay.cursor < len(m.searchOverlay.results) &&
			!m.searchOverlay.results[m.searchOverlay.cursor].IsAlbum()
	}},
	{Mode: commandModeNetSearch, Keys: []string{"f"}, KeyLabel: "f", Label: "Favorite track", ContextHelp: true, Enabled: func(m *Model) bool {
		return m.favStore != nil && m.netSearch.screen == netSearchResults && !m.netSearch.loading && len(m.netSearch.results) > 0
	}},
	{Mode: commandModeSearchOverlay, Keys: []string{"R"}, KeyLabel: "R", Label: "Replace playlist", Destructive: true, Keymap: true, ContextHelp: true, Enabled: func(m *Model) bool {
		return m.searchOverlay.screen == searchOverlayResults && !m.searchOverlayBusy() && !m.searchOverlay.confirmReplace &&
			m.searchOverlay.cursor >= 0 && m.searchOverlay.cursor < len(m.searchOverlay.results)
	}},
	{Mode: commandModeSearchOverlay, Keys: []string{"w", "p"}, KeyLabel: "w", RunKey: "w", Label: "Save to playlist", Keymap: true, ContextHelp: true, Enabled: func(m *Model) bool {
		_, ok := provider.As[provider.PlaylistWriter](m.searchOverlay.prov)
		return ok && m.searchOverlay.screen == searchOverlayResults && !m.searchOverlayBusy() && !m.searchOverlay.confirmReplace &&
			m.searchOverlay.cursor >= 0 && m.searchOverlay.cursor < len(m.searchOverlay.results)
	}},
	{Mode: commandModeEQ, Keys: []string{"up", "down"}, KeyLabel: "Up Down", Label: "Gain", ContextHelp: true, Prominent: true},
	{Mode: commandModeSpeed, Keys: []string{"left", "right"}, KeyLabel: "Left Right", Label: "Speed", ContextHelp: true, Prominent: true},
	{Mode: commandModeVolume, Keys: []string{"left", "right", "up", "down", "h", "l", "k", "j"}, KeyLabel: "Arrows", Label: "Volume +/-1dB", ContextHelp: true, Primary: true},
	{Mode: commandModeShuffle, Keys: []string{"enter", "left", "right", "up", "down", "h", "l", "k", "j"}, KeyLabel: "Enter / Arrows", RunKey: "enter", Label: "Toggle shuffle", ContextHelp: true, Primary: true},
	{Mode: commandModeRepeat, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Cycle repeat", ContextHelp: true, Primary: true},
	{Mode: commandModeRepeat, Keys: []string{"left", "right", "up", "down", "h", "l", "k", "j"}, KeyLabel: "Arrows", Label: "Repeat next/previous", Hint: "Choose", ContextHelp: true, Prominent: true},
	{Mode: commandModeProviderPill, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Open", ContextHelp: true, Primary: true},
	{Mode: commandModeProviderPill, Keys: []string{"left", "right", "h", "l"}, KeyLabel: "Left Right", Label: "Choose source", ContextHelp: true, Prominent: true},
	{Mode: commandModeProviderPill | commandModeVolume | commandModeEQ | commandModeShuffle | commandModeRepeat | commandModeSpeed, Keys: []string{"esc", "backspace", "b"}, KeyLabel: "Esc", RunKey: "esc", Label: "Playlist", ContextHelp: true, Cancel: true},
	{Mode: commandModeNavBrowser, Keys: []string{"esc", "b", "h", "left", "backspace"}, KeyLabel: "Esc", Label: "Back", RunKey: "esc", ContextHelp: true, Cancel: true},
	{Mode: commandModeMain | commandModeProvider | commandModeNavBrowser, Keys: []string{"ctrl+f"}, KeyLabel: "Ctrl+F", Label: "Search active provider or YouTube", Hint: "Search", Keymap: true, ContextHelp: true},
	{Mode: commandModeKeymap | commandModePlaylistPicker | commandModePlaylistManager | commandModeQueue | commandModeDevicePicker, Keys: []string{"esc", "q"}, KeyLabel: "Esc", RunKey: "esc", Label: "Back", ContextHelp: true, Cancel: true},
	{Mode: commandModeFileBrowser, Keys: []string{"esc", "q"}, KeyLabel: "Esc", RunKey: "esc", Label: "Back", LabelFor: func(m *Model) string {
		if m.fileBrowser.targetPlaylist != "" {
			return "Done" // it also adds the marked rows to the playlist
		}
		return "Back"
	}, ContextHelp: true, Cancel: true},
	{Mode: commandModeKeymapSearch | commandModeFileBrowserSearch | commandModeNavSearch | commandModeThemePickerFilter | commandModeVisPickerFilter | commandModeSubsFilter | commandModePlaylistManagerInput | commandModePlaylistPickerInput | commandModeSearch | commandModeNetSearch | commandModeSearchOverlay | commandModeJump | commandModeURL | commandModeAuthCode | commandModeProviderSearch, Keys: []string{"esc"}, KeyLabel: "Esc", Label: "Cancel", ContextHelp: true, Cancel: true},
	{Mode: commandModeKeymapSearch | commandModeFileBrowserSearch | commandModeNavSearch | commandModeThemePickerFilter | commandModeVisPickerFilter | commandModeSubsFilter, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Apply filter", ContextHelp: true, Primary: true},
	{Mode: commandModeAuthCode, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Confirm", ContextHelp: true, Primary: true},
	{Mode: commandModePlaylistManagerInput | commandModePlaylistPickerInput, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Confirm", LabelFor: func(m *Model) string {
		if m.filtersPlaylists() {
			return "Apply filter"
		}
		return "Confirm"
	}, ContextHelp: true, Primary: true},
	{Mode: commandModeSearch, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Play", ContextHelp: true, Primary: true},
	{Mode: commandModeURL, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Load", ContextHelp: true, Primary: true},
	{Mode: commandModeJump, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Jump", ContextHelp: true, Primary: true},
	{Mode: commandModeProviderSearch, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Select", LabelFor: func(m *Model) string {
		if _, ok := provider.As[provider.CatalogSearcher](m.provider); ok {
			return "Search"
		}
		return "Select"
	}, ContextHelp: true, Primary: true},
	{Mode: commandModeNetSearch | commandModeSearchOverlay, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Search", LabelFor: func(m *Model) string {
		switch {
		case m.searchOverlay.confirmReplace:
			return "Replace"
		case m.searchOverlay.screen == searchOverlayNewName || m.searchOverlay.screen == searchOverlayPlaylist:
			return "Save"
		case m.searchOverlay.screen == searchOverlayResults || m.netSearch.screen == netSearchResults:
			return "Play"
		}
		return "Search"
	}, ContextHelp: true, Primary: true},
	{Mode: commandModeNavBrowser | commandModePlaylistManager | commandModePlaylistPicker | commandModeQueue | commandModeDevicePicker, Keys: []string{"up", "down", "k", "j"}, KeyLabel: "Up Down", Label: "Navigate", ContextHelp: true},
	// k and j type into the provider filter.
	{Mode: commandModeProviderSearch, Keys: []string{"up", "down"}, KeyLabel: "Up Down", Label: "Navigate", ContextHelp: true},
	{Mode: commandModeNavBrowser, Keys: []string{"enter", "l", "right"}, KeyLabel: "Enter", RunKey: "enter", Label: "Open", LabelFor: func(m *Model) string {
		if m.navView() == navViewTracks {
			return "Play"
		}
		return "Open"
	}, ContextHelp: true, Primary: true},
	{Mode: commandModeNavBrowser, Keys: []string{"a"}, KeyLabel: "a", Label: "Append all", ContextHelp: true, Prominent: true, Enabled: navTrackSelected},
	{Mode: commandModeNavBrowser, Keys: []string{"q"}, KeyLabel: "q", Label: "Play next", ContextHelp: true, Prominent: true, Enabled: navTrackSelected},
	{Mode: commandModeFileBrowser, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Open", LabelFor: func(m *Model) string {
		if len(m.fileBrowser.selected) > 0 {
			return "Add marked"
		}
		return "Open"
	}, ContextHelp: true, Primary: true},
	{Mode: commandModePlaylistManager, Keys: []string{"enter", "right", "l"}, KeyLabel: "Enter", RunKey: "enter", Label: "Open", LabelFor: func(m *Model) string {
		switch {
		case m.plManager.screen == plMgrScreenTracks:
			return "Play"
		case m.plMgrPlaylistRealIndex(m.plManager.cursor) < 0:
			return "New"
		}
		return "Open"
	}, ContextHelp: true, Primary: true},
	{Mode: commandModePlaylistPicker | commandModeDevicePicker, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Select", ContextHelp: true, Primary: true},
	{Mode: commandModePlaylistPicker, Keys: []string{"p"}, KeyLabel: "p", Label: "Add to the start instead", Keymap: true, ContextHelp: true},
	{Mode: commandModePlaylistManager, Keys: []string{"A"}, KeyLabel: "A", Label: "Add to the current playlist", Keymap: true, ContextHelp: true},
	{Mode: commandModeNavBrowser, Keys: []string{"/"}, KeyLabel: "/", Label: "Filter", ContextHelp: true, Prominent: true, Enabled: func(m *Model) bool { return m.navBrowser.mode != navBrowseModeMenu }},
	{Mode: commandModeNavBrowser, Keys: []string{"f"}, KeyLabel: "f", Label: "Favorite album", LabelFor: func(m *Model) string {
		return favoriteLabel(m.navBrowser.prov, m.navBrowser.albums[m.selectedNavRawIndex(len(m.navBrowser.albums))].ID, "Favorite album")
	}, ContextHelp: true, Prominent: true, Enabled: func(m *Model) bool {
		_, ok := provider.As[provider.FavoriteToggler](m.navBrowser.prov)
		idx := m.selectedNavRawIndex(len(m.navBrowser.albums))
		return ok && m.navView() == navViewAlbums && !m.navBrowser.loading && !m.navBrowser.albumLoading &&
			idx >= 0 && m.navBrowser.albums[idx].ID != ""
	}},
	{Mode: commandModeNavBrowser, Keys: []string{"f"}, KeyLabel: "f", Label: "Favorite track", ContextHelp: true, Prominent: true, Enabled: func(m *Model) bool {
		return m.favStore != nil && m.navView() == navViewTracks && !m.navBrowser.confirmReplace &&
			m.selectedNavRawIndex(len(m.navBrowser.tracks)) >= 0
	}},
	{Mode: commandModeNavBrowser, Keys: []string{"s"}, KeyLabel: "s", Label: "Sort albums", Keymap: true, ContextHelp: true, Enabled: func(m *Model) bool {
		if m.navBrowser.mode != navBrowseModeByAlbum || m.navBrowser.screen != navBrowseScreenList {
			return false
		}
		_, ok := provider.As[provider.AlbumBrowser](m.navBrowser.prov)
		return ok && !m.navBrowser.albumLoading
	}},
	{Mode: commandModeNavBrowser, Keys: []string{"f"}, KeyLabel: "f", Label: "Favorite genre", LabelFor: func(m *Model) string {
		genre, _ := m.selectedNavGenre()
		return m.navLabels().genreFavoriteAction(genre.Favorite)
	}, ContextHelp: true, Enabled: func(m *Model) bool {
		_, canFavorite := provider.As[provider.GenreFavoriteToggler](m.navGenreBrowser())
		return canFavorite && m.navBrowser.mode == navBrowseModeByGenre && m.navBrowser.screen == navBrowseScreenList && !m.navBrowser.loading
	}},
	{Mode: commandModeKeymap, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Run", LabelFor: func(m *Model) string {
		if entry, ok := m.selectedKeymapEntry(); ok && entry.run == "" {
			return "Explain"
		}
		return "Run"
	}, ContextHelp: true, Primary: true},
	{Mode: commandModeKeymap, Keys: []string{"/"}, KeyLabel: "/", Label: "Filter", ContextHelp: true},
	{Mode: commandModeInfo, Keys: []string{"up", "down", "j", "k"}, KeyLabel: "Up Down", Label: "Scroll", ContextHelp: true, Prominent: true},
	{Mode: commandModeThemePicker, Keys: []string{"esc", "q"}, KeyLabel: "Esc", RunKey: "esc", Label: "Cancel preview", ContextHelp: true, Cancel: true},
	{Mode: commandModeThemePicker, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Save", ContextHelp: true, Primary: true},
	{Mode: commandModeThemePicker, Keys: []string{"up", "down", "k", "j"}, KeyLabel: "Up Down", Label: "Preview", ContextHelp: true},
	{Mode: commandModeThemePicker, Keys: []string{"/"}, KeyLabel: "/", Label: "Filter", ContextHelp: true, Prominent: true},
	{Mode: commandModeVisPicker, Keys: []string{"esc", "q"}, KeyLabel: "Esc", RunKey: "esc", Label: "Cancel preview", ContextHelp: true, Cancel: true},
	{Mode: commandModeVisPicker, Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Save", ContextHelp: true, Primary: true},
	{Mode: commandModeVisPicker, Keys: []string{"up", "down", "k", "j"}, KeyLabel: "Up Down", Label: "Preview", ContextHelp: true},
	{Mode: commandModeVisPicker, Keys: []string{"/"}, KeyLabel: "/", Label: "Filter", ContextHelp: true, Prominent: true},
	{Mode: commandModeQueue, Keys: []string{"d"}, KeyLabel: "d", Label: "Audio device picker", Keymap: true, ContextHelp: true},
	{Mode: commandModeQueue, Keys: []string{"x"}, KeyLabel: "x", Label: "Remove", Destructive: true, ContextHelp: true, Primary: true, Enabled: func(m *Model) bool { return m.playlist != nil && m.playlist.QueueLen() > 0 }},
	{Mode: commandModeQueue, Keys: []string{"c"}, KeyLabel: "c", Label: "Clear", Destructive: true, ContextHelp: true, Enabled: func(m *Model) bool { return m.playlist != nil && m.playlist.QueueLen() > 0 }},
	{Mode: commandModeFileBrowser, Keys: []string{"R"}, KeyLabel: "R", Label: "Replace playlist", Destructive: true, ContextHelp: true, Enabled: filesMarked},
	{Mode: commandModeNavBrowser, Keys: []string{"R"}, KeyLabel: "R", Label: "Replace playlist", Destructive: true, ContextHelp: true, Enabled: navTrackSelected},
	{Mode: commandModeLyrics, Keys: []string{"r"}, KeyLabel: "r", Label: "Retry", ContextHelp: true, Primary: true, Enabled: func(m *Model) bool { return !m.lyrics.loading && (m.lyrics.err != nil || len(m.lyrics.lines) == 0) }},
	{Mode: commandModeLyrics, Keys: []string{"[", "]"}, KeyLabel: "[ ]", Label: "Sync offset (−/+250 ms)", ContextHelp: true, Keymap: true, Enabled: func(m *Model) bool { return m.lyricsSyncable() && m.lyricsHaveTimestamps() }},
	{Mode: commandModeLyrics, Keys: []string{"space"}, KeyLabel: "Space", Label: "Play / Pause", Keymap: true, ContextHelp: true},
	{Mode: commandModeLyrics, Keys: []string{">", "."}, KeyLabel: "> .", RunKey: ">", Label: "Next track", Hint: "Next", Keymap: true, ContextHelp: true},
	{Mode: commandModeLyrics, Keys: []string{"<", ","}, KeyLabel: "< ,", RunKey: "<", Label: "Previous track", Hint: "Prev", Keymap: true, ContextHelp: true},
	{Mode: commandModeLyrics, Keys: []string{"left", "right"}, KeyLabel: "Left Right", Label: "Seek +/-5s", Hint: "Seek", Keymap: true, ContextHelp: true},
	{Mode: commandModeLyrics, Keys: []string{"shift+left", "shift+right"}, KeyLabel: "Shift+Left Right", Label: "Seek +/-large step", Keymap: true},
	{Mode: commandModeLyrics, Keys: []string{"+", "=", "-"}, KeyLabel: "+ -", Label: "Volume up/down", Hint: "Vol", Keymap: true, ContextHelp: true},
	{Mode: commandModeLyrics | commandModeInfo, Keys: []string{"esc", "q"}, KeyLabel: "Esc", RunKey: "esc", Label: "Close", ContextHelp: true, Cancel: true},
	{Mode: commandModePlaylistManager | commandModePlaylistPicker, Keys: []string{"/"}, KeyLabel: "/", Label: "Filter", ContextHelp: true, Prominent: true},
	{Mode: commandModePlaylistManager, Keys: []string{"a"}, KeyLabel: "a", Label: "New playlist", ContextHelp: true, Prominent: true, Enabled: func(m *Model) bool {
		return m.plManager.visible && m.plManager.screen == plMgrScreenList
	}},
	{Mode: commandModePlaylistManager, Keys: []string{"w"}, KeyLabel: "w", Label: "Save the loaded list", Hint: "Save list", Keymap: true, ContextHelp: true, Prominent: true, Enabled: func(m *Model) bool {
		return m.plManager.screen == plMgrScreenList && m.playlist != nil && m.playlist.Len() > 0
	}},
	{Mode: commandModePlaylistManager, Keys: []string{"D"}, KeyLabel: "D", Label: "Add dir sources", ContextHelp: true, Enabled: func(m *Model) bool {
		if !m.plManager.visible {
			return false
		}
		switch m.plManager.screen {
		case plMgrScreenTracks:
			return plMgrVirtualPlaylistName(m.plManager.selPlaylist) == ""
		case plMgrScreenList:
			idx := m.plMgrPlaylistRealIndex(m.plManager.cursor)
			return idx >= 0 && plMgrVirtualPlaylistName(m.plManager.playlists[idx].Name) == ""
		default:
			return false
		}
	}},
	{Mode: commandModePlaylistManager, Keys: []string{"f"}, KeyLabel: "f", Label: "Favorite track", ContextHelp: true, Enabled: func(m *Model) bool {
		return m.plManager.visible && m.plManager.screen == plMgrScreenTracks && m.favStore != nil
	}},
	{Mode: commandModePlaylistManager, Keys: []string{"shift+up", "shift+down", "[", "]"}, KeyLabel: "Shift+Up Down", Label: "Reorder", ContextHelp: true, Enabled: func(m *Model) bool {
		return m.plMgrEditableTracks() && m.plManager.filter == ""
	}},
	{Mode: commandModePlaylistManagerDirs, Keys: []string{"esc", "backspace", "h", "left", "q"}, KeyLabel: "Esc", RunKey: "esc", Label: "Back to tracks", ContextHelp: true, Cancel: true},
	{Mode: commandModePlaylistManagerDirs, Keys: []string{"a"}, KeyLabel: "a", Label: "Add dir", ContextHelp: true, Primary: true},
	{Mode: commandModePlaylistManagerDirs, Keys: []string{"d"}, KeyLabel: "d", Label: "Audio device picker", Keymap: true, ContextHelp: true},
	{Mode: commandModePlaylistManagerDirs, Keys: []string{"x"}, KeyLabel: "x", Label: "Remove", Destructive: true, ContextHelp: true},
	{Mode: commandModePlaylistManagerDirs, Keys: []string{"r"}, KeyLabel: "r", Label: "Toggle recursive", ContextHelp: true},
	{Mode: commandModePlaylistManagerDirs, Keys: []string{"u"}, KeyLabel: "u", Label: "Undo", Keymap: true},
	{Mode: commandModePlaylistManagerDirs, Keys: []string{"up", "down", "k", "j"}, KeyLabel: "Up Down", Label: "Navigate", ContextHelp: true},
	{Mode: commandModeFileBrowser, Keys: []string{"D"}, KeyLabel: "D", Label: "Add as dir source", ContextHelp: true, Enabled: func(m *Model) bool {
		return m.fileBrowser.visible && m.fileBrowser.targetPlaylist != ""
	}},
	{Mode: commandModeQueue, Keys: []string{"shift+up", "shift+down"}, KeyLabel: "Shift+Up Down", Label: "Reorder", Keymap: true, ContextHelp: true, Prominent: true, Enabled: func(m *Model) bool { return m.playlist != nil && m.playlist.QueueLen() > 1 }},
	{Mode: commandModeFileBrowser, Keys: []string{"/"}, KeyLabel: "/", Label: "Filter", Keymap: true, ContextHelp: true, Prominent: true},
	{Mode: commandModeFileBrowser, Keys: []string{"space"}, KeyLabel: "Space", Label: "Mark", Keymap: true, ContextHelp: true, Prominent: true},
	{Mode: commandModeFileBrowser, Keys: []string{"a"}, KeyLabel: "a", Label: "Select/unselect all audio", Keymap: true},
	{Mode: commandModeFileBrowser, Keys: []string{"left", "h", "backspace"}, KeyLabel: "Left / h", RunKey: "left", Label: "Parent folder", Keymap: true},
	{Mode: commandModeFileBrowser, Keys: []string{"~"}, KeyLabel: "~", Label: "Home folder", Keymap: true},
	{Mode: commandModeFileBrowser, Keys: []string{"."}, KeyLabel: ".", Label: "Current working directory", Keymap: true},
	{Mode: commandModeFileBrowser, Keys: []string{"w"}, KeyLabel: "w", Label: "Save to playlist", Keymap: true, ContextHelp: true, Enabled: filesMarked},
	{Mode: commandModePlaylistManager, Keys: []string{"r"}, KeyLabel: "r", Label: "Rename", ContextHelp: true, Enabled: userPlaylistSelected},
	{Mode: commandModePlaylistManager, Keys: []string{"x"}, KeyLabel: "x", Label: "Delete playlist", ContextHelp: true, Enabled: userPlaylistSelected, Destructive: true},
	{Mode: commandModePlaylistManager, Keys: []string{"space"}, KeyLabel: "Space", Label: "Mark", ContextHelp: true, Enabled: func(m *Model) bool {
		return m.plManager.visible && m.plManager.screen == plMgrScreenTracks
	}},
	{Mode: commandModePlaylistManager, Keys: []string{"a"}, KeyLabel: "a", Label: "Mark/unmark all", Keymap: true, Enabled: func(m *Model) bool {
		return m.plManager.visible && m.plManager.screen == plMgrScreenTracks
	}},
	{Mode: commandModePlaylistManager, Keys: []string{"s"}, KeyLabel: "s", Label: "Sort", Keymap: true, Enabled: (*Model).plMgrEditableTracks},
	{Mode: commandModePlaylistManager, Keys: []string{"w"}, KeyLabel: "w", Label: "Save to playlist", Keymap: true, Enabled: func(m *Model) bool {
		return m.plManager.screen == plMgrScreenTracks
	}},
	{Mode: commandModePlaylistManager, Keys: []string{"o"}, KeyLabel: "o", Label: "Add files", Keymap: true, ContextHelp: true, Enabled: (*Model).plMgrEditableTracks},
	{Mode: commandModePlaylistManager, Keys: []string{"d"}, KeyLabel: "d", Label: "Audio device picker", Keymap: true, ContextHelp: true},
	{Mode: commandModePlaylistManager, Keys: []string{"x"}, KeyLabel: "x", Label: "Remove", Destructive: true, Keymap: true, ContextHelp: true, Enabled: (*Model).plMgrEditableTracks},
	{Mode: commandModePlaylistManager, Keys: []string{"u"}, KeyLabel: "u", Label: "Undo", Keymap: true, Enabled: func(m *Model) bool {
		return m.plManager.visible && (m.plManager.screen == plMgrScreenTracks || m.plManager.screen == plMgrScreenList)
	}},
	{Mode: commandModePlaylistManager, Keys: []string{"p"}, KeyLabel: "p", Label: "Play all from top", Keymap: true, Enabled: func(m *Model) bool {
		return m.plManager.visible && m.plManager.screen == plMgrScreenTracks
	}},
	{Mode: commandModeSearch, Keys: []string{"tab"}, KeyLabel: "Tab", Label: "Toggle queue for result", Keymap: true, ContextHelp: true},
	{Mode: commandModeFullVis, Keys: []string{"esc", "backspace", "b", "V", "q"}, KeyLabel: "Esc", RunKey: "esc", Label: "Exit visualizer", Hint: "Exit", Keymap: true, ContextHelp: true, Cancel: true},
	{Mode: commandModeFullVis, Keys: []string{"space"}, KeyLabel: "Space", Label: "Play / Pause", Keymap: true, ContextHelp: true, Primary: true},
	{Mode: commandModeFullVis, Keys: []string{">", "."}, KeyLabel: "> .", RunKey: ">", Label: "Next track", Keymap: true},
	{Mode: commandModeFullVis, Keys: []string{"<", ","}, KeyLabel: "< ,", RunKey: "<", Label: "Previous track", Keymap: true},
	{Mode: commandModeFullVis, Keys: []string{"left", "right"}, KeyLabel: "Left Right", Label: "Seek +/-5s", Keymap: true},
	{Mode: commandModeFullVis, Keys: []string{"shift+left", "shift+right"}, KeyLabel: "Shift+Left Right", Label: "Seek +/-large step", Keymap: true},
	{Mode: commandModeFullVis, Keys: []string{"+", "=", "-"}, KeyLabel: "+ -", Label: "Volume up/down", Keymap: true},
	{Mode: commandModeFullVis, Keys: []string{"v"}, KeyLabel: "v", Label: "Cycle visualizer", Hint: "Mode", Keymap: true, ContextHelp: true},
	{Mode: commandModeFullVis, Keys: []string{"t"}, KeyLabel: "t", Label: "Toggle track info", Hint: "Title", Keymap: true, ContextHelp: true},
	{Mode: commandModeFullVis, Keys: []string{"f"}, KeyLabel: "f", Label: "Toggle visualizer only", Hint: "Full", Keymap: true, ContextHelp: true},
}

var (
	contextHelpByMode map[commandMode][]commandSpec
	commandsByMode    map[commandMode][]commandSpec
)

// A prompt replaces the list commands in both the hint bar and the keymap.
func (m Model) promptCommands() []commandSpec {
	screen := m.activeScreen()
	cancel := commandSpec{Keys: []string{"esc"}, KeyLabel: "Esc", Label: "Cancel"}
	switch {
	case m.listening.restoreName != "" && screen != screenKeymap:
		return []commandSpec{cancel, {Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Restore"}}
	case screen == screenMain && m.focus == focusProvider && m.provPane.askLoc:
		return []commandSpec{cancel, {Keys: []string{"n"}, KeyLabel: "n", Label: "No"}, {Keys: []string{"y"}, KeyLabel: "y", Label: "Yes"}}
	case screen == screenMain && m.focus == focusProvider && m.provPane.picking:
		if m.provPane.pickLoad {
			return []commandSpec{cancel}
		}
		return []commandSpec{
			cancel,
			{Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Save"},
			{Keys: []string{"space"}, KeyLabel: "Space", Label: "Mark"},
			{Keys: []string{"a"}, KeyLabel: "a", Label: "All"},
			{Keys: []string{"n"}, KeyLabel: "n", Label: "None"},
		}
	case screen == screenQueue && m.queue.confirmClear:
		return []commandSpec{cancel, {Keys: []string{"c"}, KeyLabel: "c", Label: "Clear"}}
	case screen == screenPlaylistManager && m.plManager.confirmDel:
		return []commandSpec{cancel, {Keys: []string{"y"}, KeyLabel: "y", Label: "Confirm"}}
	case screen == screenFileBrowser && m.fileBrowser.confirmReplace,
		screen == screenNavBrowser && m.navBrowser.confirmReplace,
		screen == screenSearchOverlay && m.searchOverlay.confirmReplace:
		return []commandSpec{cancel, {Keys: []string{"enter"}, KeyLabel: "Enter", Label: "Replace"}}
	}
	return nil
}

func hasTracks(m *Model) bool {
	return m.playlist != nil && m.playlist.Len() > 0
}

// filtersPlaylists reports whether the text field of the playlist picker or
// the playlist manager holds a filter. The same field takes a playlist name.
func (m *Model) filtersPlaylists() bool {
	if m.plPicker.visible {
		return m.plPicker.filtering
	}
	return m.plManager.filtering
}

func filesMarked(m *Model) bool {
	return len(m.fileBrowser.selected) > 0 && m.fileBrowser.targetPlaylist == ""
}

func navTrackSelected(m *Model) bool {
	return m.navView() == navViewTracks && !m.navBrowser.confirmReplace && m.selectedNavRawIndex(len(m.navBrowser.tracks)) >= 0
}

func userPlaylistSelected(m *Model) bool {
	if m.plManager.screen != plMgrScreenList {
		return false
	}
	idx := m.plMgrPlaylistRealIndex(m.plManager.cursor)
	return idx >= 0 && plMgrVirtualPlaylistName(m.plManager.playlists[idx].Name) == ""
}

func hasSearchSelection(m *Model) bool {
	if m.searchOverlay.visible {
		return m.searchOverlay.screen == searchOverlayResults && !m.searchOverlayBusy() && !m.searchOverlay.confirmReplace && len(m.searchOverlay.results) > 0
	}
	return m.netSearch.active && m.netSearch.screen == netSearchResults && !m.netSearch.loading && len(m.netSearch.results) > 0
}

// radioShortcutHint reports whether the hint bar names R. cliamp radio lists
// only the cliamp channels, so users who open on it see the Radio Browser
// directory there, and Radio itself names the way back to the previous source.
func (m *Model) radioShortcutHint() bool {
	if !m.hasProvider(providerKeyRadio) {
		return false
	}
	switch m.activeProviderKey() {
	case "cliamp":
		return true
	case providerKeyRadio:
		return m.radioReturnIdx() > 0
	}
	return false
}

// radioShortcutLabel names the R action in the hint bar and keymap.
func (m *Model) radioShortcutLabel() string {
	switch m.activeProviderKey() {
	case providerKeyRadio:
		if m.radioReturnIdx() > 0 {
			return "Previous source"
		}
	case "cliamp":
		if m.hasProvider(providerKeyRadio) {
			return "Radio directory"
		}
	}
	return "Open radio provider"
}

func init() {
	contextHelpByMode = make(map[commandMode][]commandSpec)
	commandsByMode = make(map[commandMode][]commandSpec)
	for bit := commandModeMain; bit <= commandModeFullVis; bit <<= 1 {
		var all []commandSpec
		var help []commandSpec
		for _, command := range commandRegistry {
			if command.Mode&bit != 0 {
				all = append(all, command)
				if command.ContextHelp {
					help = append(help, command)
				}
			}
		}
		commandsByMode[bit] = all
		contextHelpByMode[bit] = help
	}
}

func (m Model) commandHelp(mode commandMode) string {
	width := m.helpWidth()
	if m.caches != nil && helpModeCacheable(mode) {
		key := m.helpCacheKey(mode, width)
		if m.caches.help.valid && m.caches.help.key == key {
			return m.caches.help.value
		}
		rendered := m.buildCommandHelp(mode, width)
		m.caches.help.key = key
		m.caches.help.value = rendered
		m.caches.help.valid = true
		return rendered
	}
	return m.buildCommandHelp(mode, width)
}

func (m *Model) buildCommandHelp(mode commandMode, width int) string {
	candidates, ok := contextHelpByMode[mode]
	if !ok {
		candidates = commandRegistry
	}

	var hasCancel, hasPrimary, hasHelp bool
	var cancelCmd, primaryCmd, helpCmd commandSpec
	var promBuf [8]commandSpec
	var optBuf [16]commandSpec
	prominent := promBuf[:0]
	optional := optBuf[:0]

	for _, command := range candidates {
		if !command.ContextHelp || command.Mode&mode == 0 || !command.enabled(m) || command.HintWhen != nil && !command.HintWhen(m) {
			continue
		}
		switch {
		case command.Cancel:
			if !hasCancel {
				cancelCmd = command
				hasCancel = true
			}
		case command.Primary:
			if !hasPrimary {
				primaryCmd = command
				hasPrimary = true
			}
		case command.Help:
			if !hasHelp {
				helpCmd = command
				hasHelp = true
			}
		case command.Prominent:
			prominent = append(prominent, command)
		default:
			optional = append(optional, command)
		}
	}

	// Keep back, primary, and help hints first so narrow terminals drop
	// optional navigation instead of trapping the user.
	var ordBuf [24]commandSpec
	ordered := ordBuf[:0]
	if hasCancel {
		ordered = append(ordered, cancelCmd)
	}
	if hasPrimary {
		ordered = append(ordered, primaryCmd)
	}
	if hasHelp {
		ordered = append(ordered, helpCmd)
	}
	ordered = append(ordered, prominent...)
	ordered = append(ordered, optional...)
	return renderCommandHelp(ordered, width, m)
}

// findCommand returns the enabled command that key runs in mode.
func (m Model) findCommand(mode commandMode, key string) (commandSpec, bool) {
	candidates, ok := commandsByMode[mode]
	if !ok {
		candidates = commandRegistry
	}
	for _, command := range candidates {
		if command.Mode&mode != 0 && slices.Contains(command.Keys, key) && command.enabled(&m) {
			return command, true
		}
	}
	return commandSpec{}, false
}

// commandHint renders the command that key runs in mode the way the hint bar
// does. It returns "" when no enabled command matches.
func (m Model) commandHint(mode commandMode, key string) string {
	command, ok := m.findCommand(mode, key)
	if !ok {
		return ""
	}
	return fitHelpLine("  "+helpKey(command.KeyLabel, command.label(&m)), m.layout.panelWidth)
}

// pressKeyHint renders "Press <key> <text>" for the command that key runs in
// mode. It returns "" when no enabled command matches.
func (m Model) pressKeyHint(mode commandMode, key, text string) string {
	command, ok := m.findCommand(mode, key)
	if !ok {
		return ""
	}
	return fitHelpLine(dimStyle.Render("  Press ")+helpKeyStyle.Render(" "+command.KeyLabel+" ")+dimStyle.Render(" "+text), m.layout.panelWidth)
}

func (m Model) helpWidth() int {
	if m.layout.panelWidth > 0 {
		return m.layout.panelWidth
	}
	if m.width > 0 {
		return m.width
	}
	return 80
}

func renderCommandHelp(commands []commandSpec, width int, m *Model) string {
	if width <= 0 {
		return ""
	}
	narrow := width < 60
	var b strings.Builder
	curWidth := 0
	for _, command := range commands {
		label := command.label(m)
		if command.Hint != "" {
			label = command.Hint
		}
		key := command.KeyLabel
		if key == "Space" && label == "Play / Pause" {
			label = "Play"
			if m.isPaused() {
				label = "Resume"
			} else if m.isPlaying() || m.startPending() {
				label = "Pause"
			} else if command.Mode&commandModeMain != 0 {
				label = "Start"
			}
		}
		if narrow {
			switch key {
			case "Tab/Shift+Tab":
				key = "Tab"
			case "Enter / Arrows":
				key = "Enter"
			case "Up Down":
				key = "↑↓"
			case "Left Right":
				key = "←→"
			}
			if command.Cancel && lipgloss.Width(label) > 5 {
				if strings.HasPrefix(label, "Clear") {
					label = "Clear"
				} else {
					label = "Back"
				}
			}
			if command.Primary && lipgloss.Width(label) > 6 {
				label, _, _ = strings.Cut(label, " ")
			}
		}
		hint := helpKeyStyle.Render(key) + helpStyle.Render(" "+label)
		if b.Len() > 0 {
			gap := 2
			if width < 40 {
				gap = 1
			} else if width >= 96 {
				gap = 3
			}
			hint = repeatSpaces(gap) + hint
		}
		hintWidth := lipgloss.Width(hint)
		if curWidth+hintWidth > width {
			continue
		}
		b.WriteString(hint)
		curWidth += hintWidth
	}
	return b.String()
}
