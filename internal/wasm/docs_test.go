package wasm

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestGuidePermissions checks that the permission table of
// docs/plugin-development.md names each manifest permission once.
func TestGuidePermissions(t *testing.T) {
	path := filepath.Join("..", "..", "docs", "plugin-development.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	_, section, ok := strings.Cut(text, "\n## Request permissions\n")
	if !ok {
		t.Fatalf("%s has no permission section", path)
	}
	section, _, _ = strings.Cut(section, "\n## ")
	var got []string
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-z]+)(?::[^`]*)?` \\|").FindAllStringSubmatch(section, -1) {
		got = append(got, m[1])
	}
	want := strings.Fields(permissions)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s lists %v, want %v", path, got, want)
	}
}
