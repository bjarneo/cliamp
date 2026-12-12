package main

import (
	"encoding/json"
	cliamp "github.com/bjarneo/cliamp/sdk/go"
)

func main() {}
func init() { cliamp.Handle = handle }
func handle(method string, params json.RawMessage) (any, error) {
	var cfg map[string]string
	if err := cliamp.Call("config", nil, &cfg); err != nil {
		return nil, err
	}
	path := cfg["path"]
	if path == "" {
		path = "/tmp/cliamp-now-playing"
	}
	if method == "app.quit" {
		return nil, cliamp.Call("fs.remove", map[string]string{"path": path}, nil)
	}
	var t struct{ Artist, Title, Status string }
	if err := json.Unmarshal(params, &t); err != nil {
		return nil, err
	}
	text := ""
	if method == "track.change" {
		text = t.Title
		if t.Artist != "" {
			text = t.Artist + " - " + text
		}
	} else if t.Status != "stopped" {
		return nil, nil
	}
	if err := cliamp.Call("fs.write", map[string]string{"path": path, "content": text}, nil); err != nil {
		return nil, err
	}
	if text != "" {
		return nil, cliamp.Call("notify", map[string]string{"title": t.Title, "body": t.Artist}, nil)
	}
	return nil, nil
}
