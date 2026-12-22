package tomlutil

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestParseSections(t *testing.T) {
	data := []byte(`
# a comment
stray = "ignored before any section"

[[station]]
name = "Radio A"
url = "http://a"
bitrate = "128"

[[station]]
name = "Radio B"
url = "http://b"
`)

	var got []map[string]string
	ParseSections(data, "station", func(f map[string]string) {
		got = append(got, f)
	})

	want := []map[string]string{
		{"name": "Radio A", "url": "http://a", "bitrate": "128"},
		{"name": "Radio B", "url": "http://b"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseSections = %v, want %v", got, want)
	}
}

func TestParseSectionsLastKeyWins(t *testing.T) {
	data := []byte("[[t]]\nk = \"first\"\nk = \"second\"\n")
	var got string
	ParseSections(data, "t", func(f map[string]string) { got = f["k"] })
	if got != "second" {
		t.Fatalf("k = %q, want second", got)
	}
}

func TestParseSectionsEmptySectionEmits(t *testing.T) {
	data := []byte("[[t]]\n[[t]]\nk = \"v\"\n")
	count := 0
	ParseSections(data, "t", func(map[string]string) { count++ })
	if count != 2 {
		t.Fatalf("emit count = %d, want 2", count)
	}
}

func TestParseNamedSectionsInterleavedOrder(t *testing.T) {
	data := []byte(`[[dir]]
path = "/music"
recursive = "false"

[[track]]
path = "/a.mp3"
title = "A"

[[dir]]
path = "$EXTRA_DIR"

[[track]]
path = "/b.mp3"
title = "B"
`)
	t.Setenv("EXTRA_DIR", "/extra")

	var got []string
	ParseNamedSections(data, []string{"track", "dir"}, func(section string, f map[string]string) {
		switch section {
		case "track":
			got = append(got, "track:"+f["path"])
		case "dir":
			got = append(got, "dir:"+f["path"]+" rec="+f["recursive"])
		}
	})

	want := []string{
		"dir:/music rec=false",
		"track:/a.mp3",
		"dir:$EXTRA_DIR rec=",
		"track:/b.mp3",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseNamedSections = %v, want %v", got, want)
	}
}

func TestParseNamedSectionsUnknownHeaderIgnored(t *testing.T) {
	data := []byte(`[[unknown]]
path = "/x"

[[track]]
path = "/a.mp3"
`)
	count := 0
	ParseNamedSections(data, []string{"track"}, func(_ string, _ map[string]string) { count++ })
	if count != 1 {
		t.Fatalf("emit count = %d, want 1", count)
	}
}

func TestParseNamedSectionsUnknownHeaderDoesNotLeakFields(t *testing.T) {
	data := []byte(`[[track]]
path = "/a.mp3"

[[unknown]]
title = "leaked"

[[track]]
path = "/b.mp3"
title = "B"
`)
	var got []string
	ParseNamedSections(data, []string{"track"}, func(section string, f map[string]string) {
		got = append(got, section+":"+f["path"]+":"+f["title"])
	})
	want := []string{
		"track:/a.mp3:",
		"track:/b.mp3:B",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseNamedSections = %v, want %v (unknown section fields leaked)", got, want)
	}
}

func TestUnknownHeaders(t *testing.T) {
	data := []byte(`[[station]]
name = "A"

[[stations]]
name = "B"

  [station]
url = "http://c/"
# [[comment]]
`)
	got := UnknownHeaders(data, "station")
	want := []string{"[[stations]]", "[station]"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("UnknownHeaders = %v, want %v", got, want)
	}
	if got := UnknownHeaders([]byte("[[station]]\nname = \"A\"\n"), "station"); got != nil {
		t.Fatalf("UnknownHeaders = %v, want nil", got)
	}
}

func TestParseNamedSectionsHeaderComments(t *testing.T) {
	data := []byte(`[[station]] # first
name = "A"

[station] # not an array table
name = "leaked"

[[stations]] # typo
name = "B"
`)
	var got []string
	ParseNamedSections(data, []string{"station"}, func(_ string, f map[string]string) {
		got = append(got, f["name"])
	})
	if want := []string{"A"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseNamedSections = %v, want %v", got, want)
	}
	if got, want := UnknownHeaders(data, "station"), []string{"[station]", "[[stations]]"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("UnknownHeaders = %v, want %v", got, want)
	}
}

func TestParseNamedSectionsMultilineValues(t *testing.T) {
	data := []byte(`[[station]]
name = "A"
tags = [
  ["Jazz"],
]
notes = """
[Live]
"""
url = "http://a/"
[[station]]
name = "B"
notes = """
Say \"""hi
[Live]
"""
url = "http://b/"
`)
	var got []string
	ParseNamedSections(data, []string{"station"}, func(_ string, f map[string]string) {
		got = append(got, f["name"]+":"+f["url"])
	})
	if want := []string{"A:http://a/", "B:http://b/"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseNamedSections = %v, want %v", got, want)
	}
	if got := UnknownHeaders(data, "station"); got != nil {
		t.Fatalf("UnknownHeaders = %v, want nil", got)
	}
}

func TestParseNamedSectionsMalformedHeaders(t *testing.T) {
	data := []byte(`[[station]]
name = "A"
url = "http://a/"

[["jazz#extra"]]
url = "http://b/"

[[station
url = "http://c/"
`)
	var got []string
	ParseNamedSections(data, []string{"station"}, func(_ string, f map[string]string) {
		got = append(got, f["name"]+":"+f["url"])
	})
	if want := []string{"A:http://a/"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseNamedSections = %v, want %v", got, want)
	}
	if got, want := UnknownHeaders(data, "station"), []string{`[["jazz#extra"]]`, "[[station"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("UnknownHeaders = %v, want %v", got, want)
	}
}

func TestParseNamedSectionsHeaderSpacingAndQuotes(t *testing.T) {
	data := []byte(`[[ station ]]
name = "A"

[["station"]]
name = "B"

[[ 'station' ]]
name = "C"
`)
	var got []string
	ParseNamedSections(data, []string{"station"}, func(_ string, f map[string]string) {
		got = append(got, f["name"])
	})
	if want := []string{"A", "B", "C"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseNamedSections = %v, want %v", got, want)
	}
	if got := UnknownHeaders(data, "station"); got != nil {
		t.Fatalf("UnknownHeaders = %v, want nil", got)
	}
}

func TestParseNamedSectionsInlineCommentsAndSingleQuotes(t *testing.T) {
	tests := []struct {
		name string
		data string
		want map[string]string
	}{
		{
			name: "double quoted value with trailing comment",
			data: "[[station]]\nname = \"Radio A\" # primary\nurl = \"https://example.com/#/live\" # keeps hash inside quotes\n",
			want: map[string]string{"name": "Radio A", "url": "https://example.com/#/live"},
		},
		{
			name: "single quoted literal value with trailing comment",
			data: "[[station]]\nname = 'Rock #1' # comment\npath = 'C:\\Music\\track.mp3' # windows path\n",
			want: map[string]string{"name": "Rock #1", "path": `C:\Music\track.mp3`},
		},
		{
			name: "bare value with trailing comment",
			data: "[[station]]\nbitrate = 128 # kbps\nrecursive = false#tight comment\n",
			want: map[string]string{"bitrate": "128", "recursive": "false"},
		},
		{
			name: "escaped quote and backslash before comment",
			data: "[[station]]\nname = \"Say \\\"hi #1\\\"\" # note\ntrail = \"dir\\\\\" # backslash\n",
			want: map[string]string{"name": `Say "hi #1"`, "trail": `dir\`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []map[string]string
			ParseSections([]byte(tt.data), "station", func(f map[string]string) {
				got = append(got, f)
			})
			if len(got) != 1 || !reflect.DeepEqual(got[0], tt.want) {
				t.Fatalf("ParseSections = %#v, want [%#v]", got, tt.want)
			}
		})
	}
}

func TestParseNamedSectionsMultilineFourAndFiveQuoteEndings(t *testing.T) {
	tests := []struct {
		name string
		data string
		want []string
	}{
		{
			name: "four double quotes inside inline array",
			data: "[[station]]\nname = \"A\"\ntags = [\"\"\"foo\"\"\"\"]\n[[station]]\nname = \"B\"\n",
			want: []string{"A", "B"},
		},
		{
			name: "five double quotes inside inline array",
			data: "[[station]]\nname = \"A\"\ntags = [\"\"\"foo\"\"\"\"\"]\n[[station]]\nname = \"B\"\n",
			want: []string{"A", "B"},
		},
		{
			name: "four single quotes inside inline array",
			data: "[[station]]\nname = \"A\"\ntags = ['''foo'''']\n[[station]]\nname = \"B\"\n",
			want: []string{"A", "B"},
		},
		{
			name: "five single quotes inside inline array",
			data: "[[station]]\nname = \"A\"\ntags = ['''foo''''']\n[[station]]\nname = \"B\"\n",
			want: []string{"A", "B"},
		},
		{
			name: "multiline block ending with four quotes inside array",
			data: "[[station]]\nname = \"A\"\ntags = [\n\"\"\"\n[NotAHeader]\nfoo\"\"\"\"\n]\n[[station]]\nname = \"B\"\n",
			want: []string{"A", "B"},
		},
		{
			name: "multiline literal block ending with five quotes inside array",
			data: "[[station]]\nname = \"A\"\ntags = [\n'''\n[NotAHeader]\nfoo'''''\n]\n[[station]]\nname = \"B\"\n",
			want: []string{"A", "B"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			ParseNamedSections([]byte(tt.data), []string{"station"}, func(_ string, f map[string]string) {
				got = append(got, f["name"])
			})
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("ParseNamedSections = %v, want %v", got, tt.want)
			}
			if unknown := UnknownHeaders([]byte(tt.data), "station"); unknown != nil {
				t.Fatalf("UnknownHeaders = %v, want nil", unknown)
			}
		})
	}
}

func TestParseNamedSectionsUTF8BOM(t *testing.T) {
	bom := []byte{0xEF, 0xBB, 0xBF}
	tests := []struct {
		name        string
		data        []byte
		wantFields  []map[string]string
		wantUnknown []string
	}{
		{
			name:        "recognized dir header after BOM",
			data:        append(append([]byte(nil), bom...), "[[dir]]\r\npath = \"C:\\\\Stuff\\\\\"\r\nrecursive = true\r\n"...),
			wantFields:  []map[string]string{{"path": `C:\Stuff\`, "recursive": "true"}},
			wantUnknown: nil,
		},
		{
			name:        "unknown dirs header after BOM",
			data:        append(append([]byte(nil), bom...), "[[dirs]]\r\npath = \"C:\\\\Stuff\\\\\"\r\n"...),
			wantFields:  nil,
			wantUnknown: []string{"[[dirs]]"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []map[string]string
			ParseNamedSections(tt.data, []string{"track", "dir"}, func(section string, f map[string]string) {
				if section != "dir" {
					t.Fatalf("section = %q, want dir", section)
				}
				got = append(got, f)
			})
			if !reflect.DeepEqual(got, tt.wantFields) {
				t.Fatalf("ParseNamedSections = %#v, want %#v", got, tt.wantFields)
			}
			if unknown := UnknownHeaders(tt.data, "track", "dir"); !reflect.DeepEqual(unknown, tt.wantUnknown) {
				t.Fatalf("UnknownHeaders = %#v, want %#v", unknown, tt.wantUnknown)
			}
		})
	}
}

// Each damage loses an entry when a store writes the parsed entries back.
func TestCheckEntries(t *testing.T) {
	const first = "[[entry]]\nfavorited_at = \"2026-05-06T22:09:11Z\"\npath = \"/a.mp3\"\ntitle = \"A\"\n"
	utf16LE := func(s string) string {
		b := []byte{0xff, 0xfe}
		for _, u := range utf16.Encode([]rune(s)) {
			b = append(b, byte(u), byte(u>>8))
		}
		return string(b)
	}
	tests := []struct {
		name    string
		data    string
		wantErr string // empty when a store can write the file
	}{
		{name: "empty file"},
		{name: "two entries", data: first + "\n" + first},
		{name: "comments, blank lines and CRLF", data: "\uFEFF# mine\r\n[[entry]] # first\r\n\r\npath = '/a.mp3' # song\r\n"},
		{name: "keys of another version", data: first + "bookmark = true\nyear = 1979\nprovider_meta.navidrome.id = \"42\"\nadded = 2026-05-06T22:09:11Z\ntags = [\"a\", \"b\"]\n"},
		{name: "single brackets", data: first + "[entry]\npath = \"/b.mp3\"\n", wantErr: "line 5: invalid section"},
		{name: "header of a playlist", data: "[[track]]\npath = \"/b.mp3\"\n", wantErr: "line 1: invalid section"},
		{name: "open header", data: first + "[[entry\npath = \"/b.mp3\"\n", wantErr: "line 5: invalid section"},
		{name: "lost header", data: first + "\npath = \"/b.mp3\"\n", wantErr: `line 6: invalid, duplicate or unsupported field "path"`},
		{name: "lost first header", data: "path = \"/a.mp3\"\n", wantErr: `line 1: invalid, duplicate or unsupported field "path"`},
		{name: "no path", data: "[[entry]]\ntitle = \"A\"\n" + first, wantErr: "line 3: invalid section or incomplete previous section"},
		{name: "no path at the end", data: first + "[[entry]]\ntitle = \"B\"\n", wantErr: "the last section has no path"},
		{name: "open path", data: "[[entry]]\npath = \"/a.mp3\n", wantErr: `line 2: invalid, duplicate or unsupported field "path"`},
		{name: "open multi-line string", data: "[[entry]]\npath = \"/b.mp3\"\ntitle = \"\"\"B\"\n" + first, wantErr: `line 3: invalid, duplicate or unsupported field "title"`},
		{name: "open array", data: "[[entry]]\npath = \"/b.mp3\"\ntags = [\n" + first, wantErr: `line 3: invalid, duplicate or unsupported field "tags"`},
		{name: "merge conflict", data: "<<<<<<< HEAD\n" + first, wantErr: "line 1: invalid"},
		{name: "UTF-16", data: utf16LE(first), wantErr: "line 1: invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckEntries([]byte(tt.data), "entry", "path")
			if (err != nil) != (tt.wantErr != "") || err != nil && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("CheckEntries() = %v, want %q", err, tt.wantErr)
			}
		})
	}
}
