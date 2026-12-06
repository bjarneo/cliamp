// Package luaplugin provides a Lua 5.1 scripting engine for cliamp plugins.
// Each plugin runs in an isolated GopherLua VM. Plugins are loaded from
// ~/.config/cliamp/plugins/*.lua at startup.
package luaplugin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/kittyimg"
	"github.com/bjarneo/cliamp/internal/plugintrust"
)

// maxPluginSize caps the byte size of one Lua plugin file read at load.
const maxPluginSize = 1 << 20 // 1 MiB

// Plugin represents a single loaded Lua plugin.
//
// A plugin has two names. installName is the file name without .lua, or the
// directory name. Config, trust, the store, the event namespace and
// plugins.log use it, and plugin.register() cannot change it. Name is the
// display name from plugin.register(). Commands, key binding descriptions and
// visualizers use it, and Manager.claimName keeps it unique.
type Plugin struct {
	Name         string
	Version      string
	Description  string
	Type         string // "hook" or "visualizer"
	L            *lua.LState
	mu           sync.Mutex        // serializes all LState access (LState is not thread-safe)
	closed       bool              // guarded by mu; set when L is closed, so no callback runs after it
	lastErr      map[string]string // guarded by mu; call label -> last logged error
	warned       map[string]bool   // guarded by mu; permissions whose denial was logged
	logger       *pluginLogger     // the Manager's logger; nil in tests
	config       map[string]string // per-plugin config from config.toml
	perms        map[string]bool   // declared permissions (e.g. "control")
	approved     map[string]bool   // permissions that the user approved; see loadPlugin
	installName  string            // installed name; see the type comment
	namespace    string            // installName reduced to one event topic segment
	namespaceErr error             // set when another plugin claimed that namespace first
	queue        chan func()       // events and key presses in arrival order; see runQueue
	dropping     atomic.Bool       // set while the queue is full, so one burst of drops logs once
}

// StateProvider supplies read-only access to player/playlist state.
// Functions are set by the caller after model construction so the Lua API
// can query state without importing the ui package. luaStateProvider in
// lua_wiring.go reads the state that the Model publishes before each event
// and after each Update. Plugin goroutines call the functions, so each one
// must be safe for concurrent use.
type StateProvider struct {
	PlayerState   func() string  // "playing", "paused", "stopped"
	Position      func() float64 // seconds
	Duration      func() float64 // seconds
	Volume        func() float64 // dB
	Speed         func() float64 // ratio (1.0 = normal)
	Mono          func() bool
	RepeatMode    func() string // "Off", "All", "One"
	Shuffle       func() bool
	EQBands       func() [10]float64
	StreamTitle   func() string // raw stream title of a live stream; "" when none
	CurrentTrack  func() Track  // the track of cliamp.track.*; the zero Track when there is none
	PlaylistCount func() int
	CurrentIndex  func() int          // 0-based
	HasNext       func() bool         // a track follows in play order (queue, repeat, shuffle)
	QueueList     func() []QueueEntry // full playlist in track order; Index is the track index
}

// Track is a track as plugins see it. cliamp.track.* reads every field.
// Track tables, which events, cliamp.queue.list rows and cliamp.queue.add
// share, carry the fields that trackFields names.
type Track struct {
	Title    string
	Artist   string
	Album    string
	Genre    string
	Path     string
	Year     int
	Number   int // track number
	Duration int // seconds
	Stream   bool
	Live     bool // live stream with no track boundary
	// ArtURL is the cover of the track: a file:// URL, a data: URL, or empty
	// when the provider resolves it on demand and has not done so yet.
	ArtURL string
}

// QueueEntry is one track in the playlist as exposed to plugins via
// cliamp.queue.list(). Index is 0-based and matches CurrentIndex; Queued is
// true when the track sits in the explicit play-next queue. The track fields
// match event track tables, so a row can be passed back to cliamp.queue.add.
type QueueEntry struct {
	Track
	Index  int
	Queued bool
}

// ControlProvider supplies write access to player controls.
// Only available to plugins that declare permissions = {"control"}.
// A plugin calls each func while it holds its lock, so a func must return
// at once. luaControlProvider in lua_wiring.go queues a message for the
// Update loop in each one, so the Model applies every change and keeps
// derived state consistent.
type ControlProvider struct {
	SetVolume      func(db float64)
	SetSpeed       func(ratio float64)
	SetEQBand      func(band int, db float64)
	ToggleMono     func()
	TogglePause    func()
	Stop           func()
	Seek           func(secs float64)
	SetEQPreset    func(name string, bands *[10]float64)
	Next           func()
	Prev           func()
	QueueAdd       func(path string)            // resolve path/URL and append
	QueueAddTrack  func(track Track)            // append a track table as given, without resolving its path
	QueueJump      func(index int)              // make index current and play it
	QueueRemove    func(index int)              // remove track at index
	QueueMove      func(from, to int)           // reorder
	QueueInsert    func(index int, track Track) // insert a track at index
	SetStreamTitle func(title string)           // override the stream title; "" clears it
}

// SelectOption is one row of cliamp.ui.select. A plain string option uses
// Title only; a table can add the subtitle and description lines Telegram uses
// for a track: title, artist and album.
type SelectOption struct {
	Title       string
	Subtitle    string
	Description string
	// Image is a pre-rendered ANSI block, one image line per row. The plugin
	// downloads and converts it; the core only lays it out.
	Image string
}

// UIProvider supplies callbacks that surface plugin output in the TUI.
// Not permission-gated — these are low-risk, output-only operations. Like
// the ControlProvider funcs, ShowMessage must return at once.
type UIProvider struct {
	ShowMessage func(text string, duration time.Duration)
	// ShowSelect opens a selector with options and calls onDone with the chosen
	// index, or -1 when the user cancels. It must return at once; onDone runs on
	// the UI goroutine and the manager turns it into a plugin callback.
	ShowSelect func(title, body string, options []SelectOption, cursor int, onDone func(index int), onCancel func())
	// ShowInput opens a text input. It must return at once; onSubmit and
	// onCancel run on the UI goroutine and the manager turns them into plugin
	// callbacks.
	ShowInput func(title, placeholder, value string, suggestions []SelectOption, onChange func(text string), onSubmit func(text string), onSelect func(index int), onCancel func()) uint64
	// UpdateInput replaces the suggestions of the open input. live means the
	// rows are search results that Enter selects, not command completions.
	// query is the text the results belong to, when the plugin reports it.
	UpdateInput func(options []SelectOption, live bool, query string, querySet bool, token uint64)
	// ShowText opens a scrollable text panel. It must return at once.
	ShowText func(title, text string, onClose func())
	// SetVis switches the active visualizer by name. It must return at once: the
	// UI applies the change on its own goroutine.
	SetVis func(name string)
}

// EventPublisher accepts namespaced JSON events emitted by Lua plugins.
type EventPublisher interface {
	Publish(topic string, data json.RawMessage, retain bool) error
	ClearPrefix(prefix string)
}

// Manager owns all loaded plugins and dispatches events to them.
type Manager struct {
	plugins        []*Plugin
	hooks          map[string][]*luaHook          // event name -> handlers
	keyBinds       map[string][]*luaHook          // key string -> handlers (global, non-overlay)
	keyBindDescs   map[string]KeyBinding          // key string -> UI overlay entry (only for binds that supplied a description)
	reservedKeys   map[string]bool                // core-reserved keys; plugins may not bind these
	commands       map[string]map[string]*luaHook // plugin name -> command name -> handler
	actions        map[string]Action              // plugin name + id -> action pane entry
	visPlugs       []*luaVis                      // Lua visualizers in registration order
	visMap         map[string]*luaVis             // name -> Lua visualizer
	namespaces     map[string]string              // event namespace -> owning plugin name
	layoutProvider LayoutProvider
	names          map[string]*Plugin               // display name -> plugin that registered it
	state          atomic.Pointer[StateProvider]    // see SetStateProvider
	control        atomic.Pointer[ControlProvider]  // see SetControlProvider
	ui             atomic.Pointer[UIProvider]       // see SetUIProvider
	provider       atomic.Pointer[ProviderProvider] // see SetProviderProvider
	publisher      EventPublisher
	timers         *timerManager
	execs          *execManager
	logger         *pluginLogger
	mu             sync.RWMutex
	closeOnce      sync.Once               // makes Close idempotent
	closing        bool                    // set under mu.Lock during Close; blocks new async dispatch
	queues         sync.WaitGroup          // tracks the queue worker of each loaded plugin
	dropQueued     atomic.Bool             // set when closeDrainBudget ends; see runQueue
	wg             sync.WaitGroup          // tracks in-flight EmitCommand goroutines
	ctx            context.Context         // parent of each call context; see Close
	cancel         context.CancelCauseFunc // cancels ctx with errClosed
	cmdCtx         context.Context         // parent of each command call; a child of ctx
	cmdCancel      context.CancelCauseFunc // cancels cmdCtx with errClosed
}

// New scans the plugin directory and loads all .lua files.
// pluginCfg maps plugin names to their [plugins.<name>] config keys.
// publisher backs p:publish() and may be nil; it is installed before any plugin
// runs so a plugin can publish from its top-level chunk.
// reservedKeys holds the keys that cliamp's core UI owns. A p:bind of one of
// them logs a warning and returns false. It is also installed before any
// plugin runs, so a bind in the top-level chunk is refused too.
// Returns a Manager (possibly with 0 plugins) and any non-fatal load error.
func New(pluginCfg map[string]map[string]string, publisher EventPublisher, reservedKeys map[string]bool) (*Manager, error) {
	// Capture write rules before any plugin executes.
	initWriteRules()
	m := newManager(resolveAllowedBinaries(pluginCfg), publisher)
	m.reservedKeys = reservedKeys
	privateAddrs, invalidAddrs := resolveAllowedPrivateAddrs(pluginCfg)
	allowedPrivateAddrs.Store(&privateAddrs)

	dir, err := appdir.PluginDir()
	if err != nil {
		return m, nil // no config dir — fine, just no plugins
	}

	// Initialize plugin logger.
	logDir, _ := appdir.Dir()
	m.logger = newPluginLogger(filepath.Join(logDir, pluginLogName))
	for _, entry := range invalidAddrs {
		m.logger.log("cliamp", "warn", "allowed_private_addresses: %q is not ip:port, ignored", entry)
	}

	files, err := Discover(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return m, nil
		}
		return m, fmt.Errorf("read plugin dir: %w", err)
	}
	var loadErrs []string
	trustManifest, trustErr := plugintrust.Load(dir)
	if trustErr != nil {
		// Fail safe: a manifest that does not load approves no plugin.
		// Continue, so each plugin reports that it needs approval.
		// `cliamp plugins trust` also fails until the file is gone, so name
		// the file to delete.
		msg := fmt.Sprintf("%v; all plugins are untrusted; delete %s and approve each plugin again",
			trustErr, plugintrust.ManifestPath(dir))
		m.logger.log("cliamp", "error", "%s", msg)
		loadErrs = append(loadErrs, msg)
		trustManifest = plugintrust.Manifest{}
	}

	// Check disabled list.
	disabled := make(map[string]bool)
	if pluginCfg != nil {
		if topLevel, ok := pluginCfg[""]; ok {
			if list, ok := topLevel["disabled"]; ok {
				for name := range strings.SplitSeq(list, ",") {
					disabled[strings.TrimSpace(name)] = true
				}
			}
		}
	}

	for _, f := range files {
		if disabled[f.Name] {
			continue
		}
		cfg := pluginCfg[f.Name]
		// Check per-plugin enabled flag.
		if cfg != nil {
			if v, ok := cfg["enabled"]; ok && v == "false" {
				continue
			}
		}
		data, err := readPluginFile(f.Path)
		if err != nil {
			loadErrs = append(loadErrs, fmt.Sprintf("%s: %v", f.Name, err))
			continue
		}
		if err := plugintrust.VerifyBytes(trustManifest, f.Name, data); err != nil {
			if trustErr != nil {
				loadErrs = append(loadErrs, fmt.Sprintf("%s: %v", f.Name, err))
			} else {
				loadErrs = append(loadErrs, fmt.Sprintf("%s: %v; run `cliamp plugins trust %s`", f.Name, err, f.Name))
			}
			continue
		}

		if _, err := m.loadPluginBytes(f.Path, f.Name, data, cfg, approvedPermissions(trustManifest, f.Name, data)); err != nil {
			loadErrs = append(loadErrs, fmt.Sprintf("%s: %v", f.Name, err))
		}
	}

	m.finalizeVisualizers()

	if len(loadErrs) > 0 {
		return m, fmt.Errorf("plugin load errors: %s", strings.Join(loadErrs, "; "))
	}
	return m, nil
}

// readPluginFile opens path as a regular file without blocking on a FIFO and
// reads at most maxPluginSize bytes.
func readPluginFile(path string) ([]byte, error) {
	f, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPluginSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxPluginSize {
		return nil, fmt.Errorf("plugin %s exceeds %d byte limit", path, maxPluginSize)
	}
	return data, nil
}

// approvedPermissions returns the permissions that the user approved for name.
// When the manifest omits a recorded list, it inspects data in memory.
func approvedPermissions(manifest plugintrust.Manifest, name string, data []byte) map[string]bool {
	perms, ok := manifest.Permissions[name]
	if !ok {
		if md, err := ReadMetadataBytes(data); err == nil {
			perms = md.Permissions
		}
	}
	approved := make(map[string]bool, len(perms))
	for _, permission := range perms {
		approved[permission] = true
	}
	return approved
}

// newManager returns a Manager with no plugins and no logger. allowed is the
// binary allowlist for cliamp.exec.run.
func newManager(allowed []string, publisher EventPublisher) *Manager {
	ctx, cancel := context.WithCancelCause(context.Background())
	cmdCtx, cmdCancel := context.WithCancelCause(ctx)
	return &Manager{
		hooks:        make(map[string][]*luaHook),
		keyBinds:     make(map[string][]*luaHook),
		keyBindDescs: make(map[string]KeyBinding),
		commands:     make(map[string]map[string]*luaHook),
		visMap:       make(map[string]*luaVis),
		namespaces:   make(map[string]string),
		names:        make(map[string]*Plugin),
		timers:       newTimerManager(),
		execs:        newExecManager(allowed),
		publisher:    publisher,
		ctx:          ctx,
		cancel:       cancel,
		cmdCtx:       cmdCtx,
		cmdCancel:    cmdCancel,
	}
}

// loadPlugin reads path once as a regular file and runs it in an isolated VM.
func (m *Manager) loadPlugin(path, name string, cfg map[string]string, approved map[string]bool) (*Plugin, error) {
	data, err := readPluginFile(path)
	if err != nil {
		return nil, err
	}
	return m.loadPluginBytes(path, name, data, cfg, approved)
}

// loadPluginBytes creates an isolated sandboxed Lua VM, registers the cliamp
// API, and executes data as the chunk named path.
func (m *Manager) loadPluginBytes(path, name string, data []byte, cfg map[string]string, approved map[string]bool) (*Plugin, error) {
	L := newSandboxedState()

	p := &Plugin{
		Name:        name,
		installName: name,
		namespace:   eventNamespace(name),
		L:           L,
		config:      cfg,
		approved:    approved,
		queue:       make(chan func(), eventQueueSize),
		logger:      m.logger,
	}
	m.claimNamespace(p)

	// Register the plugin.register() global.
	m.registerPluginAPI(L, p)

	// Register all cliamp.* API tables.
	m.registerCliampAPI(L, p)

	// The top-level chunk has a time limit, so a plugin that loops or
	// sleeps at load cannot hang startup.
	ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
	p.mu.Lock()
	L.SetContext(ctx)
	fn, err := L.Load(bytes.NewReader(data), path)
	if err == nil {
		L.Push(fn)
		err = L.PCall(0, lua.MultRet, nil)
	}
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("load did not finish in %v: %w", loadTimeout, err)
	}
	L.RemoveContext()
	cancel()
	// If plugin.register() was never called, skip this file.
	failed := err != nil || p.Type == ""
	if failed {
		// Set closed before the lock is released, so a timer or exec
		// callback that waits for the lock returns without running.
		p.closed = true
	}
	p.mu.Unlock()
	if !failed {
		m.plugins = append(m.plugins, p)
		m.queues.Add(1)
		go m.runQueue(p)
		return p, nil
	}

	// cleanupPlugin waits for the plugin's processes, and their callbacks
	// take p.mu, so it must run without the lock.
	m.cleanupPlugin(p)
	p.mu.Lock()
	L.Close()
	p.mu.Unlock()
	return nil, err
}

func (m *Manager) cleanupPlugin(p *Plugin) {
	m.mu.Lock()
	// Release the event namespace only if this plugin owns it. Compare against
	// installName, not Name: plugin.register() can rename Name after the
	// claim, and a renamed plugin that then fails to load must not keep the
	// namespace locked away from a later colliding plugin.
	if owner, ok := m.namespaces[p.namespace]; ok && owner == p.installName {
		delete(m.namespaces, p.namespace)
	}
	// Everything below is matched by owner, never by name. A plugin that
	// failed to claim a name must not remove what the owner of that name
	// registered.
	for name, owner := range m.names {
		if owner == p {
			delete(m.names, name)
		}
	}
	for key, action := range m.actions {
		if action.Plugin == p.installName {
			delete(m.actions, key)
		}
	}
	for event, hooks := range m.hooks {
		m.hooks[event] = filterOutPlugin(hooks, p)
	}
	for key, hooks := range m.keyBinds {
		filtered := filterOutPlugin(hooks, p)
		if len(filtered) == 0 {
			delete(m.keyBinds, key)
		} else {
			m.keyBinds[key] = filtered
		}
	}
	for key, desc := range m.keyBindDescs {
		if desc.owner == p {
			delete(m.keyBindDescs, key)
		}
	}
	for name, cmds := range m.commands {
		for cmd, h := range cmds {
			if h.plugin == p {
				delete(cmds, cmd)
			}
		}
		if len(cmds) == 0 {
			delete(m.commands, name)
		}
	}

	filteredVis := m.visPlugs[:0]
	for _, vis := range m.visPlugs {
		if vis.plugin != p {
			filteredVis = append(filteredVis, vis)
		}
	}
	for i := len(filteredVis); i < len(m.visPlugs); i++ {
		m.visPlugs[i] = nil
	}
	m.visPlugs = filteredVis

	for name, vis := range m.visMap {
		if vis.plugin == p {
			delete(m.visMap, name)
		}
	}
	m.mu.Unlock()

	m.timers.stopPlugin(p)
	m.execs.stopPlugin(p)
}

// registerPluginAPI sets up the global "plugin" table with register() and
// the plugin object's on() and config() methods.
func (m *Manager) registerPluginAPI(L *lua.LState, p *Plugin) {
	pluginTbl := L.NewTable()

	// plugin.register(opts) -> plugin object
	L.SetField(pluginTbl, "register", L.NewFunction(func(L *lua.LState) int {
		md, err := parseRegisterOpts(L.CheckTable(1))
		if err != nil {
			L.RaiseError("%v", err)
		}
		// The global stays callable after load. A second call, such as one
		// from a hook, must not grant other permissions.
		if p.Type != "" {
			L.RaiseError("%v", errRegisteredTwice)
		}
		for _, permission := range md.Permissions {
			if !p.approved[permission] {
				L.RaiseError("permission %q is not approved; run `cliamp plugins trust %s`", permission, p.installName)
			}
		}
		name := md.Name
		if name == "" {
			name = p.Name
		}
		if err := m.claimName(p, name); err != nil {
			L.RaiseError("%v", err)
		}
		p.Name = name
		p.Version = md.Version
		p.Description = md.Description
		p.Type = md.Type
		p.perms = make(map[string]bool, len(md.Permissions))
		for _, permission := range md.Permissions {
			p.perms[permission] = true
		}

		// Return a plugin object with on() and config() methods.
		obj := L.NewTable()

		// p:on(event, callback) — colon call puts self at arg 1
		L.SetField(obj, "on", L.NewFunction(func(L *lua.LState) int {
			event := L.CheckString(2)
			fn := L.CheckFunction(3)
			m.mu.Lock()
			m.hooks[event] = append(m.hooks[event], &luaHook{
				plugin: p,
				fn:     fn,
			})
			m.mu.Unlock()
			return 0
		}))

		// p:config(key) -> string or nil — colon call puts self at arg 1
		L.SetField(obj, "config", L.NewFunction(func(L *lua.LState) int {
			key := L.CheckString(2)
			if p.config != nil {
				if v, ok := p.config[key]; ok {
					L.Push(lua.LString(v))
					return 1
				}
			}
			L.Push(lua.LNil)
			return 1
		}))

		m.registerPublishAPI(L, obj, p)
		m.registerKeymapAPI(L, obj, p)
		m.registerCommandAPI(L, obj, p)
		m.registerActionAPI(L, obj, p)

		// For visualizer plugins, add init/render registration.
		if p.Type == "visualizer" {
			m.registerVisPlugin(L, obj, p)
		}

		L.Push(obj)
		return 1
	}))

	L.SetGlobal("plugin", pluginTbl)
}

// registerCliampAPI sets up the "cliamp" global table with all sub-modules.
func (m *Manager) registerCliampAPI(L *lua.LState, p *Plugin) {
	cliamp := L.NewTable()
	registerLogAPI(L, cliamp, p)
	registerJSONAPI(L, cliamp)
	registerStoreAPI(L, cliamp, p.installName)
	registerCryptoAPI(L, cliamp)
	registerFSAPI(L, cliamp)
	registerImageAPI(L, cliamp, p, m)
	registerLayoutAPI(L, cliamp, p, m)
	registerUIAPI(L, cliamp, p, m)
	m.registerProviderAPI(L, cliamp, p)
	registerHTTPAPI(L, cliamp)
	loadState, loadCtrl := loadProvider(&m.state), loadProvider(&m.control)
	registerPlayerAPI(L, cliamp, loadState)
	registerTrackAPI(L, cliamp, loadState)
	m.registerTimerAPI(L, cliamp, p)
	registerQueueAPI(L, cliamp, loadState, loadCtrl, p)
	registerNotifyAPI(L, cliamp, p)
	registerControlAPI(L, cliamp, loadCtrl, p)
	registerMessageAPI(L, cliamp, loadProvider(&m.ui))
	registerSleepAPI(L, cliamp)
	m.registerExecAPI(L, cliamp, p)
	L.SetGlobal("cliamp", cliamp)
}

// resolveAllowedBinaries merges defaultAllowedBinaries with any user-supplied
// entries under [plugins] allowed_binaries = "name1,name2". An empty or
// missing value falls back to the default set.
func resolveAllowedBinaries(pluginCfg map[string]map[string]string) []string {
	if pluginCfg == nil {
		return defaultAllowedBinaries
	}
	topLevel, ok := pluginCfg[""]
	if !ok {
		return defaultAllowedBinaries
	}
	raw, ok := topLevel["allowed_binaries"]
	if !ok || strings.TrimSpace(raw) == "" {
		return defaultAllowedBinaries
	}
	seen := make(map[string]bool)
	var out []string
	for _, b := range defaultAllowedBinaries {
		if !seen[b] {
			seen[b] = true
			out = append(out, b)
		}
	}
	for _, name := range strings.Split(raw, ",") {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// eventNamespace reduces an installed plugin name to a single event topic
// segment. Without this, a dot in the name makes topics ambiguous: a plugin
// installed as "foo.bar" publishing "playback" and one installed as "foo"
// publishing "bar.playback" would both produce plugin.foo.bar.playback.
// Characters that IPC topics reject are folded the same way so every installed
// plugin can publish, whatever its filename.
//
// Folding is lossy: "foo.bar" and "foo_bar" both yield "foo_bar". loadPlugin
// therefore lets only the first plugin claim a namespace and disables
// publishing for later ones, so two plugins can never share a topic.
func eventNamespace(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	return b.String()
}

// claimNamespace records p as the owner of its event namespace, or marks p as
// unable to publish when another plugin already owns that namespace. Load order
// is sorted by installed name, so the winner is deterministic. Ownership is
// tracked by installed name because plugin.register() can rename p.Name.
func (m *Manager) claimNamespace(p *Plugin) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if owner, taken := m.namespaces[p.namespace]; taken && owner != p.installName {
		p.namespaceErr = fmt.Errorf("event namespace %q is already used by plugin %q; rename this plugin to publish events", p.namespace, owner)
		if m.logger != nil {
			m.logger.log(p.installName, "warn", "%v", p.namespaceErr)
		}
		return
	}
	m.namespaces[p.namespace] = p.installName
}

// claimName records p as the owner of the display name. It fails when another
// plugin registered that name first, so a command, key binding description or
// visualizer name always belongs to one plugin. Load order is sorted by
// installed name, so the winner is deterministic. A plugin keeps every name
// it registered until cleanupPlugin releases them.
func (m *Manager) claimName(p *Plugin, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if owner, taken := m.names[name]; taken && owner != p {
		return fmt.Errorf("plugin name %q is already used by plugin %q; set another name in plugin.register()", name, owner.installName)
	}
	m.names[name] = p
	return nil
}

// SetEventPublisher replaces the publisher backing p:publish(). New installs
// the publisher before plugins run; this is for callers that wire it later.
func (m *Manager) SetEventPublisher(publisher EventPublisher) {
	m.mu.Lock()
	m.publisher = publisher
	m.mu.Unlock()
}

// SetStateProvider sets the function pointers used by the Lua API to
// query live player/playlist state. It is safe to call while plugins run,
// such as a timer that the top-level chunk of a plugin started.
func (m *Manager) SetStateProvider(sp StateProvider) {
	m.state.Store(&sp)
}

// SetProviderProvider sets the active provider context and the chat actions
// that cliamp.provider.call exposes. It is safe to call while plugins run.
func (m *Manager) SetProviderProvider(pp ProviderProvider) {
	m.provider.Store(&pp)
}

// SetControlProvider sets the function pointers for player control.
// Only plugins with permissions = {"control"} can use these. It is safe to
// call while plugins run.
func (m *Manager) SetControlProvider(cp ControlProvider) {
	m.control.Store(&cp)
}

// SetUIProvider sets the function pointers for UI output (status messages).
// It is safe to call while plugins run.
func (m *Manager) SetUIProvider(up UIProvider) {
	m.ui.Store(&up)
	// Disable Kitty TTY writes when no interactive UI selector exists.
	kittyimg.SetTTYEnabled(up.ShowSelect != nil)
}

// loadProvider returns a func that loads the provider that p holds. Before
// the first set, the func returns an empty provider. Each Lua API call loads
// the provider once, so it sees one provider for the whole call.
func loadProvider[T any](p *atomic.Pointer[T]) func() *T {
	return func() *T {
		if v := p.Load(); v != nil {
			return v
		}
		return new(T)
	}
}

// closeDrainBudget bounds the run of queued events in Close. After it ends,
// the queue workers drop the calls that still wait. It is a var so tests can
// shorten it.
var closeDrainBudget = 2 * time.Second

// Close fires the "app.quit" event synchronously and shuts down all Lua VMs.
// It is safe to call more than once.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.closeOnce.Do(func() {
		// Block new async dispatch before tearing anything down.
		m.mu.Lock()
		m.closing = true
		m.mu.Unlock()
		// Stop the commands that run. A command can hold the plugin lock for up
		// to commandTimeout, and the queued events and app.quit need that lock.
		m.cmdCancel(errClosed)

		// Run the events that are already queued, so app.quit is the last event
		// each plugin sees. Emit, EmitKey and queueVis send only under m.mu while
		// closing is false, so no send can reach a closed queue. After
		// closeDrainBudget, drop the calls that still wait. The call that runs
		// then stops within hookTimeout.
		for _, p := range m.plugins {
			close(p.queue)
		}
		drained := make(chan struct{})
		go func() {
			m.queues.Wait()
			close(drained)
		}()
		select {
		case <-drained:
		case <-time.After(closeDrainBudget):
			m.dropQueued.Store(true)
			<-drained
		}

		m.EmitSync(EventAppQuit, nil)
		// Cancel the manager context right after app.quit so running timers,
		// exec callbacks, and image workers stop before stopAll waits on them.
		m.cancel(errClosed)
		m.timers.stopAll()
		m.execs.stopAll()
		// Wait for any in-flight command goroutines to finish before closing
		// the LStates they call into.
		m.wg.Wait()
		// Close each VM under its lock. A timer or exec callback that runs now
		// finishes first, and each later call sees closed and returns errClosed.
		for _, p := range m.plugins {
			m.removeActions(p.installName)
			p.mu.Lock()
			p.closed = true
			p.L.Close()
			p.mu.Unlock()
		}
		// No Lua runs from here on. Stop any timers and processes started right
		// before the VMs closed.
		m.timers.stopAll()
		m.execs.stopAll()
		// Drop retained events only once every publisher has stopped, so a late
		// callback cannot leave a retained value behind.
		m.mu.RLock()
		publisher := m.publisher
		m.mu.RUnlock()
		if publisher != nil {
			for _, p := range m.plugins {
				if p.namespaceErr != nil {
					continue // never owned the namespace, so nothing of its own is retained
				}
				publisher.ClearPrefix("plugin." + p.namespace + ".")
			}
		}
		if m.logger != nil {
			m.logger.close()
		}
	})
}

// PluginCount returns the number of loaded plugins.
func (m *Manager) PluginCount() int {
	return len(m.plugins)
}

// HasHook reports whether any plugin registered for a specific event. Callers
// use this to skip building event payloads (and any locks they require) when no
// plugin is listening for that particular event.
func (m *Manager) HasHook(event string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.hooks[event]) > 0
}
