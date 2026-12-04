package cmd

import (
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/theme"
)

func TestWrapPlainBreaksLongProviderIntro(t *testing.T) {
	s := setupStylesFromTheme(theme.Default())
	text := "Stream your purchased Bandcamp collection (official Subsonic API, open beta)."
	lines := wrapPlain(s.dim, text, 45)
	if len(lines) < 2 {
		t.Fatalf("got %d lines %v, want wrapped copy", len(lines), lines)
	}
	if strings.HasPrefix(lines[1], "Stream") {
		t.Fatalf("continuation should not realign to column zero: %q", lines[1])
	}
}
