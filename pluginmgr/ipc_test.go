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
	showApproval("abc123", []string{"control", pattern}, nil)
	text := buf.String()
	for _, want := range []string{pattern, "High-risk local IPC access", "raw byte streams", "on Windows also single-component named pipes", "[plugins] allowed_ipc"} {
		if !strings.Contains(text, want) {
			t.Errorf("approval output missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "not available"+" yet") {
		t.Errorf("approval output says that local IPC is not available:\n%s", text)
	}
}
