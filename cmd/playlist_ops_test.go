package cmd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/bjarneo/cliamp/external/radio"
	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/playlist"
)

// captureStdout runs fn with os.Stdout redirected to a buffer and returns what
// was written.
func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	old := os.Stdout
	os.Stdout = w

	done := make(chan struct{})
	var buf bytes.Buffer
	go func() {
		_, _ = io.Copy(&buf, r)
		close(done)
	}()

	runErr := fn()
	w.Close()
	<-done
	os.Stdout = old
	return buf.String(), runErr
}

func writeAudioFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte{}, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}

func setupTestEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return home
}

func TestPlaylistListEmpty(t *testing.T) {
	setupTestEnv(t)

	out, err := captureStdout(t, PlaylistList)
	if err != nil {
		t.Fatalf("PlaylistList: %v", err)
	}
	// Favorites always appears as a virtual playlist even when empty.
	if !strings.Contains(out, "Favorites") {
		t.Errorf("output = %q, want Favorites virtual playlist to appear", out)
	}
}

func TestPlaylistCreateAndList(t *testing.T) {
	home := setupTestEnv(t)
	audioDir := filepath.Join(home, "music")
	writeAudioFile(t, filepath.Join(audioDir, "song1.mp3"))
	writeAudioFile(t, filepath.Join(audioDir, "song2.flac"))

	// Create
	out, err := captureStdout(t, func() error {
		return PlaylistCreate("mymix", []string{audioDir}, "", nil)
	})
	if err != nil {
		t.Fatalf("PlaylistCreate: %v", err)
	}
	if !strings.Contains(out, "Created playlist") {
		t.Errorf("create output = %q, want 'Created playlist'", out)
	}

	// List
	out, err = captureStdout(t, PlaylistList)
	if err != nil {
		t.Fatalf("PlaylistList: %v", err)
	}
	if !strings.Contains(out, "mymix") {
		t.Errorf("list output = %q, want to mention 'mymix'", out)
	}
	if !strings.Contains(out, "2 tracks") {
		t.Errorf("list output = %q, want '2 tracks'", out)
	}
}

// The files of a folder have the same order when the playlist lists them and
// when it has the folder as a source.
func TestPlaylistOrderOfFolder(t *testing.T) {
	setupTestEnv(t)
	dir := t.TempDir()
	want := []string{"apple", "Track 1", "Track 2", "Track 10", "Zebra"}
	for _, title := range want {
		writeAudioFile(t, filepath.Join(dir, title+".mp3"))
	}
	prov, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []struct {
		name        string
		files, dirs []string
	}{
		{name: "Files", files: []string{dir}},
		{name: "Source", dirs: []string{dir}},
	} {
		if _, err := captureStdout(t, func() error { return PlaylistCreate(source.name, source.files, "", source.dirs) }); err != nil {
			t.Fatal(err)
		}
		tracks, err := prov.Tracks(source.name)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, track := range tracks {
			got = append(got, track.Title)
		}
		if !slices.Equal(got, want) {
			t.Errorf("playlist %s holds %q, want %q", source.name, got, want)
		}
	}
}

func TestPlaylistCreateNoAudio(t *testing.T) {
	home := setupTestEnv(t)
	emptyDir := filepath.Join(home, "empty")
	if err := os.MkdirAll(emptyDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	err := PlaylistCreate("nothing", []string{emptyDir}, "", nil)
	if err == nil {
		t.Fatal("PlaylistCreate with no audio should error")
	}
	if !strings.Contains(err.Error(), "no audio") {
		t.Errorf("error = %q, want to mention 'no audio'", err.Error())
	}
}

// A URL is not a path below the current directory.
func TestPlaylistCreateAndAddRefuseURL(t *testing.T) {
	setupTestEnv(t)
	if _, err := captureStdout(t, func() error { return PlaylistCreate("Old", nil, "", nil) }); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{"http://127.0.0.1:9/song.mp3", "https://127.0.0.1:9/live", "ssh://nas/music/song.mp3", "file:///music/song.mp3", "ytsearch:lofi"} {
		want := url + " is a URL"
		if err := PlaylistCreate("Web", []string{url}, "", nil); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("PlaylistCreate(%s) error = %v, want %q", url, err, want)
		}
		if err := PlaylistAdd("Old", []string{url}, nil); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("PlaylistAdd(%s) error = %v, want %q", url, err, want)
		}
	}
	prov, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	if prov.Exists("Web") {
		t.Error("the refused command created a playlist")
	}
}

func TestPlaylistCreateEmpty(t *testing.T) {
	setupTestEnv(t)

	out, err := captureStdout(t, func() error {
		return PlaylistCreate("empty", nil, "", nil)
	})
	if err != nil {
		t.Fatalf("PlaylistCreate empty: %v", err)
	}
	if !strings.Contains(out, "Created empty playlist") {
		t.Fatalf("output = %q, want empty playlist confirmation", out)
	}
	out, err = captureStdout(t, func() error { return PlaylistShow("empty", false) })
	if err != nil {
		t.Fatalf("PlaylistShow empty: %v", err)
	}
	if !strings.Contains(out, "is empty") {
		t.Fatalf("show output = %q, want empty message", out)
	}
}

func TestPlaylistCreateDuplicate(t *testing.T) {
	home := setupTestEnv(t)
	audio := filepath.Join(home, "a.mp3")
	writeAudioFile(t, audio)

	if err := PlaylistCreate("dup", []string{audio}, "", nil); err != nil {
		t.Fatalf("first PlaylistCreate: %v", err)
	}
	err := PlaylistCreate("dup", []string{audio}, "", nil)
	if err == nil {
		t.Error("duplicate create should error")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("error = %q, want to mention 'already exists'", err.Error())
	}
}

func TestPlaylistAddAppends(t *testing.T) {
	home := setupTestEnv(t)
	a := filepath.Join(home, "a.mp3")
	b := filepath.Join(home, "b.mp3")
	writeAudioFile(t, a)
	writeAudioFile(t, b)

	if err := PlaylistCreate("mix", []string{a}, "", nil); err != nil {
		t.Fatalf("PlaylistCreate: %v", err)
	}

	if err := PlaylistAdd("mix", []string{b}, nil); err != nil {
		t.Fatalf("PlaylistAdd: %v", err)
	}

	out, _ := captureStdout(t, func() error { return PlaylistShow("mix", false) })
	if !strings.Contains(out, "2 tracks") {
		t.Errorf("Show output = %q, want '2 tracks' after add", out)
	}
}

func TestPlaylistAddSkipsDuplicates(t *testing.T) {
	home := setupTestEnv(t)
	a := filepath.Join(home, "a.mp3")
	b := filepath.Join(home, "b.mp3")
	writeAudioFile(t, a)
	writeAudioFile(t, b)

	if err := PlaylistCreate("mix", []string{a, b}, "", nil); err != nil {
		t.Fatalf("PlaylistCreate: %v", err)
	}
	for want, paths := range map[string][]string{"1 duplicate skipped": {a}, "2 duplicates skipped": {a, b}} {
		out, err := captureStdout(t, func() error { return PlaylistAdd("mix", paths, nil) })
		if err != nil {
			t.Fatalf("PlaylistAdd duplicate: %v", err)
		}
		if !strings.Contains(out, "0 tracks") || !strings.Contains(out, want) {
			t.Errorf("output = %q, want %q", out, want)
		}
	}
}

func TestPlaylistAddNonExistent(t *testing.T) {
	home := setupTestEnv(t)
	a := filepath.Join(home, "a.mp3")
	writeAudioFile(t, a)

	err := PlaylistAdd("ghost", []string{a}, nil)
	if err == nil {
		t.Error("PlaylistAdd on non-existent playlist should error")
	}
}

func TestPlaylistShowEmpty(t *testing.T) {
	setupTestEnv(t)
	err := PlaylistShow("ghost", false)
	if err == nil {
		t.Error("PlaylistShow of missing playlist should error")
	}
}

func TestPlaylistShowJSON(t *testing.T) {
	home := setupTestEnv(t)
	audio := filepath.Join(home, "a.mp3")
	writeAudioFile(t, audio)
	if err := PlaylistCreate("mix", []string{audio}, "", nil); err != nil {
		t.Fatalf("PlaylistCreate: %v", err)
	}

	out, err := captureStdout(t, func() error { return PlaylistShow("mix", true) })
	if err != nil {
		t.Fatalf("PlaylistShow JSON: %v", err)
	}
	if !strings.HasPrefix(strings.TrimSpace(out), "[") {
		t.Errorf("JSON output should start with '[': %s", out)
	}
	if !strings.Contains(out, "\"path\"") {
		t.Errorf("JSON output should contain 'path' key: %s", out)
	}
}

// The JSON output names the disc from the second disc on, as the file does.
func TestPlaylistShowJSONNamesTheDisc(t *testing.T) {
	setupTestEnv(t)
	p, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SavePlaylist("live", []playlist.Track{{Path: "/1.mp3", TrackNumber: 1}, {Path: "/2.mp3", TrackNumber: 1, DiscNumber: 2}}); err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, func() error { return PlaylistShow("live", true) })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out, `"disc_number"`) != 1 || !strings.Contains(out, `"disc_number": 2`) {
		t.Errorf("output = %s, want the disc of the second track only", out)
	}
}

func TestPlaylistRemove(t *testing.T) {
	home := setupTestEnv(t)
	a := filepath.Join(home, "a.mp3")
	b := filepath.Join(home, "b.mp3")
	writeAudioFile(t, a)
	writeAudioFile(t, b)
	if err := PlaylistCreate("mix", []string{a, b}, "", nil); err != nil {
		t.Fatalf("PlaylistCreate: %v", err)
	}

	if err := PlaylistRemove("mix", 1); err != nil {
		t.Fatalf("PlaylistRemove: %v", err)
	}

	out, _ := captureStdout(t, func() error { return PlaylistShow("mix", false) })
	if !strings.Contains(out, "(1 track)") {
		t.Errorf("output = %q, want 1 track after remove", out)
	}
	out, _ = captureStdout(t, PlaylistList)
	if !strings.HasSuffix(out, "mix        1 track\n") {
		t.Errorf("list = %q, want 1 track in mix", out)
	}
}

// The number in an error is the number of the --index option, which counts
// from 1.
func TestPlaylistIndexOutOfRange(t *testing.T) {
	home := setupTestEnv(t)
	a := filepath.Join(home, "a.mp3")
	writeAudioFile(t, a)
	if err := PlaylistCreate("mix", []string{a}, "", nil); err != nil {
		t.Fatalf("PlaylistCreate: %v", err)
	}
	for _, command := range []struct {
		name string
		run  func(string, int) error
	}{{"remove", PlaylistRemove}, {"favorite", PlaylistFavorite}} {
		for _, tt := range []struct {
			index int
			want  string
			usage bool
		}{
			{999, `track 999 is out of range: "mix" has 1 track`, false},
			{2, `track 2 is out of range: "mix" has 1 track`, false},
			{0, "invalid --index 0: give a number from 1", true},
		} {
			err := command.run("mix", tt.index)
			if err == nil || err.Error() != tt.want || errors.As(err, new(*UsageError)) != tt.usage {
				t.Errorf("%s --index %d = %v, want %q, usage error %v", command.name, tt.index, err, tt.want, tt.usage)
			}
		}
	}
}

func TestPlaylistDelete(t *testing.T) {
	home := setupTestEnv(t)
	audio := filepath.Join(home, "a.mp3")
	writeAudioFile(t, audio)
	if err := PlaylistCreate("todelete", []string{audio}, "", nil); err != nil {
		t.Fatalf("PlaylistCreate: %v", err)
	}

	if err := PlaylistDelete("todelete"); err != nil {
		t.Fatalf("PlaylistDelete: %v", err)
	}

	out, _ := captureStdout(t, PlaylistList)
	if strings.Contains(out, "todelete") {
		t.Errorf("after delete, List output still contains 'todelete': %s", out)
	}
}

func TestPlaylistDeleteMissing(t *testing.T) {
	setupTestEnv(t)
	err := PlaylistDelete("ghost")
	if err == nil {
		t.Error("PlaylistDelete on missing playlist should error")
	}
}

func TestPlaylistRename(t *testing.T) {
	home := setupTestEnv(t)
	a := filepath.Join(home, "a.mp3")
	writeAudioFile(t, a)
	if err := PlaylistCreate("old", []string{a}, "", nil); err != nil {
		t.Fatalf("PlaylistCreate: %v", err)
	}
	if err := PlaylistRename("old", "new"); err != nil {
		t.Fatalf("PlaylistRename: %v", err)
	}
	if err := PlaylistShow("new", false); err != nil {
		t.Fatalf("renamed playlist missing: %v", err)
	}
	if err := PlaylistShow("old", false); err == nil {
		t.Fatal("old playlist should no longer exist")
	}
}

func TestPlaylistCopyKeepsSourcesOrFreezesTracks(t *testing.T) {
	home := setupTestEnv(t)
	dir := filepath.Join(home, "music")
	writeAudioFile(t, filepath.Join(dir, "a.mp3"))
	p, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.CreateDirPlaylist("Source", []string{dir}); err != nil {
		t.Fatal(err)
	}
	if err := PlaylistCopy("Source", "Live", false); err != nil {
		t.Fatal(err)
	}
	if err := PlaylistCopy("Source", "Static", true); err != nil {
		t.Fatal(err)
	}
	writeAudioFile(t, filepath.Join(dir, "b.mp3"))
	if err := PlaylistCopy("Source", "Static", false); err == nil {
		t.Fatal("copy overwrote an existing destination")
	}
	for _, name := range []string{"Source", "Live", "Static"} {
		tracks, err := p.Tracks(name)
		if err != nil {
			t.Fatal(err)
		}
		if name == "Static" {
			if len(tracks) != 1 || tracks[0].DirSourced {
				t.Fatalf("snapshot: %+v", tracks)
			}
		} else if len(tracks) != 2 || !tracks[0].DirSourced {
			t.Fatalf("%s: %+v", name, tracks)
		}
	}
	for _, name := range []string{"Nope", "a/b"} {
		if err := PlaylistCopy(name, "New", false); err == nil || err.Error() != fmt.Sprintf("copy playlist: playlist %q not found", name) {
			t.Errorf("copy of %q = %v, want not found", name, err)
		}
	}
}

func TestPlaylistDedupeAndSort(t *testing.T) {
	home := setupTestEnv(t)
	a := filepath.Join(home, "a.mp3")
	b := filepath.Join(home, "b.mp3")
	writeAudioFile(t, a)
	writeAudioFile(t, b)
	if err := PlaylistCreate("mix", nil, "", nil); err != nil {
		t.Fatalf("PlaylistCreate empty: %v", err)
	}
	p, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SavePlaylist("mix", []playlist.Track{{Path: b, Title: "B"}, {Path: a, Title: "A"}, {Path: a, Title: "A dup"}}); err != nil {
		t.Fatalf("SavePlaylist: %v", err)
	}
	out, err := captureStdout(t, func() error { return PlaylistDedupe("mix") })
	if err != nil || !strings.Contains(out, `Removed 1 duplicate track from "mix".`) {
		t.Fatalf("PlaylistDedupe = %v, output %q", err, out)
	}
	if err := PlaylistSort("mix", "title"); err != nil {
		t.Fatalf("PlaylistSort: %v", err)
	}
	tracks, err := p.Tracks("mix")
	if err != nil {
		t.Fatalf("Tracks: %v", err)
	}
	if len(tracks) != 2 || tracks[0].Title != "A" || tracks[1].Title != "B" {
		t.Fatalf("tracks after dedupe/sort = %+v", tracks)
	}
}

// writeTaggedFile writes a file with an ID3v2.3 tag that holds the text frames
// in id, value pairs.
func writeTaggedFile(t *testing.T, path string, fields ...string) {
	t.Helper()
	var frames []byte
	for i := 0; i+1 < len(fields); i += 2 {
		frames = append(frames, fields[i]...)
		frames = append(frames, 0, 0, 0, byte(len(fields[i+1])+1), 0, 0, 0)
		frames = append(frames, fields[i+1]...)
	}
	n := len(frames)
	data := append([]byte{'I', 'D', '3', 3, 0, 0, 0, 0, byte(n>>7) & 0x7f, byte(n) & 0x7f}, frames...)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// The tracks of 2 discs must not mix. The disc tag gives their order. Files
// without this tag keep the order of their paths.
func TestPlaylistKeepsDiscsApart(t *testing.T) {
	tests := []struct {
		name  string
		discs map[string]string // disc tag of each folder
		want  []string
	}{
		{"disc tags", map[string]string{"bonus": "2/2", "main": "1/2"}, []string{"main1", "main2", "bonus1", "bonus2"}},
		{"disc tag on the second disc only", map[string]string{"bonus": "2", "main": ""}, []string{"main1", "main2", "bonus1", "bonus2"}},
		{"no disc tags", map[string]string{"cd1": "", "cd2": ""}, []string{"cd11", "cd12", "cd21", "cd22"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := setupTestEnv(t)
			album := filepath.Join(home, "Live")
			for folder, disc := range tt.discs {
				for _, number := range []string{"1", "2"} {
					fields := []string{"TIT2", folder + number, "TPE1", "Artist", "TALB", "Live", "TRCK", number}
					if disc != "" {
						fields = append(fields, "TPOS", disc)
					}
					writeTaggedFile(t, filepath.Join(album, folder, number+".mp3"), fields...)
				}
			}
			if err := PlaylistCreate("created", []string{album}, "", nil); err != nil {
				t.Fatal(err)
			}
			if err := PlaylistCreate("added", nil, "", nil); err != nil {
				t.Fatal(err)
			}
			if err := PlaylistAdd("added", []string{album}, nil); err != nil {
				t.Fatal(err)
			}
			p, err := newProvider()
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"created", "added"} {
				tracks, err := p.Tracks(name)
				if err != nil {
					t.Fatal(err)
				}
				var titles []string
				for _, track := range tracks {
					titles = append(titles, track.Title)
				}
				if !slices.Equal(titles, tt.want) {
					t.Errorf("%s = %v, want %v", name, titles, tt.want)
				}
			}
		})
	}
}

// An album without disc tags keeps the order of its paths. The other albums
// still get the order of their tags.
func TestPlaylistCreateSortsTheOtherAlbums(t *testing.T) {
	home := setupTestEnv(t)
	for _, file := range [][4]string{ // path, title, album and track number
		{"live/cd1/1.mp3", "live 1-1", "Live", "1"},
		{"live/cd1/2.mp3", "live 1-2", "Live", "2"},
		{"live/cd2/1.mp3", "live 2-1", "Live", "1"},
		{"live/cd2/2.mp3", "live 2-2", "Live", "2"},
		{"studio/10.mp3", "studio 10", "Studio", "10"},
		{"studio/9.mp3", "studio 9", "Studio", "9"},
		{"demo/1.mp3", "demo 1", "A Demo", "1"},
	} {
		writeTaggedFile(t, filepath.Join(home, "Music", file[0]), "TIT2", file[1], "TPE1", "Artist", "TALB", file[2], "TRCK", file[3])
	}
	if err := PlaylistCreate("all", []string{filepath.Join(home, "Music")}, "", nil); err != nil {
		t.Fatal(err)
	}
	p, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	tracks, err := p.Tracks("all")
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, track := range tracks {
		titles = append(titles, track.Title)
	}
	if want := []string{"demo 1", "live 1-1", "live 1-2", "live 2-1", "live 2-2", "studio 9", "studio 10"}; !slices.Equal(titles, want) {
		t.Errorf("order = %v, want %v", titles, want)
	}
}

// A sort of a saved playlist reads the disc numbers from the file.
func TestPlaylistSortKeepsDiscsApart(t *testing.T) {
	setupTestEnv(t)
	p, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SavePlaylist("live", []playlist.Track{
		{Path: "/a/2.mp3", Title: "a2", Album: "Live", TrackNumber: 2, DiscNumber: 2},
		{Path: "/z/2.mp3", Title: "z2", Album: "Live", TrackNumber: 2},
		{Path: "/a/1.mp3", Title: "a1", Album: "Live", TrackNumber: 1, DiscNumber: 2},
		{Path: "/z/1.mp3", Title: "z1", Album: "Live", TrackNumber: 1},
	}); err != nil {
		t.Fatal(err)
	}
	for _, by := range []string{"album", "track", "artist+album"} {
		if err := PlaylistSort("live", by); err != nil {
			t.Fatal(err)
		}
		tracks, err := p.Tracks("live")
		if err != nil {
			t.Fatal(err)
		}
		if len(tracks) != 4 || tracks[0].Title != "z1" || tracks[1].Title != "z2" || tracks[2].Title != "a1" || tracks[3].Title != "a2" {
			t.Errorf("order by %s = %+v, want z1, z2, a1, a2", by, tracks)
		}
	}
}

// The write commands change a playlist in one locked update. A command
// that finds nothing to change, or that fails, leaves the file as it is.
func TestPlaylistWriteCommandsLeaveTheFileAlone(t *testing.T) {
	tests := []struct {
		name    string
		run     func() error
		wantErr bool
	}{
		{name: "dedupe without duplicates", run: func() error { return PlaylistDedupe("mix") }},
		{name: "sort by an unknown key", run: func() error { return PlaylistSort("mix", "color") }, wantErr: true},
		{name: "dedupe of Recently Played", run: func() error { return PlaylistDedupe("Recently Played") }, wantErr: true},
		{name: "sort of Favorites", run: func() error { return PlaylistSort("Favorites", "title") }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := setupTestEnv(t)
			p, err := newProvider()
			if err != nil {
				t.Fatal(err)
			}
			if err := p.SavePlaylist("mix", []playlist.Track{{Path: filepath.Join(home, "b.mp3"), Title: "B"}, {Path: filepath.Join(home, "a.mp3"), Title: "A"}}); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(home, ".config", "cliamp", "playlists")
			before, err := os.ReadFile(filepath.Join(dir, "mix.toml"))
			if err != nil {
				t.Fatal(err)
			}

			if err := tt.run(); (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want an error %v", err, tt.wantErr)
			}
			after, err := os.ReadFile(filepath.Join(dir, "mix.toml"))
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(before) {
				t.Fatalf("mix.toml changed:\n%s", after)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 {
				t.Fatalf("playlist files = %v, want only mix.toml", entries)
			}
		})
	}
}

// TestPlaylistDoctorFixPrunesMissing checks that --fix prunes missing files
// from playlist files. It reports a missing favorite, but the virtual
// Favorites playlist does not stop the prune of the other playlists.
func TestPlaylistDoctorFixPrunesMissing(t *testing.T) {
	tests := []struct {
		name            string
		doctor          string // playlist name for doctor; "" checks all
		missingFavorite bool
		wantErr         bool
	}{
		{name: "one playlist", doctor: "mix"},
		{name: "all playlists", doctor: ""},
		{name: "all playlists with a missing favorite", doctor: "", missingFavorite: true},
		{name: "favorites by name", doctor: favorites.PlaylistName, missingFavorite: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := setupTestEnv(t)
			a := filepath.Join(home, "a.mp3")
			missing := filepath.Join(home, "missing.mp3")
			writeAudioFile(t, a)
			p, err := newProvider()
			if err != nil {
				t.Fatal(err)
			}
			if err := p.SavePlaylist("mix", []playlist.Track{{Path: a, Title: "A"}, {Path: missing, Title: "Missing"}}); err != nil {
				t.Fatalf("SavePlaylist: %v", err)
			}
			if tt.missingFavorite {
				if _, err := favorites.New().Toggle(playlist.Track{Path: missing, Title: "Missing"}); err != nil {
					t.Fatalf("Toggle: %v", err)
				}
			}
			out, err := captureStdout(t, func() error { return PlaylistDoctor(tt.doctor, true) })
			if err != nil {
				t.Fatalf("PlaylistDoctor: %v", err)
			}
			wantMix := 1
			if tt.doctor == favorites.PlaylistName {
				wantMix = 2
			}
			tracks, err := p.Tracks("mix")
			if err != nil {
				t.Fatalf("Tracks: %v", err)
			}
			if len(tracks) != wantMix || tracks[0].Path != a {
				t.Fatalf("mix after doctor = %+v, want %d tracks", tracks, wantMix)
			}
			if !tt.missingFavorite {
				return
			}
			if !strings.Contains(out, "[Favorites] missing: "+missing) {
				t.Errorf("output = %q, want the missing favorite", out)
			}
			favs, err := p.Tracks(favorites.PlaylistName)
			if err != nil {
				t.Fatalf("Tracks(Favorites): %v", err)
			}
			if len(favs) != 1 {
				t.Errorf("favorites after doctor = %+v, want the missing favorite kept", favs)
			}
		})
	}
}

// TestPlaylistDoctorKeepsUnavailableFolders checks that --fix keeps the tracks
// of an unmounted drive. Its folder is missing or its mount point is empty.
func TestPlaylistDoctorKeepsUnavailableFolders(t *testing.T) {
	home := setupTestEnv(t)
	at := func(elem ...string) string { return filepath.Join(append([]string{home}, elem...)...) }
	for _, dir := range []string{"mount", "hidden", "music"} {
		if err := os.Mkdir(at(dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeAudioFile(t, at("hidden", ".keep"))
	writeAudioFile(t, at("music", "a.mp3"))
	stay := []string{
		at("gone", "Artist", "Album", "one.mp3"), // no folder
		at("mount", "two.mp3"),                   // an empty mount point
		at("hidden", "three.mp3"),                // a mount point with a hidden file
	}
	if err := os.Symlink(at("gone", "four.mp3"), at("music", "four.mp3")); err != nil {
		t.Logf("no symlinks: %v", err)
	} else {
		stay = append(stay, at("music", "four.mp3")) // a link to the drive
	}
	deleted := at("music", "deleted.mp3")
	tracks := []playlist.Track{{Path: at("music", "a.mp3")}, {Path: deleted}}
	for _, path := range stay {
		tracks = append(tracks, playlist.Track{Path: path})
	}
	p, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SavePlaylist("mix", tracks); err != nil {
		t.Fatal(err)
	}
	if err := p.SavePlaylist("drive", tracks[2:]); err != nil {
		t.Fatal(err)
	}

	for _, fix := range []bool{false, true} {
		kept := func(name string) string {
			return "  [" + name + "] kept unavailable file: " + strings.Join(stay, "\n  ["+name+"] kept unavailable file: ") + "\n"
		}
		want := kept("drive") + "  [mix] missing: " + deleted + "\n" + kept("mix")
		if fix {
			want += fmt.Sprintf("Pruned 1 missing track from \"mix\".\nKept %d unavailable files. Their folders are missing or empty, as on a disconnected drive. To remove one, run cliamp playlist remove \"Name\" --index N.\n", 2*len(stay))
		}
		out, err := captureStdout(t, func() error { return PlaylistDoctor("", fix) })
		if err != nil || out != want {
			t.Errorf("doctor with fix %v: %v, output:\n%swant:\n%s", fix, err, out, want)
		}
	}

	if err := p.SavePlaylist("one", tracks[2:3]); err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, func() error { return PlaylistDoctor("one", true) })
	if want := "Kept 1 unavailable file. Its folder is missing or empty"; err != nil || !strings.Contains(out, want) {
		t.Errorf("doctor of 1 file: %v, output:\n%swant %q", err, out, want)
	}

	for name, want := range map[string][]string{"mix": append([]string{at("music", "a.mp3")}, stay...), "drive": stay} {
		tracks, err := p.Tracks(name)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, track := range tracks {
			got = append(got, track.Path)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s after doctor --fix = %q, want %q", name, got, want)
		}
	}
}

// A tag, a file name or a saved title can hold escape codes. The commands
// print the text without them, and --json keeps it.
func TestLibraryCommandsPrintNoControlCharacters(t *testing.T) {
	const hostile = "\x1b]52;c;cHduZWQ=\x07\x1b[2J\u0085\nend"
	home := setupTestEnv(t)
	p, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	pathHostile := hostile
	if runtime.GOOS == "windows" {
		// Windows rejects low control characters in paths. Keep a C1 control
		// character in the path, and the full escape sequences in the tags.
		pathHostile = "\u0085end"
	}
	track := playlist.Track{Path: filepath.Join(home, "gone"+pathHostile, "a.mp3"), Title: "Song" + hostile, Artist: "Artist" + hostile}
	deleted := playlist.Track{Path: filepath.Join(home, "deleted"+pathHostile+".mp3"), Title: "Deleted"}
	mix := []playlist.Track{track, track, deleted}
	if err := p.SavePlaylist("mix", mix); err != nil {
		t.Fatal(err)
	}
	// cliamp refuses such a playlist name, but a copied file can have it.
	name, dirs := "mix", "has no directory sources"
	if runtime.GOOS != "windows" {
		name, dirs = "evil"+hostile, "absent (recursive)\n"
		dir, err := appdir.Dir()
		if err != nil {
			t.Fatal(err)
		}
		data := "[[dir]]\npath = \"" + home + "/absent\x1b[2J\"\n[[track]]\npath = \"song\x1b[2J.mp3\"\ntitle = \"Song\x1b[2J\"\n"
		if err := os.WriteFile(filepath.Join(dir, "playlists", name+".toml"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeAudioFile(t, filepath.Join(home, "a.mp3"))

	for _, tt := range []struct {
		name string
		run  func() error
		want string
	}{
		{"list", PlaylistList, strings.TrimSuffix(name, hostile)},
		{"show", func() error { return PlaylistShow("mix", false) }, "Artist end - Song end\n"},
		{"show a hostile name", func() error { return PlaylistShow(name, false) }, "Playlist: " + strings.ReplaceAll(name, hostile, " end") + " ("},
		{"dirs", func() error { return PlaylistDirs(name) }, dirs},
		{"doctor", func() error { return PlaylistDoctor("", false) }, "] kept unavailable file: "},
		{"dedupe", func() error { return PlaylistDedupe("mix") }, "removed duplicate: "},
		{"doctor with fix", func() error { return PlaylistDoctor("mix", true) }, "] missing: "},
		{"add a favorite", func() error { return PlaylistFavorite("mix", 1) }, "♥ Artist"},
		{"list the favorites", PlaylistFavorites, "♥ 1. Artist"},
		{"remove a favorite", func() error { return PlaylistFavorite("mix", 1) }, "Removed ♥ Artist"},
		{"history", func() error {
			return writeHistory(os.Stdout, []history.Entry{{Track: track, PlayedAt: time.Now()}}, false, time.Now())
		}, "Artist"},
		{"radio", func() error {
			fmt.Print(statsReport(radio.Summary{
				Channels:  []radio.ChannelSummary{{Name: "Lofi" + hostile, Listeners: 2}},
				Countries: []radio.CountryCount{{Name: "Norway" + hostile, Count: 2}},
			}))
			return nil
		}, "Norway"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, err := captureStdout(t, tt.run)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, tt.want) {
				t.Errorf("output = %q, want %q in it", out, tt.want)
			}
			if strings.ContainsFunc(out, func(r rune) bool { return r != '\n' && unicode.IsControl(r) }) {
				t.Errorf("output has a control character: %q", out)
			}
		})
	}

	out, err := captureStdout(t, func() error { return PlaylistShow("mix", true) })
	if err != nil {
		t.Fatal(err)
	}
	var tracks []struct{ Path, Title, Artist string }
	if err := json.Unmarshal([]byte(out), &tracks); err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 1 || tracks[0].Path != track.Path || tracks[0].Title != track.Title || tracks[0].Artist != track.Artist {
		t.Errorf("playlist show --json = %+v, want the exact text of %+v", tracks, track)
	}
}

func TestPlaylistImportExportM3U(t *testing.T) {
	home := setupTestEnv(t)
	a := filepath.Join(home, "a.mp3")
	writeAudioFile(t, a)
	m3u := filepath.Join(home, "mix.m3u")
	if err := os.WriteFile(m3u, []byte("#EXTM3U\n#EXTINF:12,Song\na.mp3\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := PlaylistImport(m3u, "imported"); err != nil {
		t.Fatalf("PlaylistImport: %v", err)
	}
	out, err := captureStdout(t, func() error { return PlaylistExport("imported", "m3u", "") })
	if err != nil {
		t.Fatalf("PlaylistExport: %v", err)
	}
	if !strings.Contains(out, "#EXTM3U") || !strings.Contains(out, a) {
		t.Fatalf("export output = %q, want M3U with resolved path", out)
	}
}

// A PLS entry without a value is not a track. A saved track without a path makes
// cliamp refuse each later edit of the playlist.
func TestPlaylistImportSkipsEmptyPLSEntries(t *testing.T) {
	home := setupTestEnv(t)
	pls := filepath.Join(home, "mix.pls")
	if err := os.WriteFile(pls, []byte("[playlist]\nFile1=https://media.example.com/a.mp3\nFile2=\nNumberOfEntries=2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := PlaylistImport(pls, "mix"); err != nil {
		t.Fatal(err)
	}
	prov, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	if err := prov.AddTrack("mix", playlist.Track{Path: "https://media.example.com/b.mp3"}); err != nil {
		t.Fatalf("edit after the import: %v", err)
	}
	if tracks, err := prov.Tracks("mix"); err != nil || len(tracks) != 2 {
		t.Errorf("tracks = %+v, %v, want 2", tracks, err)
	}
}

// An export writes a new file and then puts it in the place of the old one. A
// failed write thus keeps the old playlist. The second name of the old file shows
// whether the export wrote into it.
func TestPlaylistExportReplacesTheFile(t *testing.T) {
	for _, format := range []string{"m3u", "pls"} {
		t.Run(format, func(t *testing.T) {
			home := setupTestEnv(t)
			prov, err := newProvider()
			if err != nil {
				t.Fatal(err)
			}
			if err := prov.CreateTrackPlaylist("web", []playlist.Track{{Path: "https://media.example.com/song.mp3", Title: "Song"}}); err != nil {
				t.Fatal(err)
			}
			file, old := filepath.Join(home, "web."+format), filepath.Join(home, "old")
			if err := os.WriteFile(file, []byte("last export"), 0o640); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(file, old); err != nil {
				t.Skipf("no hard links here: %v", err)
			}
			if err := PlaylistExport("web", format, file); err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(old); err != nil || string(data) != "last export" {
				t.Errorf("old file = %q, %v, want its content unchanged", data, err)
			}
			if data, err := os.ReadFile(file); err != nil || !strings.Contains(string(data), "song.mp3") {
				t.Errorf("export = %q, %v, want the track", data, err)
			}
			info, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" && info.Mode().Perm() != 0o640 {
				t.Errorf("mode of the export = %v, want 0640 as before", info.Mode())
			}
		})
	}
}

// An export and an import keep a station live and a web song not live, also
// when the length of the song is unknown.
func TestPlaylistExportImportKeepsLive(t *testing.T) {
	const (
		station  = "https://radio.example.com/stream"
		song     = "https://media.example.com/song.mp3"
		download = "https://media.example.com/download?id=7"
	)
	tests := []struct {
		format string
		tracks []playlist.Track
	}{
		{"m3u", []playlist.Track{
			{Path: station, Title: "Station", Stream: true, Realtime: true},
			{Path: song, Title: "Song", Stream: true},
			{Path: download, Title: "Download", Stream: true, DurationSecs: 180},
		}},
		{"pls", []playlist.Track{
			{Path: station, Title: "Station", Stream: true, Realtime: true},
			{Path: song, Title: "Song", Stream: true},
			{Path: download, Title: "Download", Stream: true, DurationSecs: 180},
			{Path: download, Title: "Download of unknown length", Stream: true},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.format, func(t *testing.T) {
			home := setupTestEnv(t)
			prov, err := newProvider()
			if err != nil {
				t.Fatal(err)
			}
			if err := prov.CreateTrackPlaylist("web", tt.tracks); err != nil {
				t.Fatalf("CreateTrackPlaylist: %v", err)
			}
			file := filepath.Join(home, "web."+tt.format)
			if err := PlaylistExport("web", tt.format, file); err != nil {
				t.Fatalf("PlaylistExport: %v", err)
			}
			if err := PlaylistImport(file, "copy"); err != nil {
				t.Fatalf("PlaylistImport: %v", err)
			}
			got, err := prov.Tracks("copy")
			if err != nil {
				t.Fatalf("Tracks: %v", err)
			}
			if len(got) != len(tt.tracks) {
				t.Fatalf("got %d tracks, want %d", len(got), len(tt.tracks))
			}
			for i, want := range tt.tracks {
				if got[i].Path != want.Path || got[i].Realtime != want.Realtime || got[i].DurationSecs != want.DurationSecs {
					t.Errorf("track %d = %+v, want %+v", i, got[i], want)
				}
			}
		})
	}
}

// An export of server tracks holds no login, and an import gives the same
// tracks again.
func TestPlaylistExportImportServerTracks(t *testing.T) {
	home := setupTestEnv(t)
	saved := "https://music.example.com/rest/stream?c=cliamp&f=json&id=s1&s=abcd&t=secret&u=alice&v=1.0.0"
	t.Cleanup(func() { playlist.SetStreamOwner(nil) })
	playlist.SetStreamOwner(func(rawURL string) (server, id string, ok bool) {
		return "navidrome", "s1", rawURL == saved
	})
	p, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SavePlaylist("servers", []playlist.Track{
		// An older version saved the stream URL with the login.
		{Path: saved, Title: "Navidrome song", DurationSecs: 180},
		{Path: "plex:track:server:42", Title: "Plex song", Stream: true},
	}); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"m3u", "pls"} {
		t.Run(format, func(t *testing.T) {
			file := filepath.Join(home, "export-"+format+"."+format)
			if err := PlaylistExport("servers", format, file); err != nil {
				t.Fatalf("PlaylistExport: %v", err)
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "secret") {
				t.Errorf("the export holds the login:\n%s", data)
			}
			if err := PlaylistImport(file, format); err != nil {
				t.Fatalf("PlaylistImport: %v", err)
			}
			tracks, err := p.Tracks(format)
			if err != nil || len(tracks) != 2 {
				t.Fatalf("Tracks = %+v, %v; want 2 tracks", tracks, err)
			}
			for i, want := range []playlist.Track{
				{Path: "navidrome:track:s1", Title: "Navidrome song", DurationSecs: 180},
				{Path: "plex:track:server:42", Title: "Plex song"},
			} {
				got := tracks[i]
				if got.Path != want.Path || got.Title != want.Title || got.DurationSecs != want.DurationSecs || !got.Stream || got.Realtime {
					t.Errorf("track %d = %+v, want the stream %+v", i, got, want)
				}
			}
		})
	}
}

func TestPlaylistPathsSurviveDirectoryChange(t *testing.T) {
	home := setupTestEnv(t)
	t.Chdir(home)
	a := filepath.Join(home, "music", "a.mp3")
	writeAudioFile(t, a)
	if err := PlaylistCreate("files", []string{"music/a.mp3"}, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := PlaylistAdd("files", []string{a}, nil); err != nil {
		t.Fatal(err)
	}
	if err := PlaylistCreate("dirs", nil, "", []string{"music"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("mix.m3u", []byte("music/a.mp3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := PlaylistImport("mix.m3u", "import"); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	if err := PlaylistDoctor("", true); err != nil {
		t.Fatal(err)
	}
	p, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"files", "dirs", "import"} {
		tracks, err := p.Tracks(name)
		if err != nil || len(tracks) != 1 || tracks[0].Path != a {
			t.Errorf("%s: %v, %v", name, tracks, err)
		}
	}
}

// Doctor checks the files before it takes the playlist lock. Under the lock, it
// removes only the tracks that it reported.
func TestPlaylistDoctorFixRemovesOnlyReportedTracks(t *testing.T) {
	home := setupTestEnv(t)
	p, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	song, reported, added := filepath.Join(home, "song.mp3"), filepath.Join(home, "reported.mp3"), filepath.Join(home, "added.mp3")
	writeAudioFile(t, song)
	if err := p.SavePlaylist("mix", []playlist.Track{{Path: song}, {Path: reported}}); err != nil {
		t.Fatal(err)
	}
	config, err := appdir.Dir()
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := fileutil.LockFile(filepath.Join(config, "playlists.lock"))
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	stdout := os.Stdout
	os.Stdout = w
	done := make(chan error, 1)
	go func() {
		err := PlaylistDoctor("mix", true)
		w.Close()
		done <- err
	}()
	line, readErr := bufio.NewReader(r).ReadString('\n')

	// The process that holds the lock adds a track while doctor waits for it.
	file, err := os.OpenFile(filepath.Join(config, "playlists", "mix.toml"), os.O_APPEND|os.O_WRONLY, 0)
	if err == nil {
		_, err = fmt.Fprintf(file, "\n[[track]]\npath = %q\n", added)
		file.Close()
	}
	unlockErr := unlock()
	doctorErr := <-done
	os.Stdout = stdout
	if err := errors.Join(readErr, err, unlockErr, doctorErr); err != nil {
		t.Fatal(err)
	}
	if want := "  [mix] missing: " + reported + "\n"; line != want {
		t.Errorf("report = %q, want %q", line, want)
	}
	tracks, err := p.Tracks("mix")
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 2 || tracks[0].Path != song || tracks[1].Path != added {
		t.Errorf("tracks after doctor = %+v, want %s and %s", tracks, song, added)
	}
}

func TestPlaylistDoctorKeepsUnresolvedSources(t *testing.T) {
	home := setupTestEnv(t)
	p, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.RestorePlaylistDocument("old", []byte("[[dir]]\npath = \"~/absent\"\n[[track]]\npath = \"song.mp3\"\n[[track]]\npath = \"spotify:track:42\"\n")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(home)
	out, err := captureStdout(t, func() error { return PlaylistDoctor("old", true) })
	if err != nil || !strings.Contains(out, "unavailable directory") || !strings.Contains(out, "kept unresolved") || strings.Contains(out, "spotify:") {
		t.Fatalf("doctor: %s, %v", out, err)
	}
	if tracks, err := p.Tracks("old"); err != nil || len(tracks) != 2 {
		t.Fatalf("tracks: %v, %v", tracks, err)
	}
}

func TestPlaylistExchangePreservesStreams(t *testing.T) {
	home := setupTestEnv(t)
	p, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"m3u", "pls"} {
		for name, tracks := range map[string][]playlist.Track{
			"stations": {{Path: "https://one.example/live", Title: "First", Stream: true}, {Path: "https://two.example/live", Title: "Second", Stream: true}},
			"remote":   {{Path: "ssh://nas/music/a.flac", Title: "A"}, {Path: "plugin://music/42", Title: "B", Stream: true}},
		} {
			if err := p.SavePlaylist(name, tracks); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(home, name+"."+format)
			if err := PlaylistExport(name, format, path); err != nil {
				t.Fatal(err)
			}
			if err := PlaylistImport(path, name+format); err != nil {
				t.Fatal(err)
			}
			got, err := p.Tracks(name + format)
			if err != nil || len(got) != len(tracks) {
				t.Fatalf("%s: %v, %v", name+format, got, err)
			}
			for i, want := range tracks {
				if got[i].Path != want.Path || got[i].Stream != want.Stream {
					t.Errorf("%s: got %+v, want %+v", name+format, got[i], want)
				}
			}
		}
	}
}

func TestPlaylistExportInvalidFormatDoesNotTruncateOutput(t *testing.T) {
	home := setupTestEnv(t)
	p, err := newProvider()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SavePlaylist("mix", []playlist.Track{{Path: "/a.mp3", Title: "A"}}); err != nil {
		t.Fatalf("SavePlaylist: %v", err)
	}
	out := filepath.Join(home, "keep.txt")
	if err := os.WriteFile(out, []byte("keep"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if err := PlaylistExport("mix", "bad", out); err == nil {
		t.Fatal("PlaylistExport should reject unsupported format")
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(data) != "keep" {
		t.Fatalf("output file = %q, want keep", string(data))
	}
}

func TestPlaylistFavoriteToggle(t *testing.T) {
	home := setupTestEnv(t)
	audio := filepath.Join(home, "a.mp3")
	writeAudioFile(t, audio)
	if err := PlaylistCreate("mix", []string{audio}, "", nil); err != nil {
		t.Fatalf("PlaylistCreate: %v", err)
	}

	for _, step := range []struct {
		name         string
		wantToggle   string
		wantListing  string
		rejectToggle string
	}{
		{name: "favorite", wantToggle: "♥ ", wantListing: "1 favorite.", rejectToggle: "Removed"},
		{name: "unfavorite", wantToggle: "Removed ♥ ", wantListing: "No favorites yet"},
	} {
		t.Run(step.name, func(t *testing.T) {
			out, err := captureStdout(t, func() error { return PlaylistFavorite("mix", 1) })
			if err != nil {
				t.Fatalf("PlaylistFavorite: %v", err)
			}
			if !strings.Contains(out, step.wantToggle) || (step.rejectToggle != "" && strings.Contains(out, step.rejectToggle)) {
				t.Errorf("toggle output = %q, want %q", out, step.wantToggle)
			}
			out, err = captureStdout(t, PlaylistFavorites)
			if err != nil {
				t.Fatalf("PlaylistFavorites: %v", err)
			}
			if !strings.Contains(out, step.wantListing) {
				t.Errorf("listing = %q, want %q", out, step.wantListing)
			}
		})
	}

	// The playlist file keeps no bookmark flag.
	data, err := os.ReadFile(filepath.Join(home, ".config", "cliamp", "playlists", "mix.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "bookmark") {
		t.Errorf("playlist file changed:\n%s", data)
	}
}

// Old bookmarks show up as favorites the first time the CLI reads them.
func TestPlaylistFavoritesMigratesBookmarks(t *testing.T) {
	home := setupTestEnv(t)
	dir := filepath.Join(home, ".config", "cliamp", "playlists")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "[[track]]\npath = \"/old.mp3\"\ntitle = \"Old Song\"\nbookmark = true\n"
	if err := os.WriteFile(filepath.Join(dir, "mix.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, PlaylistFavorites)
	if err != nil {
		t.Fatalf("PlaylistFavorites: %v", err)
	}
	if !strings.Contains(out, "Old Song") || !strings.Contains(out, "1 favorite.") {
		t.Errorf("output = %q, want the migrated bookmark", out)
	}
}

func TestCollectLocalAudioMultiplePaths(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.mp3")
	b := filepath.Join(dir, "sub", "b.flac")
	writeAudioFile(t, a)
	writeAudioFile(t, b)

	got, err := collectLocalAudio([]string{a, b})
	if err != nil {
		t.Fatalf("collectLocalAudio: %v", err)
	}
	if len(got) != 2 {
		t.Errorf("got %d paths, want 2 — %v", len(got), got)
	}
}

func TestCollectLocalAudioMissingPath(t *testing.T) {
	_, err := collectLocalAudio([]string{filepath.Join(t.TempDir(), "nope")})
	if err == nil {
		t.Error("collectLocalAudio with missing path should error")
	}
}

func TestNewProvider(t *testing.T) {
	setupTestEnv(t)
	p, err := newProvider()
	if err != nil {
		t.Fatalf("newProvider: %v", err)
	}
	if p == nil {
		t.Error("newProvider returned nil provider")
	}
}

type failingWriter struct {
	err error
}

func (f failingWriter) Write([]byte) (int, error) {
	return 0, f.err
}

func TestWriteM3UAndPLSSanitizeAndCheckErrors(t *testing.T) {
	tracks := []playlist.Track{
		{
			Path:         "/music/a\r\n#EXT-INJECTED\n.mp3",
			Title:        "Title\r\nInjected",
			Artist:       "Art\nist",
			DurationSecs: 180,
		},
	}

	tests := []struct {
		name        string
		write       func(io.Writer, []playlist.Track) error
		wantLines   int
		wantContain []string
		forbid      []string
	}{
		{
			name:        "m3u strips CR and LF",
			write:       writeM3U,
			wantLines:   3,
			wantContain: []string{"#EXTM3U", "#EXTINF:180,Artist - TitleInjected", "/music/a#EXT-INJECTED.mp3"},
			forbid:      []string{"\r", "\nInjected", "\n#EXT-INJECTED"},
		},
		{
			name:        "pls strips CR and LF",
			write:       writePLS,
			wantLines:   6,
			wantContain: []string{"[playlist]", "File1=/music/a#EXT-INJECTED.mp3", "Title1=Artist - TitleInjected", "Length1=180", "NumberOfEntries=1", "Version=2"},
			forbid:      []string{"\r", "\nInjected", "\n#EXT-INJECTED"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := tt.write(&buf, tracks); err != nil {
				t.Fatalf("write error = %v", err)
			}
			got := buf.String()
			lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
			if len(lines) != tt.wantLines {
				t.Fatalf("line count = %d, want %d:\n%s", len(lines), tt.wantLines, got)
			}
			for _, want := range tt.wantContain {
				if !strings.Contains(got, want) {
					t.Errorf("output missing %q:\n%s", want, got)
				}
			}
			for _, bad := range tt.forbid {
				if strings.Contains(got, bad) {
					t.Errorf("output contains forbidden %q:\n%s", bad, got)
				}
			}

			boom := errors.New("disk full")
			if err := tt.write(failingWriter{err: boom}, tracks); !errors.Is(err, boom) {
				t.Fatalf("write to failing writer error = %v, want %v", err, boom)
			}
		})
	}
}
