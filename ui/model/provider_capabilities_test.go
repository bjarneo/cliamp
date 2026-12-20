package model

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// TestProviderCapabilitiesUseProviderAs guards against bare type assertions
// onto provider capability interfaces in ui/model. Wasm providers expose their
// optional capabilities dynamically via provider.Capabilities, so bare
// assertions silently miss them.
func TestProviderCapabilitiesUseProviderAs(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob *.go: %v", err)
	}
	playlistCaps := map[string]bool{
		"Authenticator":       true,
		"Refresher":           true,
		"RefreshablePlaylist": true,
	}
	fset := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", file, err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			ta, ok := n.(*ast.TypeAssertExpr)
			if !ok || ta.Type == nil {
				return true
			}
			sel, ok := ta.Type.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			if pkg.Name == "provider" || (pkg.Name == "playlist" && playlistCaps[sel.Sel.Name]) {
				pos := fset.Position(ta.Pos())
				t.Errorf("%s:%d: use provider.As[%s.%s](...) instead of bare type assertion",
					pos.Filename, pos.Line, pkg.Name, sel.Sel.Name)
			}
			return true
		})
	}
}

// TestModelDoesNotImportExternalProviders guards that ui/model stays decoupled
// from concrete external/* provider packages and interacts through provider.*
// capability interfaces instead.
func TestModelDoesNotImportExternalProviders(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob *.go: %v", err)
	}
	fset := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", file, err)
		}
		for _, imp := range parsed.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if strings.HasPrefix(path, "github.com/bjarneo/cliamp/external/") {
				pos := fset.Position(imp.Pos())
				t.Errorf("%s:%d: ui/model must not import concrete provider package %q; use a provider.* capability interface",
					pos.Filename, pos.Line, path)
			}
		}
	}
}
