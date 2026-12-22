//go:build linux

package e2e

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// screenOf reads the screen id from `cliamp status --json`. It returns ""
// when the output has no screen field.
func screenOf(e *env) string {
	e.t.Helper()
	var s struct {
		Screen *struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		} `json:"screen"`
	}
	out := e.ok("status", "--json")
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		e.t.Fatalf("status --json: %v: %s", err, out)
	}
	if s.Screen == nil {
		return ""
	}
	if s.Screen.Label == "" {
		e.t.Errorf("screen %q has no label", s.Screen.ID)
	}
	return s.Screen.ID
}

// TestHeadlessKeymap checks that headless mode has no screen and no keys.
func TestHeadlessKeymap(t *testing.T) {
	e := newEnv(t)
	e.startDaemon()

	if id := screenOf(e); id != "" {
		t.Errorf("headless status has screen %q, want none", id)
	}
	if raw := e.ok("status", "--json"); strings.Contains(raw, `"screen"`) {
		t.Errorf("headless status --json has a screen field:\n%s", raw)
	}

	// theme default is the reference for the exit code of an unavailable method.
	ref := e.fails("theme", "default")
	for _, args := range [][]string{{"keymap"}, {"keymap", "--json"}} {
		r := e.fails(args...)
		if r.code != ref.code {
			t.Errorf("cliamp %s exit = %d, want %d like theme default", strings.Join(args, " "), r.code, ref.code)
		}
		if !strings.Contains(r.stderr, "unavailable") && !strings.Contains(r.stderr, "not available") {
			t.Errorf("cliamp %s does not say unavailable:\n%s", strings.Join(args, " "), r)
		}
		if !strings.Contains(r.stderr, "headless mode has no screen and no keys") {
			t.Errorf("cliamp %s does not give the reason:\n%s", strings.Join(args, " "), r)
		}
	}
	if f := e.reject("keymap.get", nil); f.Code != "unavailable" || !strings.Contains(f.Message, "headless mode has no screen and no keys") {
		t.Errorf("keymap.get = %s %q, want unavailable with the reason", f.Code, f.Message)
	}
}

type keymapRow struct {
	Keys    []string `json:"keys"`
	Label   string   `json:"label"`
	Action  string   `json:"action"`
	Section string   `json:"section"`
}

// TestTUIKeymap follows the screen and the keymap of the TUI while the
// keyboard moves between the playlist and the file browser.
func TestTUIKeymap(t *testing.T) {
	e := newEnv(t)
	tu := e.startTUI(fx.library[0].path)
	tu.waitText(0, fx.library[0].title)
	e.waitSocket(tu.proc)

	// Subscribe before any key, so the retained state comes first.
	sub := e.dial()
	sub.send(map[string]any{"version": 3, "id": "sub", "method": "events.subscribe", "params": map[string]any{"topics": []string{"state"}}})
	if ack := sub.recv(5 * waitScale * time.Second); ack == nil || ack["ok"] != true {
		t.Fatalf("subscribe ack = %v", ack)
	}
	if ev := sub.recv(5 * waitScale * time.Second); ev == nil || field(ev, "data.screen.id") != "playlist" {
		t.Fatalf("retained state = %v, want screen playlist", ev)
	}

	waitScreen := func(want string) {
		t.Helper()
		waitFor(t, 10*time.Second, "screen "+want, func() (bool, string) {
			got := screenOf(e)
			return got == want, got
		})
	}
	waitScreen("playlist")

	tu.press("o")
	waitScreen("file_browser")

	t.Log("a state event arrives on the screen change")
	sawBrowser := false
	deadline := time.Now().Add(5 * waitScale * time.Second)
	for !sawBrowser && time.Now().Before(deadline) {
		ev := sub.recv(time.Until(deadline))
		if ev == nil {
			break
		}
		sawBrowser = ev["event"] == "state" && field(ev, "data.screen.id") == "file_browser"
	}
	if !sawBrowser {
		t.Error("no state event with screen file_browser after the key o")
	}

	t.Log("keymap --json starts with the current section and has the main section")
	var km struct {
		Screen struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		} `json:"screen"`
		Items []keymapRow `json:"items"`
	}
	out := e.ok("keymap", "--json")
	if err := json.Unmarshal([]byte(out), &km); err != nil {
		t.Fatalf("keymap --json: %v: %s", err, tail(out, 500))
	}
	if km.Screen.ID != "file_browser" || km.Screen.Label == "" {
		t.Errorf("keymap screen = %+v, want file_browser with a label", km.Screen)
	}
	if len(km.Items) == 0 || km.Items[0].Section != "current" {
		t.Fatalf("first keymap row = %+v, want section current", km.Items)
	}
	sections := map[string]int{}
	for _, row := range km.Items {
		sections[row.Section]++
		if len(row.Keys) == 0 || row.Label == "" || row.Action == "" {
			t.Errorf("incomplete keymap row %+v", row)
		}
	}
	for _, want := range []string{"current", "main"} {
		if sections[want] == 0 {
			t.Errorf("keymap has no %s rows: %v", want, sections)
		}
	}
	// The current rows come before the main rows.
	seenMain := false
	for _, row := range km.Items {
		seenMain = seenMain || row.Section == "main"
		if seenMain && row.Section == "current" {
			t.Errorf("a current row follows a main row: %+v", row)
		}
	}

	t.Log("keymap prints the Screen line and the section titles")
	text := e.ok("keymap")
	for _, want := range []string{"Screen: " + km.Screen.Label, "Current: " + km.Screen.Label, "Player and library"} {
		if !strings.Contains(text, want) {
			t.Errorf("keymap output lacks %q:\n%s", want, tail(text, 1500))
		}
	}
	if !strings.HasPrefix(text, "Screen: ") {
		t.Errorf("keymap output does not start with the Screen line:\n%s", head(text, 300))
	}

	tu.press("\x1b")
	waitScreen("playlist")
	tu.press("q")
	if code := tu.wait(15 * time.Second); code != 0 {
		t.Fatalf("exit status after q = %d", code)
	}
}
