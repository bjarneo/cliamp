//go:build linux

package e2e

import (
	"strings"
	"testing"
)

// TestProviderRelatedLocalFile checks that provider.related fails for a
// local file through the socket, says why, and leaves the queue alone.
func TestProviderRelatedLocalFile(t *testing.T) {
	e := newEnv(t)
	lib := fx.library
	e.startDaemon(fx.libraryDir)
	before := e.queueTitles()
	if len(before) != len(lib) {
		t.Fatalf("queue = %v, want %d tracks", before, len(lib))
	}

	f := e.reject("provider.related", map[string]any{
		"provider": "local",
		"track":    map[string]any{"path": lib[0].path},
	})
	if f.Code != "unsupported" || !strings.Contains(f.Message, "does not support related tracks") {
		t.Fatalf("provider.related error = %s: %s, want unsupported with the reason", f.Code, f.Message)
	}
	if after := e.queueTitles(); !sameList(before, after) {
		t.Fatalf("queue after = %v, want %v", after, before)
	}
}
