package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

// TestSiteVisualizerCount checks that every visualizer count on the website
// matches the built-in modes. VisNone hides the visualizer and is no mode.
func TestSiteVisualizerCount(t *testing.T) {
	path := filepath.Join("..", "site", "src", "components", "FeatureList.astro")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := int(VisCount) - 1
	for _, pattern := range []string{`(\d+) visualizers`, `(\d+) built-in modes`} {
		matches := regexp.MustCompile(pattern).FindAllStringSubmatch(string(data), -1)
		if len(matches) == 0 {
			t.Errorf("%s has no match for %q", path, pattern)
		}
		for _, m := range matches {
			if got, _ := strconv.Atoi(m[1]); got != want {
				t.Errorf("%s says %q, want %d", path, m[0], want)
			}
		}
	}
}
