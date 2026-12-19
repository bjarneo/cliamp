package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/ui/model"
)

// A plugin calls a protocol method as ipc.<method> or library.<method>. The
// host checks the method and its params against the registry of the
// socket, and the group must match the permission of the method. The Model
// gets the call and the plugin gets its result.
func TestPluginOperation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		group  string
		method string
		params string
		answer *ipc.Error
		result string
		code   string
		text   string
	}{
		{name: "control method", group: "ipc", method: "queue.shuffle", params: `{"enabled":true}`, result: `{"ok":1}`},
		{name: "library method", group: "library", method: "provider.list", result: `{"items":[]}`},
		{name: "library related method", group: "library", method: "provider.related", params: `{"provider":"spotify","track":{"path":"spotify:track:1"},"limit":5}`, result: `{"items":[]}`},
		{name: "related method without a track", group: "library", method: "provider.related", params: `{"provider":"spotify"}`, code: ipc.CodeInvalidParams},
		{name: "related method in the ipc group", group: "ipc", method: "provider.related", params: `{"provider":"spotify","track":{"path":"spotify:track:1"}}`, text: "ipc.provider.related is not available to plugins"},
		{name: "library method in the ipc group", group: "ipc", method: "provider.list", text: "ipc.provider.list is not available to plugins"},
		{name: "control method in the library group", group: "library", method: "player.next", text: "library.player.next is not available to plugins"},
		{name: "method for no plugin", group: "ipc", method: "app.quit", text: "ipc.app.quit is not available to plugins"},
		{name: "server method", group: "ipc", method: "job.list", text: "ipc.job.list is not available to plugins"},
		{name: "unknown method", group: "ipc", method: "shuffle", code: ipc.CodeUnknownMethod},
		{name: "method that headless mode does not serve", group: "ipc", method: "theme.set", params: `{"name":"nord"}`, code: ipc.CodeUnavailable},
		{name: "bad params", group: "ipc", method: "player.volume", params: `{"db":"loud"}`, code: ipc.CodeInvalidParams},
		{name: "failed call", group: "ipc", method: "player.next", answer: ipc.Errorf(ipc.CodeConflict, "the queue is empty"), code: ipc.CodeConflict},
		{name: "empty result", group: "ipc", method: "player.play", result: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []ipc.Call
			send := func(msg tea.Msg) {
				call := msg.(model.IPCCallMsg).Call
				got = append(got, call)
				if _, err := call.Jobs.Start(call.JobID); err != nil {
					t.Error(err)
					return
				}
				if tc.answer != nil {
					_ = call.Jobs.Fail(call.JobID, tc.answer)
					return
				}
				_ = call.Jobs.Succeed(call.JobID, json.RawMessage(tc.result))
			}
			out, err := pluginOperation(send, ipcMethods(true, true))(t.Context(), tc.group, tc.method, json.RawMessage(tc.params))
			switch {
			case tc.text != "":
				if err == nil || err.Error() != tc.text || len(got) != 0 {
					t.Fatalf("error = %v, calls %d; want %q and no call", err, len(got), tc.text)
				}
				return
			case tc.code != "":
				var failure *ipc.Error
				if !errors.As(err, &failure) || failure.Code != tc.code {
					t.Fatalf("error = %v, want code %s", err, tc.code)
				}
				return
			case err != nil:
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].Method != tc.method {
				t.Fatalf("calls = %+v, want one call of %s", got, tc.method)
			}
			if tc.result == "" {
				if out != true {
					t.Fatalf("result = %v, want true for an empty result", out)
				}
				return
			}
			if raw, ok := out.(json.RawMessage); !ok || string(raw) != tc.result {
				t.Fatalf("result = %v, want %s", out, tc.result)
			}
		})
	}
}

// The params reach the Model decoded, and a canceled plugin call cancels
// its job.
func TestPluginOperationParamsAndCancel(t *testing.T) {
	calls := make(chan ipc.Call, 1)
	send := func(msg tea.Msg) { calls <- msg.(model.IPCCallMsg).Call }
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := pluginOperation(send, ipc.DefaultRegistry())(ctx, "ipc", "player.volume", json.RawMessage(`{"db":-6}`))
		done <- err
	}()
	var call ipc.Call
	select {
	case call = <-calls:
	case <-time.After(5 * time.Second):
		t.Fatal("the Model got no call")
	}
	if call.Params.DB == nil || *call.Params.DB != -6 {
		t.Fatalf("params = %+v, want db -6", call.Params)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want the cancel", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the plugin call did not return after the cancel")
	}
	if job, ok := call.Jobs.Get(call.JobID); ok && !job.State.Done() {
		t.Fatalf("job state = %s, want it ended", job.State)
	}
}
