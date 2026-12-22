package worldmap

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestSitePlaces checks that the globe on the website has a mark for each
// country of this package. The atlas has a shape for the codes in
// countries.json. places.json holds {longitude, latitude} for all others.
func TestSitePlaces(t *testing.T) {
	var shapes map[string]int
	readSiteData(t, "countries.json", &shapes)
	var places map[string][2]float32
	readSiteData(t, "places.json", &places)

	for code, c := range centroids {
		got, ok := places[code]
		if _, drawn := shapes[code]; drawn {
			if ok {
				t.Errorf("places.json has %s, but countries.json has it too", code)
			}
			continue
		}
		if want := [2]float32{c[1], c[0]}; !ok || got != want {
			t.Errorf("places.json has %v for %s, want %v", got, code, want)
		}
	}
	for code := range places {
		if _, ok := centroids[code]; !ok {
			t.Errorf("places.json has the unknown code %s", code)
		}
	}
}

func readSiteData(t *testing.T, name string, v any) {
	t.Helper()
	path := filepath.Join("..", "..", "site", "src", "data", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}
