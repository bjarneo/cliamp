package wasm_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
)

func TestReactor(t *testing.T) {
	data := wasmtest.Module(t, wasm.Manifest{ID: "guest", Visualizer: true})
	if _, err := wasm.Pack(data, []byte(`{"id":"second","abi":1}`)); err == nil {
		t.Fatal("accepted duplicate manifest")
	}
	i, err := wasm.Compile(data, nil, "guest")
	if err != nil {
		t.Fatal(err)
	}
	defer i.Close()
	calls := 0
	err = i.Start(t.Context(), func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		calls++
		return method + string(params), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := i.Invoke(t.Context(), "test", 42)
	if err != nil || string(out) != `"test42"` || calls != 1 {
		t.Fatalf("host call = %s, %d calls: %v", out, calls, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if _, err = i.Invoke(ctx, "spin", nil); err == nil || ctx.Err() == nil {
		t.Fatalf("loop survived: %v", err)
	}
	restart := func() {
		t.Helper()
		if !i.Closed() {
			t.Error("the instance is still open")
		}
		if err := i.Start(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		if out, err := i.Invoke(t.Context(), "command.ping", nil); err != nil || string(out) != `"pong"` {
			t.Fatalf("restart: %s, %v", out, err)
		}
	}
	restart()
	// A trap leaves the memory of the guest in an unknown state.
	if _, err = i.Invoke(t.Context(), "trap", nil); err == nil || !strings.Contains(err.Error(), "out of bounds memory access") {
		t.Fatalf("trap = %v", err)
	}
	restart()
}

// A Go guest waits in the host and uses no CPU time. The deadline ends the wait.
func TestGuestSleep(t *testing.T) {
	i, err := wasm.Compile(wasmtest.Module(t, wasm.Manifest{ID: "guest"}), nil, "guest")
	if err != nil {
		t.Fatal(err)
	}
	defer i.Close()
	if err := i.Start(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := i.Invoke(t.Context(), "nap", 300); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 300*time.Millisecond || i.Waited() < 250*time.Millisecond {
		t.Errorf("a sleep of 300ms took %s and waited %s in the host", took, i.Waited())
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if out, err := i.Invoke(ctx, "poll", nil); err != nil || string(out) != "0" {
		t.Errorf("poll without a timer = %s, %v", out, err)
	}
	ctx, cancel = context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start = time.Now()
	if _, err := i.Invoke(ctx, "nap", 60_000); err == nil || !i.Closed() || time.Since(start) > 30*time.Second {
		t.Errorf("a sleep behind the deadline ended after %s with %v", time.Since(start), err)
	}
}
