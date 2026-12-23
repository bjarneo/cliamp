package resolve

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/playlist"
)

func TestCollectAudioFilesSingleFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "song.mp3")
	if err := os.WriteFile(path, []byte(""), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got, err := CollectAudioFiles(path)
	if err != nil {
		t.Fatalf("CollectAudioFiles: %v", err)
	}
	if len(got) != 1 || got[0] != path {
		t.Errorf("got %v, want [%s]", got, path)
	}
}

func TestCollectAudioFilesUnsupportedExt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(path, []byte(""), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got, err := CollectAudioFiles(path)
	if err != nil {
		t.Fatalf("CollectAudioFiles: %v", err)
	}
	if got != nil {
		t.Errorf("non-audio file should return nil, got %v", got)
	}
}

func TestCollectAudioFilesDirectoryWalk(t *testing.T) {
	dir := t.TempDir()
	paths := []string{
		filepath.Join(dir, "a.mp3"),
		filepath.Join(dir, "nested", "b.flac"),
		filepath.Join(dir, "README.txt"), // ignored
		filepath.Join(dir, "nested", "c.wav"),
	}
	for _, p := range paths {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(p, []byte(""), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}

	got, err := CollectAudioFiles(dir)
	if err != nil {
		t.Fatalf("CollectAudioFiles: %v", err)
	}
	// Expect 3 audio files, sorted.
	if len(got) != 3 {
		t.Fatalf("got %d files, want 3 — paths=%v", len(got), got)
	}
	// slices.IsSorted confirms deterministic order.
	if !slices.IsSorted(got) {
		t.Errorf("files not sorted: %v", got)
	}
	// README should not be in the result.
	for _, p := range got {
		if strings.HasSuffix(p, "README.txt") {
			t.Errorf("README included in audio files: %v", got)
		}
	}
}

func TestCollectAudioFilesMissing(t *testing.T) {
	_, err := CollectAudioFiles(filepath.Join(t.TempDir(), "nonexistent"))
	if err == nil {
		t.Error("CollectAudioFiles on missing path should error")
	}
}

func TestArgsLocalFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "song.mp3")
	if err := os.WriteFile(path, []byte(""), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got, err := Args([]string{path})
	if err != nil {
		t.Fatalf("Args: %v", err)
	}
	if len(got.Tracks) != 1 {
		t.Fatalf("got %d tracks, want 1", len(got.Tracks))
	}
	if got.Tracks[0].Path != path {
		t.Errorf("Path = %q, want %q", got.Tracks[0].Path, path)
	}
	if len(got.Pending) != 0 {
		t.Errorf("Pending = %v, want empty", got.Pending)
	}
}

func TestArgsLocalDirectory(t *testing.T) {
	dir := t.TempDir()
	files := []string{"a.mp3", "b.flac", "c.ogg"}
	for _, f := range files {
		p := filepath.Join(dir, f)
		if err := os.WriteFile(p, []byte(""), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}

	got, err := Args([]string{dir})
	if err != nil {
		t.Fatalf("Args: %v", err)
	}
	if len(got.Tracks) != 3 {
		t.Fatalf("got %d tracks, want 3", len(got.Tracks))
	}
	// Results preserve on-disk sort order (CollectAudioFiles sorts).
	names := make([]string, len(got.Tracks))
	for i, tr := range got.Tracks {
		names[i] = filepath.Base(tr.Path)
	}
	if !slices.IsSorted(names) {
		t.Errorf("tracks not sorted: %v", names)
	}
}

func TestArgsRemoteFeedURLGoesToPending(t *testing.T) {
	// .xml URL is recognised as a feed.
	feedURL := "https://example.com/podcast.xml"
	got, err := Args([]string{feedURL})
	if err != nil {
		t.Fatalf("Args: %v", err)
	}
	if len(got.Pending) != 1 || got.Pending[0] != feedURL {
		t.Errorf("Pending = %v, want [%s]", got.Pending, feedURL)
	}
	if len(got.Tracks) != 0 {
		t.Errorf("Tracks should be empty, got %+v", got.Tracks)
	}
}

func TestArgsRemoteAudioURLBecomesTrack(t *testing.T) {
	audioURL := "https://stream.example.com/song.mp3"
	got, err := Args([]string{audioURL})
	if err != nil {
		t.Fatalf("Args: %v", err)
	}
	if len(got.Tracks) != 1 {
		t.Fatalf("got %d tracks, want 1", len(got.Tracks))
	}
	if got.Tracks[0].Path != audioURL {
		t.Errorf("Path = %q, want %q", got.Tracks[0].Path, audioURL)
	}
}

func TestURLResolvesRawStream(t *testing.T) {
	tracks, err := URL("https://example.com/live.mp3")
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 1 || tracks[0].Path != "https://example.com/live.mp3" {
		t.Fatalf("tracks = %#v", tracks)
	}
}

func TestArgsLocalM3U(t *testing.T) {
	dir := t.TempDir()
	// Write a local m3u that points at a dummy audio file.
	audio := filepath.Join(dir, "song.mp3")
	if err := os.WriteFile(audio, []byte(""), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	m3u := filepath.Join(dir, "pl.m3u")
	content := `#EXTM3U
#EXTINF:120,My Song
song.mp3
`
	if err := os.WriteFile(m3u, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got, err := Args([]string{m3u})
	if err != nil {
		t.Fatalf("Args: %v", err)
	}
	if len(got.Tracks) != 1 {
		t.Fatalf("got %d tracks, want 1", len(got.Tracks))
	}
	if got.Tracks[0].Title != "My Song" {
		t.Errorf("Title = %q, want My Song", got.Tracks[0].Title)
	}
}

func TestArgsLocalPLS(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.mp3")
	if err := os.WriteFile(audio, []byte(""), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	pls := filepath.Join(dir, "pl.pls")
	content := "[playlist]\nFile1=" + audio + "\nTitle1=Track 1\nLength1=60\nNumberOfEntries=1\nVersion=2\n"
	if err := os.WriteFile(pls, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got, err := Args([]string{pls})
	if err != nil {
		t.Fatalf("Args: %v", err)
	}
	if len(got.Tracks) != 1 {
		t.Fatalf("got %d tracks, want 1", len(got.Tracks))
	}
	if got.Tracks[0].Title != "Track 1" {
		t.Errorf("Title = %q, want Track 1", got.Tracks[0].Title)
	}
}

func TestArgsLocalPLSFileURI(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "my song.mp3")
	if err := os.WriteFile(audio, []byte(""), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	pls := filepath.Join(dir, "pl.pls")
	uriPath := filepath.ToSlash(audio)
	if filepath.VolumeName(audio) != "" {
		uriPath = "/" + uriPath
	}
	uri := (&url.URL{Scheme: "file", Path: uriPath}).String()
	content := "[playlist]\nFile1=" + uri + "\nTitle1=Track 1\nNumberOfEntries=1\nVersion=2\n"
	if err := os.WriteFile(pls, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got, err := Args([]string{pls})
	if err != nil {
		t.Fatalf("Args: %v", err)
	}
	if len(got.Tracks) != 1 || got.Tracks[0].Path != audio {
		t.Fatalf("tracks = %+v, want one track at %s", got.Tracks, audio)
	}
}

func TestArgsMissingFileErrors(t *testing.T) {
	// CollectAudioFiles stat's the path and Args wraps the os.Stat failure
	// into "scanning X: ..." — missing paths are surfaced, not swallowed.
	path := filepath.Join(t.TempDir(), "ghost.mp3")
	_, err := Args([]string{path})
	if err == nil {
		t.Error("Args for missing file should error")
	}
	if !strings.Contains(err.Error(), "scanning") {
		t.Errorf("error = %q, want to mention 'scanning'", err.Error())
	}
}

// writeFiles writes an empty file at each path and creates its folder.
func writeFiles(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// trackPaths returns the path of each track.
func trackPaths(tracks []playlist.Track) []string {
	paths := make([]string, len(tracks))
	for i, tr := range tracks {
		paths[i] = tr.Path
	}
	return paths
}

// Args says and logs why an argument or a folder in it gave no track.
func TestArgsReportsSkipped(t *testing.T) {
	dir := t.TempDir()
	file := func(name string) string { return filepath.Join(dir, name) }
	closeLog, err := applog.Init(file("cliamp.log"), applog.LevelWarn)
	if err != nil {
		t.Fatal(err)
	}
	defer closeLog()
	writeFiles(t, file("song.ape"), file("empty/cover.jpg"), file("empty.m3u"), file("album/1.mp3"), file("album/cover.jpg"), file("album/locked/2.mp3"))
	want := []string{
		"no playable audio in " + file("song.ape"),
		"no playable audio in " + file("empty"),
		"no playable audio in " + file("empty.m3u"),
	}
	// A folder without the read permission is readable for root and on Windows.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		if err := os.Chmod(file("album/locked"), 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(file("album/locked"), 0o755) })
		want = append(want, "open "+file("album/locked")+": permission denied")
	}

	got, err := Args([]string{file("song.ape"), file("empty"), file("empty.m3u"), file("album")})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Skipped, want) {
		t.Errorf("skipped = %q, want %q", got.Skipped, want)
	}
	log, err := os.ReadFile(file("cliamp.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, reason := range want {
		if !strings.Contains(string(log), strconv.Quote("resolve: "+reason)) {
			t.Errorf("log = %q, want %q", log, reason)
		}
	}
	if paths := trackPaths(got.Tracks); len(paths) == 0 || paths[0] != file("album/1.mp3") {
		t.Errorf("tracks = %q, want the song of the album", paths)
	}
}

// A playlist file between 2 songs does not move to the front.
func TestArgsKeepArgumentOrder(t *testing.T) {
	dir := t.TempDir()
	file := func(name string) string { return filepath.Join(dir, name) }
	writeFiles(t, file("intro.mp3"), file("lists/m3u.mp3"), file("album/1.mp3"), file("lists/pls.mp3"), file("outro.mp3"))
	for name, body := range map[string]string{
		"lists/a.m3u": "#EXTM3U\nm3u.mp3\n",
		"lists/b.pls": "[playlist]\nFile1=pls.mp3\n",
	} {
		if err := os.WriteFile(file(name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got, err := Args([]string{file("intro.mp3"), file("lists/a.m3u"), file("album"), file("lists/b.pls"), file("outro.mp3")})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{file("intro.mp3"), file("lists/m3u.mp3"), file("album/1.mp3"), file("lists/pls.mp3"), file("outro.mp3")}
	if paths := trackPaths(got.Tracks); !slices.Equal(paths, want) {
		t.Errorf("tracks = %q, want %q", paths, want)
	}
}

// Favorites, history and saved playlists store the path of a track. A path
// relative to the working directory names another file, or no file, when
// cliamp starts in another directory.
func TestArgsRelativePathsBecomeAbsolute(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "01.mp3"), filepath.Join(dir, "sub", "02.mp3")
	writeFiles(t, first, second)
	lists := map[string]string{
		"list.m3u": "01.mp3\n#EXTINF:3,Second\nsub/02.mp3\n",
		"list.pls": "[playlist]\nFile1=01.mp3\nFile2=sub/02.mp3\nTitle2=Second\n",
	}
	for name, content := range lists {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)

	tests := []struct {
		name string
		arg  string
		want []string
	}{
		{"file", "01.mp3", []string{first}},
		{"file with a dot", "./sub/../01.mp3", []string{first}},
		{"glob", "*.mp3", []string{first}},
		{"working directory", ".", []string{first, second}},
		{"folder", "sub", []string{second}},
		{"folder with a slash", "sub/", []string{second}},
		{"M3U file", "list.m3u", []string{first, second}},
		{"PLS file", "list.pls", []string{first, second}},
		{"absolute file", first, []string{first}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Args([]string{tt.arg})
			if err != nil {
				t.Fatalf("Args: %v", err)
			}
			if paths := trackPaths(got.Tracks); !slices.Equal(paths, tt.want) {
				t.Errorf("Args(%q) = %q, want %q", tt.arg, paths, tt.want)
			}
		})
	}

	t.Run("missing file keeps its text", func(t *testing.T) {
		_, err := Args([]string{"ghost.mp3"})
		if err == nil || !strings.Contains(err.Error(), "scanning ghost.mp3:") {
			t.Errorf("Args error = %v, want it to name ghost.mp3 as typed", err)
		}
	})
}

// The system follows ".." from the real folder, not from the name of a
// symbolic link. The absolute path must name the file that the user typed,
// also when a file with the same name sits next to the link.
func TestArgsRelativePathThroughSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows removes .. by name")
	}
	root := t.TempDir()
	disk, home := filepath.Join(root, "disk"), filepath.Join(root, "home")
	song, music := filepath.Join(disk, "a.mp3"), filepath.Join(disk, "music")
	nextToLink := filepath.Join(home, "b.mp3")
	writeFiles(t, song, filepath.Join(home, "a.mp3"), nextToLink)
	for name, content := range map[string]string{
		"list.m3u": "../a.mp3\n",
		"list.pls": "[playlist]\nFile1=../a.mp3\n",
		"next.m3u": "../b.mp3\n",
	} {
		writeFiles(t, filepath.Join(music, name))
		if err := os.WriteFile(filepath.Join(music, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(home, "link")
	if err := os.Symlink(music, link); err != nil {
		t.Skipf("symlink: %v", err)
	}

	tests := []struct {
		name, dir, arg, want string
	}{
		{"working directory is a link", link, "../a.mp3", song},
		{"glob from a link", link, "../a.*", song},
		{"link inside the path", home, "link/../a.mp3", song},
		{"M3U entry in a link", link, "list.m3u", song},
		{"PLS entry in a link", link, "list.pls", song},
		{"absolute M3U file in a link", root, filepath.Join(link, "list.m3u"), song},
		{"M3U entry next to the link", link, "next.m3u", nextToLink},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(tt.dir)
			got, err := Args([]string{tt.arg})
			if err != nil {
				t.Fatalf("Args: %v", err)
			}
			paths := trackPaths(got.Tracks)
			if len(paths) != 1 || !filepath.IsAbs(paths[0]) {
				t.Fatalf("Args(%q) = %q, want 1 absolute path", tt.arg, paths)
			}
			want, err := os.Stat(tt.want)
			if err != nil {
				t.Fatal(err)
			}
			if info, err := os.Stat(paths[0]); err != nil || !os.SameFile(info, want) {
				t.Errorf("Args(%q) = %q, want the file %s", tt.arg, paths[0], tt.want)
			}
		})
	}
}

// An ssh:// argument gives the track that "playlist create --ssh" saves: the
// title comes from the decoded name of the remote file, and the path stays. A
// file:// argument names a local file.
func TestArgsURIArguments(t *testing.T) {
	song := filepath.Join(t.TempDir(), "My #1 song.mp3")
	writeFiles(t, song)
	uriPath := filepath.ToSlash(song)
	if filepath.VolumeName(song) != "" {
		uriPath = "/" + uriPath
	}

	tests := []struct {
		name, arg, wantPath, wantTitle string
	}{
		{"ssh file", "ssh://nas/music/One%20Two.mp3", "ssh://nas/music/One%20Two.mp3", "One Two"},
		{"ssh file with a user and a port", "ssh://me@nas:2222/srv/Artist - Title.FLAC", "ssh://me@nas:2222/srv/Artist - Title.FLAC", "Title"},
		{"ssh file with a bare number sign", "ssh://nas/music/Song #1.mp3", "ssh://nas/music/Song #1.mp3", "Song #1"},
		{"Spotify track", "spotify:track:4uLU", "spotify:track:4uLU", "spotify:track:4uLU"},
		{"file URL", (&url.URL{Scheme: "file", Path: uriPath}).String(), song, "My #1 song"},
		{"file URL that is not encoded", "file://" + uriPath, song, "My #1 song"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Args([]string{tt.arg})
			if err != nil {
				t.Fatalf("Args(%q): %v", tt.arg, err)
			}
			if len(got.Tracks) != 1 || len(got.Pending) != 0 {
				t.Fatalf("Args(%q) = %+v, want 1 track", tt.arg, got)
			}
			track := got.Tracks[0]
			if track.Path != tt.wantPath || track.Title != tt.wantTitle || track.Stream {
				t.Errorf("track = path %q, title %q, stream %v, want path %q, title %q, stream false",
					track.Path, track.Title, track.Stream, tt.wantPath, tt.wantTitle)
			}
		})
	}
}

// A remote folder needs a scan over SSH, so the error names the command that
// does it. A URL that ssh cannot use fails before it gets to the queue.
func TestArgsRefusesSSHWithoutSong(t *testing.T) {
	tests := []struct{ arg, want string }{
		{"ssh://nas/music/album/", "cliamp playlist create NAME --ssh HOST DIR"},
		{"ssh://nas/music/list.m3u", "is not an audio file"},
		{"ssh://nas", "missing path"},
		{"ssh:///music/song.mp3", "missing host"},
		{"ssh://-oProxyCommand=x/song.mp3", "disallowed characters"},
	}
	for _, tt := range tests {
		t.Run(tt.arg, func(t *testing.T) {
			got, err := Args([]string{tt.arg})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Args(%q) = %+v, %v, want an error with %q", tt.arg, got.Tracks, err, tt.want)
			}
		})
	}
}

func TestScanTracksEmpty(t *testing.T) {
	got := scanTracks(nil)
	if got != nil {
		t.Errorf("scanTracks(nil) = %v, want nil", got)
	}
	got = scanTracks([]string{})
	if got != nil {
		t.Errorf("scanTracks(empty) = %v, want nil", got)
	}
}

func TestScanTracksPreservesOrder(t *testing.T) {
	dir := t.TempDir()
	paths := make([]string, 12) // more than workers = 8
	for i := range paths {
		paths[i] = filepath.Join(dir, "a.mp3")
	}

	tracks := scanTracks(paths)
	if len(tracks) != len(paths) {
		t.Fatalf("len = %d, want %d", len(tracks), len(paths))
	}
	for i, tr := range tracks {
		if tr.Path != paths[i] {
			t.Errorf("tracks[%d].Path = %q, want %q", i, tr.Path, paths[i])
		}
	}
}

// TestRemoteM3UKeepsFileOrder checks that expansion is order-preserving, which
// is what makes the startup playlist match the order cliamp renders. A sorted
// or reordered expansion would silently diverge from the pane.
func TestRemoteM3UKeepsFileOrder(t *testing.T) {
	const body = `#EXTM3U
#EXTINF:-1,Zulu
http://example.invalid/zulu/stream
#EXTINF:-1,Alpha
http://example.invalid/alpha/stream
#EXTINF:-1,Mike
http://example.invalid/mike/stream
`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/x-mpegurl")
		fmt.Fprint(w, body)
	}))
	defer srv.Close()

	tracks, err := Remote([]string{srv.URL + "/streams.m3u"})
	if err != nil {
		t.Fatalf("Remote error = %v", err)
	}

	want := []string{"Zulu", "Alpha", "Mike"}
	if len(tracks) != len(want) {
		t.Fatalf("got %d tracks, want %d", len(tracks), len(want))
	}
	for i, title := range want {
		if tracks[i].Title != title {
			t.Fatalf("track %d = %q, want %q (file order must survive)", i+1, tracks[i].Title, title)
		}
		if !tracks[i].Stream || !tracks[i].Realtime {
			t.Errorf("track %q: Stream=%v Realtime=%v, want both true for a live stream",
				title, tracks[i].Stream, tracks[i].Realtime)
		}
	}
}

// TestArgsLiteralPathWithGlobMetacharacters checks that a path which exists
// on disk resolves to itself, even when its brackets also match a sibling
// as a glob character class.
func TestArgsLiteralPathWithGlobMetacharacters(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{
		"Song [Live].mp3",
		"Song L.mp3",
		filepath.Join("Album [2001]", "a.mp3"),
		filepath.Join("Album 2", "b.mp3"),
	} {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(full, []byte(""), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}

	tests := []struct {
		name string
		arg  string
		want []string
	}{
		{"bracketed file", "Song [Live].mp3", []string{"Song [Live].mp3"}},
		{"bracketed folder", "Album [2001]", []string{filepath.Join("Album [2001]", "a.mp3")}},
		{"pattern still globs", "Song*.mp3", []string{"Song L.mp3", "Song [Live].mp3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Args([]string{filepath.Join(dir, tt.arg)})
			if err != nil {
				t.Fatalf("Args: %v", err)
			}
			var paths []string
			for _, tr := range got.Tracks {
				rel, err := filepath.Rel(dir, tr.Path)
				if err != nil {
					t.Fatalf("Rel: %v", err)
				}
				paths = append(paths, rel)
			}
			if !slices.Equal(paths, tt.want) {
				t.Errorf("tracks = %q, want %q", paths, tt.want)
			}
		})
	}
}
