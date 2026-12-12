package main

import (
	"encoding/json"
	"errors"
	"strings"

	cliamp "example.org/guest/sdk"
)

func main() {}
func init() { cliamp.Handle = handle }

type row = map[string]any

func stations(name, url, query string) []row {
	if !strings.Contains(strings.ToLower(name), strings.ToLower(query)) {
		return []row{}
	}
	return []row{{"title": name, "path": url, "live": true}}
}

func handle(method string, params json.RawMessage) (any, error) {
	switch method {
	case "command.test":
		if len(stations("Radio", "https://example.org/live", "RAD")) != 1 || len(stations("Radio", "", "news")) != 0 {
			return nil, errors.New("station search failed")
		}
		return "search passed", nil
	case "provider.playlists":
		return []row{{"id": "stations", "name": "Stations", "trackCount": 1}}, nil
	case "provider.tracks", "provider.search":
		var req struct{ ID, Query string }
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		if method == "provider.tracks" && req.ID != "stations" {
			return nil, errors.New("unknown playlist")
		}
		var cfg map[string]string
		if err := cliamp.Call("config", nil, &cfg); err != nil {
			return nil, err
		}
		if cfg["url"] == "" {
			return nil, errors.New("run cliamp setup streambox to set your audio URL")
		}
		name := cfg["name"]
		if name == "" {
			name = "My station"
		}
		return stations(name, cfg["url"], req.Query), nil
	}
	return nil, errors.New("unknown method")
}
