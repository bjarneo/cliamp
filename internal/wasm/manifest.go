// Package wasm implements the versioned cliamp module boundary.
package wasm

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/bjarneo/cliamp/internal/pluginipc"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

const (
	ABI          = 1
	MaxFile      = 64 << 20
	MaxMessage   = 8 << 20
	maxManifest  = 64 << 10
	section      = "cliamp"
	setupSection = "cliamp.setup"
)

// ID is also a file stem, a config key and one IPC topic segment.
var ID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

type Manifest struct {
	ABI         int               `json:"abi"`
	ID          string            `json:"id"`
	Name        string            `json:"name,omitempty"`
	Version     string            `json:"version,omitempty"`
	Description string            `json:"description,omitempty"`
	Permissions []string          `json:"permissions,omitempty"`
	Events      []string          `json:"events,omitempty"`
	Commands    []string          `json:"commands,omitempty"`
	Keys        map[string]string `json:"keys,omitempty"`
	Visualizer  bool              `json:"visualizer,omitempty"`
	Bands       int               `json:"bands,omitempty"`
	Provider    *Provider         `json:"provider,omitempty"`
	Fields      []Field           `json:"fields,omitempty"`
	Extensions  []string          `json:"extensions,omitempty"`
	Music       bool              `json:"-"`
	Setup       Setup             `json:"-"`
}

type Provider struct {
	AlbumSort    []View   `json:"album_sort,omitempty"`
	GenreSort    []View   `json:"genre_sort,omitempty"`
	Views        []View   `json:"views,omitempty"`
	Labels       []string `json:"labels,omitempty"`
	LegacyPrefix string   `json:"legacy_prefix,omitempty"`
	Features     []string `json:"features,omitempty"`
	Schemes      []string `json:"schemes,omitempty"`
	CodePrompt   string   `json:"code_prompt,omitempty"`
}

type View struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Field struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Secret bool   `json:"secret,omitempty"`
}

// Setup is a separate optional section so ABI 1 players can still read the
// original manifest. Only the manifest can declare fields or permissions.
type Setup struct {
	Intro    string               `json:"intro,omitempty"`
	Needs    []string             `json:"needs,omitempty"`
	Next     string               `json:"next,omitempty"`
	Shortcut string               `json:"shortcut,omitempty"`
	Fields   map[string]FieldHint `json:"fields,omitempty"`
}

type FieldHint struct {
	Min            *int     `json:"min,omitempty"`
	Max            *int     `json:"max,omitempty"`
	Help           string   `json:"help,omitempty"`
	Required       bool     `json:"required,omitempty"`
	RequiredUnless string   `json:"required_unless,omitempty"`
	Default        string   `json:"default,omitempty"`
	Choices        []string `json:"choices,omitempty"`
}

func (s Setup) validate(fields []Field) error {
	if k := s.Shortcut; k != "" && (len(k) != 1 || k[0] < 'A' || k[0] > 'Z') {
		return errors.New("setup shortcut must be one uppercase letter")
	}
	known := make(map[string]Field, len(fields))
	for _, f := range fields {
		known[f.Key] = f
	}
	text := append([]string{s.Intro, s.Next}, s.Needs...)
	for key, h := range s.Fields {
		f, ok := known[key]
		if !ok {
			return fmt.Errorf("setup refers to unknown field %q", key)
		}
		if k := h.RequiredUnless; k != "" && (known[k].Key == "" || k == key || h.Required) {
			return fmt.Errorf("invalid required_unless for %q", key)
		}
		if f.Secret && (h.Default != "" || len(h.Choices) > 0) {
			return fmt.Errorf("secret field %q cannot supply a default or choices", key)
		}
		if h.Min != nil && h.Max != nil && *h.Min > *h.Max {
			return fmt.Errorf("invalid range for %q", key)
		}
		if len(h.Choices) > 0 && (slices.Contains(h.Choices, "") || h.Default != "" && !slices.Contains(h.Choices, h.Default)) {
			return fmt.Errorf("invalid choices for %q", key)
		}
		text = append(text, h.Help, h.Default)
		text = append(text, h.Choices...)
	}
	for _, v := range text {
		if len(v) > 512 || strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return errors.New("setup text must be a single line of at most 512 bytes")
		}
	}
	return nil
}

const permissions = "control keymap ui layout image http websocket fs exec notify credentials library provider browser catalog telegram ipc"
const features = "search resolve artists albums genres genre_search genre_favorite related artwork lyrics favorite rating report progress position resume write create delete rename save refresh auth page window chats"
const events = "app.start app.quit playback.state playback.stop track.change track.scrobble queue.change queue.end player.seek player.volume player.mode player.eq theme.change"

func validateList(kind string, entries []string, allowed string) error {
	seen := make(map[string]bool)
	for _, s := range entries {
		if seen[s] || (allowed != "" && !slices.Contains(strings.Fields(allowed), s)) || (allowed == "" && !ID.MatchString(s)) {
			return fmt.Errorf("unknown or duplicate %s %q", kind, s)
		}
		seen[s] = true
	}
	return nil
}

func validatePermissions(entries []string) error {
	seen := make(map[string]bool)
	allowed := strings.Fields(permissions)
	for _, s := range entries {
		if seen[s] {
			return fmt.Errorf("unknown or duplicate permission %q", s)
		}
		seen[s] = true
		if s == "ipc" {
			return errors.New("ipc permission needs a pattern like ipc:<pattern>")
		}
		if rest, ok := strings.CutPrefix(s, pluginipc.Prefix); ok {
			if err := pluginipc.ValidatePermission(s); err != nil {
				return fmt.Errorf("invalid permission %q: %w", "ipc:"+rest, err)
			}
			continue
		}
		if !slices.Contains(allowed, s) {
			return fmt.Errorf("unknown or duplicate permission %q", s)
		}
	}
	return nil
}

func (m *Manifest) validate() error {
	if m.ABI != ABI {
		return fmt.Errorf("unsupported cliamp ABI %d, need %d", m.ABI, ABI)
	}
	if !ID.MatchString(m.ID) {
		return fmt.Errorf("invalid plugin ID %q", m.ID)
	}
	if m.Name == "" {
		m.Name = m.ID
	}
	if m.Bands != 0 && (!m.Visualizer || m.Bands != 64 && m.Bands != 128) {
		return errors.New("bands requires a visualizer and a value of 64 or 128")
	}
	if strings.TrimSpace(m.Name) != m.Name || len(m.Name) > 100 || strings.IndexFunc(m.Name, unicode.IsControl) >= 0 {
		return errors.New("invalid plugin name")
	}
	if err := validatePermissions(m.Permissions); err != nil {
		return err
	}
	if err := validateList("event", m.Events, events); err != nil {
		return err
	}
	if err := validateList("command", m.Commands, ""); err != nil {
		return err
	}
	if err := validateList("extension", m.Extensions, "lyrics artwork metadata resolver playlist"); err != nil {
		return err
	}
	if slices.Contains(m.Extensions, "resolver") && (!slices.Contains(m.Permissions, "provider") || m.Provider != nil) {
		return errors.New("standalone resolvers need the provider permission and no provider declaration")
	}
	if slices.Contains(m.Extensions, "playlist") && (slices.Contains(m.Commands, "import") || slices.Contains(m.Commands, "export")) {
		return errors.New("playlist extensions reserve import and export")
	}
	if len(m.Keys) > 0 && !slices.Contains(m.Permissions, "keymap") {
		return errors.New("keys require the keymap permission")
	}
	for key, desc := range m.Keys {
		if key == "" || strings.ToLower(strings.TrimSpace(key)) != key || strings.IndexFunc(key+desc, unicode.IsControl) >= 0 {
			return fmt.Errorf("invalid shortcut %q", key)
		}
	}
	var keys []string
	for _, f := range m.Fields {
		if f.Secret && !slices.Contains(m.Permissions, "credentials") {
			return errors.New("secret fields need the credentials permission")
		}
		keys = append(keys, f.Key)
	}
	if err := validateList("field", keys, ""); err != nil {
		return err
	}
	if err := m.Setup.validate(m.Fields); err != nil {
		return err
	}
	if p := m.Provider; p != nil {
		if len(p.Views) > 8 {
			return errors.New("too many provider views")
		}
		ids := []string{m.ID}
		for _, v := range p.Views {
			if v.Name == "" || len(v.Name) > 100 || strings.IndexFunc(v.Name, unicode.IsControl) >= 0 {
				return errors.New("invalid provider view name")
			}
			ids = append(ids, v.ID)
		}
		if err := validateList("view", ids, ""); err != nil {
			return err
		}
		if p.LegacyPrefix != "" && (!slices.Contains(p.Features, "resolve") || !slices.Contains([]string{m.ID + "://track/", m.ID + ":track:", m.ID + ":"}, p.LegacyPrefix) || slices.Contains([]string{"http", "https", "file", "ssh", "spotify", "plex", "plugin", "cliamp"}, m.ID)) {
			return errors.New("invalid legacy track prefix")
		}
		if len(p.Labels) != 0 && len(p.Labels) != 2 {
			return errors.New("provider labels need two names")
		}
		if p.CodePrompt != "" && (!slices.Contains(p.Features, "auth") || strings.IndexFunc(p.CodePrompt, unicode.IsControl) >= 0) {
			return errors.New("code_prompt needs auth and a single line of text")
		}
		if !slices.Contains(m.Permissions, "provider") {
			return errors.New("a provider needs the provider permission")
		}
		if err := validateList("provider feature", p.Features, features); err != nil {
			return err
		}
		if err := validateList("scheme", p.Schemes, ""); err != nil {
			return err
		}
		if len(p.Schemes) > 0 && !slices.Contains(p.Features, "resolve") {
			return errors.New("provider schemes need resolve")
		}
	}
	return nil
}

// Pack adds a manifest without executing the input module.
func Pack(module, manifest []byte) ([]byte, error) {
	return PackWithSetup(module, manifest, nil)
}

func PackWithSetup(module, manifest, setup []byte) ([]byte, error) {
	if len(manifest) > maxManifest || len(setup) > maxManifest || len(module) > MaxFile {
		return nil, errors.New("module or manifest too large")
	}
	out := appendSection(bytes.Clone(module), section, manifest)
	if setup != nil {
		out = appendSection(out, setupSection, setup)
	}
	_, err := Inspect(out, "")
	return out, err
}

func appendSection(out []byte, name string, data []byte) []byte {
	content := append(binary.AppendUvarint(nil, uint64(len(name))), name...)
	out = binary.AppendUvarint(append(out, 0), uint64(len(content)+len(data)))
	return append(append(out, content...), data...)
}

// ProviderManifest reads the section of a previously validated and approved
// file without compiling the module. Compile validates the ABI again on use.
func ProviderManifest(data []byte) (Manifest, bool) {
	m, ok := ApprovedManifest(data)
	return m, ok && m.Provider != nil && !m.Visualizer
}

// ApprovedManifest extracts setup metadata from a file whose digest the
// caller has already checked. Music modules have no cliamp section.
func ApprovedManifest(data []byte) (Manifest, bool) {
	sections, ok := cliampSections(data)
	if !ok {
		return Manifest{}, false
	}
	m, found, err := decodeSections(sections)
	if err != nil || !found || m.validate() != nil {
		return Manifest{}, false
	}
	return m, true
}

// cliampSection is a section of a module that holds a manifest and no code.
type cliampSection struct {
	name       string
	data       []byte
	start, end int // place of the whole section in the module
}

// cliampSections finds the cliamp sections of a module. It returns false for
// a broken module.
func cliampSections(module []byte) ([]cliampSection, bool) {
	if len(module) < 8 || string(module[:8]) != "\x00asm\x01\x00\x00\x00" {
		return nil, false
	}
	var sections []cliampSection
	for start := 8; start < len(module); {
		size, n := binary.Uvarint(module[start+1:])
		if n <= 0 || size > uint64(len(module)-start-1-n) {
			return nil, false
		}
		body := module[start+1+n:][:size]
		end := start + 1 + n + len(body)
		if module[start] == 0 {
			length, n := binary.Uvarint(body)
			if n <= 0 || length > uint64(len(body)-n) {
				return nil, false
			}
			name, data := string(body[n:][:length]), body[n:][length:]
			if name == section || name == setupSection {
				sections = append(sections, cliampSection{name, data, start, end})
			}
		}
		start = end
	}
	return sections, true
}

// withoutSections returns the code of a module. The compile cache hashes each
// byte that it gets, so a module with only another manifest keeps its
// compiled code.
func withoutSections(module []byte, sections []cliampSection) []byte {
	code, from := make([]byte, 0, len(module)), 0
	for _, s := range sections {
		code, from = append(code, module[from:s.start]...), s.end
	}
	return append(code, module[from:]...)
}

// decodeSections reads the manifest of a module. found is false when the
// module has no cliamp section.
func decodeSections(sections []cliampSection) (m Manifest, found bool, err error) {
	haveSetup := false
	for _, s := range sections {
		if s.name == setupSection {
			if haveSetup || len(s.data) > maxManifest {
				return m, found, errors.New("duplicate or oversized cliamp.setup section")
			}
			haveSetup = true
			if err := decodeManifest(s.data, &m.Setup); err != nil {
				return m, found, fmt.Errorf("setup: %w", err)
			}
			continue
		}
		if found || len(s.data) > maxManifest {
			return m, found, errors.New("duplicate or oversized cliamp section")
		}
		found = true
		if err := decodeManifest(s.data, &m); err != nil {
			return m, found, err
		}
	}
	return m, found, nil
}

func decodeManifest(data []byte, m any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(m); err != nil {
		return fmt.Errorf("cliamp manifest: %w", err)
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("trailing data in manifest")
	}
	return nil
}

func readManifest(compiled wazero.CompiledModule, sections []cliampSection, id string) (Manifest, error) {
	m, found, err := decodeSections(sections)
	if err != nil {
		return m, err
	}
	if !found {
		if compiled.ExportedFunctions()["music_vis_abi"] != nil {
			return musicManifest(compiled, id)
		}
		return m, errors.New("missing cliamp custom section")
	}
	if err := m.validate(); err != nil {
		return m, err
	}
	if compiled.ExportedMemories()["memory"] == nil || len(compiled.ImportedMemories()) > 0 {
		return m, errors.New("plugin must export its own memory")
	}
	for name, ret := range map[string]api.ValueType{"cliamp_alloc": api.ValueTypeI32, "cliamp_handle": api.ValueTypeI64, "cliamp_render": api.ValueTypeI64} {
		if name == "cliamp_render" && !m.Visualizer {
			continue
		}
		fn := compiled.ExportedFunctions()[name]
		if fn == nil || !slices.Equal(fn.ParamTypes(), []byte{api.ValueTypeI32}) || !slices.Equal(fn.ResultTypes(), []byte{ret}) {
			return m, fmt.Errorf("missing or invalid %s export", name)
		}
	}
	return m, nil
}
