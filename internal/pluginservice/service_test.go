package pluginservice

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type args = map[string]any

func testService(t *testing.T, id string, cfg map[string]map[string]string, emit func(string, any)) *Service {
	t.Helper()
	s := New(id, cfg, func(_ context.Context, name string, data any) {
		if emit != nil {
			emit(name, data)
		}
	}, nil)
	t.Cleanup(s.Close)
	return s
}

func invoke(t *testing.T, s *Service, method string, p args) (any, error) {
	t.Helper()
	if p == nil {
		p = args{}
	}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return s.Call(t.Context(), method, data)
}

func call(t *testing.T, s *Service, method string, p args) any {
	t.Helper()
	got, err := invoke(t, s, method, p)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return got
}

func callError(t *testing.T, s *Service, method string, p args) string {
	t.Helper()
	got, err := invoke(t, s, method, p)
	if err == nil || got != nil {
		t.Fatalf("%s = %v, %v, want nil and an error", method, got, err)
	}
	return err.Error()
}

type event struct {
	name string
	data any
}

func wantEvent(t *testing.T, events <-chan event, name string, want args) {
	t.Helper()
	select {
	case got := <-events:
		if got.name != name || !reflect.DeepEqual(got.data, want) {
			t.Fatalf("event = %s %v, want %s %v", got.name, got.data, name, want)
		}
	// The limit is high for a slow runner. A passing run does not wait for it.
	case <-time.After(30 * time.Second):
		t.Fatalf("no %s event", name)
	}
}

func TestCallLifecycle(t *testing.T) {
	storeHome(t)
	s := testService(t, "test", nil, nil)
	for _, method := range []string{"other", "fs.unknown", "http.put", "notify.foo", "websocket.other", "exec.other", "store.other", "credentials.other"} {
		callError(t, s, method, args{"path": "test", "key": "key"})
	}
	for _, method := range []string{"fs.read", "http.get", "notify", "websocket.connect", "exec.run", "store.get", "credentials.set"} {
		if _, err := s.Call(t.Context(), method, json.RawMessage(`{`)); err == nil {
			t.Errorf("%s accepted malformed parameters", method)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Call(ctx, "fs.cwd", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled call: %v", err)
	}
	s.Close()
	callError(t, s, "fs.cwd", nil)
}

// All 3 kinds of connections have a limit, so a guest instance that ended must
// leave none of them behind.
func TestReleaseConnections(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		conn.Read(r.Context())
	}))
	defer srv.Close()
	endpoint := args{"url": "ws" + strings.TrimPrefix(srv.URL, "http")}
	events := make(chan event, 16)
	s := testService(t, "test", allowServer(srv), func(name string, data any) { events <- event{name, data} })
	for range 2 {
		var peers []net.Conn
		pipe := func() net.Conn {
			local, peer := net.Pipe()
			t.Cleanup(func() { peer.Close() })
			peers = append(peers, peer)
			return local
		}
		s.dc = map[int64]net.Conn{101: pipe(), 102: pipe()}
		s.ipcs = map[int64]ipcConn{103: pipe(), 104: nil}
		for range maxSockets {
			call(t, s, "websocket.connect", endpoint)
		}
		s.ReleaseConnections()
		s.mu.Lock()
		if len(s.dc)+len(s.sockets)+len(s.ipcs) != 0 {
			t.Errorf("connections left: Telegram %d, WebSocket %d, IPC %d", len(s.dc), len(s.sockets), len(s.ipcs))
		}
		s.mu.Unlock()
		for i, peer := range peers {
			if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
				t.Errorf("connection %d is open: %v", i, err)
			}
		}
		for range maxSockets {
			select {
			case e := <-events:
				if e.name != "websocket.close" {
					t.Errorf("event = %s, want websocket.close", e.name)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("no websocket.close event")
			}
		}
	}
}
