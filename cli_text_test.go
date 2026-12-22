package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/bjarneo/cliamp/ipc"
)

// hostile is text that writes to the clipboard, sets the window title, clears
// the screen and starts a new line when a terminal gets it unchanged. Clean
// text has only " end" in its place.
const hostile = "\x1b]52;c;cHduZWQ=\x07\x1b]0;NEWTITLE\x1b\\\x1b[2J\x7f\u0085\nend"

// addHostile adds hostile to each string in a decoded JSON value.
func addHostile(v any) any {
	switch v := v.(type) {
	case string:
		return v + hostile
	case []any:
		for i := range v {
			v[i] = addHostile(v[i])
		}
	case map[string]any:
		for key := range v {
			if key != "section" { // cliamp keymap selects its rows by this name
				v[key] = addHostile(v[key])
			}
		}
	}
	return v
}

// hostileModel answers each call as fakeModel does, with hostile in each
// string of the result.
func hostileModel(t *testing.T) *fakeModel {
	t.Helper()
	var fake *fakeModel
	fake = startFakeModel(t, false, func(call ipc.Call) (any, *ipc.Error) {
		result := fake.defaultResult(call)
		switch call.Method {
		case "state.get":
			state := result.(ipc.State)
			state.Track.Station, state.Track.StreamTitle = "Station", "Now"
			state.Player.StreamError, state.Queue.Source = "stream error", "Mix"
			state.Settings.Device, state.Settings.Visualizer = "Speaker", "Bars"
			state.Settings.Theme = &ipc.Theme{Name: "Nord"}
			result = state
		case "provider.playlists":
			page := result.(ipc.PlaylistPage)
			page.Warning = "a warning"
			result = page
		case "keymap.get":
			result = ipc.Keymap{Screen: ipc.Screen{ID: "plugin", Label: "Plugin"}, Items: []ipc.KeymapRow{{Label: "p", Action: "a plugin action", Section: "plugins"}}}
		case "player.next":
			return nil, ipc.Errorf(ipc.CodeFailed, "no track"+hostile)
		}
		data, err := json.Marshal(result)
		if err != nil {
			t.Error(err)
		}
		var decoded any
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Error(err)
		}
		return addHostile(decoded), nil
	})
	return fake
}

// A title, a station name or a lyrics line can hold escape codes. No command
// prints them, or any other control character, to the terminal.
func TestCLIPrintsNoControlCharacters(t *testing.T) {
	hostileModel(t)
	const url = "https://example.com/a.mp3"
	for _, tc := range []struct {
		args []string
		want string // part of the output
	}{
		{[]string{"play", url}, "Playing: Artist end - Song end\n"},
		{[]string{"status"}, "Track:    Song end\n"},
		{[]string{"status", "--format", "{artist}|{title}|{album}|{path}|{station}|{stream_title}|{eq}|{visualizer}"},
			"Artist end|Song end|Album end|/music/song.flac end|Station end|Now end|Flat end|Bars end\n"},
		{[]string{"queue"}, "Artist end - Song end"},
		{[]string{"queue", "add", url}, "Added 1 track.\n"},
		{[]string{"queue", "play", "1"}, "Playing: Artist end - Song end\n"},
		{[]string{"playnext", "list"}, "Next end"},
		{[]string{"load", "Mix"}, "Playing: Artist end - Song end\n"},
		{[]string{"lyrics"}, "[0:01] line end\n"},
		{[]string{"save"}, "Saved: /music/saved.flac end\n"},
		{[]string{"eq"}, "EQ: Flat end\n"},
		{[]string{"eq", "Rock"}, "EQ: Flat end\n"},
		{[]string{"eq", "list"}, "Rock end\n"},
		{[]string{"device"}, "Audio device: Speaker end\n"},
		{[]string{"device", "list"}, "* two end\n"},
		{[]string{"theme"}, "Theme: Nord end\n"},
		{[]string{"theme", "list"}, "* two end\n"},
		{[]string{"vis"}, "Visualizer: Bars end\n"},
		{[]string{"vis", "list"}, "* two end\n"},
		{[]string{"keymap"}, "a plugin action end"},
		{[]string{"provider", "list"}, "Local end"},
		{[]string{"provider", "playlists", "local"}, "a warning end\n"},
		{[]string{"provider", "refresh", "navidrome"}, "Refreshed. The provider lists 1 entry.\n"},
		{[]string{"provider", "tracks", "local", "Mix"}, "Next end"},
		{[]string{"provider", "album", "navidrome", "7"}, "Next end"},
		{[]string{"provider", "artists", "navidrome"}, "Artist end"},
		{[]string{"provider", "albums", "navidrome"}, "Album end"},
		{[]string{"provider", "search", "local", "x"}, "Next end"},
		{[]string{"provider", "search", "--play", "local", "x"}, "Playing: Next end\n"},
		{[]string{"provider", "catalog", "radio"}, "Loaded 1 entry."},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			stdout, stderr, err := runCLI(t, tc.args...)
			if err != nil {
				t.Fatal(err)
			}
			out := stdout + stderr
			if !strings.Contains(out, tc.want) {
				t.Errorf("output = %q, want %q in it", out, tc.want)
			}
			if strings.ContainsFunc(out, func(r rune) bool { return r != '\n' && unicode.IsControl(r) }) {
				t.Errorf("output has a control character: %q", out)
			}
		})
	}

	_, _, err := runCLI(t, "next")
	if err == nil {
		t.Fatal("cliamp next returned no error")
	}
	if got, want := captureStderr(t, func() { printError(err) }), err.Error(); got != strings.ReplaceAll(want, hostile, "\nend")+"\n" {
		t.Errorf("printError(%q) = %q", want, got)
	}

	// The format is text of the user, so it can hold escape codes.
	stdout, _, err := runCLI(t, "status", "--format", "\x1b[1m{title}\x1b[0m")
	if want := "\x1b[1mSong end\x1b[0m\n"; err != nil || stdout != want {
		t.Errorf("status with an escape code in the format = %q, %v, want %q", stdout, err, want)
	}
}

// JSON output keeps the exact text, because JSON escapes it.
func TestCLIJSONKeepsTheExactText(t *testing.T) {
	hostileModel(t)
	for _, args := range [][]string{
		{"status", "--json"},
		{"queue", "--json"},
		{"queue", "add", "--json", "https://example.com/a.mp3"},
		{"lyrics", "--json"},
		{"provider", "tracks", "--json", "local", "Mix"},
		{"provider", "albums", "--json", "navidrome"},
		{"remote", "state"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			stdout, _, err := runCLI(t, args...)
			if err != nil {
				t.Fatal(err)
			}
			var got any
			if err := json.Unmarshal([]byte(stdout), &got); err != nil {
				t.Fatalf("%v in %q", err, stdout)
			}
			texts := jsonStrings(got)
			if !slices.ContainsFunc(texts, func(s string) bool { return strings.HasSuffix(s, hostile) }) {
				t.Errorf("no text is exact: %q", texts)
			}
			if slices.ContainsFunc(texts, func(s string) bool { return strings.HasSuffix(s, " end") }) {
				t.Errorf("a text is not exact: %q", texts)
			}
		})
	}
}

// jsonStrings returns each string in a decoded JSON value.
func jsonStrings(v any) []string {
	var out []string
	switch v := v.(type) {
	case string:
		out = append(out, v)
	case []any:
		for _, item := range v {
			out = append(out, jsonStrings(item)...)
		}
	case map[string]any:
		for _, item := range v {
			out = append(out, jsonStrings(item)...)
		}
	}
	return out
}
