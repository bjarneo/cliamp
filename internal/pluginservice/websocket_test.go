package pluginservice

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

func TestWebSocketCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Test") != "ok" {
			t.Error("missing handshake header")
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		for {
			typ, msg, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			if err := conn.Write(r.Context(), typ, msg); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	p := args{"url": "ws" + strings.TrimPrefix(srv.URL, "http"), "headers": args{"X-Test": "ok"}}
	events := make(chan event, 16)
	s := testService(t, "test", allowServer(srv), func(name string, data any) { events <- event{name, data} })
	blocked := testService(t, "blocked", nil, nil)
	if err := callError(t, blocked, "websocket.connect", p); !strings.Contains(err, "non-public") {
		t.Fatal(err)
	}
	callError(t, s, "websocket.connect", args{"url": srv.URL})
	h := call(t, s, "websocket.connect", p).(args)
	msg := args{"id": h["id"], "message": "hello"}
	callError(t, blocked, "websocket.send", msg)
	call(t, s, "websocket.send", msg)
	wantEvent(t, events, "websocket.message", msg)
	callError(t, s, "websocket.send", args{"id": h["id"], "message": strings.Repeat("a", maxResponseBody+1)})
	call(t, s, "websocket.close", h)
	wantEvent(t, events, "websocket.close", h)
	callError(t, s, "websocket.send", msg)
	active := make(map[int64]bool)
	for range maxSockets {
		h := call(t, s, "websocket.connect", p).(args)
		active[h["id"].(int64)] = true
	}
	if err := callError(t, s, "websocket.connect", p); !strings.Contains(err, "limit") {
		t.Fatal(err)
	}
	s.Close()
	close(events)
	for e := range events {
		id := e.data.(args)["id"].(int64)
		if e.name != "websocket.close" || !active[id] {
			t.Fatalf("unexpected event: %v", e)
		}
		delete(active, id)
	}
	if len(active) != 0 {
		t.Fatalf("sockets still active: %v", active)
	}
}
