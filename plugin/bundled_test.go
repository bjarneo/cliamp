package plugin

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
)

// Compile the shipped sources. Record host requests instead of running a
// notification daemon, writing a status file or sending a real webhook.
func TestBundledHooks(t *testing.T) {
	for _, tc := range []struct{ id, method, key, want string }{
		{"auto-eq", "player.set_eq_preset", "name", "Rock"},
		{"status-messages", "ui.message", "text", "Now playing: Artist - Song"},
		{"webhook", "http.post", "url", "https://example.org/hook"},
		{"now-playing", "fs.write", "content", "Artist - Song"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			data := wasmtest.Example(t, tc.id)
			i, err := wasm.Compile(data, nil, tc.id)
			if err != nil {
				t.Fatal(err)
			}
			defer i.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var got map[string]any
			err = i.Start(ctx, func(ctx context.Context, op string, raw json.RawMessage) (any, error) {
				if op == tc.method {
					if err := json.Unmarshal(raw, &got); err != nil {
						return nil, err
					}
				}
				switch op {
				case "config":
					return args{"url": "https://example.org/hook"}, nil
				case "http.post":
					return args{"status": 200}, nil
				}
				return true, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := i.Invoke(ctx, EventTrackChange, Track{Artist: "Artist", Title: "Song", Genre: "indie rock"}); err != nil {
				t.Fatal(err)
			}
			if got[tc.key] != tc.want {
				t.Fatalf("%s: %+v", tc.method, got)
			}
		})
	}
}
