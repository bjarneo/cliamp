package ipc

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestV2JSONEnvelope(t *testing.T) {
	request := V2Request{
		ID:        json.RawMessage(`"request-1"`),
		Method:    "call",
		Operation: "runtime.snapshot",
		Params:    json.RawMessage(`{"detail":"full"}`),
		JobID:     "job-1",
		Topics:    []string{"runtime.state"},
	}
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}

	var decoded V2Request
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Version != protocolVersion2 || string(decoded.ID) != `"request-1"` || decoded.Operation != "runtime.snapshot" || decoded.JobID != "job-1" {
		t.Fatalf("decoded request = %#v", decoded)
	}

	response, err := json.Marshal(V2Response{
		ID:       decoded.ID,
		OK:       true,
		Snapshot: &RuntimeSnapshot{State: "playing"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(response, &raw); err != nil {
		t.Fatal(err)
	}
	if string(raw["version"]) != "2" || string(raw["id"]) != `"request-1"` {
		t.Fatalf("response envelope = %s", response)
	}
}

func TestRequiredOperationParams(t *testing.T) {
	registry := DefaultOperationRegistry()
	for _, tc := range []struct {
		op, params string
		valid      bool
	}{
		{"queue.remove", `{}`, false},
		{"runtime.queue.remove", `{"index":null}`, false},
		{"queue.remove", `{"index":0,"if_revision":0}`, true},
		{"queue.move", `{"index":1}`, false},
		{"runtime.queue.move", `{"to":0}`, false},
		{"playnext.move", `{"index":1,"to":0}`, true},
		{"playnext.remove", `null`, false},
		{"playlist.remove", `{"provider":"local","playlist":"Mix"}`, false},
		{"playlist.replace", `{"provider":"local","playlist":"Mix"}`, false},
		{"playlist.replace", `{"provider":"local","playlist":"Mix","tracks":[]}`, false},
		{"playlist.replace", `{"provider":"local","playlist":"Mix","tracks":[{}]}`, false},
		{"playlist.replace", `{"provider":"local","playlist":"Mix","tracks":[{"path":"a.mp3"}]}`, true},
		{"provider.load", `{"provider":"local","playlist":"Mix"}`, true},
		{"volume", `{"value":0}`, true},
		{"volume", `{"value":null}`, false},
		{"runtime.seek", `{}`, false},
		{"eq", `{"band":0,"value":0}`, true},
		{"eq", `{"name":"Rock"}`, true},
		{"eq", `{"band":0}`, false},
		{"shuffle", `{}`, true},
	} {
		err := registry.Validate(tc.op, json.RawMessage(tc.params))
		if (err == nil) != tc.valid || err != nil && err.Code != V2ErrorCodeInvalidParams {
			t.Errorf("%s %s: %v, want valid=%v", tc.op, tc.params, err, tc.valid)
		}
	}
}

func TestOperationRegistryValidation(t *testing.T) {
	registry := DefaultOperationRegistry()
	tests := []struct {
		name   string
		params string
		want   string
	}{
		{name: "valid", params: `{"value":1.5,"index":0,"batch":[{"path":"song.flac"}]}`},
		{name: "valid tracks batch", params: `{"tracks":[{"path":"song.flac"}]}`},
		{name: "empty tracks batch", params: `{"tracks":[]}`, want: V2ErrorCodeInvalidParams},
		{name: "malformed tracks", params: `{"tracks":{}}`, want: V2ErrorCodeInvalidParams},
		{name: "oversized tracks batch", params: `{"tracks":[` + strings.Repeat(`{},`, maxOperationBatchSize) + `{}]}`, want: V2ErrorCodeInvalidParams},
		{name: "string number", params: `{"value":"1"}`, want: V2ErrorCodeInvalidParams},
		{name: "fractional index", params: `{"index":1.5}`, want: V2ErrorCodeInvalidParams},
		{name: "string index", params: `{"index":"1"}`, want: V2ErrorCodeInvalidParams},
		{name: "negative index", params: `{"index":-1}`, want: V2ErrorCodeInvalidParams},
		{name: "malformed batch", params: `{"batch":{}}`, want: V2ErrorCodeInvalidParams},
		{name: "invalid JSON", params: `{"value":NaN}`, want: V2ErrorCodeInvalidParams},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := registry.Validate("queue.list", json.RawMessage(test.params))
			if got := errorCode(err); got != test.want {
				t.Fatalf("Validate() error code = %q, want %q", got, test.want)
			}
		})
	}
	if got := errorCode(registry.Validate("runtime.missing", nil)); got != V2ErrorCodeUnknownOperation {
		t.Fatalf("unknown operation code = %q", got)
	}
}

// capabilities lists the parameters of each operation, so a client can tell
// that provider.load takes an index.
func TestCapabilitiesListParameters(t *testing.T) {
	sock := filepath.Join(shortTempDir(t), "cliamp.sock")
	server, err := NewServer(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })

	response, err := SendV2(sock, V2Request{Method: "capabilities"})
	if err != nil {
		t.Fatal(err)
	}
	var operations []Operation
	if err := json.Unmarshal(response.Result, &operations); !response.OK || err != nil {
		t.Fatalf("capabilities = %#v, decode error %v", response, err)
	}
	parameters := make(map[string][]string, len(operations))
	for _, operation := range operations {
		parameters[operation.Name] = operation.Parameters
		if operation.Name == "provider.load" && !slices.Equal(operation.Required, []string{"provider", "playlist"}) {
			t.Errorf("provider.load required = %v", operation.Required)
		}
	}
	for _, test := range []struct {
		operation string
		want      []string
	}{
		{operation: "provider.load", want: []string{"provider", "playlist", "index"}},
		{operation: "provider.load_album", want: []string{"provider", "album"}},
		{operation: "load", want: []string{"playlist"}},
	} {
		if got := parameters[test.operation]; !slices.Equal(got, test.want) {
			t.Errorf("%s parameters = %v, want %v", test.operation, got, test.want)
		}
	}
}

func TestJobStoreLifecycleCancelAndExpiry(t *testing.T) {
	store := NewJobStore(WithJobTTL(5 * time.Millisecond))
	job, err := store.Create("provider.search")
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := store.Start(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Cancel(job.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("job context was not canceled")
	}

	got, ok := store.Get(job.ID)
	if !ok || got.State != JobCanceled || got.Error == nil || got.Error.Code != V2ErrorCodeCanceled {
		t.Fatalf("canceled job = %#v, present=%v", got, ok)
	}
	select {
	case event := <-store.Events():
		if event.Type != "job.canceled" || event.Job.ID != job.ID || event.Job.State != JobCanceled {
			t.Fatalf("event = %#v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("missing terminal job event")
	}

	time.Sleep(10 * time.Millisecond)
	if _, ok := store.Get(job.ID); ok {
		t.Fatal("terminal job did not expire")
	}
}

func TestJobStoreSnapshotResult(t *testing.T) {
	store := NewJobStore()
	job, err := store.Create("runtime.snapshot")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Start(job.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.SucceedSnapshot(job.ID, RuntimeSnapshot{State: "playing"}); err != nil {
		t.Fatal(err)
	}
	got, ok := store.Get(job.ID)
	if !ok || got.State != JobSucceeded || got.Snapshot == nil || got.Snapshot.State != "playing" {
		t.Fatalf("snapshot job = %#v, present=%v", got, ok)
	}
}

func TestJobStorePreservesFailureDetail(t *testing.T) {
	store := NewJobStore()
	job, err := store.Create("provider.search")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Start(job.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Fail(job.ID, V2Error{Code: V2ErrorCodeInternal, Message: V2MessageInternal, Detail: "provider timed out"}); err != nil {
		t.Fatal(err)
	}
	completed, ok := store.Get(job.ID)
	if !ok || completed.Error == nil || completed.Error.Detail != "provider timed out" {
		t.Fatalf("job = %#v", completed)
	}
}

func TestJobWait(t *testing.T) {
	sock := filepath.Join(shortTempDir(t), "cliamp.sock")
	srv, err := NewServer(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	jobs := srv.JobStore()
	job, err := jobs.Create("play")
	if err != nil {
		t.Fatal(err)
	}
	req := V2Request{Method: "job.wait", JobID: job.ID}
	result := make(chan V2Response, 1)
	go func() {
		response, err := SendV2(sock, req)
		if err != nil {
			t.Errorf("job.wait: %v", err)
		}
		result <- response
	}()
	select {
	case response := <-result:
		t.Fatalf("job.wait returned before completion: %+v", response)
	case <-time.After(30 * time.Millisecond):
	}
	if err := jobs.Cancel(job.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case response := <-result:
		if !response.OK || response.Job == nil || response.Job.State != JobCanceled {
			t.Fatalf("job.wait = %+v", response)
		}
	case <-time.After(time.Second):
		t.Fatal("job.wait missed cancellation")
	}
	if resp := sendV2Request(t, sock, V2Request{Method: "job.wait", JobID: "missing"}); errorCode(resp.Error) != V2ErrorCodeNotFound {
		t.Fatalf("unknown job: %+v", resp)
	}
}

func TestServerRoutesV2(t *testing.T) {
	sock := filepath.Join(shortTempDir(t), "cliamp.sock")
	server, err := NewServer(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	server.SetV2Dispatcher(V2DispatcherFunc(func(ctx context.Context, request V2Request) (V2Result, *V2Error) {
		if request.Method != "state.get" {
			t.Fatalf("method = %q", request.Method)
		}
		return V2Result{Snapshot: &RuntimeSnapshot{State: "playing"}}, nil
	}))

	response := sendV2Request(t, sock, V2Request{
		ID:     json.RawMessage(`42`),
		Method: "state.get",
	})
	if !response.OK || response.Version != protocolVersion2 || string(response.ID) != "42" || response.Snapshot == nil || response.Snapshot.State != "playing" {
		t.Fatalf("v2 response = %#v", response)
	}

	unsupported := sendRawV2Request(t, sock, []byte(`{"version":7,"id":"wrong-version"}`))
	if unsupported.OK || string(unsupported.ID) != `"wrong-version"` || errorCode(unsupported.Error) != V2ErrorCodeInvalidVersion {
		t.Fatalf("unsupported response = %#v", unsupported)
	}

}

// The runtime owner matches the read methods exactly, so the server hands it
// the canonical name whatever the case and spaces of the request.
func TestServerCanonicalizesReadMethods(t *testing.T) {
	sock := filepath.Join(shortTempDir(t), "cliamp.sock")
	server, err := NewServer(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	server.SetV2Dispatcher(V2DispatcherFunc(func(_ context.Context, request V2Request) (V2Result, *V2Error) {
		return V2Result{Snapshot: &RuntimeSnapshot{State: request.Method + "|" + request.Operation}}, nil
	}))

	for _, tc := range []struct{ method, operation, want, wantErr string }{
		{method: "state.get", want: "state.get|"},
		{method: "STATE.GET", want: "state.get|"},
		{method: "spectrum.get", want: "spectrum.get|"},
		{method: " spectrum.get ", want: "spectrum.get|"},
		{method: "Spectrum.Get", want: "spectrum.get|"},
		{method: "STATE.GET", operation: "play", wantErr: V2ErrorCodeInvalidRequest},
	} {
		t.Run(tc.method+" "+tc.operation, func(t *testing.T) {
			response := sendV2Request(t, sock, V2Request{ID: json.RawMessage(`1`), Method: tc.method, Operation: tc.operation})
			if tc.wantErr != "" {
				if response.OK || errorCode(response.Error) != tc.wantErr {
					t.Fatalf("response = %#v, want error %q", response, tc.wantErr)
				}
				return
			}
			if !response.OK || response.Snapshot == nil || response.Snapshot.State != tc.want {
				t.Fatalf("response = %#v, want the owner to get %q", response, tc.want)
			}
		})
	}
}

func TestServerCanonicalizesMethodOperation(t *testing.T) {
	sock := filepath.Join(shortTempDir(t), "cliamp.sock")
	server, err := NewServer(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	server.SetV2Dispatcher(V2DispatcherFunc(func(_ context.Context, request V2Request) (V2Result, *V2Error) {
		if request.Method != "play" || request.Operation != "play" {
			t.Fatalf("request = %#v", request)
		}
		return V2Result{}, nil
	}))

	response := sendV2Request(t, sock, V2Request{ID: json.RawMessage(`"play"`), Method: "play"})
	if !response.OK {
		t.Fatalf("response = %#v", response)
	}
}

func TestServerRoutesRuntimeSnapshotAliasToV2State(t *testing.T) {
	for _, operation := range []string{"runtime.snapshot", "runtime.status"} {
		t.Run(operation, func(t *testing.T) {
			sock := filepath.Join(shortTempDir(t), "cliamp.sock")
			server, err := NewServer(sock)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = server.Close() })
			server.SetV2Dispatcher(V2DispatcherFunc(func(_ context.Context, request V2Request) (V2Result, *V2Error) {
				if request.Method != "state.get" || request.Operation != "" {
					return V2Result{}, &V2Error{Code: V2ErrorCodeInvalidParams, Message: V2MessageInvalidParams, Detail: request.Method + " " + request.Operation}
				}
				return V2Result{Snapshot: &RuntimeSnapshot{State: "paused"}}, nil
			}))

			response := sendV2Request(t, sock, V2Request{ID: json.RawMessage(`"snapshot"`), Method: "operation.submit", Operation: operation})
			if !response.OK || response.Job != nil || response.Snapshot == nil || response.Snapshot.State != "paused" {
				t.Fatalf("response = %#v", response)
			}
		})
	}
}

func TestServerCloseIsIdempotent(t *testing.T) {
	sock := filepath.Join(shortTempDir(t), "cliamp.sock")
	server, err := NewServer(sock)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	if err := server.Close(); err != nil {
		t.Fatalf("second Close() = %v", err)
	}
}

func TestV2SubscribeAcknowledgesThenStreamsEvents(t *testing.T) {
	broker := NewBroker()
	sock := filepath.Join(shortTempDir(t), "cliamp.sock")
	server, err := NewServerWithBroker(sock, broker)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })

	conn, err := dialSocket(sock, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	request, err := json.Marshal(V2Request{
		ID:     json.RawMessage(`"subscription-1"`),
		Method: "subscribe",
		Topics: []string{"runtime.state"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(append(request, '\n')); err != nil {
		t.Fatal(err)
	}

	scanner := newFrameScanner(conn)
	if !scanner.Scan() {
		t.Fatalf("read acknowledgement: %v", scanner.Err())
	}
	var acknowledgement V2Response
	if err := json.Unmarshal(scanner.Bytes(), &acknowledgement); err != nil {
		t.Fatal(err)
	}
	if !acknowledgement.OK || acknowledgement.Version != protocolVersion2 || string(acknowledgement.ID) != `"subscription-1"` {
		t.Fatalf("acknowledgement = %#v", acknowledgement)
	}

	if err := broker.Publish("runtime.state", json.RawMessage(`{"state":"playing"}`), false); err != nil {
		t.Fatal(err)
	}
	if !scanner.Scan() {
		t.Fatalf("read event: %v", scanner.Err())
	}
	var event Event
	if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
		t.Fatal(err)
	}
	if event.Event != "runtime.state" {
		t.Fatalf("event = %#v", event)
	}
}

func sendV2Request(t *testing.T, sock string, request V2Request) V2Response {
	t.Helper()
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return sendRawV2Request(t, sock, data)
}

func sendRawV2Request(t *testing.T, sock string, data []byte) V2Response {
	t.Helper()
	conn, err := dialSocket(sock, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write(append(data, '\n')); err != nil {
		t.Fatal(err)
	}
	scanner := newFrameScanner(conn)
	if !scanner.Scan() {
		t.Fatalf("read V2 response: %v", scanner.Err())
	}
	var response V2Response
	if err := json.Unmarshal(scanner.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response
}

func errorCode(err *V2Error) string {
	if err == nil {
		return ""
	}
	return err.Code
}

func TestDecodeV2RequestSinglePass(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		wantCode string
		wantID   string
		wantMeth string
	}{
		{name: "valid v2", line: `{"version":2,"id":"r1","method":"state.get"}`, wantID: `"r1"`, wantMeth: "state.get"},
		{name: "missing version", line: `{"id":1,"cmd":"status"}`, wantCode: V2ErrorCodeInvalidVersion, wantID: `1`},
		{name: "wrong version", line: `{"version":1,"id":"old"}`, wantCode: V2ErrorCodeInvalidVersion, wantID: `"old"`},
		{name: "string version", line: `{"version":"2","id":"str"}`, wantCode: V2ErrorCodeInvalidVersion, wantID: `"str"`},
		{name: "wrong version with bad field", line: `{"version":7,"id":"bad","method":123}`, wantCode: V2ErrorCodeInvalidVersion, wantID: `"bad"`},
		{name: "v2 with bad field type", line: `{"version":2,"id":"bad","method":123}`, wantCode: V2ErrorCodeInvalidRequest, wantID: `"bad"`},
		{name: "malformed json", line: `{bad`, wantCode: V2ErrorCodeInvalidRequest},
		{name: "non-object json", line: `[1,2,3]`, wantCode: V2ErrorCodeInvalidRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, protoErr := decodeV2Request([]byte(tt.line))
			if got := errorCode(protoErr); got != tt.wantCode {
				t.Fatalf("error code = %q, want %q", got, tt.wantCode)
			}
			if string(req.ID) != tt.wantID {
				t.Fatalf("id = %q, want %q", string(req.ID), tt.wantID)
			}
			if tt.wantCode == "" && (req.Version != protocolVersion2 || req.Method != tt.wantMeth) {
				t.Fatalf("req = %#v, want version 2 and method %q", req, tt.wantMeth)
			}
		})
	}
}

func TestServerRejectsInvalidDispatcherJSONResult(t *testing.T) {
	sock := filepath.Join(shortTempDir(t), "cliamp.sock")
	server, err := NewServerWithOptions(sock, WithV2Dispatcher(V2DispatcherFunc(func(_ context.Context, _ V2Request) (V2Result, *V2Error) {
		return V2Result{Result: json.RawMessage(`{broken`)}, nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })

	response := sendV2Request(t, sock, V2Request{ID: json.RawMessage(`"bad-result"`), Method: "state.get"})
	if response.OK || string(response.ID) != `"bad-result"` || errorCode(response.Error) != V2ErrorCodeInternal {
		t.Fatalf("response = %#v, want internal error", response)
	}
}

// WithJobTTL sets how long terminal jobs remain available.
func WithJobTTL(ttl time.Duration) JobStoreOption {
	return func(config *jobStoreConfig) {
		if ttl > 0 {
			config.ttl = ttl
		}
	}
}
