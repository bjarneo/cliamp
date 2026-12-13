//go:build linux

package e2e

import (
	"bufio"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestCLIWithoutPlayer runs the commands that need no running player, and
// the remote commands with no player.
func TestCLIWithoutPlayer(t *testing.T) {
	e := newEnv(t)

	if out := e.ok("--version"); !strings.Contains(out, e2eVersion) {
		t.Errorf("--version = %q, want %s", out, e2eVersion)
	}
	help := e.ok("--help")
	for _, want := range []string{"playlist", "remote", "--daemon", "status"} {
		if !strings.Contains(help, want) {
			t.Errorf("--help lacks %q", want)
		}
	}
	if out := e.ok("playlist", "show", "--help"); !strings.Contains(out, "--json") {
		t.Errorf("playlist show --help lacks --json:\n%s", out)
	}
	for _, shell := range []string{"bash", "zsh", "fish", "pwsh"} {
		if out := e.ok("completion", shell); len(out) < 200 {
			t.Errorf("completion %s printed %d bytes", shell, len(out))
		}
	}

	r := e.fails("--no-such-flag")
	if !strings.Contains(r.stderr, "help") {
		t.Errorf("an unknown flag does not point at the help:\n%s", r)
	}
	r = e.fails("--repeat", "sometimes", "--daemon")
	if !strings.Contains(r.stderr+r.stdout, "repeat") {
		t.Errorf("an invalid --repeat value does not name the flag:\n%s", r)
	}

	t.Log("remote commands fail with a clear message when no player runs")
	for _, args := range [][]string{{"status"}, {"play"}, {"next"}, {"volume", "-3"}, {"remote", "state"}} {
		r := e.fails(args...)
		if !strings.Contains(strings.ToLower(r.stderr), "running") {
			t.Errorf("cliamp %s with no player:\n%s", strings.Join(args, " "), r)
		}
	}

	if out := e.ok("theme", "list"); !strings.Contains(out, "Default - Terminal colors") {
		t.Errorf("theme list with no player:\n%s", out)
	}
	if out := e.ok("history"); !strings.Contains(strings.ToLower(out), "no") {
		t.Errorf("history with no entries:\n%s", out)
	}
	if out := e.ok("history", "--json"); strings.TrimSpace(out) != "[]" {
		t.Errorf("history --json with no entries = %q", out)
	}
	e.ok("plugins", "list")
	e.ok("protocol", "status")
	// The isolated home has no sound server, so the list can fail, but it
	// must end in time.
	e.run("--audio-device", "list")
}

// TestProtocolAndEvents talks to the socket directly: version checks,
// parameter checks, jobs, events and the spectrum.
func TestProtocolAndEvents(t *testing.T) {
	e := newEnv(t)
	lib := fx.library
	e.startDaemon("--auto-play", fx.libraryDir)
	e.waitState("playing", func(s snapshot) bool { return s.State == "playing" })
	c := e.dial()

	t.Log("the server rejects requests that are not V2")
	for _, tc := range []struct {
		req  map[string]any
		code string
	}{
		{map[string]any{"version": 1, "id": "a", "method": "state.get"}, "invalid_version"},
		{map[string]any{"id": "b", "method": "state.get"}, "invalid_version"},
		{map[string]any{"version": 2, "id": "c", "method": "no.such.method"}, "invalid_request"},
		{map[string]any{"version": 2, "id": "d", "method": "operation.submit", "operation": "no.such.op"}, "unknown_operation"},
		{map[string]any{"version": 2, "id": "e", "method": "operation.submit", "operation": "queue.play", "params": map[string]any{}}, "invalid_params"},
		{map[string]any{"version": 2, "id": "f", "method": "operation.submit", "operation": "volume", "params": map[string]any{"value": "loud"}}, "invalid_params"},
		{map[string]any{"version": 2, "id": "g", "method": "job.get", "job_id": "missing"}, "not_found"},
	} {
		reply := c.call(tc.req)
		if reply["ok"] != false || field(reply, "error.code") != tc.code || reply["version"] != float64(2) {
			t.Errorf("%v: reply %v, want error %s", tc.req, reply, tc.code)
		}
		if id, ok := tc.req["id"]; ok && reply["id"] != id {
			t.Errorf("%v: reply id %v", tc.req, reply["id"])
		}
	}
	// A line that is not JSON gets an error, and the connection stays usable.
	if _, err := c.c.Write([]byte("not json\n")); err != nil {
		t.Fatal(err)
	}
	if reply := c.recv(5 * time.Second); reply == nil || reply["ok"] != false {
		t.Fatalf("reply to a bad line = %v", reply)
	}

	t.Log("a submitted job can be read with job.get and job.wait")
	reply := c.call(map[string]any{"version": 2, "id": "v", "method": "operation.submit", "operation": "volume", "params": map[string]any{"value": -4}})
	jobID, _ := field(reply, "job.id").(string)
	if reply["ok"] != true || jobID == "" {
		t.Fatalf("submit reply = %v", reply)
	}
	reply = c.call(map[string]any{"version": 2, "id": "w", "method": "job.wait", "job_id": jobID})
	if field(reply, "job.state") != "succeeded" || field(reply, "job.snapshot.volume") != float64(-4) {
		t.Fatalf("job.wait reply = %v", reply)
	}
	out := e.ok("remote", "job", jobID)
	if !strings.Contains(out, `"succeeded"`) {
		t.Fatalf("remote job:\n%s", out)
	}
	reply = c.call(map[string]any{"version": 2, "id": "x", "method": "job.cancel", "job_id": jobID})
	if reply["version"] != float64(2) {
		t.Fatalf("job.cancel of a finished job = %v", reply)
	}

	t.Log("spectrum.get has bands while a tone plays")
	waitFor(t, 5*time.Second, "spectrum bands", func() (bool, string) {
		reply := c.call(map[string]any{"version": 2, "id": "s", "method": "spectrum.get"})
		bands, _ := field(reply, "result.bands").([]any)
		for _, b := range bands {
			if v, _ := b.(float64); v > 0.05 {
				return true, ""
			}
		}
		return false, tail(toJSON(reply), 300)
	})

	t.Log("visstream prints NDJSON frames")
	cmd := exec.Command(cliampBin, "visstream", "--fps", "20")
	cmd.Env, cmd.Dir = e.vars, e.root
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(stdout)
	frames := 0
	deadline := time.Now().Add(5 * time.Second)
	for frames < 10 && time.Now().Before(deadline) && scanner.Scan() {
		var frame struct {
			Bands []float64 `json:"bands"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &frame); err != nil || len(frame.Bands) == 0 {
			t.Fatalf("visstream frame %q: %v", scanner.Text(), err)
		}
		frames++
	}
	cmd.Process.Kill()
	cmd.Wait()
	if frames < 10 {
		t.Fatalf("visstream printed %d frames", frames)
	}

	t.Log("a subscriber gets the state events of a change")
	sub := e.dial()
	ack := sub.call(map[string]any{"version": 2, "id": "sub", "method": "subscribe", "topics": []string{"runtime.state", "runtime.job"}})
	if ack["ok"] != true {
		t.Fatalf("subscribe ack = %v", ack)
	}
	e.ok("pause")
	sawPaused, sawJob := false, false
	deadline = time.Now().Add(5 * time.Second)
	for (!sawPaused || !sawJob) && time.Now().Before(deadline) {
		ev := sub.recv(time.Until(deadline))
		if ev == nil {
			break
		}
		switch ev["event"] {
		case "runtime.state":
			sawPaused = sawPaused || field(ev, "data.state") == "paused"
		case "runtime.job":
			sawJob = sawJob || (field(ev, "data.job.operation") == "pause" && field(ev, "data.job.state") == "succeeded")
		}
	}
	if !sawPaused || !sawJob {
		t.Fatalf("events: paused state %v, pause job %v", sawPaused, sawJob)
	}

	t.Log("the remote events command streams events")
	cmd = exec.Command(cliampBin, "remote", "events", "runtime.playback")
	cmd.Env, cmd.Dir = e.vars, e.root
	stdout, err = cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	lines := make(chan string, 16)
	go func() {
		s := bufio.NewScanner(stdout)
		for s.Scan() {
			lines <- s.Text()
		}
		close(lines)
	}()
	time.Sleep(300 * time.Millisecond)
	e.ok("next")
	got := false
	timeout := time.After(5 * time.Second)
	for !got {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("remote events ended")
			}
			got = strings.Contains(line, "runtime.playback") && strings.Contains(line, lib[1].title)
		case <-timeout:
			t.Fatal("remote events printed no playback event for next")
		}
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
