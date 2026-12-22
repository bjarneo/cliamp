package resolve

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/bjarneo/cliamp/playlist"
)

func TestParseM3UBasic(t *testing.T) {
	input := `#EXTM3U
#EXTINF:120,Artist - Song One
http://example.com/song1.mp3
#EXTINF:180,Artist - Song Two
http://example.com/song2.mp3
`
	entries, err := parseM3U(strings.NewReader(input), "")
	if err != nil {
		t.Fatalf("parseM3U error: %v", err)
	}

	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(entries))
	}

	if entries[0].Title != "Artist - Song One" {
		t.Errorf("entry[0].Title = %q, want %q", entries[0].Title, "Artist - Song One")
	}
	if entries[0].Duration != 120 {
		t.Errorf("entry[0].Duration = %d, want 120", entries[0].Duration)
	}
	if entries[0].Path != "http://example.com/song1.mp3" {
		t.Errorf("entry[0].Path = %q", entries[0].Path)
	}

	if entries[1].Title != "Artist - Song Two" {
		t.Errorf("entry[1].Title = %q", entries[1].Title)
	}
	if entries[1].Duration != 180 {
		t.Errorf("entry[1].Duration = %d, want 180", entries[1].Duration)
	}
}

func TestParseM3UNoHeader(t *testing.T) {
	// M3U without #EXTM3U header should still work
	input := `http://example.com/stream1.mp3
http://example.com/stream2.mp3
`
	entries, err := parseM3U(strings.NewReader(input), "")
	if err != nil {
		t.Fatalf("parseM3U error: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(entries))
	}
	if entries[0].Duration != -1 {
		t.Errorf("bare entry Duration = %d, want -1", entries[0].Duration)
	}
}

func TestParseM3UBOM(t *testing.T) {
	// UTF-8 BOM prefix should be stripped
	input := "\xef\xbb\xbf#EXTM3U\n#EXTINF:60,Song\nhttp://example.com/song.mp3\n"
	entries, err := parseM3U(strings.NewReader(input), "")
	if err != nil {
		t.Fatalf("parseM3U error: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	if entries[0].Title != "Song" {
		t.Errorf("Title = %q, want Song", entries[0].Title)
	}
}

func TestParseEXTINFQuotedCommaWithoutTitleSeparator(t *testing.T) {
	dur, title := parseEXTINF(`120 group-title="Jazz, Blues"`)
	if dur != -1 || title != "" {
		t.Errorf("parseEXTINF without unquoted comma = (%d, %q), want (-1, %q)", dur, title, "")
	}
}

func TestParseM3USkipsComments(t *testing.T) {
	input := `#EXTM3U
# This is a comment
#EXTINF:60,Song
http://example.com/song.mp3
#EXTVLCOPT:some-option
`
	entries, err := parseM3U(strings.NewReader(input), "")
	if err != nil {
		t.Fatalf("parseM3U error: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
}

func TestParseM3URelativePaths(t *testing.T) {
	input := `#EXTM3U
#EXTINF:60,Song
music/song.mp3
`
	entries, err := parseM3U(strings.NewReader(input), "/home/user")
	if err != nil {
		t.Fatalf("parseM3U error: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	if entries[0].Path != "/home/user/music/song.mp3" {
		t.Errorf("Path = %q, want /home/user/music/song.mp3", entries[0].Path)
	}
}

func TestParseM3UAbsolutePaths(t *testing.T) {
	input := "/absolute/path/song.mp3\n"
	entries, err := parseM3U(strings.NewReader(input), "/home/user")
	if err != nil {
		t.Fatalf("parseM3U error: %v", err)
	}
	if entries[0].Path != "/absolute/path/song.mp3" {
		t.Errorf("Path = %q, want /absolute/path/song.mp3", entries[0].Path)
	}
}

func TestParseM3UFileURIs(t *testing.T) {
	input := `#EXTM3U
#EXTINF:60,Song
file:///home/user/My%20Music/song.mp3
file://localhost/home/user/other.flac
file:///C:/Music/track.mp3
file:///home/user/Mixes/a%23b%3F%20#1?.mp3
`
	entries, err := parseM3U(strings.NewReader(input), "/home/user/playlists")
	if err != nil {
		t.Fatalf("parseM3U error: %v", err)
	}
	want := []string{"/home/user/My Music/song.mp3", "/home/user/other.flac", filepath.FromSlash("C:/Music/track.mp3"), "/home/user/Mixes/a#b? #1?.mp3"}
	if len(entries) != len(want) {
		t.Fatalf("got %d entries, want %d", len(entries), len(want))
	}
	for i, w := range want {
		if entries[i].Path != w {
			t.Errorf("entries[%d].Path = %q, want %q", i, entries[i].Path, w)
		}
	}
}

func TestParseM3UEmpty(t *testing.T) {
	entries, err := parseM3U(strings.NewReader(""), "")
	if err != nil {
		t.Fatalf("parseM3U error: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("got %d entries, want 0", len(entries))
	}
}

func TestParseM3URadioStream(t *testing.T) {
	// Radio stream with -1 duration
	input := `#EXTM3U
#EXTINF:-1,Radio Station
http://radio.example.com/stream
`
	entries, err := parseM3U(strings.NewReader(input), "")
	if err != nil {
		t.Fatalf("parseM3U error: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	if entries[0].Duration != -1 {
		t.Errorf("Duration = %d, want -1", entries[0].Duration)
	}
	if entries[0].Title != "Radio Station" {
		t.Errorf("Title = %q, want Radio Station", entries[0].Title)
	}
}

func TestParseEXTINF(t *testing.T) {
	tests := []struct {
		info  string
		dur   int
		title string
	}{
		{`123,Artist - Song`, 123, "Artist - Song"},
		{`-1,Radio Station`, -1, "Radio Station"},
		{`245.7,Decimal Duration`, 245, "Decimal Duration"},
		{`-1 tvg-id="smooth" group-title="Jazz, Blues",Smooth FM`, -1, "Smooth FM"},
		{`180 tvg-logo="http://x/a.png",Song, Part 2`, 180, "Song, Part 2"},
		{`60 tvg-name="unclosed,Title`, 60, "Title"},
		{`2147483647,Longest`, 2147483647, "Longest"},
		{`1e300,Huge`, -1, "Huge"},
		{`no comma`, -1, ""},
	}
	for _, tt := range tests {
		dur, title := parseEXTINF(tt.info)
		if dur != tt.dur || title != tt.title {
			t.Errorf("parseEXTINF(%q) = %d, %q, want %d, %q", tt.info, dur, title, tt.dur, tt.title)
		}
	}
}

func TestM3UEntryToTrackStream(t *testing.T) {
	e := m3uEntry{
		Path:     "http://radio.example.com/stream",
		Title:    "Radio Station",
		Duration: -1,
	}
	tr := m3uEntryToTrack(e)

	if !tr.Stream {
		t.Error("Stream should be true for URL")
	}
	if !tr.Realtime {
		t.Error("Realtime should be true for stream with -1 duration")
	}
	if tr.DurationSecs != 0 {
		t.Errorf("DurationSecs = %d, want 0 (negative clamped)", tr.DurationSecs)
	}
	if tr.Title != "Radio Station" {
		t.Errorf("Title = %q, want Radio Station", tr.Title)
	}
}

func TestM3UEntryToTrackZeroDurationIsLive(t *testing.T) {
	tr := m3uEntryToTrack(m3uEntry{
		Path:     "http://radio.example.com/stream",
		Title:    "Radio Station",
		Duration: 0,
	})
	if !tr.Realtime {
		t.Fatal("Realtime = false for a zero-duration HTTP stream")
	}
}

// An entry that names an audio file and gives no length is a song of unknown
// length. A list of such songs must not count as a list of stations.
func TestPlaylistEntriesWithoutLengthLive(t *testing.T) {
	tests := []struct {
		name string
		url  string
		live bool
	}{
		{"station", "http://radio.example.com/stream", true},
		{"station with a port", "http://radio.example.com:8000", true},
		{"nested playlist", "http://radio.example.com/live.m3u8", true},
		{"audio file", "https://media.example.com/01.mp3", false},
		{"audio file in capitals", "https://media.example.com/01.MP3", false},
		{"audio file with a query", "https://media.example.com/01.flac?token=a.b", false},
		{"audio file with a space", "https://media.example.com/My Song.ogg", false},
		{"audio file with a bare percent sign", "https://media.example.com/100% Pure.mp3", false},
		{"audio extension only in the query", "https://example.com/get?file=01.mp3", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lists := map[string]string{
				"bare.m3u":    tt.url + "\n",
				"unknown.m3u": "#EXTM3U\n#EXTINF:-1,Title\n" + tt.url + "\n",
				"zero.m3u":    "#EXTM3U\n#EXTINF:0,Title\n" + tt.url + "\n",
				"unknown.pls": "[playlist]\nFile1=" + tt.url + "\nTitle1=Title\nLength1=-1\n",
				"bare.pls":    "[playlist]\nFile1=" + tt.url + "\nLength1=-1\n",
			}
			for name, content := range lists {
				path := filepath.Join(t.TempDir(), name)
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
				tracks, err := LocalPlaylist(path)
				if err != nil {
					t.Fatalf("%s: LocalPlaylist: %v", name, err)
				}
				if len(tracks) != 1 || tracks[0].Path != tt.url || !tracks[0].Stream {
					t.Fatalf("%s: tracks = %+v, want 1 stream of %s", name, tracks, tt.url)
				}
				if tracks[0].Realtime != tt.live {
					t.Errorf("%s: Realtime = %v, want %v", name, tracks[0].Realtime, tt.live)
				}
			}
		})
	}
}

func TestM3UEntryToTrackFile(t *testing.T) {
	e := m3uEntry{
		Path:     "/home/user/song.mp3",
		Title:    "My Song",
		Duration: 180,
	}
	tr := m3uEntryToTrack(e)

	if tr.Stream {
		t.Error("Stream should be false for local file")
	}
	if tr.Realtime {
		t.Error("Realtime should be false for local file")
	}
	if tr.DurationSecs != 180 {
		t.Errorf("DurationSecs = %d, want 180", tr.DurationSecs)
	}
}

func TestResolveM3UPathWindows(t *testing.T) {
	tests := []struct {
		name    string
		baseDir string
		entry   string
		want    string
	}{
		{
			name:    "relative backslash",
			baseDir: `C:\Music`,
			entry:   `artist\song.mp3`,
			want:    filepath.Clean(filepath.Join(`C:\Music`, filepath.FromSlash(`artist\song.mp3`))),
		},
		{
			name:    "relative forward slash",
			baseDir: `C:\Music`,
			entry:   `artist/song.mp3`,
			want:    filepath.Clean(filepath.Join(`C:\Music`, filepath.FromSlash(`artist/song.mp3`))),
		},
		{
			name:    "absolute drive-letter",
			baseDir: `C:\Music`,
			entry:   `D:\Other\track.mp3`,
			want:    filepath.Clean(`D:\Other\track.mp3`),
		},
		{
			name:    "absolute UNC path",
			baseDir: `\\server\share`,
			entry:   `sub\file.mp3`,
			want:    filepath.Clean(filepath.Join(`\\server\share`, filepath.FromSlash(`sub\file.mp3`))),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveM3UPath(tt.baseDir, tt.entry)
			if got != tt.want {
				t.Fatalf("resolveM3UPath(%q, %q) = %q, want %q", tt.baseDir, tt.entry, got, tt.want)
			}
		})
	}
}

func TestHasHLSEndList(t *testing.T) {
	const tag = "#EXT-X-ENDLIST"
	tests := []struct {
		name string
		head string
		rest io.Reader
		want bool
	}{
		{name: "tag in the head", head: "#EXTM3U\n" + tag + "\n", rest: strings.NewReader(""), want: true},
		{name: "tag in the rest", head: "#EXTM3U\n", rest: strings.NewReader("seg.ts\n" + tag + "\n"), want: true},
		{name: "tag split between head and rest", head: "#EXTM3U\n#EXT-X-END", rest: strings.NewReader("LIST\n"), want: true},
		{name: "tag split across one-byte reads", head: "#EXTM3U\n", rest: iotest.OneByteReader(strings.NewReader("seg.ts\n" + tag)), want: true},
		{name: "tag past a full read buffer", head: "#EXTM3U\n", rest: strings.NewReader(strings.Repeat("x", 40<<10) + tag), want: true},
		{name: "no tag", head: "#EXTM3U\n", rest: strings.NewReader("seg.ts\n"), want: false},
		{name: "tag past the scan limit", head: "#EXTM3U\n", rest: io.MultiReader(io.LimitReader(zeroReader{}, maxHLSScan), strings.NewReader(tag)), want: false},
		{name: "read error ends the scan", head: "#EXTM3U\n", rest: io.MultiReader(strings.NewReader("seg.ts\n"), iotest.ErrReader(errors.New("reset")), strings.NewReader(tag)), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasHLSEndList([]byte(tt.head), tt.rest); got != tt.want {
				t.Errorf("hasHLSEndList() = %v, want %v", got, tt.want)
			}
		})
	}
}

// zeroReader returns zero bytes without end.
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestParseEXTINFUnclosedQuoteKeepsFirstComma(t *testing.T) {
	dur, title := parseEXTINF(`60 tvg-name="unclosed,Title "live"`)
	if dur != 60 || title != `Title "live"` {
		t.Errorf("parseEXTINF with unclosed quote = (%d, %q), want (60, %q)", dur, title, `Title "live"`)
	}
}

func m3uEntryToTrack(e m3uEntry) playlist.Track {
	return m3uEntryToTrackWithOptions(e, true)
}
