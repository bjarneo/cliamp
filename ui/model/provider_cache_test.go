package model

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
)

func TestProviderListCachePaintsBeforeFetch(t *testing.T) {
	store := filepath.Join(t.TempDir(), "provider_lists.json")
	if err := os.WriteFile(store, []byte(`{"YouTube":[{"ID":"mix-1","Name":"Cached Mix","TrackCount":3}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := keybindingTestModel()
	m.SetProviderListCachePath(store)
	if len(m.provPane.lists) != 0 {
		t.Fatalf("Local provider got cached rows: %+v", m.provPane.lists)
	}
	m.switchProvider(1) // YouTube
	if len(m.provPane.lists) != 1 || m.provPane.lists[0].Name != "Cached Mix" {
		t.Fatalf("switching to YouTube painted %+v, want the cached list", m.provPane.lists)
	}
}

func TestProviderListCacheSavesAndClearsOnAuth(t *testing.T) {
	store := filepath.Join(t.TempDir(), "provider_lists.json")
	m := keybindingTestModel()
	m.SetProviderListCachePath(store)
	m.switchProvider(1) // YouTube
	gen := m.requests.provider
	m.handlePlaylistsLoaded(playlistsLoadedMsg{
		providerName: "YouTube",
		gen:          gen,
		playlists:    []playlist.PlaylistInfo{{ID: "p1", Name: "Fresh Mix"}},
	})

	m2 := keybindingTestModel()
	m2.SetProviderListCachePath(store)
	m2.switchProvider(1)
	if len(m2.provPane.lists) != 1 || m2.provPane.lists[0].Name != "Fresh Mix" {
		t.Fatalf("reloaded cache rows = %+v, want Fresh Mix", m2.provPane.lists)
	}

	m2.handlePlaylistsLoaded(playlistsLoadedMsg{
		providerName: "YouTube",
		gen:          m2.requests.provider,
		err:          playlist.ErrNeedsAuth,
	})
	data, err := os.ReadFile(store)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "Fresh Mix") {
		t.Fatalf("needs-auth kept the cached provider rows: %s", data)
	}
}
