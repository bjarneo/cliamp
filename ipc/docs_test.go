package ipc

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// docs/remote-control.md lists every method of the registry and every
// error code, and names no method that the registry does not have.
func TestRemoteControlDocMatchesTheRegistry(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "docs", "remote-control.md"))
	if err != nil {
		t.Fatal(err)
	}
	// A Windows checkout can have CRLF line ends.
	doc := strings.ReplaceAll(string(data), "\r\n", "\n")
	var names []string
	for _, m := range DefaultRegistry().Methods() {
		names = append(names, m.Name)
		if !strings.Contains(doc, "| `"+m.Name+"` |") {
			t.Errorf("docs/remote-control.md has no table row for %s", m.Name)
		}
	}
	for _, code := range []string{CodeInvalidVersion, CodeInvalidRequest, CodeUnknownMethod, CodeInvalidParams, CodeNotFound, CodeUnsupported, CodeConflict, CodeUnavailable, CodeCanceled, CodeFailed, CodeInternal} {
		if !strings.Contains(doc, "| `"+code+"` |") {
			t.Errorf("docs/remote-control.md has no row for the error code %s", code)
		}
	}
	if want := fmt.Sprintf("at most %d items", MaxListItems); !strings.Contains(doc, want) {
		t.Errorf("docs/remote-control.md does not name the limit of a list: %s", want)
	}
	// A table row of the method reference must name a method.
	start, end := strings.Index(doc, "\n## Methods\n"), strings.Index(doc, "\n## Events\n")
	if start < 0 || end < start {
		t.Fatal("docs/remote-control.md has no Methods section before its Events section")
	}
	row := regexp.MustCompile("(?m)^\\| `([a-z_]+\\.[a-z_.]+)` \\|")
	for _, match := range row.FindAllStringSubmatch(doc[start:end], -1) {
		if !slices.Contains(names, match[1]) {
			t.Errorf("docs/remote-control.md has a row for %s, which is not a method", match[1])
		}
	}
	// The text above the tables names each method whose schema gives limit
	// another range than 1 to 500 or a default of its own.
	intro, _, _ := strings.Cut(doc[start:end], "\n### ")
	for _, m := range DefaultRegistry().Methods() {
		limit, ok := m.Param("limit")
		own := ok && (*limit.Max != 500 || strings.Contains(limit.Description, "The default is "))
		if own && !strings.Contains(intro, "`"+m.Name+"`") {
			t.Errorf("the text above the method tables of docs/remote-control.md does not name the limit of %s", m.Name)
		}
	}
}
