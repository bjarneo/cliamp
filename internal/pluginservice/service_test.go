package pluginservice

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
)

type args = map[string]any

func testService(t *testing.T, id string, cfg map[string]map[string]string, emit func(string, any)) *Service {
	t.Helper()
	s := New(id, cfg, emit, nil)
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
