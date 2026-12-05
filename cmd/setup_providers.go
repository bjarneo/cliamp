package cmd

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/audiobookshelf"
	"github.com/bjarneo/cliamp/external/bandcamp"
	"github.com/bjarneo/cliamp/external/emby"
	"github.com/bjarneo/cliamp/external/jellyfin"
	"github.com/bjarneo/cliamp/external/lyrion"
	"github.com/bjarneo/cliamp/external/mixcloud"
	"github.com/bjarneo/cliamp/external/navidrome"
	"github.com/bjarneo/cliamp/external/netease"
	"github.com/bjarneo/cliamp/external/plex"
	"github.com/bjarneo/cliamp/external/telegram"
	"github.com/bjarneo/cliamp/external/yandex"
)

type setupCategory int

const (
	catEssentials setupCategory = iota
	catSelfHosted
	catStreaming
	catWeb
)

func (c setupCategory) label() string {
	switch c {
	case catEssentials:
		return "Essentials"
	case catSelfHosted:
		return "Self-Hosted Servers"
	case catStreaming:
		return "Streaming Services"
	case catWeb:
		return "Web & Community"
	default:
		return ""
	}
}

// toolReq flags an optional runtime binary that a provider depends on.
type toolReq struct {
	name     string // "yt-dlp" or "ffmpeg"
	required bool   // true = playback fails without it; false = needed for some codecs
	note     string // short explanation shown in the detail panel
}

type fieldSpec struct {
	key      string
	label    string
	help     string // shown faintly under the field
	required bool
	secret   bool
	defaultV string
	// onlyIf, when non-nil, hides the field unless the predicate returns true
	// against the current values map.
	onlyIf func(map[string]string) bool
}

// chatOption is one row of the chat picker: a dialog of the account.
type chatOption struct {
	ID      string
	Name    string
	Section string
}

// chatPick is what the picker receives: the dialogs, the ids already
// selected, and a warning for a selection that could not be resolved.
type chatPick struct {
	options  []chatOption
	selected []string
	warn     error
}

// pickerSpec is an optional radio choice shown before the fields. The
// selected option's key is stored in values[key]. fieldSpec.onlyIf can
// reference this to show different fields per choice.
type pickerSpec struct {
	key     string
	label   string
	options []pickerOption
}

type pickerOption struct {
	value string
	label string
	// show, when non-nil, hides the option unless it returns true for the
	// config loaded when the provider opens, such as Plex sign-out without
	// saved credentials.
	show func(config.Config) bool
}

type providerSpec struct {
	key         string
	aliases     []string // accepted by `cliamp setup <target>`
	name        string
	section     string
	category    setupCategory
	shortcut    string // Shift+letter key in the player, empty when none
	summaryLine string // crisp 1-line overview for the detail panel
	needs       []string
	tools       []toolReq
	docs        string
	nextStep    string
	canDisable  bool     // true when [section] supports `enabled = false`
	intro       []string // concise pre-form instructions
	picker      *pickerSpec
	fields      []fieldSpec
	// validate runs a live probe against the server or session. Nil skips probing.
	validate func(map[string]string) error
	// body returns the keys that setup writes into the section.
	body func(map[string]string) []config.KeyValue
	// owned lists every key that setup manages in the section. A save
	// removes each owned key that body leaves out.
	owned []string
	// extraValidate runs before the live probe to enforce cross-field rules.
	extraValidate func(map[string]string) error
	// signIn offers a post-exit interactive sign-in action on the success screen.
	signIn func(map[string]string) (string, func(context.Context) error)
	// prefill returns the values the form starts with from config.toml.
	prefill func() map[string]string
	// summary adds a short note to the saved result line.
	summary func(map[string]string) string
	// pickChats lists account dialogs for the Telegram chat checklist.
	pickChats func(map[string]string) (chatPick, error)
	// configured reports whether this provider is currently active.
	configured func(config.Config) bool
	// statusDetails returns concise key-value summary lines for the menu preview.
	statusDetails func(config.Config, map[string]string) []string
}

// Picker keys are stored in the values map alongside real field keys; the
// leading underscore distinguishes them from TOML field names.
const (
	keyJellyfinAuth      = "_auth"
	keyPlexAuth          = "_plex_auth"
	keyEmbyAuth          = "_emby_auth"
	keyABSAuth           = "_abs_auth"
	keyNetEaseBrowser    = "_netease_browser"
	keyYTMusicMode       = "_mode"
	keySpotifyMode       = "_spotify_mode"
	keyQobuzQuality      = "_qobuz_quality"
	keyTidalQuality      = "_tidal_quality"
	keySoundCloudBrowser = "_soundcloud_browser"
	keyMixcloudBrowser   = "_mixcloud_browser"
	// keyPickChats is the form row that opens the chat checklist. It holds no
	// value: enter runs the picker.
	keyPickChats = "_pick"
)

var (
	netEaseBrowserList    = []string{"chrome", "safari", "firefox", "brave", "edge", "chromium", "vivaldi"}
	soundCloudBrowserList = []string{"chrome", "firefox", "safari", "brave", "edge", "chromium", "opera", "vivaldi"}
	mixcloudBrowserList   = []string{"chrome", "safari", "firefox", "brave", "edge", "chromium", "opera", "vivaldi", "whale"}
)

func providers() []providerSpec {
	return []providerSpec{
		// ---- Self-Hosted Servers ----
		{
			key:         "navidrome",
			aliases:     []string{"subsonic"},
			name:        "Navidrome / Subsonic",
			section:     "navidrome",
			category:    catSelfHosted,
			shortcut:    "N",
			summaryLine: "Self-hosted music server with Subsonic API support.",
			needs: []string{
				"Server URL, for example https://music.example.com",
				"Account username and password",
				"Live connection check runs before saving",
			},
			tools: []toolReq{
				{name: "ffmpeg", required: false, note: "Needed for AAC, ALAC, Opus, and WMA files"},
			},
			docs:     "docs/navidrome.md",
			nextStep: "Start cliamp and press N, or run `cliamp --provider navidrome`.",
			intro: []string{
				"Connect to Navidrome, Gonic, Airsonic, or another Subsonic server.",
				"Values support $ENV_VAR references so secrets stay out of config.toml.",
			},
			fields: []fieldSpec{
				{key: "url", label: "Server URL", help: "e.g. https://music.example.com", required: true},
				{key: "user", label: "Username", required: true},
				{key: "password", label: "Password", required: true, secret: true},
			},
			validate: func(v map[string]string) error {
				return navidrome.New(v["url"], v["user"], v["password"]).Ping()
			},
			owned: []string{"url", "user", "password"},
			body: func(v map[string]string) []config.KeyValue {
				return []config.KeyValue{
					quotedKV("url", v["url"]),
					quotedKV("user", v["user"]),
					quotedKV("password", v["password"]),
				}
			},
			prefill: func() map[string]string {
				return copyKeys(rawSection("navidrome"), "url", "user", "password")
			},
			configured: func(cfg config.Config) bool {
				return cfg.Navidrome.IsSet() || navidromeEnvSet()
			},
			statusDetails: func(cfg config.Config, raw map[string]string) []string {
				if !cfg.Navidrome.IsSet() && navidromeEnvSet() {
					return []string{"Source: NAVIDROME_URL environment variables"}
				}
				return nonEmptyLines(
					kvLine("Server", firstSet(raw["url"], cfg.Navidrome.URL)),
					kvLine("User", firstSet(raw["user"], cfg.Navidrome.User)),
					kvLine("Format", cfg.Navidrome.Format),
				)
			},
		},
		{
			key:         "lyrion",
			aliases:     []string{"lms"},
			name:        "Lyrion Music Server",
			section:     "lyrion",
			category:    catSelfHosted,
			summaryLine: "Self-hosted Squeezebox server, formerly Logitech Media Server.",
			needs: []string{
				"Server URL on the web UI port, default 9000",
				"Optional username and password for protected servers",
				"Live connection check runs before saving",
			},
			tools: []toolReq{
				{name: "ffmpeg", required: false, note: "Needed for AAC, ALAC, Opus, and WMA files"},
			},
			docs:     "docs/lyrion.md",
			nextStep: "Run `cliamp --provider lyrion`, or select Lyrion in Source with Tab.",
			intro: []string{
				"Use the web interface port, usually 9000, not the 9090 CLI port.",
				"Leave username and password blank when the server has no password.",
			},
			fields: []fieldSpec{
				{key: "url", label: "Server URL", help: "e.g. http://nas.local:9000", required: true},
				{key: "user", label: "Username", help: "optional: leave blank if the server is unprotected"},
				{key: "password", label: "Password", secret: true},
			},
			validate: func(v map[string]string) error {
				return lyrion.New(v["url"], v["user"], v["password"]).Ping()
			},
			owned: []string{"url", "user", "password"},
			body: func(v map[string]string) []config.KeyValue {
				return []config.KeyValue{
					quotedKV("url", v["url"]),
					quotedKV("user", v["user"]),
					quotedKV("password", v["password"]),
				}
			},
			prefill: func() map[string]string {
				return copyKeys(rawSection("lyrion"), "url", "user", "password")
			},
			configured: func(cfg config.Config) bool {
				return cfg.Lyrion.IsSet() || os.Getenv("LYRION_URL") != ""
			},
			statusDetails: func(cfg config.Config, raw map[string]string) []string {
				if !cfg.Lyrion.IsSet() && os.Getenv("LYRION_URL") != "" {
					return []string{"Source: LYRION_URL environment variable"}
				}
				return nonEmptyLines(
					kvLine("Server", firstSet(raw["url"], cfg.Lyrion.URL)),
					kvLine("User", firstSet(raw["user"], cfg.Lyrion.User)),
				)
			},
		},
		{
			key:         "plex",
			name:        "Plex Media Server",
			section:     "plex",
			category:    catSelfHosted,
			shortcut:    "P",
			summaryLine: "Stream your Plex music libraries after a browser sign-in or with an X-Plex-Token.",
			needs: []string{
				"A Plex account for the browser sign-in, which finds your servers",
				"Or a server URL and an X-Plex-Token from support.plex.tv/articles/204059436",
				"Optional comma-separated list of music library names",
			},
			tools: []toolReq{
				{name: "ffmpeg", required: false, note: "Needed for AAC, ALAC, Opus, and WMA files"},
			},
			docs:     "docs/plex.md",
			nextStep: "Start cliamp and press P, or run `cliamp --provider plex`.",
			intro: []string{
				"Sign in with Plex to find your local and remote servers automatically.",
				"For a manual setup, find your X-Plex-Token at https://support.plex.tv/articles/204059436.",
				"Leave Music libraries blank to load every music library on the server.",
			},
			picker: &pickerSpec{
				key:   keyPlexAuth,
				label: "Choose an action",
				options: []pickerOption{
					// A saved token offers the library filter and sign-out;
					// changing the server or the login type is a sign-out
					// and a new sign-in.
					{value: "account", label: "Sign in with Plex in a browser (recommended)", show: plexSignedOut},
					{value: "manual", label: "Enter a server URL and X-Plex-Token", show: plexSignedOut},
					{value: "libraries", label: "Change music libraries", show: plexSignedIn},
					{value: "signout", label: "Sign out and remove saved credentials", show: plexSignedIn},
				},
			},
			fields: []fieldSpec{
				{key: "url", label: "Server URL", help: "e.g. http://192.168.1.10:32400", required: true,
					onlyIf: func(v map[string]string) bool { return v[keyPlexAuth] == "manual" }},
				{key: "token", label: "X-Plex-Token", required: true, secret: true,
					onlyIf: func(v map[string]string) bool { return v[keyPlexAuth] == "manual" }},
				{key: "libraries", label: "Music libraries (optional)", help: "comma-separated names to include; blank loads all",
					onlyIf: func(v map[string]string) bool { return v[keyPlexAuth] != "signout" }},
			},
			validate: func(v map[string]string) error {
				if v[keyPlexAuth] == "account" {
					return nil
				}
				return plex.NewClient(v["url"], v["token"]).Ping()
			},
			owned: []string{"url", "token", "client_id", "server_id", "libraries"},
			body: func(v map[string]string) []config.KeyValue {
				kv := []config.KeyValue{
					quotedKV("url", v["url"]),
					quotedKV("token", v["token"]),
				}
				// A manual setup keeps the saved client_id, so a later
				// browser sign-in is the same Plex device.
				if v["client_id"] != "" {
					kv = append(kv, quotedKV("client_id", v["client_id"]))
				}
				if v[keyPlexAuth] == "account" {
					kv = append(kv, quotedKV("server_id", v["server_id"]))
				}
				if libraries := setupStringList(v["libraries"]); libraries != "" {
					kv = append(kv, rawKV("libraries", libraries))
				}
				return kv
			},
			prefill: func() map[string]string {
				return copyKeys(rawSection("plex"), "url", "token", "libraries")
			},
			configured: func(cfg config.Config) bool { return cfg.Plex.IsSet() },
			statusDetails: func(cfg config.Config, raw map[string]string) []string {
				libs := "All music libraries"
				if len(cfg.Plex.Libraries) > 0 {
					libs = strings.Join(cfg.Plex.Libraries, ", ")
				}
				return nonEmptyLines(
					kvLine("Server", firstSet(raw["url"], cfg.Plex.URL)),
					kvLine("Libraries", libs),
				)
			},
		},
		{
			key:         "jellyfin",
			name:        "Jellyfin",
			section:     "jellyfin",
			category:    catSelfHosted,
			shortcut:    "J",
			summaryLine: "Stream your Jellyfin music library via API token or login.",
			needs: []string{
				"Server URL, for example https://jellyfin.example.com",
				"API token from Dashboard → API Keys, or username and password",
				"Live check verifies /Users/Me before saving",
			},
			tools: []toolReq{
				{name: "ffmpeg", required: false, note: "Needed for AAC, ALAC, Opus, and WMA files"},
			},
			docs:     "docs/jellyfin.md",
			nextStep: "Start cliamp and press J, or run `cliamp --provider jellyfin`.",
			intro: []string{
				"Authenticate with an API token from Dashboard → API Keys,",
				"or with your Jellyfin username and password.",
			},
			picker: &pickerSpec{
				key:   keyJellyfinAuth,
				label: "Authentication",
				options: []pickerOption{
					{value: "token", label: "API token"},
					{value: "password", label: "Username + password"},
				},
			},
			fields: []fieldSpec{
				{key: "url", label: "Server URL", help: "e.g. https://jellyfin.example.com", required: true},
				{key: "token", label: "API token", required: true, secret: true,
					onlyIf: func(v map[string]string) bool { return v[keyJellyfinAuth] == "token" }},
				{key: "user", label: "Username", required: true,
					onlyIf: func(v map[string]string) bool { return v[keyJellyfinAuth] == "password" }},
				{key: "password", label: "Password", required: true, secret: true,
					onlyIf: func(v map[string]string) bool { return v[keyJellyfinAuth] == "password" }},
			},
			validate: func(v map[string]string) error {
				return jellyfin.NewClient(v["url"], v["token"], "", v["user"], v["password"]).Ping()
			},
			owned: []string{"url", "token", "user", "password", "user_id"},
			body: func(v map[string]string) []config.KeyValue {
				kv := []config.KeyValue{quotedKV("url", v["url"])}
				if v[keyJellyfinAuth] == "token" {
					kv = append(kv, quotedKV("token", v["token"]))
				} else {
					kv = append(kv,
						quotedKV("user", v["user"]),
						quotedKV("password", v["password"]),
					)
				}
				return kv
			},
			prefill: func() map[string]string {
				vals := copyKeys(rawSection("jellyfin"), "url", "token", "user", "password")
				if vals["token"] == "" && vals["user"] != "" {
					vals[keyJellyfinAuth] = "password"
				} else if vals["token"] != "" {
					vals[keyJellyfinAuth] = "token"
				}
				return vals
			},
			configured: func(cfg config.Config) bool { return cfg.Jellyfin.IsSet() },
			statusDetails: func(cfg config.Config, raw map[string]string) []string {
				auth := "API token"
				if cfg.Jellyfin.Token == "" && cfg.Jellyfin.User != "" {
					auth = "Password (" + firstSet(raw["user"], cfg.Jellyfin.User) + ")"
				}
				return nonEmptyLines(
					kvLine("Server", firstSet(raw["url"], cfg.Jellyfin.URL)),
					kvLine("Auth", auth),
				)
			},
		},
		{
			key:         "emby",
			name:        "Emby",
			section:     "emby",
			category:    catSelfHosted,
			shortcut:    "E",
			summaryLine: "Stream your Emby music library via API key or login.",
			needs: []string{
				"Server URL, for example https://emby.example.com",
				"API key from Dashboard → API Keys, or username and password",
				"Live check verifies /System/Info before saving",
			},
			tools: []toolReq{
				{name: "ffmpeg", required: false, note: "Needed for AAC, ALAC, Opus, and WMA files"},
			},
			docs:     "docs/emby.md",
			nextStep: "Start cliamp and press E, or run `cliamp --provider emby`.",
			intro: []string{
				"Authenticate with an API key from Dashboard → API Keys,",
				"or with your Emby username and password.",
			},
			picker: &pickerSpec{
				key:   keyEmbyAuth,
				label: "Authentication",
				options: []pickerOption{
					{value: "token", label: "API key"},
					{value: "password", label: "Username + password"},
				},
			},
			fields: []fieldSpec{
				{key: "url", label: "Server URL", help: "e.g. https://emby.example.com", required: true},
				{key: "token", label: "API key", required: true, secret: true,
					onlyIf: func(v map[string]string) bool { return v[keyEmbyAuth] == "token" }},
				{key: "user", label: "Username (optional)", help: "multi-user servers: picks your account from /Users",
					onlyIf: func(v map[string]string) bool { return v[keyEmbyAuth] == "token" }},
				{key: "user", label: "Username", required: true,
					onlyIf: func(v map[string]string) bool { return v[keyEmbyAuth] == "password" }},
				{key: "password", label: "Password", required: true, secret: true,
					onlyIf: func(v map[string]string) bool { return v[keyEmbyAuth] == "password" }},
			},
			validate: func(v map[string]string) error {
				if err := emby.NewClient(v["url"], v["token"], "", v["user"], v["password"]).Ping(); err != nil {
					return fmt.Errorf("emby: validation: %w", err)
				}
				return nil
			},
			owned: []string{"url", "token", "user", "password", "user_id"},
			body: func(v map[string]string) []config.KeyValue {
				kv := []config.KeyValue{quotedKV("url", v["url"])}
				if v[keyEmbyAuth] == "token" {
					kv = append(kv, quotedKV("token", v["token"]))
					if v["user"] != "" {
						kv = append(kv, quotedKV("user", v["user"]))
					}
				} else {
					kv = append(kv,
						quotedKV("user", v["user"]),
						quotedKV("password", v["password"]),
					)
				}
				return kv
			},
			prefill: func() map[string]string {
				vals := copyKeys(rawSection("emby"), "url", "token", "user", "password")
				if vals["token"] == "" && vals["user"] != "" {
					vals[keyEmbyAuth] = "password"
				} else if vals["token"] != "" {
					vals[keyEmbyAuth] = "token"
				}
				return vals
			},
			configured: func(cfg config.Config) bool { return cfg.Emby.IsSet() },
			statusDetails: func(cfg config.Config, raw map[string]string) []string {
				auth := "API key"
				if cfg.Emby.Token == "" && cfg.Emby.User != "" {
					auth = "Password (" + firstSet(raw["user"], cfg.Emby.User) + ")"
				} else if u := firstSet(raw["user"], cfg.Emby.User); u != "" {
					auth = "API key (" + u + ")"
				}
				return nonEmptyLines(
					kvLine("Server", firstSet(raw["url"], cfg.Emby.URL)),
					kvLine("Auth", auth),
				)
			},
		},
		{
			key:         "audiobookshelf",
			aliases:     []string{"abs"},
			name:        "Audiobookshelf",
			section:     "audiobookshelf",
			category:    catSelfHosted,
			shortcut:    "B",
			summaryLine: "Audiobooks and podcasts from your Audiobookshelf server.",
			needs: []string{
				"Server URL, for example https://abs.example.com",
				"API key from Settings → Users → API Keys, or username and password",
				"Optional comma-separated library filter",
			},
			tools: []toolReq{
				{name: "ffmpeg", required: false, note: "Needed for M4B, AAC, and Opus audiobook files"},
			},
			docs:     "docs/audiobookshelf.md",
			nextStep: "Start cliamp and press B, or run `cliamp --provider abs`.",
			intro: []string{
				"Authenticate with an API key from Settings → Users → API Keys,",
				"or with your Audiobookshelf username and password.",
			},
			picker: &pickerSpec{
				key:   keyABSAuth,
				label: "Authentication",
				options: []pickerOption{
					{value: "token", label: "API key"},
					{value: "password", label: "Username + password"},
				},
			},
			fields: []fieldSpec{
				{key: "url", label: "Server URL", help: "e.g. https://abs.example.com", required: true},
				{key: "token", label: "API key", required: true, secret: true,
					onlyIf: func(v map[string]string) bool { return v[keyABSAuth] == "token" }},
				{key: "user", label: "Username", required: true,
					onlyIf: func(v map[string]string) bool { return v[keyABSAuth] == "password" }},
				{key: "password", label: "Password", required: true, secret: true,
					onlyIf: func(v map[string]string) bool { return v[keyABSAuth] == "password" }},
				{key: "libraries", label: "Libraries (optional)", help: "comma-separated names to include; blank loads all"},
			},
			validate: func(v map[string]string) error {
				if err := audiobookshelf.NewClient(v["url"], v["token"], v["user"], v["password"], nil).Ping(); err != nil {
					return fmt.Errorf("audiobookshelf: validation: %w", err)
				}
				return nil
			},
			owned: []string{"url", "token", "user", "password", "libraries"},
			body: func(v map[string]string) []config.KeyValue {
				kv := []config.KeyValue{quotedKV("url", v["url"])}
				if v[keyABSAuth] == "token" {
					kv = append(kv, quotedKV("token", v["token"]))
				} else {
					kv = append(kv,
						quotedKV("user", v["user"]),
						quotedKV("password", v["password"]),
					)
				}
				if libraries := setupStringList(v["libraries"]); libraries != "" {
					kv = append(kv, rawKV("libraries", libraries))
				}
				return kv
			},
			prefill: func() map[string]string {
				vals := copyKeys(rawSection("audiobookshelf"), "url", "token", "user", "password", "libraries")
				if vals["token"] == "" && vals["user"] != "" {
					vals[keyABSAuth] = "password"
				} else if vals["token"] != "" {
					vals[keyABSAuth] = "token"
				}
				return vals
			},
			configured: func(cfg config.Config) bool { return cfg.Audiobookshelf.IsSet() },
			statusDetails: func(cfg config.Config, raw map[string]string) []string {
				auth := "API key"
				if cfg.Audiobookshelf.Token == "" && cfg.Audiobookshelf.User != "" {
					auth = "Password (" + firstSet(raw["user"], cfg.Audiobookshelf.User) + ")"
				}
				libs := "All libraries"
				if len(cfg.Audiobookshelf.Libraries) > 0 {
					libs = strings.Join(cfg.Audiobookshelf.Libraries, ", ")
				}
				return nonEmptyLines(
					kvLine("Server", firstSet(raw["url"], cfg.Audiobookshelf.URL)),
					kvLine("Auth", auth),
					kvLine("Libraries", libs),
				)
			},
		},

		// ---- Streaming Services ----
		{
			key:         "spotify",
			name:        "Spotify",
			section:     "spotify",
			category:    catStreaming,
			shortcut:    "S",
			summaryLine: "Stream your Spotify Premium library with librespot or Spotify Soloist.",
			needs: []string{
				"Spotify Premium subscription",
				"Built-in player: Developer app client_id (recommended) or shared fallback",
				"Soloist backend: Soloist API key from developer.spotify.com/dashboard/soloist",
				"Browser OAuth sign-in happens on first launch in cliamp",
			},
			docs:       "docs/spotify.md",
			nextStep:   "Start cliamp, press S to open Spotify, and press Enter to sign in in your browser.",
			canDisable: true,
			intro: []string{
				"Requires a Spotify Premium account. Sign-in opens in your browser on first use.",
				"Built-in player (librespot) needs no external binary. Use your own client_id for a private API quota.",
				"Spotify Soloist plays lossless FLAC and works for accounts that receive audio key refusals.",
			},
			picker: &pickerSpec{
				key:   keySpotifyMode,
				label: "Playback backend and Client ID",
				options: []pickerOption{
					{value: "custom", label: "Built-in player (librespot) + own Developer app client_id (recommended)"},
					{value: "default", label: "Built-in player (librespot) + shared client_id (zero app setup)"},
					{value: "soloist", label: "Spotify Soloist (official player, lossless audio, fixes audio key refusal)"},
				},
			},
			fields: []fieldSpec{
				{key: "client_id", label: "Client ID", required: true,
					help:   "from developer.spotify.com/dashboard; redirect URI http://127.0.0.1:19872/login",
					onlyIf: func(v map[string]string) bool { return v[keySpotifyMode] == "custom" }},
				{key: "bitrate", label: "Bitrate", help: "96, 160, or 320 kbps", defaultV: "320",
					onlyIf: func(v map[string]string) bool { return v[keySpotifyMode] != "soloist" }},
				{key: "soloist_api_key", label: "Soloist API key", required: true, secret: true,
					help:   "from developer.spotify.com/dashboard/soloist; supports $SOLOIST_API_KEY",
					onlyIf: func(v map[string]string) bool { return v[keySpotifyMode] == "soloist" }},
				{key: "client_id", label: "Web API Client ID (optional)",
					help:   "blank uses built-in shared client_id; set own app ID for private search/library quota",
					onlyIf: func(v map[string]string) bool { return v[keySpotifyMode] == "soloist" }},
				{key: "soloist_quality", label: "Audio quality", defaultV: "lossless",
					help:   "normal, high, very_high, or lossless",
					onlyIf: func(v map[string]string) bool { return v[keySpotifyMode] == "soloist" }},
				{key: "soloist_device", label: "Connect device name", defaultV: "cliamp",
					help:   "name shown in Spotify's device picker when pairing",
					onlyIf: func(v map[string]string) bool { return v[keySpotifyMode] == "soloist" }},
				{key: "soloist_path", label: "Soloist binary path (optional)",
					help:   "blank installs/uses cliamp's managed soloist binary or soloist from PATH",
					onlyIf: func(v map[string]string) bool { return v[keySpotifyMode] == "soloist" }},
			},
			extraValidate: func(v map[string]string) error {
				if v[keySpotifyMode] == "soloist" {
					q := strings.ToLower(strings.TrimSpace(v["soloist_quality"]))
					switch q {
					case "", "normal", "high", "very_high", "lossless":
						return nil
					default:
						return fmt.Errorf("audio quality must be normal, high, very_high, or lossless")
					}
				}
				if v["bitrate"] == "" {
					return nil
				}
				if _, err := strconv.Atoi(strings.TrimSpace(v["bitrate"])); err != nil {
					return fmt.Errorf("bitrate must be a number")
				}
				return nil
			},
			owned: []string{"enabled", "backend", "client_id", "bitrate", "soloist_api_key", "soloist_quality", "soloist_device", "soloist_path"},
			body: func(v map[string]string) []config.KeyValue {
				if v[keySpotifyMode] == "soloist" {
					kv := []config.KeyValue{
						quotedKV("backend", "soloist"),
						quotedKV("soloist_api_key", strings.TrimSpace(v["soloist_api_key"])),
					}
					if cid := strings.TrimSpace(v["client_id"]); cid != "" {
						kv = append(kv, quotedKV("client_id", cid))
					}
					q := strings.ToLower(strings.TrimSpace(v["soloist_quality"]))
					if q == "" {
						q = "lossless"
					}
					kv = append(kv, quotedKV("soloist_quality", q))
					dev := strings.TrimSpace(v["soloist_device"])
					if dev == "" {
						dev = "cliamp"
					}
					kv = append(kv, quotedKV("soloist_device", dev))
					if sp := strings.TrimSpace(v["soloist_path"]); sp != "" {
						kv = append(kv, quotedKV("soloist_path", sp))
					}
					return kv
				}
				br := strings.TrimSpace(v["bitrate"])
				if br == "" {
					br = "320"
				}
				var kv []config.KeyValue
				if v[keySpotifyMode] == "custom" && v["client_id"] != "" {
					kv = append(kv, quotedKV("client_id", v["client_id"]))
				}
				return append(kv, rawKV("bitrate", br))
			},
			prefill: func() map[string]string {
				raw := rawSection("spotify")
				vals := copyKeys(raw, "client_id", "bitrate", "soloist_api_key", "soloist_quality", "soloist_device", "soloist_path")
				cfg, err := config.Load()
				if err == nil && cfg.Spotify.IsSet() {
					if vals["bitrate"] == "" && cfg.Spotify.Bitrate > 0 {
						vals["bitrate"] = strconv.Itoa(cfg.Spotify.Bitrate)
					}
					switch {
					case cfg.Spotify.UsesSoloist():
						vals[keySpotifyMode] = "soloist"
					case vals["client_id"] != "":
						vals[keySpotifyMode] = "custom"
					default:
						vals[keySpotifyMode] = "default"
					}
				}
				return vals
			},
			configured: func(cfg config.Config) bool { return cfg.Spotify.IsSet() },
			statusDetails: func(cfg config.Config, raw map[string]string) []string {
				if cfg.Spotify.UsesSoloist() {
					q := cfg.Spotify.SoloistQuality
					if q == "" {
						q = "lossless"
					}
					dev := cfg.Spotify.SoloistDevice
					if dev == "" {
						dev = "cliamp"
					}
					keyStatus := "Missing"
					if name, ok := config.EnvRef(raw["soloist_api_key"]); ok {
						keyStatus = "$" + name
					} else if cfg.Spotify.SoloistAPIKey != "" || raw["soloist_api_key"] != "" {
						keyStatus = "Configured"
					} else if os.Getenv("SOLOIST_API_KEY") != "" {
						keyStatus = "$SOLOIST_API_KEY"
					}
					return []string{
						kvLine("Backend", "Spotify Soloist"),
						kvLine("Quality", q),
						kvLine("Device", dev),
						kvLine("API key", keyStatus),
					}
				}
				mode := "Built-in shared client_id"
				if raw["client_id"] != "" || cfg.Spotify.ClientID != "" {
					mode = "Custom Developer app client_id"
				}
				return []string{
					kvLine("Mode", mode),
					kvLine("Bitrate", fmt.Sprintf("%d kbps", cfg.Spotify.Bitrate)),
				}
			},
		},
		{
			key:         "qobuz",
			name:        "Qobuz",
			section:     "qobuz",
			category:    catStreaming,
			shortcut:    "Q",
			summaryLine: "Lossless CD and Hi-Res FLAC streaming from Qobuz.",
			needs: []string{
				"Active Qobuz subscription",
				"No API credentials needed",
				"Browser OAuth sign-in happens in cliamp. Click Back to finish.",
			},
			tools: []toolReq{
				{name: "ffmpeg", required: true, note: "Required for Qobuz lossless FLAC playback"},
			},
			docs:       "docs/qobuz.md",
			nextStep:   "Start cliamp, press Q, press Enter to sign in, and click Back on the confirmation page.",
			canDisable: true,
			intro: []string{
				"Requires an active Qobuz subscription. No API credentials are needed.",
				"After saving, launch cliamp, select Qobuz, and sign in via your browser.",
				"Hi-Res tiers require a plan that includes them.",
			},
			picker: &pickerSpec{
				key:   keyQobuzQuality,
				label: "Stream quality",
				options: []pickerOption{
					{value: "6", label: "FLAC 16-bit / 44.1 kHz (CD) - recommended"},
					{value: "7", label: "FLAC 24-bit up to 96 kHz (Hi-Res)"},
					{value: "27", label: "FLAC 24-bit up to 192 kHz (Hi-Res)"},
					{value: "5", label: "MP3 320 kbps"},
				},
			},
			owned: []string{"enabled", "quality"},
			body: func(v map[string]string) []config.KeyValue {
				q := v[keyQobuzQuality]
				if q == "" {
					q = "6"
				}
				return []config.KeyValue{rawKV("enabled", "true"), rawKV("quality", q)}
			},
			prefill: func() map[string]string {
				cfg, err := config.Load()
				if err != nil || !cfg.Qobuz.IsSet() {
					return nil
				}
				return map[string]string{keyQobuzQuality: strconv.Itoa(cfg.Qobuz.Quality)}
			},
			configured: func(cfg config.Config) bool { return cfg.Qobuz.IsSet() },
			statusDetails: func(cfg config.Config, _ map[string]string) []string {
				labels := map[int]string{
					5:  "MP3 320 kbps",
					6:  "FLAC 16-bit / 44.1 kHz (CD)",
					7:  "FLAC 24-bit / 96 kHz (Hi-Res)",
					27: "FLAC 24-bit / 192 kHz (Hi-Res)",
				}
				q := labels[cfg.Qobuz.Quality]
				if q == "" {
					q = strconv.Itoa(cfg.Qobuz.Quality)
				}
				return []string{kvLine("Quality", q)}
			},
		},
		{
			key:         "tidal",
			name:        "Tidal",
			section:     "tidal",
			category:    catStreaming,
			shortcut:    "T",
			summaryLine: "Lossless FLAC and AAC streaming from Tidal.",
			needs: []string{
				"Paid Tidal subscription",
				"No API credentials needed",
				"Device-code sign-in at link.tidal.com happens in cliamp",
			},
			tools: []toolReq{
				{name: "ffmpeg", required: true, note: "Required for Tidal FLAC and AAC playback"},
			},
			docs:       "docs/tidal.md",
			nextStep:   "Start cliamp, press T, press Enter, and approve the link.tidal.com device code.",
			canDisable: true,
			intro: []string{
				"Requires a paid Tidal subscription. No API credentials are needed.",
				"After saving, launch cliamp, select Tidal, and approve the device code.",
			},
			picker: &pickerSpec{
				key:   keyTidalQuality,
				label: "Stream quality",
				options: []pickerOption{
					{value: "lossless", label: "FLAC (hi-res masters; AAC 320 otherwise) - recommended"},
					{value: "hires", label: "FLAC hi-res (same delivery as lossless)"},
					{value: "high", label: "AAC 320 kbps"},
					{value: "low", label: "AAC 96 kbps"},
				},
			},
			owned: []string{"enabled", "quality"},
			body: func(v map[string]string) []config.KeyValue {
				q := v[keyTidalQuality]
				if q == "" {
					q = "lossless"
				}
				return []config.KeyValue{rawKV("enabled", "true"), quotedKV("quality", q)}
			},
			prefill: func() map[string]string {
				cfg, err := config.Load()
				if err != nil || !cfg.Tidal.IsSet() {
					return nil
				}
				q := cfg.Tidal.Quality
				if q == "" {
					q = "lossless"
				}
				return map[string]string{keyTidalQuality: q}
			},
			configured: func(cfg config.Config) bool { return cfg.Tidal.IsSet() },
			statusDetails: func(cfg config.Config, _ map[string]string) []string {
				q := cfg.Tidal.Quality
				if q == "" {
					q = "lossless"
				}
				return []string{kvLine("Quality", q)}
			},
		},
		{
			key:         "ibroadcast",
			name:        "iBroadcast",
			section:     "ibroadcast",
			category:    catStreaming,
			shortcut:    "I",
			summaryLine: "Your uploaded iBroadcast library: playlists, tags, artists, albums.",
			needs: []string{
				"iBroadcast account",
				"Your own iBroadcast app: media.ibroadcast.com > Apps > developer",
				"Pick the Device Code grant type and copy the client_id",
			},
			tools: []toolReq{
				{name: "ffmpeg", required: true, note: "Required for iBroadcast playback"},
			},
			docs:     "docs/ibroadcast.md",
			nextStep: "Start cliamp, press I, press Enter, and approve the device code.",
			intro: []string{
				"Create an app at media.ibroadcast.com: open Apps, then developer.",
				"Choose the Device Code grant type and copy its client_id here.",
			},
			fields: []fieldSpec{
				{key: "client_id", label: "Client ID", required: true},
				{key: "client_secret", label: "Client secret (optional)", help: "only when your app needs it; leave blank otherwise", secret: true},
			},
			owned: []string{"client_id", "client_secret"},
			body: func(v map[string]string) []config.KeyValue {
				kv := []config.KeyValue{quotedKV("client_id", strings.TrimSpace(v["client_id"]))}
				if s := strings.TrimSpace(v["client_secret"]); s != "" {
					kv = append(kv, quotedKV("client_secret", s))
				}
				return kv
			},
			prefill: func() map[string]string {
				return copyKeys(rawSection("ibroadcast"), "client_id", "client_secret")
			},
			configured: func(cfg config.Config) bool { return cfg.IBroadcast.IsSet() },
		},
		{
			key:         "ytmusic",
			aliases:     []string{"youtube", "yt"},
			name:        "YouTube & YT Music",
			section:     "ytmusic",
			category:    catStreaming,
			shortcut:    "Y",
			summaryLine: "Browse YouTube and YouTube Music playlists and liked tracks.",
			needs: []string{
				"yt-dlp installed for audio playback",
				"Browser signed in to YouTube (zero OAuth setup), or Google Cloud OAuth",
				"Enables YouTube (All), YouTube, and YouTube Music providers",
			},
			tools: []toolReq{
				{name: "yt-dlp", required: true, note: "Required to resolve and play YouTube audio"},
				{name: "ffmpeg", required: false, note: "Recommended for AAC and Opus streams"},
			},
			docs:       "docs/youtube-music.md",
			nextStep:   "Start cliamp and press Y to cycle YouTube (All), YouTube, and YouTube Music.",
			canDisable: true,
			intro: []string{
				"Browser cookies load playlists and liked music with zero OAuth setup.",
				"Or supply your own Google Cloud YouTube Data API v3 credentials.",
			},
			picker: &pickerSpec{
				key:   keyYTMusicMode,
				label: "Mode",
				options: []pickerOption{
					{value: "cookies", label: "Browser cookies (recommended - zero OAuth setup)"},
					{value: "custom", label: "Provide my own OAuth credentials"},
					{value: "off", label: "Disable YouTube & YouTube Music"},
				},
			},
			fields: []fieldSpec{
				{key: "cookies_from", label: "Browser for cookies", help: "chrome, firefox, chromium, brave, edge, safari, or browser:profile (blank uses chrome)\nGNOME Keyring needs Python secretstorage", defaultV: "chrome",
					onlyIf: func(v map[string]string) bool { return v[keyYTMusicMode] == "cookies" }},
				{key: "client_id", label: "OAuth Client ID", required: true,
					onlyIf: func(v map[string]string) bool { return v[keyYTMusicMode] == "custom" }},
				{key: "client_secret", label: "OAuth Client Secret", secret: true, required: true,
					onlyIf: func(v map[string]string) bool { return v[keyYTMusicMode] == "custom" }},
				{key: "cookies_from", label: "Browser for cookies (optional)", help: "needed for private or uploaded tracks; e.g. chrome, firefox, brave+gnomekeyring",
					onlyIf: func(v map[string]string) bool { return v[keyYTMusicMode] == "custom" }},
			},
			owned: []string{"enabled", "client_id", "client_secret", "cookies_from"},
			body: func(v map[string]string) []config.KeyValue {
				switch v[keyYTMusicMode] {
				case "off":
					return []config.KeyValue{rawKV("enabled", "false")}
				case "custom":
					kv := []config.KeyValue{rawKV("enabled", "true")}
					if v["client_id"] != "" {
						kv = append(kv, quotedKV("client_id", v["client_id"]))
					}
					if v["client_secret"] != "" {
						kv = append(kv, quotedKV("client_secret", v["client_secret"]))
					}
					if v["cookies_from"] != "" {
						kv = append(kv, quotedKV("cookies_from", v["cookies_from"]))
					}
					return kv
				default:
					browser := strings.TrimSpace(v["cookies_from"])
					if browser == "" {
						browser = "chrome"
					}
					return []config.KeyValue{rawKV("enabled", "true"), quotedKV("cookies_from", browser)}
				}
			},
			prefill: func() map[string]string {
				raw := rawSection("ytmusic")
				vals := copyKeys(raw, "cookies_from", "client_id", "client_secret")
				cfg, err := config.Load()
				if err == nil {
					switch {
					case cfg.YouTubeMusic.Disabled:
						vals[keyYTMusicMode] = "off"
					case vals["client_id"] != "" || vals["client_secret"] != "":
						vals[keyYTMusicMode] = "custom"
					case cfg.YouTubeMusic.IsSet():
						vals[keyYTMusicMode] = "cookies"
					}
				}
				return vals
			},
			configured: func(cfg config.Config) bool {
				return cfg.YouTubeMusic.IsSet() && (cfg.YouTubeMusic.CookiesFrom != "" || (cfg.YouTubeMusic.ClientID != "" && cfg.YouTubeMusic.ClientSecret != ""))
			},
			statusDetails: func(cfg config.Config, raw map[string]string) []string {
				if cfg.YouTubeMusic.ClientID != "" && cfg.YouTubeMusic.ClientSecret != "" {
					return nonEmptyLines(
						kvLine("Mode", "Google Cloud OAuth"),
						kvLine("Cookies", firstSet(raw["cookies_from"], cfg.YouTubeMusic.CookiesFrom)),
					)
				}
				return []string{
					kvLine("Mode", "Browser cookies"),
					kvLine("Browser", firstSet(raw["cookies_from"], cfg.YouTubeMusic.CookiesFrom)),
				}
			},
		},
		{
			key:         "bandcamp",
			name:        "Bandcamp",
			section:     "bandcamp",
			category:    catStreaming,
			shortcut:    "K",
			summaryLine: "Stream your purchased Bandcamp collection via Subsonic API.",
			needs: []string{
				"Bandcamp account with purchases",
				"Dedicated credentials from bandcamp.com: Fan Settings → Subsonic",
				"Do not use your normal Bandcamp login",
			},
			tools: []toolReq{
				{name: "ffmpeg", required: true, note: "Required for Bandcamp stream playback"},
			},
			docs:     "docs/bandcamp.md",
			nextStep: "Start cliamp and press K, or run `cliamp --provider bandcamp`.",
			intro: []string{
				"Generate dedicated credentials at bandcamp.com: Fan Settings → Subsonic.",
				"These are separate credentials, not your Bandcamp account login.",
			},
			fields: []fieldSpec{
				{key: "user", label: "Subsonic username", required: true},
				{key: "password", label: "Subsonic password", required: true, secret: true},
			},
			validate: func(v map[string]string) error {
				bc := config.BandcampConfig{User: strings.TrimSpace(v["user"]), Password: strings.TrimSpace(v["password"])}
				if cfg, err := config.Load(); err == nil {
					bc.URL = cfg.Bandcamp.URL
				}
				return bandcamp.Validate(bc)
			},
			owned: []string{"user", "password"},
			body: func(v map[string]string) []config.KeyValue {
				return []config.KeyValue{
					quotedKV("user", strings.TrimSpace(v["user"])),
					quotedKV("password", strings.TrimSpace(v["password"])),
				}
			},
			prefill: func() map[string]string {
				return copyKeys(rawSection("bandcamp"), "user", "password")
			},
			configured: func(cfg config.Config) bool { return cfg.Bandcamp.IsSet() },
			statusDetails: func(cfg config.Config, raw map[string]string) []string {
				return nonEmptyLines(
					kvLine("Subsonic user", firstSet(raw["user"], cfg.Bandcamp.User)),
					kvLine("Endpoint", cfg.Bandcamp.URL),
				)
			},
		},
		{
			key:         "yandex",
			name:        "Yandex Music",
			section:     "yandex",
			category:    catStreaming,
			summaryLine: "Liked tracks, playlists, search, and My Wave radio.",
			needs: []string{
				"Personal OAuth token from oauth.yandex.ru",
				"Yandex Music Plus subscription for full streams (previews otherwise)",
				"Live check verifies the token against /account/status",
			},
			docs:       "docs/yandex.md",
			nextStep:   "Run `cliamp --provider yandex`, or select Yandex Music in Source with Tab.",
			canDisable: true,
			intro: []string{
				"Open this URL in a browser to authorize and copy the #access_token= value:",
				"https://oauth.yandex.ru/authorize?response_type=token&client_id=23cabbbdc6cd418abb4b39c32c41195d",
				"Supports $ENV_VAR references so the token stays out of config.toml.",
			},
			fields: []fieldSpec{
				{key: "token", label: "OAuth token", help: "from #access_token=... in the browser address bar", required: true, secret: true},
			},
			validate: func(v map[string]string) error {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				return yandex.Validate(ctx, v["token"])
			},
			owned: []string{"enabled", "token"},
			body: func(v map[string]string) []config.KeyValue {
				return []config.KeyValue{
					rawKV("enabled", "true"),
					quotedKV("token", strings.TrimSpace(v["token"])),
				}
			},
			prefill: func() map[string]string {
				return copyKeys(rawSection("yandex"), "token")
			},
			configured: func(cfg config.Config) bool { return cfg.Yandex.IsSet() },
			statusDetails: func(cfg config.Config, raw map[string]string) []string {
				if name, ok := config.EnvRef(raw["token"]); ok {
					return []string{kvLine("Token", "$"+name)}
				}
				return []string{kvLine("Auth", "Personal OAuth token")}
			},
		},

		// ---- Web & Community ----
		{
			key:         "soundcloud",
			aliases:     []string{"sc"},
			name:        "SoundCloud",
			section:     "soundcloud",
			category:    catWeb,
			shortcut:    "C",
			summaryLine: "Search, genre discovery, profile likes, and Go+ tracks.",
			needs: []string{
				"yt-dlp installed for search, browse, and playback",
				"Works publicly without an account",
				"Optional username for Tracks, Likes, and Reposts",
				"Optional browser cookies for private likes and Go+",
			},
			tools: []toolReq{
				{name: "yt-dlp", required: true, note: "Required for SoundCloud search and playback"},
				{name: "ffmpeg", required: false, note: "Recommended for AAC and Opus streams"},
			},
			docs:       "docs/soundcloud.md",
			nextStep:   "Start cliamp and press C, or run `cliamp --provider soundcloud`.",
			canDisable: true,
			intro: []string{
				"Public search and genre browsing work without an account.",
				"Add a username for your profile's Tracks, Likes, and Reposts.",
				"Select browser cookies for private likes or SoundCloud Go+ tracks.",
			},
			picker: &pickerSpec{
				key:   keySoundCloudBrowser,
				label: "Playback session",
				options: []pickerOption{
					{value: "none", label: "Public discovery only (no browser cookies)"},
					{value: "chrome", label: "Chrome"},
					{value: "firefox", label: "Firefox"},
					{value: "safari", label: "Safari"},
					{value: "brave", label: "Brave"},
					{value: "edge", label: "Edge"},
					{value: "chromium", label: "Chromium"},
					{value: "opera", label: "Opera"},
					{value: "vivaldi", label: "Vivaldi"},
					{value: "custom", label: "Custom browser/profile"},
				},
			},
			fields: []fieldSpec{
				{key: "user", label: "SoundCloud username (optional)", help: "path segment from soundcloud.com/<username>"},
				{key: "cookies_from", label: "Custom browser/profile", help: "e.g. chrome:Profile 1, firefox:default-release", required: true,
					onlyIf: func(v map[string]string) bool { return v[keySoundCloudBrowser] == "custom" }},
			},
			owned: []string{"enabled", "user", "cookies_from"},
			body: func(v map[string]string) []config.KeyValue {
				kv := []config.KeyValue{rawKV("enabled", "true")}
				if user := strings.TrimSpace(v["user"]); user != "" {
					kv = append(kv, quotedKV("user", user))
				}
				if browser := soundCloudCookiesFrom(v); browser != "" {
					kv = append(kv, quotedKV("cookies_from", browser))
				}
				return kv
			},
			prefill: func() map[string]string {
				raw := rawSection("soundcloud")
				vals := copyKeys(raw, "user", "cookies_from")
				if b := strings.TrimSpace(vals["cookies_from"]); b == "" {
					vals[keySoundCloudBrowser] = "none"
				} else if slices.Contains(soundCloudBrowserList, b) {
					vals[keySoundCloudBrowser] = b
				} else {
					vals[keySoundCloudBrowser] = "custom"
				}
				return vals
			},
			configured: func(cfg config.Config) bool { return cfg.SoundCloud.IsSet() },
			statusDetails: func(cfg config.Config, raw map[string]string) []string {
				lines := nonEmptyLines(
					kvLine("Profile", firstSet(raw["user"], cfg.SoundCloud.User)),
					kvLine("Cookies", firstSet(raw["cookies_from"], cfg.SoundCloud.CookiesFrom)),
				)
				if len(lines) == 0 {
					return []string{"Mode: Public discovery and search"}
				}
				return lines
			},
		},
		{
			key:         "mixcloud",
			name:        "Mixcloud",
			section:     "mixcloud",
			category:    catWeb,
			shortcut:    "X",
			summaryLine: "DJ mixes, radio shows, genres, and followed creators.",
			needs: []string{
				"yt-dlp and ffmpeg installed for show playback",
				"Works publicly without an account",
				"Optional username, developer token, or browser cookies for account views",
			},
			tools: []toolReq{
				{name: "yt-dlp", required: true, note: "Required for Mixcloud show playback"},
				{name: "ffmpeg", required: true, note: "Required for Mixcloud stream decoding"},
			},
			docs:       "docs/mixcloud.md",
			nextStep:   "Start cliamp and press X, or run `cliamp --provider mixcloud`.",
			canDisable: true,
			intro: []string{
				"Public discovery and genres work with no account.",
				"A username adds public account views and followed creators.",
				"Browser cookies enable Stream (New Shows) and signed-in playback.",
			},
			picker: &pickerSpec{
				key:   keyMixcloudBrowser,
				label: "Playback session",
				options: []pickerOption{
					{value: "none", label: "Public shows only (no browser cookies)"},
					{value: "chrome", label: "Chrome"},
					{value: "safari", label: "Safari"},
					{value: "firefox", label: "Firefox"},
					{value: "brave", label: "Brave"},
					{value: "edge", label: "Edge"},
					{value: "chromium", label: "Chromium"},
					{value: "opera", label: "Opera"},
					{value: "vivaldi", label: "Vivaldi"},
					{value: "whale", label: "Whale"},
					{value: "custom", label: "Custom browser/profile"},
				},
			},
			fields: []fieldSpec{
				{key: "username", label: "Mixcloud username (optional)", help: "from mixcloud.com/<username>; adds account views and creators"},
				{key: "access_token", label: "Developer API access token (optional)", help: "enables /me and Listen Later", secret: true},
				{key: "cookies_from", label: "Custom browser/profile", help: "e.g. chrome:Profile 1, firefox:default-release", required: true,
					onlyIf: func(v map[string]string) bool { return v[keyMixcloudBrowser] == "custom" }},
				{key: "styles", label: "Music styles (optional)", help: "comma-separated slugs; blank uses cliamp defaults"},
				{key: "max_items", label: "Items per view", help: fmt.Sprintf("%d-%d", mixcloud.MinItems, mixcloud.MaxItemsLimit), defaultV: strconv.Itoa(mixcloud.DefaultMaxItems)},
			},
			extraValidate: func(v map[string]string) error {
				n, err := strconv.Atoi(strings.TrimSpace(v["max_items"]))
				if err != nil {
					return fmt.Errorf("items per view must be a number")
				}
				if n < mixcloud.MinItems || n > mixcloud.MaxItemsLimit {
					return fmt.Errorf("items per view is outside its supported range")
				}
				return nil
			},
			owned: []string{"enabled", "username", "access_token", "cookies_from", "styles", "max_items"},
			body: func(v map[string]string) []config.KeyValue {
				kv := []config.KeyValue{rawKV("enabled", "true")}
				if username := strings.TrimSpace(v["username"]); username != "" {
					kv = append(kv, quotedKV("username", username))
				}
				if token := strings.TrimSpace(v["access_token"]); token != "" {
					kv = append(kv, quotedKV("access_token", token))
				}
				if browser := mixcloudCookiesFrom(v); browser != "" {
					kv = append(kv, quotedKV("cookies_from", browser))
				}
				if styles := setupStringList(v["styles"]); styles != "" {
					kv = append(kv, rawKV("styles", styles))
				}
				maxItems := strings.TrimSpace(v["max_items"])
				if maxItems == "" {
					maxItems = strconv.Itoa(mixcloud.DefaultMaxItems)
				}
				return append(kv, rawKV("max_items", maxItems))
			},
			prefill: func() map[string]string {
				raw := rawSection("mixcloud")
				vals := copyKeys(raw, "username", "access_token", "cookies_from", "styles", "max_items")
				if b := strings.TrimSpace(vals["cookies_from"]); b == "" {
					vals[keyMixcloudBrowser] = "none"
				} else if slices.Contains(mixcloudBrowserList, b) {
					vals[keyMixcloudBrowser] = b
				} else {
					vals[keyMixcloudBrowser] = "custom"
				}
				return vals
			},
			configured: func(cfg config.Config) bool { return cfg.Mixcloud.IsSet() },
			statusDetails: func(cfg config.Config, raw map[string]string) []string {
				lines := nonEmptyLines(
					kvLine("Username", firstSet(raw["username"], cfg.Mixcloud.Username)),
					kvLine("Cookies", firstSet(raw["cookies_from"], cfg.Mixcloud.CookiesFrom)),
				)
				if cfg.Mixcloud.AccessToken != "" || raw["access_token"] != "" {
					lines = append(lines, "Token: Developer OAuth configured")
				}
				if len(lines) == 0 {
					return []string{"Mode: Public discovery and genres"}
				}
				return lines
			},
		},
		{
			key:         "netease",
			name:        "NetEase Cloud Music",
			section:     "netease",
			category:    catWeb,
			shortcut:    "M",
			summaryLine: "Account playlists, liked songs, and charts from music.163.com.",
			needs: []string{
				"Signed-in music.163.com session in a browser, or exported cookies.txt",
				"yt-dlp and ffmpeg installed for playback",
				"Live check verifies the account session and saves user_id",
			},
			tools: []toolReq{
				{name: "yt-dlp", required: true, note: "Required for browser cookies and playback"},
				{name: "ffmpeg", required: true, note: "Required for audio stream decoding"},
			},
			docs:       "docs/netease.md",
			nextStep:   "Start cliamp and press M, or run `cliamp --provider netease`.",
			canDisable: true,
			intro: []string{
				"Sign in at music.163.com in your browser, then choose that browser here.",
				"Select Cookies file if yt-dlp cannot decrypt browser cookies on this machine.",
			},
			picker: &pickerSpec{
				key:   keyNetEaseBrowser,
				label: "Session source",
				options: []pickerOption{
					{value: "chrome", label: "Chrome"},
					{value: "safari", label: "Safari"},
					{value: "firefox", label: "Firefox"},
					{value: "brave", label: "Brave"},
					{value: "edge", label: "Edge"},
					{value: "chromium", label: "Chromium"},
					{value: "vivaldi", label: "Vivaldi"},
					{value: "file", label: "Cookies file (Netscape cookies.txt)"},
					{value: "custom", label: "Custom browser/profile"},
				},
			},
			fields: []fieldSpec{
				{key: "cookies_file", label: "Cookies file path", help: "absolute path to exported Netscape cookies.txt for music.163.com", required: true,
					onlyIf: func(v map[string]string) bool { return v[keyNetEaseBrowser] == "file" }},
				{key: "cookies_from", label: "Custom browser/profile", help: "e.g. chrome:Profile 1, firefox:default-release", required: true,
					onlyIf: func(v map[string]string) bool { return v[keyNetEaseBrowser] == "custom" }},
			},
			validate: func(v map[string]string) error {
				ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
				defer cancel()
				if v[keyNetEaseBrowser] == "file" {
					path := strings.TrimSpace(v["cookies_file"])
					if path == "" {
						return fmt.Errorf("cookies file path is required")
					}
					acc, err := netease.CheckLoginFile(ctx, path)
					if err != nil {
						return fmt.Errorf("netease: validation: %w", err)
					}
					v["user_id"] = acc.UserID
					return nil
				}
				browser := netEaseCookiesFrom(v)
				if browser == "" {
					return fmt.Errorf("browser is required")
				}
				v["cookies_from"] = browser
				acc, err := netease.CheckLogin(ctx, browser)
				if err != nil {
					return fmt.Errorf("netease: validation: %w", err)
				}
				v["user_id"] = acc.UserID
				return nil
			},
			owned: []string{"enabled", "cookies_from", "cookies_file", "user_id"},
			body: func(v map[string]string) []config.KeyValue {
				kv := []config.KeyValue{rawKV("enabled", "true")}
				if v[keyNetEaseBrowser] == "file" {
					kv = append(kv, quotedKV("cookies_file", strings.TrimSpace(v["cookies_file"])))
				} else {
					kv = append(kv, quotedKV("cookies_from", netEaseCookiesFrom(v)))
				}
				if v["user_id"] != "" {
					kv = append(kv, quotedKV("user_id", v["user_id"]))
				}
				return kv
			},
			prefill: func() map[string]string {
				raw := rawSection("netease")
				vals := copyKeys(raw, "cookies_from", "cookies_file", "user_id")
				switch {
				case strings.TrimSpace(vals["cookies_file"]) != "":
					vals[keyNetEaseBrowser] = "file"
				case slices.Contains(netEaseBrowserList, strings.TrimSpace(vals["cookies_from"])):
					vals[keyNetEaseBrowser] = strings.TrimSpace(vals["cookies_from"])
				case strings.TrimSpace(vals["cookies_from"]) != "":
					vals[keyNetEaseBrowser] = "custom"
				}
				return vals
			},
			configured: func(cfg config.Config) bool { return cfg.NetEase.IsSet() },
			statusDetails: func(cfg config.Config, raw map[string]string) []string {
				return nonEmptyLines(
					kvLine("Browser", firstSet(raw["cookies_from"], cfg.NetEase.CookiesFrom)),
					kvLine("Cookies file", firstSet(raw["cookies_file"], cfg.NetEase.CookiesFile)),
					kvLine("User ID", firstSet(raw["user_id"], cfg.NetEase.UserID)),
				)
			},
		},
		{
			key:         "telegram",
			aliases:     []string{"tg"},
			name:        "Telegram",
			section:     "telegram",
			category:    catWeb,
			shortcut:    "U",
			summaryLine: "Play audio documents from your Telegram chats over MTProto.",
			needs: []string{
				"Application api_id and api_hash from https://my.telegram.org/apps",
				"Phone number in international format, plus 2FA password if enabled",
				"Sign in right after saving, or on first start in the Telegram pane",
			},
			tools: []toolReq{
				{name: "ffmpeg", required: false, note: "Needed for Opus, AAC, and M4A audio documents"},
			},
			docs:     "docs/telegram.md",
			nextStep: "Start cliamp and press U, or press s now to sign in from this terminal.",
			intro: []string{
				"Create an app at https://my.telegram.org/apps and copy api_id and api_hash.",
				"Press s after saving to sign in now, or enter the code later inside cliamp.",
				"Leave Chats blank to list every chat, group, channel, and bot.",
			},
			fields: []fieldSpec{
				{key: "api_id", label: "API ID", help: "numeric id from my.telegram.org/apps", required: true},
				{key: "api_hash", label: "API hash", help: "32 hexadecimal characters", required: true, secret: true},
				{key: "phone", label: "Phone", help: "international format, e.g. +5491100000000", required: true},
				{key: "password", label: "2FA password", help: "only when the account uses two-step verification", secret: true},
				{key: "chats", label: "Chats", help: "optional: blank shows every chat, group, channel, and bot"},
				{key: keyPickChats, label: "Pick chats from the account", help: "enter opens the dialogs with checkboxes"},
				{key: "buffer_mb", label: "Buffer (MB)", help: "megabytes buffered before playback starts (1-64)", defaultV: "1"},
			},
			extraValidate: func(v map[string]string) error {
				if id, err := strconv.Atoi(strings.TrimSpace(v["api_id"])); err != nil || id <= 0 {
					return errors.New("API ID must be the positive number from my.telegram.org/apps")
				}
				hash := resolveSetupEnv(v["api_hash"])
				if len(hash) != 32 {
					return errors.New("API hash must be 32 hexadecimal characters")
				}
				if _, err := hex.DecodeString(hash); err != nil {
					return errors.New("API hash must be 32 hexadecimal characters")
				}
				if phone := digitsOnly(resolveSetupEnv(v["phone"])); len(phone) < 7 || len(phone) > 15 {
					return errors.New("phone must be in international format, e.g. +5491100000000")
				}
				for _, chat := range setupChats(v["chats"]) {
					if chatKey(chat) != "" {
						continue
					}
					if !validUsername(chat) {
						return fmt.Errorf("%q is not a Telegram username. Use @name or a t.me link, pick the chats with ctrl+p, or leave the list blank to show every chat, group and bot", chat)
					}
				}
				if b := strings.TrimSpace(v["buffer_mb"]); b != "" {
					if mb, err := strconv.Atoi(b); err != nil || mb < 1 || mb > 64 {
						return errors.New("buffer must be a whole number of megabytes between 1 and 64")
					}
				}
				return nil
			},
			owned: []string{"api_id", "api_hash", "phone", "password", "chat", "chats", "buffer_mb"},
			body: func(v map[string]string) []config.KeyValue {
				kv := []config.KeyValue{
					rawKV("api_id", strings.TrimSpace(v["api_id"])),
					quotedKV("api_hash", strings.TrimSpace(v["api_hash"])),
					quotedKV("phone", strings.TrimSpace(v["phone"])),
				}
				if p := strings.TrimSpace(v["password"]); p != "" {
					kv = append(kv, quotedKV("password", p))
				}
				if chats := setupChats(v["chats"]); len(chats) > 0 {
					kv = append(kv, rawKV("chats", setupStringList(strings.Join(chats, ","))))
				}
				buffer := strings.TrimSpace(v["buffer_mb"])
				if buffer == "" {
					buffer = "1"
				}
				return append(kv, rawKV("buffer_mb", buffer))
			},
			signIn: func(v map[string]string) (string, func(context.Context) error) {
				cfg := telegramConfigFrom(v)
				return "sign in now", func(ctx context.Context) error {
					return telegram.SignIn(ctx, cfg)
				}
			},
			prefill: func() map[string]string {
				cfg, err := config.Load()
				if err != nil || !cfg.Telegram.IsSet() {
					return nil
				}
				raw := rawSection("telegram")
				mb := cfg.Telegram.BufferMB
				if mb <= 0 {
					mb = 1
				}
				chats := raw["chats"]
				if chats == "" {
					chats = strings.Join(cfg.Telegram.Chats, ", ")
				}
				return map[string]string{
					"api_id":    firstSet(raw["api_id"], strconv.Itoa(cfg.Telegram.AppID)),
					"api_hash":  firstSet(raw["api_hash"], cfg.Telegram.AppHash),
					"phone":     firstSet(raw["phone"], cfg.Telegram.Phone),
					"password":  firstSet(raw["password"], cfg.Telegram.Password),
					"chats":     chats,
					"buffer_mb": firstSet(raw["buffer_mb"], strconv.Itoa(mb)),
				}
			},
			summary: func(v map[string]string) string {
				switch n := len(setupChats(v["chats"])); n {
				case 0:
					return "every chat"
				case 1:
					return "1 chat"
				default:
					return fmt.Sprintf("%d chats", n)
				}
			},
			pickChats: func(v map[string]string) (chatPick, error) {
				p := telegram.NewFromConfig(telegramConfigFrom(v))
				if p == nil {
					return chatPick{}, errors.New("telegram is not configured yet")
				}
				defer p.Close()
				dialogs, err := p.Dialogs()
				if err != nil {
					return chatPick{}, fmt.Errorf("%w\nsave the section and press s to sign in, or start cliamp once", err)
				}
				pick := chatPick{options: make([]chatOption, 0, len(dialogs))}
				for _, dialog := range dialogs {
					pick.options = append(pick.options, chatOption{ID: dialog.ID, Name: dialog.Name, Section: dialog.Section})
				}
				if len(setupChats(v["chats"])) == 0 {
					return pick, nil
				}
				selected, err := p.Playlists()
				if err != nil {
					pick.warn = fmt.Errorf("could not resolve the current selection: %w", err)
					return pick, nil
				}
				for _, item := range selected {
					pick.selected = append(pick.selected, item.ID)
				}
				return pick, nil
			},
			configured: func(cfg config.Config) bool { return cfg.Telegram.IsSet() },
			statusDetails: func(cfg config.Config, raw map[string]string) []string {
				chats := "Every dialog"
				switch n := len(cfg.Telegram.Chats); {
				case n == 1:
					chats = "1 filtered chat"
				case n > 1:
					chats = fmt.Sprintf("%d filtered chats", n)
				}
				return nonEmptyLines(
					kvLine("Phone", firstSet(raw["phone"], cfg.Telegram.Phone)),
					kvLine("Chats", chats),
				)
			},
		},
	}
}

func rawSection(section string) map[string]string {
	m, err := config.LoadRawSection(section)
	if err != nil || m == nil {
		return map[string]string{}
	}
	return m
}

func copyKeys(src map[string]string, keys ...string) map[string]string {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := src[k]; ok && v != "" {
			out[k] = v
		}
	}
	return out
}

func firstSet(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func kvLine(label, value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}
	return label + ": " + value
}

func nonEmptyLines(lines ...string) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func navidromeEnvSet() bool {
	return os.Getenv("NAVIDROME_URL") != "" && os.Getenv("NAVIDROME_USER") != "" && os.Getenv("NAVIDROME_PASS") != ""
}

// setupChats splits the comma-separated chats field. It accepts "@name" and
// a t.me link, and drops the empty items a trailing comma leaves.
func setupChats(value string) []string {
	var out []string
	for _, part := range strings.Split(value, ",") {
		name := strings.TrimSpace(part)
		name = strings.TrimPrefix(name, "https://t.me/")
		name = strings.TrimPrefix(name, "t.me/")
		name = strings.TrimPrefix(name, "@")
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

// validUsername reports whether name looks like a public Telegram username.
func validUsername(name string) bool {
	if len(name) < 3 || len(name) > 32 {
		return false
	}
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

// digitsOnly keeps the digits of a phone number, ignoring +, spaces, dashes,
// and parentheses.
func digitsOnly(phone string) string {
	var b strings.Builder
	for _, r := range phone {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func resolveSetupEnv(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if name, ok := config.EnvRef(trimmed); ok {
		return strings.TrimSpace(os.Getenv(name))
	}
	return trimmed
}

// telegramConfigFrom builds the [telegram] section the wizard writes, so
// setup can sign in right after saving it.
func telegramConfigFrom(v map[string]string) config.TelegramConfig {
	id, _ := strconv.Atoi(strings.TrimSpace(v["api_id"]))
	mb, _ := strconv.Atoi(strings.TrimSpace(v["buffer_mb"]))
	return config.TelegramConfig{
		AppID:    id,
		AppHash:  resolveSetupEnv(v["api_hash"]),
		Phone:    resolveSetupEnv(v["phone"]),
		Password: resolveSetupEnv(v["password"]),
		Chats:    setupChats(v["chats"]),
		BufferMB: mb,
	}
}

func netEaseCookiesFrom(v map[string]string) string {
	picked := strings.TrimSpace(v[keyNetEaseBrowser])
	if picked == "" || picked == "custom" {
		return strings.TrimSpace(v["cookies_from"])
	}
	if picked == "file" {
		return ""
	}
	return picked
}

func soundCloudCookiesFrom(v map[string]string) string {
	picked := strings.TrimSpace(v[keySoundCloudBrowser])
	if picked == "" || picked == "none" {
		return ""
	}
	if picked == "custom" {
		return strings.TrimSpace(v["cookies_from"])
	}
	return picked
}

func mixcloudCookiesFrom(v map[string]string) string {
	picked := strings.TrimSpace(v[keyMixcloudBrowser])
	if picked == "" || picked == "none" {
		return ""
	}
	if picked == "custom" {
		return strings.TrimSpace(v["cookies_from"])
	}
	return picked
}

// quotedKV returns a body key with value written as a TOML string.
func quotedKV(key, value string) config.KeyValue {
	return config.KeyValue{Key: key, Value: config.QuoteString(value)}
}

// rawKV returns a body key with value written as is, such as a number, a
// bool or a list.
func rawKV(key, value string) config.KeyValue {
	return config.KeyValue{Key: key, Value: value}
}

func setupStringList(value string) string {
	var quoted []string
	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			quoted = append(quoted, config.QuoteString(part))
		}
	}
	if len(quoted) == 0 {
		return ""
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}
