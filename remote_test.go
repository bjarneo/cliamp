package main

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/ipc"
)

// The remote job commands follow an async call from its start to its end.
func TestRemoteJobCommands(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	startFakeModel(t, true, func(call ipc.Call) (any, *ipc.Error) {
		if call.Method != "track.save" {
			return nil, nil
		}
		started <- struct{}{}
		ctx, ok := call.Jobs.Context(call.JobID)
		if !ok {
			return nil, nil
		}
		select {
		case <-ctx.Done():
		case <-release:
		}
		return nil, nil
	})
	t.Cleanup(func() { close(release) })

	run := func(args ...string) (string, error) {
		t.Helper()
		stdout, _, err := runCLI(t, args...)
		return stdout, err
	}
	jobOf := func(stdout string) ipc.Job {
		t.Helper()
		var out ipc.JobResult
		if err := json.Unmarshal([]byte(stdout), &out); err != nil || out.Job.ID == "" {
			t.Fatalf("no job in %q: %v", stdout, err)
		}
		return out.Job
	}

	stdout, err := run("remote", "call", "--async", "track.save")
	if err != nil {
		t.Fatalf("remote call --async: %v", err)
	}
	id := jobOf(stdout).ID
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the call did not reach the Model")
	}

	stdout, err = run("remote", "job", id)
	if err != nil || jobOf(stdout).State != ipc.JobRunning {
		t.Fatalf("remote job = %q, %v, want the running job", stdout, err)
	}
	stdout, err = run("remote", "jobs")
	var list ipc.JobList
	if err != nil || json.Unmarshal([]byte(stdout), &list) != nil || !slices.ContainsFunc(list.Jobs, func(job ipc.Job) bool { return job.ID == id }) {
		t.Fatalf("remote jobs = %q, %v, want job %s", stdout, err, id)
	}
	stdout, err = run("remote", "wait", "--timeout", "100ms", id)
	if err == nil || !strings.Contains(err.Error(), "is still running") || exitCode(err) != exitFailed {
		t.Fatalf("remote wait on a running job = %v (exit %d), want exit 1", err, exitCode(err))
	}
	if jobOf(stdout).State != ipc.JobRunning {
		t.Fatalf("remote wait printed %q, want the running job", stdout)
	}

	stdout, err = run("remote", "cancel", id)
	if err != nil || jobOf(stdout).State != ipc.JobCanceled {
		t.Fatalf("remote cancel = %q, %v, want the canceled job", stdout, err)
	}
	_, err = run("remote", "cancel", id)
	var failure *ipc.Error
	if !errors.As(err, &failure) || failure.Code != ipc.CodeConflict {
		t.Fatalf("a second remote cancel = %v, want conflict", err)
	}
	stdout, err = run("remote", "wait", id)
	if !errors.As(err, &failure) || failure.Code != ipc.CodeCanceled || jobOf(stdout).State != ipc.JobCanceled {
		t.Fatalf("remote wait on a canceled job = %q, %v, want the job and its canceled error", stdout, err)
	}
	_, err = run("remote", "job", "nope")
	if !errors.As(err, &failure) || failure.Code != ipc.CodeNotFound {
		t.Fatalf("remote job nope = %v, want not_found", err)
	}

	stdout, err = run("remote", "call", "--async", "player.play")
	if err != nil {
		t.Fatalf("remote call --async player.play: %v", err)
	}
	stdout, err = run("remote", "wait", jobOf(stdout).ID)
	if err != nil || jobOf(stdout).State != ipc.JobSucceeded {
		t.Fatalf("remote wait = %q, %v, want the succeeded job", stdout, err)
	}

	for _, args := range [][]string{
		{"remote", "job"},
		{"remote", "cancel"},
		{"remote", "wait"},
		{"remote", "wait", "--timeout", "0s", id},
		{"remote", "wait", "--timeout", "11m", id},
	} {
		if _, err := run(args...); err == nil || exitCode(err) != exitUsage {
			t.Errorf("cliamp %v = %v (exit %d), want a usage error", args, err, exitCode(err))
		}
	}
}

// remote methods prints one row for each method that the runtime serves.
// remote capabilities prints the capabilities as JSON.
func TestRemoteMethodsAndCapabilities(t *testing.T) {
	startFakeModel(t, true, nil)
	stdout, _, err := runCLI(t, "remote", "methods", "player.")
	if err != nil {
		t.Fatalf("remote methods: %v", err)
	}
	rows := strings.Split(strings.TrimSpace(stdout), "\n")
	volume := false
	for _, row := range rows {
		if !strings.HasPrefix(row, "player.") {
			t.Errorf("remote methods player. printed %q", row)
		}
		if strings.HasPrefix(row, "player.volume ") {
			volume = strings.Contains(row, "db:number delta:number (one of db, delta)")
		}
	}
	if !volume {
		t.Errorf("remote methods printed no player.volume row with its params:\n%s", stdout)
	}

	stdout, _, err = runCLI(t, "remote", "methods")
	if err != nil {
		t.Fatalf("remote methods: %v", err)
	}
	if strings.Contains(stdout, "theme.set") || !strings.Contains(stdout, "queue.add") {
		t.Errorf("remote methods in headless mode printed:\n%s", stdout)
	}

	stdout, _, err = runCLI(t, "remote", "capabilities")
	var caps ipc.Capabilities
	if err != nil || json.Unmarshal([]byte(stdout), &caps) != nil {
		t.Fatalf("remote capabilities = %q, %v", stdout, err)
	}
	if caps.Protocol != ipc.ProtocolVersion || caps.Mode != "headless" || len(caps.Methods) == 0 || !slices.Contains(caps.Topics, ipc.TopicState) {
		t.Errorf("capabilities = %+v", caps)
	}
}

func TestMethodParams(t *testing.T) {
	for _, tc := range []struct {
		method ipc.Method
		want   string
	}{
		{ipc.Method{Name: "player.play"}, ""},
		{ipc.Method{Name: "job.wait", Params: []ipc.Param{
			{Name: "id", Type: ipc.TypeString, Required: true},
			{Name: "timeout", Type: ipc.TypeNumber},
		}}, "id:string timeout:number?"},
		{ipc.Method{Name: "player.volume", OneOf: []string{"db", "delta"}, Params: []ipc.Param{
			{Name: "db", Type: ipc.TypeNumber},
			{Name: "delta", Type: ipc.TypeNumber},
		}}, "db:number delta:number (one of db, delta)"},
	} {
		if got := methodParams(tc.method); got != tc.want {
			t.Errorf("methodParams(%s) = %q, want %q", tc.method.Name, got, tc.want)
		}
	}
}

// remote events prints each event as one line of JSON. When cliamp quits,
// the command ends with an error.
func TestRemoteEvents(t *testing.T) {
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
		data, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		if err := broker.Publish(ipc.TopicState, data, true); err != nil {
			t.Fatal(err)
		}
	}
	publish("One")

	if _, _, err := runCLI(t, "remote", "events", "nope"); err == nil || exitCode(err) != exitFailed {
		t.Fatalf("remote events nope = %v (exit %d), want exit 1", err, exitCode(err))
	}

	lines := captureLines(t)
	done := make(chan error, 1)
	go func() {
		done <- buildApp().Run(t.Context(), []string{"cliamp", "remote", "events"})
	}()
	next := func() (ipc.Event, ipc.State) {
		t.Helper()
		select {
		case line := <-lines:
			var event ipc.Event
			var state ipc.State
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatalf("decode %q: %v", line, err)
			}
			if err := json.Unmarshal(event.Data, &state); err != nil {
				t.Fatalf("decode the data of %q: %v", line, err)
			}
			return event, state
		case <-time.After(5 * time.Second):
			t.Fatal("remote events printed no event")
		}
		return ipc.Event{}, ipc.State{}
	}
	event, state := next()
	if event.Event != ipc.TopicState || !event.Retained || state.Track.Title != "One" {
		t.Fatalf("first event = %+v with title %q, want the retained state", event, state.Track.Title)
	}
	publish("Two")
	event, state = next()
	if event.Event != ipc.TopicState || state.Track.Title != "Two" {
		t.Fatalf("second event = %+v with title %q", event, state.Track.Title)
	}

	stop()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "cliamp closed the connection") || exitCode(err) != exitFailed {
			t.Fatalf("remote events after the quit = %v (exit %d), want exit 1", err, exitCode(err))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("remote events did not end when cliamp quit")
	}
}

func TestJobError(t *testing.T) {
	failure := ipc.Errorf(ipc.CodeFailed, "the disk is full")
	for _, tc := range []struct {
		job  ipc.Job
		want string
	}{
		{ipc.Job{ID: "j1", State: ipc.JobSucceeded}, ""},
		{ipc.Job{ID: "j1", State: ipc.JobFailed, Error: failure}, "the disk is full"},
		{ipc.Job{ID: "j1", State: ipc.JobCanceled}, "job j1 canceled"},
	} {
		err := jobError(tc.job)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != tc.want {
			t.Errorf("jobError(%s) = %q, want %q", tc.job.State, got, tc.want)
		}
	}
}

// An index error of the protocol reaches the user as a position that
// counts from 1. Any other error stays as it is.
func TestPositionError(t *testing.T) {
	indexError := ipc.Errorf(ipc.CodeInvalidParams, "index 4 is out of range")
	indexError.Data = json.RawMessage(`{"index":4,"length":1}`)
	other := ipc.Errorf(ipc.CodeInvalidParams, "bad")
	other.Data = json.RawMessage(`{"revision":3}`)
	for _, tc := range []struct {
		err  error
		want string
	}{
		{nil, ""},
		{indexError, "position 5 is out of range: the list has 1 entry"},
		{other, "bad"},
		{ipc.Errorf(ipc.CodeConflict, "shuffled"), "shuffled"},
		{errors.New("plain"), "plain"},
	} {
		err := positionError(tc.err)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != tc.want {
			t.Errorf("positionError(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

// Each command that takes a position names it as the user gave it.
func TestCommandsNameThePosition(t *testing.T) {
	startFakeModel(t, false, func(ipc.Call) (any, *ipc.Error) {
		failure := ipc.Errorf(ipc.CodeInvalidParams, "index 4 is out of range: the list has 1 entries")
		failure.Data = json.RawMessage(`{"index":4,"length":1}`)
		return nil, failure
	})
	for _, args := range [][]string{
		{"queue", "play", "5"},
		{"queue", "remove", "5"},
		{"load", "Mix", "--track", "5"},
	} {
		if _, _, err := runCLI(t, args...); err == nil || err.Error() != "position 5 is out of range: the list has 1 entry" {
			t.Errorf("cliamp %v = %v, want position 5 out of range", args, err)
		}
	}
}

// cliamp device shows, lists and sets the device. provider search with
// --play, --next or --add queues the first match.
func TestDeviceAndSearchActions(t *testing.T) {
	fake := startFakeModel(t, false, nil)
	for _, tc := range []struct {
		args  []string
		calls []string
		out   string
	}{
		{[]string{"device"}, []string{"state.get {}"}, "Audio device: default\n"},
		{[]string{"device", "list"}, []string{"device.list {}"}, "  one\n* two\n"},
		{[]string{"provider", "search", "--play", "local", "song"}, []string{
			`provider.search {"limit":1,"provider":"local","query":"song"}`,
			`queue.add {"tracks":[{"path":"/music/next.flac","title":"Next","index":1,"play_next":1}],"play":true}`,
		}, "Playing: Next\n"},
		{[]string{"provider", "search", "--next", "local", "song"}, []string{
			`provider.search {"limit":1,"provider":"local","query":"song"}`,
			`queue.add {"tracks":[{"path":"/music/next.flac","title":"Next","index":1,"play_next":1}],"next":true}`,
		}, "Plays next: Next\n"},
		{[]string{"provider", "search", "--add", "local", "song"}, []string{
			`provider.search {"limit":1,"provider":"local","query":"song"}`,
			`queue.add {"tracks":[{"path":"/music/next.flac","title":"Next","index":1,"play_next":1}]}`,
		}, "Added: Next\n"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			fake.reset()
			stdout, stderr, err := runCLI(t, tc.args...)
			if err != nil {
				t.Fatalf("cliamp %v: %v (stderr %q)", tc.args, err, stderr)
			}
			if got := fake.methods(t); !slices.Equal(got, tc.calls) {
				t.Errorf("calls = %q, want %q", got, tc.calls)
			}
			if stdout != tc.out {
				t.Errorf("printed %q, want %q", stdout, tc.out)
			}
		})
	}

	fake.reset()
	if _, _, err := runCLI(t, "provider", "search", "--play", "--add", "local", "song"); err == nil || exitCode(err) != exitUsage {
		t.Fatalf("search with 2 actions = %v (exit %d), want a usage error", err, exitCode(err))
	}
	if got := fake.methods(t); len(got) != 0 {
		t.Fatalf("calls = %q, want none", got)
	}
}
