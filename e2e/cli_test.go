//go:build linux

package e2e

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestCLIWithoutPlayer runs the commands that need no running player, and
// the remote commands with no player.
func TestCLIWithoutPlayer(t *testing.T) {
	e := newEnv(t)

	if out := e.ok("--version"); !strings.Contains(out, wantVersion) {
		t.Errorf("--version = %q, want %s", out, wantVersion)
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
	for _, args := range [][]string{{"status"}, {"play"}, {"next"}, {"volume", "-3"}, {"remote", "state"}, {"remote", "call", "state.get"}} {
		r := e.fails(args...)
		if !strings.Contains(r.stderr, "cliamp is not running") || r.code != 3 {
			t.Errorf("cliamp %s with no player, want exit 3:\n%s", strings.Join(args, " "), r)
		}
	}

	t.Log("a usage error exits with code 2 and calls nothing")
	for _, args := range [][]string{{"volume", "loud"}, {"seek"}, {"queue", "play", "0"}, {"remote", "call", "player.volume", "db"}} {
		if r := e.fails(args...); r.code != 2 {
			t.Errorf("cliamp %s, want exit 2:\n%s", strings.Join(args, " "), r)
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
// parameter checks, async jobs, events and the spectrum.
func TestProtocolAndEvents(t *testing.T) {
	e := newEnv(t)
	lib := fx.library
	e.startDaemon("--auto-play", fx.libraryDir)
	e.waitState("playing", func(s state) bool { return s.Player.State == "playing" })
	c := e.dial()

	t.Log("the server refuses requests that are not version 3 or do not match a method")
	for _, tc := range []struct {
		req  map[string]any
		code string
	}{
		{map[string]any{"version": 2, "id": "a", "method": "state.get"}, "invalid_version"},
		{map[string]any{"id": "b", "method": "state.get"}, "invalid_version"},
		{map[string]any{"version": 3, "id": "c", "method": "no.such.method"}, "unknown_method"},
		{map[string]any{"version": 3, "id": "d", "method": "queue.play", "params": map[string]any{}}, "invalid_params"},
		{map[string]any{"version": 3, "id": "e", "method": "player.volume", "params": map[string]any{"db": "loud"}}, "invalid_params"},
		{map[string]any{"version": 3, "id": "f", "method": "player.volume", "params": map[string]any{"db": -3, "delta": 1}}, "invalid_params"},
		{map[string]any{"version": 3, "id": "g", "method": "player.volume", "params": map[string]any{"value": -3}}, "invalid_params"},
		{map[string]any{"version": 3, "id": "h", "method": "job.get", "params": map[string]any{"id": "missing"}}, "not_found"},
		{map[string]any{"version": 3, "id": "i", "method": "capabilities", "async": true}, "invalid_request"},
	} {
		reply := c.call(tc.req)
		if reply["ok"] != false || field(reply, "error.code") != tc.code || reply["version"] != float64(3) {
			t.Errorf("%v: reply %v, want error %s", tc.req, reply, tc.code)
		}
		if id, ok := tc.req["id"]; ok && reply["id"] != id {
			t.Errorf("%v: reply id %v", tc.req, reply["id"])
		}
	}
	// The error for a method name of version 2 gives the name of version 3.
	reply := c.call(map[string]any{"version": 3, "id": 7, "method": "seek.absolute"})
	if msg, _ := field(reply, "error.message").(string); field(reply, "error.code") != "unknown_method" || !strings.Contains(msg, "player.seek") || reply["id"] != float64(7) {
		t.Errorf("a version 2 method: reply %v, want unknown_method that names player.seek", reply)
	}
	// A line that is not JSON gets an error, and the connection stays usable.
	if _, err := c.c.Write([]byte("not json\n")); err != nil {
		t.Fatal(err)
	}
	if reply := c.recv(5 * waitScale * time.Second); reply == nil || reply["ok"] != false || field(reply, "error.code") != "invalid_request" {
		t.Fatalf("reply to a bad line = %v", reply)
	}
	if s := c.state(); s.Player.State != "playing" {
		t.Fatalf("state after a bad line = %s", s)
	}

	t.Log("a sync call returns the new state")
	reply = c.call(map[string]any{"version": 3, "id": "v", "method": "player.volume", "params": map[string]any{"db": -2}})
	if reply["ok"] != true || field(reply, "result.state.settings.volume") != float64(-2) {
		t.Fatalf("player.volume reply = %v", reply)
	}

	t.Log("an async call returns a job, and job.wait and job.get read it")
	reply = c.call(map[string]any{"version": 3, "id": "w", "method": "player.volume", "params": map[string]any{"db": -4}, "async": true})
	jobID, _ := field(reply, "result.job.id").(string)
	if reply["ok"] != true || jobID == "" || field(reply, "result.job.method") != "player.volume" {
		t.Fatalf("async reply = %v", reply)
	}
	reply = c.call(map[string]any{"version": 3, "id": "x", "method": "job.wait", "params": map[string]any{"id": jobID, "timeout": 10}})
	if field(reply, "result.job.state") != "succeeded" || field(reply, "result.job.result.state.settings.volume") != float64(-4) {
		t.Fatalf("job.wait reply = %v", reply)
	}
	var got struct {
		Job jobInfo `json:"job"`
	}
	if err := json.Unmarshal([]byte(e.ok("remote", "job", jobID)), &got); err != nil || got.Job.State != "succeeded" || got.Job.ID != jobID {
		t.Fatalf("remote job = %+v, %v", got, err)
	}
	if out := e.ok("remote", "jobs"); !strings.Contains(out, jobID) {
		t.Fatalf("remote jobs lacks job %s:\n%s", jobID, out)
	}
	reply = c.call(map[string]any{"version": 3, "id": "y", "method": "job.cancel", "params": map[string]any{"id": jobID}})
	if reply["ok"] != false || field(reply, "error.code") != "conflict" {
		t.Fatalf("job.cancel of a finished job = %v, want conflict", reply)
	}

	t.Log("pipelined calls on one connection all get a response")
	pending := make(map[float64]bool)
	for i := range 5 {
		pending[float64(i)] = true
		c.send(map[string]any{"version": 3, "id": i, "method": "state.get"})
	}
	for range 5 {
		reply := c.recv(10 * waitScale * time.Second)
		if reply == nil || reply["ok"] != true {
			t.Fatalf("pipelined reply = %v", reply)
		}
		id, ok := reply["id"].(float64)
		if !ok || !pending[id] {
			t.Fatalf("unexpected pipelined reply ID: %v", reply)
		}
		delete(pending, id)
	}

	t.Log("spectrum.get has bands while a tone plays")
	waitFor(t, 5*time.Second, "spectrum bands", func() (bool, string) {
		reply := c.call(map[string]any{"version": 3, "id": "s", "method": "spectrum.get"})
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
	deadline := time.Now().Add(5 * waitScale * time.Second)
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

	t.Log("a subscriber gets the retained state, the state of a change and the job event of an async call")
	sub := e.dial()
	sub.send(map[string]any{"version": 3, "id": "sub", "method": "events.subscribe", "params": map[string]any{"topics": []string{"state", "job"}}})
	if ack := sub.recv(5 * waitScale * time.Second); ack == nil || ack["ok"] != true || ack["id"] != "sub" {
		t.Fatalf("subscribe ack = %v", ack)
	}
	retained := sub.recv(5 * waitScale * time.Second)
	if retained == nil || retained["event"] != "state" || retained["retained"] != true || field(retained, "data.player.state") != "playing" {
		t.Fatalf("first event = %v, want the retained state", retained)
	}
	e.ok("pause")
	e.ok("remote", "call", "--async", "player.play")
	sawPaused, sawJob := false, false
	deadline = time.Now().Add(5 * waitScale * time.Second)
	for (!sawPaused || !sawJob) && time.Now().Before(deadline) {
		ev := sub.recv(time.Until(deadline))
		if ev == nil {
			break
		}
		if ev["version"] != float64(3) {
			t.Fatalf("event %v, want version 3", ev)
		}
		switch ev["event"] {
		case "state":
			sawPaused = sawPaused || field(ev, "data.player.state") == "paused"
		case "job":
			sawJob = sawJob || (field(ev, "data.job.method") == "player.play" && field(ev, "data.job.state") == "succeeded")
		}
	}
	if !sawPaused || !sawJob {
		t.Fatalf("events: paused state %v, player.play job %v", sawPaused, sawJob)
	}
	reply = sub.call(map[string]any{"version": 3, "id": "unsub", "method": "events.unsubscribe"})
	for reply != nil && reply["id"] != "unsub" {
		// Events that came before the response.
		reply = sub.recv(5 * waitScale * time.Second)
	}
	if reply == nil || reply["ok"] != true {
		t.Fatalf("unsubscribe reply = %v", reply)
	}

	t.Log("the remote events command streams events")
	cmd = exec.Command(cliampBin, "remote", "events", "player")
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
	// The first line is the retained event of the topic.
	select {
	case line, ok := <-lines:
		var event map[string]any
		if !ok || json.Unmarshal([]byte(line), &event) != nil || event["event"] != "player" ||
			event["retained"] != true || field(event, "data.track.title") != lib[0].title {
			t.Fatalf("first line of remote events = %q, want the retained player event", line)
		}
	case <-time.After(5 * waitScale * time.Second):
		t.Fatal("remote events printed no retained event")
	}
	e.ok("next")
	found := false
	timeout := time.After(5 * waitScale * time.Second)
	for !found {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("remote events ended")
			}
			found = strings.Contains(line, `"event":"player"`) && strings.Contains(line, lib[1].title)
		case <-timeout:
			t.Fatal("remote events printed no player event for next")
		}
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestLinkedConfigDir runs the daemon with a config directory that is a
// symlink, as GNU stow makes it. The commands reach the daemon, and it saves
// its settings in the target.
func TestLinkedConfigDir(t *testing.T) {
	e := newEnv(t)
	target := filepath.Join(e.root, "dotfiles", "cliamp")
	for _, dir := range []string{target, filepath.Dir(e.config)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(target, e.config); err != nil {
		t.Fatal(err)
	}
	p := e.startDaemon(fx.library[0].path)
	if s := e.state(); s.Queue.Length != 1 {
		t.Fatalf("state = %s, want 1 track in the queue", s)
	}
	e.ok("shuffle", "on")
	if code := p.stop(syscall.SIGTERM); code != 0 {
		t.Fatalf("exit status = %d", code)
	}
	data, err := os.ReadFile(filepath.Join(target, "config.toml"))
	if err != nil || !strings.Contains(string(data), "shuffle = true") {
		t.Fatalf("config.toml in the target = %q, %v, want the saved shuffle", data, err)
	}
	if _, err := os.Lstat(filepath.Join(target, "cliamp.sock")); !os.IsNotExist(err) {
		t.Fatalf("the socket after the exit = %v, want none", err)
	}
	if info, err := os.Lstat(e.config); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the config directory = %v, %v, want the symlink", info, err)
	}
}
