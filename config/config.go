// Package config handles loading user configuration from ~/.config/cliamp/config.toml.
package config

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/fileutil"
)

// maxVisRows caps the configurable visualizer height. The layout shrinks the
// value further when the terminal cannot spare the rows.
const maxVisRows = 40

// Path returns the path of config.toml in the cliamp config directory.
func Path() (string, error) {
	dir, err := appdir.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.toml"), nil
}

// parseString unquotes a TOML string value and, if the result is exactly
// $NAME or ${NAME}, replaces it with the value of that environment variable
// (or "" when unset). Mixed values containing other characters are left
// untouched, so literal '$' in passwords is preserved.
func parseString(s string) string {
	s = unquote(s)
	if name, ok := EnvRef(s); ok {
		return os.Getenv(name)
	}
	return s
}

// audioDevice returns the output device in name. The name default, which the
// lists of devices use, is the system default output, as an empty name is.
func audioDevice(name string) string {
	if strings.EqualFold(name, "default") {
		return ""
	}
	return name
}

// EnvRef reports whether the unquoted value s is exactly $NAME or ${NAME}.
// Load reads such a value from the environment variable name, so the text
// itself cannot be stored in config.toml.
func EnvRef(s string) (name string, ok bool) {
	if len(s) < 2 || s[0] != '$' {
		return "", false
	}
	name = s[1:]
	if name[0] == '{' {
		if name[len(name)-1] != '}' {
			return "", false
		}
		name = name[1 : len(name)-1]
	}
	if !isEnvName(name) {
		return "", false
	}
	return name, true
}

// unquote removes one pair of matching quotes from s. Inside double quotes it
// decodes \\ and \", the escapes QuoteString writes, and keeps every other
// backslash as typed, so "D:\new" stays a Windows path. Single quotes are
// literal. A # comment after the closing quote is dropped, with or without
// whitespace before it. A value that does not start with a quote is returned
// unchanged, # included.
func unquote(s string) string {
	if len(s) < 2 || (s[0] != '"' && s[0] != '\'') {
		return s
	}
	q := s[0]
	var b strings.Builder
	closed := false
	for i := 1; i < len(s); i++ {
		c := s[i]
		if q == '"' && c == '\\' && i+1 < len(s) && (s[i+1] == '\\' || s[i+1] == '"') {
			i++
			b.WriteByte(s[i])
			continue
		}
		if c == q {
			if afterClose(s[i+1:]) {
				return b.String()
			}
			closed = true
			break
		}
		b.WriteByte(c)
	}
	// The closing quote is missing, as in "Tokyo Night or 'abc". Strip the
	// opening quote and any stray quote at the end, and keep the rest as
	// typed.
	if !closed {
		return strings.TrimRight(s[1:], `"'`)
	}
	// Text follows the closing quote. Strip the outer pair and keep the rest
	// as typed.
	if s[len(s)-1] == q {
		return s[1 : len(s)-1]
	}
	return s
}

// quoteEnd returns the index of the quote that closes the quote at s[0], or -1.
// Inside double quotes, \\ and \" are escapes, as in unquote.
func quoteEnd(s string) int {
	for i := 1; i < len(s); i++ {
		switch {
		case s[0] == '"' && s[i] == '\\' && i+1 < len(s) && (s[i+1] == '\\' || s[i+1] == '"'):
			i++
		case s[i] == s[0]:
			return i
		}
	}
	return -1
}

// keyName returns the name of key, the text before the = of a line. A key in
// quotes is the same key as the one without quotes.
func keyName(key string) string {
	return unquote(strings.TrimSpace(key))
}

// isComment reports whether rest, the text after a value, is empty or a
// # comment that whitespace separates from the value.
func isComment(rest string) bool {
	trimmed := strings.TrimLeft(rest, " \t")
	if trimmed == "" {
		return true
	}
	return len(trimmed) < len(rest) && trimmed[0] == '#'
}

// afterClose reports whether rest, the text after a closing quote or
// bracket, is empty or a # comment. The value cannot hold that #, so the
// comment needs no whitespace before it.
func afterClose(rest string) bool {
	rest = strings.TrimLeft(rest, " \t")
	return rest == "" || rest[0] == '#'
}

var quoteEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

// QuoteString returns s as a double-quoted TOML string that Load reads back
// unchanged. It escapes only \ and ". s must be a single line. The one
// exception is a $NAME or ${NAME} value: Load reads it from the environment.
// Use EnvRef to find such a value.
func QuoteString(s string) string {
	return `"` + quoteEscaper.Replace(s) + `"`
}

func isEnvName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_':
		case r >= 'A' && r <= 'Z':
		case r >= 'a' && r <= 'z':
		case i > 0 && r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return true
}

// parseBool reads a bool value. It accepts true and false in any letter case,
// and the other strconv.ParseBool forms such as 1 and 0. ok is false for any
// other value, so the caller keeps the current setting.
func parseBool(val string) (v, ok bool) {
	v, err := strconv.ParseBool(strings.ToLower(scalar(val)))
	return v, err == nil
}

// parseInt reads an integer value. ok is false for any other value.
func parseInt(val string) (int, bool) {
	v, err := strconv.Atoi(number(val))
	return v, err == nil
}

// parseFloat reads a finite number value. ok is false for any other value,
// also for NaN and an infinity, which clamp cannot constrain.
func parseFloat(val string) (float64, bool) {
	v, err := strconv.ParseFloat(number(val), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// number returns the number token at the start of val. TOML allows an
// underscore between two digits, as in 96_000.
func number(val string) string {
	return strings.ReplaceAll(scalar(val), "_", "")
}

// scalar returns the number or bool token at the start of val without its
// trailing # comment. Only the number and bool parsers call it, so a # in an
// unquoted string value is never cut.
func scalar(val string) string {
	if i := strings.IndexAny(val, " \t"); i >= 0 && isComment(val[i:]) {
		return val[:i]
	}
	return val
}

// errUnknownKey is the error of a set method for a key that it does not know.
var errUnknownKey = errors.New("unknown key")

// A set method returns one of these errors when it cannot read the value. No
// error text holds the value itself, because a value can be a password.
var (
	errNeedsBool   = errors.New("needs true or false without quotes")
	errNeedsInt    = errors.New("needs a whole number without quotes")
	errNeedsNumber = errors.New("needs a number without quotes")
)

// setBool stores the bool val in dst. It keeps dst when val is no bool.
func setBool(dst *bool, val string) error {
	v, ok := parseBool(val)
	if !ok {
		return errNeedsBool
	}
	*dst = v
	return nil
}

// setInt stores the integer val in dst. It keeps dst when val is no integer.
func setInt(dst *int, val string) error {
	v, ok := parseInt(val)
	if !ok {
		return errNeedsInt
	}
	*dst = v
	return nil
}

// setFloat stores the number val in dst. It keeps dst when val is no number.
func setFloat(dst *float64, val string) error {
	v, ok := parseFloat(val)
	if !ok {
		return errNeedsNumber
	}
	*dst = v
	return nil
}

// setChoice stores val in dst when it is one of choices, in any letter case. It
// keeps dst for an empty val.
func setChoice(dst *string, val string, choices ...string) error {
	v := strings.ToLower(strings.TrimSpace(parseString(val)))
	switch {
	case v == "":
		return nil
	case !slices.Contains(choices, v):
		last := len(choices) - 1
		return fmt.Errorf("needs %s or %q", `"`+strings.Join(choices[:last], `", "`)+`"`, choices[last])
	}
	*dst = v
	return nil
}

// isCountryCode reports whether s has the form of an ISO 3166-1 alpha-2 code.
func isCountryCode(s string) bool {
	letter := func(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }
	return len(s) == 2 && letter(s[0]) && letter(s[1])
}

// Native provider sections follow one of two enable rules. Each provider struct
// names its rule, and its IsSet method applies it.
//
//   - Credentials: the provider registers when the section holds the
//     credentials that IsSet needs. The section header alone does nothing.
//   - Section: the section header alone registers the provider. Load sets
//     Enabled when it reads the header, and enabled = false sets Disabled.
//
// Radio and podcasts are always on, so their sections only tune them.

// NavidromeConfig holds credentials for a Navidrome/Subsonic server.
// All three fields must be non-empty for a client to be constructed.
// Enable rule: credentials.
type NavidromeConfig struct {
	URL              string // e.g. "https://music.example.com"
	User             string
	Password         string
	Format           string // requested stream format; empty lets the server decide, "raw" requests the original
	BrowseSort       string // album browse sort order, e.g. "alphabeticalByName"
	StartView        string // browser mode at start: "artist", "album" or "artist_album"
	ScrobbleDisabled bool   // true only when "scrobble = false" is explicitly set
	// Headers holds the [navidrome.headers] table: custom request headers
	// for the server host. Names and values are as read, with $VAR expanded.
	// Callers must check them, for example with httpclient.NewHostHeaders.
	Headers map[string]string
}

// IsSet reports whether all three Navidrome credentials are present.
func (n NavidromeConfig) IsSet() bool {
	return n.URL != "" && n.User != "" && n.Password != ""
}

// setHeader applies one key of the [navidrome.headers] section. The key is
// the header name. NewHostHeaders rejects an empty name with a warning. The
// value follows the rules of parseString.
func (n *NavidromeConfig) setHeader(key, val string) error {
	if n.Headers == nil {
		n.Headers = make(map[string]string)
	}
	n.Headers[key] = parseString(val)
	return nil
}

// set applies one key of the [navidrome] section.
func (n *NavidromeConfig) set(key, val string) error {
	switch key {
	case "url":
		n.URL = parseString(val)
	case "user":
		n.User = parseString(val)
	case "password":
		n.Password = parseString(val)
	case "browse_sort":
		n.BrowseSort = parseString(val)
	case "start_view":
		n.StartView = parseString(val)
		switch n.StartView {
		case "", "playlists", "artist", "album", "artist_album":
		default:
			return errors.New(`needs "playlists", "artist", "album" or "artist_album"`)
		}
	case "format":
		n.Format = parseString(val)
	case "scrobble":
		// Opt-out: only mark disabled when the value is explicitly false.
		v, ok := parseBool(val)
		if !ok {
			return errNeedsBool
		}
		n.ScrobbleDisabled = !v
	default:
		return errUnknownKey
	}
	return nil
}

// SpotifyConfig holds settings for the Spotify provider. Requires a Spotify
// Premium account. If client_id is empty, a built-in fallback (the librespot
// keymaster ID) is used so search and catalog endpoints work even for users
// who never registered their own developer app. Backend selects the playback
// engine: "librespot" (the default) or "soloist".
// Enable rule: section.
type SpotifyConfig struct {
	Disabled       bool   // true only when user explicitly sets enabled = false
	Enabled        bool   // true when [spotify] section exists (even without client_id)
	ClientID       string // Spotify Developer app client ID (overrides built-in fallback)
	Bitrate        int    // preferred Spotify stream bitrate in kbps for librespot
	Backend        string // playback backend: "librespot" (default) or "soloist"
	SoloistAPIKey  string // personal Spotify Soloist API key from developer.spotify.com/dashboard/soloist
	SoloistPath    string // explicit soloist binary path (empty = managed install or PATH)
	SoloistDevice  string // Spotify Connect device name (default "cliamp")
	SoloistQuality string // Soloist quality ceiling: "normal", "high", "very_high", or "lossless"
	SoloistCapture *bool  // nil or true = PCM capture when available (PipeWire, Core Audio tap), false = direct output
}

// IsSet reports whether the Spotify provider should be shown. Section presence
// is enough — a built-in fallback client_id is used when none is configured.
func (s SpotifyConfig) IsSet() bool {
	return !s.Disabled && s.Enabled
}

// UsesSoloist reports whether the Spotify provider uses the Soloist backend.
func (s SpotifyConfig) UsesSoloist() bool {
	return strings.EqualFold(strings.TrimSpace(s.Backend), "soloist")
}

// ResolveClientID returns the user's configured client_id, or fallbackID when
// none is set.
func (s SpotifyConfig) ResolveClientID(fallbackID string) string {
	if s.ClientID != "" {
		return s.ClientID
	}
	return fallbackID
}

// set applies one key of the [spotify] section.
func (s *SpotifyConfig) set(key, val string) error {
	switch key {
	case "enabled":
		v, ok := parseBool(val)
		if !ok {
			return errNeedsBool
		}
		s.Disabled = !v
	case "client_id":
		s.ClientID = parseString(val)
	case "bitrate":
		return setInt(&s.Bitrate, val)
	case "backend":
		return setChoice(&s.Backend, val, "librespot", "soloist")
	case "soloist_api_key":
		s.SoloistAPIKey = strings.TrimSpace(parseString(val))
	case "soloist_path":
		s.SoloistPath = strings.TrimSpace(parseString(val))
	case "soloist_device":
		s.SoloistDevice = strings.TrimSpace(parseString(val))
	case "soloist_quality":
		return setChoice(&s.SoloistQuality, val, "normal", "high", "very_high", "lossless")
	case "soloist_capture":
		v, ok := parseBool(val)
		if !ok {
			return errNeedsBool
		}
		s.SoloistCapture = &v
	default:
		return errUnknownKey
	}
	return nil
}

// RadioConfig holds settings for the built-in Radio provider. Radio is always
// enabled, so this block only tunes it.
type RadioConfig struct {
	// Country is the listener's home country as an ISO 3166-1 alpha-2 code.
	// It puts a "near you" row at the top of the radio pane, offers that
	// country's regions in the country browser, and is the first stop of the
	// catalog country filter. Unset means "ask first": cliamp reads the
	// country from the system timezone, then the locale, only after the
	// listener accepts. "none" means no country and no question.
	Country string
}

// set applies one key of the [radio] section.
func (r *RadioConfig) set(key, val string) error {
	if key != "country" {
		return errUnknownKey
	}
	r.Country = strings.TrimSpace(parseString(val))
	if r.Country != "" && !strings.EqualFold(r.Country, "none") && !isCountryCode(r.Country) {
		return errors.New(`needs a two-letter country code or "none"`)
	}
	return nil
}

// PodcastConfig tunes the always-available public podcast directory.
type PodcastConfig struct {
	Country string // two-letter country code for Apple charts (default "us")
}

// set applies one key of the [podcast] section.
func (p *PodcastConfig) set(key, val string) error {
	if key != "country" {
		return errUnknownKey
	}
	p.Country = strings.TrimSpace(parseString(val))
	if p.Country != "" && !isCountryCode(p.Country) {
		return errors.New("needs a two-letter country code")
	}
	return nil
}

// PlexConfig holds credentials for a Plex Media Server. ClientID and ServerID
// identify browser-authorized account setups; configs without them retain the
// manual URL-and-token behavior.
// Enable rule: credentials.
type PlexConfig struct {
	URL       string   // e.g. "http://192.168.1.10:32400"
	Token     string   // X-Plex-Token
	ClientID  string   // stable identifier of this cliamp installation
	ServerID  string   // selected Plex Media Server clientIdentifier
	Libraries []string // optional: restrict to these music library names
	// Stations picks and orders the library radio stations in the Plex list
	// by name. Nil shows every station; an empty list shows none.
	Stations []string
}

// IsSet reports whether a manual URL or an account-discovery server is
// configured together with a token.
func (p PlexConfig) IsSet() bool {
	return p.Token != "" && (p.URL != "" || (p.ClientID != "" && p.ServerID != ""))
}

// set applies one key of the [plex] section.
func (p *PlexConfig) set(key, val string) error {
	switch key {
	case "url":
		p.URL = parseString(val)
	case "token":
		p.Token = parseString(val)
	case "client_id":
		p.ClientID = parseString(val)
	case "server_id":
		p.ServerID = parseString(val)
	case "libraries":
		p.Libraries = parseStringSlice(val)
	case "stations":
		p.Stations = parseStringSlice(val)
	default:
		return errUnknownKey
	}
	return nil
}

// JellyfinConfig holds credentials for a Jellyfin server.
// URL is required. Authenticate either with Token, or with User+Password.
// UserID is optional and can be discovered lazily.
// Enable rule: credentials.
type JellyfinConfig struct {
	URL       string // e.g. "https://jellyfin.example.com"
	Token     string // API access token
	User      string // optional username for password-based login
	Password  string // optional password for password-based login
	UserID    string // optional user id to skip discovery via /Users/Me
	StartView string // browser mode at start: "artist_album" (default), "artist", "album" or "playlists"
}

// IsSet reports whether the Jellyfin provider is configured.
func (j JellyfinConfig) IsSet() bool {
	return j.URL != "" && (j.Token != "" || (j.User != "" && j.Password != ""))
}

// set applies one key of the [jellyfin] section.
func (j *JellyfinConfig) set(key, val string) error {
	switch key {
	case "url":
		j.URL = parseString(val)
	case "token":
		j.Token = parseString(val)
	case "user":
		j.User = parseString(val)
	case "password":
		j.Password = parseString(val)
	case "user_id":
		j.UserID = parseString(val)
	case "start_view":
		j.StartView = parseString(val)
		switch j.StartView {
		case "", "playlists", "artist", "album", "artist_album":
		default:
			return errors.New(`needs "playlists", "artist", "album" or "artist_album"`)
		}
	default:
		return errUnknownKey
	}
	return nil
}

// EmbyConfig holds credentials for an Emby server.
// URL is required. Authenticate either with Token, or with User+Password.
// UserID is optional and can be discovered lazily.
// Enable rule: credentials.
type EmbyConfig struct {
	URL      string // e.g. "https://emby.example.com"
	Token    string // API access token
	User     string // optional username for password-based login
	Password string // optional password for password-based login
	UserID   string // optional user id to skip discovery via /Users/Me
}

// IsSet reports whether the Emby provider is configured.
func (e EmbyConfig) IsSet() bool {
	return e.URL != "" && (e.Token != "" || (e.User != "" && e.Password != ""))
}

// set applies one key of the [emby] section.
func (e *EmbyConfig) set(key, val string) error {
	switch key {
	case "url":
		e.URL = parseString(val)
	case "token":
		e.Token = parseString(val)
	case "user":
		e.User = parseString(val)
	case "password":
		e.Password = parseString(val)
	case "user_id":
		e.UserID = parseString(val)
	default:
		return errUnknownKey
	}
	return nil
}

// DownloadsConfig selects the directory for saved audio. Empty uses ~/Music/cliamp.
type DownloadsConfig struct {
	Directory string
}

// set applies one key of the [downloads] section.
func (d *DownloadsConfig) set(key, val string) error {
	if key != "directory" {
		return errUnknownKey
	}
	d.Directory = parseString(val)
	return nil
}

// Config holds user preferences loaded from the config file.
type Config struct {
	Downloads        DownloadsConfig
	Volume           float64     // dB, clamped at runtime to [VolumeMin, +6]
	VolumeMin        float64     // dB floor, range [-90, 0]; default -50
	VisVolumeLinked  bool        // when true, visualizer bar height follows volume; default true
	EQ               [10]float64 // per-band gain in dB, range [-12, +12]
	EQPreset         string      // preset name, or "" for custom
	Repeat           string      // "off", "all", or "one"
	Shuffle          bool
	Mono             bool
	ReplayGain       string                       // loudness normalisation: "off" (default), "track" or "album"
	ReplayGainPreamp float64                      // dB added to ReplayGain adjustments, range [-15, +15]
	Speed            float64                      // playback speed ratio: 0.25–2.0 (default 1.0)
	AutoPlay         bool                         // start playback automatically on launch (radio streams, CLI tracks)
	SeekStepLarge    int                          // seconds for Shift+Left/Right seek jumps
	Provider         string                       // default provider key, a value that --provider accepts (default "cliamp")
	Theme            string                       // theme name, or "" for ANSI default
	Visualizer       string                       // visualizer mode name, or "" for default (Bars)
	VisRows          int                          // visualizer height in rows at the full layout tier, or 0 for the built-in default
	SampleRate       int                          // output sample rate: 22050, 44100, 48000, 96000, 192000
	BufferMs         int                          // speaker buffer in milliseconds (50-5000)
	ResampleQuality  int                          // beep resample quality factor (1–4)
	BitDepth         int                          // PCM bit depth for FFmpeg output: 16 or 32
	Simplified       bool                         // simplified playback view: track summary and time strip
	HideHelpBar      bool                         // hide the key-binding hint bar above the status line
	HideSettingsPane bool                         // close the settings pane beside the playlist
	KeepSearchOpen   bool                         // keep the Ctrl+F results open after q (queue next) or a (append)
	ShowMetadata     bool                         // expand highlighted-track metadata below settings (default false)
	ShowFilenames    bool                         // show local file names in playlist rows instead of tags
	Expanded         bool                         // start with the playlist expanded (the Ctrl+X state)
	AlbumHeaders     string                       // "always" or "never" fixes the album headers, "" follows the automatic rule
	Bidi             string                       // "on" or "off" fixes the right-to-left display support, "" follows the terminal
	PaddingH         int                          // horizontal padding for the UI frame (default 3)
	PaddingV         int                          // vertical padding for the UI frame (default 1)
	AudioDevice      string                       // preferred audio output device name (empty = system default)
	Playlist         string                       // local TOML playlist name to load on startup
	YtdlpPath        string                       // explicit yt-dlp binary path (empty = look up "yt-dlp" on PATH)
	ExpandPlaylist   *bool                        // expand YouTube list= URLs, nil uses the default of true
	InitialDirectory string                       // initial directory for the file browser
	WelcomeTrack     string                       // file or direct audio URL played on the first plain launch only
	LyricsOffsetMs   int                          // lyric timestamp adjustment in ms (-10000..10000), applied to all sources
	Navidrome        NavidromeConfig              // optional Navidrome/Subsonic server credentials
	Spotify          SpotifyConfig                // optional Spotify provider (requires Premium)
	Plex             PlexConfig                   // optional Plex Media Server credentials
	Jellyfin         JellyfinConfig               // optional Jellyfin server credentials
	Emby             EmbyConfig                   // optional Emby server credentials
	Radio            RadioConfig                  // built-in Radio provider settings
	Podcast          PodcastConfig                // built-in podcast directory settings
	Plugins          map[string]map[string]string // per-plugin config from [plugins.*] sections
	LogLevel         string                       // log level: debug, info, warn, error (default "info")
	LowPower         bool                         // reduce CPU by lowering UI cadence and disabling visualization
	Ignored          []IgnoredLine                // the lines of config.toml that Load does not use
	lowPowerSavedVis string                       // visualizer saved when clamp() forces "none" in low_power mode
	lowPowerClamped  bool                         // true when clamp() overwrote Visualizer for low_power mode
}

// defaultConfig returns a Config with sensible defaults.
// SampleRate defaults to 0, which means "auto-detect from the system's default
// output device" (see player.DeviceSampleRate). This ensures USB audio devices
// that require a specific rate (commonly 48 kHz) work out of the box.
func defaultConfig() Config {
	return Config{
		VolumeMin:       -50,
		VisVolumeLinked: true,
		ReplayGain:      "off",
		Repeat:          "off",
		AutoPlay:        false,
		Speed:           1.0,
		SeekStepLarge:   30,
		SampleRate:      0,
		BufferMs:        250,
		ResampleQuality: 4,
		BitDepth:        16,
		PaddingH:        3,
		PaddingV:        1,
		ShowFilenames:   true,
		Spotify:         SpotifyConfig{Bitrate: 320},
		LogLevel:        "info",
	}
}

// IgnoredLine is a line of config.toml that Load does not use. Reason names the
// key and never holds the value, because a value can be a password.
type IgnoredLine struct {
	Line   int
	Reason string
}

func (l IgnoredLine) String() string {
	return fmt.Sprintf("config.toml line %d: %s", l.Line, l.Reason)
}

// IgnoredNotice returns the first of the ignored lines and their count as 1
// line for the user, or "" when Load uses every line.
func (c Config) IgnoredNotice() string {
	switch n := len(c.Ignored); n {
	case 0:
		return ""
	case 1:
		return c.Ignored[0].String()
	default:
		return fmt.Sprintf("config.toml has %d problems. Line %d: %s", n, c.Ignored[0].Line, c.Ignored[0].Reason)
	}
}

// ignore notes that Load does not use the line.
func (c *Config) ignore(line int, reason string) {
	c.Ignored = append(c.Ignored, IgnoredLine{Line: line, Reason: reason})
}

// retiredKeys and retiredSections had a use in older versions of cliamp, which
// wrote them to config.toml. A plugin replaces each of the sections. Load gives
// no message for them.
var (
	retiredKeys     = []string{"compact", "telemetry"}
	retiredSections = []string{
		"audiobookshelf", "bandcamp", "ibroadcast", "lyrion", "mixcloud", "netease",
		"qobuz", "soundcloud", "telegram", "tidal", "yandex", "ytmusic",
	}
)

// setter returns the function that applies a key of section, or nil when cliamp
// does not read the section.
func (c *Config) setter(section string) func(key, val string) error {
	switch section {
	case "":
		return c.setTopLevel
	case "downloads":
		return c.Downloads.set
	case "navidrome":
		return c.Navidrome.set
	case "navidrome.headers":
		return c.Navidrome.setHeader
	case "spotify":
		return c.Spotify.set
	case "plex":
		return c.Plex.set
	case "radio":
		return c.Radio.set
	case "podcast":
		return c.Podcast.set
	case "jellyfin":
		return c.Jellyfin.set
	case "emby":
		return c.Emby.set
	}
	if name, ok := pluginSection(section); ok {
		return func(key, val string) error {
			c.Plugins[name][key] = pluginValue(name, key, val)
			return nil
		}
	}
	return nil
}

// isTopLevel reports whether key belongs above the first section header.
func isTopLevel(key string) bool {
	return !errors.Is(new(Config).setTopLevel(key, ""), errUnknownKey)
}

// unknownKey returns the message for a key that section does not have. It says
// where the key belongs when another place has it.
func unknownKey(section, key, val string) string {
	switch {
	case !plainName(key):
		return "unknown key"
	case isTopLevel(key):
		return "move " + key + " above the first [section]"
	case section != "":
		return "unknown key " + key + " in [" + section + "]"
	}
	// The key can be a dotted key or hold an inline table.
	table := key
	if dot := strings.LastIndexByte(key, '.'); dot > 0 && !strings.HasPrefix(val, "{") {
		table = key[:dot]
	}
	if new(Config).setter(canonicalSection(table)) != nil {
		return "put the keys of " + table + " below a [" + table + "] line"
	}
	return "unknown key " + key
}

// plainName reports whether name can be the name of a key or a section. A
// message holds no other text, because on a broken line it can be a part of a
// password.
func plainName(name string) bool {
	return name != "" && !strings.ContainsFunc(name, func(r rune) bool {
		return r != '_' && r != '-' && r != '.' && (r < '0' || r > '9') && (r|0x20 < 'a' || r|0x20 > 'z')
	})
}

// openValue reports whether the next line can hold a part of val. val is empty,
// or it starts a string or a list that does not end on the line.
func openValue(val string) bool {
	switch {
	case val == "":
		return true
	case val[0] == '[':
		return listEnd(val) < 0
	case val[0] != '"' && val[0] != '\'':
		return false
	}
	if quotes := strings.Repeat(val[:1], 3); strings.HasPrefix(val, quotes) {
		return !strings.Contains(val[3:], quotes)
	}
	return quoteEnd(val) < 0
}

// Load reads the config file from ~/.config/cliamp/config.toml.
// Returns defaults if the file does not exist. Config.Ignored names each line
// that cliamp does not use, except the keys of plugins and of older versions.
func Load() (Config, error) {
	cfg := defaultConfig()

	path, err := Path()
	if err != nil {
		return cfg, nil
	}

	lines, err := readLines(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return cfg, nil
		}
		return cfg, err
	}

	section := "" // current [section] header, empty = top-level
	set := cfg.setter(section)
	inValue := false // the line can hold a part of the value above it
	var legacyExpandPlaylist *bool
	for i := 0; i < len(lines); {
		n := i + 1
		var line string
		line, i = nextLine(lines, i)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// Section header: [navidrome], [plex], [plugins.lastfm], etc.
		if name, ok := sectionHeader(line); ok {
			section, inValue = canonicalSection(name), false
			if section == "spotify" {
				cfg.Spotify.Enabled = true
			}
			// Initialize plugin sub-maps for [plugins] and [plugins.*] sections.
			if name, ok := pluginSection(section); ok {
				if cfg.Plugins == nil {
					cfg.Plugins = make(map[string]map[string]string)
				}
				if _, ok := cfg.Plugins[name]; !ok {
					cfg.Plugins[name] = make(map[string]string)
				}
			}
			set = cfg.setter(section)
			switch {
			case set != nil || slices.Contains(retiredSections, section):
			case strings.HasPrefix(section, "["):
				cfg.ignore(n, "a [section] header has 1 pair of brackets")
			case plainName(section):
				cfg.ignore(n, "unknown section ["+section+"]")
			default:
				cfg.ignore(n, "unknown section")
			}
			continue
		}

		key, val, ok := strings.Cut(line, "=")
		switch {
		case line[0] == '[':
			cfg.ignore(n, "not a [section] header")
			continue
		case !ok || strings.TrimSpace(key) == "":
			if set != nil {
				cfg.ignore(n, "not a key = value line")
			}
			continue
		}
		key = keyName(key)
		val = strings.TrimSpace(val)

		if set == nil {
			switch {
			case section == "ytmusic" && key == "expand_playlist":
				// Read only the direct URL option from legacy YouTube sections.
				if v, ok := parseBool(val); ok {
					legacyExpandPlaylist = &v
				}
			case slices.Contains(retiredSections, section) && isTopLevel(key):
				cfg.ignore(n, unknownKey(section, key, val))
			}
			continue
		}
		err := set(key, val)
		switch {
		case err == nil, section == "" && slices.Contains(retiredKeys, key):
		case !errors.Is(err, errUnknownKey):
			cfg.ignore(n, key+" "+err.Error())
		case inValue:
			cfg.ignore(n, "unknown key")
		default:
			cfg.ignore(n, unknownKey(section, key, val))
		}
		inValue = openValue(val) || inValue && err != nil
	}

	if cfg.ExpandPlaylist == nil {
		cfg.ExpandPlaylist = legacyExpandPlaylist
	}
	cfg.clamp()
	return cfg, nil
}

// LoadRawSection returns the unexpanded key values from section in config.toml.
// Pass "" to read top-level keys before the first section header. Quoted values
// are unquoted without expanding $NAME or ${NAME} environment references, and
// list values are joined with ", ". Missing files or sections return an empty
// map and a nil error.
func LoadRawSection(section string) (map[string]string, error) {
	out := map[string]string{}
	path, err := Path()
	if err != nil {
		return out, nil
	}
	lines, err := readLines(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return out, nil
		}
		return out, err
	}

	target := ""
	if section != "" {
		target = canonicalSection(section)
	}
	current := ""
	for i := 0; i < len(lines); {
		var line string
		line, i = nextLine(lines, i)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if name, ok := sectionHeader(line); ok {
			current = canonicalSection(name)
			continue
		}
		if current != target {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = keyName(key)
		val = strings.TrimSpace(val)
		if key == "" {
			continue
		}
		out[key] = parseRawValue(val)
	}
	return out, nil
}

// byteOrderMark is the UTF-8 mark that an editor can put before the first
// line.
const byteOrderMark = "\ufeff"

// readLines returns the lines of the file at path without the byte order mark.
func readLines(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimPrefix(utf8Text(data), byteOrderMark), "\n"), nil
}

// utf8Text returns the text in data as UTF-8, with its byte order mark. Windows
// PowerShell 5.1 writes a file in UTF-16 for > and Out-File. TOML starts with an
// ASCII character, so a NUL byte beside that character is UTF-16 too. cliamp
// 3.1 and older saved their own lines in UTF-8 below the UTF-16 text.
func utf8Text(data []byte) string {
	var order binary.ByteOrder
	switch {
	case len(data) < 2:
		return string(data)
	case data[0] == 0xff && data[1] == 0xfe, data[0] != 0 && data[1] == 0:
		order = binary.LittleEndian
	case data[0] == 0xfe && data[1] == 0xff, data[0] == 0 && data[1] != 0:
		order = binary.BigEndian
	default:
		return string(data)
	}
	units := make([]uint16, len(data)/2)
	end := 0 // the units up to the last ASCII character in UTF-16
	for i := range units {
		units[i] = order.Uint16(data[2*i:])
		if units[i] < utf8.RuneSelf {
			end = i + 1
		}
	}
	saved := data[2*end:]
	if !utf8.Valid(saved) || !bytes.Contains(saved, []byte(" = ")) {
		end, saved = len(units), nil
	}
	return string(utf16.Decode(units[:end])) + string(saved)
}

// nextLine returns the line at i without the white space around it, and the
// index of the line after it. When a list starts on the line and ends on a
// later one, nextLine returns all of it as one line without the comments in
// the list. A list with no closing bracket stays on the line at i, so it does
// not take the next key or section with it.
func nextLine(lines []string, i int) (line string, next int) {
	line = strings.TrimSpace(lines[i])
	_, val, _ := strings.Cut(line, "=")
	val = strings.TrimSpace(val)
	if line == "" || line[0] == '#' || line[0] == '[' || !strings.HasPrefix(val, "[") {
		return line, i + 1
	}
	open, end, ok := scanList(val, 0)
	if !ok || open == 0 {
		return line, i + 1
	}
	parts := []string{line[:len(line)-len(val)+end]}
	for next = i + 1; next < len(lines); next++ {
		part := strings.TrimSpace(lines[next])
		if open, end, ok = scanList(part, open); !ok {
			break
		}
		if part = strings.TrimSpace(part[:end]); part != "" {
			parts = append(parts, part)
		}
		if open == 0 {
			return strings.Join(parts, " "), next + 1
		}
	}
	return line, i + 1
}

// scanList reads one line of a list that has open brackets before the line.
// open is 0 for the line with the key. scanList returns the open brackets
// after the line, and the length of the line without its comment. The text
// after the last closing bracket stays. ok is false when the line does not
// belong to a list: it holds a key, or a quote that does not close.
//
// A quote inside an unquoted item is text, as in splitItems. So is a # there,
// when it follows the key or when no white space comes before it.
func scanList(line string, open int) (left, end int, ok bool) {
	keyLine := open == 0
	item := false // inside an unquoted item
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == ' ' || c == '\t':
		case c == '#' && (!item || !keyLine && (line[i-1] == ' ' || line[i-1] == '\t')):
			return open, i, true
		case !item && (c == '"' || c == '\''):
			closing := quoteEnd(line[i:])
			if closing < 0 {
				return 0, 0, false
			}
			i += closing
		case c == '=':
			return 0, 0, false
		case c == ',':
			item = false
		case c == '[':
			open++
			item = false
		case c == ']':
			if open--; open == 0 {
				return 0, len(line), true
			}
			item = false
		default:
			item = true
		}
	}
	return open, len(line), true
}

// parseRawValue decodes a single TOML value for display and editing without
// expanding environment variable references.
func parseRawValue(val string) string {
	if val == "" {
		return ""
	}
	switch val[0] {
	case '"', '\'':
		return unquote(val)
	case '[':
		return strings.Join(parseStringSlice(val), ", ")
	default:
		return scalar(val)
	}
}

// sectionHeader returns the name inside a [name] header line, without the
// white space around the name. A # comment may follow the closing bracket.
func sectionHeader(line string) (string, bool) {
	if !strings.HasPrefix(line, "[") {
		return "", false
	}
	if end := strings.IndexByte(line, ']'); end > 0 && afterClose(line[end+1:]) {
		return strings.TrimSpace(line[1:end]), true
	}
	if strings.HasSuffix(line, "]") {
		return strings.TrimSpace(line[1 : len(line)-1]), true
	}
	return "", false
}

// canonicalSection returns the name that Load uses for a section header.
// It lowercases built-in section names and the plugins. prefix, keeps the
// letter case of the plugin name after plugins., and maps yt and youtube to
// ytmusic. A name in quotes is the same name as the one without quotes.
func canonicalSection(name string) string {
	const prefix = "plugins."
	if len(name) >= len(prefix) && strings.EqualFold(name[:len(prefix)], prefix) {
		return prefix + unquote(strings.TrimSpace(name[len(prefix):]))
	}
	name = strings.ToLower(unquote(name))
	switch name {
	case "yt", "youtube":
		return "ytmusic"
	}
	return name
}

// pluginSection returns the plugin name of a [plugins] or [plugins.<name>]
// section. The top-level [plugins] section has the empty name.
func pluginSection(section string) (string, bool) {
	if section == "plugins" {
		return "", true
	}
	return strings.CutPrefix(section, "plugins.")
}

// pluginValue reads a value of the [plugins] section, or of the
// [plugins.<name>] section when plugin is not empty. Plugins get each value
// as a string. cliamp reads five keys itself, so these follow the value
// rules: enabled of a plugin is a bool, and disabled, allowed_binaries,
// allowed_private_addresses and allowed_ipc of [plugins] are lists. Load stores
// the bool as true or false, and a list in square brackets as names that commas
// separate.
func pluginValue(plugin, key, val string) string {
	switch {
	case plugin != "" && key == "enabled":
		if v, ok := parseBool(val); ok {
			return strconv.FormatBool(v)
		}
	case plugin == "" && (key == "disabled" || key == "allowed_binaries" || key == "allowed_private_addresses" || key == "allowed_ipc"):
		if strings.HasPrefix(val, "[") {
			items := parseStringSlice(val)
			if key == "allowed_ipc" {
				// The stored list separates entries with commas, so an item
				// with a comma would split into more allowances.
				items = slices.DeleteFunc(items, func(item string) bool {
					return strings.Contains(item, ",")
				})
			}
			return strings.Join(items, ",")
		}
		if key == "allowed_ipc" && (strings.HasPrefix(val, `"`) || strings.HasPrefix(val, `'`)) {
			v := parseString(val)
			// A quoted value without brackets is 1 item. Drop it if it has
			// a comma, so it cannot split into allowances.
			if strings.Contains(v, ",") {
				return ""
			}
			return v
		}
	}
	return parseString(val)
}

// setTopLevel applies one key before the first section header.
func (c *Config) setTopLevel(key, val string) error {
	switch key {
	case "volume":
		return setFloat(&c.Volume, val)
	case "volume_min":
		return setFloat(&c.VolumeMin, val)
	case "vis_volume_linked":
		return setBool(&c.VisVolumeLinked, val)
	case "repeat":
		return setChoice(&c.Repeat, val, "off", "all", "one")
	case "shuffle":
		return setBool(&c.Shuffle, val)
	case "mono":
		return setBool(&c.Mono, val)
	case "replaygain":
		return setChoice(&c.ReplayGain, val, "off", "track", "album")
	case "replaygain_preamp":
		return setFloat(&c.ReplayGainPreamp, val)
	case "auto_play":
		return setBool(&c.AutoPlay, val)
	case "seek_large_step_sec":
		return setInt(&c.SeekStepLarge, val)
	case "lyrics_offset_ms":
		return setInt(&c.LyricsOffsetMs, val)
	case "eq":
		var ok bool
		if c.EQ, ok = parseEQ(val); !ok {
			return errors.New("needs a list of 10 numbers")
		}
	case "eq_preset":
		c.EQPreset = parseString(val)
	case "theme":
		c.Theme = parseString(val)
	case "provider":
		c.Provider = strings.ToLower(parseString(val))
	case "visualizer":
		c.Visualizer = parseString(val)
	case "vis_rows":
		return setInt(&c.VisRows, val)
	case "sample_rate":
		return setInt(&c.SampleRate, val)
	case "buffer_ms":
		return setInt(&c.BufferMs, val)
	case "resample_quality":
		return setInt(&c.ResampleQuality, val)
	case "bit_depth":
		return setInt(&c.BitDepth, val)
	case "speed":
		if err := setFloat(&c.Speed, val); err != nil {
			return err
		}
		// clamp puts such a speed back to 1.
		if c.Speed < 0.25 || c.Speed > 2.0 {
			return errors.New("needs a number from 0.25 to 2.0")
		}
	case "simplified":
		return setBool(&c.Simplified, val)
	case "hide_help_bar":
		return setBool(&c.HideHelpBar, val)
	case "hide_settings_pane":
		return setBool(&c.HideSettingsPane, val)
	case "keep_search_open":
		return setBool(&c.KeepSearchOpen, val)
	case "show_metadata":
		return setBool(&c.ShowMetadata, val)
	case "playlist_filenames":
		return setBool(&c.ShowFilenames, val)
	case "expanded":
		return setBool(&c.Expanded, val)
	case "album_headers":
		err := setChoice(&c.AlbumHeaders, val, "auto", "always", "never")
		if err != nil || c.AlbumHeaders == "auto" {
			c.AlbumHeaders = ""
		}
		return err
	case "bidi":
		err := setChoice(&c.Bidi, val, "auto", "on", "off")
		if err != nil || c.Bidi == "auto" {
			c.Bidi = ""
		}
		return err
	case "audio_device":
		c.AudioDevice = audioDevice(parseString(val))
	case "initial_directory":
		c.InitialDirectory = parseString(val)
	case "welcome_track":
		c.WelcomeTrack = parseString(val)
	case "ytdlp_path":
		c.YtdlpPath = parseString(val)
	case "expand_playlist":
		v, ok := parseBool(val)
		if !ok {
			return errNeedsBool
		}
		c.ExpandPlaylist = &v
	case "padding_horizontal":
		return setInt(&c.PaddingH, val)
	case "padding_vertical":
		return setInt(&c.PaddingV, val)
	case "log_level":
		return setChoice(&c.LogLevel, val, "debug", "info", "warn", "warning", "error")
	case "low_power":
		return setBool(&c.LowPower, val)
	default:
		return errUnknownKey
	}
	return nil
}

// validConfigKey reports whether key is valid as a TOML key name.
func validConfigKey(key string) bool {
	return strings.TrimSpace(key) != "" && !strings.ContainsAny(key, "\r\n=#[")
}

// validConfigSection reports whether section is valid as a TOML table header.
func validConfigSection(section string) bool {
	return strings.TrimSpace(section) != "" && !strings.ContainsAny(section, "\r\n[]")
}

// save updates only the value of the given key in the existing config file,
// preserving all other content, comments, and formatting. The comment after
// the value stays too. If the key doesn't exist, it is appended. If no config
// file exists, one is created with just that key. The file always ends with a
// newline. value is the TOML text of the value.
// The typed savers SaveString, SaveBool, SaveFloat and SaveFloats format it.
func save(key, value string) error {
	if !validConfigKey(key) {
		return fmt.Errorf("save %q: invalid config key", key)
	}
	if strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf("save %s: value holds a line break", key)
	}
	return update(func(data string) string { return editTopLevel(data, key, value) })
}

// saveMu serializes the config saves of this process. The lock file in
// update serializes them across cliamp processes.
var saveMu sync.Mutex

// update reads config.toml, passes its text to edit and writes the result as
// UTF-8. A missing file reads as empty text. A lock file next to config.toml
// covers the read, the edit and the write, so a save from another cliamp
// process, such as cliamp setup next to the TUI, cannot get lost in between.
func update(edit func(data string) string) error {
	path, err := Path()
	if err != nil {
		return fmt.Errorf("resolve config path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	saveMu.Lock()
	defer saveMu.Unlock()
	unlock, err := fileutil.LockFile(path + ".lock")
	if err != nil {
		return err
	}
	defer func() { _ = unlock() }()

	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read config: %w", err)
	}
	text, marked := strings.CutPrefix(utf8Text(data), byteOrderMark)
	text = edit(text)
	if marked {
		text = byteOrderMark + text
	}
	if err := fileutil.WriteFileAtomic(path, []byte(text), 0o600); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}

// editTopLevel returns data with value written to the top-level key. save
// describes the rules.
func editTopLevel(data, key, value string) string {
	line := key + " = " + value
	// Scan existing lines and replace the matching key in-place,
	// but only in the top-level scope (before any [section] header).
	// Load uses the last line of a duplicate key, so replace every line.
	lines := strings.Split(data, "\n")
	found := false
	lastKey, header := -1, -1 // indexes of the last line of a top-level key and the first header
	for i, next := 0, 0; i < len(lines); i = next {
		var trimmed string
		trimmed, next = nextLine(lines, i)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		// Stop searching once we hit a section header — the key
		// belongs in the top-level scope only.
		if _, ok := sectionHeader(trimmed); ok {
			header = i
			break
		}
		k, old, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		if keyName(k) == key {
			lines[i] = replaceValue(lines[i], value) + commentAfter(old, value)
			lines = slices.Delete(lines, i+1, next) // the other lines of a list
			next = i + 1
			found = true
		}
		lastKey = next - 1
	}
	switch {
	case found:
	case header >= 0 && lastKey >= 0:
		// Keep top-level keys together.
		lines = slices.Insert(lines, lastKey+1, line)
	case header >= 0:
		// The comment and blank lines above the first header describe the
		// section, so the key goes above them.
		at := header
		for at > 0 {
			if t := strings.TrimSpace(lines[at-1]); t != "" && !strings.HasPrefix(t, "#") {
				break
			}
			at--
		}
		lines = slices.Insert(lines, at, line)
	default:
		// A final newline leaves an empty last element. The key goes
		// before it, so it does not land after a blank line.
		end := len(lines)
		if lines[end-1] == "" {
			end--
		}
		lines = slices.Insert(lines, end, line)
	}
	if lines[len(lines)-1] != "" {
		lines = append(lines, "") // end the file with one newline
	}
	return strings.Join(lines, "\n")
}

// replaceValue returns the key line l with value after the =. It keeps the key
// and its alignment.
func replaceValue(l, value string) string {
	before, _, _ := strings.Cut(l, "=")
	if !strings.HasSuffix(before, " ") && !strings.HasSuffix(before, "\t") {
		before += " "
	}
	return before + "= " + value
}

// commentAfter returns the # comment in old, with the white space before it.
// old is the text after the = of a key line, and value replaces its value. An
// unquoted value has a comment only when value is a number or a bool, because
// Load reads a # in an unquoted string as text.
func commentAfter(old, value string) string {
	old = strings.TrimSpace(old)
	if old == "" {
		return ""
	}
	end := -1 // index of the last byte of the value in old
	switch old[0] {
	case '"', '\'':
		end = quoteEnd(old)
	case '[':
		end = listEnd(old)
	default:
		if value != "" && !strings.ContainsAny(value[:1], `"'[`) {
			end = len(scalar(old)) - 1
		}
	}
	rest := old[end+1:]
	switch {
	case end < 0 || rest == "" || !afterClose(rest):
		return ""
	case rest[0] == '#':
		return " " + rest
	}
	return rest
}

// SaveNavidromeSort persists the given album browse sort type to the
// [navidrome] section of the config file. It rewrites the browse_sort key
// in-place, or appends it after the [navidrome] section if not present.
// If no [navidrome] section exists, one is appended along with the key.
func SaveNavidromeSort(sortType string) error {
	return SaveSection("navidrome", []KeyValue{{"browse_sort", QuoteString(sortType)}}, nil)
}

// SaveRadioCountry persists the listener's home country in the [radio] section
// so the choice survives a restart. Pass "" to record that detection should be
// turned off.
func SaveRadioCountry(code string) error {
	if code == "" {
		code = "none"
	}
	return SaveSection("radio", []KeyValue{{"country", QuoteString(code)}}, nil)
}

// KeyValue is one key line for SaveSection. Value is the TOML text of the
// value, such as QuoteString(s), a number, a bool or a list.
type KeyValue struct {
	Key, Value string
}

// SaveSection writes kv into the [section] block of the config file and
// keeps every other line. It replaces a key in place and adds a missing key
// after the last key of the section. It removes each key in owned that kv
// does not hold, and it keeps all other keys and all comments. Headers match
// the way Load reads them, so section "ytmusic" also edits [youtube] or [yt].
// A missing section is added at the end, and a missing file is created.
func SaveSection(section string, kv []KeyValue, owned []string) error {
	if !validConfigSection(section) {
		return fmt.Errorf("save [%q]: invalid section name", section)
	}
	for _, e := range kv {
		if !validConfigKey(e.Key) {
			return fmt.Errorf("save [%s] %q: invalid config key", section, e.Key)
		}
		if strings.ContainsAny(e.Value, "\r\n") {
			return fmt.Errorf("save [%s] %s: value holds a line break", section, e.Key)
		}
	}
	return update(func(data string) string { return editSection(data, section, kv, owned) })
}

// editSection returns data with kv written into [section]. SaveSection
// describes the rules.
func editSection(data, section string, kv []KeyValue, owned []string) string {
	values := make(map[string]string, len(kv))
	for _, e := range kv {
		values[e.Key] = e.Value
	}
	written := make(map[string]bool, len(kv))
	target := canonicalSection(section)

	var lines []string
	if data != "" {
		lines = strings.Split(data, "\n")
	}
	out := make([]string, 0, len(lines)+len(kv)+3)
	inSection := false
	block := 0     // matching blocks seen so far
	insertAt := -1 // missing keys go before out[insertAt]
	for i, next := 0, 0; i < len(lines); i = next {
		var trimmed string
		trimmed, next = nextLine(lines, i)
		if name, ok := sectionHeader(trimmed); ok {
			inSection = canonicalSection(name) == target
			out = append(out, lines[i])
			if inSection {
				block++
				if block == 1 {
					insertAt = len(out)
				}
			}
			continue
		}
		if inSection && !strings.HasPrefix(trimmed, "#") {
			if before, _, ok := strings.Cut(lines[i], "="); ok {
				key := keyName(before)
				if v, ok := values[key]; ok {
					out = append(out, replaceValue(lines[i], v))
					written[key] = true
				} else if slices.Contains(owned, key) {
					continue
				} else {
					out = append(out, lines[i:next]...)
				}
				if block == 1 {
					insertAt = len(out)
				}
				continue
			}
		}
		out = append(out, lines[i:next]...)
	}

	var missing []string
	for _, e := range kv {
		if !written[e.Key] {
			written[e.Key] = true
			missing = append(missing, e.Key+" = "+values[e.Key])
		}
	}
	switch {
	case len(missing) == 0:
	case insertAt >= 0:
		out = slices.Insert(out, insertAt, missing...)
	default:
		for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
			out = out[:len(out)-1]
		}
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, "["+section+"]")
		out = append(out, missing...)
		out = append(out, "")
	}
	return strings.Join(out, "\n")
}

// PlayerConfig is the subset of player controls needed to apply config.
type PlayerConfig interface {
	SetVolumeMin(db float64)
	SetVolume(db float64)
	SetSpeed(ratio float64)
	SetEQBand(band int, dB float64)
	ToggleMono()
}

// PlaylistConfig is the subset of playlist controls needed to apply config.
type PlaylistConfig interface {
	CycleRepeat()
	ToggleShuffle()
}

// ApplyPlayer applies audio-engine settings from the config.
func (c Config) ApplyPlayer(p PlayerConfig) {
	p.SetVolumeMin(c.VolumeMin)
	p.SetVolume(c.Volume)
	if c.Speed != 0 && c.Speed != 1.0 {
		p.SetSpeed(c.Speed)
	}
	if c.EQPreset == "" || c.EQPreset == "Custom" {
		for i, gain := range c.EQ {
			p.SetEQBand(i, gain)
		}
	}
	if c.Mono {
		p.ToggleMono()
	}
}

// ApplyPlaylist applies playlist-state settings from the config.
func (c Config) ApplyPlaylist(pl PlaylistConfig) {
	switch c.Repeat {
	case "all":
		pl.CycleRepeat() // off -> all
	case "one":
		pl.CycleRepeat() // off -> all
		pl.CycleRepeat() // all -> one
	}
	if c.Shuffle {
		pl.ToggleShuffle()
	}
}

// SeekStepLargeDuration returns the configured Shift+Left/Right seek jump.
func (c Config) SeekStepLargeDuration() time.Duration {
	return time.Duration(c.SeekStepLarge) * time.Second
}

// clamp constrains all Config fields to their valid ranges.
func (c *Config) clamp() {
	if math.IsNaN(c.VolumeMin) || math.IsInf(c.VolumeMin, 0) {
		c.VolumeMin = -50
	}
	c.VolumeMin = max(min(c.VolumeMin, 0), -90)
	if math.IsNaN(c.Volume) || math.IsInf(c.Volume, 0) {
		c.Volume = 0
	}
	c.Volume = max(min(c.Volume, 6), c.VolumeMin)
	if math.IsNaN(c.Speed) || math.IsInf(c.Speed, 0) || c.Speed < 0.25 || c.Speed > 2.0 {
		c.Speed = 1.0
	}
	c.SeekStepLarge = max(min(c.SeekStepLarge, 600), 6)
	c.LyricsOffsetMs = max(min(c.LyricsOffsetMs, 10000), -10000)
	c.ReplayGainPreamp = max(min(c.ReplayGainPreamp, 15), -15)
	c.SampleRate = clampSampleRate(c.SampleRate)
	c.BufferMs = max(min(c.BufferMs, 5000), 50)
	c.ResampleQuality = max(min(c.ResampleQuality, 4), 1)
	c.BitDepth = clampBitDepth(c.BitDepth)
	c.Spotify.Bitrate = clampSpotifyBitrate(c.Spotify.Bitrate)
	c.PaddingH = max(min(c.PaddingH, 10), 0)
	c.PaddingV = max(min(c.PaddingV, 5), 0)
	if c.VisRows != 0 {
		c.VisRows = max(min(c.VisRows, maxVisRows), 1)
	}
	if c.LowPower {
		if !c.lowPowerClamped {
			c.lowPowerSavedVis = c.Visualizer
			c.lowPowerClamped = true
		}
		c.Visualizer = "none"
	}
}

// nearestAllowed returns the value in allowed closest to v.
// allowed must be non-empty.
func nearestAllowed(v int, allowed []int) int {
	best := allowed[0]
	bestDist := abs(v - best)
	for _, a := range allowed[1:] {
		if d := abs(v - a); d < bestDist {
			best = a
			bestDist = d
		}
	}
	return best
}

// clampSampleRate returns the nearest valid sample rate from the allowed set.
// A value of 0 is preserved as-is to signal "auto-detect" to the player.
func clampSampleRate(v int) int {
	if v == 0 {
		return 0 // auto-detect
	}
	return nearestAllowed(v, []int{22050, 44100, 48000, 96000, 192000})
}

// clampBitDepth returns the nearest valid bit depth (16 or 32).
func clampBitDepth(v int) int {
	if v >= 24 {
		return 32
	}
	return 16
}

func clampSpotifyBitrate(v int) int {
	if v <= 0 {
		return 320
	}
	return nearestAllowed(v, []int{96, 160, 320})
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// listItems returns the items of a list value without the square brackets
// and without a # comment after the closing bracket. The list ends at the
// first ] outside quotes. A value that does not start with [ is returned
// unchanged.
func listItems(val string) string {
	if !strings.HasPrefix(val, "[") {
		return val
	}
	if end := listEnd(val); end > 0 && afterClose(val[end+1:]) {
		return val[1:end]
	}
	return strings.Trim(val, "[]")
}

// listEnd returns the index of the first ] outside quotes in val, or -1. A
// backslash inside double quotes hides the next byte, as in unquote.
func listEnd(val string) int {
	var quote byte
	for i := 1; i < len(val); i++ {
		c := val[i]
		switch {
		case quote == '"' && c == '\\':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == ']':
			return i
		}
	}
	return -1
}

// splitItems splits the items of a list on each comma outside quotes. An
// item that starts with a quote ends its quoted text at the matching quote.
// A quote inside an unquoted item is text, as in Jazz's. A backslash inside
// double quotes hides the next byte, as in unquote.
func splitItems(items string) []string {
	var parts []string
	start, atStart := 0, true
	for i := 0; i < len(items); i++ {
		switch c := items[i]; {
		case c == ',':
			parts = append(parts, items[start:i])
			start, atStart = i+1, true
		case c == ' ' || c == '\t':
		case atStart && (c == '"' || c == '\''):
			for i++; i < len(items) && items[i] != c; i++ {
				if c == '"' && items[i] == '\\' {
					i++
				}
			}
			atStart = false
		default:
			atStart = false
		}
	}
	return append(parts, items[start:])
}

// parseStringSlice parses a comma-separated list of strings, optionally
// wrapped in square brackets (e.g. `["Music", "Jazz"]` or `Music, Jazz`).
// Each element is trimmed and unquoted like a single string value.
func parseStringSlice(val string) []string {
	val = listItems(val)
	parts := splitItems(val)
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		p = unquote(strings.TrimSpace(p))
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

// parseEQ parses a TOML-style array like [0, 1.5, -2, ...] into 10 bands. A
// missing band is 0. ok is false when the list holds other text or more than
// 10 bands. The numbers among the first 10 bands count then too.
func parseEQ(val string) (bands [10]float64, ok bool) {
	parts := strings.Split(listItems(val), ",")
	// An empty list has no band, and the last band can end with a comma.
	if last := len(parts) - 1; strings.TrimSpace(parts[last]) == "" {
		parts = parts[:last]
	}
	ok = len(parts) <= len(bands)
	for i, p := range parts[:min(len(parts), len(bands))] {
		// parseFloat drops a comment after the last band of a list without
		// brackets, and it skips a NaN or infinite band.
		v, isNumber := parseFloat(strings.TrimSpace(p))
		if !isNumber {
			ok = false
			continue
		}
		bands[i] = max(min(v, 12), -12)
	}
	return bands, ok
}
