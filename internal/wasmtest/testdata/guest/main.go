package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	cliamp "github.com/bjarneo/cliamp/sdk/go"
)

func main() {}
func init() {
	cliamp.Handle = handle
	cliamp.Render = func(f cliamp.Frame) []byte {
		if len(f.Bands) > 0 && f.Bands[0] == 9 {
			for {
			}
		}
		if visReady {
			return fmt.Appendf(nil, "%dx%d:%.1f:init", f.Cols, f.Rows, f.Bands[0])
		}
		return fmt.Appendf(nil, "%dx%d:%.1f", f.Cols, f.Rows, f.Bands[0])
	}
}

var signedIn bool
var visReady bool

func handle(method string, params json.RawMessage) (any, error) {
	switch method {
	case "provider.playlists":
		if !signedIn {
			return nil, errors.New("auth_required")
		}
		return []map[string]string{{"id": "demo", "name": "Demo"}}, nil
	case "provider.authenticate":
		var in struct{ Code string }
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, err
		}
		if in.Code != "example" {
			return nil, errors.New("wrong code")
		}
		signedIn = true
		return true, nil
	case "command.run", "spin":
		for {
		}
	case "command.ping":
		return "pong", nil
	case "vis.init":
		var in struct{ Rows, Cols int }
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, err
		}
		if in.Rows == 6 {
			time.Sleep(60 * time.Millisecond)
		}
		visReady = true
		return true, nil
	case "vis.destroy":
		visReady = false
		return true, nil
	case "metadata":
		return map[string]string{"title": "Enriched", "path": "ignored"}, nil
	case "artwork":
		return "https://example.org/art.png", nil
	case "lyrics":
		return "[00:01.00]Line one", nil
	case "playlist.import":
		return []map[string]string{{"title": "Imported", "path": "a.flac"}}, nil
	case "playlist.export":
		return "#EXTM3U", nil
	case "provider.resolve":
		if strings.Contains(string(params), "finite") {
			return map[string]any{"stream": "bytes", "size": 6}, nil
		}
		return map[string]string{"url": "https://example.org/song.mp3"}, nil
	case "provider.read":
		var r struct{ Offset, Limit int }
		if err := json.Unmarshal(params, &r); err != nil {
			return nil, err
		}
		return []byte("abcdef")[r.Offset : r.Offset+r.Limit], nil
	case "provider.close":
		return nil, nil
	case "command.host":
		var args []string
		if err := json.Unmarshal(params, &args); err != nil {
			return nil, err
		}
		var value json.RawMessage
		err := cliamp.Call(args[0], json.RawMessage(args[1]), &value)
		return value, err
	case "command.say":
		var args []string
		if err := json.Unmarshal(params, &args); err != nil {
			return nil, err
		}
		return "said " + args[0], nil
	case "trap":
		panic("test trap")
	case "key":
		return nil, cliamp.Call("ui.message", map[string]string{"text": "pressed"}, nil)
	case "track.change", "queue.end", "track.scrobble", "playback.state", "playback.stop", "queue.change", "app.start", "app.quit", "theme.change":
		var cfg map[string]string
		if err := cliamp.Call("config", nil, &cfg); err != nil {
			return nil, err
		}
		if method == "app.quit" {
			return nil, cliamp.Call("fs.write", map[string]string{"path": cfg["path"], "content": "loaded"}, nil)
		}
		if cfg["report"] == "" {
			return nil, cliamp.Call("publish", map[string]any{"topic": "stopped", "payload": map[string]any{}}, nil)
		}
		var ev, player, track, queue map[string]any
		if err := json.Unmarshal(params, &ev); err != nil {
			return nil, err
		}
		for op, dst := range map[string]*map[string]any{"player.get": &player, "track.get": &track, "queue.get": &queue} {
			if err := cliamp.Call(op, nil, dst); err != nil {
				return nil, err
			}
		}
		var text string
		switch cfg["report"] {
		case "track":
			text = fmt.Sprintf("%s\n%s\n%s", ev["path"], ev["artist"], ev["title"])
		case "duration":
			text = fmt.Sprint(ev["duration"])
		case "event_status":
			text = fmt.Sprint(ev["status"])
		case "title":
			text = fmt.Sprint(ev["title"], "|", track["title"])
		case "status":
			text = fmt.Sprint(ev["status"], "|", player["status"])
		case "count":
			text = fmt.Sprint(ev["count"], "|", queue["count"])
		case "stop":
			text = fmt.Sprint(player["status"])
		case "theme":
			text = fmt.Sprint(ev["Name"], "|", ev["BG"], "|", ev["Accent"])
		case "start":
			text = fmt.Sprint(queue["index"], "|", player["eq_bands"].([]any)[0])
		}
		return nil, cliamp.Call("ui.message", map[string]string{"text": text}, nil)
	}
	method = strings.TrimPrefix(method, "command.")
	var value json.RawMessage
	err := cliamp.Call(method, params, &value)
	return value, err
}
