package theme

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

// TestSiteThemeCount checks that the theme count on the website matches the
// embedded theme files.
func TestSiteThemeCount(t *testing.T) {
	files, err := fs.Glob(builtinThemes, "themes/*.toml")
	if err != nil {
		t.Fatalf("glob embedded themes: %v", err)
	}
	path := filepath.Join("..", "site", "src", "components", "FeatureList.astro")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	matches := regexp.MustCompile(`(\d+) built-in color schemes`).FindAllStringSubmatch(string(data), -1)
	if len(matches) == 0 {
		t.Fatalf("%s has no theme count", path)
	}
	for _, m := range matches {
		if got, _ := strconv.Atoi(m[1]); got != len(files) {
			t.Errorf("%s says %q, want %d", path, m[0], len(files))
		}
	}
}
