package resolve

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"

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

// The tags of a local file win over the title of the list, which often holds
// "Artist - Title". The title of the list is for a file without a title tag.
func TestLocalListReadsTagsOfTitledEntries(t *testing.T) {
	dir := t.TempDir()
	tagged, untagged := filepath.Join(dir, "tagged.wav"), filepath.Join(dir, "Someone - Else.wav")
	files := map[string][]byte{
		tagged:   buildTaggedWAV("INAM", "Bohemian Rhapsody", "IART", "Queen", "IPRD", "A Night at the Opera", "IGNR", "Rock", "ICRD", "1975", "ITRK", "11"),
		untagged: buildTaggedWAV(),
	}
	for path, data := range files {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	missing := filepath.Join(dir, "missing.wav")
	queen := playlist.Track{Path: tagged, Title: "Bohemian Rhapsody", Artist: "Queen", Album: "A Night at the Opera", Genre: "Rock", Year: 1975, TrackNumber: 11}
	withLength := func(t playlist.Track, secs int) playlist.Track {
		t.DurationSecs = secs
		return t
	}

	tests := []struct {
		name  string
		entry string
		title string
		want  playlist.Track
	}{
		{"file with tags", "tagged.wav", "Queen - Bohemian Rhapsody", withLength(queen, 354)},
		{"file with tags and no title in the list", "tagged.wav", "", withLength(queen, 354)},
		{"file without tags", "Someone - Else.wav", "List Title", playlist.Track{Path: untagged, Title: "List Title", DurationSecs: 354}},
		{"missing file", "missing.wav", "List Title", playlist.Track{Path: missing, Title: "List Title", DurationSecs: 354}},
		{"web address", "https://example.com/a.wav", "List Title", playlist.Track{Path: "https://example.com/a.wav", Title: "List Title", Stream: true, DurationSecs: 354}},
		{"SSH address", "ssh://host/a.wav", "List Title", playlist.Track{Path: "ssh://host/a.wav", Title: "List Title", DurationSecs: 354}},
		{"plugin URI", "plugin://p/a.wav", "List Title", playlist.Track{Path: "plugin://p/a.wav", Title: "List Title", Stream: true, DurationSecs: 354}},
		{"Spotify URI", "spotify:track:4uLU", "List Title", playlist.Track{Path: "spotify:track:4uLU", Title: "List Title", DurationSecs: 354}},
		{"Spotify URI and no title in the list", "spotify:track:4uLU", "", playlist.Track{Path: "spotify:track:4uLU", Title: "spotify:track:4uLU", DurationSecs: 354}},
		{"Telegram URI", "telegram:u:1:2:42", "List Title", playlist.Track{Path: "telegram:u:1:2:42", Title: "List Title", Stream: true, DurationSecs: 354}},
		{"Qobuz URI", "qobuz://track/42", "List Title", playlist.Track{Path: "qobuz://track/42", Title: "List Title", Stream: true, DurationSecs: 354}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lists := map[string]string{
				"list.m3u": "#EXTM3U\n#EXTINF:354," + tt.title + "\n" + tt.entry + "\n",
				"list.pls": "[playlist]\nFile1=" + tt.entry + "\nTitle1=" + tt.title + "\nLength1=354\n",
			}
			for name, content := range lists {
				path := filepath.Join(dir, name)
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
				got, err := LocalPlaylist(path)
				if err != nil {
					t.Fatalf("%s: LocalPlaylist: %v", name, err)
				}
				if len(got) != 1 || !reflect.DeepEqual(got[0], tt.want) {
					t.Errorf("%s: tracks = %+v, want %+v", name, got, tt.want)
				}
			}
		})
	}
}

// Tag reads run in parallel. The tracks must keep the order of the list.
func TestLocalListKeepsOrder(t *testing.T) {
	dir := t.TempDir()
	var m3u, pls strings.Builder
	pls.WriteString("[playlist]\n")
	const n = 40
	for i := range n {
		name := fmt.Sprintf("%02d.wav", i)
		if err := os.WriteFile(filepath.Join(dir, name), buildTaggedWAV("INAM", "Tag "+name), 0o644); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&m3u, "#EXTINF:%d,List %s\n%s\n", i+1, name, name)
		fmt.Fprintf(&pls, "File%d=%s\nTitle%d=List %s\nLength%d=%d\n", i+1, name, i+1, name, i+1, i+1)
	}
	for name, content := range map[string]string{"list.m3u": m3u.String(), "list.pls": pls.String()} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := LocalPlaylist(path)
		if err != nil {
			t.Fatalf("%s: LocalPlaylist: %v", name, err)
		}
		if len(got) != n {
			t.Fatalf("%s: got %d tracks, want %d", name, len(got), n)
		}
		for i, tr := range got {
			if want := fmt.Sprintf("Tag %02d.wav", i); tr.Title != want || tr.DurationSecs != i+1 {
				t.Errorf("%s: track %d = %q with %d s, want %q with %d s", name, i, tr.Title, tr.DurationSecs, want, i+1)
			}
		}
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

// localEntry is an entry of a local list and the path that it must give. Both
// can hold {dir} for the folder of the list.
type localEntry struct {
	name, entry, want string
}

// checkLocalEntries reads each entry from an M3U and a PLS file in dir.
func checkLocalEntries(t *testing.T, dir string, tests []localEntry) {
	t.Helper()
	inDir := strings.NewReplacer("{dir}", filepath.ToSlash(dir))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, want := inDir.Replace(tt.entry), filepath.FromSlash(inDir.Replace(tt.want))
			for name, content := range map[string]string{
				"list.m3u": "#EXTM3U\n" + entry + "\n",
				"list.pls": "[playlist]\nFile1=" + entry + "\n",
			} {
				path := filepath.Join(dir, name)
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
				tracks, err := LocalPlaylist(path)
				if err != nil {
					t.Fatalf("%s: LocalPlaylist: %v", name, err)
				}
				if got := trackPaths(tracks); len(got) != 1 || got[0] != want {
					t.Errorf("%s: entry %q gives %q, want %q", name, entry, got, want)
				}
			}
		})
	}
}

// VLC writes the files next to a list as relative URIs with percent codes.
func TestLocalListPercentCodes(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"My Song.mp3", "Sigur Rós/Hoppípolla.mp3", "100%25.mp3", "100% Pure.mp3", "A%20B.mp3", "A B.mp3"} {
		writeFiles(t, filepath.Join(dir, filepath.FromSlash(name)))
	}
	file := "file://{dir}/"
	if filepath.VolumeName(dir) != "" {
		file = "file:///{dir}/"
	}
	checkLocalEntries(t, dir, []localEntry{
		{"space", "My%20Song.mp3", "{dir}/My Song.mp3"},
		{"accents in a folder", "Sigur%20R%C3%B3s/Hopp%C3%ADpolla.mp3", "{dir}/Sigur Rós/Hoppípolla.mp3"},
		{"absolute path", "{dir}/My%20Song.mp3", "{dir}/My Song.mp3"},
		{"no percent code", "My Song.mp3", "{dir}/My Song.mp3"},
		{"file with a percent code in its name", "100%25.mp3", "{dir}/100%25.mp3"},
		{"file with a percent sign in its name", "100% Pure.mp3", "{dir}/100% Pure.mp3"},
		{"both names exist", "A%20B.mp3", "{dir}/A%20B.mp3"},
		{"missing file", "No%20Song.mp3", "{dir}/No%20Song.mp3"},
		{"file URI", file + "My%20Song.mp3", "{dir}/My Song.mp3"},
		{"file URI with a bare percent sign", file + "100% Pure.mp3", "{dir}/100% Pure.mp3"},
	})
}

// listEncodings are the encodings that players write.
var listEncodings = []struct {
	name   string
	encode func(string) (string, error)
}{
	{"UTF-8", encoding.Nop.NewEncoder().String},
	{"UTF-8 with a mark", unicode.UTF8BOM.NewEncoder().String},
	{"Windows-1252", charmap.Windows1252.NewEncoder().String},
	{"UTF-16 little-endian", unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().String},
	{"UTF-16 big-endian", unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewEncoder().String},
}

func TestLocalListEncodings(t *testing.T) {
	dir := t.TempDir()
	song := filepath.Join(dir, "Sigur Rós", "Hoppípolla.mp3")
	quoted := filepath.Join(dir, "Beyoncé – ’Halo’ €.mp3")
	writeFiles(t, song, quoted)
	want := []playlist.Track{
		{Path: song, Title: "Sigur Rós - Hoppípolla", DurationSecs: 268},
		{Path: song, Artist: "", Title: "Hoppípolla"},
		{Path: quoted, Title: "Halo’s €", DurationSecs: 261},
		{Path: filepath.Join(dir, "Björk.mp3"), Title: "Björk"},
	}
	lists := map[string]string{
		"list.m3u": "#EXTM3U\r\n#EXTINF:268,Sigur Rós - Hoppípolla\r\nSigur Rós/Hoppípolla.mp3\r\n" +
			"Sigur Rós\\Hoppípolla.mp3\r\n#EXTINF:261,Halo’s €\r\nBeyoncé – ’Halo’ €.mp3\r\nBjörk.mp3\r\n",
		"list.pls": "[playlist]\r\nFile1=Sigur Rós/Hoppípolla.mp3\r\nTitle1=Sigur Rós - Hoppípolla\r\nLength1=268\r\n" +
			"File2=Sigur Rós\\Hoppípolla.mp3\r\nFile3=Beyoncé – ’Halo’ €.mp3\r\nTitle3=Halo’s €\r\nLength3=261\r\n" +
			"File4=Björk.mp3\r\nNumberOfEntries=4\r\n",
	}
	for _, enc := range listEncodings {
		for name, text := range lists {
			t.Run(enc.name+" "+name, func(t *testing.T) {
				content, err := enc.encode(text)
				if err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(dir, name)
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
				got, err := LocalPlaylist(path)
				if err != nil {
					t.Fatalf("LocalPlaylist: %v", err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("tracks = %+v\nwant %+v", got, want)
				}
			})
		}
	}
}

// A percent code can hold a byte of the Windows code page.
func TestLocalListPercentCodesOfWindows1252(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, filepath.Join(dir, "Rós.mp3"))
	file := "file://{dir}/"
	if filepath.VolumeName(dir) != "" {
		file = "file:///{dir}/"
	}
	checkLocalEntries(t, dir, []localEntry{
		{"relative entry", "R%F3s.mp3", "{dir}/Rós.mp3"},
		{"file URI", file + "R%F3s.mp3", "{dir}/Rós.mp3"},
	})
}

func TestRemoteListEncodings(t *testing.T) {
	lists := map[string]string{
		"/list.m3u": "#EXTM3U\n#EXTINF:-1,Rádio Comercial\nhttp://radio.example.com/stream\n#EXTINF:5,Café\nCafé.mp3\nCafé.mp3\n",
		"/list.pls": "[playlist]\nFile1=http://radio.example.com/stream\nTitle1=Rádio Comercial\nLength1=-1\n" +
			"File2=Café.mp3\nTitle2=Café\nLength2=5\nFile3=Café.mp3\n",
	}
	for _, enc := range listEncodings {
		for name, text := range lists {
			t.Run(enc.name+" "+name, func(t *testing.T) {
				body, err := enc.encode(text)
				if err != nil {
					t.Fatal(err)
				}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.WriteString(w, body)
				}))
				defer srv.Close()
				// A server knows its files by the bytes of their names, so the
				// address keeps the bytes of a list that is not in Unicode.
				cafe := srv.URL + "/Caf%C3%A9.mp3"
				if enc.name == "Windows-1252" {
					cafe = srv.URL + "/Caf%E9.mp3"
				}
				want := []playlist.Track{
					{Path: "http://radio.example.com/stream", Title: "Rádio Comercial", Stream: true, Realtime: true},
					{Path: cafe, Title: "Café", Stream: true, DurationSecs: 5},
					{Path: cafe, Title: "Café", Stream: true},
				}
				got, err := Remote([]string{srv.URL + name})
				if err != nil {
					t.Fatalf("Remote: %v", err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("tracks = %+v\nwant %+v", got, want)
				}
			})
		}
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

// A list can hold the stream URL of a configured media server. Each kind of
// list gives the song of the server, which is never live.
func TestListEntryOfConfiguredServer(t *testing.T) {
	const streamURL = "https://music.example.com/rest/stream?c=cliamp&id=s1&s=ab&t=cd&u=alice"
	t.Cleanup(func() { playlist.SetStreamOwner(nil) })
	playlist.SetStreamOwner(func(rawURL string) (server, id string, ok bool) {
		return "navidrome", "s1", rawURL == streamURL
	})
	mirrors := []plsEntry{{File: streamURL, Title: "First (#1)"}, {File: streamURL, Title: "First (#2)"}}
	for _, title := range []string{"", "First"} {
		m3u := []m3uEntry{{Path: streamURL, Title: title, Duration: -1}}
		pls := []plsEntry{{File: streamURL, Title: title, Length: -1, HasLength: true}}
		for name, tracks := range map[string][]playlist.Track{
			"local M3U":  entriesToTracks(m3u),
			"remote M3U": remoteM3UEntriesToTracks(m3u),
			"local PLS":  plsEntriesToTracks(pls),
			"remote PLS": remotePLSEntriesToTracks(pls),
			"mirrors":    plsEntriesToTracks(mirrors),
		} {
			if len(tracks) != 1 || tracks[0].Path != "navidrome:track:s1" || tracks[0].Meta("navidrome.id") != "s1" || tracks[0].Realtime {
				t.Errorf("%s with title %q = %+v, want the song of the server", name, title, tracks)
			}
		}
	}
}
