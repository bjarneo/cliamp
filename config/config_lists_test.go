package config

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

// A list can go on over the next lines, with a comment on each line. The
// keys and sections after it load as before.
func TestLoadListOverManyLines(t *testing.T) {
	type lists struct {
		EQ                 [10]float64
		Libraries          []string
		Disabled, Binaries string
		Theme, URL         string
	}
	eq := [10]float64{6, 5, 4, 3, 2, 0, 0, 0, 0, 1}
	for _, tt := range []struct {
		name string
		data string
		want lists
	}{
		{
			name: "one item on each line",
			data: "eq = [\n  6,\n  5,\n  4,\n  3,\n  2,\n  0,\n  0,\n  0,\n  0,\n  1,\n]\ntheme = \"nord\"\n",
			want: lists{EQ: eq, Theme: "nord"},
		},
		{
			name: "items on the key line and next to the bracket",
			data: "eq = [6, 5, 4, 3, 2,\n      0, 0, 0, 0, 1]\ntheme = \"nord\"\n",
			want: lists{EQ: eq, Theme: "nord"},
		},
		{
			name: "comments",
			data: "eq = [ # my [curve] = \"loud\n  6, 5, 4, 3, 2, # bass]\n\n  # treble = 1\n  0, 0, 0, 0, 1  # last\n] # end\ntheme = \"nord\" # x\n",
			want: lists{EQ: eq, Theme: "nord"},
		},
		{
			name: "CRLF line ends",
			data: "eq = [\r\n  6, 5, 4, 3, 2,\r\n  0, 0, 0, 0, 1\r\n]\r\ntheme = \"nord\"\r\n",
			want: lists{EQ: eq, Theme: "nord"},
		},
		{
			name: "text in quotes",
			data: "[plex]\nlibraries = [\n  \"Rock, Pop\", # a\n  'a ] # = [b',\n  \"say \\\"hi\\\"\"\n]\nurl = \"http://plex\"\n",
			want: lists{Libraries: []string{"Rock, Pop", "a ] # = [b", `say "hi"`}, URL: "http://plex"},
		},
		{
			name: "plugin lists",
			data: "[plugins]\ndisabled = [\n  \"one\",\n  \"two\"\n]\nallowed_binaries = [\"date\",\n  \"notify-send\"]\n[plex]\nurl = \"http://plex\"\n",
			want: lists{Disabled: "one,two", Binaries: "date,notify-send", URL: "http://plex"},
		},
		{
			name: "no closing bracket before a key",
			data: "[plex]\nlibraries = [\"Music\", \"Jazz\"\nurl = \"http://plex\"\n",
			want: lists{Libraries: []string{"Music", "Jazz"}, URL: "http://plex"},
		},
		{
			name: "no closing bracket before a section",
			data: "eq = [6, 5, 4, 3, 2, 0, 0, 0, 0, 1\n\n[plex]\nurl = \"http://plex\"\nlibraries = [\"Music\"]\n",
			want: lists{EQ: eq, Libraries: []string{"Music"}, URL: "http://plex"},
		},
		{
			name: "no closing bracket at the end of the file",
			data: "[plugins]\ndisabled = [\"one\", \"two\"\n# end\n[plex]\n",
			want: lists{Disabled: "one,two"},
		},
		{
			name: "no closing quote",
			data: "[plex]\nlibraries = [\n  \"Music,\n  \"Jazz\"\n]\nurl = \"http://plex\"\n",
			want: lists{Libraries: []string{}, URL: "http://plex"},
		},
		{
			name: "number sign in an unquoted item",
			data: "[plex]\nlibraries = [Music #1, Jazz]\nurl = \"http://plex\"\n",
			want: lists{Libraries: []string{"Music #1", "Jazz"}, URL: "http://plex"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := loadConfigText(t, tt.data)
			got := lists{
				EQ: cfg.EQ, Libraries: cfg.Plex.Libraries,
				Disabled: cfg.Plugins[""]["disabled"], Binaries: cfg.Plugins[""]["allowed_binaries"],
				Theme: cfg.Theme, URL: cfg.Plex.URL,
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Load of %q\n got %+v\nwant %+v", tt.data, got, tt.want)
			}
		})
	}
}

// A plugin gets the text of its own list. The last line of a list in a list
// looks like a section header, and it must not end the section.
func TestLoadPluginListInAList(t *testing.T) {
	cfg := loadConfigText(t, "[plugins.grid]\nrows = [\n  [1, 2], # one\n  [3, 4]# two = 2\n]\nenabled = false\n")
	want := map[string]string{"rows": "[ [1, 2], [3, 4] ]", "enabled": "false"}
	if got := cfg.Plugins["grid"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("plugin config = %q, want %q", got, want)
	}
}

// listLine matches a key with a list on one line.
var listLine = regexp.MustCompile(`(?m)^([a-z_]+ *= *)\[(.*)\]$`)

// spreadLists puts each item of each list on its own line with a comment.
func spreadLists(data string) string {
	return listLine.ReplaceAllStringFunc(data, func(line string) string {
		m := listLine.FindStringSubmatch(line)
		var b strings.Builder
		b.WriteString(m[1] + "[ # a list\n")
		for _, item := range splitItems(m[2]) {
			b.WriteString("  " + strings.TrimSpace(item) + ", # an item\n")
		}
		return b.String() + "]"
	})
}

// Each list of config.toml.example and of the golden sections loads the same
// on one line and on many lines, also for the setup wizard.
func TestListsLoadTheSameOnManyLines(t *testing.T) {
	example := uncommentExample(readExampleConfig(t))
	for name, data := range map[string]string{"example": example, "golden sections": goldenSections} {
		t.Run(name, func(t *testing.T) {
			load := func(data string) (Config, map[string]map[string]string) {
				cfg := loadConfigText(t, data)
				raw := map[string]map[string]string{}
				for _, section := range []string{"", "plex", "plugins", "navidrome", "radio"} {
					values, err := LoadRawSection(section)
					if err != nil {
						t.Fatal(err)
					}
					raw[section] = values
				}
				return cfg, raw
			}
			spread := spreadLists(data)
			if spread == data {
				t.Fatal("found no list")
			}
			wantConfig, wantRaw := load(data)
			gotConfig, gotRaw := load(spread)
			if !reflect.DeepEqual(gotConfig, wantConfig) {
				t.Errorf("Load\n got %+v\nwant %+v", gotConfig, wantConfig)
			}
			if !reflect.DeepEqual(gotRaw, wantRaw) {
				t.Errorf("LoadRawSection\n got %q\nwant %q", gotRaw, wantRaw)
			}
		})
	}
}

// A save replaces or removes a list with all its lines, and it never puts a
// key between them.
func TestSaveWithListsOverManyLines(t *testing.T) {
	const plex = "[plex]\nlibraries = [\n  \"Music\",\n  # \"Jazz\",\n]\nurl = \"http://plex\"\nstations = [\"One\",\n  \"Two\"]\n"
	saveTop := func(key, value string) func() error {
		return func() error { return save(key, value) }
	}
	for _, tt := range []struct {
		name string
		data string
		save func() error
		want string
	}{
		{
			name: "replace a top-level list",
			data: "eq = [\n  6, 5,\n  4 # x\n] # my curve\nspeed = 1\n",
			save: saveTop("eq", "[1, 2]"),
			want: "eq = [1, 2] # my curve\nspeed = 1\n",
		},
		{
			name: "add a key after the last list",
			data: "eq = [\n  6, 5\n]\n\n[plex]\n",
			save: saveTop("speed", "2"),
			want: "eq = [\n  6, 5\n]\nspeed = 2\n\n[plex]\n",
		},
		{
			name: "replace a list of a section",
			data: plex,
			save: func() error {
				return SaveSection("plex", []KeyValue{{"libraries", `["Blues"]`}}, []string{"libraries", "url"})
			},
			want: "[plex]\nlibraries = [\"Blues\"]\nstations = [\"One\",\n  \"Two\"]\n",
		},
		{
			name: "remove a list and add a key",
			data: plex + "\n[radio]\ncountry = \"no\"\n",
			save: func() error {
				return SaveSection("plex", []KeyValue{{"token", `"t"`}}, []string{"libraries"})
			},
			want: "[plex]\nurl = \"http://plex\"\nstations = [\"One\",\n  \"Two\"]\ntoken = \"t\"\n\n[radio]\ncountry = \"no\"\n",
		},
		{
			name: "list in a list of another section",
			data: "[plugins.grid]\nrows = [\n  [1, 2],\n  [radio]\n]\n[radio]\ncountry = \"no\"\n",
			save: func() error { return SaveRadioCountry("se") },
			want: "[plugins.grid]\nrows = [\n  [1, 2],\n  [radio]\n]\n[radio]\ncountry = \"se\"\n",
		},
		{
			name: "no closing bracket",
			data: "eq = [6, 5,\nspeed = 1\ntheme = \"nord\"\n",
			save: saveTop("eq", "[1, 2]"),
			want: "eq = [1, 2]\nspeed = 1\ntheme = \"nord\"\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := withHome(t)
			writeConfig(t, home, tt.data)
			if err := tt.save(); err != nil {
				t.Fatal(err)
			}
			if got := readConfig(t, home); got != tt.want {
				t.Fatalf("config after the save:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// Windows PowerShell 5.1 writes UTF-16. Load reads the file, and a save writes
// all of it as UTF-8.
func TestUTF16(t *testing.T) {
	const text = "theme = \"one\"\r\nvolume = -20\r\ninitial_directory = \"~/Música 🎵\"\r\n[navidrome]\r\nurl = \"one\"\r\n"
	for _, tt := range []struct {
		name  string
		mark  string
		order binary.AppendByteOrder
	}{
		{"little endian", byteOrderMark, binary.LittleEndian},
		{"big endian", byteOrderMark, binary.BigEndian},
		{"little endian without a mark", "", binary.LittleEndian},
		{"big endian without a mark", "", binary.BigEndian},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var data []byte
			for _, unit := range utf16.Encode([]rune(tt.mark + text)) {
				data = tt.order.AppendUint16(data, unit)
			}
			check := func(cfg Config, want string) {
				t.Helper()
				if cfg.Theme != want || cfg.Navidrome.URL != want || cfg.Volume != -20 || cfg.InitialDirectory != "~/Música 🎵" || cfg.Ignored != nil {
					t.Fatalf("theme = %q, url = %q, volume = %v, initial_directory = %q, ignored = %v",
						cfg.Theme, cfg.Navidrome.URL, cfg.Volume, cfg.InitialDirectory, cfg.Ignored)
				}
			}
			check(loadConfigText(t, string(data)), "one")

			if err := SaveString("theme", "two"); err != nil {
				t.Fatal(err)
			}
			if err := SaveSection("navidrome", []KeyValue{{"url", `"two"`}}, nil); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			check(cfg, "two")
			saved := readConfig(t, os.Getenv("HOME"))
			if !strings.HasPrefix(saved, tt.mark+"theme") || !utf8.ValidString(saved) || strings.Contains(saved, "\x00") {
				t.Errorf("the saved file is not UTF-8 text: %q", saved)
			}
		})
	}
}

// cliamp 3.1 saved its keys in UTF-8 below the text of a UTF-16 file. Load reads
// both parts, and a save writes all of it as UTF-8. The other rows have no saved
// lines and end with a character outside ASCII. The bytes of 上 in big endian are
// an N and a line break in UTF-8.
func TestUTF16WithSavedLines(t *testing.T) {
	for _, tt := range []struct {
		name  string
		order binary.AppendByteOrder
		text  string
		saved string
	}{
		{"little endian", binary.LittleEndian, "volume = -20\r\n", "\nrepeat = \"All\"\n"},
		{"big endian", binary.BigEndian, "volume = -20\r\n", "repeat = \"All\"\n"},
		{"no line break after the text", binary.LittleEndian, "volume = -20", "\nrepeat = \"All\"\n"},
		{"characters outside ASCII", binary.LittleEndian, "volume = -20 # 音楽\r\n", "\ntheme = \"Música\"\nrepeat = \"All\"\n"},
		{"nothing saved, little endian", binary.LittleEndian, "volume = -20\r\nrepeat = \"All\" # 音楽", ""},
		{"nothing saved, big endian", binary.BigEndian, "volume = -20\r\nrepeat = \"All\" # 上", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var data []byte
			for _, unit := range utf16.Encode([]rune(byteOrderMark + tt.text)) {
				data = tt.order.AppendUint16(data, unit)
			}
			if cfg := loadConfigText(t, string(data)+tt.saved); cfg.Volume != -20 || cfg.Repeat != "all" || cfg.Ignored != nil {
				t.Errorf("volume = %v, repeat = %q, ignored = %v", cfg.Volume, cfg.Repeat, cfg.Ignored)
			}
			if err := SaveString("repeat", "One"); err != nil {
				t.Fatal(err)
			}
			want := strings.Replace(byteOrderMark+tt.text+tt.saved, "All", "One", 1)
			if got := readConfig(t, os.Getenv("HOME")); strings.TrimSuffix(got, "\n") != strings.TrimSuffix(want, "\n") {
				t.Errorf("the saved file is %q, want %q", got, want)
			}
		})
	}
}

// An editor can put a UTF-8 byte order mark before the first line. The first
// key or section loads, and a save edits it and keeps the mark.
func TestByteOrderMark(t *testing.T) {
	const bom = "\ufeff"
	if cfg := loadConfigText(t, bom+"theme = \"dracula\"\nspeed = 2\n"); cfg.Theme != "dracula" || cfg.Speed != 2 {
		t.Fatalf("theme = %q, speed = %v, want dracula and 2", cfg.Theme, cfg.Speed)
	}
	data := bom + "[navidrome]\nurl = \"http://one\"\n"
	if cfg := loadConfigText(t, data); cfg.Navidrome.URL != "http://one" {
		t.Fatalf("navidrome url = %q, want http://one", cfg.Navidrome.URL)
	}
	if raw, err := LoadRawSection("navidrome"); err != nil || raw["url"] != "http://one" {
		t.Fatalf("LoadRawSection = %q, %v, want the url", raw, err)
	}
	if err := SaveSection("navidrome", []KeyValue{{"url", `"http://two"`}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := save("theme", `"nord"`); err != nil {
		t.Fatal(err)
	}
	if err := save("theme", `"ember"`); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".config", "cliamp", "config.toml"))
	if want := bom + "theme = \"ember\"\n[navidrome]\nurl = \"http://two\"\n"; err != nil || string(got) != want {
		t.Fatalf("config after the saves = %q, %v, want %q", got, err, want)
	}
}
