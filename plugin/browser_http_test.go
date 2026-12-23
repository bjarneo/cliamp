package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/pluginservice"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/internal/ytdlbin"
)

func TestHTTPBrowserCookiesHostPermissionRoute(t *testing.T) {
	for _, tc := range []struct {
		id          string
		permissions []string
		want        string
	}{
		{"reader", nil, "http permission required"},
		{"reader", []string{"http"}, "cookies_from"},
		{"arbitrary-provider", []string{"http"}, "cookies_from"},
	} {
		s := pluginservice.New(tc.id, nil, nil, tc.permissions)
		g := &guest{Manifest: wasm.Manifest{ID: tc.id, Permissions: tc.permissions}, service: s, manager: &Manager{}}
		_, err := g.serve(t.Context(), "http.get", json.RawMessage(`{"browser_cookies":true,"url":"https://api.example.org/items"}`))
		s.Close()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s route = %v, want %s", tc.id, err, tc.want)
		}
	}
}

func TestHTTPBrowserCookiesReadOnlyRouting(t *testing.T) {
	for _, tc := range []struct {
		op, params string
		want       bool
	}{
		{"get", `{"browser_cookies":true}`, true}, {"head", `{}`, true},
		{"post", `{}`, false}, {"request", `{"method":"GET","browser_cookies":true}`, true},
		{"request", `{"method":"POST"}`, false}, {"request", `{"method":"DELETE"}`, false},
	} {
		if got := readsOnly(tc.op, json.RawMessage(tc.params)); got != tc.want {
			t.Errorf("readsOnly(%q, %s) = %v", tc.op, tc.params, got)
		}
	}
}

func TestHTTPBrowserCookiesPackApprovalAndRuntime(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	for _, name := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(name, dir)
	}
	wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{ID: "web-reader", Commands: []string{"host"}, Permissions: []string{"http"}})
	m, err := New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, tc := range []struct{ target, want string }{
		{"https://api.example.org/items", "cookies_from"},
		{"https://other.example/items", "cookies_from"},
	} {
		params, _ := json.Marshal(map[string]any{"url": tc.target, "browser_cookies": true})
		_, err := m.EmitCommand(t.Context(), "web-reader", "host", []string{"http.get", string(params)})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("approved Wasm route = %v, want %s", err, tc.want)
		}
	}
}

func TestHTTPBrowserCookiesHonorsCallerCancellationDuringExport(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-based synthetic exporter")
	}
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	exporter := filepath.Join(dir, "yt-dlp")
	if err := os.WriteFile(exporter, []byte("#!/bin/sh\nprintf ready > \"$BROWSER_TEST_STARTED\"\nexec sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	t.Setenv(ytdlbin.EnvVar, exporter)
	t.Setenv("BROWSER_TEST_STARTED", started)
	permissions := []string{"http"}
	s := pluginservice.New("cancel-reader", map[string]map[string]string{"cancel-reader": {"cookies_from": "synthetic"}}, nil, permissions)
	defer s.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	g := &guest{Manifest: wasm.Manifest{ID: "cancel-reader", Permissions: permissions}, caller: ctx, service: s, manager: &Manager{}}
	done := make(chan error, 1)
	go func() {
		_, err := g.serve(t.Context(), "http.get", json.RawMessage(`{"browser_cookies":true,"url":"https://api.example.org/items"}`))
		done <- err
	}()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("synthetic exporter did not start")
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("browser GET = %v, want caller cancellation", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("browser GET used run context instead of caller context")
	}
}
