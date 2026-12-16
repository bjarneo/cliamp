package wasm

import (
	"strings"
	"testing"
)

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
