package main

import (
	"encoding/json"
	"errors"

	cliamp "example.org/guest/sdk"
)

func main() {}
func init() { cliamp.Handle = handle }

var last string

func handle(method string, params json.RawMessage) (any, error) {
	switch method {
	case "command.last":
		return last, nil
	case "command.test":
		_, err := handle("track.change", json.RawMessage(`{"title":"Example"}`))
		return last, err
	case "track.change":
		var track struct{ Title string }
		if err := json.Unmarshal(params, &track); err != nil {
			return nil, err
		}
		var cfg map[string]string
		if err := cliamp.Call("config", nil, &cfg); err != nil {
			return nil, err
		}
		prefix := cfg["prefix"]
		if prefix == "" {
			prefix = "Now playing"
		}
		last = prefix + ": " + track.Title
		return nil, cliamp.Call("ui.message", map[string]string{"text": last}, nil)
	}
	return nil, errors.New("unknown method")
}
