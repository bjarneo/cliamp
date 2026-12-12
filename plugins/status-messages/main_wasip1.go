package main

import (
	"encoding/json"
	cliamp "github.com/bjarneo/cliamp/sdk/go"
)

func main() {}
func init() {
	var last string
	cliamp.Handle = func(method string, params json.RawMessage) (any, error) {
		var t struct{ Artist, Title, Status string }
		if err := json.Unmarshal(params, &t); err != nil {
			return nil, err
		}
		text, seconds := "", 2.0
		switch method {
		case "app.start":
			text = "cliamp ready"
		case "track.change":
			text = t.Title
			if t.Artist != "" {
				text = t.Artist + " - " + text
			}
			text = "Now playing: " + text
			seconds = 3
		case "playback.state":
			if t.Status == last {
				return nil, nil
			}
			last = t.Status
			text = map[string]string{"paused": "Paused", "stopped": "Stopped"}[last]
			seconds = 1.5
		case "track.scrobble":
			text = "Scrobble sent"
		}
		if text == "" {
			return nil, nil
		}
		return nil, cliamp.Call("ui.message", map[string]any{"text": text, "seconds": seconds}, nil)
	}
}
