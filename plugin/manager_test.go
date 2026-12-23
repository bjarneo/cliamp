package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// A frame that traps or hangs ends the instance. A later frame starts it again.
// The visualizer reads its settings in vis.init, so each new instance gets it
// before the first frame, also in a pane of the layout, which sends no vis.init,
// and when a command or a reload started the instance.
func TestDrawAfterFailedFrame(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	t.Setenv("HOME", dir)
	wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{ID: "vis", Name: "vis", Visualizer: true, Commands: []string{"inits"}})
	m, err := New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	inits := func() string {
		t.Helper()
		out, err := m.EmitCommand(t.Context(), "vis", "inits", nil)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	var restarts []time.Time
	for i, tc := range []struct {
		name string
		band float64
		then func() // runs before the next frame
	}{
		{"start", 0, func() {}},
		{"trap", 8, func() {}},
		{"loop", 9, func() {}},
		{"trap and a command", 8, func() {
			if got := inits(); got != "0" {
				t.Fatalf("the instance is still open: %s vis.init calls", got)
			}
		}},
		{"reload", 0, func() {
			if err := m.Reload(t.Context(), "vis"); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		m.RenderVis("vis", [10]float64{tc.band}, 5, 80, 1)
		for m.plugins[0].rendering.Load() {
			time.Sleep(time.Millisecond)
		}
		tc.then()
		level := float64(i + 1)
		want := fmt.Sprintf("80x5:%.1f", level)
		for start := time.Now(); m.RenderVis("vis", [10]float64{level}, 5, 80, 2) != want; time.Sleep(10 * time.Millisecond) {
			if time.Since(start) > 10*time.Second {
				t.Fatalf("no frame after a %s", tc.name)
			}
		}
		if got := inits(); got != "1" {
			t.Errorf("%s: the new instance got %s vis.init calls before its frame, want 1", tc.name, got)
		}
		restarts = append(restarts, m.plugins[0].restarted)
	}
	if wait := restarts[2].Sub(restarts[1]); wait < time.Second {
		t.Errorf("the frames started 2 instances within %v, want at most 1 per second", wait)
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

// A provider compiles at its first use. An update or a fresh approval before
// that use needs no restart, unless the registrations change.
func TestUpdateBeforeFirstUse(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	t.Setenv("HOME", dir)
	plugins := filepath.Join(dir, "plugins")
	manifest := wasm.Manifest{ID: "library", Version: "1", Commands: []string{"ping"}, Permissions: []string{"provider"}, Provider: &wasm.Provider{}}
	wasmtest.Install(t, plugins, manifest)
	m, err := New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ping := func() error {
		_, err := m.EmitCommand(t.Context(), "library", "ping", nil)
		return err
	}

	other := manifest
	other.Commands = []string{"ping", "run"}
	wasmtest.Install(t, plugins, other)
	if err := ping(); err == nil || !strings.Contains(err.Error(), "Restart cliamp") {
		t.Errorf("update with a new command: %v, want the restart", err)
	}

	manifest.Version = "2"
	path, data := filepath.Join(plugins, "library.wasm"), wasmtest.Module(t, manifest)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ping(); err == nil || !strings.Contains(err.Error(), "cliamp plugins trust library") {
		t.Errorf("file without an approval: %v, want the command that approves it", err)
	}
	if err := plugintrust.ApproveHash(plugins, "library", path, plugintrust.Hash(data), manifest.Permissions); err != nil {
		t.Fatal(err)
	}
	if err := ping(); err != nil {
		t.Fatalf("after the approval: %v", err)
	}
	if got := m.plugins[0].instance.Version; got != "2" {
		t.Errorf("version %s runs, want 2", got)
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
	deadline := time.After(30 * time.Second) // Reload compiles the module first.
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
	case <-time.After(30 * time.Second):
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
	if err := control(&c, "player.set_eq_band", json.RawMessage(`{"band":11}`), nil); err == nil {
		t.Fatal("accepted band 11")
	}
	if err := control(&c, "player.set_eq_band", json.RawMessage(`{"band":10,"db":14}`), nil); err != nil || band != 9 || db != 12 {
		t.Fatalf("band %d: %f %v", band, db, err)
	}
}

// A longer seek would overflow a time.Duration and move the other way.
func TestSeekRange(t *testing.T) {
	var secs float64
	c := ControlProvider{Seek: func(v float64) { secs = v }}
	for params, want := range map[string]float64{
		`{"seconds":-1.5}`: -1.5, `{"seconds":1e12}`: 9223372036, `{"seconds":-1e12}`: -9223372036,
	} {
		if err := control(&c, "player.seek", json.RawMessage(params), nil); err != nil || secs != want {
			t.Errorf("%s: seek by %f, %v, want %f", params, secs, err, want)
		}
	}
}

func TestSetStreamFormat(t *testing.T) {
	var got StreamFormat
	c := ControlProvider{SetStreamFormat: func(f StreamFormat) { got = f }}
	if err := control(&c, "player.set_stream_format", json.RawMessage(`{"codec":"FLAC","sample_rate":48000,"bit_depth":24,"bitrate":1499}`), nil); err != nil {
		t.Fatal(err)
	}
	if got != (StreamFormat{Codec: "FLAC", SampleRate: 48000, BitDepth: 24, Bitrate: 1499}) {
		t.Errorf("format = %+v", got)
	}
	for _, bad := range []string{`{"sample_rate":-1}`, `{"bit_depth":65}`, `{"bitrate":100001}`, `{"codec":"a-very-long-codec-name"}`} {
		if err := control(&c, "player.set_stream_format", json.RawMessage(bad), nil); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if err := control(&c, "player.set_stream_format", json.RawMessage(`{}`), nil); err != nil || got != (StreamFormat{}) {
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
