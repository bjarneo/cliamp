package model

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
)

// Each screen and each client shows the values that a metadata plugin returns.
// The reports and the lookups keep the original track.
func TestMetadataPluginReachesEachDisplay(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{ID: "extra", Extensions: []string{"metadata"}})
	mgr, err := plugin.New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)

	// The test plugin replaces the title and the album.
	track := playlist.Track{Path: "/music/song.mp3", Title: "Old title", Artist: "Artist", Album: "Old album"}
	m := newLayoutTestModel(120, 30)
	m.playlist.Replace([]playlist.Track{track})
	m.player = &playbackFakeEngine{playing: true}
	m.pluginMgr = mgr
	m.ensureCaches()
	displays := map[string]func() string{
		"playing rows": func() string {
			title, detail := m.nowPlayingRows()
			return title + detail
		},
		"track row":      func() string { return m.renderTrackInfo() },
		"compact row":    func() string { return m.renderSimplifiedTrackInfo() },
		"terminal title": func() string { return m.cachedWindowTitle() },
		"media controls": func() string {
			_, state := m.playbackState()
			return fmt.Sprintf("%+v", state.Track)
		},
		"IPC state": func() string { return fmt.Sprintf("%+v", *m.ipcStateSnapshot().Track) },
		// A change of these values publishes the state event.
		"IPC event": func() string { return fmt.Sprintf("%+v", m.runtimeFingerprint().metadata) },
	}
	for name, show := range displays {
		if text := ansi.Strip(show()); !strings.Contains(text, "Old title") {
			t.Errorf("%s without the answer: %q", name, text)
		}
	}

	mgr.Enrich(track)
	for deadline := time.Now().Add(time.Minute); mgr.Enriched(track).Title != "Enriched"; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the plugin did not answer")
		}
	}
	for name, show := range displays {
		if text := ansi.Strip(show()); !strings.Contains(text, "Enriched") || strings.Contains(text, "Old") {
			t.Errorf("%s with the answer: %q", name, text)
		}
	}
	if original, _ := m.currentPlaybackTrack(); original.Title != track.Title || original.Album != track.Album {
		t.Errorf("the reports get %q from %q", original.Title, original.Album)
	}
}
