package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/playlist"
)

// installLimitPlugin installs the test provider and returns its config
// directory. The tests share 1 manifest, so they compile the module once.
func installLimitPlugin(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	t.Setenv("HOME", dir)
	wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{
		ID: "library", Commands: []string{"host", "ping", "run"}, Extensions: []string{"metadata"}, Permissions: []string{"provider", "http", "library", "websocket", "credentials"}, Provider: &wasm.Provider{},
	})
	return dir
}

// limitManager runs the test provider with a server for its HTTP requests.
func limitManager(t *testing.T, serve http.HandlerFunc) (m *Manager, dir, url string) {
	t.Helper()
	srv := httptest.NewServer(serve)
	t.Cleanup(srv.Close)
	dir = installLimitPlugin(t)
	m, err := New(map[string]map[string]string{"": {"allowed_private_addresses": srv.Listener.Addr().String()}, "library": {"url": srv.URL}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	// The first call compiles the module.
	if _, err := m.EmitCommand(t.Context(), "library", "ping", nil); err != nil {
		t.Fatal(err)
	}
	return m, dir, srv.URL
}

// Each page of a list restarts the idle limit, so only a stop of the data or
// the total limit ends the load.
func TestRequestLimit(t *testing.T) {
	m, dir, url := limitManager(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stall" {
			<-r.Context().Done()
			return
		}
		time.Sleep(200 * time.Millisecond)
	})
	for _, tc := range []struct {
		name, path  string
		idle, total time.Duration
		want        string
	}{
		{"steady list", "/", 1500 * time.Millisecond, time.Minute, ""},
		{"no more data", "/stall", 200 * time.Millisecond, time.Minute, "no data for 200ms"},
		{"endless list", "/", time.Minute, 300 * time.Millisecond, "no result after 300ms"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := m.plugins[0].request(t.Context(), limit{idle: tc.idle, total: tc.total}, "provider.tracks", args{"id": "10 " + url + tc.path})
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			log, err := os.ReadFile(filepath.Join(dir, pluginLogName))
			if err != nil || !strings.Contains(string(log), "[library] error: provider.tracks: "+tc.want) {
				t.Fatalf("log = %q, %v, want %q", log, err, tc.want)
			}
		})
	}
}

// The compile of a provider takes seconds, and the compiler cannot stop. The
// user can quit during the compile.
func TestCloseDoesNotWaitForCompile(t *testing.T) {
	installLimitPlugin(t)
	m, err := New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := m.plugins[0]
	started, finish := make(chan struct{}), make(chan struct{})
	p.deferred = func() (*wasm.Instance, error) {
		close(started) // a second compile panics here
		<-finish
		return nil, errors.New("late")
	}
	result := make(chan error, 1)
	go func() {
		_, err := p.request(context.Background(), providerLimit, "provider.playlists", nil)
		result <- err
	}()
	<-started
	p.emit("track.change", nil)
	closed := make(chan struct{})
	go func() { m.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Error("Close waits for the compile")
	}
	close(finish)
	if err := <-result; err == nil {
		t.Error("the request has a result after Close")
	}
	if log, err := os.ReadFile(m.logger.path); err == nil {
		t.Errorf("log after a quit = %q", log)
	}
}

// A hook that computes until its limit keeps 1 CPU core busy, so the host stops
// it after 3 times. A hook that waits for a host call goes on.
func TestStopHookThatHangs(t *testing.T) {
	m, dir, _ := limitManager(t, http.NotFound)
	p := m.plugins[0]
	var shown []string
	m.SetUIProvider(UIProvider{ShowMessage: func(text string, _ time.Duration) { shown = append(shown, text) }})
	// ended runs a hook and reports whether the limit ended it.
	ended := func(method string, limit time.Duration) bool {
		t.Helper()
		done := make(chan bool, 1)
		if err := p.enqueue(func() {
			ctx, cancel := context.WithTimeout(m.ctx, limit)
			defer cancel()
			p.event(ctx, method, args{"seconds": 10})
			done <- ctx.Err() != nil
		}); err != nil {
			t.Fatal(err)
		}
		return <-done
	}
	for range maxHangs {
		if !ended("spin", 100*time.Millisecond) {
			t.Fatal("the hook stopped too early")
		}
	}
	if ended("spin", 3*time.Second) {
		t.Errorf("the hook runs after %d hangs", maxHangs)
	}
	if len(shown) != 1 || !strings.Contains(shown[0], "library") || !strings.Contains(shown[0], "spin") {
		t.Errorf("messages = %q, want 1 with the plugin and the hook", shown)
	}
	log, err := os.ReadFile(filepath.Join(dir, pluginLogName))
	if err != nil || strings.Count(string(log), "cliamp plugins reload library") != 1 {
		t.Errorf("log = %q, %v, want the step that starts the hook again", log, err)
	}
	for range maxHangs + 1 {
		// The command starts the instance again, so the hook only waits.
		if _, err := m.EmitCommand(t.Context(), "library", "ping", nil); err != nil {
			t.Errorf("command after a timeout: %v", err)
		}
		if !ended("sleep", 300*time.Millisecond) {
			t.Error("a hook that waits for the host stopped")
		}
	}
	if err := m.Reload(t.Context(), "library"); err != nil {
		t.Fatal(err)
	}
	if !ended("spin", 100*time.Millisecond) {
		t.Error("the hook does not run after a reload")
	}
}

// A guest that calls its own provider holds the only worker, so the request
// can never start. An error at once is better than the end of the limit.
func TestOwnProviderCall(t *testing.T) {
	m, _, _ := limitManager(t, http.NotFound)
	m.SetControlProvider(ControlProvider{Operation: func(ctx context.Context, _, _ string, _ json.RawMessage) (any, error) {
		job, cancel := context.WithCancel(ctx)
		defer cancel()
		return m.plugins[0].request(job, providerLimit, "provider.tracks", nil)
	}})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err := m.EmitCommand(ctx, "library", "host", []string{"library.provider.tracks", "{}"})
	if err == nil || !strings.Contains(err.Error(), "own provider") {
		t.Fatalf("error = %v, want the reason", err)
	}
}

// The first call of a provider compiles its module, which takes minutes on a
// slow computer. The limits of the call start after that.
func TestCompileIsOutsideTheLimits(t *testing.T) {
	// after waits for the jobs before it and returns the result of check.
	after := func(p *guest, check func() error) error {
		done := make(chan error, 1)
		if err := p.enqueue(func() { done <- check() }); err != nil {
			return err
		}
		return <-done
	}
	for _, tc := range []struct {
		name string
		call func(p *guest) error
	}{
		{"request", func(p *guest) error {
			_, err := p.request(context.Background(), providerLimit, "command.ping", nil)
			return err
		}},
		{"command", func(p *guest) error {
			_, err := p.request(context.Background(), commandLimit, "command.ping", nil)
			return err
		}},
		{"event", func(p *guest) error {
			p.emit("command.ping", nil)
			return after(p, func() error {
				if p.lastErr != "" {
					return errors.New(p.lastErr)
				}
				return nil
			})
		}},
		{"metadata", func(p *guest) error {
			track := playlist.Track{Path: "a.mp3"}
			p.manager.Enrich(track)
			return after(p, func() error {
				if title := p.manager.Enriched(track).Title; title != "Enriched" {
					return fmt.Errorf("title = %q, last error = %q", title, p.lastErr)
				}
				return nil
			})
		}},
		{"canceled request", func(p *guest) error {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if _, err := p.request(ctx, providerLimit, "command.ping", nil); !errors.Is(err, context.DeadlineExceeded) {
				return fmt.Errorf("error = %w, want the deadline of the caller", err)
			}
			return after(p, func() error {
				if p.instance == nil || !p.instance.Closed() {
					return errors.New("want a compiled module without a call")
				}
				return nil
			})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			installLimitPlugin(t)
			synctest.Test(t, func(t *testing.T) {
				m, err := New(nil, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer m.Close()
				p := m.plugins[0]
				compile := p.deferred
				p.deferred = func() (*wasm.Instance, error) {
					time.Sleep(time.Hour)
					return compile()
				}
				if err := tc.call(p); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

// A caller can leave while the guest swaps a token that the server accepts
// once. The guest must store the new token and keep its memory.
func TestCancelKeepsInstance(t *testing.T) {
	var held atomic.Value // the path that gets no answer before release
	var tokens atomic.Int32
	reached, release := make(chan string, 8), make(chan struct{}, 1)
	m, dir, url := limitManager(t, func(w http.ResponseWriter, r *http.Request) {
		reached <- r.URL.Path
		if r.URL.Path == held.Load() {
			select {
			case <-release:
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
				t.Errorf("%s continues after the cancel", r.URL.Path)
			}
		}
		if r.URL.Path == "/token" {
			fmt.Fprintf(w, "token-%d", tokens.Add(1))
		}
	})
	p := m.plugins[0]
	search := func(ctx context.Context) (string, error) {
		out, err := p.request(ctx, limit{idle: time.Minute, total: time.Minute, grace: time.Minute}, "provider.search", args{"query": url})
		if err != nil {
			return "", err
		}
		var tracks [1]struct{ Title string }
		err = json.Unmarshal(out, &tracks)
		return tracks[0].Title, err
	}
	for _, tc := range []struct {
		held   string
		answer bool // the server answers after the cancel
		token  string
	}{
		{"/token", true, "token-1"},
		{"/search", false, "token-2"},
	} {
		held.Store(tc.held)
		ctx, cancel := context.WithCancel(t.Context())
		result := make(chan error, 1)
		go func() { _, err := search(ctx); result <- err }()
		for path := range reached {
			if path == tc.held {
				break
			}
		}
		cancel()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatalf("%s: error = %v, want a cancel", tc.held, err)
		}
		if tc.answer {
			release <- struct{}{}
		}
		token, err := m.EmitCommand(t.Context(), "library", "host", []string{"credentials.get", `{"key":"token"}`})
		if err != nil || token != tc.token {
			t.Errorf("%s: token = %q, %v, want %q", tc.held, token, err, tc.token)
		}
		if len(reached) != 0 {
			t.Errorf("%s: the guest sent a request after the cancel: %s", tc.held, <-reached)
		}
	}
	held.Store("")
	if n, err := search(t.Context()); err != nil || n != "3" {
		t.Fatalf("search %q, %v, want 3 searches in 1 instance", n, err)
	}

	// A guest that does not return loses its instance.
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := p.request(ctx, limit{idle: time.Minute, total: time.Minute, grace: 50 * time.Millisecond}, "spin", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("endless call: %v", err)
	}
	if n, err := search(t.Context()); err != nil || n != "1" {
		t.Fatalf("search %q, %v, want 1 search in a new instance", n, err)
	}
	log, err := os.ReadFile(filepath.Join(dir, pluginLogName))
	if err != nil || !strings.Contains(string(log), "[library] error: spin: "+errAbandoned.Error()) {
		t.Fatalf("log = %q, %v", log, err)
	}
}

// The user can skip tracks faster than a server resolves them. The next track
// must not wait for the skipped ones, and their byte streams must close.
func TestSkipEndsTheResolve(t *testing.T) {
	reached, release := make(chan string, 8), make(chan struct{})
	m, _, url := limitManager(t, func(w http.ResponseWriter, r *http.Request) {
		reached <- r.Method
		// The host ends a GET with its caller. It waits for the end of a POST.
		ended := r.Context().Done()
		if r.Method == http.MethodPost {
			ended = release
		}
		select {
		case <-ended:
		case <-time.After(10 * time.Second):
			t.Errorf("the %s continues after the skip", r.Method)
		}
	})
	s := &Source{guest: m.plugins[0]}
	for _, op := range []string{"get", "post"} {
		ctx, skip := context.WithCancel(t.Context())
		skipped := make(chan error, 4)
		for range 4 {
			go func() {
				_, err := s.Resolve(ctx, s.prefix()+neturl.PathEscape(op+" "+url))
				skipped <- err
			}()
		}
		<-reached // 1 resolve runs, and the others wait for the worker
		skip()
		for range 4 {
			if err := <-skipped; !errors.Is(err, context.Canceled) {
				t.Fatalf("%s: skipped track: %v, want a cancel", op, err)
			}
		}
		if op == "post" {
			close(release) // the guest opens the stream after the skip
		}
		src, err := s.Resolve(t.Context(), s.prefix()+"finite")
		if err != nil {
			t.Fatalf("%s: next track: %v", op, err)
		}
		if len(reached) != 0 {
			t.Errorf("%s: a skipped track started after the skip", op)
		}
		if open, err := s.guest.request(t.Context(), providerLimit, "command.streams", nil); err != nil || string(open) != "1" {
			t.Errorf("%s: %s open streams, %v, want 1", op, open, err)
		}
		body, _, err := src.Open(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		body.Close()
	}
}

// The user can close the browser page of a sign-in. The provider must then ask
// for a sign-in again, and a new one must not wait for the old one.
func TestNewSignInEndsTheOldOne(t *testing.T) {
	opened, approve := make(chan struct{}, 2), make(chan struct{})
	m, _, _ := limitManager(t, func(w http.ResponseWriter, r *http.Request) {
		opened <- struct{}{}
		select {
		case <-approve:
		case <-r.Context().Done():
		}
	})
	p := features{Source: &Source{guest: m.plugins[0]}}
	wait := func(what string, c <-chan error) error {
		t.Helper()
		select {
		case err := <-c:
			return err
		case <-time.After(10 * time.Second):
			t.Fatalf("%s waits for the first sign-in", what)
			return nil
		}
	}
	run := func(call func() error) <-chan error {
		c := make(chan error, 1)
		go func() { c <- call() }()
		return c
	}
	lists := func() error { _, err := p.Playlists(); return err }

	first := run(p.Authenticate)
	<-opened
	if err := wait("the list", run(lists)); !errors.Is(err, playlist.ErrNeedsAuth) {
		t.Fatalf("list during a sign-in: %v, want %v", err, playlist.ErrNeedsAuth)
	}
	second := run(p.Authenticate)
	if err := wait("the second sign-in", first); !errors.Is(err, context.Canceled) {
		t.Fatalf("first sign-in: %v, want a cancel", err)
	}
	<-opened
	close(approve)
	if err := wait("the second sign-in", second); err != nil {
		t.Fatalf("second sign-in: %v", err)
	}
	if err := wait("the list", run(lists)); err != nil {
		t.Fatalf("list after the sign-in: %v", err)
	}
}

func TestHasData(t *testing.T) {
	for _, tc := range []struct {
		method string
		out    any
		want   bool
	}{
		{"http.request", args{"status": 200}, true},
		{"catalog.batch", args{"entries": 0}, true},
		{"library.provider.tracks", nil, true},
		{"telegram.read", []byte("data"), true},
		{"telegram.read", []byte{}, false},
		{"ipc.read", args{"data": []byte("data"), "eof": false}, true},
		{"ipc.read", args{"data": []byte{}, "eof": false}, false},
		{"sleep", true, false},
		{"log", true, false},
		{"store.get", "value", false},
	} {
		if got := hasData(tc.method, tc.out); got != tc.want {
			t.Errorf("%s with %v = %v, want %v", tc.method, tc.out, got, tc.want)
		}
	}
}
