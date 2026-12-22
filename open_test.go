package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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
	for _, tt := range []struct {
		name    string
		uri     string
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
			name: "queue url in one call",
			uri:  "cliamp://queue?url=https://example.com/stream.mp3",
			want: []sentCall{{"queue.add", `{` + url + `,"next":true,"play_if_stopped":true}`}},
		},
		{
			name: "play album",
			uri:  "cliamp://play?provider=navidrome&album=a1b2c3",
			want: []sentCall{{"queue.load", `{"provider":"navidrome","album":"a1b2c3"}`}},
		},
		{name: "queue album", uri: "cliamp://queue?provider=navidrome&album=a1b2c3", wantErr: "queueing a provider album is not supported"},
		{
			name: "play playlist",
			uri:  "cliamp://play?provider=jellyfin&playlist=xyz789",
			want: []sentCall{{"queue.load", `{"provider":"jellyfin","playlist":"xyz789"}`}},
		},
		{name: "queue playlist", uri: "cliamp://queue?provider=jellyfin&playlist=xyz789", wantErr: "queueing a provider playlist is not supported"},
		{
			name:   "play search",
			uri:    "cliamp://play?provider=ytmusic&q=aphex+twin",
			search: []ipc.Track{track},
			want:   []sentCall{search, {"queue.add", `{"tracks":` + string(trackJSON) + `,"play":true}`}},
		},
		{
			name:   "queue search",
			uri:    "cliamp://queue?provider=ytmusic&q=aphex+twin",
			search: []ipc.Track{track},
			want:   []sentCall{search, {"queue.add", `{"tracks":` + string(trackJSON) + `,"next":true,"play_if_stopped":true}`}},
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
			call := func(_ context.Context, method string, params *ipc.Params, result any) error {
				data, err := json.Marshal(params)
				if err != nil {
					return err
				}
				sent = append(sent, sentCall{method, string(data)})
				if method != "provider.search" {
					return nil
				}
				data, err = json.Marshal(ipc.Page[ipc.Track]{Items: tt.search})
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
	call := func(context.Context, string, *ipc.Params, any) error { return want }
	if err := dispatchDeepLink(t.Context(), action, call); !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

// A clicked link has a terminal window of its own. The window stays open until
// the user presses Enter. The log keeps the error of a link with no terminal.
func TestFailedLinkHoldsItsWindow(t *testing.T) {
	for _, tt := range []struct {
		name string
		own  bool
		want string
	}{
		{"own window", true, "unknown cliamp action \"stop\" (expected play or queue)\nPress Enter to close this window."},
		{"shell", false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("CLIAMP_CONFIG_DIR", dir)
			orig := inOwnWindow
			inOwnWindow = func() bool { return tt.own }
			t.Cleanup(func() { inOwnWindow = orig })
			keys, press, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			stdin := os.Stdin
			os.Stdin = keys
			t.Cleanup(func() {
				os.Stdin = stdin
				keys.Close()
			})
			if _, err := press.WriteString("\n"); err != nil {
				t.Fatal(err)
			}
			press.Close()

			var failure error
			printed := captureStderr(t, func() {
				failure = buildApp().Run(t.Context(), []string{"cliamp", "open", "cliamp://stop?q=a"})
			})
			if failure == nil || errors.As(failure, new(*reportedError)) != tt.own {
				t.Fatalf("error = %#v, want one that main prints again only in a shell", failure)
			}
			if printed != tt.want {
				t.Errorf("stderr = %q, want %q", printed, tt.want)
			}
			if data, err := os.ReadFile(filepath.Join(dir, "cliamp.log")); err != nil || !strings.Contains(string(data), "stop") {
				t.Errorf("cliamp.log = %q, %v, want the error", data, err)
			}
		})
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
		call := func(_ context.Context, method string, params *ipc.Params, result any) error {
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
