package pluginipc

import (
	"strings"
	"testing"
)

func TestParsePattern(t *testing.T) {
	valid := []string{
		`ipc:$XDG_RUNTIME_DIR/discord-ipc-*`,
		`ipc:$TMPDIR/discord-ipc-*`,
		`ipc:$TMP/discord-ipc-0`,
		`ipc:$TEMP/app/discord-ipc-*`,
		`ipc:/tmp/discord-ipc-*`,
		`ipc:/tmp/foo.sock`,
		`ipc:$TMPDIR/app/com.discordapp.Discord/discord-ipc-*`,
		`ipc:discord-ipc-*`,
		`ipc:\\.\pipe\discord-ipc-*`,
		`ipc:\\.\pipe\discord-ipc-0`,
	}
	for _, permission := range valid {
		if err := ValidatePermission(permission); err != nil {
			t.Errorf("ValidatePermission(%q) = %v, want nil", permission, err)
		}
	}

	invalid := []string{
		`ipc`,
		`ipc:`,
		`ipc:$HOME/discord-ipc-*`,
		`ipc:/var/run/discord-ipc-*`,
		`ipc:/etc/passwd`,
		`ipc:/tmp/../etc/passwd`,
		`ipc:/tmp/*/discord-ipc-*`,
		`ipc:/tmp/*`,
		`ipc:/tmp/`,
		`ipc:/tmp//foo`,
		`ipc:http://127.0.0.1:6463`,
		`ipc:\\.\pipe\`,
		`ipc:\\.\pipe\foo/bar`,
		`ipc:\\.\pipe\foo*bar\baz`,
		`ipc:/tmp/foo\bar`,
		`ipc:/tmp/foo sock`,
		"ipc:/tmp/foo\n",
		`ipc:$TMPDIR` + "/" + strings.Repeat("a", maxSegmentLen+1),
	}
	for _, permission := range invalid {
		if err := ValidatePermission(permission); err == nil {
			t.Errorf("ValidatePermission(%q) = nil, want error", permission)
		}
	}
}
