package model

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/ipc"
)

// ipcCall returns the IPCCallMsg that the dispatcher in main.go sends for
// method, with a new job in its own JobStore. It checks params against the
// registry first, as the server does, so a test cannot send a call that a
// client cannot send.
func ipcCall(t *testing.T, method string, params ipc.Params) IPCCallMsg {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	if _, failure := ipc.DefaultRegistry().Check(method, raw); failure != nil {
		t.Fatalf("%s: the server refuses the call: %v", method, failure)
	}
	jobs := ipc.NewJobStore()
	t.Cleanup(jobs.CancelAll)
	job, err := jobs.Create(context.Background(), method, true)
	if err != nil {
		t.Fatal(err)
	}
	return IPCCallMsg{Call: ipc.Call{Method: method, Params: params, Jobs: jobs, JobID: job.ID}}
}

// ipcOutcome is the job of one IPC call after it ended.
type ipcOutcome struct {
	method string
	job    ipc.Job
}

func (o ipcOutcome) ok() bool { return o.job.State == ipc.JobSucceeded }

// code returns the error code of a call that failed, or "" when it
// succeeded.
func (o ipcOutcome) code() string {
	if o.job.Error == nil {
		return ""
	}
	return o.job.Error.Code
}

func (o ipcOutcome) message() string {
	if o.job.Error == nil {
		return ""
	}
	return o.job.Error.Message
}

// decode fails the test when the call failed, and decodes the result into v.
func (o ipcOutcome) decode(t *testing.T, v any) {
	t.Helper()
	if !o.ok() {
		t.Fatalf("%s: %s: %v", o.method, o.job.State, o.job.Error)
	}
	if err := json.Unmarshal(o.job.Result, v); err != nil {
		t.Fatalf("%s: decode %s: %v", o.method, o.job.Result, err)
	}
}

// mustOK fails the test when the call failed.
func (o ipcOutcome) mustOK(t *testing.T) ipcOutcome {
	t.Helper()
	if !o.ok() {
		t.Fatalf("%s: %s: %v", o.method, o.job.State, o.job.Error)
	}
	return o
}

// ipcResult decodes the result of a call that must succeed.
func ipcResult[T any](t *testing.T, o ipcOutcome) T {
	t.Helper()
	var v T
	o.decode(t, &v)
	return v
}

// handleIPC runs method in the IPC handler of m without the rest of Update,
// for a test model that is too small for Update. It runs the commands of the
// call and applies their results to m.
func handleIPC(t *testing.T, m *Model, method string, params ipc.Params) ipcOutcome {
	t.Helper()
	msg := ipcCall(t, method, params)
	for _, result := range runCmd(m.handleIPCCall(msg)) {
		if done, ok := result.(ipcDoneMsg); ok && done.job.active() {
			done.apply(m)
		}
	}
	job, _ := msg.Call.Jobs.Get(msg.Call.JobID)
	return ipcOutcome{method: method, job: job}
}

// runIPC sends method through the IPC path of m and returns the job after
// it ended. A call that works off the event loop ends through the messages
// of the commands that it returns, so runIPC runs these commands and sends
// their messages to m.
func runIPC(t *testing.T, m *Model, method string, params ipc.Params) ipcOutcome {
	t.Helper()
	return finishIPC(t, m, ipcCall(t, method, params))
}

// finishIPC sends msg to m and runs the commands of the call until its job
// ends.
func finishIPC(t *testing.T, m *Model, msg IPCCallMsg) ipcOutcome {
	t.Helper()
	call := msg.Call
	updated, cmd := m.Update(msg)
	*m = updated.(Model)
	switch call.Method {
	case "player.play", "player.toggle", "player.next", "player.prev":
		cmd = settlePlay(t, m, cmd)
	}
	ended := func() bool {
		job, _ := call.Jobs.Get(call.JobID)
		return job.State.Done()
	}
	results := make(chan tea.Msg, 16)
	pending := 0
	run := func(c tea.Cmd) {
		if c == nil {
			return
		}
		pending++
		go func() { results <- c() }()
	}
	if !ended() {
		run(cmd)
	}
	for pending > 0 && !ended() {
		select {
		case result := <-results:
			pending--
			if batch, ok := result.(tea.BatchMsg); ok {
				for _, c := range batch {
					run(c)
				}
			} else if result != nil {
				updated, _ = m.Update(result)
				*m = updated.(Model)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the job did not end", call.Method)
		}
	}
	job, _ := call.Jobs.Get(call.JobID)
	if !job.State.Done() {
		t.Fatalf("%s: job state = %s, want an ended job", call.Method, job.State)
	}
	return ipcOutcome{method: call.Method, job: job}
}
