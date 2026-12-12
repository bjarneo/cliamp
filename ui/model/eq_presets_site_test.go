package model

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

// TestSiteEQPresetCount checks that the EQ preset count on the website
// matches the built-in presets.
func TestSiteEQPresetCount(t *testing.T) {
	path := filepath.Join("..", "..", "site", "src", "components", "FeatureList.astro")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	matches := regexp.MustCompile(`(\d+) presets`).FindAllStringSubmatch(string(data), -1)
	if len(matches) == 0 {
		t.Fatalf("%s has no preset count", path)
	}
	for _, m := range matches {
		if got, _ := strconv.Atoi(m[1]); got != len(eqPresets) {
			t.Errorf("%s says %q, want %d", path, m[0], len(eqPresets))
		}
	}
}
