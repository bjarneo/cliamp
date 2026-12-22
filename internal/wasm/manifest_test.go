package wasm

import (
	"bytes"
	"strings"
	"testing"
)

// The compile cache hashes the code that it gets. Two modules that differ only
// in their cliamp sections must give it the same bytes.
func TestCodeWithoutCliampSections(t *testing.T) {
	const header, types, functions = "\x00asm\x01\x00\x00\x00", "\x01\x01\x00", "\x03\x01\x00"
	custom := func(name, data string) string { return string(appendSection(nil, name, []byte(data))) }
	manifest, setup, names := custom(section, `{"id":"a"}`), custom(setupSection, `{"title":"A"}`), custom("name", "debug")
	for _, tt := range []struct {
		name, module, code string
		sections           []string
	}{
		{"no manifest", header + types + names, header + types + names, nil},
		{"manifest at the end", header + types + names + manifest, header + types + names, []string{`{"id":"a"}`}},
		{"manifest and setup", header + types + manifest + setup, header + types, []string{`{"id":"a"}`, `{"title":"A"}`}},
		{"manifest between other sections", header + setup + types + manifest + functions, header + types + functions, []string{`{"title":"A"}`, `{"id":"a"}`}},
		{"long manifest", header + custom(section, strings.Repeat("a", 300)) + types, header + types, []string{strings.Repeat("a", 300)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sections, ok := cliampSections([]byte(tt.module))
			if !ok || len(sections) != len(tt.sections) {
				t.Fatalf("%d sections, %v, want %d", len(sections), ok, len(tt.sections))
			}
			for i, s := range sections {
				if string(s.data) != tt.sections[i] {
					t.Errorf("section %d = %q, want %q", i, s.data, tt.sections[i])
				}
			}
			if code := withoutSections([]byte(tt.module), sections); string(code) != tt.code {
				t.Errorf("code = %q, want %q", code, tt.code)
			}
		})
	}
	for name, module := range map[string]string{
		"empty":                "",
		"other file":           "not a module",
		"section without size": header + "\x01",
		"section past the end": header + "\x01\x05\x00",
		"name past the end":    header + "\x00\x02\x05a",
		"section without name": header + "\x00\x00",
	} {
		sections, ok := cliampSections([]byte(module))
		if ok || !bytes.Equal(withoutSections([]byte(module), sections), []byte(module)) {
			t.Errorf("%s: a broken module must reach the compiler as it is", name)
		}
	}
}

func TestValidatePermissionsIPC(t *testing.T) {
	valid := [][]string{
		{"ipc:$XDG_RUNTIME_DIR/discord-ipc-*"},
		{"ipc:discord-ipc-*"},
		{"control", "ipc:$TMPDIR/discord-ipc-*", "ipc:/tmp/discord-ipc-*"},
		{`ipc:\\.\pipe\discord-ipc-*`},
	}
	for _, permissions := range valid {
		if err := validatePermissions(permissions); err != nil {
			t.Errorf("validatePermissions(%v) = %v, want nil", permissions, err)
		}
	}

	invalid := [][]string{
		{"ipc"},
		{"ipc:"},
		{"ipc:$HOME/discord-ipc-*"},
		{"ipc:/var/run/discord-ipc-*"},
		{"ipc:https://example.org"},
		{"ipc:/tmp/*/discord-ipc"},
		{"ipc:/tmp/discord-ipc-*", "ipc:/tmp/discord-ipc-*"},
		{"unknown"},
	}
	for _, permissions := range invalid {
		err := validatePermissions(permissions)
		if err == nil {
			t.Errorf("validatePermissions(%v) = nil, want error", permissions)
			continue
		}
		if !strings.Contains(err.Error(), "permission") {
			t.Errorf("validatePermissions(%v) error = %q, want permission wording", permissions, err)
		}
	}
}
