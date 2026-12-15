package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// siteCommunityEntry matches the URL and the format of one entry in
// site/src/data/community.ts.
var siteCommunityEntry = regexp.MustCompile(`url: '([^']+)',[^}]*?format: '([^']*)'`)

// docsCommunityRow matches the plugin link and the Format cell of one row in
// the table of docs/community-plugins.md. A Windows checkout ends each line
// with CRLF, and $ in multiline mode does not match before \r.
var docsCommunityRow = regexp.MustCompile(`(?m)^\| \[[^\]]+\]\(([^)]+)\) \|.*\| (\w+) \|\r?$`)

// TestSiteCommunityPlugins checks that the website and the docs list the same
// community plugins in the same order with the same format. A pull request
// that adds a plugin edits both files by hand.
func TestSiteCommunityPlugins(t *testing.T) {
	site, err := os.ReadFile(filepath.Join("site", "src", "data", "community.ts"))
	if err != nil {
		t.Fatal(err)
	}
	docs, err := os.ReadFile(filepath.Join("docs", "community-plugins.md"))
	if err != nil {
		t.Fatal(err)
	}
	var fromSite, fromDocs []string
	for _, m := range siteCommunityEntry.FindAllStringSubmatch(string(site), -1) {
		if !slices.Contains([]string{"wasm", "lua", "herdr"}, m[2]) {
			t.Errorf("site/src/data/community.ts: %s has the format %q, want wasm, lua or herdr", m[1], m[2])
		}
		fromSite = append(fromSite, m[1]+" "+m[2])
	}
	for _, m := range docsCommunityRow.FindAllStringSubmatch(string(docs), -1) {
		fromDocs = append(fromDocs, m[1]+" "+strings.ToLower(m[2]))
	}
	if len(fromSite) == 0 {
		t.Fatal("site/src/data/community.ts lists no plugins")
	}
	for i := range max(len(fromSite), len(fromDocs)) {
		site, docs := "no entry", "no row"
		if i < len(fromSite) {
			site = fromSite[i]
		}
		if i < len(fromDocs) {
			docs = fromDocs[i]
		}
		if site != docs {
			t.Fatalf("plugin %d differs: site/src/data/community.ts has %q, docs/community-plugins.md has %q", i+1, site, docs)
		}
	}
}
