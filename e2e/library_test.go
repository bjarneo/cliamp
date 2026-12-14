//go:build linux

package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type savedTrack struct {
	Path     string `json:"path"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Album    string `json:"album"`
	Duration int    `json:"duration_secs"`
	Favorite bool   `json:"favorite"`
}

// showPlaylist returns the tracks of `cliamp playlist show NAME --json`.
func (e *env) showPlaylist(name string) []savedTrack {
	e.t.Helper()
	out := e.ok("playlist", "show", name, "--json")
	var tracks []savedTrack
	if err := json.Unmarshal([]byte(out), &tracks); err != nil {
		e.t.Fatalf("playlist show %s --json: %v: %s", name, err, out)
	}
	return tracks
}

func (e *env) playlistPaths(name string) []string {
	e.t.Helper()
	var paths []string
	for _, tr := range e.showPlaylist(name) {
		paths = append(paths, tr.Path)
	}
	return paths
}

func (e *env) wantPlaylist(name string, want ...string) {
	e.t.Helper()
	if got := e.playlistPaths(name); !slices.Equal(got, want) {
		e.t.Fatalf("playlist %s = %v, want %v", name, got, want)
	}
}

// TestPlaylistCommands runs each `cliamp playlist` command with no player.
func TestPlaylistCommands(t *testing.T) {
	e := newEnv(t)
	var paths []string
	for _, tn := range fx.library {
		paths = append(paths, copyFile(t, tn.path, filepath.Join(e.music, filepath.Base(tn.path))))
	}

	t.Log("create, add and list")
	e.ok("playlist", "create", "Mix", paths[0], paths[1], paths[2])
	e.wantPlaylist("Mix", paths[0], paths[1], paths[2])
	e.ok("playlist", "add", "Mix", paths[3], paths[0])
	e.wantPlaylist("Mix", paths[0], paths[1], paths[2], paths[3])
	if out := e.ok("playlist", "list"); !strings.Contains(out, "Mix") || !strings.Contains(out, "4 tracks") {
		t.Fatalf("playlist list:\n%s", out)
	}
	if out := e.ok("playlist", "show", "Mix"); !strings.Contains(out, "1. "+fx.library[0].title) {
		t.Fatalf("playlist show:\n%s", out)
	}
	e.fails("playlist", "show", "No Such List")
	e.fails("playlist", "create", "Mix")

	t.Log("remove, sort and dedupe")
	e.ok("playlist", "remove", "Mix", "--index", "1")
	e.wantPlaylist("Mix", paths[1], paths[2], paths[3])
	e.fails("playlist", "remove", "Mix", "--index", "9")
	e.ok("playlist", "create", "Reverse", paths[3], paths[2], paths[1], paths[0])
	e.ok("playlist", "sort", "Reverse", "--by", "title")
	e.wantPlaylist("Reverse", paths...)
	e.ok("playlist", "sort", "Reverse", "--by", "path")
	e.wantPlaylist("Reverse", paths...)
	dup := "[[track]]\npath = \"" + paths[0] + "\"\n\n[[track]]\npath = \"" + paths[1] + "\"\n\n[[track]]\npath = \"" + paths[0] + "\"\n"
	if err := os.WriteFile(filepath.Join(e.config, "playlists", "Dup.toml"), []byte(dup), 0o600); err != nil {
		t.Fatal(err)
	}
	e.ok("playlist", "dedupe", "Dup")
	e.wantPlaylist("Dup", paths[0], paths[1])

	t.Log("rename and copy")
	e.ok("playlist", "rename", "Mix", "Road")
	e.fails("playlist", "show", "Mix")
	e.wantPlaylist("Road", paths[1], paths[2], paths[3])
	e.fails("playlist", "rename", "Road", "Reverse")
	e.ok("playlist", "copy", "Road", "Road Copy")
	e.wantPlaylist("Road Copy", paths[1], paths[2], paths[3])

	t.Log("directory sources, live copy and snapshot copy")
	e.ok("playlist", "create", "Live", "--dir", e.music)
	if out := e.ok("playlist", "dirs", "Live"); !strings.Contains(out, e.music) {
		t.Fatalf("playlist dirs:\n%s", out)
	}
	e.wantPlaylist("Live", paths...)
	e.ok("playlist", "copy", "Live", "Live Two")
	if body := e.readFile(filepath.Join("playlists", "Live Two.toml")); !strings.Contains(body, "[[dir]]") {
		t.Fatalf("a live copy lost its directory source:\n%s", body)
	}
	e.ok("playlist", "copy", "Live", "Live Snap", "--snapshot")
	body := e.readFile(filepath.Join("playlists", "Live Snap.toml"))
	if strings.Contains(body, "[[dir]]") || strings.Count(body, "[[track]]") != 4 {
		t.Fatalf("a snapshot copy must hold 4 tracks and no directory:\n%s", body)
	}

	t.Log("export and import M3U and PLS")
	m3u := filepath.Join(e.root, "road.m3u")
	e.ok("playlist", "export", "Road", "-o", m3u)
	b, err := os.ReadFile(m3u)
	if err != nil || !strings.Contains(string(b), paths[1]) {
		t.Fatalf("exported M3U: %v\n%s", err, b)
	}
	pls := e.ok("playlist", "export", "Road", "--format", "pls")
	if !strings.Contains(pls, "NumberOfEntries=3") || !strings.Contains(pls, "File1="+paths[1]) {
		t.Fatalf("exported PLS:\n%s", pls)
	}
	if err := os.WriteFile(filepath.Join(e.root, "road.pls"), []byte(pls), 0o600); err != nil {
		t.Fatal(err)
	}
	e.ok("playlist", "import", m3u, "--name", "From M3U")
	e.wantPlaylist("From M3U", paths[1], paths[2], paths[3])
	e.ok("playlist", "import", filepath.Join(e.root, "road.pls"), "--name", "From PLS")
	e.wantPlaylist("From PLS", paths[1], paths[2], paths[3])

	t.Log("favorites")
	e.ok("playlist", "favorite", "Road", "--index", "2")
	if out := e.ok("playlist", "favorites"); !strings.Contains(out, fx.library[2].title) || !strings.Contains(out, "1 favorites") {
		t.Fatalf("favorites:\n%s", out)
	}
	e.ok("playlist", "favorite", "Road", "--index", "2")
	if out := e.ok("playlist", "favorites"); strings.Contains(out, fx.library[2].title) {
		t.Fatalf("a second toggle kept the favorite:\n%s", out)
	}

	t.Log("enrich reads the durations")
	e.ok("playlist", "enrich", "Road")
	for _, tr := range e.showPlaylist("Road") {
		if tr.Duration != 12 || tr.Album != filepath.Base(e.music) {
			t.Fatalf("track after enrich = %+v, want 12 s and the folder as the album", tr)
		}
	}

	t.Log("doctor reports a missing file, and --fix removes it")
	if err := os.Remove(paths[3]); err != nil {
		t.Fatal(err)
	}
	if out := e.ok("playlist", "doctor", "Road"); !strings.Contains(out, paths[3]) {
		t.Fatalf("doctor does not name the missing file:\n%s", out)
	}
	e.ok("playlist", "doctor", "Road", "--fix")
	e.wantPlaylist("Road", paths[1], paths[2])
	if out := e.ok("playlist", "doctor", "Road"); !strings.Contains(out, "No missing local files") {
		t.Fatalf("doctor after --fix:\n%s", out)
	}

	t.Log("delete")
	e.ok("playlist", "delete", "Road Copy")
	if out := e.ok("playlist", "list"); strings.Contains(out, "Road Copy") {
		t.Fatalf("playlist list after delete:\n%s", out)
	}
	e.fails("playlist", "delete", "Road Copy")
}

type playlistInfo struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	TrackCount int    `json:"track_count"`
}

// TestLibraryOverIPC loads saved playlists at start and over IPC, and edits
// them with the provider and playlist methods.
func TestLibraryOverIPC(t *testing.T) {
	e := newEnv(t)
	lib := fx.library
	e.ok("playlist", "create", "Mix", lib[0].path, lib[1].path, lib[2].path)
	e.ok("playlist", "create", "Other", lib[3].path)

	t.Log("--playlist with --auto-play plays the saved playlist")
	e.startDaemon("--playlist", "Mix", "--auto-play")
	s := e.waitState("auto-play of Mix", func(s state) bool { return s.Player.State == "playing" })
	if s.Queue.Source != "Mix" || s.Queue.Length != 3 || s.title() != lib[0].title {
		t.Fatalf("state = %s source %q, want Mix", s, s.Queue.Source)
	}
	e.sink.waitTone(t, 0, lib[0].freq, 10*time.Second)

	t.Log("cliamp load replaces the queue")
	e.ok("load", "Other")
	s = e.waitState("load Other", func(s state) bool { return s.Queue.Source == "Other" && s.Queue.Length == 1 })
	e.fails("load", "No Such List")

	t.Log("provider methods list and load the local playlists")
	var providers page[struct {
		Key      string `json:"key"`
		Writable bool   `json:"writable"`
	}]
	e.doInto("provider.list", nil, &providers)
	var keys []string
	for _, p := range providers.Items {
		keys = append(keys, p.Key)
		if p.Key == "local" && !p.Writable {
			t.Errorf("provider.list: local is not writable")
		}
	}
	for _, want := range []string{"local", "radio", "podcast", "cliamp"} {
		if !slices.Contains(keys, want) {
			t.Fatalf("provider.list = %v, want %s", keys, want)
		}
	}
	var lists page[playlistInfo]
	e.doInto("provider.playlists", map[string]any{"provider": "local"}, &lists)
	counts := map[string]int{}
	for _, pl := range lists.Items {
		counts[pl.ID] = pl.TrackCount
	}
	if counts["Mix"] != 3 || counts["Other"] != 1 {
		t.Fatalf("provider.playlists = %+v", lists.Items)
	}
	if _, ok := counts["Recently Played"]; !ok {
		t.Fatalf("provider.playlists lacks Recently Played: %+v", lists.Items)
	}
	var tracks page[trackInfo]
	e.doInto("provider.tracks", map[string]any{"provider": "local", "playlist": "Mix", "limit": 2}, &tracks)
	if tracks.total() != 3 || tracks.NextOffset == nil || *tracks.NextOffset != 2 || len(tracks.Items) != 2 || tracks.Items[1].Title != lib[1].title {
		t.Fatalf("provider.tracks = %+v", tracks)
	}
	mark := e.sink.mark()
	e.do("queue.load", map[string]any{"provider": "local", "playlist": "Mix", "index": 1})
	e.waitState("queue.load", func(s state) bool {
		return s.Player.State == "playing" && s.Queue.Length == 3 && s.title() == lib[1].title
	})
	e.sink.waitTone(t, mark, lib[1].freq, 5*time.Second)
	if f := e.reject("queue.load", map[string]any{"provider": "local", "playlist": "Mix", "index": 3}); f.Code != "invalid_params" {
		t.Fatalf("queue.load past the last track error = %s, want invalid_params", f.Code)
	}
	if f := e.reject("queue.load", map[string]any{"provider": "nope", "playlist": "Mix"}); f.Code != "not_found" {
		t.Fatalf("queue.load of an unknown provider error = %s, want not_found", f.Code)
	}
	e.doInto("provider.search", map[string]any{"provider": "local", "query": lib[2].title}, &tracks)
	if len(tracks.Items) == 0 || tracks.Items[0].Title != lib[2].title {
		t.Fatalf("provider.search = %+v", tracks)
	}

	t.Log("queue.remove of a loaded playlist saves the playlist")
	e.do("queue.remove", map[string]any{"index": 2})
	e.wantPlaylist("Mix", lib[0].path, lib[1].path)

	t.Log("playlist methods edit saved playlists")
	local := func(extra map[string]any) map[string]any {
		params := map[string]any{"provider": "local", "playlist": "Made"}
		for k, v := range extra {
			params[k] = v
		}
		return params
	}
	var created playlistInfo
	e.doInto("playlist.create", map[string]any{"name": "Made"}, &created)
	if created.ID != "Made" || created.Name != "Made" {
		t.Fatalf("playlist.create = %+v", created)
	}
	var addResult struct {
		Added   int `json:"added"`
		Skipped int `json:"skipped"`
	}
	e.doInto("playlist.add", local(map[string]any{"tracks": []map[string]any{{"path": lib[0].path}}}), &addResult)
	if addResult.Added != 1 || addResult.Skipped != 0 {
		t.Fatalf("playlist.add = %+v, want 1 added", addResult)
	}
	e.doInto("playlist.add", local(map[string]any{"tracks": []map[string]any{{"path": lib[1].path}, {"path": lib[2].path}, {"path": lib[0].path}}}), &addResult)
	if addResult.Added != 2 || addResult.Skipped != 1 {
		t.Fatalf("playlist.add with a track the playlist has = %+v, want 2 added and 1 skipped", addResult)
	}
	e.wantPlaylist("Made", lib[0].path, lib[1].path, lib[2].path)
	e.do("playlist.replace", local(map[string]any{"tracks": []map[string]any{{"path": lib[2].path}, {"path": lib[0].path}}}))
	e.wantPlaylist("Made", lib[2].path, lib[0].path)
	if f := e.reject("playlist.replace", local(map[string]any{"tracks": []map[string]any{}})); f.Code != "invalid_params" {
		t.Fatalf("replace with no tracks error = %s, want invalid_params", f.Code)
	}
	e.do("playlist.remove", local(map[string]any{"index": 0}))
	e.wantPlaylist("Made", lib[0].path)
	e.do("playlist.rename", local(map[string]any{"name": "Made Two"}))
	e.wantPlaylist("Made Two", lib[0].path)
	e.do("playlist.delete", map[string]any{"playlist": "Made Two"})
	e.fails("playlist", "show", "Made Two")

	t.Log("track.favorite turns a favorite on and off")
	fav := map[string]any{"track": map[string]any{"path": lib[1].path, "title": lib[1].title}}
	var favorite struct {
		Favorite *bool `json:"favorite"`
	}
	e.doInto("track.favorite", fav, &favorite)
	if favorite.Favorite == nil || !*favorite.Favorite {
		t.Fatalf("track.favorite = %+v, want the favorite on", favorite)
	}
	if out := e.ok("playlist", "favorites"); !strings.Contains(out, lib[1].title) {
		t.Fatalf("favorites after track.favorite:\n%s", out)
	}
	var live queuePage
	e.doInto("queue.list", nil, &live)
	if len(live.Items) != 2 || !live.Items[1].Favorite || live.Items[0].Favorite {
		t.Fatalf("queue.list favorites = %+v", live.Items)
	}
	e.doInto("track.favorite", fav, &favorite)
	if favorite.Favorite == nil || *favorite.Favorite {
		t.Fatalf("a second track.favorite = %+v, want the favorite off", favorite)
	}
	if out := e.ok("playlist", "favorites"); strings.Contains(out, lib[1].title) {
		t.Fatalf("favorites after a second track.favorite:\n%s", out)
	}
	fav["enabled"] = false
	e.doInto("track.favorite", fav, &favorite)
	if favorite.Favorite == nil || *favorite.Favorite {
		t.Fatalf("track.favorite with enabled false = %+v, want the favorite off", favorite)
	}
}

// TestSaveAndLyrics saves a downloaded track and reads the lyrics of a
// local .lrc file.
func TestSaveAndLyrics(t *testing.T) {
	e := newEnv(t)
	// A file in TMPDIR counts as a download.
	download := copyFile(t, fx.library[0].path, filepath.Join(e.tmp, "Download.wav"))
	song := copyFile(t, fx.library[1].path, filepath.Join(e.music, "Song.wav"))
	lrc := "[ar:E2E]\n[ti:Song]\n[00:00.50]First line\n[00:02.00]Second line\n"
	if err := os.WriteFile(filepath.Join(e.music, "Song.lrc"), []byte(lrc), 0o600); err != nil {
		t.Fatal(err)
	}
	e.startDaemon("--auto-play", download, song)
	e.waitState("playing", func(s state) bool { return s.Player.State == "playing" && s.title() == "Download" })

	t.Log("track.save copies the download to ~/Music/cliamp")
	var saved struct {
		Path string `json:"path"`
	}
	e.doInto("track.save", nil, &saved)
	want := filepath.Join(e.home, "Music", "cliamp", "Download.wav")
	if saved.Path != want {
		t.Fatalf("track.save path = %q, want %q", saved.Path, want)
	}
	if b, err := os.ReadFile(want); err != nil || len(b) < 1000 {
		t.Fatalf("saved file: %v, %d bytes", err, len(b))
	}

	t.Log("lyrics.get reads the .lrc file next to the track")
	e.ok("next")
	e.waitState("the second track", func(s state) bool { return s.title() == "Song" })
	var lyrics struct {
		Synced bool `json:"synced"`
		Lines  []struct {
			Start float64 `json:"start"`
			Text  string  `json:"text"`
		} `json:"lines"`
	}
	e.doInto("lyrics.get", nil, &lyrics)
	if !lyrics.Synced || len(lyrics.Lines) != 2 || lyrics.Lines[0].Text != "First line" || lyrics.Lines[1].Start != 2 {
		t.Fatalf("lyrics.get = %+v", lyrics)
	}
	if out := e.ok("lyrics"); !strings.Contains(out, "First line") || !strings.Contains(out, "Second line") {
		t.Fatalf("cliamp lyrics:\n%s", out)
	}

	t.Log("track.save refuses a track that is not a download")
	if f := e.reject("track.save", nil); f.Code != "failed" || !strings.Contains(f.Message, "only downloaded tracks") {
		t.Fatalf("track.save of a local track = %s: %s", f.Code, f.Message)
	}
}
