package ipc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// startTestServer starts a server on a short socket path and closes it when
// the test ends.
func startTestServer(t *testing.T, options ...ServerOption) (string, *Server) {
	t.Helper()
	sock := filepath.Join(shortTempDir(t), "cliamp.sock")
	server, err := NewServer(sock, options...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return sock, server
}

// answer returns a dispatcher that runs fn for each call in its own
// goroutine and ends the job with the result of fn.
func answer(fn func(Call) (json.RawMessage, *Error)) Dispatcher {
	return DispatcherFunc(func(call Call) *Error {
		go func() {
			if _, err := call.Jobs.Start(call.JobID); err != nil {
				return
			}
			result, failure := fn(call)
			if failure != nil {
				_ = call.Jobs.Fail(call.JobID, failure)
				return
			}
			_ = call.Jobs.Succeed(call.JobID, result)
		}()
		return nil
	})
}

// held is a dispatcher that keeps each call until the test releases it.
type held struct {
	mu    sync.Mutex
	calls []Call
	added chan struct{}
}

func newHeld() *held { return &held{added: make(chan struct{}, 1024)} }

func (h *held) Dispatch(call Call) *Error {
	if _, err := call.Jobs.Start(call.JobID); err != nil {
		return Errorf(CodeInternal, "%v", err)
	}
	h.mu.Lock()
	h.calls = append(h.calls, call)
	h.mu.Unlock()
	h.added <- struct{}{}
	return nil
}

// wait waits until n calls arrived and returns them.
func (h *held) wait(t *testing.T, n int) []Call {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		h.mu.Lock()
		count := len(h.calls)
		calls := slices.Clone(h.calls)
		h.mu.Unlock()
		if count >= n {
			return calls
		}
		select {
		case <-h.added:
		case <-deadline:
			t.Fatalf("got %d calls, want %d", count, n)
		}
	}
}

func (h *held) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.calls)
}

func dialTest(t *testing.T, sock string) *Client {
	t.Helper()
	client, err := Dial(context.Background(), sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func capabilitiesOnce(sock string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	client, err := Dial(ctx, sock)
	if err != nil {
		return err
	}
	defer client.Close()
	return client.Call(ctx, "capabilities", nil, nil)
}

// rawConn is a connection that writes frames as they are and reads the
// lines that come back.
type rawConn struct {
	t       *testing.T
	conn    net.Conn
	scanner *bufio.Scanner
}

func dialRaw(t *testing.T, sock string) *rawConn {
	t.Helper()
	conn, err := dialSocket(sock, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &rawConn{t: t, conn: conn, scanner: newFrameScanner(conn)}
}

func (r *rawConn) write(frames ...string) {
	r.t.Helper()
	for _, frame := range frames {
		if _, err := r.conn.Write([]byte(frame + "\n")); err != nil {
			r.t.Fatal(err)
		}
	}
}

// read returns the next line as a map, so a test can tell a response from
// an event.
func (r *rawConn) read() map[string]json.RawMessage {
	r.t.Helper()
	_ = r.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if !r.scanner.Scan() {
		r.t.Fatalf("read: %v", r.scanner.Err())
	}
	var frame map[string]json.RawMessage
	if err := json.Unmarshal(r.scanner.Bytes(), &frame); err != nil {
		r.t.Fatalf("decode %q: %v", r.scanner.Text(), err)
	}
	return frame
}

func (r *rawConn) response() Response {
	r.t.Helper()
	frame := r.read()
	data, _ := json.Marshal(frame)
	var response Response
	if err := json.Unmarshal(data, &response); err != nil {
		r.t.Fatal(err)
	}
	return response
}

// rawExchange sends one frame on a new connection and returns the response.
func rawExchange(t *testing.T, sock, frame string) Response {
	t.Helper()
	conn := dialRaw(t, sock)
	conn.write(frame)
	return conn.response()
}

// syncBuffer is a bytes.Buffer that a writer and a reader can share.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestClientCanceledBeforeWrite(t *testing.T) {
	h := newHeld()
	sock, _ := startTestServer(t, WithDispatcher(h))
	client := dialTest(t, sock)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := client.Call(ctx, "player.next", nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled call = %v", err)
	}
	if err := client.Call(t.Context(), "capabilities", nil, nil); err != nil {
		t.Fatal(err)
	}
	if h.count() != 0 {
		t.Fatal("the canceled command reached the player")
	}
}

func TestDecodeRequest(t *testing.T) {
	tests := []struct {
		name     string
		frame    string
		wantCode string
		wantMsg  string
		wantID   string
	}{
		{name: "valid", frame: `{"version":3,"id":"a","method":"state.get"}`, wantID: `"a"`},
		{name: "valid with null params", frame: `{"version":3,"id":1,"method":"state.get","params":null}`, wantID: `1`},
		{name: "no id", frame: `{"version":3,"method":"state.get"}`},
		{name: "two objects", frame: `{"version":3,"id":2,"method":"player.next"} {}`, wantCode: CodeInvalidRequest, wantID: `2`},
		{name: "trailing garbage", frame: `{"version":3,"method":"state.get"}x`, wantCode: CodeInvalidRequest},
		{name: "not an object", frame: `[1,2]`, wantCode: CodeInvalidRequest, wantMsg: "not a JSON object"},
		{name: "no version", frame: `{"id":1,"method":"state.get"}`, wantCode: CodeInvalidVersion, wantMsg: "no version", wantID: `1`},
		{name: "version 2", frame: `{"version":2,"id":1,"method":"state.get"}`, wantCode: CodeInvalidVersion, wantMsg: "version 2", wantID: `1`},
		{name: "version 2 with V2 fields", frame: `{"version":2,"id":1,"operation":"next"}`, wantCode: CodeInvalidVersion, wantID: `1`},
		{name: "V1 frame", frame: `{"cmd":"status"}`, wantCode: CodeInvalidVersion, wantMsg: "no version"},
		{name: "unknown field", frame: `{"version":3,"id":1,"method":"state.get","parms":{}}`, wantCode: CodeInvalidRequest, wantMsg: "parms", wantID: `1`},
		{name: "object id", frame: `{"version":3,"id":{},"method":"state.get"}`, wantCode: CodeInvalidRequest, wantMsg: "id must be"},
		{name: "id exceeds reply budget", frame: `{"version":3,"id":"` + strings.Repeat("<", maxIPCFrameSize/5) + `","method":"state.get"}`, wantCode: CodeInvalidRequest},
		{name: "no method", frame: `{"version":3,"id":1}`, wantCode: CodeInvalidRequest, wantMsg: "method", wantID: `1`},
		{name: "empty method", frame: `{"version":3,"id":1,"method":""}`, wantCode: CodeInvalidRequest, wantMsg: "method", wantID: `1`},
		{name: "async not a boolean", frame: `{"version":3,"id":1,"method":"state.get","async":"yes"}`, wantCode: CodeInvalidRequest, wantMsg: "async", wantID: `1`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, failure := decodeRequest([]byte(tt.frame))
			if tt.wantCode == "" {
				if failure != nil {
					t.Fatalf("error = %v", failure)
				}
			} else {
				if failure == nil || failure.Code != tt.wantCode {
					t.Fatalf("error = %v, want code %s", failure, tt.wantCode)
				}
				if !strings.Contains(failure.Message, tt.wantMsg) {
					t.Fatalf("message = %q, want %q in it", failure.Message, tt.wantMsg)
				}
			}
			if string(req.ID) != tt.wantID {
				t.Fatalf("id = %s, want %s", req.ID, tt.wantID)
			}
		})
	}
}

func TestSyncCallReturnsResultAndForgetsItsJob(t *testing.T) {
	sock, server := startTestServer(t, WithDispatcher(answer(func(call Call) (json.RawMessage, *Error) {
		data, err := json.Marshal(map[string]any{"method": call.Method, "db": *call.Params.DB})
		if err != nil {
			return nil, Errorf(CodeInternal, "%v", err)
		}
		return data, nil
	})))
	client := dialTest(t, sock)
	var result struct {
		Method string  `json:"method"`
		DB     float64 `json:"db"`
	}
	if err := client.Call(context.Background(), "player.volume", map[string]any{"db": -6}, &result); err != nil {
		t.Fatal(err)
	}
	if result.Method != "player.volume" || result.DB != -6 {
		t.Fatalf("result = %+v", result)
	}
	if jobs := server.JobStore().List(); len(jobs) != 0 {
		t.Fatalf("the store keeps %d jobs of sync calls, want 0", len(jobs))
	}
}

func TestDispatchFailureAndJobFailureReachTheCaller(t *testing.T) {
	refuse := DispatcherFunc(func(Call) *Error { return Errorf(CodeUnavailable, "busy") })
	sock, _ := startTestServer(t, WithDispatcher(refuse))
	err := dialTest(t, sock).Call(context.Background(), "player.next", nil, nil)
	if failure := asError(err); failure.Code != CodeUnavailable || failure.Message != "busy" {
		t.Fatalf("error = %v, want unavailable busy", err)
	}

	sock, _ = startTestServer(t, WithDispatcher(answer(func(Call) (json.RawMessage, *Error) {
		return nil, Errorf(CodeNotFound, "no theme named %q", "x")
	})))
	err = dialTest(t, sock).Call(context.Background(), "theme.set", map[string]any{"name": "x"}, nil)
	if failure := asError(err); failure.Code != CodeNotFound || failure.Message != `no theme named "x"` {
		t.Fatalf("error = %v, want not_found", err)
	}
}

func TestRefusedAsyncCallLeavesNoJob(t *testing.T) {
	sock, server := startTestServer(t, WithDispatcher(DispatcherFunc(func(Call) *Error {
		return Errorf(CodeUnavailable, "busy")
	})))
	response := rawExchange(t, sock, `{"version":3,"method":"state.get","async":true}`)
	if response.Error == nil || response.Error.Code != CodeUnavailable || len(server.jobs.List()) != 0 {
		t.Fatalf("response = %+v, jobs = %+v", response, server.jobs.List())
	}
	select {
	case event := <-server.jobs.Events():
		t.Fatalf("unexpected job event: %+v", event)
	default:
	}
}

func TestAsyncCallReturnsAJobThatOutlivesTheConnection(t *testing.T) {
	h := newHeld()
	sock, server := startTestServer(t, WithDispatcher(h))
	client := dialTest(t, sock)
	job := startJob(t, client, "queue.add", map[string]any{"paths": []string{"/a.flac"}})
	if job.ID == "" || job.Method != "queue.add" {
		t.Fatalf("job = %+v", job)
	}
	call := h.wait(t, 1)[0]
	_ = client.Close()

	// The job of an async call keeps running after its connection ends.
	deadline := time.Now().Add(3 * time.Second)
	for {
		server.connMu.RLock()
		closed := len(server.conns) == 0
		server.connMu.RUnlock()
		if closed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the server did not release the connection")
		}
		time.Sleep(time.Millisecond)
	}
	ctx, ok := server.JobStore().Context(call.JobID)
	if !ok || ctx.Err() != nil {
		t.Fatal("closing the connection ended the async job")
	}
	if err := call.Jobs.Succeed(call.JobID, json.RawMessage(`{"added":1}`)); err != nil {
		t.Fatal(err)
	}

	other := dialTest(t, sock)
	var waited JobResult
	if err := other.Call(context.Background(), "job.wait", map[string]any{"id": job.ID}, &waited); err != nil {
		t.Fatal(err)
	}
	if final := waited.Job; final.State != JobSucceeded || string(final.Result) != `{"added":1}` {
		t.Fatalf("job = %+v", final)
	}
	var got JobResult
	if err := other.Call(context.Background(), "job.get", map[string]any{"id": job.ID}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Job.State != JobSucceeded {
		t.Fatalf("job.get = %+v", got.Job)
	}
	var list JobList
	if err := other.Call(context.Background(), "job.list", nil, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Jobs) != 1 || list.Jobs[0].ID != job.ID {
		t.Fatalf("job.list = %+v", list.Jobs)
	}
}

func TestJobListOmitsLargeResults(t *testing.T) {
	h := newHeld()
	sock, _ := startTestServer(t, WithDispatcher(h))
	client := dialTest(t, sock)
	first := startJob(t, client, "state.get", nil)
	startJob(t, client, "state.get", nil)
	data := strings.Repeat("x", maxIPCFrameSize/2)
	for _, call := range h.wait(t, 2) {
		call.Finish(data, nil)
	}
	var list JobList
	if err := client.Call(t.Context(), "job.list", nil, &list); err != nil || len(list.Jobs) != 2 || list.Jobs[0].Result != nil {
		t.Fatalf("job.list: %d jobs, error %v", len(list.Jobs), err)
	}
	var got JobResult
	if err := client.Call(t.Context(), "job.get", Params{ID: first.ID}, &got); err != nil || len(got.Job.Result) != len(data)+2 {
		t.Fatalf("job.get: %d bytes, error %v", len(got.Job.Result), err)
	}
}

func TestClosingTheConnectionCancelsSyncCalls(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot tell a closed connection from a closed write side")
	}
	h := newHeld()
	sock, _ := startTestServer(t, WithDispatcher(h))
	conn := dialRaw(t, sock)
	conn.write(`{"version":3,"id":1,"method":"queue.add","params":{"paths":["/a.flac"]}}`)
	call := h.wait(t, 1)[0]
	ctx, ok := call.Jobs.Context(call.JobID)
	if !ok {
		t.Fatal("the job is missing")
	}
	_ = conn.conn.Close()
	select {
	case <-ctx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("the job kept running after its connection closed")
	}
}

func TestServerCloseDrainsQuitAndCancelsPendingCalls(t *testing.T) {
	h := newHeld()
	sock, server := startTestServer(t, WithDispatcher(h))
	conn := dialRaw(t, sock)
	conn.write(`{"version":3,"id":1,"method":"queue.add","params":{"paths":["/a.flac"]}}`,
		`{"version":3,"id":2,"method":"app.quit"}`)
	calls := h.wait(t, 2)
	calls[1].Finish(struct{}{}, nil)
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	// Both replies must reach the socket before Close returns, in either order.
	pending, quit := conn.response(), conn.response()
	if string(pending.ID) == "2" {
		pending, quit = quit, pending
	}
	if string(quit.ID) != "2" || !quit.OK || string(quit.Result) != "{}" {
		t.Fatalf("app.quit response = %+v", quit)
	}
	if string(pending.ID) != "1" || pending.Error == nil || pending.Error.Code != CodeCanceled || pending.Error.Message != "cliamp is quitting" {
		t.Fatalf("pending response = %+v", pending)
	}
}

func TestServerCloseBoundsTheDrainForANonReader(t *testing.T) {
	h := newHeld()
	sock, server := startTestServer(t, WithDispatcher(h))
	// net.Pipe has no socket buffer. Read one byte to confirm that the
	// writer started, then leave it blocked on the rest of the reply.
	nc, blocked := net.Pipe()
	defer blocked.Close()
	if !server.addConn(nc) {
		t.Fatal("the server refused the test connection")
	}
	server.wg.Go(func() {
		defer server.removeConn(nc)
		server.serveConn(nc)
	})
	_ = blocked.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := fmt.Fprintln(blocked, `{"version":3,"id":1,"method":"queue.list"}`); err != nil {
		t.Fatal(err)
	}
	h.wait(t, 1)[0].Finish(struct{}{}, nil)
	if _, err := blocked.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	other := dialRaw(t, sock)
	other.write(`{"version":3,"id":2,"method":"player.next"}`)
	h.wait(t, 2)
	start := time.Now()
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < drainTimeout || elapsed > drainTimeout+2*time.Second {
		t.Fatalf("Close took %v, want a drain of %v", elapsed, drainTimeout)
	}
	if response := other.response(); response.Error == nil || response.Error.Code != CodeCanceled {
		t.Fatalf("the other client lost its reply: %+v", response)
	}
}

func TestHalfClosedConnectionGetsItsResponses(t *testing.T) {
	h := newHeld()
	sock, _ := startTestServer(t, WithDispatcher(h))
	conn := dialRaw(t, sock)
	conn.write(`{"version":3,"id":1,"method":"queue.add","params":{"paths":["/a.flac"]}}`)
	call := h.wait(t, 1)[0]
	if err := conn.conn.(*net.UnixConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	// A peer that only closed its write side keeps its call.
	time.Sleep(3 * peerCheckInterval)
	if err := call.Jobs.Succeed(call.JobID, json.RawMessage(`{"added":1}`)); err != nil {
		t.Fatalf("the call ended before its response: %v", err)
	}
	if response := conn.response(); !response.OK || string(response.Result) != `{"added":1}` {
		t.Fatalf("response = %+v", response)
	}
	_ = conn.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if conn.scanner.Scan() {
		t.Fatalf("the connection stayed open: %q", conn.scanner.Text())
	}
	if err := conn.scanner.Err(); err != nil {
		t.Fatalf("want EOF after the response: %v", err)
	}
}

func TestPipelinedCallsDispatchInOrderAndAnswerOutOfOrder(t *testing.T) {
	h := newHeld()
	sock, _ := startTestServer(t, WithDispatcher(h))
	conn := dialRaw(t, sock)
	for i := range 5 {
		conn.write(fmt.Sprintf(`{"version":3,"id":%d,"method":"player.volume","params":{"db":%d}}`, i, -i))
	}
	calls := h.wait(t, 5)
	for i, call := range calls {
		if *call.Params.DB != float64(-i) {
			t.Fatalf("call %d has db %v, want %d", i, *call.Params.DB, -i)
		}
	}
	// The last call ends first. Its response comes first.
	for i := len(calls) - 1; i >= 0; i-- {
		result := fmt.Sprintf(`{"n":%d}`, i)
		if err := calls[i].Jobs.Succeed(calls[i].JobID, json.RawMessage(result)); err != nil {
			t.Fatal(err)
		}
		response := conn.response()
		if string(response.ID) != fmt.Sprint(i) || string(response.Result) != result {
			t.Fatalf("response = %s %s, want id %d", response.ID, response.Result, i)
		}
	}
}

func TestDisconnectWithFullPipeline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot distinguish a half-close")
	}
	h := newHeld()
	sock, _ := startTestServer(t, WithDispatcher(h))
	conn := dialRaw(t, sock)
	for range maxCallsPerConn + 1 {
		conn.write(`{"version":3,"method":"player.next"}`)
	}
	call := h.wait(t, maxCallsPerConn)[0]
	ctx, _ := call.Jobs.Context(call.JobID)
	_ = conn.conn.Close()
	select {
	case <-ctx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("a full pipeline kept the disconnected client alive")
	}
}

func TestConnectionBoundsTheCallsInFlight(t *testing.T) {
	h := newHeld()
	sock, _ := startTestServer(t, WithDispatcher(h))
	conn := dialRaw(t, sock)
	for i := range maxCallsPerConn + 5 {
		conn.write(fmt.Sprintf(`{"version":3,"id":%d,"method":"player.next"}`, i))
	}
	calls := h.wait(t, maxCallsPerConn)
	time.Sleep(100 * time.Millisecond)
	if n := h.count(); n != maxCallsPerConn {
		t.Fatalf("the server runs %d calls at once, want %d", n, maxCallsPerConn)
	}
	for _, call := range calls {
		_ = call.Jobs.Succeed(call.JobID, nil)
	}
	h.wait(t, maxCallsPerConn+5)
}

func TestServerMethodsRefuseAsync(t *testing.T) {
	sock, _ := startTestServer(t)
	response := rawExchange(t, sock, `{"version":3,"id":1,"method":"capabilities","async":true}`)
	if response.OK || response.Error.Code != CodeInvalidRequest {
		t.Fatalf("response = %+v", response)
	}
}

func TestCheckedCallsGetTheRightError(t *testing.T) {
	sock, _ := startTestServer(t, WithDispatcher(answer(func(Call) (json.RawMessage, *Error) { return nil, nil })))
	tests := []struct {
		name, frame, code, message string
	}{
		{"unknown method", `{"version":3,"id":1,"method":"player.dance"}`, CodeUnknownMethod, "player.dance"},
		{"renamed method", `{"version":3,"id":1,"method":"volume.adjust"}`, CodeUnknownMethod, "cliamp 3 uses player.volume"},
		{"unknown parameter", `{"version":3,"id":1,"method":"player.volume","params":{"value":3}}`, CodeInvalidParams, `no parameter "value"`},
		{"missing parameter", `{"version":3,"id":1,"method":"queue.play"}`, CodeInvalidParams, `"index"`},
		{"two of one-of", `{"version":3,"id":1,"method":"player.volume","params":{"db":-3,"delta":1}}`, CodeInvalidParams, "exactly one"},
		{"out of range", `{"version":3,"id":1,"method":"player.volume","params":{"db":12}}`, CodeInvalidParams, "from -90 to 6"},
		{"bad enum", `{"version":3,"id":1,"method":"queue.repeat","params":{"mode":"twice"}}`, CodeInvalidParams, `"off", "all" or "one"`},
		{"params not an object", `{"version":3,"id":1,"method":"player.next","params":[1]}`, CodeInvalidParams, "JSON object"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := rawExchange(t, sock, tt.frame)
			if response.OK || response.Error == nil || response.Error.Code != tt.code || !strings.Contains(response.Error.Message, tt.message) {
				t.Fatalf("response error = %+v, want %s with %q", response.Error, tt.code, tt.message)
			}
			if string(response.ID) != "1" {
				t.Fatalf("id = %s, want 1", response.ID)
			}
		})
	}
}

func TestCapabilitiesDescribeTheServer(t *testing.T) {
	registry := DefaultRegistry()
	registry.Disable("headless mode has no theme or visualizer to change", HeadlessUnavailable...)
	sock, _ := startTestServer(t, WithRegistry(registry), WithServerInfo(ServerInfo{Version: "v3.0.0", Mode: "headless"}))
	client := dialTest(t, sock)
	var caps Capabilities
	if err := client.Call(context.Background(), "capabilities", nil, &caps); err != nil {
		t.Fatal(err)
	}
	if caps.Protocol != 3 || caps.App != "cliamp" || caps.Version != "v3.0.0" || caps.Mode != "headless" {
		t.Fatalf("capabilities = %+v", caps)
	}
	if !slices.IsSortedFunc(caps.Methods, func(a, b Method) int { return strings.Compare(a.Name, b.Name) }) {
		t.Fatal("the methods are not sorted")
	}
	for _, m := range caps.Methods {
		if slices.Contains(HeadlessUnavailable, m.Name) {
			t.Fatalf("headless capabilities list %s", m.Name)
		}
	}
	if !slices.Equal(caps.Topics, RuntimeTopics) {
		t.Fatalf("topics = %v, want %v", caps.Topics, RuntimeTopics)
	}
	err := client.Call(context.Background(), "theme.set", map[string]any{"name": "nord"}, nil)
	if failure := asError(err); failure.Code != CodeUnavailable || !strings.Contains(failure.Message, "headless mode") {
		t.Fatalf("theme.set error = %v, want unavailable in headless mode", err)
	}
}

func TestJobCancelAndWait(t *testing.T) {
	h := newHeld()
	sock, _ := startTestServer(t, WithDispatcher(h))
	client := dialTest(t, sock)
	job := startJob(t, client, "queue.add", map[string]any{"paths": []string{"/a"}})
	h.wait(t, 1)

	var waited JobResult
	if err := client.Call(context.Background(), "job.wait", map[string]any{"id": job.ID, "timeout": 0.05}, &waited); err != nil {
		t.Fatal(err)
	}
	if waited.Job.State != JobRunning {
		t.Fatalf("job.wait after its timeout = %s, want running", waited.Job.State)
	}

	var result JobResult
	if err := client.Call(context.Background(), "job.cancel", map[string]any{"id": job.ID}, &result); err != nil {
		t.Fatal(err)
	}
	if canceled := result.Job; canceled.State != JobCanceled || canceled.Error == nil || canceled.Error.Code != CodeCanceled {
		t.Fatalf("job.cancel = %+v", canceled)
	}
	err := client.Call(context.Background(), "job.cancel", map[string]any{"id": job.ID}, nil)
	if failure := asError(err); failure.Code != CodeConflict {
		t.Fatalf("second job.cancel error = %v, want conflict", err)
	}
	err = client.Call(context.Background(), "job.get", map[string]any{"id": "missing"}, nil)
	if failure := asError(err); failure.Code != CodeNotFound {
		t.Fatalf("job.get error = %v, want not_found", err)
	}
}

func TestSubscriptionsShareTheConnectionWithCalls(t *testing.T) {
	broker := NewBroker()
	t.Cleanup(broker.Close)
	if err := broker.Publish(TopicState, json.RawMessage(`{"revision":1}`), true); err != nil {
		t.Fatal(err)
	}
	sock, _ := startTestServer(t, WithBroker(broker))
	conn := dialRaw(t, sock)
	conn.write(`{"version":3,"id":"s","method":"events.subscribe","params":{"topics":["state","job"]}}`)

	// The response comes before the retained event that the subscription
	// replays.
	response := conn.response()
	if !response.OK || string(response.ID) != `"s"` || string(response.Result) != `{"topics":["job","state"]}` {
		t.Fatalf("subscribe response = %s %s %+v", response.ID, response.Result, response.Error)
	}
	event := conn.read()
	if string(event["event"]) != `"state"` || string(event["retained"]) != "true" || string(event["data"]) != `{"revision":1}` {
		t.Fatalf("event = %v", event)
	}

	// A call on the same connection gets its answer between events.
	conn.write(`{"version":3,"id":2,"method":"capabilities"}`)
	if response := conn.response(); !response.OK || string(response.ID) != "2" {
		t.Fatalf("capabilities response = %+v", response)
	}
	if err := broker.Publish(TopicJob, json.RawMessage(`{"job":{"id":"x"}}`), false); err != nil {
		t.Fatal(err)
	}
	event = conn.read()
	if string(event["event"]) != `"job"` || event["retained"] != nil {
		t.Fatalf("event = %v", event)
	}

	conn.write(`{"version":3,"id":3,"method":"events.unsubscribe"}`)
	if response := conn.response(); !response.OK || string(response.Result) != `{"topics":[]}` {
		t.Fatalf("unsubscribe response = %s", response.Result)
	}
	if err := broker.Publish(TopicState, json.RawMessage(`{"revision":2}`), true); err != nil {
		t.Fatal(err)
	}
	conn.write(`{"version":3,"id":4,"method":"capabilities"}`)
	if frame := conn.read(); string(frame["id"]) != "4" {
		t.Fatalf("got %v after unsubscribe, want the response of call 4", frame)
	}
}

func TestClientSubscribeDeliversEvents(t *testing.T) {
	broker := NewBroker()
	t.Cleanup(broker.Close)
	sock, _ := startTestServer(t, WithBroker(broker))
	client := dialTest(t, sock)
	topics, err := client.Subscribe(context.Background(), TopicPlayer)
	if err != nil || !slices.Equal(topics, []string{TopicPlayer}) {
		t.Fatalf("Subscribe = %v, %v", topics, err)
	}
	if err := broker.Publish(TopicPlayer, json.RawMessage(`{"state":"playing"}`), true); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-client.Events():
		if event.Event != TopicPlayer || string(event.Data) != `{"state":"playing"}` || event.Version != ProtocolVersion || event.Time == 0 {
			t.Fatalf("event = %+v", event)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no event")
	}
	if _, err := client.Subscribe(context.Background(), "bad topic"); asError(err).Code != CodeInvalidParams {
		t.Fatalf("Subscribe with a bad topic error = %v, want invalid_params", err)
	}
}

// A subscription to a topic that nothing publishes fails, so a client with a
// typo or a topic of protocol 2 does not wait for events that never come.
func TestSubscribeRefusesUnknownTopics(t *testing.T) {
	broker := NewBroker()
	t.Cleanup(broker.Close)
	sock, _ := startTestServer(t, WithBroker(broker))
	client := dialTest(t, sock)
	for _, tc := range []struct {
		topics []string
		want   string
	}{
		{[]string{"State"}, `unknown topic "State": the topics are state, player, queue, settings, job and plugin.<id>.<event>`},
		{[]string{"state", "runtime.playback"}, `unknown topic "runtime.playback": cliamp 3 uses player`},
		{[]string{"system.overflow"}, `events.overflow is a server notification`},
		{[]string{"plugin.lastfm"}, `unknown topic "plugin.lastfm"`},
		{[]string{"plugin.lastfm.scrobble", "plugin.lastfm.error"}, ""},
		{RuntimeTopics, ""},
	} {
		_, err := client.Subscribe(context.Background(), tc.topics...)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("Subscribe(%q) = %v, want no error", tc.topics, err)
		case tc.want != "" && (asError(err).Code != CodeInvalidParams || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("Subscribe(%q) = %v, want invalid_params with %q", tc.topics, err, tc.want)
		}
	}
}

func TestOversizedResultIsAnError(t *testing.T) {
	big := `{"text":"` + strings.Repeat("a", maxIPCFrameSize) + `"}`
	sock, _ := startTestServer(t, WithDispatcher(answer(func(Call) (json.RawMessage, *Error) {
		return json.RawMessage(big), nil
	})))
	err := dialTest(t, sock).Call(context.Background(), "lyrics.get", nil, nil)
	if failure := asError(err); failure.Code != CodeInternal || !strings.Contains(failure.Message, "1 MiB") {
		t.Fatalf("error = %v, want an internal error about 1 MiB", err)
	}
}

func TestOversizedFrameEndsTheConnection(t *testing.T) {
	sock, _ := startTestServer(t)
	conn := dialRaw(t, sock)
	// Fill the scanner without leaving unread bytes that cause a socket reset.
	frame := strings.Repeat("a", maxIPCFrameSize)
	go func() { _, _ = conn.conn.Write([]byte(frame)) }()
	response := conn.response()
	if response.OK || response.Error.Code != CodeInvalidRequest {
		t.Fatalf("response = %+v", response)
	}
	_ = conn.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if conn.scanner.Scan() {
		t.Fatalf("the connection stayed open: %q", conn.scanner.Text())
	}
	if err := conn.scanner.Err(); err != nil {
		t.Fatalf("want EOF after the response: %v", err)
	}
}

// The server names the connection limit to a client that comes too late. The
// client reports it for each call, also when the server closed first. The next
// client gets the place of a connection that ends.
func TestConnectionLimitNamesTheReason(t *testing.T) {
	sock, _ := startTestServer(t)
	open := make([]*rawConn, maxConcurrentConns)
	for i := range open {
		open[i] = dialRaw(t, sock)
	}
	for _, conn := range open {
		conn.write(`{"version":3,"id":1,"method":"job.list"}`)
		if response := conn.response(); !response.OK {
			t.Fatalf("response = %+v", response)
		}
	}

	refused := dialRaw(t, sock).response()
	if refused.OK || len(refused.ID) != 0 || refused.Error == nil || refused.Error.Code != CodeUnavailable || !strings.Contains(refused.Error.Message, "64") {
		t.Fatalf("response over the limit = %+v, want an unavailable error with the limit and no id", refused)
	}
	for range 50 {
		if err := capabilitiesOnce(sock); err == nil || asError(err).Code != CodeUnavailable {
			t.Fatalf("call over the limit = %v, want an unavailable error", err)
		}
	}

	_ = open[0].conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		err := capabilitiesOnce(sock)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("call after a connection ended = %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRefusalDrainsTheClientRequest(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		refuseConn(server)
	}()
	if _, err := bufio.NewReader(client).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write([]byte("{\"version\":3,\"id\":1,\"method\":\"capabilities\"}\n")); err != nil {
		t.Fatalf("refusal closed before reading the request: %v", err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("refusal did not finish with the client's write side open")
	}
}

func TestClientCloseEndsPendingCalls(t *testing.T) {
	h := newHeld()
	sock, _ := startTestServer(t, WithDispatcher(h))
	client := dialTest(t, sock)
	done := make(chan error, 1)
	go func() { done <- client.Call(context.Background(), "player.next", nil, nil) }()
	h.wait(t, 1)
	_ = client.Close()
	select {
	case err := <-done:
		if !errors.Is(err, ErrClientClosed) {
			t.Fatalf("error = %v, want ErrClientClosed", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the call did not end")
	}
	if err := client.Call(context.Background(), "player.next", nil, nil); !errors.Is(err, ErrClientClosed) {
		t.Fatalf("call after Close error = %v, want ErrClientClosed", err)
	}
}

// startJob calls method as an async call and returns its job.
func startJob(t *testing.T, client *Client, method string, params any) Job {
	t.Helper()
	response, err := client.Do(context.Background(), method, params, true)
	if err != nil {
		t.Fatal(err)
	}
	var result JobResult
	if err := decodeResponse(response, &result); err != nil {
		t.Fatal(err)
	}
	return result.Job
}

// asError returns err as an *Error. Any other error becomes CodeFailed with
// the text of err, and nil stays nil.
func asError(err error) *Error {
	if err == nil {
		return nil
	}
	if e, ok := err.(*Error); ok {
		return e
	}
	return &Error{Code: CodeFailed, Message: err.Error()}
}
