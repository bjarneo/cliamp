package config

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// ignoredReasons returns the messages of Load for data without the file name.
func ignoredReasons(t *testing.T, data string) []string {
	t.Helper()
	var got []string
	for _, line := range loadConfigText(t, data).Ignored {
		got = append(got, strings.TrimPrefix(line.String(), "config.toml "))
	}
	return got
}

// Load names each line that it does not use, and keeps the default of the key.
func TestIgnoredLines(t *testing.T) {
	tests := []struct {
		name string
		data string
		want []string
	}{
		{"no file problem", "volume = -6\n\n# shufle = true\nshuffle = true\n", nil},
		{"unknown key", "volume = -6\n\n# note\nshufle = true\n", []string{"line 4: unknown key shufle"}},
		{"no number", "volume = loud\nspeed = \"1.5\"\nbuffer_ms = 1.5\nvis_rows = nan\n", []string{
			"line 1: volume needs a number without quotes",
			"line 2: speed needs a number without quotes",
			"line 3: buffer_ms needs a whole number without quotes",
			"line 4: vis_rows needs a whole number without quotes",
		}},
		{"numbers that the player limits", "volume = 99\nbuffer_ms = 1\nsample_rate = 1\n[spotify]\nbitrate = 1\n", nil},
		{"speed out of range", "speed = 3\n", []string{"line 1: speed needs a number from 0.25 to 2.0"}},
		{"no bool", "shuffle = yes\nmono =\nexpand_playlist = \"true\"\n", []string{
			"line 1: shuffle needs true or false without quotes",
			"line 2: mono needs true or false without quotes",
			"line 3: expand_playlist needs true or false without quotes",
		}},
		{"unknown choice", "repeat = \"Al\"\nreplaygain = loud\nalbum_headers = no\nlog_level = \"trace\"\nbidi = true\n", []string{
			`line 1: repeat needs "off", "all" or "one"`,
			`line 2: replaygain needs "off", "track" or "album"`,
			`line 3: album_headers needs "auto", "always" or "never"`,
			`line 4: log_level needs "debug", "info", "warn", "warning" or "error"`,
			`line 5: bidi needs "auto", "on" or "off"`,
		}},
		{"choices", "repeat = \"All\"\nreplaygain = \"\"\nalbum_headers = \"auto\"\nbidi = \"Auto\"\nlog_level = warning\n", nil},
		{"eq", "eq = [1, 2, 3]\neq = [1, x]\n", []string{"line 2: eq needs a list of 10 numbers"}},
		{"unknown sections", "[playback]\nvolume = -6\nshuffle = true\n\n[navidrom] # server\nurl = \"http://x\"\n[spotfy]\n", []string{
			"line 1: unknown section [playback]",
			"line 5: unknown section [navidrom]",
			"line 7: unknown section [spotfy]",
		}},
		{"keys of the sections", `[navidrome]
host = "http://x"
scrobble = off
start_view = "artists"
[spotify]
enabled = 2
backend = "connect"
soloist_quality = "best"
soloist_capture = maybe
bitrate = high
premium = true
[plex]
host = "x"
[jellyfin]
host = "x"
[emby]
host = "x"
[radio]
country = "Norway"
region = "Oslo"
[podcast]
country = "nor"
region = "Oslo"
[downloads]
folder = "x"
`, []string{
			"line 2: unknown key host in [navidrome]",
			"line 3: scrobble needs true or false without quotes",
			`line 4: start_view needs "playlists", "artist", "album" or "artist_album"`,
			"line 6: enabled needs true or false without quotes",
			`line 7: backend needs "librespot" or "soloist"`,
			`line 8: soloist_quality needs "normal", "high", "very_high" or "lossless"`,
			"line 9: soloist_capture needs true or false without quotes",
			"line 10: bitrate needs a whole number without quotes",
			"line 11: unknown key premium in [spotify]",
			"line 13: unknown key host in [plex]",
			"line 15: unknown key host in [jellyfin]",
			"line 17: unknown key host in [emby]",
			`line 19: country needs a two-letter country code or "none"`,
			"line 20: unknown key region in [radio]",
			"line 22: country needs a two-letter country code",
			"line 23: unknown key region in [podcast]",
			"line 25: unknown key folder in [downloads]",
		}},
		{"countries", "[radio]\ncountry = \"None\"\n[podcast]\ncountry = \"NO\"\n", nil},
		{"top-level key in a section", "[downloads]\ndirectory = \"\"\n\ntheme = \"nord\"\n[ytmusic]\nvolume = -6\n", []string{
			"line 4: move theme above the first [section]",
			"line 6: move volume above the first [section]",
		}},
		{"dotted keys and inline tables", "navidrome.url = \"x\"\nplex = { url = \"x\" }\nplugins.hello.prefix = 1\nplugins.hello = { a = 1 }\nfoo.bar = 1\n", []string{
			"line 1: put the keys of navidrome below a [navidrome] line",
			"line 2: put the keys of plex below a [plex] line",
			"line 3: put the keys of plugins.hello below a [plugins.hello] line",
			"line 4: put the keys of plugins.hello below a [plugins.hello] line",
			"line 5: unknown key foo.bar",
		}},
		{"broken lines", "volume -6\n= 5\n[navidrome\nurl = \"x\"\n[jellyfin] url = \"x\"\n[[plex]]\ntoken = \"x\"\n", []string{
			"line 1: not a key = value line",
			"line 2: not a key = value line",
			"line 3: not a [section] header",
			"line 4: unknown key url",
			"line 5: not a [section] header",
			"line 6: a [section] header has 1 pair of brackets",
		}},
		{"lines after a list", "eq = [\n  1,\n  2,\n]\nshufle = true\n", []string{"line 5: unknown key shufle"}},
		{"line ends of Windows", "volume = -6\r\nshufle = true\r\n[navidrom]\r\n", []string{
			"line 2: unknown key shufle",
			"line 3: unknown section [navidrom]",
		}},
		{"plugins", "[plugins]\ndisabled = [\"x\"]\nother = 1\n[plugins.hello]\nenabled = perhaps\nprefix = \"Playing\"\n\"any key\" = 1\n", nil},
		{"request headers", "[navidrome.headers]\nX-Anything = \"1\"\n\"\" = \"x\"\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ignoredReasons(t, tt.data); !slices.Equal(got, tt.want) {
				t.Errorf("ignored lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

// A broken line can hold a part of a password before its =. No message shows
// it, and no message shows a value.
func TestIgnoredLinesHoldNoSecret(t *testing.T) {
	t.Setenv("CLIAMP_TEST_SECRET", "hunter2")
	for _, data := range []string{
		"volume = \"hunter2\"\nrepeat = \"hunter2\"\nshuffle = hunter2\neq = [hunter2]\nbuffer_ms = hunter2\nspeed = hunter2\n",
		"repeat = $CLIAMP_TEST_SECRET\nlog_level = \"${CLIAMP_TEST_SECRET}\"\n",
		"pasword = \"hunter2\"\n[navidrome]\npasword = \"hunter2\"\nstart_view = \"hunter2\"\n",
		"[spotify]\nbackend = \"hunter2\"\nbitrate = hunter2\nenabled = hunter2\n[radio]\ncountry = \"hunter2\"\n[podcast]\ncountry = \"hunter2\"\n",
		"[plex]\ntoken hunter2=x\ntoken: hunter2=x\ntoken:hunter2=x\n\"token\": \"hunter2=x\"\n",
		"[jellyfin]\npassword = \"abc\nhunter2=\"\n",
		"[plex]\ntoken =\nhunter2==\n",
		"[plex]\nlibraries = [\n\"hunter2=\"\nhunter2=\n",
		"[jellyfin]\npassword = \"\"\"\nabc=\nhunter2=\n\"\"\"\n",
		"[jellyfin]\npassword = '''abc\nhunter2 = x'''\n",
		"[my hunter2 section]\n[\"hunter2 x\"]\n",
	} {
		reasons := ignoredReasons(t, data)
		if len(reasons) == 0 {
			t.Errorf("no message for %q", data)
		}
		for _, reason := range reasons {
			if strings.Contains(reason, "hunter2") {
				t.Errorf("the message for %q shows the secret: %s", data, reason)
			}
		}
	}
}

// Older versions wrote these keys and sections. An upgrade gives no message for
// them.
func TestIgnoredLinesOfOlderVersions(t *testing.T) {
	data := "compact = true\ntelemetry = false\n"
	for _, section := range []string{
		"audiobookshelf", "bandcamp", "ibroadcast", "lyrion", "mixcloud", "netease",
		"qobuz", "soundcloud", "telegram", "tidal", "yandex", "ytmusic", "youtube", "yt",
	} {
		data += "\n[" + section + `]
enabled = true
url = "http://x"
user = "alice"
password = "secret"
token = "secret"
client_id = "id"
client_secret = "secret"
cookies_from = "firefox"
quality = 27
browse_sort = "newest"
`
	}
	data += "\n[ytmusic]\nexpand_playlist = maybe\n"
	if got := ignoredReasons(t, data); got != nil {
		t.Errorf("messages for an old config:\n%s", strings.Join(got, "\n"))
	}
}

func TestIgnoredNotice(t *testing.T) {
	for _, tt := range []struct{ name, data, want string }{
		{"no problem", "volume = -6\n", ""},
		{"one", "volume = -6\nshufle = true\n", "config.toml line 2: unknown key shufle"},
		{"more", "volume = loud\nshufle = true\n[playback]\n", "config.toml has 3 problems. Line 1: volume needs a number without quotes"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := loadConfigText(t, tt.data).IgnoredNotice(); got != tt.want {
				t.Errorf("notice = %q, want %q", got, tt.want)
			}
		})
	}
}

// tomlBlock matches a TOML example in a Markdown file.
var tomlBlock = regexp.MustCompile("(?ms)^[ \t]*```toml\n(.*?)^[ \t]*```")

// Each config.toml example of the docs loads without a message. An example for
// another file has a [[table]] or one of the texts in otherFiles.
func TestDocsExamplesLoad(t *testing.T) {
	otherFiles := []string{
		"[[",
		`bg = "#002b36"`, // a theme
		"[myservice]",    // the provider that provider-development.md adds
	}
	files, err := filepath.Glob(filepath.Join("..", "docs", "*.md"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no docs: %v", err)
	}
	blocks := 0
	for _, file := range append(files, filepath.Join("..", "README.md")) {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, block := range tomlBlock.FindAllStringSubmatch(strings.ReplaceAll(string(data), "\r\n", "\n"), -1) {
			if slices.ContainsFunc(otherFiles, func(s string) bool { return strings.Contains(block[1], s) }) {
				continue
			}
			blocks++
			if got := ignoredReasons(t, block[1]); got != nil {
				t.Errorf("%s has an example with problems:\n%s\n%s", file, strings.Join(got, "\n"), block[1])
			}
		}
	}
	if blocks < 30 {
		t.Errorf("found %d examples, want at least 30", blocks)
	}
}
