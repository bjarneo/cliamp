package cmd

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/emby"
	"github.com/bjarneo/cliamp/external/jellyfin"
	"github.com/bjarneo/cliamp/external/navidrome"
	"github.com/bjarneo/cliamp/external/plex"
	"github.com/bjarneo/cliamp/internal/embyapi"
	"github.com/bjarneo/cliamp/pluginmgr"
)

type setupCategory int

const (
	catEssentials setupCategory = iota
	catSelfHosted
	catStreaming
	catProviderPlugins
	catPlugins
)

func (c setupCategory) label() string {
	switch c {
	case catEssentials:
		return "Essentials"
	case catSelfHosted:
		return "Self-Hosted Servers"
	case catStreaming:
		return "Streaming Services"
	case catProviderPlugins:
		return "Provider Plugins"
	case catPlugins:
		return "Installed Plugins"
	default:
		return ""
	}
}

type fieldSpec struct {
	choices     []string
	savedSecret bool
	key         string
	label       string
	help        string // shown faintly under the field
	required    bool
	secret      bool
	defaultV    string
	// onlyIf, when non-nil, hides the field unless the predicate returns true
	// against the current values map.
	onlyIf func(map[string]string) bool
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
	plugin      *pluginmgr.SetupPlugin
	key         string
	aliases     []string // accepted by `cliamp setup <target>`
	name        string
	section     string
	category    setupCategory
	shortcut    string // Shift+letter key in the player, empty when none
	summaryLine string // crisp 1-line overview for the detail panel
	needs       []string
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
	// prefill returns the values the form starts with from config.toml.
	prefill func() map[string]string
	// configured reports whether this provider is currently active.
	configured func(config.Config) bool
	// statusDetails returns concise key-value summary lines for the menu preview.
	statusDetails func(config.Config, map[string]string) []string
	// resultHint returns an extra line for the result card of a save, or "".
	resultHint func(config.Config) string
}

// Picker keys are stored in the values map alongside real field keys; the
// leading underscore distinguishes them from TOML field names.
const (
	keyJellyfinAuth = "_auth"
	keyPlexAuth     = "_plex_auth"
	keyEmbyAuth     = "_emby_auth"
	keySpotifyMode  = "_spotify_mode"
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
			docs:     "docs/navidrome.md",
			nextStep: "Run `cliamp --provider navidrome`.",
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
					navidromeHeadersDetail(cfg),
				)
			},
			resultHint: navidromeHeadersHint,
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
				{key: "user", label: "Username (optional)", help: "multi-user servers: picks your account from /Users",
					onlyIf: func(v map[string]string) bool { return v[keyJellyfinAuth] == "token" }},
				{key: "user", label: "Username", required: true,
					onlyIf: func(v map[string]string) bool { return v[keyJellyfinAuth] == "password" }},
				{key: "password", label: "Password", required: true, secret: true,
					onlyIf: func(v map[string]string) bool { return v[keyJellyfinAuth] == "password" }},
			},
			validate: func(v map[string]string) error {
				return checkLogin(jellyfin.NewClient, v, v[keyJellyfinAuth] == "token")
			},
			owned: []string{"url", "token", "user", "password", "user_id"},
			body: func(v map[string]string) []config.KeyValue {
				kv := []config.KeyValue{quotedKV("url", v["url"])}
				if v[keyJellyfinAuth] == "token" {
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
				return append(kv, keptUserID("jellyfin", v, v[keyJellyfinAuth] == "token")...)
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
				} else if u := firstSet(raw["user"], cfg.Jellyfin.User); u != "" {
					auth = "API token (" + u + ")"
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
				if err := checkLogin(emby.NewClient, v, v[keyEmbyAuth] == "token"); err != nil {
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
				return append(kv, keptUserID("emby", v, v[keyEmbyAuth] == "token")...)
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
			nextStep:   "Open Spotify with S in the player. Press Enter to sign in through your browser.",
			canDisable: true,
			intro: []string{
				"Spotify Premium is required. Use your own client ID for a private quota, or choose the shared ID to start without a developer app.",
				"For lossless audio, choose Soloist. You need a Soloist API key.",
			},
			picker: &pickerSpec{
				key:   keySpotifyMode,
				label: "Choose a Spotify player",
				options: []pickerOption{
					{value: "custom", label: "Built-in · Your client ID"},
					{value: "default", label: "Built-in · Shared client ID"},
					{value: "soloist", label: "Spotify Soloist · Lossless"},
				},
			},
			fields: []fieldSpec{
				{key: "client_id", label: "Client ID", required: true,
					help:   "from developer.spotify.com/dashboard; redirect URI http://127.0.0.1:19872/login",
					onlyIf: func(v map[string]string) bool { return v[keySpotifyMode] == "custom" }},
				{key: "bitrate", label: "Bitrate", help: "96, 160, or 320 kbps", defaultV: "320",
					onlyIf: func(v map[string]string) bool { return v[keySpotifyMode] != "soloist" }},
				{key: "soloist_api_key", label: "Soloist API key", required: true, secret: true,
					help:   "developer.spotify.com/dashboard/soloist\nOr use $SOLOIST_API_KEY.",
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
	}
}

func rawSection(section string) map[string]string {
	m, err := config.LoadRawSection(section)
	if err != nil || m == nil {
		return map[string]string{}
	}
	return m
}

// checkLogin checks the sign-in type that the form shows. v can also hold the
// saved values of the other type, which the client would use as well.
func checkLogin(newClient func(baseURL, token, userID, user, password string) *embyapi.Client, v map[string]string, withToken bool) error {
	if !withToken {
		return newClient(v["url"], "", "", v["user"], v["password"]).Ping()
	}
	c := newClient(v["url"], v["token"], "", v["user"], "")
	if err := c.Ping(); err != nil || v["user"] == "" {
		return err
	}
	// Ping accepts a token with any user name.
	_, err := c.UserID()
	return err
}

// keptUserID returns the saved user_id of [section] while the form names the
// account that it belongs to: the same server, user name and sign-in type. No
// form shows the key, and a save removes it for another account.
func keptUserID(section string, v map[string]string, token bool) []config.KeyValue {
	saved := rawSection(section)
	if saved["user_id"] == "" || saved["user"] != v["user"] || (saved["token"] != "") != token ||
		strings.TrimRight(saved["url"], "/") != strings.TrimRight(v["url"], "/") {
		return nil
	}
	return []config.KeyValue{quotedKV("user_id", saved["user_id"])}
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

// navidromeHeadersDetail names the count of the [navidrome.headers] table.
// It never shows a header name or value.
func navidromeHeadersDetail(cfg config.Config) string {
	if n := len(cfg.Navidrome.Headers); n > 0 {
		return fmt.Sprintf("Headers: %d in [navidrome.headers], sent to this server", n)
	}
	return ""
}

// navidromeHeadersHint warns that cliamp sends the saved headers to the
// server that the user just saved.
func navidromeHeadersHint(cfg config.Config) string {
	n := len(cfg.Navidrome.Headers)
	if n == 0 {
		return ""
	}
	noun := "headers"
	if n == 1 {
		noun = "header"
	}
	return fmt.Sprintf("[navidrome.headers] has %d %s. cliamp sends them to this server. Remove the table if they are for another server.", n, noun)
}

func navidromeEnvSet() bool {
	return os.Getenv("NAVIDROME_URL") != "" && os.Getenv("NAVIDROME_USER") != "" && os.Getenv("NAVIDROME_PASS") != ""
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
