package plugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/plugintrust"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
)

func TestHostAndIsolation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	t.Setenv("HOME", dir)
	plugins := filepath.Join(dir, "plugins")
	manifest := wasm.Manifest{ID: "one", Commands: []string{"host", "ping", "run"}, Visualizer: true, Permissions: []string{"control", "ui"}}
	wasmtest.Install(t, plugins, manifest)
	manifest.ID = "two"
	manifest.Permissions = nil
	wasmtest.Install(t, plugins, manifest)
	manifest.ID = "off"
	wasmtest.Install(t, plugins, manifest)
	m, err := New(map[string]map[string]string{"off": {"enabled": "false"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if m.PluginCount() != 2 {
		t.Fatalf("loaded %d plugins", m.PluginCount())
	}
	var db float64
	var screen Screen
	m.SetUIProvider(UIProvider{ShowSelect: func(string, []string, int, func(int), func()) {}, ShowScreen: func(s Screen) { screen = s }})
	m.SetControlProvider(ControlProvider{SetVolume: func(value float64) { db = value }})
	for _, tc := range []struct {
		id, method, args, want string
		denied                 bool
	}{
		{"one", "player.set_volume", `{"db":3}`, "true", false},
		{"one", "ui.screen", `{"title":"Pick","rows":[["A"],["B"]]}`, "true", false},
		{"two", "ui.screen", `{"rows":[["C"]]}`, "", true},
		{"two", "player.set_volume", `{"db":4}`, "", true},
		{"two", "fs.read", `{"path":"a"}`, "", true},
		{"one", "http.get", `{"url":"https://example.org"}`, "", true},
		{"one", "store.set", `{"key":"a","value":"ok"}`, "", false},
		{"two", "store.get", `{"key":"a"}`, "", false},
		{"one", "store.get", `{"key":"a"}`, "ok", false},
	} {
		out, err := m.EmitCommand(t.Context(), tc.id, "host", []string{tc.method, tc.args})
		if tc.denied {
			if err == nil || !strings.Contains(err.Error(), "permission") {
				t.Fatalf("%s: %v", tc.method, err)
			}
		} else if err != nil || tc.want != "" && out != tc.want {
			t.Fatalf("%s: %s %v", tc.method, out, err)
		}
	}
	if db != 3 {
		t.Fatalf("volume = %f", db)
	}
	if screen.Owner != "one" || len(screen.Rows) != 2 || screen.Rows[1][0] != "B" {
		t.Fatalf("screen: %+v", screen)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	for m.RenderVis("one", [10]float64{.5}, 5, 80, 1) != "80x5:0.5" {
		select {
		case <-ctx.Done():
			t.Fatal("no frame")
		case <-time.After(time.Millisecond):
		}
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan error, 1)
	go func() { _, err := m.EmitCommand(ctx, "one", "run", nil); done <- err }()
	if out, err := m.EmitCommand(t.Context(), "two", "ping", nil); err != nil || out != "pong" {
		t.Fatalf("sibling: %s %v", out, err)
	}
	stop()
	if err := <-done; err == nil {
		t.Fatal("uncanceled loop")
	}
	m.Close()
	if _, err = m.EmitCommand(t.Context(), "two", "ping", nil); err == nil {
		t.Fatal("closed plugin ran")
	}
}

func TestRefuseChangedAndUnapprovedModules(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	plugins := filepath.Join(dir, "plugins")
	wasmtest.Install(t, plugins, wasm.Manifest{ID: "wrong", Permissions: []string{"exec"}})
	wasmtest.Install(t, plugins, wasm.Manifest{ID: "changed"})
	trust, err := plugintrust.Load(plugins)
	if err != nil {
		t.Fatal(err)
	}
	trust.Permissions["wrong"] = nil
	if err := plugintrust.Save(plugins, trust); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugins, "changed.wasm"), []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := New(nil, nil, nil)
	t.Cleanup(m.Close)
	if err == nil || m.PluginCount() != 0 || !strings.Contains(err.Error(), "permissions") || !strings.Contains(err.Error(), "changed since approval") {
		t.Fatalf("count %d: %v", m.PluginCount(), err)
	}
}

func TestEQBandRange(t *testing.T) {
	var band int
	var db float64
	c := ControlProvider{SetEQBand: func(idx int, v float64) { band, db = idx, v }}
	if err := control(&c, "player.set_eq_band", json.RawMessage(`{"band":11}`)); err == nil {
		t.Fatal("accepted band 11")
	}
	if err := control(&c, "player.set_eq_band", json.RawMessage(`{"band":10,"db":14}`)); err != nil || band != 9 || db != 12 {
		t.Fatalf("band %d: %f %v", band, db, err)
	}
}

func TestSetStreamFormat(t *testing.T) {
	var got StreamFormat
	c := ControlProvider{SetStreamFormat: func(f StreamFormat) { got = f }}
	if err := control(&c, "player.set_stream_format", json.RawMessage(`{"codec":"FLAC","sample_rate":48000,"bit_depth":24,"bitrate":1499}`)); err != nil {
		t.Fatal(err)
	}
	if got != (StreamFormat{Codec: "FLAC", SampleRate: 48000, BitDepth: 24, Bitrate: 1499}) {
		t.Errorf("format = %+v", got)
	}
	for _, bad := range []string{`{"sample_rate":-1}`, `{"bit_depth":65}`, `{"bitrate":100001}`, `{"codec":"a-very-long-codec-name"}`} {
		if err := control(&c, "player.set_stream_format", json.RawMessage(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if err := control(&c, "player.set_stream_format", json.RawMessage(`{}`)); err != nil || got != (StreamFormat{}) {
		t.Errorf("clear: %+v %v", got, err)
	}
}
