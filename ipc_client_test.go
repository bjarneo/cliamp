package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/resolve"
	"github.com/bjarneo/cliamp/ui/model"
)

// socketDir returns a short config directory for a test that binds the socket.
// Keeping the directory short keeps the socket path under the 107-byte Unix
// sun_path limit on every platform, even with long subtest names or TMPDIR.
func socketDir(t *testing.T) string {
	t.Helper()
	base := ""
	if runtime.GOOS != "windows" {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "c")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// fakeModel stands in for the Model behind startIPC. It records each call
// and ends its job with the result that answer returns.
type fakeModel struct {
	stop   func()
	mu     sync.Mutex
	calls  []ipc.Call
	state  ipc.State
	answer func(ipc.Call) (any, *ipc.Error)
}

func newFakeState() ipc.State {
	return ipc.State{
		Revision: 1,
		Player:   ipc.PlayerState{State: "playing", Position: 30, Duration: 180, Seekable: true},
		Track:    &ipc.Track{Path: "/music/song.flac", Title: "Song", Artist: "Artist", Album: "Album"},
		Queue:    ipc.QueueState{Revision: 1, Index: 0, Length: 2, Repeat: "off"},
		Settings: ipc.SettingsState{Volume: -6, Speed: 1, EQ: ipc.EQState{Preset: "Flat", Bands: make([]float64, 10)}},
	}
}

func (f *fakeModel) send(msg tea.Msg) {
	callMsg, ok := msg.(model.IPCCallMsg)
	if !ok {
		return
	}
	call := callMsg.Call
	f.mu.Lock()
	f.calls = append(f.calls, call)
	answer := f.answer
	f.mu.Unlock()
	if _, err := call.Jobs.Start(call.JobID); err != nil {
		return
	}
	var result any
	var failure *ipc.Error
	if answer != nil {
		result, failure = answer(call)
	}
	if failure == nil && result == nil {
		result = f.defaultResult(call)
	}
	if failure != nil {
		_ = call.Jobs.Fail(call.JobID, failure)
		return
	}
	data, err := json.Marshal(result)
	if err != nil {
		_ = call.Jobs.Fail(call.JobID, ipc.Errorf(ipc.CodeInternal, "%v", err))
		return
	}
	_ = call.Jobs.Succeed(call.JobID, data)
}

// defaultResult returns a valid result of each method, with the state of f.
func (f *fakeModel) defaultResult(call ipc.Call) any {
	f.mu.Lock()
	state := f.state
	f.mu.Unlock()
	tracks := []ipc.Track{{Path: "/music/song.flac", Title: "Song", Artist: "Artist", Index: 0}, {Path: "/music/next.flac", Title: "Next", Index: 1, PlayNext: 1}}
	switch call.Method {
	case "state.get":
		return state
	case "queue.add", "queue.load":
		return ipc.AddResult{Added: 1, Items: tracks[:1], State: state}
	case "queue.list":
		return ipc.QueuePage{Page: ipc.Page[ipc.Track]{Items: tracks, Total: new(len(tracks))}, Revision: 1}
	case "playnext.list", "provider.tracks", "provider.album_tracks", "provider.search":
		return ipc.Page[ipc.Track]{Items: tracks[1:], Total: new(1)}
	case "eq.get":
		return ipc.EQInfo{Preset: "Flat", Bands: make([]float64, 10), Frequencies: make([]float64, 10), Presets: []string{"Flat", "Rock", "Custom"}}
	case "device.list", "theme.list", "visualizer.list":
		return ipc.ChoiceList{Items: []ipc.Choice{{Name: "one"}, {Name: "two", Active: true}}}
	case "track.favorite", "provider.favorite":
		return ipc.FavoriteResult{Favorite: true, State: &state}
	case "track.save":
		return ipc.SaveResult{Path: "/music/saved.flac"}
	case "lyrics.get":
		return ipc.Lyrics{Synced: true, Lines: []ipc.LyricLine{{Start: 1, Text: "line"}}}
	case "provider.list":
		return ipc.Page[ipc.Provider]{Items: []ipc.Provider{{Key: "local", Name: "Local", Search: true}}, Total: new(1)}
	case "provider.playlists":
		return ipc.PlaylistPage{Page: ipc.Page[ipc.Playlist]{Items: []ipc.Playlist{{ID: "mix", Name: "Mix", Provider: "local"}}, Total: new(1)}}
	case "provider.artists":
		return ipc.Page[ipc.Artist]{Items: []ipc.Artist{{ID: "a1", Name: "Artist"}}, Total: new(1)}
	case "provider.albums", "provider.artist_albums":
		return ipc.AlbumPage{Page: ipc.Page[ipc.Album]{Items: []ipc.Album{{ID: "al1", Name: "Album", Artist: "Artist"}}, Total: new(1)}}
	case "provider.refresh":
		return ipc.RefreshResult{Total: 1}
	case "provider.catalog":
		return ipc.CatalogResult{Added: 1, Total: 1}
	case "plugin.list":
		return ipc.Page[ipc.PluginCommand]{Items: []ipc.PluginCommand{}}
	case "history.list":
		return ipc.Page[ipc.HistoryEntry]{Items: []ipc.HistoryEntry{}}
	}
	if m, ok := ipc.DefaultRegistry().Lookup(call.Method); ok && m.ReturnsState {
		return ipc.StateResult{State: state}
	}
	return struct{}{}
}

// methods returns each call as "method params", with the params as JSON.
func (f *fakeModel) methods(t *testing.T) []string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.calls))
	for _, call := range f.calls {
		data, err := json.Marshal(call.Params)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, call.Method+" "+string(data))
	}
	return out
}

func (f *fakeModel) reset() {
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
}

// startFakeModel serves the default socket of a new config directory through
// startIPC, so the test runs the real server, registry and dispatcher.
func startFakeModel(t *testing.T, headless bool, answer func(ipc.Call) (any, *ipc.Error)) *fakeModel {
	t.Helper()
	t.Setenv("CLIAMP_CONFIG_DIR", socketDir(t))
	f := &fakeModel{state: newFakeState(), answer: answer}
	stop, err := startIPC(f.send, ipc.NewBroker(), nil, ipcMethods(headless, false), headless)
	if err != nil {
		t.Fatal(err)
	}
	f.stop = stop
	t.Cleanup(stop)
	return f
}

// runCLI runs cliamp with args and returns what it printed and its error.
func runCLI(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	testArgs := os.Args
	defer func() { os.Args = testArgs }()
	os.Args = append([]string{"cliamp"}, args...)
	stdout, stderr = captureOutput(t, func() {
		err = buildApp().Run(t.Context(), os.Args)
	})
	return stdout, stderr, err
}

// Each command sends the method and the params of its task. Positions on
// the command line count from 1, and the protocol counts from 0.
func TestCLICommandsSendTheirMethod(t *testing.T) {
	fake := startFakeModel(t, false, nil)
	dir := t.TempDir()
	song := filepath.Join(dir, "song.mp3")
	if err := os.WriteFile(song, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	paths, err := json.Marshal([]string{song})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"play"}, []string{"player.play {}"}},
		{[]string{"play", song}, []string{`queue.add {"paths":` + string(paths) + `,"play":true}`}},
		{[]string{"pause"}, []string{"player.pause {}"}},
		{[]string{"toggle"}, []string{"player.toggle {}"}},
		{[]string{"stop"}, []string{"player.stop {}"}},
		{[]string{"next"}, []string{"player.next {}"}},
		{[]string{"prev"}, []string{"player.prev {}"}},
		{[]string{"seek", "30"}, []string{`player.seek {"delta":30}`}},
		{[]string{"seek", "-10"}, []string{`player.seek {"delta":-10}`}},
		{[]string{"seek", "--to", "1:30"}, []string{`player.seek {"position":90}`}},
		{[]string{"seek", "--to", "50%"}, []string{`player.seek {"percent":50}`}},
		{[]string{"volume"}, []string{"state.get {}"}},
		{[]string{"volume", "-6"}, []string{`player.volume {"db":-6}`}},
		{[]string{"volume", "up"}, []string{`player.volume {"delta":1}`}},
		{[]string{"volume", "down", "3"}, []string{`player.volume {"delta":-3}`}},
		{[]string{"mute"}, []string{"player.mute {}"}},
		{[]string{"mute", "on"}, []string{`player.mute {"enabled":true}`}},
		{[]string{"speed", "1.5"}, []string{`player.speed {"ratio":1.5}`}},
		{[]string{"speed", "down"}, []string{`player.speed {"delta":-0.25}`}},
		{[]string{"shuffle"}, []string{"queue.shuffle {}"}},
		{[]string{"shuffle", "OFF"}, []string{`queue.shuffle {"enabled":false}`}},
		{[]string{"repeat"}, []string{"queue.repeat {}"}},
		{[]string{"repeat", "one"}, []string{`queue.repeat {"mode":"one"}`}},
		{[]string{"mono", "on"}, []string{`player.mono {"enabled":true}`}},
		{[]string{"eq", "Rock"}, []string{`eq.set {"preset":"Rock"}`}},
		{[]string{"eq", "--band", "3", "4"}, []string{`eq.band {"band":3,"gain":4}`}},
		{[]string{"eq", "--band", "3", "--", "-4"}, []string{`eq.band {"band":3,"gain":-4}`}},
		{[]string{"eq", "--bands", "1,2,3,4,5,6,7,8,9,10"}, []string{`eq.set {"bands":[1,2,3,4,5,6,7,8,9,10]}`}},
		{[]string{"eq", "list"}, []string{"eq.get {}"}},
		{[]string{"device", "usb"}, []string{`device.set {"name":"usb"}`}},
		{[]string{"theme", "Nord"}, []string{`theme.set {"name":"Nord"}`}},
		{[]string{"vis", "next"}, []string{"visualizer.next {}"}},
		{[]string{"vis", "Bars"}, []string{`visualizer.set {"name":"Bars"}`}},
		{[]string{"sleep", "30"}, []string{`sleep.set {"minutes":30}`}},
		{[]string{"sleep", "off"}, []string{`sleep.set {"minutes":0}`}},
		{[]string{"queue", "list"}, []string{`queue.list {"limit":500}`}},
		{[]string{"queue", "add", song}, []string{`queue.add {"paths":` + string(paths) + `}`}},
		{[]string{"queue", "add", "--next", "--play", song}, []string{`queue.add {"paths":` + string(paths) + `,"next":true,"play":true}`}},
		{[]string{"queue", "play", "2"}, []string{`queue.play {"index":1}`}},
		{[]string{"queue", "remove", "2"}, []string{`queue.remove {"index":1}`}},
		{[]string{"queue", "move", "1", "3"}, []string{`queue.move {"from":0,"to":2}`}},
		{[]string{"queue", "clear"}, []string{"queue.clear {}"}},
		{[]string{"queue", "reverse"}, []string{"queue.reverse {}"}},
		{[]string{"playnext", "list"}, []string{`playnext.list {"limit":500}`}},
		{[]string{"playnext", "add", "2"}, []string{`playnext.add {"index":1}`}},
		{[]string{"playnext", "remove", "1"}, []string{`playnext.remove {"index":0}`}},
		{[]string{"playnext", "move", "2", "1"}, []string{`playnext.move {"from":1,"to":0}`}},
		{[]string{"playnext", "clear"}, []string{"playnext.clear {}"}},
		{[]string{"load", "Mix"}, []string{`queue.load {"playlist":"Mix"}`}},
		{[]string{"load", "--provider", "navidrome", "--album", "7"}, []string{`queue.load {"provider":"navidrome","album":"7"}`}},
		{[]string{"load", "--track", "2", "Mix"}, []string{`queue.load {"index":1,"playlist":"Mix"}`}},
		{[]string{"favorite"}, []string{"track.favorite {}"}},
		{[]string{"favorite", "on"}, []string{`track.favorite {"enabled":true}`}},
		{[]string{"rate", "4"}, []string{`track.rate {"rating":4}`}},
		{[]string{"save"}, []string{"track.save {}"}},
		{[]string{"lyrics"}, []string{"lyrics.get {}"}},
		{[]string{"provider", "list"}, []string{"provider.list {}"}},
		{[]string{"provider", "playlists", "local"}, []string{`provider.playlists {"limit":500,"provider":"local"}`}},
		{[]string{"provider", "refresh", "navidrome"}, []string{`provider.refresh {"provider":"navidrome"}`}},
		{[]string{"provider", "tracks", "local", "Mix"}, []string{`provider.tracks {"limit":500,"provider":"local","playlist":"Mix"}`}},
		{[]string{"provider", "album", "navidrome", "7"}, []string{`provider.album_tracks {"limit":500,"provider":"navidrome","album":"7"}`}},
		{[]string{"provider", "artists", "navidrome"}, []string{`provider.artists {"limit":500,"provider":"navidrome"}`}},
		{[]string{"provider", "albums", "navidrome"}, []string{`provider.albums {"limit":100,"provider":"navidrome"}`}},
		{[]string{"provider", "albums", "--limit", "0", "navidrome"}, []string{`provider.albums {"limit":500,"provider":"navidrome"}`}},
		{[]string{"provider", "albums", "--artist", "a1", "navidrome"}, []string{`provider.artist_albums {"limit":500,"provider":"navidrome","artist":"a1"}`}},
		{[]string{"provider", "favorite", "radio", "c:station"}, []string{`provider.favorite {"provider":"radio","playlist":"c:station"}`}},
		{[]string{"provider", "search", "local", "aphex twin"}, []string{`provider.search {"provider":"local","query":"aphex twin"}`}},
		{[]string{"remote", "call", "player.volume", "db=-3"}, []string{`player.volume {"db":-3}`}},
		{[]string{"remote", "state"}, []string{"state.get {}"}},
		{[]string{"quit"}, []string{"app.quit {}"}},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			fake.reset()
			if _, stderr, err := runCLI(t, tc.args...); err != nil {
				t.Fatalf("cliamp %v: %v (stderr %q)", tc.args, err, stderr)
			}
			if got := fake.methods(t); !slices.Equal(got, tc.want) {
				t.Fatalf("calls = %q, want %q", got, tc.want)
			}
		})
	}
}

// A usage error never reaches the running cliamp, and it exits with code 2.
// A value outside the schema of the method is a usage error too.
func TestCLIUsageErrorsSendNothing(t *testing.T) {
	fake := startFakeModel(t, false, nil)
	for _, args := range [][]string{
		{"seek"},
		{"seek", "abc"},
		{"seek", "--to", "1:75"},
		{"seek", "--to", "1e308:00"},
		{"volume", "7"},
		{"volume", "loud"},
		{"speed", "3"},
		{"shuffle", "maybe"},
		{"repeat", "twice"},
		{"eq", "--band", "10", "4"},
		{"eq", "--band", "-1", "Rock"},
		{"eq", "--bands", "1,2,3"},
		{"sleep", "-5"},
		{"sleep", "2000"},
		{"eq", "--band", "0", "20"},
		{"volume", "up", "200"},
		{"seek", "--to", "150%"},
		{"queue", "list", "--limit", "600"},
		{"provider", "search", "--limit", "200", "local", "x"},
		{"provider", "search", "--play", "--limit", "101", "local", "song"},
		{"provider", "search", "--next", "--limit", "0", "local", "song"},
		{"queue", "play", "0"},
		{"queue", "move", "1"},
		{"playnext", "remove", "x"},
		{"rate", "6"},
		{"status", "--format", "{nope}"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			fake.reset()
			_, _, err := runCLI(t, args...)
			if err == nil || exitCode(err) != exitUsage {
				t.Fatalf("cliamp %v = %v (exit %d), want a usage error", args, err, exitCode(err))
			}
			if got := fake.methods(t); len(got) != 0 {
				t.Fatalf("calls = %q, want none", got)
			}
		})
	}
}

// A switch command prints the new state that its call returns.
func TestSwitchCommandsPrintTheNewState(t *testing.T) {
	fake := startFakeModel(t, false, nil)
	fake.state.Queue.Shuffle = true
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"shuffle"}, "Shuffle: on\n"},
		{[]string{"shuffle", "OFF"}, "Shuffle: on\n"},
		{[]string{"mono"}, "Mono: off\n"},
		{[]string{"mute", "toggle"}, "Mute: off\n"},
	} {
		stdout, _, err := runCLI(t, tc.args...)
		if err != nil {
			t.Fatalf("cliamp %v: %v", tc.args, err)
		}
		if stdout != tc.want {
			t.Errorf("cliamp %v printed %q, want %q", tc.args, stdout, tc.want)
		}
	}
}

func TestProviderPlaylistWarningAcrossPages(t *testing.T) {
	startFakeModel(t, false, func(call ipc.Call) (any, *ipc.Error) {
		page := ipc.PlaylistPage{}
		page.Items = []ipc.Playlist{{ID: strconv.Itoa(call.Params.Offset), Name: "Mix"}}
		if call.Params.Offset == 0 {
			page.NextOffset, page.Warning = new(1), "partial library"
		}
		return page, nil
	})
	out, stderr, err := runCLI(t, "provider", "playlists", "local")
	if err != nil || !strings.Contains(out, "Mix") || !strings.Contains(stderr, "partial library") {
		t.Fatalf("text = %q, stderr = %q, err = %v", out, stderr, err)
	}
	out, _, err = runCLI(t, "provider", "playlists", "--json", "local")
	var page ipc.PlaylistPage
	if err != nil || json.Unmarshal([]byte(out), &page) != nil || page.Warning != "partial library" || len(page.Items) != 2 {
		t.Fatalf("JSON = %q, err = %v", out, err)
	}
}

// An error of the running cliamp reaches the user with its message, and the
// command exits with code 1. A cliamp that does not run gives code 3.
func TestCLIReportsCallErrors(t *testing.T) {
	fake := startFakeModel(t, false, func(call ipc.Call) (any, *ipc.Error) {
		if call.Method == "player.next" {
			return nil, ipc.Errorf(ipc.CodeConflict, "the queue is empty")
		}
		return nil, nil
	})
	_, _, err := runCLI(t, "next")
	if err == nil || !strings.Contains(err.Error(), "the queue is empty") || exitCode(err) != exitFailed {
		t.Fatalf("cliamp next = %v (exit %d), want the error of cliamp with exit 1", err, exitCode(err))
	}
	if got := fake.methods(t); !slices.Equal(got, []string{"player.next {}"}) {
		t.Fatalf("calls = %q", got)
	}

	t.Setenv("CLIAMP_CONFIG_DIR", socketDir(t))
	_, _, err = runCLI(t, "next")
	if err == nil || !strings.Contains(err.Error(), "cliamp is not running") || exitCode(err) != exitNotRunning {
		t.Fatalf("cliamp next with no cliamp = %v (exit %d), want exit %d", err, exitCode(err), exitNotRunning)
	}
}

func TestQueueListRefusesMixedRevisions(t *testing.T) {
	startFakeModel(t, false, func(call ipc.Call) (any, *ipc.Error) {
		page := ipc.QueuePage{Revision: uint64(call.Params.Offset + 1)}
		page.Items = []ipc.Track{{Path: "/a.mp3"}}
		if call.Params.Offset == 0 {
			page.NextOffset = new(1)
		}
		return page, nil
	})
	out, _, err := runCLI(t, "queue", "list", "--json")
	if out != "" || err == nil || !strings.Contains(err.Error(), "queue changed") {
		t.Fatalf("queue list = %q, %v", out, err)
	}
}

// A plugin can ignore the offset and send the same page for each call.
func TestListEndsAtARepeatedPage(t *testing.T) {
	fake := startFakeModel(t, false, func(call ipc.Call) (any, *ipc.Error) {
		page := ipc.AlbumPage{}
		page.Items, page.NextOffset = []ipc.Album{{ID: "1", Name: "Album"}}, new(call.Params.Offset+1)
		return page, nil
	})
	out, _, err := runCLI(t, "provider", "albums", "plugin", "--limit", "0", "--json")
	var page ipc.AlbumPage
	if err != nil || json.Unmarshal([]byte(out), &page) != nil || len(page.Items) != 1 || page.NextOffset != nil {
		t.Fatalf("albums = %q, %v, want 1 album", out, err)
	}
	if calls := fake.methods(t); len(calls) != 2 {
		t.Errorf("calls = %q, want 2", calls)
	}
}

// A listing with no rows names the reason: the list is empty, or the offset is
// past the end of a list with tracks.
func TestListWithoutRows(t *testing.T) {
	for _, tc := range []struct {
		command string
		total   int
		want    string
	}{
		{"queue", 0, "The queue is empty.\n"},
		{"queue", 3, "The queue has only 3 tracks.\n"},
		{"playnext", 0, "The play-next order is empty.\n"},
		{"playnext", 1, "The play-next order has only 1 track.\n"},
	} {
		t.Run(fmt.Sprintf("%s of %d", tc.command, tc.total), func(t *testing.T) {
			startFakeModel(t, false, func(ipc.Call) (any, *ipc.Error) {
				return ipc.Page[ipc.Track]{Items: []ipc.Track{}, Total: &tc.total}, nil
			})
			stdout, _, err := runCLI(t, tc.command, "list", "--offset", "9")
			if err != nil || stdout != tc.want {
				t.Fatalf("stdout = %q, %v; want %q", stdout, err, tc.want)
			}
		})
	}
}

// cliamp status prints the state, one line with --format, or the state as
// JSON with --json. The JSON keeps zero values, so a script can read them.
func TestStatusCommand(t *testing.T) {
	fake := startFakeModel(t, false, nil)
	fake.state.Settings.Volume = 0

	stdout, _, err := runCLI(t, "status")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"State:    playing", "Track:    Song", "Artist:   Artist", "Position: 0:30 / 3:00", "Queue:    1 of 2", "Volume:   0.0 dB"} {
		if !strings.Contains(stdout, line+"\n") {
			t.Errorf("status = %q, want the line %q", stdout, line)
		}
	}

	stdout, _, err = runCLI(t, "status", "--format", "{artist} - {title} [{position}/{duration}] {index}/{length}")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Artist - Song [0:30/3:00] 1/2\n"; stdout != want {
		t.Errorf("status --format = %q, want %q", stdout, want)
	}

	stdout, _, err = runCLI(t, "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Settings map[string]any `json:"settings"`
		Queue    map[string]any `json:"queue"`
	}
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		t.Fatalf("status --json = %q: %v", stdout, err)
	}
	for _, key := range []string{"volume", "muted", "speed", "mono"} {
		if _, ok := raw.Settings[key]; !ok {
			t.Errorf("status --json settings = %v, want the key %q", raw.Settings, key)
		}
	}
	for _, key := range []string{"index", "length", "shuffle"} {
		if _, ok := raw.Queue[key]; !ok {
			t.Errorf("status --json queue = %v, want the key %q", raw.Queue, key)
		}
	}
}

// A runtime with no plugins answers a plugin command with the reason.
func TestPluginCommandsWithoutPlugins(t *testing.T) {
	fake := startFakeModel(t, false, nil)
	for _, args := range [][]string{{"plugins", "reload"}, {"plugins", "commands"}, {"plugins", "call", "p", "c"}} {
		_, _, err := runCLI(t, args...)
		if err == nil || !strings.Contains(err.Error(), "the plugins did not start") || exitCode(err) != exitFailed {
			t.Errorf("cliamp %v = %v (exit %d), want the reason with exit %d", args, err, exitCode(err), exitFailed)
		}
	}
	if got := fake.methods(t); len(got) != 0 {
		t.Errorf("calls = %q, want none: the server answers", got)
	}
}

// cliamp status --watch prints the state at once and again on each change.
// It stops when its context ends.
func TestStatusWatchFollowsTheEvents(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", socketDir(t))
	broker := ipc.NewBroker()
	stop, err := startIPC(func(tea.Msg) {}, broker, nil, ipcMethods(true, false), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	publish := func(title string) {
		state := newFakeState()
		state.Track.Title = title
		if title == "Two" {
			state.Track.Artist = ""
		}
		data, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		if err := broker.Publish(ipc.TopicState, data, true); err != nil {
			t.Fatal(err)
		}
	}
	publish("One")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	read := captureLines(t)
	done := make(chan error, 1)
	go func() {
		done <- watchStatus(ctx, false, func(state ipc.State) (string, error) {
			return state.Track.Title + state.Track.Artist, nil
		}, "offline")
	}()
	waitForLine(t, read, "OneArtist")
	publish("Two")
	waitForLine(t, read, "Two")
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("watchStatus = %v, want nil after the cancel", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("watchStatus did not stop after the cancel")
	}
}

// A command that prints only changes ends when its reader closes the pipe, also
// when nothing changes and when cliamp is not running.
func TestWatchEndsWithItsReader(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows reports a closed reader only at the next write")
	}
	for _, tc := range []struct {
		name    string
		running bool
		args    []string
	}{
		{"status with no cliamp", false, []string{"status", "--watch", "--json"}},
		{"status with no change", true, []string{"status", "--watch", "--json"}},
		{"events with no change", true, []string{"remote", "events"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLIAMP_CONFIG_DIR", socketDir(t))
			if tc.running {
				broker := ipc.NewBroker()
				stop, err := startIPC(func(tea.Msg) {}, broker, nil, ipcMethods(true, false), true)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(stop)
				if err := broker.Publish(ipc.TopicState, json.RawMessage(`{}`), true); err != nil {
					t.Fatal(err)
				}
			}
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			orig := os.Stdout
			os.Stdout = w
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- buildApp().Run(ctx, append([]string{"cliamp"}, tc.args...)) }()
			t.Cleanup(func() {
				cancel()
				os.Stdout = orig
				_ = w.Close()
			})
			if _, err := r.Read(make([]byte, 4096)); err != nil {
				t.Fatal(err)
			}
			_ = r.Close()
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("cliamp %v = %v, want no error", tc.args, err)
				}
			case <-time.After(10 * time.Second):
				t.Errorf("cliamp %v goes on without a reader", tc.args)
			}
		})
	}
}

// captureLines sends os.Stdout to a pipe until the test ends and returns a
// channel with each line.
func captureLines(t *testing.T) <-chan string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		defer r.Close()
		buf := make([]byte, 4096)
		var pending string
		for {
			n, err := r.Read(buf)
			pending += string(buf[:n])
			for {
				i := strings.IndexByte(pending, '\n')
				if i < 0 {
					break
				}
				lines <- pending[:i]
				pending = pending[i+1:]
			}
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		os.Stdout = orig
		_ = w.Close()
	})
	return lines
}

func waitForLine(t *testing.T, lines <-chan string, want string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case line := <-lines:
			if line == want {
				return
			}
		case <-deadline:
			t.Fatalf("no line %q", want)
		}
	}
}

func TestParseSwitch(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		want    *bool
		wantErr bool
	}{
		{args: nil},
		{args: []string{"on"}, want: new(true)},
		{args: []string{"ON"}, want: new(true)},
		{args: []string{"off"}, want: new(false)},
		{args: []string{"toggle"}},
		{args: []string{"yes"}, wantErr: true},
	} {
		got, err := parseSwitch(tc.args)
		if (err != nil) != tc.wantErr || (err != nil && exitCode(err) != exitUsage) {
			t.Fatalf("parseSwitch(%q) error = %v, want error %v with exit %d", tc.args, err, tc.wantErr, exitUsage)
		}
		if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
			t.Fatalf("parseSwitch(%q) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestParsePositionAndClock(t *testing.T) {
	for _, tc := range []struct {
		arg     string
		want    int
		wantErr bool
	}{
		{arg: "1", want: 0},
		{arg: "12", want: 11},
		{arg: "0", wantErr: true},
		{arg: "-1", wantErr: true},
		{arg: "x", wantErr: true},
	} {
		got, err := parsePosition(tc.arg, "position")
		if (err != nil) != tc.wantErr || !tc.wantErr && got != tc.want {
			t.Errorf("parsePosition(%q) = %d, %v; want %d, error %v", tc.arg, got, err, tc.want, tc.wantErr)
		}
	}
	for _, tc := range []struct {
		arg     string
		want    float64
		wantErr bool
	}{
		{arg: "90", want: 90},
		{arg: "1:30", want: 90},
		{arg: "1:02:03", want: 3723},
		{arg: "0:05.5", want: 5.5},
		{arg: "1:60", wantErr: true},
		{arg: "1:2:3:4", wantErr: true},
		{arg: "-1", wantErr: true},
		{arg: "NaN", wantErr: true},
		{arg: "a:b", wantErr: true},
	} {
		got, err := parseClock(tc.arg)
		if (err != nil) != tc.wantErr || !tc.wantErr && got != tc.want {
			t.Errorf("parseClock(%q) = %v, %v; want %v, error %v", tc.arg, got, err, tc.want, tc.wantErr)
		}
	}
	for _, tc := range []struct {
		seconds float64
		want    string
	}{
		{0, "0:00"}, {59.9, "0:59"}, {61, "1:01"}, {3723, "1:02:03"}, {-5, "0:00"}, {math.NaN(), "0:00"}, {math.Inf(1), "0:00"},
	} {
		if got := clock(tc.seconds); got != tc.want {
			t.Errorf("clock(%v) = %q, want %q", tc.seconds, got, tc.want)
		}
	}
}

func TestTrackName(t *testing.T) {
	for _, tc := range []struct {
		track ipc.Track
		want  string
	}{
		{ipc.Track{Path: "/music/a.flac", Title: "Song", Artist: "Artist"}, "Artist - Song"},
		{ipc.Track{Path: "/music/a.flac", Title: "Song"}, "Song"},
		{ipc.Track{Path: "/music/a.flac"}, "a.flac"},
		{ipc.Track{Path: "/music/a.flac", Artist: "Artist"}, "Artist - a.flac"},
	} {
		if got := trackName(tc.track); got != tc.want {
			t.Errorf("trackName(%+v) = %q, want %q", tc.track, got, tc.want)
		}
	}
}

// A media client sets a volume of 0.5 as -0.02 dB. The commands print it as
// 0.0 dB, not as -0.0 dB.
func TestCLILevelNearZeroHasNoSign(t *testing.T) {
	fake := startFakeModel(t, false, nil)
	for _, tc := range []struct {
		db   float64
		want string
	}{
		{-0.0206, "0.0"},
		{0.0206, "0.0"},
		{-0.05, "-0.1"},
		{-6, "-6.0"},
	} {
		fake.mu.Lock()
		fake.state.Settings.Volume = tc.db
		fake.mu.Unlock()
		for _, cmd := range []struct {
			args []string
			want string
		}{
			{[]string{"volume"}, "Volume: " + tc.want + " dB\n"},
			{[]string{"status"}, "Volume:   " + tc.want + " dB\n"},
			{[]string{"status", "--format", "{volume}"}, tc.want + "\n"},
		} {
			stdout, _, err := runCLI(t, cmd.args...)
			if err != nil || !strings.Contains("\n"+stdout, "\n"+cmd.want) {
				t.Errorf("%v at %v dB = %q, %v; want the line %q", cmd.args, tc.db, stdout, err, cmd.want)
			}
		}
	}
	stdout, _ := captureOutput(t, func() { _ = printEQBands("Custom", []float64{-0.02}, nil) })
	if strings.Contains(stdout, "-0.0") {
		t.Errorf("EQ = %q, want no -0.0 dB", stdout)
	}
}

func TestExpandStatus(t *testing.T) {
	state := newFakeState()
	fields := statusFields(state)
	for _, tc := range []struct {
		format  string
		want    string
		wantErr bool
	}{
		{format: "{artist} - {title}", want: "Artist - Song"},
		{format: "{state} {volume} dB", want: "playing -6.0 dB"},
		{format: "{index}/{length} {shuffle} {repeat}", want: "1/2 off off"},
		{format: "no fields", want: "no fields"},
		{format: "an open { brace", want: "an open { brace"},
		{format: "{nope}", wantErr: true},
	} {
		got, err := expandStatus(tc.format, fields)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("expandStatus(%q) = %q, %v; want %q, error %v", tc.format, got, err, tc.want, tc.wantErr)
		}
	}

	state.Track, state.Queue.Index, state.Player.Duration = nil, -1, 0
	fields = statusFields(state)
	if fields["title"] != "" || fields["index"] != "" || fields["duration"] != "" {
		t.Errorf("fields without a track = %v, want no title, index or duration", fields)
	}
}

// A watched status moves the clock of a state that plays between events, at
// the speed of the player, and stops at the end of the track.
func TestAdvanceClock(t *testing.T) {
	at := time.Unix(1000, 0)
	for _, tc := range []struct {
		name  string
		state func(*ipc.State)
		after time.Duration
		want  float64
	}{
		{name: "playing", after: 2 * time.Second, want: 32},
		{name: "double speed", state: func(s *ipc.State) { s.Settings.Speed = 2 }, after: 2 * time.Second, want: 34},
		{name: "track that keeps normal speed", state: func(s *ipc.State) { s.Settings.Speed, s.Player.Speed = 2, 1 }, after: 2 * time.Second, want: 32},
		{name: "paused", state: func(s *ipc.State) { s.Player.State = "paused" }, after: 2 * time.Second, want: 30},
		{name: "buffering", state: func(s *ipc.State) { s.Player.Buffering = true }, after: 2 * time.Second, want: 30},
		{name: "end of the track", after: time.Hour, want: 180},
		{name: "live stream", state: func(s *ipc.State) { s.Player.Duration = 0 }, after: time.Hour, want: 3630},
	} {
		state := newFakeState()
		if tc.state != nil {
			tc.state(&state)
		}
		if got := advanceClock(state, at, at.Add(tc.after)).Player.Position; got != tc.want {
			t.Errorf("%s: position = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestExitCodesAndCallErrors(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	if got := exitCode(usageErrorf("bad")); got != exitUsage {
		t.Errorf("exitCode(usage) = %d, want %d", got, exitUsage)
	}
	if got := exitCode(userIPCError(fmt.Errorf("dial: %w", ipc.ErrNotRunning))); got != exitNotRunning {
		t.Errorf("exitCode(not running) = %d, want %d", got, exitNotRunning)
	}
	for _, args := range [][]string{{"show", "a/b"}, {"copy", "a/b", "New"}} {
		if _, _, err := runCLI(t, append([]string{"playlist"}, args...)...); err == nil || exitCode(err) != exitFailed {
			t.Errorf("exitCode(playlist %v) = %d for %v, want %d", args, exitCode(err), err, exitFailed)
		}
	}
	if got := exitCode(errors.New("other")); got != exitFailed {
		t.Errorf("exitCode(other) = %d, want %d", got, exitFailed)
	}
	if got := exitCode(fmt.Errorf("build plugin: %w", &exec.ExitError{})); got != exitFailed {
		t.Errorf("exitCode(failed child process) = %d, want %d", got, exitFailed)
	}

	failure := ipc.Errorf(ipc.CodeNotFound, "no theme named %q", "x")
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{name: "no error"},
		{name: "deadline", err: fmt.Errorf("call: %w", context.DeadlineExceeded), want: "player.next did not finish within 10s"},
		{name: "error of cliamp", err: failure, want: failure.Error()},
		{name: "closed", err: ipc.ErrClientClosed, want: "cliamp closed the connection"},
		{name: "end of file", err: io.EOF, want: "cliamp closed the connection"},
	} {
		got := callError("player.next", callTimeout, tc.err)
		if (got == nil) != (tc.want == "") || got != nil && got.Error() != tc.want {
			t.Errorf("%s: callError = %v, want %q", tc.name, got, tc.want)
		}
	}
	var asFailure *ipc.Error
	if err := callError("theme.set", callTimeout, failure); !errors.As(err, &asFailure) || asFailure.Code != ipc.CodeNotFound {
		t.Errorf("callError keeps the code of cliamp: %v", err)
	}
}

// A call that resolves or loads a list gets the long time limit.
func TestCallTimeoutFor(t *testing.T) {
	for method, want := range map[string]time.Duration{
		"player.next":     callTimeout,
		"state.get":       callTimeout,
		"queue.add":       longCallTimeout,
		"queue.load":      longCallTimeout,
		"provider.search": longCallTimeout,
		"plugin.call":     pluginCallTimeout,
	} {
		if got := callTimeoutFor(method); got != want {
			t.Errorf("callTimeoutFor(%s) = %v, want %v", method, got, want)
		}
	}
}

// A call takes at most 1000 paths. cliamp play and cliamp queue add send a
// longer list in more calls and print the sum.
func TestQueueAddManyPaths(t *testing.T) {
	paths := make([]string, 2*ipc.MaxListItems+1)
	for i := range paths {
		paths[i] = fmt.Sprintf("https://example.com/%d.mp3", i)
	}
	// found is the number of tracks that each call finds. -1 fails the call.
	for _, tc := range []struct {
		name     string
		args     []string
		paths    int
		found    []int
		want     string // stdout
		wantErr  string
		wantPlay []bool // one for each call
	}{
		{name: "one full call", args: []string{"queue", "add"}, paths: 1000, found: []int{1000},
			want: "Added 1000 tracks.\n", wantPlay: []bool{false}},
		{name: "one path more", args: []string{"queue", "add"}, paths: 1001, found: []int{1000, 1},
			want: "Added 1001 tracks.\n", wantPlay: []bool{false, false}},
		{name: "queue without add", args: []string{"queue"}, paths: 1001, found: []int{1000, 1},
			want: "Added 1001 tracks.\n", wantPlay: []bool{false, false}},
		{name: "play", args: []string{"play"}, paths: 2001, found: []int{990, 1000, 1},
			want: "Added 1991 tracks.\nPlaying: Track 0\n", wantPlay: []bool{true, false, false}},
		{name: "play next", args: []string{"queue", "add", "--next", "--play"}, paths: 1001, found: []int{1000, 1},
			want: "Added 1001 tracks.\nPlaying: Track 0\n", wantPlay: []bool{true, false}},
		{name: "no track in the first call", args: []string{"play"}, paths: 2001, found: []int{0, 5, 1},
			want: "Added 6 tracks.\nPlaying: Track 0\n", wantPlay: []bool{true, true, false}},
		{name: "no track in the last call", args: []string{"queue", "add"}, paths: 1001, found: []int{1000, 0},
			want: "Added 1000 tracks.\n", wantPlay: []bool{false, false}},
		{name: "no track", args: []string{"queue", "add"}, paths: 1001, found: []int{0, 0},
			wantErr: "found no playable tracks", wantPlay: []bool{false, false}},
		{name: "second call fails", args: []string{"queue", "add"}, paths: 2001, found: []int{1000, -1, 1},
			want: "Added 1000 tracks.\n", wantErr: "a playlist file is damaged", wantPlay: []bool{false, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []ipc.Params
			startFakeModel(t, true, func(call ipc.Call) (any, *ipc.Error) {
				n := tc.found[len(calls)]
				length := 0
				for _, found := range tc.found[:len(calls)] {
					length += max(found, 0)
				}
				calls = append(calls, call.Params)
				switch n {
				case -1:
					return nil, ipc.Errorf(ipc.CodeFailed, "a playlist file is damaged")
				case 0:
					return nil, &ipc.Error{Code: ipc.CodeFailed, Message: "found no playable tracks", Data: json.RawMessage(`{"added":0}`)}
				}
				state := newFakeState()
				state.Queue.Length = length + n
				return ipc.AddResult{Added: n, Index: length, Items: []ipc.Track{{Path: "/a", Title: fmt.Sprint("Track ", length), Index: length}}, State: state}, nil
			})
			stdout, _, err := runCLI(t, append(slices.Clone(tc.args), paths[:tc.paths]...)...)
			if stdout != tc.want || (err == nil) != (tc.wantErr == "") || err != nil && (err.Error() != tc.wantErr || exitCode(err) != exitFailed) {
				t.Errorf("cliamp %v printed %q with error %v, want %q with error %q", tc.args, stdout, err, tc.want, tc.wantErr)
			}
			var sent []string
			var play []bool
			for _, params := range calls {
				if len(params.Paths) > ipc.MaxListItems || params.Next != slices.Contains(tc.args, "--next") {
					t.Errorf("a call has %d paths and next %v", len(params.Paths), params.Next)
				}
				sent = append(sent, params.Paths...)
				play = append(play, params.Play)
			}
			if !slices.Equal(play, tc.wantPlay) {
				t.Errorf("play of each call = %v, want %v", play, tc.wantPlay)
			}
			if !slices.Equal(sent, paths[:len(sent)]) || err == nil && len(sent) != tc.paths {
				t.Errorf("the calls hold %d paths of %d, or another order", len(sent), tc.paths)
			}
		})
	}
}

// With --json, the sum of the calls has the shape of one result: the index
// and the items of the first new tracks, and the last state.
func TestQueueAddManyPathsJSON(t *testing.T) {
	calls := 0
	startFakeModel(t, true, func(call ipc.Call) (any, *ipc.Error) {
		calls++
		state := newFakeState()
		state.Queue.Length = 4 + calls*10
		return ipc.AddResult{Added: 10, Index: calls*10 - 6, Items: []ipc.Track{{Path: fmt.Sprint("/", calls), Index: calls*10 - 6}}, State: state}, nil
	})
	args := []string{"queue", "add", "--json"}
	for i := range ipc.MaxListItems + 1 {
		args = append(args, fmt.Sprintf("https://example.com/%d.mp3", i))
	}
	stdout, _, err := runCLI(t, args...)
	if err != nil {
		t.Fatal(err)
	}
	var got ipc.AddResult
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v in %s", err, stdout)
	}
	if calls != 2 || got.Added != 20 || got.Index != 4 || len(got.Items) != 1 || got.Items[0].Path != "/1" || got.State.Queue.Length != 24 {
		t.Fatalf("%d calls, result %+v; want 20 tracks from index 4 and the last state", calls, got)
	}
}

func TestQueuePaths(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "song.mp3"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, tc := range []struct {
		arg     string
		want    string
		wantErr bool
	}{
		{arg: "song.mp3", want: filepath.Join(dir, "song.mp3")},
		{arg: "*.mp3", want: filepath.Join(dir, "*.mp3")},
		{arg: "https://example.com/a.mp3", want: "https://example.com/a.mp3"},
		{arg: "spotify:track:abc", want: "spotify:track:abc"},
		{arg: "missing.mp3", wantErr: true},
	} {
		got, err := queuePaths([]string{tc.arg})
		if (err != nil) != tc.wantErr || !tc.wantErr && (len(got) != 1 || got[0] != tc.want) {
			t.Errorf("queuePaths(%q) = %q, %v; want %q, error %v", tc.arg, got, err, tc.want, tc.wantErr)
		}
		if err != nil && exitCode(err) != exitUsage {
			t.Errorf("queuePaths(%q) exit code = %d, want %d", tc.arg, exitCode(err), exitUsage)
		}
	}
}

// The running cliamp has its own working directory. It still finds a file whose
// name starts like a URI or cannot go through JSON.
func TestQueuePathsReachTheFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux allows these file names")
	}
	for _, name := range []string{"Bach: Suite.wav", "caf\xe9 #1.mp3"} {
		t.Run(fmt.Sprintf("%q", name), func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Skipf("the file system refuses the name: %v", err)
			}
			t.Chdir(dir)
			paths, err := queuePaths([]string{name})
			if err != nil {
				t.Fatal(err)
			}
			line, err := json.Marshal(ipc.Params{Paths: paths})
			if err != nil {
				t.Fatal(err)
			}
			var sent ipc.Params
			if err := json.Unmarshal(line, &sent); err != nil {
				t.Fatal(err)
			}
			t.Chdir(t.TempDir())
			got, err := resolve.Args(sent.Paths)
			if err != nil || len(got.Tracks) != 1 || got.Tracks[0].Path != path {
				t.Fatalf("cliamp finds %+v, %v for %q, want %q", got.Tracks, err, sent.Paths, path)
			}
		})
	}
}

// The first call starts the track. The track can fail before the last call
// ends, and the command still reports it.
func TestPlayManyPathsReportsAFailedStart(t *testing.T) {
	failed := ipc.State{Player: ipc.PlayerState{State: "stopped", StreamError: "http status 404 Not Found"}, Queue: newFakeState().Queue}
	calls := 0
	startFakeModel(t, true, func(call ipc.Call) (any, *ipc.Error) {
		if call.Method == "state.get" {
			return failed, nil
		}
		state := failed
		if calls++; calls == 1 {
			state = newFakeState()
			state.Player.Buffering = true
		}
		return ipc.AddResult{Added: len(call.Params.Paths), Items: []ipc.Track{*newFakeState().Track}, State: state}, nil
	})
	args := []string{"play"}
	for i := range ipc.MaxListItems + 1 {
		args = append(args, fmt.Sprintf("https://example.com/%d.mp3", i))
	}
	stdout, _, err := runCLI(t, args...)
	if want := "Artist - Song did not start: http status 404 Not Found"; err == nil || err.Error() != want || stdout != "Added 1001 tracks.\n" || calls != 2 {
		t.Fatalf("%d calls printed %q with error %v, want 2 calls and %q", calls, stdout, err, want)
	}
}

// A command that starts a track waits until the track plays. When the track
// does not start, the command fails with the reason and does not say that the
// track plays.
func TestCLIWaitsForTheStart(t *testing.T) {
	song := filepath.Join(t.TempDir(), "song.mp3")
	if err := os.WriteFile(song, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	loading := newFakeState()
	loading.Player.Buffering = true
	plays := newFakeState()
	failed := ipc.State{Player: ipc.PlayerState{State: "stopped", StreamError: "http status 404 Not Found"}, Queue: loading.Queue}
	// The queue skips a video that is unavailable, so another track plays.
	skipped := newFakeState()
	skipped.Track = &ipc.Track{Path: "/music/other.flac", Title: "Other"}
	skipped.Queue.Index = 1
	// The directory of a station can give it a new URL.
	moved := newFakeState()
	moved.Track = &ipc.Track{Path: "https://new.example.com/live", Title: "Now", Station: "Song"}

	limit, poll := startLimit, startPoll
	t.Cleanup(func() { startLimit, startPoll = limit, poll })
	startPoll = time.Millisecond
	for _, end := range []struct {
		name    string
		state   ipc.State
		limit   time.Duration
		wantOut string
		wantErr string
	}{
		{name: "plays", state: plays, limit: limit, wantOut: "Playing: "},
		{name: "fails", state: failed, limit: limit, wantErr: "Artist - Song did not start: http status 404 Not Found"},
		{name: "skipped", state: skipped, limit: limit, wantErr: "Artist - Song did not start. Other plays instead"},
		{name: "moved station", state: moved, limit: limit, wantOut: "Playing: "},
		{name: "loads too long", state: loading, limit: 200 * time.Millisecond, wantOut: "Loading: "},
	} {
		for _, args := range [][]string{
			{"play", song},
			{"queue", "add", "--play", song},
			{"queue", "play", "1"},
			{"load", "Mix"},
			{"provider", "search", "--play", "local", "song"},
			{"open", "cliamp://play?url=https://example.com/song.mp3"},
			{"open", "cliamp://play?provider=navidrome&playlist=Mix"},
		} {
			t.Run(end.name+"/"+strings.Join(args[:len(args)-1], " "), func(t *testing.T) {
				polls := 0
				fake := startFakeModel(t, false, func(call ipc.Call) (any, *ipc.Error) {
					if call.Method != "state.get" {
						return nil, nil
					}
					// The first answer still loads.
					if polls++; polls > 1 {
						return end.state, nil
					}
					return nil, nil
				})
				fake.state = loading
				startLimit = end.limit

				stdout, _, err := runCLI(t, args...)
				if end.wantErr != "" {
					if err == nil || err.Error() != end.wantErr || exitCode(err) != exitFailed {
						t.Fatalf("error = %v (exit %d), want %q", err, exitCode(err), end.wantErr)
					}
				} else if err != nil {
					t.Fatal(err)
				}
				least := 2
				if end.limit != limit {
					least = 1 // on a busy computer, 1 answer can need the short limit
				}
				if polls < least {
					t.Fatalf("the command asked for the state %d times, want a wait", polls)
				}
				if args[0] == "open" {
					return
				}
				for _, word := range []string{"Playing: ", "Loading: "} {
					if strings.Contains(stdout, word) != (word == end.wantOut) {
						t.Fatalf("printed %q, want %q", stdout, end.wantOut)
					}
				}
			})
		}
	}
}
