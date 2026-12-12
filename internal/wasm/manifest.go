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

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

const (
	ABI         = 1
	MaxFile     = 8 << 20
	MaxMessage  = 8 << 20
	maxManifest = 64 << 10
	section     = "cliamp"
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
}

type Provider struct {
	Features   []string `json:"features,omitempty"`
	Schemes    []string `json:"schemes,omitempty"`
	CodePrompt string   `json:"code_prompt,omitempty"`
}

type Field struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Secret bool   `json:"secret,omitempty"`
}

const permissions = "control keymap ui layout image http websocket fs exec notify credentials library provider browser"
const features = "search resolve artists albums genres related artwork lyrics favorite rating report progress position resume write create delete rename save refresh auth page"
const events = "app.start app.quit playback.state playback.stop track.change track.scrobble queue.change queue.end player.seek player.volume player.mode player.eq"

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
	if err := validateList("permission", m.Permissions, permissions); err != nil {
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
	if p := m.Provider; p != nil {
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
	if len(manifest) > maxManifest || len(module) > MaxFile {
		return nil, errors.New("module or manifest too large")
	}
	content := append(binary.AppendUvarint(nil, uint64(len(section))), section...)
	content = append(content, manifest...)
	out := append(bytes.Clone(module), 0)
	out = append(binary.AppendUvarint(out, uint64(len(content))), content...)
	_, err := Inspect(out, "")
	return out, err
}

func readManifest(compiled wazero.CompiledModule, id string) (Manifest, error) {
	var m Manifest
	found := false
	for _, s := range compiled.CustomSections() {
		if s.Name() != section {
			continue
		}
		if found || len(s.Data()) > maxManifest {
			return m, errors.New("duplicate or oversized cliamp section")
		}
		found = true
		d := json.NewDecoder(bytes.NewReader(s.Data()))
		d.DisallowUnknownFields()
		if err := d.Decode(&m); err != nil {
			return m, fmt.Errorf("cliamp manifest: %w", err)
		}
		if d.Decode(new(any)) != io.EOF {
			return m, errors.New("trailing data in manifest")
		}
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
