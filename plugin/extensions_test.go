package plugin

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

func TestProviderCodeSignIn(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{ID: "account", Permissions: []string{"provider"}, Provider: &wasm.Provider{Features: []string{"auth"}, CodePrompt: "Type your code"}})
	m, err := New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	p := m.Providers()[0].Provider
	if _, err := p.Playlists(); !errors.Is(err, playlist.ErrNeedsAuth) {
		t.Fatalf("before sign-in: %v", err)
	}
	if _, ok := provider.As[playlist.Authenticator](p); ok {
		t.Fatal("the code provider also advertises browser sign-in")
	}
	if _, ok := provider.As[provider.Searcher](p); ok {
		t.Fatal("the provider advertises undeclared search")
	}
	auth, ok := provider.As[provider.CodeAuthenticator](p)
	if !ok || auth.Prompt() != "Type your code" {
		t.Fatal("missing prompt")
	}
	if err := auth.Authenticate("wrong"); err == nil {
		t.Fatal("wrong code accepted")
	}
	if err := auth.Authenticate("example"); err != nil {
		t.Fatal(err)
	}
	if lists, err := p.Playlists(); err != nil || len(lists) != 1 || lists[0].ID != "demo" {
		t.Fatalf("after sign-in: %+v %v", lists, err)
	}
}

func TestStandaloneExtensions(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{ID: "extra", Extensions: []string{"metadata", "artwork", "lyrics", "playlist", "resolver"}, Permissions: []string{"control", "provider"}})
	m, err := New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.SetStateProvider(StateProvider{})
	var imported []Track
	m.SetControlProvider(ControlProvider{QueueAppend: func(tracks []Track) { imported = tracks }})
	var engine player.Player
	m.RegisterResolvers(&engine)
	if !engine.HasSourceResolver("plugin://extra/track") || len(m.Providers()) != 0 {
		t.Fatal("expected a resolver without a provider")
	}
	source := &Source{guest: m.plugins[0]}
	resolved, err := source.Resolve(t.Context(), "plugin://extra/finite")
	if err != nil || resolved.Open == nil {
		t.Fatalf("byte stream unavailable: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	body, size, err := resolved.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2)
	if _, err := io.ReadFull(body, buf); err != nil || string(buf) != "ab" {
		t.Fatalf("first read %q: %v", buf, err)
	}
	b, err := io.ReadAll(body)
	body.Close()
	if err != nil || size != 6 || string(b) != "cdef" {
		t.Fatalf("remaining bytes %q: %v", b, err)
	}
	body, _, err = resolved.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := body.Read(buf); err == nil {
		t.Fatal("read after cancellation succeeded")
	}
	body.Close()
	track := playlist.Track{Path: "a.mp3", Title: "Original"}
	m.Enrich(track)
	lines, err := m.TrackLyrics(t.Context(), track)
	if err != nil || len(lines) != 1 || lines[0].Start != time.Second {
		t.Fatalf("lyrics: %+v %v", lines, err)
	}
	if got := m.Enriched(track); got.Path != track.Path || got.Title != "Enriched" || got.AlbumArtURL == "" {
		t.Fatalf("enrichment: %+v", got)
	}
	if m.Enriched(playlist.Track{Path: "b.mp3"}).Title != "" {
		t.Fatal("wrong track enriched")
	}
	// No permission guards the metadata and lyrics calls, so they get an old
	// stream URL without its login. The result still finds the track.
	const login = "&s=salt&t=token&u=user"
	old := playlist.Track{Path: "https://old.example/rest/stream?id=s1" + login, AlbumArtURL: "https://old.example/rest/getCoverArt?id=s1" + login}
	m.Enrich(old)
	lines, err = m.TrackLyrics(t.Context(), old)
	if err != nil || len(lines) != 1 || lines[0].Text != "https://old.example/rest/stream?id=s1" {
		t.Fatalf("lyrics request: %+v %v", lines, err)
	}
	if got := m.Enriched(old); got.Path != old.Path || got.Title != "Enriched" || got.Album != "https://old.example/rest/stream?id=s1" || got.Genre != "" {
		t.Fatalf("metadata request: %+v", got)
	}
	if n, err := m.EmitCommand(t.Context(), "extra", "import", nil); err != nil || n != "1" || len(imported) != 1 || imported[0].Title != "Imported" {
		t.Fatalf("import: %s %v", n, err)
	}
	if text, err := m.EmitCommand(t.Context(), "extra", "export", nil); err != nil || text != "#EXTM3U" {
		t.Fatalf("export: %s %v", text, err)
	}
}
