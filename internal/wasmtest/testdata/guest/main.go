package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unsafe"

	cliamp "github.com/bjarneo/cliamp/sdk/go"
)

func main() {}
func init() {
	cliamp.Handle = handle
	cliamp.Render = func(f cliamp.Frame) []byte {
		// Band 0 at 9 holds the render until the host deadline ends it. Band 0
		// at 8 traps.
		if len(f.Bands) > 0 && f.Bands[0] == 9 {
			for {
			}
		}
		if len(f.Bands) > 0 && f.Bands[0] == 8 {
			trap()
		}
		return fmt.Appendf(nil, "%dx%d:%.1f", f.Cols, f.Rows, f.Bands[0])
	}
}

var (
	signedIn bool
	searches int
	covers   int
	streams  int // the byte streams that are open
	lines    int // the numbers from seq that came in order
	exits    int
	inits    int // the vis.init calls of this instance
)

//go:wasmimport wasi_snapshot_preview1 poll_oneoff
func pollOneoff(in, out unsafe.Pointer, subscriptions uint32, events unsafe.Pointer) uint32

// trap writes behind the end of the memory. The Go runtime does not see this
// trap, so it does not exit. A panic of a Rust plugin traps in the same way.
func trap() { *(*byte)(unsafe.Pointer(uintptr(1 << 31))) = 1 }

func handle(method string, params json.RawMessage) (any, error) {
	switch method {
	case "provider.playlists":
		if !signedIn {
			return nil, errors.New("auth_required")
		}
		return []map[string]string{{"id": "demo", "name": "Demo"}}, nil
	case "provider.tracks":
		// The ID holds a number of pages and a URL. Load 1 page after the
		// other, as a provider does for a long list.
		var in struct{ ID string }
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, err
		}
		var pages int
		var url string
		if _, err := fmt.Sscan(in.ID, &pages, &url); err != nil {
			return nil, err
		}
		tracks := make([]map[string]string, pages)
		for i := range tracks {
			var page struct{ Body string }
			if err := cliamp.Call("http.get", map[string]string{"url": url}, &page); err != nil {
				return nil, err
			}
			tracks[i] = map[string]string{"title": page.Body, "path": "https://example.org/song.mp3"}
		}
		return tracks, nil
	case "provider.album_tracks":
		// The ID holds the answer.
		var in struct{ ID string }
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, err
		}
		return json.RawMessage(in.ID), nil
	case "provider.artwork":
		// The first lookup fails and the second finds no cover.
		covers++
		switch covers {
		case 1:
			return nil, errors.New("offline")
		case 2:
			return "", nil
		}
		return "https://example.org/cover.png", nil
	case "provider.set_chats":
		if !strings.Contains(string(params), `"full"`) {
			return true, nil
		}
		return nil, errors.New("disk is full")
	case "provider.search":
		// The query holds the URL of a server. Swap the token first, store the
		// new one and search with it. The title is the number of searches, so
		// it shows whether the memory of the instance is still there.
		var in struct{ Query string }
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, err
		}
		searches++
		var resp struct{ Body string }
		if err := cliamp.Call("http.post", map[string]string{"url": in.Query + "/token"}, &resp); err != nil {
			return nil, err
		}
		if err := cliamp.Call("credentials.set", map[string]string{"key": "token", "value": resp.Body}, nil); err != nil {
			return nil, err
		}
		if err := cliamp.Call("http.get", map[string]string{"url": in.Query + "/search"}, nil); err != nil {
			return nil, err
		}
		return []map[string]string{{"title": fmt.Sprint(searches), "path": "https://example.org/song.mp3"}}, nil
	case "provider.authenticate":
		var in struct{ Code string }
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, err
		}
		if in.Code == "" {
			// Sign in with a browser. The server answers when the user ends it.
			var config struct{ URL string }
			if err := cliamp.Call("config", nil, &config); err != nil {
				return nil, err
			}
			if err := cliamp.Call("http.get", map[string]string{"url": config.URL + "/device"}, nil); err != nil {
				return nil, err
			}
		} else if in.Code != "example" {
			return nil, errors.New("wrong code")
		}
		signedIn = true
		return true, nil
	case "nap":
		var ms time.Duration
		if err := json.Unmarshal(params, &ms); err != nil {
			return nil, err
		}
		time.Sleep(ms * time.Millisecond)
		return nil, nil
	case "poll":
		// 1 subscription for a write to stdout, and no clock.
		in, out, n := [6]uint64{0, 2, 1}, [4]uint64{}, uint32(0)
		return pollOneoff(unsafe.Pointer(&in), unsafe.Pointer(&out), 1, unsafe.Pointer(&n)), nil
	case "command.run", "spin":
		for {
		}
	case "command.ping":
		return "pong", nil
	case "metadata", "lyrics":
		// Both answers show the paths that the host sent.
		var track struct{ Path, AlbumArtURL string }
		if err := json.Unmarshal(params, &track); err != nil {
			return nil, err
		}
		if method == "lyrics" {
			return "[00:01.00]" + track.Path + track.AlbumArtURL, nil
		}
		return map[string]string{"title": "Enriched", "album": track.Path, "genre": track.AlbumArtURL, "path": "ignored"}, nil
	case "artwork":
		return "https://example.org/art.png", nil
	case "playlist.import":
		return []map[string]string{{"title": "Imported", "path": "a.flac"}}, nil
	case "playlist.export":
		return "#EXTM3U", nil
	case "provider.resolve":
		// The ID can hold an HTTP method and a URL. The byte stream then waits
		// for the answer of the server.
		var in struct{ ID string }
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, err
		}
		if op, url, ok := strings.Cut(in.ID, " "); ok {
			if err := cliamp.Call("http."+op, map[string]string{"url": url}, nil); err != nil {
				return nil, err
			}
		} else if in.ID != "finite" {
			return map[string]string{"url": "https://example.org/song.mp3"}, nil
		}
		streams++
		return map[string]any{"stream": "bytes", "size": 6}, nil
	case "command.streams":
		return streams, nil
	case "provider.read":
		var r struct{ Offset, Limit int }
		if err := json.Unmarshal(params, &r); err != nil {
			return nil, err
		}
		return []byte("abcdef")[r.Offset : r.Offset+r.Limit], nil
	case "provider.close":
		streams--
		return nil, nil
	case "command.host":
		var args []string
		if err := json.Unmarshal(params, &args); err != nil {
			return nil, err
		}
		var value json.RawMessage
		err := cliamp.Call(args[0], json.RawMessage(args[1]), &value)
		return value, err
	case "exec.stdout":
		var event struct{ Line string }
		if err := json.Unmarshal(params, &event); err != nil {
			return nil, err
		}
		if event.Line == fmt.Sprint(lines+1) {
			lines++
		}
		return nil, nil
	case "exec.exit":
		exits++
		return nil, nil
	case "command.output":
		return [2]int{lines, exits}, nil
	case "command.say":
		var args []string
		if err := json.Unmarshal(params, &args); err != nil {
			return nil, err
		}
		return "said " + args[0], nil
	case "vis.init":
		inits++
		return nil, nil
	case "command.inits":
		return inits, nil
	case "trap":
		trap()
		return nil, nil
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
		case "played":
			text = fmt.Sprint(ev["played_secs"])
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
