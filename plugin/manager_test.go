package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	p := m.plugins[0]
	renderDeadline := time.Now().Add(2 * time.Second)
	for p.rendering.Load() {
		if time.Now().After(renderDeadline) {
			t.Fatal("first render did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	m.RenderVis("one", [10]float64{9}, 5, 79, 2)
	for p.rendering.Load() {
		if time.Now().After(renderDeadline) {
			t.Fatal("slow render did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	if !p.instance.Closed() {
		t.Fatal("render deadline did not close the instance")
	}
	for m.RenderVis("one", [10]float64{.5}, 5, 79, 3) != "79x5:0.5" {
		if time.Now().After(renderDeadline) {
			t.Fatal("render did not restart after deadline")
		}
		time.Sleep(time.Millisecond)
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

func TestRenderVisReplaysInitAfterDeadline(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	t.Setenv("HOME", dir)
	plugins := filepath.Join(dir, "plugins")
	wasmtest.Install(t, plugins, wasm.Manifest{ID: "vis", Visualizer: true})
	m, err := New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	p := m.plugins[0]
	m.InitVis("vis", 5, 80)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := m.RenderVis("vis", [10]float64{.5}, 5, 80, 1); got == "80x5:0.5:init" {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("initial frame = %q, want initialized state", got)
		}
		time.Sleep(time.Millisecond)
	}
	for p.rendering.Load() {
		if time.Now().After(deadline) {
			t.Fatal("initial render did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	m.RenderVis("vis", [10]float64{9}, 5, 79, 2)
	for p.rendering.Load() {
		if time.Now().After(deadline) {
			t.Fatal("slow render did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	if !p.instance.Closed() {
		t.Fatal("render deadline did not close the instance")
	}
	for {
		got := m.RenderVis("vis", [10]float64{.5}, 6, 79, 3)
		if got != "" {
			if got != "79x6:0.5:init" {
				t.Fatalf("frame after restart = %q, want vis.init replayed before the frame budget", got)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("render did not restart after deadline")
		}
		time.Sleep(time.Millisecond)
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

func TestReloadTimeoutQueuedDoesNotCutOver(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	t.Setenv("HOME", dir)
	plugins := filepath.Join(dir, "plugins")
	wasmtest.Install(t, plugins, wasm.Manifest{ID: "reload", Commands: []string{"host", "run", "ping"}})
	m, err := New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	p := m.plugins[0]
	oldInstance, oldService := p.instance, p.service

	started := make(chan struct{})
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	if err := p.enqueue(func() {
		close(started)
		<-release
	}); err != nil {
		t.Fatal(err)
	}
	<-started

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reloadErr := make(chan error, 1)
	go func() { reloadErr <- m.Reload(ctx, "reload") }()
	deadline := time.After(2 * time.Second)
	for len(p.queue) == 0 {
		select {
		case <-deadline:
			t.Fatal("reload was not queued behind the blocked worker")
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	select {
	case err := <-reloadErr:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("reload error = %v, want context canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reload did not return after cancellation")
	}
	close(release)

	out, err := m.EmitCommand(t.Context(), "reload", "ping", nil)
	if err != nil || out != "pong" {
		t.Fatalf("old instance after canceled reload = %q, %v", out, err)
	}
	if p.instance != oldInstance || p.service != oldService {
		t.Fatal("canceled reload cut over after the timeout")
	}
}

type blockingPublisher struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (p *blockingPublisher) Publish(string, json.RawMessage, bool) error {
	p.once.Do(func() { close(p.started) })
	<-p.release
	return nil
}

func (p *blockingPublisher) ClearPrefix(string) {}

func TestReloadCancelAfterCutoverSucceeds(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	t.Setenv("HOME", dir)
	plugins := filepath.Join(dir, "plugins")
	wasmtest.Install(t, plugins, wasm.Manifest{ID: "reload", Commands: []string{"ping"}, Events: []string{EventAppStart}})
	pub := &blockingPublisher{started: make(chan struct{}), release: make(chan struct{})}
	m, err := New(nil, pub, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	defer func() {
		select {
		case <-pub.release:
		default:
			close(pub.release)
		}
	}()
	p := m.plugins[0]
	oldInstance, oldService := p.instance, p.service

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reloadErr := make(chan error, 1)
	go func() { reloadErr <- m.Reload(ctx, "reload") }()
	select {
	case <-pub.started:
	case <-time.After(5 * time.Second):
		t.Fatal("reloaded plugin did not run app.start")
	}
	// The cutover has happened and the worker is blocked in app.start. A caller
	// timeout or cancellation now must still report the committed reload.
	cancel()
	select {
	case err := <-reloadErr:
		if err != nil {
			t.Fatalf("committed reload returned %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("committed reload did not return after cancellation")
	}
	if p.instance == oldInstance || p.service == oldService {
		t.Fatal("reload reported success without cutting over")
	}
	close(pub.release)
	out, err := m.EmitCommand(t.Context(), "reload", "ping", nil)
	if err != nil || out != "pong" {
		t.Fatalf("reloaded plugin ping = %q, %v", out, err)
	}
}

type blockingClearPublisher struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (p *blockingClearPublisher) Publish(string, json.RawMessage, bool) error { return nil }

func (p *blockingClearPublisher) ClearPrefix(string) {
	p.once.Do(func() { close(p.started) })
	<-p.release
}

func TestReloadCancelDuringCleanupReturnsCommitted(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	t.Setenv("HOME", dir)
	plugins := filepath.Join(dir, "plugins")
	wasmtest.Install(t, plugins, wasm.Manifest{ID: "reload", Commands: []string{"ping"}})
	pub := &blockingClearPublisher{started: make(chan struct{}), release: make(chan struct{})}
	m, err := New(nil, pub, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	defer func() {
		select {
		case <-pub.release:
		default:
			close(pub.release)
		}
	}()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reloadErr := make(chan error, 1)
	go func() { reloadErr <- m.Reload(ctx, "reload") }()
	select {
	case <-pub.started:
	case <-time.After(5 * time.Second):
		t.Fatal("reload did not start cleanup")
	}
	cancel()
	select {
	case err := <-reloadErr:
		if err != nil {
			t.Fatalf("committed reload returned %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("committed reload blocked on cleanup after cancellation")
	}
	close(pub.release)
	out, err := m.EmitCommand(t.Context(), "reload", "ping", nil)
	if err != nil || out != "pong" {
		t.Fatalf("reloaded plugin ping = %q, %v", out, err)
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

// A plugin calls library.provider.related with the library permission. A
// plugin without it gets a permission error and the host does not run the
// operation.
func TestLibraryProviderRelatedPermission(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	t.Setenv("HOME", dir)
	plugins := filepath.Join(dir, "plugins")
	manifest := wasm.Manifest{ID: "with", Commands: []string{"host"}, Permissions: []string{"library"}}
	wasmtest.Install(t, plugins, manifest)
	manifest.ID = "without"
	manifest.Permissions = []string{"control"}
	wasmtest.Install(t, plugins, manifest)
	m, err := New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	var operations []string
	m.SetControlProvider(ControlProvider{Operation: func(_ context.Context, group, method string, params json.RawMessage) (any, error) {
		operations = append(operations, group+"."+method+" "+string(params))
		return true, nil
	}})
	args := `{"provider":"spotify","track":{"path":"spotify:track:1"}}`
	for _, tc := range []struct {
		id     string
		method string
		denied bool
	}{
		{"with", "library.provider.related", false},
		{"without", "library.provider.related", true},
		{"with", "ipc.provider.related", true},
	} {
		_, err := m.EmitCommand(t.Context(), tc.id, "host", []string{tc.method, args})
		if tc.denied {
			if err == nil || !strings.Contains(err.Error(), "permission") {
				t.Fatalf("%s %s: error = %v, want a permission error", tc.id, tc.method, err)
			}
		} else if err != nil {
			t.Fatalf("%s %s: %v", tc.id, tc.method, err)
		}
	}
	if len(operations) != 1 || !strings.HasPrefix(operations[0], "library.provider.related ") {
		t.Fatalf("operations = %q, want 1 call of library.provider.related", operations)
	}
}
