package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/ui/model"
)

// queue.add returns before cliamp reads the path. plugins.log then names the
// reason of a path that gives no track.
func TestPluginQueueAddLogsAPathWithoutTracks(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{ID: "adder", Commands: []string{"host"}, Permissions: []string{"control"}})
	plugins, err := plugin.New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plugins.Close)
	sent := make(chan tea.Msg, 1)
	plugins.SetControlProvider(pluginControlProvider(func(msg tea.Msg) { sent <- msg }, ipc.DefaultRegistry(), nil))

	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	music, empty := t.TempDir(), t.TempDir()
	song := filepath.Join(music, "song.mp3")
	if err := os.WriteFile(song, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	readLog := func() string {
		data, err := os.ReadFile(filepath.Join(dir, "plugins.log"))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(data)
	}

	for _, tt := range []struct {
		name, path, reason string
		tracks             int
	}{
		{name: "song", path: song, tracks: 1},
		{name: "missing song", path: filepath.Join(music, "missing.mp3"), reason: "missing.mp3"},
		{name: "missing list", path: filepath.Join(music, "missing.m3u"), reason: "missing.m3u"},
		{name: "list that a server does not have", path: server.URL + "/list.m3u", reason: "/list.m3u"},
		{name: "folder without music", path: empty, reason: "found no playable tracks in " + empty},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := readLog()
			params, err := json.Marshal(map[string]string{"path": tt.path})
			if err != nil {
				t.Fatal(err)
			}
			if out, err := plugins.EmitCommand(t.Context(), "adder", "host", []string{"queue.add", string(params)}); err != nil || out != "true" {
				t.Fatalf("queue.add = %q, %v", out, err)
			}
			queue := playlist.New()
			m := model.New(&player.Player{}, queue, nil, "cliamp", nil, nil, nil, nil, nil, config.SaveFunc{})
			m.SetHeadless(true)
			next, cmd := m.Update(<-sent)
			next.Update(cmd())

			if queue.Len() != tt.tracks {
				t.Errorf("the queue has %d tracks, want %d", queue.Len(), tt.tracks)
			}
			line := strings.TrimPrefix(readLog(), before)
			if tt.reason == "" && line != "" || tt.reason != "" && (!strings.Contains(line, "[adder] error: queue.add: ") || !strings.Contains(line, tt.reason)) {
				t.Errorf("plugins.log got %q, want the reason %q", line, tt.reason)
			}
		})
	}
}
