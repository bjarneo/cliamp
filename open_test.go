package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/internal/deeplink"
	"github.com/bjarneo/cliamp/ipc"
)

// sentCall is one call that dispatchDeepLink made, with its params as JSON.
type sentCall struct {
	method string
	params string
}

// A cliamp:// link maps to a fixed set of calls. Albums and playlists cannot
// be queued. A queue link adds to the play-next order while a track plays,
// and plays the tracks when nothing plays. A search plays or queues only a
// top match that a link may play.
func TestDispatchDeepLink(t *testing.T) {
	track := ipc.Track{Title: "Windowlicker", Path: "https://music.example.com/rest/stream?id=7"}
	trackJSON, err := json.Marshal([]ipc.Track{track})
	if err != nil {
		t.Fatal(err)
	}
	const url = `"paths":["https://example.com/stream.mp3"]`
	search := sentCall{"provider.search", `{"limit":1,"provider":"ytmusic","query":"aphex twin"}`}
	state := sentCall{"state.get", `null`}
	for _, tt := range []struct {
		name    string
		uri     string
		player  string
		search  []ipc.Track
		want    []sentCall
		wantErr string
	}{
		{
			name: "play url",
			uri:  "cliamp://play?url=https://example.com/stream.mp3",
			want: []sentCall{{"queue.add", `{` + url + `,"play":true}`}},
		},
		{
			name:   "queue url while a track plays",
			uri:    "cliamp://queue?url=https://example.com/stream.mp3",
			player: "playing",
			want:   []sentCall{state, {"queue.add", `{"next":true,` + url + `,"play":false}`}},
		},
		{
			name:   "queue url while paused",
			uri:    "cliamp://queue?url=https://example.com/stream.mp3",
			player: "paused",
			want:   []sentCall{state, {"queue.add", `{"next":true,` + url + `,"play":false}`}},
		},
		{
			name:   "queue url while stopped",
			uri:    "cliamp://queue?url=https://example.com/stream.mp3",
			player: "stopped",
			want:   []sentCall{state, {"queue.add", `{"next":false,` + url + `,"play":true}`}},
		},
		{
			name: "play album",
			uri:  "cliamp://play?provider=navidrome&album=a1b2c3",
			want: []sentCall{{"queue.load", `{"album":"a1b2c3","provider":"navidrome"}`}},
		},
		{name: "queue album", uri: "cliamp://queue?provider=navidrome&album=a1b2c3", wantErr: "queueing a provider album is not supported"},
		{
			name: "play playlist",
			uri:  "cliamp://play?provider=jellyfin&playlist=xyz789",
			want: []sentCall{{"queue.load", `{"playlist":"xyz789","provider":"jellyfin"}`}},
		},
		{name: "queue playlist", uri: "cliamp://queue?provider=jellyfin&playlist=xyz789", wantErr: "queueing a provider playlist is not supported"},
		{
			name:   "play search",
			uri:    "cliamp://play?provider=ytmusic&q=aphex+twin",
			search: []ipc.Track{track},
			want:   []sentCall{search, {"queue.add", `{"play":true,"tracks":` + string(trackJSON) + `}`}},
		},
		{
			name:   "queue search",
			uri:    "cliamp://queue?provider=ytmusic&q=aphex+twin",
			player: "playing",
			search: []ipc.Track{track},
			want:   []sentCall{search, state, {"queue.add", `{"next":true,"play":false,"tracks":` + string(trackJSON) + `}`}},
		},
		{
			name:    "search without a match",
			uri:     "cliamp://play?provider=ytmusic&q=aphex+twin",
			want:    []sentCall{search},
			wantErr: `ytmusic has no match for "aphex twin"`,
		},
		{
			name:    "search result a link may not play",
			uri:     "cliamp://play?provider=ytmusic&q=aphex+twin",
			search:  []ipc.Track{{Title: "Local", Path: "/home/user/music/a.mp3"}},
			want:    []sentCall{search},
			wantErr: "returned a result a cliamp:// link may not play",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			action, err := deeplink.Parse(tt.uri)
			if err != nil {
				t.Fatal(err)
			}
			var sent []sentCall
			call := func(_ context.Context, method string, params, result any) error {
				data, err := json.Marshal(params)
				if err != nil {
					return err
				}
				sent = append(sent, sentCall{method, string(data)})
				var answer any
				switch method {
				case "provider.search":
					answer = ipc.Page[ipc.Track]{Items: tt.search}
				case "state.get":
					answer = ipc.State{Player: ipc.PlayerState{State: tt.player}}
				default:
					return nil
				}
				data, err = json.Marshal(answer)
				if err != nil {
					return err
				}
				return json.Unmarshal(data, result)
			}

			err = dispatchDeepLink(t.Context(), action, call)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(sent, tt.want) {
				t.Fatalf("calls = %+v, want %+v", sent, tt.want)
			}
		})
	}
}

// An error from the running cliamp reaches the caller of the link.
func TestDispatchDeepLinkReturnsCallError(t *testing.T) {
	action, err := deeplink.Parse("cliamp://play?url=https://example.com/stream.mp3")
	if err != nil {
		t.Fatal(err)
	}
	want := errors.New("queue.add did not finish within 5m0s")
	call := func(context.Context, string, any, any) error { return want }
	if err := dispatchDeepLink(t.Context(), action, call); !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

func TestOpenDeepLinkRejectsUnsupportedQueueTargetsBeforeColdStart(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	for _, uri := range []string{
		"cliamp://queue?provider=navidrome&album=a1",
		"cliamp://queue?provider=navidrome&playlist=p1",
	} {
		err := openDeepLink(t.Context(), uri)
		if err == nil || !strings.Contains(err.Error(), "not supported") {
			t.Fatalf("openDeepLink(%q) = %v, want not supported error without cold start", uri, err)
		}
	}
}

// Each call that a link makes passes the schema of the registry, so a
// running cliamp accepts it.
func TestDeepLinkCallsPassTheRegistry(t *testing.T) {
	registry := ipc.DefaultRegistry()
	for _, uri := range []string{
		"cliamp://play?url=https://example.com/stream.mp3",
		"cliamp://queue?url=https://example.com/stream.mp3",
		"cliamp://play?provider=navidrome&album=a1b2c3",
		"cliamp://play?provider=jellyfin&playlist=xyz789",
		"cliamp://play?provider=ytmusic&q=aphex+twin",
		"cliamp://queue?provider=ytmusic&q=aphex+twin",
	} {
		action, err := deeplink.Parse(uri)
		if err != nil {
			t.Fatal(err)
		}
		call := func(_ context.Context, method string, params, result any) error {
			data, err := json.Marshal(params)
			if err != nil {
				return err
			}
			if _, failure := registry.Check(method, data); failure != nil {
				t.Errorf("%s: %s %s: %v", uri, method, data, failure)
			}
			if method == "provider.search" {
				page := ipc.Page[ipc.Track]{Items: []ipc.Track{{Path: "https://music.example.com/1"}}}
				data, _ = json.Marshal(page)
				return json.Unmarshal(data, result)
			}
			return nil
		}
		if err := dispatchDeepLink(t.Context(), action, call); err != nil {
			t.Fatalf("%s: %v", uri, err)
		}
	}
}
