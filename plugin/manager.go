// Package plugin hosts isolated cliamp WebAssembly extensions.
package plugin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/internal/kittyimg"
	"github.com/bjarneo/cliamp/internal/pluginservice"
	"github.com/bjarneo/cliamp/internal/plugintrust"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/resolve"
	"github.com/tetratelabs/wazero"
)

const (
	hookTimeout = 5 * time.Second
	// maxHangs is how many times in sequence a hook can compute until
	// hookTimeout before the host stops it.
	maxHangs = 3
)

// limit bounds a guest call. Each host call that brings data restarts idle, so
// a long list can load. total bounds the whole call. grace is the time to
// return after the caller leaves.
type limit struct{ idle, total, grace time.Duration }

var (
	// The limits of the guests are shorter, such as 1 minute for a flood wait
	// of Telegram and 15 minutes for a large library. A guest can then return
	// its own error.
	providerLimit = limit{idle: 90 * time.Second, total: 20 * time.Minute, grace: 10 * time.Second}
	// commandLimit bounds commands and sign-ins. A cancel is there to stop
	// them, so the guest only gets the time to return from its last wait.
	commandLimit = limit{idle: 5 * time.Minute, total: 5 * time.Minute, grace: 250 * time.Millisecond}
)

var (
	errClosed    = errors.New("plugin is closed")
	errOwnCall   = errors.New("a plugin cannot call its own provider")
	errAbandoned = errors.New("no return after the cancel. The next call starts a new instance")
	errHangs     = errors.New("stopped until a reload")
)

// workerKey marks the context of a library or ipc call with the guest whose
// worker waits for it.
type workerKey struct{}

type Manager struct {
	plugins      []*guest
	unloaded     map[string]error // the installed plugins that New did not start
	reserved     map[string]bool
	publisher    EventPublisher
	logger       *pluginLogger
	state        atomic.Pointer[StateProvider]
	control      atomic.Pointer[ControlProvider]
	ui           atomic.Pointer[UIProvider]
	layout       LayoutProvider
	ctx          context.Context
	cancel       context.CancelFunc
	requests     context.Context
	stopRequests context.CancelFunc
	mu           sync.RWMutex
	closing      bool
	closeOnce    sync.Once
	workers      sync.WaitGroup
	settings     map[string]map[string]string
	audio        atomic.Pointer[audioFrame]
	wantAudio    atomic.Bool
	cacheOnce    sync.Once
	cache        wazero.CompilationCache
}

// A single worker owns all access to instance memory, timers and resources.
type guest struct {
	wasm.Manifest
	manager   *Manager
	instance  *wasm.Instance
	deferred  func() (*wasm.Instance, error)
	service   *pluginservice.Service
	caller    context.Context // ends when the caller of the running request leaves
	progress  func()          // restarts the idle limit of the running request
	hangs     map[string]int  // the hangs in sequence of each hook
	config    map[string]string
	queue     chan func()
	output    chan func() // the events of its programs, nil without the exec permission
	dropping  atomic.Bool
	lastErr   string
	keys      map[string]string // protected by manager.mu
	retained  map[string]bool
	timers    map[string]context.CancelFunc
	images    map[int]bool
	frame     atomic.Pointer[frame]
	rendering atomic.Bool
	restarted time.Time // when a frame started the instance again
	needsInit bool      // the instance is new and did not get vis.init
	enriched  atomic.Pointer[Track]
	signIn    atomic.Pointer[context.CancelFunc] // ends the browser sign-in that runs
}

type PluginFile struct{ Name, Path string }

func Discover(dir string) ([]PluginFile, error) {
	entries, err := fileutil.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []PluginFile
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".wasm")
		if !ok || !wasm.ID.MatchString(name) || !e.Type().IsRegular() {
			continue
		}
		out = append(out, PluginFile{name, filepath.Join(dir, e.Name())})
	}
	return out, nil
}

// compilationCache shares compiled code between the modules of this manager
// and persists it under the config directory, so a restart does not compile
// the same Wasm files again. Each instance keeps its own runtime and memory.
func (m *Manager) compilationCache() wazero.CompilationCache {
	m.cacheOnce.Do(func() {
		if dir, err := appdir.PluginDir(); err == nil {
			cacheDir := filepath.Join(filepath.Dir(dir), "wasm-cache")
			if c, err := wazero.NewCompilationCacheWithDir(cacheDir); err == nil {
				m.cache = c
				return
			}
		}
		m.cache = wazero.NewCompilationCache()
	})
	return m.cache
}

func New(cfg map[string]map[string]string, publisher EventPublisher, reserved map[string]bool) (*Manager, error) {
	ctx, cancel := context.WithCancel(context.Background())
	requests, stop := context.WithCancel(ctx)
	m := &Manager{ctx: ctx, cancel: cancel, requests: requests, stopRequests: stop, publisher: publisher, reserved: reserved, settings: cfg, unloaded: map[string]error{}}
	dir, err := appdir.PluginDir()
	if err != nil {
		return m, err
	}
	m.logger = newPluginLogger(filepath.Join(filepath.Dir(dir), pluginLogName))
	files, err := Discover(dir)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	trust, err := plugintrust.Load(dir)
	if err != nil {
		m.logger.log("cliamp", "error", "%v", err)
		err = fmt.Errorf("all plugins are untrusted: %w", err)
		for _, f := range files {
			m.unloaded[f.Name] = err
		}
		return m, err
	}
	disabled := map[string]bool{}
	for id := range strings.SplitSeq(cfg[""]["disabled"], ",") {
		disabled[strings.TrimSpace(id)] = true
	}
	var errs []error
	for i, f := range files {
		if disabled[f.Name] || cfg[f.Name]["enabled"] == "false" {
			m.unloaded[f.Name] = errDisabled
			continue
		}
		if len(m.plugins) >= 64 {
			err := errors.New("at most 64 plugins can run")
			for _, f := range files[i:] {
				m.unloaded[f.Name] = err
			}
			errs = append(errs, err)
			break
		}
		if err := m.load(f, trust, cfg); err != nil {
			m.unloaded[f.Name] = err
			m.logger.log(f.Name, "error", "%v", err)
			errs = append(errs, fmt.Errorf("%s: %w", f.Name, err))
		}
	}
	return m, errors.Join(errs...)
}

func approvedBytes(f PluginFile, trust plugintrust.Manifest) ([]byte, error) {
	data, err := pluginservice.ReadRegular(f.Path, wasm.MaxFile)
	if err != nil {
		return nil, err
	}
	if err = plugintrust.VerifyBytes(trust, f.Name, data); err != nil {
		return nil, fmt.Errorf("%w. Run `cliamp plugins trust %s`", err, f.Name)
	}
	return data, nil
}

func approved(cache wazero.CompilationCache, f PluginFile, trust plugintrust.Manifest) (*wasm.Instance, error) {
	data, err := approvedBytes(f, trust)
	if err != nil {
		return nil, err
	}
	return compileApproved(cache, data, f, trust)
}

func compileApproved(cache wazero.CompilationCache, data []byte, f PluginFile, trust plugintrust.Manifest) (*wasm.Instance, error) {
	i, err := wasm.Compile(data, cache, f.Name)
	if err != nil {
		return nil, err
	}
	if i.ID != f.Name || !slices.Equal(trust.Permissions[f.Name], i.Permissions) {
		i.Close()
		return nil, errors.New("plugin ID or approved permissions do not match")
	}
	return i, nil
}

func (m *Manager) load(f PluginFile, trust plugintrust.Manifest, cfg map[string]map[string]string) error {
	data, err := approvedBytes(f, trust)
	if err != nil {
		return err
	}
	i, lazy := wasm.ProviderManifest(data)
	var instance *wasm.Instance
	if lazy {
		if i.ID != f.Name || !slices.Equal(trust.Permissions[f.Name], i.Permissions) {
			return errors.New("plugin ID or approved permissions do not match")
		}
	} else {
		instance, err = compileApproved(m.compilationCache(), data, f, trust)
		if err != nil {
			return err
		}
		i = instance.Manifest
	}
	for _, other := range m.plugins {
		if strings.EqualFold(other.Name, i.Name) {
			if instance != nil {
				instance.Close()
			}
			return fmt.Errorf("duplicate plugin name %q", i.Name)
		}
	}
	p := &guest{Manifest: i, manager: m, instance: instance, config: cfg[i.ID], queue: make(chan func(), eventQueueSize), keys: maps.Clone(i.Keys), retained: make(map[string]bool), timers: make(map[string]context.CancelFunc), images: make(map[int]bool), hangs: make(map[string]int), needsInit: true}
	if p.keys == nil {
		p.keys = map[string]string{}
	}
	if slices.Contains(i.Permissions, "exec") {
		p.output = make(chan func(), outputQueueSize)
	}
	for key := range p.keys {
		if m.reserved[key] {
			delete(p.keys, key)
			m.logger.log(i.ID, "warn", "reserved key %q", key)
		}
	}
	if lazy {
		// An update or a fresh approval can change the file and its digest
		// before the first use. Read both again.
		p.deferred = func() (*wasm.Instance, error) {
			trust, err := plugintrust.Load(filepath.Dir(f.Path))
			if err != nil {
				return nil, err
			}
			return approved(p.manager.compilationCache(), f, trust)
		}
	} else if err = instance.Start(m.ctx, p.host); err != nil {
		instance.Close()
		return err
	}
	p.startService()
	if i.Provider != nil && slices.Contains(i.Permissions, "catalog") && p.config["cookies_from"] != "" {
		for _, domain := range map[string][]string{"ytmusic": {"youtube.com", "youtu.be", "music.youtube.com"}, "soundcloud": {"soundcloud.com"}, "mixcloud": {"mixcloud.com"}, "netease": {"music.163.com"}}[i.ID] {
			resolve.SetYTDLCookiesForHost(domain, p.config["cookies_from"])
		}
	}
	m.plugins = append(m.plugins, p)
	m.workers.Go(p.run)
	return nil
}

// startService gives the guest a new service. It drops the events that still wait
// from the service before, because the new one gives the same IDs again.
func (p *guest) startService() {
	var s *pluginservice.Service
	s = pluginservice.New(p.ID, p.manager.settings, func(ctx context.Context, method string, data any) {
		p.serviceEvent(ctx, method, func() {
			if p.service == s {
				p.event(p.manager.ctx, method, data)
			}
		})
	}, p.Permissions)
	p.service = s
}

func (p *guest) run() {
	for open := true; open && p.manager.ctx.Err() == nil; {
		var job func()
		select {
		case job, open = <-p.queue:
		case job = <-p.output:
		}
		if job != nil {
			job()
		}
	}
	if p.instance != nil && slices.Contains(p.Events, EventAppQuit) {
		p.event(context.Background(), EventAppQuit, struct{}{})
	}
	p.release()
}

func (p *guest) release() {
	for _, stop := range p.timers {
		stop()
	}
	p.service.Close()
	for id := range p.images {
		kittyimg.Clear(id)
	}
	if p.instance != nil {
		p.instance.Close()
	}
	if pub := p.manager.publisher; pub != nil {
		pub.ClearPrefix("plugin." + p.ID + ".")
	}
}

// Reload swaps code on the owner's worker. The UI and player retain the same
// immutable registrations. A failed validation leaves the active module intact.
// ErrNotFound marks the error of a plugin or a plugin command that does not
// exist.
var ErrNotFound = errors.New("not found")

func (m *Manager) Reload(ctx context.Context, id string) error {
	dir, err := appdir.PluginDir()
	if err != nil {
		return err
	}
	trust, err := plugintrust.Load(dir)
	if err != nil {
		return err
	}
	found := false
	var failures []error
	for _, p := range m.plugins {
		if id != "" && p.ID != id {
			continue
		}
		found = true
		err := p.reload(ctx, PluginFile{p.ID, filepath.Join(dir, p.ID+".wasm")}, trust)
		if err != nil {
			failures = append(failures, fmt.Errorf("reload %s: %w", p.ID, err))
		}
	}
	if id != "" && !found {
		return fmt.Errorf("plugin %q is not running: %w", id, ErrNotFound)
	}
	return errors.Join(failures...)
}

func (p *guest) reload(ctx context.Context, f PluginFile, trust plugintrust.Manifest) error {
	i, err := approved(p.manager.compilationCache(), f, trust)
	if err != nil {
		return err
	}
	if err := p.accepts(i); err != nil {
		i.Close()
		return err
	}
	if err := i.Start(ctx, p.host); err != nil {
		i.Close()
		return err
	}
	done := make(chan struct{})
	var state reloadState
	err = p.enqueue(func() {
		defer close(done)
		if !state.commit(ctx) {
			i.Close()
			return
		}
		p.release()
		clear(p.timers)
		clear(p.images)
		clear(p.retained)
		clear(p.hangs)
		p.frame.Store(nil)
		p.enriched.Store(nil)
		p.lastErr = ""
		p.instance = i
		p.needsInit = true
		p.deferred = nil
		p.startService()
		if slices.Contains(p.Events, EventAppStart) {
			p.event(p.manager.ctx, EventAppStart, struct{}{})
		}
	})
	if err != nil {
		i.Close()
		return err
	}
	select {
	case <-done:
		if state.wasCommitted() {
			return nil
		}
		return ctx.Err()
	case <-ctx.Done():
		// Decide the outcome under the worker's commit lock so a caller
		// timeout either cancels before cutover or reports a committed reload.
		if state.cancel() {
			return nil
		}
		return ctx.Err()
	case <-p.manager.requests.Done():
		if state.cancel() {
			return nil
		}
		return errClosed
	}
}

// accepts returns an error when i registers something else than the running
// plugin, because the UI and the player keep the registrations of the start.
func (p *guest) accepts(i *wasm.Instance) error {
	md := i.Manifest
	md.Version, md.Description = p.Version, p.Description
	if !reflect.DeepEqual(md, p.Manifest) {
		return errors.New("registrations changed. Restart cliamp")
	}
	return nil
}

// reloadState makes the reload cutover decision atomic with respect to a
// caller timeout. Once commit runs, the caller reports success even if its
// context expired during or after the cutover.
type reloadState struct {
	mu        sync.Mutex
	committed bool
	canceled  bool
}

func (s *reloadState) commit(ctx context.Context) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.canceled || ctx.Err() != nil {
		return false
	}
	s.committed = true
	return true
}

func (s *reloadState) cancel() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.committed {
		return true
	}
	s.canceled = true
	return false
}

func (s *reloadState) wasCommitted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.committed
}

func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.closeOnce.Do(func() {
		m.mu.Lock()
		m.closing = true
		m.stopRequests()
		for _, p := range m.plugins {
			close(p.queue)
		}
		m.mu.Unlock()
		timer := time.AfterFunc(2*time.Second, m.cancel)
		m.workers.Wait()
		timer.Stop()
		m.cancel()
		m.logger.close()
	})
}

func (p *guest) enqueue(job func()) error {
	m := p.manager
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closing {
		return errClosed
	}
	select {
	case p.queue <- job:
		p.dropping.Store(false)
		return nil
	default:
		if !p.dropping.Swap(true) {
			m.logger.log(p.ID, "warn", "event queue full")
		}
		return errors.New("plugin queue full")
	}
}

// compile compiles the module of a provider before its first call. That takes
// minutes on a slow computer, so do it before the limit of a call starts. The
// compiler cannot stop, so Close leaves it behind.
func (p *guest) compile() error {
	load, quit := p.deferred, p.manager.requests
	if load == nil {
		return nil
	}
	if quit.Err() != nil {
		return errClosed
	}
	var i *wasm.Instance
	var err error
	done := make(chan struct{})
	go func() {
		i, err = load()
		select {
		case done <- struct{}{}:
		case <-quit.Done():
			if err == nil {
				i.Close()
			}
		}
	}()
	select {
	case <-done:
	case <-quit.Done():
		return errClosed
	}
	if err != nil {
		return err
	}
	if err := p.accepts(i); err != nil {
		i.Close()
		return err
	}
	p.instance = i
	p.deferred = nil
	return nil
}

// invoke calls the guest. The caller runs compile first.
func (p *guest) invoke(ctx context.Context, method string, data any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// wazero closes the module on deadline expiry. Release connection-scoped
	// resources immediately, then restore the reactor on the next call without
	// replaying the interrupted operation.
	if p.instance.Closed() {
		p.releaseConnections()
		if err := p.instance.Start(ctx, p.host); err != nil {
			return nil, err
		}
		p.needsInit = true
	}
	if method == "vis.init" {
		p.needsInit = false
	}
	out, err := p.instance.Invoke(ctx, method, data)
	p.releaseConnections()
	return out, err
}

// releaseConnections closes the connections of an instance that a deadline
// ended, even if the guest is never invoked again.
func (p *guest) releaseConnections() {
	if p.instance != nil && p.instance.Closed() && p.service != nil {
		p.service.ReleaseConnections()
	}
}

func (p *guest) report(method string, err error) {
	if err == nil {
		p.lastErr = ""
		return
	}
	if err == errClosed {
		return // cliamp quits
	}
	msg := method + ": " + err.Error()
	if p.lastErr != msg {
		p.manager.logger.log(p.ID, "error", "%s", msg)
		p.lastErr = msg
	}
}

func (p *guest) event(parent context.Context, method string, data any) {
	if err := p.compile(); err != nil {
		p.report(method, err)
		return
	}
	if _, err := p.hook(parent, method, data); err != errHangs {
		p.report(method, err)
	}
}

// hook runs a short call of the guest. A hook that hangs each time keeps 1 CPU
// core busy, so the host stops that hook after maxHangs. A hook that waits for
// a host call uses no CPU time. The other hooks, requests and commands go on.
func (p *guest) hook(parent context.Context, method string, data any) (json.RawMessage, error) {
	if p.hangs[method] == maxHangs {
		return nil, errHangs
	}
	ctx, cancel := context.WithTimeout(parent, hookTimeout)
	defer cancel()
	start := time.Now()
	out, err := p.invoke(ctx, method, data)
	if err == nil || !errors.Is(ctx.Err(), context.DeadlineExceeded) || p.instance.Waited() > time.Since(start)/2 {
		delete(p.hangs, method)
		return out, err
	}
	p.hangs[method]++
	if p.hangs[method] == maxHangs {
		p.manager.logger.log(p.ID, "error", "%s: stopped after %d timeouts. To start it again, run `cliamp plugins reload %s`", method, maxHangs, p.ID)
		if ui := p.manager.ui.Load(); ui != nil && ui.ShowMessage != nil {
			ui.ShowMessage(fmt.Sprintf("Plugin %s hangs. cliamp stopped its %s hook.", p.ID, method), 10*time.Second)
		}
	}
	return out, err
}

func (p *guest) emit(method string, data any) {
	p.enqueue(func() { p.event(p.manager.ctx, method, data) })
}

// serviceEvent queues the job that sends an event of the services. A program
// waits until the plugin takes its output, so no line and no exec.exit is lost.
// A WebSocket does not wait, because it must answer its server.
func (p *guest) serviceEvent(ctx context.Context, method string, send func()) {
	if !strings.HasPrefix(method, "exec.") {
		p.enqueue(send)
		return
	}
	job := func() {
		if p.manager.requests.Err() == nil {
			send()
		}
	}
	select {
	case p.output <- job:
	case <-ctx.Done():
	}
}

// request runs a call and waits for its result. The limit starts when the
// worker runs the call, so a call can wait for a long list to load and for the
// compile of the module. Canceled requests never run later.
//
// When the caller leaves, request returns at once, and the guest gets the grace
// time to return. The end of run closes the instance, so the plugin loses its
// memory, its connections and a token that it did not store yet.
func (p *guest) request(parent context.Context, l limit, method string, data any) (json.RawMessage, error) {
	// The worker of p waits for its own call, so it could never run this one.
	if parent.Value(workerKey{}) == p {
		return nil, errOwnCall
	}
	run, end := context.WithCancelCause(p.manager.requests)
	caller, leave := context.WithCancel(run)
	defer leave()
	type response struct {
		out json.RawMessage
		err error
	}
	done := make(chan response)
	// reply reports whether the caller took the result.
	reply := func(out json.RawMessage, err error) bool {
		select {
		case done <- response{out, err}:
			return true
		case <-parent.Done():
		case <-run.Done():
		}
		return false
	}
	if err := p.enqueue(func() {
		if parent.Err() != nil || run.Err() != nil {
			return
		}
		if err := p.compile(); err != nil {
			reply(nil, err)
			return
		}
		// The caller can leave during the compile.
		if parent.Err() != nil {
			return
		}
		idle := time.AfterFunc(l.idle, func() {
			end(fmt.Errorf("no data for %s: %w", l.idle, context.DeadlineExceeded))
		})
		defer idle.Stop()
		total := time.AfterFunc(l.total, func() {
			end(fmt.Errorf("no result after %s: %w", l.total, context.DeadlineExceeded))
		})
		defer total.Stop()
		p.caller, p.progress = caller, func() { idle.Reset(l.idle) }
		defer func() { p.caller, p.progress = nil, nil }()
		out, err := p.invoke(run, method, data)
		if !reply(out, err) && method == "provider.resolve" {
			p.closeLate(out)
		}
		if context.Cause(run) == errAbandoned {
			p.report(method, errAbandoned)
		}
	}); err != nil {
		end(nil)
		return nil, err
	}
	select {
	case <-parent.Done():
		time.AfterFunc(l.grace, func() { end(errAbandoned) })
		return nil, context.Cause(parent)
	case <-run.Done():
	case res := <-done:
		if res.err == nil || run.Err() == nil {
			end(nil)
			return res.out, res.err
		}
	}
	// The runtime reports each end as a cancel. The cause names the limit.
	err := context.Cause(run)
	if errors.Is(err, context.DeadlineExceeded) {
		p.manager.logger.log(p.ID, "error", "%s: %v", method, err)
	}
	return nil, err
}

func (m *Manager) PluginCount() int { return len(m.plugins) }
func (m *Manager) HasHook(event string) bool {
	for _, p := range m.plugins {
		if slices.Contains(p.Events, event) {
			return true
		}
	}
	return false
}
func (m *Manager) Emit(event string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	for _, p := range m.plugins {
		if slices.Contains(p.Events, event) {
			p.emit(event, data)
		}
	}
}
func (m *Manager) SetStateProvider(sp StateProvider)     { m.state.Store(&sp) }
func (m *Manager) SetControlProvider(cp ControlProvider) { m.control.Store(&cp) }
func (m *Manager) SetUIProvider(up UIProvider) {
	m.ui.Store(&up)
	kittyimg.SetTTYEnabled(up.ShowSelect != nil)
}
func (m *Manager) SetLayoutProvider(lp LayoutProvider) { m.layout = lp }

type KeyBinding struct{ Key, Plugin, Description string }

func (m *Manager) KeyBindings() []KeyBinding {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var keys []KeyBinding
	for _, p := range m.plugins {
		for k, v := range p.keys {
			if v != "" {
				keys = append(keys, KeyBinding{k, p.Name, v})
			}
		}
	}
	slices.SortStableFunc(keys, func(a, b KeyBinding) int { return strings.Compare(a.Key, b.Key) })
	return keys
}
func (m *Manager) EmitKey(key string) bool {
	key = strings.ToLower(strings.TrimSpace(key))
	found := false
	for _, p := range m.plugins {
		m.mu.RLock()
		_, ok := p.keys[key]
		m.mu.RUnlock()
		if ok {
			p.emit("key", map[string]string{"key": key})
			found = true
		}
	}
	return found
}

// Command is one command that a plugin offers to `cliamp plugins call`.
type Command struct {
	Plugin string
	Name   string
}

// CommandList returns the commands of all plugins, sorted by plugin and
// then by name.
func (m *Manager) CommandList() []Command {
	var list []Command
	for _, p := range m.plugins {
		for _, cmd := range p.Commands {
			list = append(list, Command{Plugin: p.ID, Name: cmd})
		}
		if p.supports("playlist") {
			list = append(list, Command{Plugin: p.ID, Name: "export"})
			if p.require("control") == nil {
				list = append(list, Command{Plugin: p.ID, Name: "import"})
			}
		}
	}
	slices.SortFunc(list, func(a, b Command) int {
		return cmp.Or(cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Name, b.Name))
	})
	return list
}
func (m *Manager) EmitCommand(ctx context.Context, id, cmd string, args []string) (string, error) {
	for _, p := range m.plugins {
		if p.ID == id && p.supports("playlist") && (cmd == "import" || cmd == "export") {
			return p.playlistCommand(ctx, cmd, args)
		}
		if p.ID == id && slices.Contains(p.Commands, cmd) {
			if args == nil {
				args = []string{}
			}
			out, err := p.request(ctx, commandLimit, "command."+cmd, args)
			if err != nil {
				return "", err
			}
			var s string
			if json.Unmarshal(out, &s) != nil {
				return string(out), nil
			}
			return s, nil
		}
	}
	return "", fmt.Errorf("unknown plugin command %s %s: %w", id, cmd, ErrNotFound)
}
