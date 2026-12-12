package main

import (
	"encoding/json"
	"strings"

	cliamp "github.com/bjarneo/cliamp/sdk/go"
)

var presets = []struct{ name, genres string }{
	{"Rock", "rock|metal|punk|grunge"}, {"Pop", "pop"}, {"Jazz", "jazz|bossa"},
	{"Classical", "classical|orchestra"}, {"Electronic", "electronic|edm|techno|house|trance|ambient"},
	{"Hip-Hop", "hip-hop|hip hop|rap|trap"}, {"R&B", "r&b|rnb|soul"},
	{"Acoustic", "folk|acoustic|singer-songwriter|country"}, {"Podcast", "podcast|speech"},
	{"Late Night", "lofi|lo-fi|chill"},
}

func preset(genre string) string {
	for _, p := range presets {
		for _, key := range strings.Split(p.genres, "|") {
			if strings.Contains(genre, key) {
				return p.name
			}
		}
	}
	return "Flat"
}

func main() {}
func init() {
	var last string
	cliamp.Handle = func(method string, params json.RawMessage) (any, error) {
		var t struct{ Genre string }
		if err := json.Unmarshal(params, &t); err != nil {
			return nil, err
		}
		name := preset(strings.ToLower(t.Genre))
		if name == last {
			return nil, nil
		}
		err := cliamp.Call("player.set_eq_preset", map[string]string{"name": name}, nil)
		if err == nil {
			last = name
		}
		return nil, err
	}
}
