package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui/model"
)

// Headless mode does not serve the theme and visualizer methods. A runtime
// with no plugins does not serve the plugin methods. A disabled method
// answers unavailable with the reason.
func TestIPCMethods(t *testing.T) {
	params := map[string]string{
		"theme.set":      `{"name":"Nord"}`,
		"visualizer.set": `{"name":"Bars"}`,
		"plugin.call":    `{"plugin":"p","command":"c"}`,
	}
	names := append(append([]string{"player.play", "queue.list", "provider.search"}, ipc.HeadlessUnavailable...), ipc.PluginMethods...)
	for _, tc := range []struct {
		name     string
		headless bool
		plugins  bool
		missing  []string
	}{
		{name: "TUI with plugins", plugins: true},
		{name: "TUI without plugins", missing: ipc.PluginMethods},
		{name: "headless with plugins", headless: true, plugins: true, missing: ipc.HeadlessUnavailable},
		{name: "headless without plugins", headless: true, missing: append(slices.Clone(ipc.HeadlessUnavailable), ipc.PluginMethods...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			methods := ipcMethods(tc.headless, tc.plugins)
			for _, name := range names {
				raw := json.RawMessage(params[name])
				if name == "provider.search" {
					raw = json.RawMessage(`{"provider":"local","query":"x"}`)
				}
				_, failure := methods.Check(name, raw)
				switch {
				case slices.Contains(tc.missing, name):
					if failure == nil || failure.Code != ipc.CodeUnavailable {
						t.Errorf("%s = %v, want unavailable", name, failure)
					} else if want := ipc.HeadlessReasonOf(name); slices.Contains(ipc.HeadlessUnavailable, name) && !strings.Contains(failure.Message, want) {
						t.Errorf("%s = %q, want the reason %q", name, failure.Message, want)
					}
				case failure != nil:
					t.Errorf("%s = %v, want it served", name, failure)
				}
			}
		})
	}
}

// newTestPlugins loads the trusted plugins in sources, keyed by name, from a
// new config directory. With no sources the manager has no plugins.
func newTestPlugins(t *testing.T, sources map[string][]string) *plugin.Manager {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	pluginDir := filepath.Join(dir, "plugins")
	for name, cmds := range sources {
		wasmtest.Install(t, pluginDir, wasm.Manifest{ID: name, Commands: cmds})
	}
	mgr, err := plugin.New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	return mgr
}

// newCall creates the job of one call, as the server does before it
// dispatches the call.
func newCall(t *testing.T, jobs *ipc.JobStore, method, params string) ipc.Call {
	t.Helper()
	var p ipc.Params
	if params != "" {
		if err := json.Unmarshal([]byte(params), &p); err != nil {
			t.Fatal(err)
		}
	}
	job, err := jobs.Create(context.Background(), method, true)
	if err != nil {
		t.Fatal(err)
	}
	return ipc.Call{Method: method, Params: p, Jobs: jobs, JobID: job.ID}
}

// A plugin call lists the plugin commands, reloads a plugin or runs a
// command. It fails with no plugin manager and when the command fails. A
// canceled job does not run.
func TestRunPluginCall(t *testing.T) {
	empty := newTestPlugins(t, nil)
	echo := newTestPlugins(t, map[string][]string{"echo": {"say"}})
	for _, tt := range []struct {
		name    string
		plugins *plugin.Manager
		method  string
		params  string
		cancel  bool
		want    ipc.JobState
		result  string
		code    string
	}{
		{name: "no plugin manager", method: "plugin.list", want: ipc.JobFailed, code: ipc.CodeUnavailable},
		{name: "no plugins", plugins: empty, method: "plugin.list", want: ipc.JobSucceeded, result: `{"items":[],"offset":0,"total":0}`},
		{name: "list", plugins: echo, method: "plugin.list", want: ipc.JobSucceeded, result: `{"items":[{"plugin":"echo","command":"say"}],"offset":0,"total":1}`},
		{name: "reload one", plugins: echo, method: "plugin.reload", params: `{"plugin":"echo"}`, want: ipc.JobSucceeded, result: `{}`},
		{name: "reload all", plugins: echo, method: "plugin.reload", want: ipc.JobSucceeded, result: `{}`},
		{name: "reload unknown", plugins: echo, method: "plugin.reload", params: `{"plugin":"nope"}`, want: ipc.JobFailed, code: ipc.CodeNotFound},
		{name: "call", plugins: echo, method: "plugin.call", params: `{"plugin":"echo","command":"say","args":["hi"]}`, want: ipc.JobSucceeded, result: `{"output":"said hi"}`},
		{name: "unknown command", plugins: echo, method: "plugin.call", params: `{"plugin":"echo","command":"shout"}`, want: ipc.JobFailed, code: ipc.CodeNotFound},
		{name: "call without plugins", plugins: empty, method: "plugin.call", params: `{"plugin":"echo","command":"say"}`, want: ipc.JobFailed, code: ipc.CodeNotFound},
		{name: "canceled", plugins: echo, method: "plugin.list", cancel: true, want: ipc.JobCanceled, code: ipc.CodeCanceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			jobs := ipc.NewJobStore()
			call := newCall(t, jobs, tt.method, tt.params)
			if tt.cancel {
				if err := jobs.Cancel(call.JobID); err != nil {
					t.Fatal(err)
				}
			}
			runPluginCall(call, tt.plugins)

			got, ok := jobs.Get(call.JobID)
			if !ok {
				t.Fatal("the job is gone")
			}
			if got.State != tt.want {
				t.Fatalf("state = %s, want %s (error %+v)", got.State, tt.want, got.Error)
			}
			if tt.code != "" {
				if got.Error == nil || got.Error.Code != tt.code {
					t.Fatalf("error = %+v, want code %s", got.Error, tt.code)
				}
				return
			}
			var gotResult, wantResult any
			if err := json.Unmarshal(got.Result, &gotResult); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tt.result), &wantResult); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(gotResult, wantResult) {
				t.Fatalf("result = %s, want %s", got.Result, tt.result)
			}
		})
	}
}

// A job that is canceled while its plugin command runs stops the command,
// so the command does not keep the plugin lock.
func TestRunPluginCallCancelStopsCommand(t *testing.T) {
	plugins := newTestPlugins(t, map[string][]string{"spin": {"run", "ping"}})
	jobs := ipc.NewJobStore()
	call := newCall(t, jobs, "plugin.call", `{"plugin":"spin","command":"run"}`)
	done := make(chan struct{})
	go func() {
		runPluginCall(call, plugins)
		close(done)
	}()
	for deadline := time.Now().Add(time.Second); ; time.Sleep(time.Millisecond) {
		if got, _ := jobs.Get(call.JobID); got.State == ipc.JobRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the job did not start")
		}
	}
	if err := jobs.Cancel(call.JobID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("runPluginCall did not return after the cancel")
	}
	if got, _ := jobs.Get(call.JobID); got.State != ipc.JobCanceled {
		t.Fatalf("state = %s, want %s", got.State, ipc.JobCanceled)
	}
	// The command stopped, so the next command of the plugin runs at once.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if out, err := plugins.EmitCommand(ctx, "spin", "ping", nil); err != nil || out != "pong" {
		t.Fatalf("EmitCommand(ping) = %q, %v, want pong", out, err)
	}
}

// The dispatcher sends each call to the Model, except the plugin methods,
// which run against the plugin manager. A full queue refuses the call.
func TestIPCDispatcher(t *testing.T) {
	for _, tt := range []struct {
		name    string
		method  string
		full    bool
		toModel bool
		failure string
	}{
		{name: "Model call", method: "player.next", toModel: true},
		{name: "plugin call", method: "plugin.list", failure: ipc.CodeUnavailable},
		{name: "full queue", method: "player.next", full: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			jobs := ipc.NewJobStore()
			sent := make(chan model.IPCCallMsg, 1)
			trySend := func(msg tea.Msg) bool {
				if tt.full {
					return false
				}
				if call, ok := msg.(model.IPCCallMsg); ok {
					sent <- call
				}
				return true
			}
			call := newCall(t, jobs, tt.method, "")
			failure := newIPCDispatcher(trySend, nil).Dispatch(call)
			if tt.full {
				if failure == nil || failure.Code != ipc.CodeUnavailable || !strings.Contains(failure.Message, "busy") {
					t.Fatalf("error = %+v, want unavailable: busy", failure)
				}
				return
			}
			if failure != nil {
				t.Fatalf("error = %+v", failure)
			}
			if tt.toModel {
				select {
				case got := <-sent:
					if got.Call.Jobs != jobs || got.Call.JobID != call.JobID || got.Call.Method != tt.method {
						t.Fatalf("the Model got %+v, want job %s", got.Call, call.JobID)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("the Model got no call")
				}
				return
			}
			select {
			case event := <-jobs.Events():
				if event.Job.ID != call.JobID || event.Job.Error == nil || event.Job.Error.Code != tt.failure {
					t.Fatalf("job event = %+v, want job %s to fail with %s", event, call.JobID, tt.failure)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the plugin call did not finish")
			}
			select {
			case got := <-sent:
				t.Fatalf("the Model got the plugin call %+v", got)
			default:
			}
		})
	}
}

// Each async job that ends reaches the subscribers of the job topic until
// the server shuts down. An event with a large result leaves the result out
// and keeps it in the store.
func TestPublishJobEvents(t *testing.T) {
	broker := ipc.NewBroker()
	t.Cleanup(broker.Close)
	subscription, err := broker.Subscribe([]string{ipc.TopicJob})
	if err != nil {
		t.Fatal(err)
	}
	defer subscription.Close()
	jobs := ipc.NewJobStore()
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		publishJobEvents(done, jobs, broker)
		close(stopped)
	}()

	finish := func(method string, result json.RawMessage) ipc.Job {
		job, err := jobs.Create(context.Background(), method, true)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := jobs.Start(job.ID); err != nil {
			t.Fatal(err)
		}
		if err := jobs.Succeed(job.ID, result); err != nil {
			t.Fatal(err)
		}
		return job
	}
	next := func() ipc.JobEvent {
		t.Helper()
		select {
		case event := <-subscription.Events():
			if event.Event != ipc.TopicJob {
				t.Fatalf("event topic = %s, want %s", event.Event, ipc.TopicJob)
			}
			var got ipc.JobEvent
			if err := json.Unmarshal(event.Data, &got); err != nil {
				t.Fatal(err)
			}
			return got
		case <-time.After(5 * time.Second):
			t.Fatal("no job event")
		}
		return ipc.JobEvent{}
	}

	job := finish("player.next", json.RawMessage(`{}`))
	if got := next(); got.Job.ID != job.ID || got.Job.State != ipc.JobSucceeded || got.Truncated {
		t.Fatalf("event = %+v, want job %s succeeded", got, job.ID)
	}

	result := json.RawMessage(`{"title":"` + strings.Repeat("a", 70<<10) + `"}`)
	large := finish("provider.tracks", result)
	if got := next(); !got.Truncated || got.Job.ID != large.ID || got.Job.State != ipc.JobSucceeded || got.Job.Result != nil {
		t.Fatalf("event = %+v, want a truncated event of job %s", got, large.ID)
	}
	if full, ok := jobs.Get(large.ID); !ok || string(full.Result) != string(result) {
		t.Fatal("the truncated event changed the stored job")
	}

	close(done)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the publisher did not stop with the server")
	}
}

// captureStderr returns what fn writes to os.Stderr.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	stderr := os.Stderr
	os.Stderr = f
	fn()
	os.Stderr = stderr
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// When another instance holds the socket, headless mode cannot start, so
// startIPC returns an error. The TUI prints the error, shows it in the footer,
// logs it and runs without the socket. The message has one ipc: prefix.
func TestStartIPCWithTheSocketInUse(t *testing.T) {
	for _, tt := range []struct {
		name     string
		headless bool
	}{
		{name: "headless", headless: true},
		{name: "TUI"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			startFakeModel(t, true, nil)
			logPath := filepath.Join(t.TempDir(), "cliamp.log")
			closeLog, err := applog.Init(logPath, applog.LevelInfo)
			if err != nil {
				t.Fatal(err)
			}
			defer closeLog()
			applog.Drain()
			var stop func()
			printed := captureStderr(t, func() {
				stop, err = startIPC(func(tea.Msg) {}, ipc.NewBroker(), nil, ipcMethods(tt.headless, false), tt.headless)
			})
			message := printed
			if tt.headless {
				if err == nil || stop != nil {
					t.Fatalf("startIPC = %v, want an error", err)
				}
				message = err.Error()
			} else if err != nil || stop == nil {
				t.Fatalf("startIPC error = %v, want the TUI to run on", err)
			}
			if !strings.Contains(message, "cliamp is already running") {
				t.Fatalf("message = %q, want the running instance", message)
			}
			if !strings.HasPrefix(message, "ipc: ") || strings.Count(message, "ipc:") != 1 {
				t.Fatalf("message = %q, want one ipc: prefix", message)
			}
			if tt.headless && printed != "" {
				t.Fatalf("stderr = %q, want nothing", printed)
			}
			logged, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			if !tt.headless && !strings.Contains(string(logged), strings.TrimSpace(message)) {
				t.Fatalf("cliamp.log = %q, want %q", logged, message)
			}
			footer := ""
			for _, entry := range applog.Drain() {
				footer += entry.Text
			}
			if shown := strings.Contains(footer, strings.TrimSpace(message)); shown == tt.headless {
				t.Fatalf("footer = %q, want the reason only in the TUI", footer)
			}
		})
	}
}

// startIPC serves the calls through send with the methods of the mode, and
// capabilities names the mode. stop removes the socket.
func TestStartIPCServesTheModel(t *testing.T) {
	for _, tt := range []struct {
		name     string
		headless bool
		mode     string
	}{
		{name: "headless", headless: true, mode: "headless"},
		{name: "TUI", mode: "tui"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := startFakeModel(t, tt.headless, nil)
			fake.state.Player.State = "paused"
			socket := ipc.DefaultSocketPath()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			client, err := ipc.Dial(ctx, socket)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()

			var state ipc.State
			if err := client.Call(ctx, "state.get", nil, &state); err != nil || state.Player.State != "paused" {
				t.Fatalf("state.get = %+v, %v, want the state of the Model", state, err)
			}
			var caps ipc.Capabilities
			if err := client.Call(ctx, "capabilities", nil, &caps); err != nil || caps.Mode != tt.mode {
				t.Fatalf("capabilities = %+v, %v, want mode %s", caps, err, tt.mode)
			}
			err = client.Call(ctx, "theme.set", map[string]any{"name": "Nord"}, nil)
			var failure *ipc.Error
			if tt.headless {
				if !errors.As(err, &failure) || failure.Code != ipc.CodeUnavailable {
					t.Fatalf("theme.set = %v, want unavailable", err)
				}
			} else if err != nil {
				t.Fatalf("theme.set in the TUI: %v", err)
			}

			fake.stop()
			if _, err := os.Stat(socket); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("socket after stop: %v, want it removed", err)
			}
		})
	}
}

// A headless cliamp fails cliamp theme <name> and cliamp vis <name|next>.
// The list forms still work from the files and the built-in modes, as
// headless.md says.
func TestHeadlessAppearanceCommands(t *testing.T) {
	startFakeModel(t, true, nil)
	for _, tt := range []struct {
		args    []string
		wantErr bool
		want    string // a line of the output
	}{
		{args: []string{"theme", "list"}, want: "  " + theme.DefaultName},
		{args: []string{"theme", "Nord"}, wantErr: true},
		{args: []string{"vis", "list"}, want: "  Bars"},
		{args: []string{"vis", "Bars"}, wantErr: true},
		{args: []string{"vis", "next"}, wantErr: true},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			stdout, _, err := runCLI(t, tt.args...)
			switch {
			case tt.wantErr && (err == nil || !strings.Contains(err.Error(), "headless mode has no theme or visualizer")):
				t.Fatalf("error = %v, want the reason of headless mode", err)
			case !tt.wantErr && err != nil:
				t.Fatal(err)
			}
			if tt.want != "" && !slices.Contains(strings.Split(stdout, "\n"), tt.want) {
				t.Errorf("output = %q, want the line %q", stdout, tt.want)
			}
		})
	}
}

// Headless mode has no screen, so it keeps the default visualizer that
// spectrum.get uses. The TUI applies the configured visualizer.
func TestConfigureModel(t *testing.T) {
	for _, tt := range []struct {
		name     string
		headless bool
		want     string
	}{
		{name: "headless", headless: true, want: "Bars"},
		{name: "TUI", want: "Wave"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := model.New(&player.Player{}, playlist.New(), nil, "cliamp", nil, nil, nil, nil, nil, config.SaveFunc{})
			configureModel(&m, config.Config{Visualizer: "Wave"}, tt.headless)
			if got := m.VisualizerName(); got != tt.want {
				t.Fatalf("visualizer = %q, want %q", got, tt.want)
			}
		})
	}
}

// An unknown playlist ends the start before the audio device opens. The error
// names the playlist once.
func TestHeadlessUnknownPlaylist(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, name := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(name, filepath.Join(home, name))
	}
	t.Setenv("CLIAMP_CONFIG_DIR", socketDir(t))
	name := "Nope"
	err := run(config.Overrides{Playlist: &name}, nil, true)
	if want := `--playlist: playlist "Nope" not found`; err == nil || err.Error() != want {
		t.Fatalf("run error = %v, want %s", err, want)
	}
}

// A second headless instance stops before it builds the providers, opens
// the audio device or loads the plugins. The app.quit hook of a plugin
// would otherwise change the files of the running instance.
func TestHeadlessSecondInstance(t *testing.T) {
	startFakeModel(t, true, nil)
	dir := os.Getenv("CLIAMP_CONFIG_DIR")
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, name := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(name, filepath.Join(home, name))
	}
	// Keep a regression off the session bus and the sound card.
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(home, "bus"))
	if err := os.WriteFile(filepath.Join(home, ".asoundrc"), []byte("pcm.!default { type null }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	marker := filepath.Join(t.TempDir(), "loaded")
	pluginDir := filepath.Join(dir, "plugins")
	wasmtest.Install(t, pluginDir, wasm.Manifest{ID: "marker", Events: []string{"app.quit"}, Permissions: []string{"fs"}})
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), fmt.Appendf(nil, "[plugins.marker]\npath = %q\n", marker), 0600); err != nil {
		t.Fatal(err)
	}
	err := run(config.Overrides{}, nil, true)
	if err == nil || !strings.Contains(err.Error(), "cliamp is already running") || !strings.Contains(err.Error(), ipc.DefaultSocketPath()) {
		t.Fatalf("run error = %v, want the running instance and its socket", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("plugin marker: %v, want no plugin loaded", err)
	}
	log, err := os.ReadFile(filepath.Join(dir, "cliamp.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(log), "provider registered") {
		t.Fatalf("cliamp.log = %q, want no provider built", log)
	}
}

// A start from cron or a hotkey shows no error, so cliamp.log names the reason
// too.
func TestFailedStartIsLogged(t *testing.T) {
	for _, tt := range []struct {
		name   string
		args   []string
		config bool // config.toml does not load
		want   string
	}{
		{name: "playlist", args: []string{"--daemon", "--playlist", "Nope"}, want: "Nope"},
		{name: "file", args: []string{"--daemon", "/no/such/file.mp3"}, want: "/no/such/file.mp3"},
		{name: "config", args: []string{"--daemon"}, config: true, want: "config.toml"},
		{name: "terminal", want: "stdout is not a terminal"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolateProviderEnv(t)
			dir := socketDir(t)
			t.Setenv("CLIAMP_CONFIG_DIR", dir)
			if tt.config {
				if err := os.Mkdir(filepath.Join(dir, "config.toml"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			_, _, err := runCLI(t, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
			log, err := os.ReadFile(filepath.Join(dir, "cliamp.log"))
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(log)), "\n")
			if last := lines[len(lines)-1]; !strings.Contains(last, "level=ERROR") || !strings.Contains(last, tt.want) {
				t.Errorf("the last line of cliamp.log = %q, want an error with %q", last, tt.want)
			}
		})
	}
}

// A client can send calls back to back without a wait for each result.
// The dispatcher takes each call while the event loop is busy, and the
// Model gets the calls in the order that they came in.
func TestIPCCallsReachTheModelInOrder(t *testing.T) {
	const n = 50
	sink := newBlockingSend(n)
	queue, stop := newOrderedTrySender(sink.send)
	defer stop()
	dispatcher := newIPCDispatcher(queue, nil)
	jobs := ipc.NewJobStore()

	ids := make([]string, n)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range n {
			call := newCall(t, jobs, "queue.move", "")
			if failure := dispatcher.Dispatch(call); failure != nil {
				t.Errorf("call %d = %+v", i, failure)
				return
			}
			ids[i] = call.JobID
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("a call waited for the event loop")
	}

	close(sink.release)
	for i := range n {
		select {
		case msg := <-sink.got:
			if call := msg.(model.IPCCallMsg).Call; call.JobID != ids[i] {
				t.Fatalf("message %d is job %s, want %s", i, call.JobID, ids[i])
			}
		case <-time.After(time.Second):
			t.Fatalf("message %d did not arrive", i)
		}
	}
}

// The CLI checks a value against the schema of the method before it looks
// for a running cliamp.
func TestEQCommandRejectsNegativeBand(t *testing.T) {
	_, _, err := runCLI(t, "eq", "--band", "-1", "4")
	if err == nil || exitCode(err) != exitUsage || !strings.Contains(err.Error(), `parameter "band" must be from 0 to 9`) {
		t.Fatalf("cliamp eq --band -1 4 error = %v (exit %d), want a usage error for the band", err, exitCode(err))
	}
}
