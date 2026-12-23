package ipc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ParamType names the JSON type of a parameter.
type ParamType string

// The parameter types. A track is an object with at least a path, in the
// shape of Track.
const (
	TypeString  ParamType = "string"
	TypeInteger ParamType = "integer"
	TypeNumber  ParamType = "number"
	TypeBoolean ParamType = "boolean"
	TypeStrings ParamType = "string[]"
	TypeNumbers ParamType = "number[]"
	TypeTrack   ParamType = "track"
	TypeTracks  ParamType = "track[]"
)

// MaxListItems is the most items in the paths or the tracks of one call. A
// client sends a longer list in more calls.
const MaxListItems = 1000

const (
	maxStringLength = 8 << 10
	// A whole second below the conversion boundary leaves room for rounding.
	maxSeekSeconds = math.MaxInt64 / int64(time.Second)
)

// Param is the schema of one parameter. Min and Max bound a number or an
// integer. Items is the exact length of a number list, and MaxItems bounds
// the other lists.
type Param struct {
	Name        string    `json:"name"`
	Type        ParamType `json:"type"`
	Required    bool      `json:"required,omitempty"`
	Description string    `json:"description"`
	Enum        []string  `json:"enum,omitempty"`
	Min         *float64  `json:"min,omitempty"`
	Max         *float64  `json:"max,omitempty"`
	Items       int       `json:"items,omitempty"`
	MaxItems    int       `json:"max_items,omitempty"`
}

// Method is the schema of one method. A call must give exactly one of the
// parameters in OneOf when it is set. ReturnsState marks a method that
// changes the runtime and returns the new State in the state field of its
// result. Long marks a method that can take seconds, because it uses the
// network or the disk.
type Method struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Params       []Param  `json:"params"`
	OneOf        []string `json:"one_of,omitempty"`
	ReturnsState bool     `json:"returns_state,omitempty"`
	Long         bool     `json:"long,omitempty"`

	// Server marks a method that the server answers itself.
	Server bool `json:"-"`
	// Plugin is the plugin permission that the method needs: control or
	// library. It is empty for a method that plugins cannot call.
	Plugin string `json:"-"`
}

// Param returns the schema of the parameter name.
func (m Method) Param(name string) (Param, bool) {
	for _, p := range m.Params {
		if p.Name == name {
			return p, true
		}
	}
	return Param{}, false
}

func (m Method) clone() Method {
	m.Params = slices.Clone(m.Params)
	for i := range m.Params {
		m.Params[i].Enum = slices.Clone(m.Params[i].Enum)
	}
	m.OneOf = slices.Clone(m.OneOf)
	return m
}

// Registry holds the methods that a server serves.
type Registry struct {
	mu      sync.RWMutex
	methods map[string]Method
	// disabled holds the reason of each method that Disable removed.
	disabled map[string]string
}

// NewRegistry returns a registry of methods.
func NewRegistry(methods ...Method) *Registry {
	r := &Registry{methods: make(map[string]Method, len(methods)), disabled: map[string]string{}}
	for _, m := range methods {
		r.Register(m)
	}
	return r
}

// Register adds or replaces a method.
func (r *Registry) Register(m Method) {
	if m.Name == "" {
		return
	}
	r.mu.Lock()
	r.methods[m.Name] = m.clone()
	r.mu.Unlock()
}

// Disable removes methods that a runtime cannot serve, such as the
// appearance methods in headless mode. A call to one of them fails with
// unavailable and reason, such as "headless mode has no theme".
func (r *Registry) Disable(reason string, names ...string) {
	r.mu.Lock()
	for _, name := range names {
		delete(r.methods, name)
		r.disabled[name] = reason
	}
	r.mu.Unlock()
}

// Lookup returns the method name.
func (r *Registry) Lookup(name string) (Method, bool) {
	r.mu.RLock()
	m, ok := r.methods[name]
	r.mu.RUnlock()
	if !ok {
		return Method{}, false
	}
	return m.clone(), true
}

// Methods returns all methods in name order.
func (r *Registry) Methods() []Method {
	r.mu.RLock()
	methods := make([]Method, 0, len(r.methods))
	for _, m := range r.methods {
		methods = append(methods, m.clone())
	}
	r.mu.RUnlock()
	slices.SortFunc(methods, func(a, b Method) int { return strings.Compare(a.Name, b.Name) })
	return methods
}

// Check finds the method name and checks params against its schema.
func (r *Registry) Check(name string, params json.RawMessage) (Method, *Error) {
	m, _, err := r.checkedValues(name, params)
	return m, err
}

func (r *Registry) checkedValues(name string, params json.RawMessage) (Method, map[string]json.RawMessage, *Error) {
	m, ok := r.Lookup(name)
	if !ok {
		r.mu.RLock()
		reason, disabled := r.disabled[name]
		r.mu.RUnlock()
		if disabled {
			return Method{}, nil, Errorf(CodeUnavailable, "%s is not available: %s", name, reason)
		}
		return Method{}, nil, unknownMethod(name)
	}
	values, err := paramValues(params)
	if err != nil {
		return m, nil, err
	}
	return m, values, m.checkValues(values)
}

// Decode checks params against the schema of the method name, then decodes
// them into Params.
func (r *Registry) Decode(name string, params json.RawMessage) (Method, Params, *Error) {
	m, values, failure := r.checkedValues(name, params)
	if failure != nil {
		return Method{}, Params{}, failure
	}
	var p Params
	if len(values) > 0 {
		// Decode only checked keys. The struct decoder also accepts case
		// variants that an ignored null could use to reset a field.
		checked, err := json.Marshal(values)
		if err != nil {
			return Method{}, Params{}, Errorf(CodeInvalidParams, "encode the params: %v", err)
		}
		if err := json.Unmarshal(checked, &p); err != nil {
			return Method{}, Params{}, Errorf(CodeInvalidParams, "decode the params: %v", err)
		}
	}
	return m, p, nil
}

// unknownMethod names the method of version 3 that replaces a version 2
// name, so an old script tells its author what to change.
func unknownMethod(name string) *Error {
	if name == "" {
		return Errorf(CodeInvalidRequest, "the request has no method")
	}
	if replacement, ok := renamedMethods[name]; ok {
		return Errorf(CodeUnknownMethod, "unknown method %q: cliamp 3 uses %s", name, replacement)
	}
	return Errorf(CodeUnknownMethod, "unknown method %q: call capabilities for the list of methods", name)
}

// renamedMethods maps the version 2 names to their version 3 replacement.
var renamedMethods = map[string]string{
	"play": "player.play", "pause": "player.pause", "toggle": "player.toggle",
	"stop": "player.stop", "next": "player.next", "prev": "player.prev",
	"runtime.play": "player.play", "runtime.pause": "player.pause", "runtime.toggle": "player.toggle",
	"runtime.stop": "player.stop", "runtime.next": "player.next", "runtime.prev": "player.prev",
	"volume": "player.volume", "volume.adjust": "player.volume", "runtime.volume": "player.volume",
	"seek": "player.seek", "seek.absolute": "player.seek", "runtime.seek": "player.seek",
	"speed": "player.speed", "speed.adjust": "player.speed", "runtime.speed": "player.speed",
	"mono": "player.mono", "shuffle": "queue.shuffle", "repeat": "queue.repeat",
	"eq": "eq.set or eq.band", "device": "device.list or device.set",
	"theme": "theme.list or theme.set", "vis": "visualizer.list, visualizer.set or visualizer.next",
	"load": "queue.load", "queue": "queue.add", "url.load": "queue.add",
	"track.play": "queue.add with play", "track.queue": "queue.add with next",
	"queue.enqueue": "playnext.add", "runtime.queue.enqueue": "playnext.add",
	"runtime.queue.list": "queue.list", "runtime.queue.play": "queue.play",
	"runtime.queue.remove": "queue.remove", "runtime.queue.move": "queue.move",
	"runtime.queue.clear": "queue.clear", "runtime.library.search": "provider.search",
	"provider.load": "queue.load", "provider.load_album": "queue.load with album",
	"playlist.add_many": "playlist.add", "playlist.bookmark": "track.favorite",
	"save": "track.save", "lyrics": "lyrics.get", "history": "history.list",
	"runtime.history": "history.list", "plugin.commands": "plugin.list",
	"runtime.snapshot": "state.get", "runtime.status": "state.get",
	"subscribe": "events.subscribe",
}

// Check checks params against the schema of m. It refuses a parameter that
// m does not name, so a misspelled name is an error and not a silent
// default. A null value counts as an absent parameter.
func (m Method) Check(params json.RawMessage) *Error {
	values, err := paramValues(params)
	if err != nil {
		return err
	}
	return m.checkValues(values)
}

func (m Method) checkValues(values map[string]json.RawMessage) *Error {
	// Check the names in order, so a call with two bad parameters always
	// gets the same error.
	for _, name := range slices.Sorted(maps.Keys(values)) {
		p, ok := m.Param(name)
		if !ok {
			return Errorf(CodeInvalidParams, "%s has no parameter %q", m.Name, name)
		}
		if err := p.check(values[name]); err != nil {
			return err
		}
	}
	for _, p := range m.Params {
		if _, ok := values[p.Name]; p.Required && !ok {
			return Errorf(CodeInvalidParams, "%s needs the parameter %q", m.Name, p.Name)
		}
	}
	if len(m.OneOf) > 0 {
		given := 0
		for _, name := range m.OneOf {
			if raw, ok := values[name]; ok && !isEmptyList(raw) {
				given++
			}
		}
		if given != 1 {
			return Errorf(CodeInvalidParams, "%s needs exactly one of %s", m.Name, quotedList(m.OneOf))
		}
	}
	return nil
}

// paramValues splits a params object into its values, without the null ones.
func paramValues(params json.RawMessage) (map[string]json.RawMessage, *Error) {
	trimmed := bytes.TrimSpace(params)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var values map[string]json.RawMessage
	if trimmed[0] != '{' || json.Unmarshal(trimmed, &values) != nil {
		return nil, Errorf(CodeInvalidParams, "params must be a JSON object")
	}
	for name, raw := range values {
		if isNull(raw) {
			delete(values, name)
		}
	}
	return values, nil
}

func isNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func isEmptyList(raw json.RawMessage) bool {
	var items []json.RawMessage
	return json.Unmarshal(raw, &items) == nil && len(items) == 0
}

func quotedList(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = fmt.Sprintf("%q", name)
	}
	if len(quoted) < 2 {
		return strings.Join(quoted, "")
	}
	return strings.Join(quoted[:len(quoted)-1], ", ") + " or " + quoted[len(quoted)-1]
}

func (p Param) check(raw json.RawMessage) *Error {
	bad := func(format string, args ...any) *Error {
		return Errorf(CodeInvalidParams, "parameter %q %s", p.Name, fmt.Sprintf(format, args...))
	}
	switch p.Type {
	case TypeString:
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return bad("must be a string")
		}
		return p.checkString(s, bad)
	case TypeInteger:
		v, ok := integerValue(raw)
		if !ok {
			return bad("must be an integer")
		}
		return p.checkRange(float64(v), bad)
	case TypeNumber:
		v, ok := numberValue(raw)
		if !ok {
			return bad("must be a finite number")
		}
		return p.checkRange(v, bad)
	case TypeBoolean:
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			return bad("must be true or false")
		}
	case TypeStrings:
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil {
			return bad("must be a list of strings")
		}
		if err := p.checkCount(len(items), bad); err != nil {
			return err
		}
		for _, item := range items {
			var s string
			if isNull(item) || json.Unmarshal(item, &s) != nil {
				return bad("must be a list of strings")
			}
			if p.Name != "args" && strings.TrimSpace(s) == "" {
				return bad("must not hold an empty string")
			}
			if err := p.checkString(s, bad); err != nil {
				return err
			}
		}
	case TypeNumbers:
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil {
			return bad("must be a list of numbers")
		}
		if err := p.checkCount(len(items), bad); err != nil {
			return err
		}
		for _, item := range items {
			v, ok := numberValue(item)
			if !ok {
				return bad("must be a list of finite numbers")
			}
			if err := p.checkRange(v, bad); err != nil {
				return err
			}
		}
	case TypeTrack:
		var track Track
		if json.Unmarshal(raw, &track) != nil || strings.TrimSpace(track.Path) == "" {
			return bad("must be a track object with a path")
		}
	case TypeTracks:
		var tracks []Track
		if json.Unmarshal(raw, &tracks) != nil {
			return bad("must be a list of track objects")
		}
		if err := p.checkCount(len(tracks), bad); err != nil {
			return err
		}
		for _, track := range tracks {
			if strings.TrimSpace(track.Path) == "" {
				return bad("must hold tracks with a path")
			}
		}
	}
	return nil
}

func (p Param) checkString(s string, bad func(string, ...any) *Error) *Error {
	if p.Required && strings.TrimSpace(s) == "" {
		return bad("must not be empty")
	}
	if len(s) > maxStringLength {
		return bad("is longer than %d bytes", maxStringLength)
	}
	if len(p.Enum) > 0 && !slices.Contains(p.Enum, strings.ToLower(s)) {
		return bad("must be %s", quotedList(p.Enum))
	}
	return nil
}

func (p Param) checkRange(v float64, bad func(string, ...any) *Error) *Error {
	low, high := p.Min != nil && v < *p.Min, p.Max != nil && v > *p.Max
	switch {
	case (low || high) && p.Min != nil && p.Max != nil:
		return bad("must be from %s to %s", formatNumber(*p.Min), formatNumber(*p.Max))
	case low:
		return bad("must be %s or more", formatNumber(*p.Min))
	case high:
		return bad("must be %s or less", formatNumber(*p.Max))
	}
	return nil
}

func (p Param) checkCount(n int, bad func(string, ...any) *Error) *Error {
	switch {
	case p.Items > 0 && n != p.Items:
		return bad("must hold %d items", p.Items)
	case n == 0 && p.Required:
		return bad("must not be empty")
	case n > p.maxItems():
		return bad("must hold %d items or less", p.maxItems())
	}
	return nil
}

func (p Param) maxItems() int {
	if p.MaxItems > 0 {
		return p.MaxItems
	}
	return MaxListItems
}

func formatNumber(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func integerValue(raw json.RawMessage) (int64, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] == '"' {
		return 0, false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var n json.Number
	if decoder.Decode(&n) != nil || decoder.More() {
		return 0, false
	}
	v, err := n.Int64()
	return v, err == nil
}

func numberValue(raw json.RawMessage) (float64, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || isNull(raw) || raw[0] == '"' {
		return 0, false
	}
	var v float64
	if json.Unmarshal(raw, &v) != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// Event topics of the runtime. Each runtime event carries the whole State.
// TopicState fires on any change. The other topics fire on a change to
// their part of the state.
const (
	TopicState    = "state"
	TopicPlayer   = "player"
	TopicQueue    = "queue"
	TopicSettings = "settings"
	TopicJob      = "job"
	// TopicOverflow ends a subscription that fell behind. Subscribe again
	// to get the retained state.
	TopicOverflow = "events.overflow"
)

// RuntimeTopics lists the topics that the runtime publishes.
var RuntimeTopics = []string{TopicState, TopicPlayer, TopicQueue, TopicSettings, TopicJob}

// renamedTopics maps each topic of protocol 2 to its topic in protocol 3.
var renamedTopics = map[string]string{
	"runtime.state":    TopicState,
	"runtime.playback": TopicPlayer,
	"runtime.playlist": TopicQueue,
	"runtime.settings": TopicSettings,
	"runtime.job":      TopicJob,
}

// checkKnownTopics returns an error for a topic that nothing publishes. A
// subscription to such a topic would wait for events that never come. The
// known topics are RuntimeTopics and plugin.<id>.<event>.
func checkKnownTopics(topics []string) error {
	for _, topic := range topics {
		if slices.Contains(RuntimeTopics, topic) {
			continue
		}
		if rest, ok := strings.CutPrefix(topic, pluginTopicPrefix); ok && strings.Contains(rest, ".") {
			continue
		}
		if renamed, ok := renamedTopics[topic]; ok {
			return fmt.Errorf("unknown topic %q: cliamp 3 uses %s", topic, renamed)
		}
		if topic == "system.overflow" {
			return fmt.Errorf("unknown topic %q: %s is a server notification, not a topic", topic, TopicOverflow)
		}
		return fmt.Errorf("unknown topic %q: the topics are %s and plugin.<id>.<event>", topic, strings.Join(RuntimeTopics, ", "))
	}
	return nil
}

// HeadlessUnavailable lists the methods that headless mode does not serve,
// because it has no theme, no visualizer, no screen and no keys. The error of
// each method has the reason from HeadlessReasonOf.
var HeadlessUnavailable = []string{"theme.list", "theme.set", "visualizer.list", "visualizer.set", "visualizer.next", "keymap.get"}

// HeadlessReason is the reason that headless mode gives for the theme and
// visualizer methods. HeadlessKeymapReason is the reason for keymap.get.
const (
	HeadlessReason       = "headless mode has no theme or visualizer to change"
	HeadlessKeymapReason = "headless mode has no screen and no keys"
)

// HeadlessReasonOf returns the reason that headless mode does not serve the
// method, which is one of HeadlessUnavailable.
func HeadlessReasonOf(method string) string {
	if method == "keymap.get" {
		return HeadlessKeymapReason
	}
	return HeadlessReason
}

// PluginMethods lists the methods that need the plugin manager.
var PluginMethods = []string{"plugin.list", "plugin.call", "plugin.reload"}

func param(name string, typ ParamType, description string) Param {
	return Param{Name: name, Type: typ, Description: description}
}

func required(p Param) Param {
	p.Required = true
	return p
}

func between(p Param, low, high float64) Param {
	p.Min, p.Max = new(low), new(high)
	return p
}

func atLeast(p Param, low float64) Param {
	p.Min = new(low)
	return p
}

func oneOfValues(p Param, values ...string) Param {
	p.Enum = values
	return p
}

func maxItems(p Param, n int) Param {
	p.MaxItems = n
	return p
}

var (
	pOffset     = atLeast(param("offset", TypeInteger, "Index of the first item of the page. The default is 0."), 0)
	pLimit      = between(param("limit", TypeInteger, "Most items on the page. The default depends on the method."), 1, 500)
	pIfRevision = atLeast(param("if_revision", TypeInteger, "Refuse the edit with conflict when the queue changed after this revision. New details of a track do not count."), 0)
	pProvider   = required(param("provider", TypeString, "Key of the provider, from provider.list."))
	pSaved      = param("provider", TypeString, "Key of a provider that can save playlists. The default is local.")
	pEnabled    = param("enabled", TypeBoolean, "true turns it on and false turns it off. Without it the method toggles.")
)

func pageParams(params ...Param) []Param {
	return append(params, pOffset, pLimit)
}

// DefaultRegistry returns every method of protocol version 3.
func DefaultRegistry() *Registry {
	return NewRegistry(catalog()...)
}

func catalog() []Method {
	server := func(m Method) Method { m.Server = true; return m }
	control := func(m Method) Method { m.Plugin = "control"; return m }
	library := func(m Method) Method { m.Plugin = "library"; return m }
	state := func(m Method) Method { m.ReturnsState = true; return m }
	long := func(m Method) Method { m.Long = true; return m }

	return []Method{
		server(Method{Name: "capabilities", Description: "List the methods, the event topics and the version of the server."}),
		server(Method{Name: "job.get", Description: "Read a job.", Params: []Param{
			required(param("id", TypeString, "ID of the job.")),
		}}),
		server(long(Method{Name: "job.wait", Description: "Wait until a job ends or the timeout passes, then read the job.", Params: []Param{
			required(param("id", TypeString, "ID of the job.")),
			between(param("timeout", TypeNumber, "Most seconds to wait. The default is 30."), 0, 600),
		}})),
		server(Method{Name: "job.cancel", Description: "Cancel a job that has not ended.", Params: []Param{
			required(param("id", TypeString, "ID of the job.")),
		}}),
		server(Method{Name: "job.list", Description: "List the jobs that the server keeps, the newest first."}),
		server(Method{Name: "events.subscribe", Description: "Add topics to the event stream of this connection. The retained event of each new topic follows the response.", Params: []Param{
			required(maxItems(param("topics", TypeStrings, "Topics such as state, player, queue, settings, job or plugin.<id>.<topic>."), 32)),
		}}),
		server(Method{Name: "events.unsubscribe", Description: "Remove topics from the event stream of this connection. Without topics, remove all.", Params: []Param{
			maxItems(param("topics", TypeStrings, "Topics to remove."), 32),
		}}),

		{Name: "state.get", Description: "Read the runtime state."},
		{Name: "spectrum.get", Description: "Read the visualizer bands."},
		{Name: "keymap.get", Description: "Read the keys of the screen that owns the keyboard, as the keymap overlay lists them."},

		control(state(Method{Name: "player.play", Description: "Start or resume playback."})),
		control(state(Method{Name: "player.pause", Description: "Pause playback."})),
		control(state(Method{Name: "player.toggle", Description: "Pause or resume playback."})),
		control(state(Method{Name: "player.stop", Description: "Stop playback."})),
		control(state(Method{Name: "player.next", Description: "Play the next track."})),
		control(state(Method{Name: "player.prev", Description: "Play the previous track, or restart the track after its first seconds."})),
		control(state(Method{Name: "player.seek", Description: "Seek in the track that plays.", OneOf: []string{"position", "delta", "percent"}, Params: []Param{
			between(param("position", TypeNumber, "Position in seconds from the start."), 0, float64(maxSeekSeconds)),
			between(param("delta", TypeNumber, "Seconds to move forward, or back when negative."), -float64(maxSeekSeconds), float64(maxSeekSeconds)),
			between(param("percent", TypeNumber, "Position as a percent of the duration."), 0, 100),
		}})),
		control(state(Method{Name: "player.volume", Description: "Set or change the volume. This also unmutes.", OneOf: []string{"db", "delta"}, Params: []Param{
			between(param("db", TypeNumber, "Volume in dB. The player keeps it from the configured floor to +6."), -90, 6),
			between(param("delta", TypeNumber, "dB to add, or to remove when negative."), -96, 96),
		}})),
		control(state(Method{Name: "player.mute", Description: "Mute or unmute the output.", Params: []Param{pEnabled}})),
		control(state(Method{Name: "player.speed", Description: "Set or change the playback speed.", OneOf: []string{"ratio", "delta"}, Params: []Param{
			between(param("ratio", TypeNumber, "Speed ratio. 1 is normal speed."), 0.25, 2),
			between(param("delta", TypeNumber, "Ratio to add, or to remove when negative."), -2, 2),
		}})),
		control(state(Method{Name: "player.mono", Description: "Turn mono output on or off.", Params: []Param{pEnabled}})),

		control(Method{Name: "queue.list", Description: "List the tracks of the queue.", Params: pageParams()}),
		control(state(long(Method{Name: "queue.add", Description: "Add files, folders, playlists, URLs or tracks to the queue. Paths, folders, playlist files, feeds and URLs resolve as on the command line.", OneOf: []string{"paths", "tracks"}, Params: []Param{
			maxItems(param("paths", TypeStrings, "Absolute paths, globs, playlist files, URLs or provider URIs."), MaxListItems),
			maxItems(param("tracks", TypeTracks, "Tracks as a provider list returns them. They are added as described."), MaxListItems),
			param("next", TypeBoolean, "Add the tracks after the current track, to play next. The default adds them at the end."),
			param("play", TypeBoolean, "Play the first added track now."),
			param("play_if_stopped", TypeBoolean, "Play the first added track only if the player is stopped, no track or feed is loading and no stream waits for a restart. An explicit play takes precedence."),
			pIfRevision,
		}}))),
		library(state(long(Method{Name: "queue.load", Description: "Replace the queue with a playlist or an album of a provider, and play it.", OneOf: []string{"playlist", "album"}, Params: []Param{
			param("provider", TypeString, "Key of the provider. The default is local."),
			param("playlist", TypeString, "ID of the playlist."),
			param("album", TypeString, "ID of the album."),
			atLeast(param("index", TypeInteger, "Index of the track to play first. The default is the track where the provider continues the playlist, or 0."), 0),
		}}))),
		control(state(Method{Name: "queue.play", Description: "Play the track at an index of the queue.", Params: []Param{
			required(atLeast(param("index", TypeInteger, "Index in the queue, from 0."), 0)), pIfRevision,
		}})),
		control(state(Method{Name: "queue.remove", Description: "Remove the track at an index of the queue.", Params: []Param{
			required(atLeast(param("index", TypeInteger, "Index in the queue, from 0."), 0)), pIfRevision,
		}})),
		control(state(Method{Name: "queue.move", Description: "Move a track to a new index. The tracks between the two indexes move by one.", Params: []Param{
			required(atLeast(param("from", TypeInteger, "Index of the track, from 0."), 0)),
			required(atLeast(param("to", TypeInteger, "New index of the track, from 0."), 0)),
			pIfRevision,
		}})),
		control(state(Method{Name: "queue.clear", Description: "Stop playback and remove all tracks from the queue.", Params: []Param{pIfRevision}})),
		control(state(Method{Name: "queue.reverse", Description: "Reverse the order of the queue.", Params: []Param{pIfRevision}})),
		control(state(Method{Name: "queue.shuffle", Description: "Turn shuffle on or off.", Params: []Param{pEnabled}})),
		control(state(Method{Name: "queue.repeat", Description: "Set the repeat mode. Without a mode, go to the next mode.", Params: []Param{
			oneOfValues(param("mode", TypeString, "off, all or one."), "off", "all", "one"),
		}})),

		control(Method{Name: "playnext.list", Description: "List the play-next order.", Params: pageParams()}),
		control(state(Method{Name: "playnext.add", Description: "Add a track of the queue to the end of the play-next order.", Params: []Param{
			required(atLeast(param("index", TypeInteger, "Index of the track in the queue, from 0."), 0)), pIfRevision,
		}})),
		control(state(Method{Name: "playnext.remove", Description: "Remove an entry from the play-next order.", Params: []Param{
			required(atLeast(param("index", TypeInteger, "Position in the play-next order, from 0."), 0)), pIfRevision,
		}})),
		control(state(Method{Name: "playnext.move", Description: "Move an entry of the play-next order to a new position.", Params: []Param{
			required(atLeast(param("from", TypeInteger, "Position of the entry, from 0."), 0)),
			required(atLeast(param("to", TypeInteger, "New position of the entry, from 0."), 0)),
			pIfRevision,
		}})),
		control(state(Method{Name: "playnext.clear", Description: "Remove all entries from the play-next order.", Params: []Param{pIfRevision}})),

		control(state(Method{Name: "track.favorite", Description: "Add a track to the favorites or remove it.", Params: []Param{
			param("track", TypeTrack, "The track. The default is the track that plays."),
			pEnabled,
		}})),
		control(state(long(Method{Name: "track.rate", Description: "Rate a track on a provider that keeps ratings.", Params: []Param{
			required(between(param("rating", TypeInteger, "Stars from 1 to 5, or 0 to remove the rating."), 0, 5)),
			param("track", TypeTrack, "The track. The default is the track that plays."),
		}}))),
		long(Method{Name: "track.save", Description: "Download the yt-dlp track that plays, such as a YouTube track, to the download directory."}),
		library(long(Method{Name: "lyrics.get", Description: "Find the lyrics of the track that plays."})),

		control(Method{Name: "eq.get", Description: "Read the equalizer, its band frequencies and its presets."}),
		control(state(Method{Name: "eq.set", Description: "Select a preset, or set the gain of all 10 bands.", OneOf: []string{"preset", "bands"}, Params: []Param{
			param("preset", TypeString, "Name of a preset from eq.get, or Custom for the saved custom curve."),
			between(Param{Name: "bands", Type: TypeNumbers, Items: 10, Description: "Gain of each band in dB, from -12 to 12."}, -12, 12),
		}})),
		control(state(Method{Name: "eq.band", Description: "Set the gain of one band. The equalizer then uses the Custom preset.", Params: []Param{
			required(between(param("band", TypeInteger, "Band from 0 to 9."), 0, 9)),
			required(between(param("gain", TypeNumber, "Gain in dB."), -12, 12)),
		}})),

		control(long(Method{Name: "device.list", Description: "List the audio output devices."})),
		control(state(long(Method{Name: "device.set", Description: "Switch the audio output device and save it in the config.", Params: []Param{
			required(param("name", TypeString, "Name of the device, from device.list.")),
		}}))),
		control(Method{Name: "theme.list", Description: "List the themes."}),
		control(state(Method{Name: "theme.set", Description: "Select a theme and save it in the config.", Params: []Param{
			required(param("name", TypeString, "Name of the theme, from theme.list.")),
		}})),
		control(Method{Name: "visualizer.list", Description: "List the visualizers."}),
		control(state(Method{Name: "visualizer.set", Description: "Select a visualizer and save it in the config.", Params: []Param{
			required(param("name", TypeString, "Name of the visualizer, from visualizer.list.")),
		}})),
		control(state(Method{Name: "visualizer.next", Description: "Select the next visualizer and save it in the config."})),
		control(state(Method{Name: "sleep.set", Description: "Set the sleep timer, which stops playback when it ends.", Params: []Param{
			required(between(param("minutes", TypeInteger, "Minutes from now. 0 turns the timer off."), 0, 1440)),
		}})),
		{Name: "app.quit", Description: "Save the resume position and quit cliamp."},

		library(Method{Name: "provider.list", Description: "List the providers and what each one can do."}),
		library(long(Method{Name: "provider.playlists", Description: "List the playlists of a provider.", Params: pageParams(pProvider)})),
		library(long(Method{Name: "provider.refresh", Description: "Drop the lists, the tracks and the refused password that cliamp keeps for a provider, then read its playlists again.", Params: []Param{pProvider}})),
		library(long(Method{Name: "provider.tracks", Description: "List the tracks of a playlist.", Params: pageParams(pProvider,
			required(param("playlist", TypeString, "ID of the playlist.")))})),
		library(long(Method{Name: "provider.search", Description: "Search the tracks of a provider.", Params: []Param{pProvider,
			required(param("query", TypeString, "Search text.")), pOffset,
			between(param("limit", TypeInteger, "Most matches on the page. The default is 25."), 1, 100)}})),
		library(long(Method{Name: "provider.related", Description: "List the tracks that a provider relates to a track, such as a song radio. The queue does not change.", Params: []Param{pProvider,
			required(param("track", TypeTrack, "The seed track, as a provider list returns it.")),
			between(param("limit", TypeInteger, "Most tracks in the result. The default is 25."), 1, 100)}})),
		library(long(Method{Name: "provider.artists", Description: "List the artists of a provider.", Params: pageParams(pProvider)})),
		library(long(Method{Name: "provider.artist_albums", Description: "List the albums of an artist.", Params: pageParams(pProvider,
			required(param("artist", TypeString, "ID of the artist.")))})),
		library(long(Method{Name: "provider.albums", Description: "List the albums of a provider.", Params: pageParams(pProvider,
			param("sort", TypeString, "Sort order, from the sorts of the result. The default is the provider default."))})),
		library(long(Method{Name: "provider.album_tracks", Description: "List the tracks of an album.", Params: pageParams(pProvider,
			required(param("album", TypeString, "ID of the album.")))})),
		library(long(Method{Name: "provider.catalog", Description: "Load a page of the catalog of a provider, then list its playlists.", Params: pageParams(pProvider)})),
		library(long(Method{Name: "provider.favorite", Description: "Add a playlist of a provider to the favorites, or remove it.", Params: []Param{
			pProvider, required(param("playlist", TypeString, "ID of the playlist.")),
		}})),

		library(long(Method{Name: "playlist.create", Description: "Create a saved playlist.", Params: []Param{
			pSaved, required(param("name", TypeString, "Name of the playlist.")),
		}})),
		library(long(Method{Name: "playlist.rename", Description: "Rename a saved playlist.", Params: []Param{
			pSaved, required(param("playlist", TypeString, "ID of the playlist.")),
			required(param("name", TypeString, "New name.")),
		}})),
		library(long(Method{Name: "playlist.delete", Description: "Delete a saved playlist.", Params: []Param{
			pSaved, required(param("playlist", TypeString, "ID of the playlist.")),
		}})),
		library(long(Method{Name: "playlist.add", Description: "Add tracks to a saved playlist. A track that the playlist has is skipped.", Params: []Param{
			pSaved, required(param("playlist", TypeString, "ID of the playlist.")),
			required(maxItems(param("tracks", TypeTracks, "The tracks."), MaxListItems)),
		}})),
		library(long(Method{Name: "playlist.remove", Description: "Remove the track at an index of a saved playlist.", Params: []Param{
			pSaved, required(param("playlist", TypeString, "ID of the playlist.")),
			required(atLeast(param("index", TypeInteger, "Index in the playlist, from 0."), 0)),
		}})),
		library(long(Method{Name: "playlist.replace", Description: "Replace the tracks of a saved playlist, in order.", Params: []Param{
			pSaved, required(param("playlist", TypeString, "ID of the playlist.")),
			required(maxItems(param("tracks", TypeTracks, "The tracks."), MaxListItems)),
		}})),

		library(long(Method{Name: "history.list", Description: "List the tracks that played, the newest first.", Params: []Param{
			between(param("limit", TypeInteger, "Most entries. The default is 50."), 1, 500),
		}})),
		library(long(Method{Name: "history.clear", Description: "Remove all entries from the history."})),

		{Name: "plugin.list", Description: "List the plugin commands that plugin.call accepts."},
		long(Method{Name: "plugin.call", Description: "Run a plugin command.", Params: []Param{
			required(param("plugin", TypeString, "ID of the plugin.")),
			required(param("command", TypeString, "Name of the command.")),
			maxItems(param("args", TypeStrings, "Arguments of the command."), 64),
		}}),
		long(Method{Name: "plugin.reload", Description: "Load the approved code of the active plugins again.", Params: []Param{
			param("plugin", TypeString, "ID of one plugin. The default reloads all."),
		}}),
	}
}
