package pluginmgr

import (
	"bytes"
	"strings"
	"testing"
)

func TestShowApprovalShowsExactIPCPattern(t *testing.T) {
	var buf bytes.Buffer
	old := output
	output = &buf
	t.Cleanup(func() { output = old })

	const pattern = "ipc:$TMPDIR/discord-ipc-*"
	showApproval("abc123", []string{"control", pattern})
	text := buf.String()
	for _, want := range []string{pattern, "High-risk local IPC access", "raw byte streams", "not available yet", "on Windows also single-component named pipes", "[plugins] allowed_ipc"} {
		if !strings.Contains(text, want) {
			t.Errorf("approval output missing %q:\n%s", want, text)
		}
	}
}
