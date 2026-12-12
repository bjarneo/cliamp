package main

import (
	"encoding/json"
	"fmt"
	cliamp "github.com/bjarneo/cliamp/sdk/go"
)

func main() {}
func init() {
	cliamp.Handle = func(method string, params json.RawMessage) (any, error) {
		var cfg map[string]string
		if err := cliamp.Call("config", nil, &cfg); err != nil {
			return nil, err
		}
		if cfg["url"] == "" {
			return nil, nil
		}
		var track map[string]any
		if err := json.Unmarshal(params, &track); err != nil {
			return nil, err
		}
		body := map[string]any{}
		for _, k := range []string{"title", "artist", "album", "genre", "path"} {
			body[k] = track[k]
		}
		var resp struct{ Status int }
		err := cliamp.Call("http.post", map[string]any{"url": cfg["url"], "json": body}, &resp)
		if err == nil && resp.Status >= 400 {
			err = fmt.Errorf("webhook returned HTTP %d", resp.Status)
		}
		return nil, err
	}
}
