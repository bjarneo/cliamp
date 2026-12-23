package resume

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
)

// withTempHome sets HOME so appdir.Dir() points inside a temp directory,
// restoring the original on cleanup.
func withTempHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	return dir
}

func TestSaveLoadRoundTrip(t *testing.T) {
	withTempHome(t)

	Save("/music/song.mp3", 42)

	got := Load()
	if got.Path != "/music/song.mp3" {
		t.Errorf("Path = %q, want /music/song.mp3", got.Path)
	}
	if got.PositionSec != 42 {
		t.Errorf("PositionSec = %d, want 42", got.PositionSec)
	}
}

func TestSaveStateLoadContextRoundTrip(t *testing.T) {
	withTempHome(t)
	state := State{
		Path:         "https://jf.example/Items/two/Download",
		PositionSec:  95,
		Context:      []playlist.Track{{Path: "one", Title: "One"}, {Path: "https://jf.example/Items/two/Download", Title: "Two", Stream: true}},
		ContextIndex: 1,
	}

	SaveState(state)

	if got := Load(); !reflect.DeepEqual(got, state) {
		t.Fatalf("Load() = %+v, want %+v", got, state)
	}
}

// A state that an older version saved holds the stream URL with the login of
// that time. The queue holds the stable path, so the state must match it.
func TestLoadConvertsSavedStreamURL(t *testing.T) {
	withTempHome(t)
	saved := "https://music.example.com/rest/stream?c=cliamp&id=s1&s=ab&t=cd&u=alice"
	t.Cleanup(func() { playlist.SetStreamOwner(nil) })
	playlist.SetStreamOwner(func(rawURL string) (server, id string, ok bool) {
		return "navidrome", "s1", rawURL == saved
	})
	SaveState(State{Path: saved, PositionSec: 95, Context: []playlist.Track{{Path: "/a.mp3"}, {Path: saved, Title: "One"}}, ContextIndex: 1})

	got := Load()
	want := State{
		Path: "navidrome:track:s1", PositionSec: 95, ContextIndex: 1,
		Context: []playlist.Track{{Path: "/a.mp3"}, {Path: "navidrome:track:s1", Title: "One", Stream: true, ProviderMeta: map[string]string{"navidrome.id": "s1"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Load() = %+v, want %+v", got, want)
	}
}

// An older version also saved the name of the loaded playlist.
func TestLoadReadsAnOlderFile(t *testing.T) {
	home := withTempHome(t)
	dir := filepath.Join(home, ".config", "cliamp")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "resume.json"), []byte(`{"path":"/a.mp3","position_sec":10,"playlist":"Mix"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := Load(), (State{Path: "/a.mp3", PositionSec: 10}); !reflect.DeepEqual(got, want) {
		t.Errorf("Load() = %+v, want %+v", got, want)
	}
}

// A list can hold thousands of tracks, so a Saver writes it only when the
// track or the list changes. The other saves write only the position.
func TestSaverWritesTheListOnce(t *testing.T) {
	withTempHome(t)
	readState := func() string {
		t.Helper()
		f, err := file(stateFile)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(f)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(data)
	}
	list := func(title string) []playlist.Track {
		return []playlist.Track{
			{Path: "a", Title: title, ProviderMeta: map[string]string{"jellyfin.id": "a"}},
			{Path: "b", Title: "B"},
			{Path: "a", Title: title},
		}
	}

	var s Saver
	for _, step := range []struct {
		name  string
		state State
		full  bool // resume.json gets the complete state
	}{
		{name: "start", state: State{Path: "a", Context: list("A")}, full: true},
		{name: "position", state: State{Path: "a", PositionSec: 2, Context: list("A")}},
		{name: "later position", state: State{Path: "a", PositionSec: 4, Context: list("A")}},
		{name: "rewind", state: State{Path: "a", Context: list("A")}},
		{name: "next track", state: State{Path: "b", Context: list("A"), ContextIndex: 1}, full: true},
		{name: "position of the next track", state: State{Path: "b", PositionSec: 2, Context: list("A"), ContextIndex: 1}},
		{name: "same track at another entry", state: State{Path: "a", Context: list("A"), ContextIndex: 2}, full: true},
		{name: "position at the other entry", state: State{Path: "a", PositionSec: 2, Context: list("A"), ContextIndex: 2}},
		{name: "changed list", state: State{Path: "a", PositionSec: 4, Context: list("New"), ContextIndex: 2}, full: true},
	} {
		before := readState()
		s.Save(step.state)
		if got := Load(); !reflect.DeepEqual(got, step.state) {
			t.Fatalf("%s: Load() = %+v, want %+v", step.name, got, step.state)
		}
		if full := readState() != before; full != step.full {
			t.Fatalf("%s: wrote the complete state = %v, want %v", step.name, full, step.full)
		}
	}

	// The save at exit is complete, and no older position hides it.
	s.Save(State{Path: "a", PositionSec: 6, Context: list("New"), ContextIndex: 2})
	exit := State{Path: "a", PositionSec: 7, Context: list("New"), ContextIndex: 2}
	SaveState(exit)
	if got := Load(); !reflect.DeepEqual(got, exit) {
		t.Fatalf("after the exit: Load() = %+v, want %+v", got, exit)
	}
	if f, err := file(positionFile); err != nil {
		t.Fatal(err)
	} else if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Fatalf("the position file still exists after a complete save: %v", err)
	}
}

// Each cliamp process has its own Saver, and all of them write the same files.
// Load returns the last save, also when another process saved between 2 saves.
func TestSaversShareTheFiles(t *testing.T) {
	withTempHome(t)
	album := func(path string, sec int) State {
		return State{Path: path, PositionSec: sec, Context: []playlist.Track{{Path: "first"}, {Path: path}}, ContextIndex: 1}
	}
	var one, two Saver
	for _, step := range []struct {
		name  string
		save  func(State)
		state State
	}{
		{"one starts", one.Save, album("a", 0)},
		{"one plays on", one.Save, album("a", 2)},
		{"another process quits", SaveState, State{Path: "/file.mp3", PositionSec: 30}},
		{"one plays on after the exit", one.Save, album("a", 4)},
		{"one plays on again", one.Save, album("a", 6)},
		{"two starts another album", two.Save, album("other", 0)},
		{"one plays on after two", one.Save, album("a", 8)},
		{"two plays on after one", two.Save, album("other", 2)},
	} {
		step.save(step.state)
		if got := Load(); !reflect.DeepEqual(got, step.state) {
			t.Errorf("%s: Load() = %+v, want %+v", step.name, got, step.state)
		}
	}
}

// A position counts only for the track in resume.json.
func TestLoadIgnoresThePositionOfAnotherTrack(t *testing.T) {
	withTempHome(t)
	state := State{Path: "a", PositionSec: 10, Context: []playlist.Track{{Path: "a"}, {Path: "a"}, {Path: "b"}}}
	for _, other := range []State{
		{Path: "b", PositionSec: 95, ContextIndex: 2},
		{Path: "a", PositionSec: 95, ContextIndex: 1},
	} {
		SaveState(state)
		if err := write(positionFile, other); err != nil {
			t.Fatal(err)
		}
		if got := Load(); !reflect.DeepEqual(got, state) {
			t.Errorf("Load() = %+v with the position %+v, want %+v", got, other, state)
		}
	}
}

// After a failed write, the next save writes the complete state again.
func TestSaverRepeatsAFailedWrite(t *testing.T) {
	home := withTempHome(t)
	blocked := filepath.Join(home, ".config")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var s Saver
	state := State{Path: "a", PositionSec: 2, Context: []playlist.Track{{Path: "a"}}}
	s.Save(state)
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	state.PositionSec = 4
	s.Save(state)
	if got := Load(); !reflect.DeepEqual(got, state) {
		t.Fatalf("Load() = %+v, want %+v", got, state)
	}
}

func TestSaveStatePersistsZeroPositionWithContext(t *testing.T) {
	withTempHome(t)
	state := State{
		Path:    "https://jf.example/Items/one/Download",
		Context: []playlist.Track{{Path: "https://jf.example/Items/one/Download", Title: "One"}},
	}

	SaveState(state)

	if got := Load(); !reflect.DeepEqual(got, state) {
		t.Fatalf("Load() = %+v, want %+v", got, state)
	}
}

func TestSaveIgnoresEmptyPath(t *testing.T) {
	home := withTempHome(t)
	Save("", 10)

	f := filepath.Join(home, ".config", "cliamp", "resume.json")
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Errorf("resume.json should not exist for empty path, got err=%v", err)
	}
}

func TestSaveIgnoresNonPositivePosition(t *testing.T) {
	home := withTempHome(t)
	Save("/music/song.mp3", 0)
	Save("/music/song.mp3", -5)

	f := filepath.Join(home, ".config", "cliamp", "resume.json")
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Errorf("resume.json should not exist for non-positive position, got err=%v", err)
	}
}

func TestLoadMissingFileReturnsZero(t *testing.T) {
	withTempHome(t)
	got := Load()
	if !reflect.DeepEqual(got, State{}) {
		t.Errorf("Load() = %+v, want zero State", got)
	}
}

func TestLoadCorruptFileReturnsZero(t *testing.T) {
	home := withTempHome(t)
	dir := filepath.Join(home, ".config", "cliamp")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "resume.json"), []byte("not json {{"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got := Load()
	if !reflect.DeepEqual(got, State{}) {
		t.Errorf("Load() = %+v, want zero State for corrupt file", got)
	}
}

func TestSaveCreatesParentDirectory(t *testing.T) {
	home := withTempHome(t)

	// Parent directory doesn't exist yet.
	parent := filepath.Join(home, ".config", "cliamp")
	if _, err := os.Stat(parent); !os.IsNotExist(err) {
		t.Fatalf("precondition: parent should not exist, got err=%v", err)
	}

	Save("/music/song.mp3", 1)

	if info, err := os.Stat(parent); err != nil || !info.IsDir() {
		t.Errorf("Save should create parent directory, err=%v", err)
	}
}

func TestSaveWriteFileIsReadable(t *testing.T) {
	home := withTempHome(t)
	Save("/music/a.mp3", 77)

	f := filepath.Join(home, ".config", "cliamp", "resume.json")
	data, err := os.ReadFile(f)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if len(data) == 0 {
		t.Error("resume.json is empty")
	}
}

func TestSaveOverwritesPrevious(t *testing.T) {
	withTempHome(t)

	Save("/a.mp3", 10)
	Save("/b.mp3", 20)

	got := Load()
	if got.Path != "/b.mp3" || got.PositionSec != 20 {
		t.Errorf("Load() = %+v, want Path=/b.mp3 PositionSec=20", got)
	}
}
