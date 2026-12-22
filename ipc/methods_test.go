package ipc

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestRegistryCheck(t *testing.T) {
	registry := DefaultRegistry()
	topics := `{"topics":[` + strings.TrimSuffix(strings.Repeat(`"state",`, 33), ",") + `]}`
	long := `{"name":"` + strings.Repeat("a", maxStringLength+1) + `"}`
	pathList := func(n int) string {
		return `{"paths":[` + strings.TrimSuffix(strings.Repeat(`"/a",`, n), ",") + `]}`
	}
	tests := []struct {
		name, method, params, code, message string
	}{
		{"no params", "player.next", ``, "", ""},
		{"null params", "player.next", `null`, "", ""},
		{"empty object", "player.next", `{}`, "", ""},
		{"null value counts as absent", "player.mute", `{"enabled":null}`, "", ""},
		{"params not an object", "player.next", `"x"`, CodeInvalidParams, "params must be a JSON object"},
		{"unknown parameter", "player.next", `{"force":true}`, CodeInvalidParams, `player.next has no parameter "force"`},
		{"first bad name in order", "player.next", `{"zeta":1,"alpha":1}`, CodeInvalidParams, `player.next has no parameter "alpha"`},
		{"missing required", "queue.play", `{}`, CodeInvalidParams, `queue.play needs the parameter "index"`},
		{"null required", "queue.play", `{"index":null}`, CodeInvalidParams, `queue.play needs the parameter "index"`},
		{"integer as string", "queue.play", `{"index":"1"}`, CodeInvalidParams, `parameter "index" must be an integer`},
		{"integer with fraction", "queue.play", `{"index":1.5}`, CodeInvalidParams, `parameter "index" must be an integer`},
		{"integer in exponent form", "queue.play", `{"index":1e2}`, CodeInvalidParams, `parameter "index" must be an integer`},
		{"integer below min", "queue.play", `{"index":-1}`, CodeInvalidParams, `parameter "index" must be 0 or more`},
		{"number out of range", "player.volume", `{"db":7}`, CodeInvalidParams, `parameter "db" must be from -90 to 6`},
		{"number as string", "player.volume", `{"db":"loud"}`, CodeInvalidParams, `parameter "db" must be a finite number`},
		{"one of none", "player.volume", `{}`, CodeInvalidParams, `player.volume needs exactly one of "db" or "delta"`},
		{"one of both", "player.volume", `{"db":-3,"delta":1}`, CodeInvalidParams, `player.volume needs exactly one of "db" or "delta"`},
		{"one of with a null", "player.volume", `{"db":-3,"delta":null}`, "", ""},
		{"one of three", "player.seek", `{}`, CodeInvalidParams, `player.seek needs exactly one of "position", "delta" or "percent"`},
		{"position overflows duration", "player.seek", `{"position":10000000000}`, CodeInvalidParams, `parameter "position" must be from 0 to 9223372036`},
		{"delta overflows duration", "player.seek", `{"delta":-10000000000}`, CodeInvalidParams, `parameter "delta" must be from -9223372036 to 9223372036`},
		{"one of skips an empty list", "queue.add", `{"paths":[],"tracks":[{"path":"/a.flac"}]}`, "", ""},
		{"boolean as string", "player.mute", `{"enabled":"yes"}`, CodeInvalidParams, `parameter "enabled" must be true or false`},
		{"enum", "queue.repeat", `{"mode":"twice"}`, CodeInvalidParams, `parameter "mode" must be "off", "all" or "one"`},
		{"enum ignores case", "queue.repeat", `{"mode":"ALL"}`, "", ""},
		{"blank required string", "theme.set", `{"name":"  "}`, CodeInvalidParams, `parameter "name" must not be empty`},
		{"string as number", "theme.set", `{"name":3}`, CodeInvalidParams, `parameter "name" must be a string`},
		{"long string", "theme.set", long, CodeInvalidParams, `parameter "name" is longer than 8192 bytes`},
		{"string list with a number", "queue.add", `{"paths":["/a",3]}`, CodeInvalidParams, `parameter "paths" must be a list of strings`},
		{"string list with a blank", "queue.add", `{"paths":["/a",""]}`, CodeInvalidParams, `parameter "paths" must not hold an empty string`},
		{"empty plugin argument", "plugin.call", `{"plugin":"test","command":"echo","args":[""," "]}`, "", ""},
		{"null plugin argument", "plugin.call", `{"plugin":"test","command":"echo","args":[null]}`, CodeInvalidParams, `parameter "args" must be a list of strings`},
		{"list too long", "events.subscribe", topics, CodeInvalidParams, `parameter "topics" must hold 32 items or less`},
		{"longest path list", "queue.add", pathList(MaxListItems), "", ""},
		{"path list too long", "queue.add", pathList(MaxListItems + 1), CodeInvalidParams, `parameter "paths" must hold 1000 items or less`},
		{"empty required list", "events.subscribe", `{"topics":[]}`, CodeInvalidParams, `parameter "topics" must not be empty`},
		{"number list of the wrong length", "eq.set", `{"bands":[1,2]}`, CodeInvalidParams, `parameter "bands" must hold 10 items`},
		{"number list out of range", "eq.set", `{"bands":[0,0,0,0,0,0,0,0,0,13]}`, CodeInvalidParams, `parameter "bands" must be from -12 to 12`},
		{"number list", "eq.set", `{"bands":[0,1,2,3,4,5,6,7,8,-12]}`, "", ""},
		{"null band", "eq.set", `{"bands":[0,1,2,3,4,5,6,7,8,null]}`, CodeInvalidParams, `parameter "bands" must be a list of finite numbers`},
		{"track without a path", "track.favorite", `{"track":{"title":"x"}}`, CodeInvalidParams, `parameter "track" must be a track object with a path`},
		{"tracks without a path", "playlist.add", `{"playlist":"p","tracks":[{"path":""}]}`, CodeInvalidParams, `parameter "tracks" must hold tracks with a path`},
		{"tracks", "playlist.add", `{"playlist":"p","tracks":[{"path":"/a.mp3","title":"A"}]}`, "", ""},
		{"related", "provider.related", `{"provider":"spotify","track":{"path":"spotify:track:1"},"limit":10}`, "", ""},
		{"related without a provider", "provider.related", `{"track":{"path":"spotify:track:1"}}`, CodeInvalidParams, `provider.related needs the parameter "provider"`},
		{"related without a track", "provider.related", `{"provider":"spotify"}`, CodeInvalidParams, `provider.related needs the parameter "track"`},
		{"related track without a path", "provider.related", `{"provider":"spotify","track":{"title":"x"}}`, CodeInvalidParams, `parameter "track" must be a track object with a path`},
		{"related limit above max", "provider.related", `{"provider":"spotify","track":{"path":"a"},"limit":101}`, CodeInvalidParams, `parameter "limit" must be from 1 to 100`},
		{"unknown method", "player.dance", ``, CodeUnknownMethod, `unknown method "player.dance": call capabilities for the list of methods`},
		{"renamed method", "runtime.next", ``, CodeUnknownMethod, `unknown method "runtime.next": cliamp 3 uses player.next`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := registry.Check(tt.method, json.RawMessage(tt.params))
			if tt.code == "" {
				if err != nil {
					t.Fatalf("Check() error = %v", err)
				}
				return
			}
			if err == nil || err.Code != tt.code || err.Message != tt.message {
				t.Fatalf("Check() error = %v, want %s: %s", err, tt.code, tt.message)
			}
		})
	}
}

func TestDecodeUsesOnlyCheckedValues(t *testing.T) {
	_, p, err := DefaultRegistry().Decode("player.mute", json.RawMessage(`{"enabled":false,"ENABLED":null}`))
	if err != nil || p.Enabled == nil || *p.Enabled {
		t.Fatalf("enabled = %v, error = %v, want explicit false", p.Enabled, err)
	}
}

func TestRegistryDisable(t *testing.T) {
	registry := DefaultRegistry()
	registry.Disable("headless mode has no theme", "theme.set")
	_, err := registry.Check("theme.set", json.RawMessage(`{"name":"nord"}`))
	if err == nil || err.Code != CodeUnavailable || err.Message != "theme.set is not available: headless mode has no theme" {
		t.Fatalf("Check() error = %v", err)
	}
	if _, ok := registry.Lookup("theme.set"); ok {
		t.Fatal("Lookup finds a disabled method")
	}
	if slices.ContainsFunc(registry.Methods(), func(m Method) bool { return m.Name == "theme.set" }) {
		t.Fatal("Methods lists a disabled method")
	}
}

func TestRegistryReturnsCopies(t *testing.T) {
	registry := DefaultRegistry()
	m, _ := registry.Lookup("queue.repeat")
	m.Params[0].Enum[0] = "changed"
	again, _ := registry.Lookup("queue.repeat")
	if again.Params[0].Enum[0] != "off" {
		t.Fatal("a change to a returned method changed the registry")
	}
}

// TestDefaultRegistryIsConsistent checks the catalog against the rules that
// the server and the docs depend on.
func TestDefaultRegistryIsConsistent(t *testing.T) {
	fields := map[string]bool{}
	paramsType := reflect.TypeFor[Params]()
	for i := range paramsType.NumField() {
		name, _, _ := strings.Cut(paramsType.Field(i).Tag.Get("json"), ",")
		fields[name] = true
	}
	types := []ParamType{TypeString, TypeInteger, TypeNumber, TypeBoolean, TypeStrings, TypeNumbers, TypeTrack, TypeTracks}

	methods := DefaultRegistry().Methods()
	names := map[string]bool{}
	for _, m := range methods {
		names[m.Name] = true
		if m.Description == "" || !strings.HasSuffix(m.Description, ".") {
			t.Errorf("%s: the description must be a sentence: %q", m.Name, m.Description)
		}
		if m.Plugin != "" && m.Plugin != "control" && m.Plugin != "library" {
			t.Errorf("%s: unknown plugin permission %q", m.Name, m.Plugin)
		}
		if m.Server && m.Plugin != "" {
			t.Errorf("%s: plugins cannot call a method of the server", m.Name)
		}
		if m.Server && m.ReturnsState {
			t.Errorf("%s: a method of the server cannot return the state", m.Name)
		}
		seen := map[string]bool{}
		for _, p := range m.Params {
			if seen[p.Name] {
				t.Errorf("%s: parameter %q appears twice", m.Name, p.Name)
			}
			seen[p.Name] = true
			if !fields[p.Name] {
				t.Errorf("%s: parameter %q has no field in Params, so the runtime never reads it", m.Name, p.Name)
			}
			if !slices.Contains(types, p.Type) {
				t.Errorf("%s: parameter %q has unknown type %q", m.Name, p.Name, p.Type)
			}
			if p.Description == "" || !strings.HasSuffix(p.Description, ".") {
				t.Errorf("%s: parameter %q needs a description that is a sentence", m.Name, p.Name)
			}
			if p.Min != nil && p.Max != nil && *p.Min > *p.Max {
				t.Errorf("%s: parameter %q has min above max", m.Name, p.Name)
			}
			if strings.HasSuffix(string(p.Type), "[]") && p.Items == 0 && p.MaxItems == 0 {
				t.Errorf("%s: the schema of the list %q has no items or max_items", m.Name, p.Name)
			}
		}
		for _, name := range m.OneOf {
			if p, ok := m.Param(name); !ok || p.Required {
				t.Errorf("%s: one_of names %q, which is not an optional parameter", m.Name, name)
			}
		}
	}
	for old, replacement := range renamedMethods {
		if names[old] {
			t.Errorf("renamed method %s is still a method", old)
		}
		for alternative := range strings.SplitSeq(strings.ReplaceAll(replacement, " or ", ", "), ", ") {
			name, _, _ := strings.Cut(alternative, " ")
			if !names[name] {
				t.Errorf("renamed method %s points to %s, which is not a method", old, name)
			}
		}
	}
	for _, name := range slices.Concat(HeadlessUnavailable, PluginMethods) {
		if !names[name] {
			t.Errorf("%s is not a method", name)
		}
	}
}

func TestQuotedList(t *testing.T) {
	tests := []struct {
		names []string
		want  string
	}{
		{[]string{"a"}, `"a"`},
		{[]string{"a", "b"}, `"a" or "b"`},
		{[]string{"a", "b", "c"}, `"a", "b" or "c"`},
	}
	for _, tt := range tests {
		if got := quotedList(tt.names); got != tt.want {
			t.Errorf("quotedList(%v) = %s, want %s", tt.names, got, tt.want)
		}
	}
}

func TestKeymapGetIsAPlainRead(t *testing.T) {
	method, ok := DefaultRegistry().Lookup("keymap.get")
	if !ok {
		t.Fatal("keymap.get is not a method")
	}
	if method.Plugin != "" || method.ReturnsState || method.Long || len(method.Params) != 0 {
		t.Errorf("keymap.get = %+v, want a plain read with no parameters and no plugin permission", method)
	}
	if !slices.Contains(HeadlessUnavailable, "keymap.get") {
		t.Error("headless mode has no keys, so keymap.get must be in HeadlessUnavailable")
	}
	tests := []struct{ method, want string }{
		{"keymap.get", HeadlessKeymapReason},
		{"theme.set", HeadlessReason},
		{"visualizer.next", HeadlessReason},
	}
	for _, tt := range tests {
		if got := HeadlessReasonOf(tt.method); got != tt.want {
			t.Errorf("HeadlessReasonOf(%s) = %q, want %q", tt.method, got, tt.want)
		}
	}
}
