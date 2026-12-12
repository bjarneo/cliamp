package luaplugin

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestSiteEventCount checks that the event count on the website matches the
// Event* constants in hooks.go. The test parses hooks.go, so a new constant
// needs no edit here.
func TestSiteEventCount(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "hooks.go", nil, 0)
	if err != nil {
		t.Fatalf("parse hooks.go: %v", err)
	}
	want := 0
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			for _, name := range spec.(*ast.ValueSpec).Names {
				if strings.HasPrefix(name.Name, "Event") {
					want++
				}
			}
		}
	}
	if want == 0 {
		t.Fatal("hooks.go has no Event* constants")
	}

	path := filepath.Join("..", "site", "src", "components", "PluginAPI.astro")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	matches := regexp.MustCompile(`(\d+) events`).FindAllStringSubmatch(string(data), -1)
	if len(matches) == 0 {
		t.Fatalf("%s has no event count", path)
	}
	for _, m := range matches {
		if got, _ := strconv.Atoi(m[1]); got != want {
			t.Errorf("%s says %q, want %d", path, m[0], want)
		}
	}
}
