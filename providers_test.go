package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/emby"
	"github.com/bjarneo/cliamp/external/jellyfin"
	"github.com/bjarneo/cliamp/external/navidrome"
	"github.com/bjarneo/cliamp/external/plex"
	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/internal/resume"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/ui/model"
)

// isolateProviderEnv points every config and credential lookup at a new
// directory, so buildProviders reads no real config and starts no provider
// from the environment.
func isolateProviderEnv(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { playlist.SetStreamOwner(nil) }) // buildProviders sets it
	t.Setenv("HOME", t.TempDir())
	for _, name := range []string{"CLIAMP_CONFIG_DIR", "XDG_CONFIG_HOME", "NAVIDROME_URL"} {
		t.Setenv(name, "")
	}
}

func TestBuildProviders(t *testing.T) {
	always := []string{"cliamp", "radio", "local", "podcast"}
	for _, tt := range []struct {
		name string
		cfg  config.Config
		want []string
	}{
		{name: "empty config", want: always},
		{
			name: "jellyfin only",
			cfg: config.Config{Jellyfin: config.JellyfinConfig{
				URL: "https://jf.example.com", Token: "token", UserID: "user-1",
			}},
			want: append(slices.Clone(always), "jellyfin"),
		},
		{
			name: "emby only",
			cfg: config.Config{Emby: config.EmbyConfig{
				URL: "https://emby.example.com", Token: "token", UserID: "user-1",
			}},
			want: append(slices.Clone(always), "emby"),
		},
		{
			name: "navidrome and plex",
			cfg: config.Config{
				Navidrome: config.NavidromeConfig{URL: "https://nd.example.com", User: "user", Password: "secret"},
				Plex:      config.PlexConfig{URL: "https://plex.example.com", Token: "token"},
			},
			want: append(slices.Clone(always), "navidrome", "plex"),
		},
		{
			name: "all native providers",
			cfg:  everyProviderConfig(),
			want: append(slices.Clone(always), "navidrome", "plex", "jellyfin", "emby", "spotify"),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolateProviderEnv(t)
			set := buildProviders(tt.cfg)
			t.Cleanup(set.Close)

			var keys []string
			for _, e := range set.entries {
				if e.Provider == nil {
					t.Errorf("entry %q has no provider", e.Key)
				}
				if e.Key != "local" && !slices.ContainsFunc(providerKeys, func(pk providerKey) bool { return pk.key == e.Key }) {
					t.Errorf("entry %q is not in providerKeys, so --provider rejects it", e.Key)
				}
				keys = append(keys, e.Key)
			}
			if !slices.Equal(keys, tt.want) {
				t.Fatalf("keys = %v, want %v", keys, tt.want)
			}
			if set.local == nil || set.radioFavorites == nil {
				t.Fatal("the local provider and the radio favorites must be set")
			}
			for _, key := range []string{"jellyfin", "emby", "plex"} {
				want := key != "plex" && slices.Contains(tt.want, key)
				if got := set.resumeServer(key) != nil; got != want {
					t.Errorf("resumeServer(%q) set = %v, want %v", key, got, want)
				}
			}
			for _, e := range set.entries {
				if nav, ok := e.Provider.(*navidrome.NavidromeClient); ok && nav.SaveSort == nil {
					t.Error("the Navidrome album sort is not saved to the config")
				}
			}
		})
	}
}

// buildProviders makes one favorites store and one history store. The local
// provider lists the virtual playlists from the same stores, so a write
// through the set shows in the local provider at once.
func TestBuildProvidersSharesTheStores(t *testing.T) {
	isolateProviderEnv(t)
	set := buildProviders(config.Config{})
	t.Cleanup(set.Close)
	if set.favorites == nil || set.history == nil {
		t.Fatal("the favorites and history stores must be set")
	}
	track := playlist.Track{Path: "/music/a.mp3", Title: "A"}
	if _, err := set.favorites.Toggle(track); err != nil {
		t.Fatal(err)
	}
	if err := set.history.Record(track, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{favorites.PlaylistName, history.PlaylistName} {
		tracks, err := set.local.Tracks(name)
		if err != nil || len(tracks) != 1 || tracks[0].Path != track.Path {
			t.Errorf("local Tracks(%q) = %+v, %v, want %s", name, tracks, err, track.Path)
		}
	}
}

// With no HOME, XDG_CONFIG_HOME or CLIAMP_CONFIG_DIR, cliamp has no config
// directory and no local provider. The Model then starts without one and
// does not panic.
func TestBuildProvidersWithoutConfigDir(t *testing.T) {
	// APPDATA and USERPROFILE are the config dir fallbacks on Windows.
	for _, name := range []string{"HOME", "CLIAMP_CONFIG_DIR", "XDG_CONFIG_HOME", "APPDATA", "USERPROFILE", "NAVIDROME_URL"} {
		t.Setenv(name, "")
	}
	set := buildProviders(config.Config{})
	t.Cleanup(set.Close)
	if set.local != nil {
		t.Fatal("local provider set without a config directory")
	}
	for _, e := range set.entries {
		if e.Key == "local" {
			t.Fatal("the provider list has a local entry without a config directory")
		}
	}
	if lp := set.localPlaylists(); lp != nil {
		t.Fatalf("localPlaylists() = %#v, want a nil interface", lp)
	}
	model.New(&player.Player{}, playlist.New(), set.entries, "cliamp", set.localPlaylists(), set.favorites, set.history, nil, nil, config.SaveFunc{})
}

// fakeStreamer decodes fake: URIs, as Spotify decodes spotify: URIs, and
// counts its Close calls.
type fakeStreamer struct {
	closes int
}

func (*fakeStreamer) Name() string                                { return "Fake" }
func (*fakeStreamer) Playlists() ([]playlist.PlaylistInfo, error) { return nil, nil }
func (*fakeStreamer) Tracks(string) ([]playlist.Track, error)     { return nil, nil }
func (*fakeStreamer) URISchemes() []string                        { return []string{"fake:"} }
func (f *fakeStreamer) Close()                                    { f.closes++ }

func (*fakeStreamer) NewStreamer(string) (beep.StreamSeekCloser, beep.Format, time.Duration, error) {
	return nil, beep.Format{}, 0, errors.New("fake streamer opened")
}

var (
	_ provider.CustomStreamer = (*fakeStreamer)(nil)
	_ provider.Closer         = (*fakeStreamer)(nil)
)

// The player opens the URI schemes of every provider.CustomStreamer with
// that provider, and a shutdown closes every provider.Closer. No provider
// name appears in the wiring.
func TestProviderSetUsesCapabilities(t *testing.T) {
	fake := &fakeStreamer{}
	set := &providerSet{entries: []provider.Entry{
		{Key: "radio", Name: "Radio", Provider: &fakeRadio{}},
		{Key: "fake", Name: "Fake", Provider: fake},
	}}

	engine := &player.Player{}
	set.registerPlayerHooks(engine)
	err := engine.PlayAt("fake:track:1", time.Minute, 0)
	if err == nil || !strings.Contains(err.Error(), "fake streamer opened") {
		t.Fatalf("PlayAt error = %v, want the error of the fake streamer", err)
	}

	set.Close()
	if fake.closes != 1 {
		t.Fatalf("Close calls = %d, want 1", fake.closes)
	}
}

func TestProviderSetRegistersPlexSourceResolver(t *testing.T) {
	prov := plex.NewFromConfig(config.PlexConfig{URL: "http://127.0.0.1:1", Token: "token"})
	set := &providerSet{entries: []provider.Entry{{Key: "plex", Name: "Plex", Provider: prov}}}
	engine := &player.Player{}
	set.registerPlayerHooks(engine)
	if !engine.HasSourceResolver(plex.TrackURIPrefix + "srv:42") {
		t.Fatal("Plex source resolver was not registered")
	}
}

// A saved track of a plugin that does not run names the step that helps. It
// never opens as a local file.
func TestTrackOfPluginThatDoesNotRun(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	plugins := filepath.Join(dir, "plugins")
	for _, m := range []wasm.Manifest{
		{ID: "tidal", Name: "Tidal", Provider: &wasm.Provider{Features: []string{"resolve"}, LegacyPrefix: "tidal://track/"}},
		{ID: "yandex", Name: "Yandex Music", Provider: &wasm.Provider{Features: []string{"resolve"}, LegacyPrefix: "yandex:track:"}},
		{ID: "soundcloud", Name: "SoundCloud", Provider: &wasm.Provider{}},
	} {
		m.Permissions = []string{"provider"}
		wasmtest.Install(t, plugins, m)
	}
	mgr, err := plugin.New(map[string]map[string]string{"tidal": {"enabled": "false"}}, nil, nil)
	t.Cleanup(mgr.Close)
	if err != nil {
		t.Fatal(err)
	}
	var set providerSet
	set.addPlugins(mgr)
	engine := &player.Player{}
	set.registerPlayerHooks(engine)
	mgr.RegisterResolvers(engine)
	engine.SetPlaybackGeneration(1)

	missing := func(name, id string) string {
		return "resolve source: " + name + " is not installed. Run `cliamp plugins install cliamp/provider-" + id + "`."
	}
	for path, want := range map[string]string{
		"qobuz://track/42":       missing("Qobuz", "qobuz"),
		"lyrion://track/42":      missing("Lyrion", "lyrion"),
		"ibroadcast://track/42":  missing("iBroadcast", "ibroadcast"),
		"telegram:channel/42":    missing("Telegram", "telegram"),
		"plugin://lyrion/42":     missing("Lyrion", "lyrion"),
		"plugin+hls://qobuz/42":  missing("Qobuz", "qobuz"),
		"tidal://track/42":       "resolve source: Tidal does not run. Run `cliamp plugins enable tidal`.",
		"plugin://tidal/42":      "resolve source: Tidal does not run. Run `cliamp plugins enable tidal`.",
		"plugin://other/42":      `resolve source: plugin "other" is not installed.`,
		"plugin://soundcloud/42": "resolve source: SoundCloud does not play this track",
		// The resolver of the plugin refuses this ID, so the plugin still owns
		// its paths.
		"plugin://yandex/%zz": "invalid URL escape",
		"yandex:track:%zz":    "invalid URL escape",
	} {
		// The player keeps the prefixes in a map, which has no fixed order.
		for range 20 {
			err := engine.PlayAtForGeneration(path, time.Minute, 0, 1)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("play %s = %v, want %q", path, err, want)
				break
			}
		}
	}
}

func TestIsBufferedProviderURL(t *testing.T) {
	for _, tc := range []struct {
		url  string
		want bool
	}{
		{"https://music.example.com/rest/stream.view?id=77", true},
		{"https://music.example.com/Items/77/Download", true},
		{"https://music.example.com/library/parts/77/file.flac", true},
		{"plugin://example/77", false},
		{"https://stream.example.com/live.mp3", false},
		{"http://nas.local:9000/music/current/cover.jpg", false},
	} {
		if got := isBufferedProviderURL(tc.url); got != tc.want {
			t.Errorf("isBufferedProviderURL(%q) = %t, want %t", tc.url, got, tc.want)
		}
	}
}

// A page URL that playlist.IsYTDL accepts opens through yt-dlp, also when a
// Jellyfin server registers a source resolver for every https URL.
func TestPlayerHooksSendYTDLPagesToYTDLP(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell fixtures")
	}
	bin := t.TempDir()
	for name, body := range map[string]string{
		"yt-dlp": "#!/bin/sh\necho 'ERROR: fake yt-dlp ran' >&2\nexit 1\n",
		"ffmpeg": "#!/bin/sh\ncat >/dev/null\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// A request that reaches the network fails at once.
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")

	set := &providerSet{entries: []provider.Entry{
		{Key: "jellyfin", Name: "Jellyfin", Provider: jellyfin.NewFromConfig(config.JellyfinConfig{URL: "http://127.0.0.1:1", Token: "token", UserID: "user-1"})},
	}}
	engine := &player.Player{}
	set.registerPlayerHooks(engine)
	engine.SetPlaybackGeneration(1)
	preloadGen := engine.BeginPreload()
	for _, op := range []struct {
		name string
		open func(path string) error
	}{
		{name: "play", open: func(path string) error { return engine.PlayAtForGeneration(path, time.Minute, 0, 1) }},
		{name: "preload", open: func(path string) error { return engine.PreloadForGeneration(path, time.Minute, preloadGen) }},
	} {
		t.Run(op.name, func(t *testing.T) {
			for _, page := range []string{
				"https://www.youtube.com/watch?v=abc",
				"https://soundcloud.com/artist/track",
				"https://artist.bandcamp.com/track/song",
				"https://www.mixcloud.com/creator/show/",
				"https://music.163.com/song?id=42",
			} {
				if err := op.open(page); err == nil || !strings.Contains(err.Error(), "fake yt-dlp ran") {
					t.Fatalf("open %s: %v, want the error of the fake yt-dlp", page, err)
				}
			}
		})
	}
}

// fakeRadio is a provider with no optional capability.
type fakeRadio struct{}

func (fakeRadio) Name() string                                { return "Radio" }
func (fakeRadio) Playlists() ([]playlist.PlaylistInfo, error) { return nil, nil }
func (fakeRadio) Tracks(string) ([]playlist.Track, error)     { return nil, nil }

// serverResumeSaver saves the play context only for a track that the server
// owns. A track from another server, a local file or the welcome track leaves
// no resume state.
func TestServerResumeSaver(t *testing.T) {
	server := emby.NewFromConfig(config.EmbyConfig{
		URL: "https://emby.example.com", Token: "token", UserID: "user-1",
	})
	owned, ownedURL := "emby:track:two", "https://emby.example.com/Items/two/Download?api_key=token"
	context := []playlist.Track{
		{Path: "emby:track:one", Title: "One", Stream: true, ProviderMeta: map[string]string{"emby.id": "one"}},
		{Path: owned, Title: "Two", Stream: true, ProviderMeta: map[string]string{"emby.id": "two"}},
	}
	for _, tt := range []struct {
		name    string
		path    string
		welcome string
		want    resume.State
	}{
		{
			name: "owned stream",
			path: owned,
			want: resume.State{Path: owned, PositionSec: 42, Context: context, ContextIndex: 1},
		},
		{
			name: "owned URL",
			path: ownedURL,
			want: resume.State{Path: ownedURL, PositionSec: 42, Context: context, ContextIndex: 1},
		},
		{name: "other server", path: "jellyfin:track:two"},
		{name: "URL of another server", path: "https://jf.example.com/Items/two/Download?api_key=token"},
		{name: "local file", path: "/music/two.mp3"},
		{name: "welcome track", path: owned, welcome: owned, want: resume.State{Path: "/music/saved.mp3", PositionSec: 30}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
			if tt.welcome != "" {
				resume.Save("/music/saved.mp3", 30)
			}
			serverResumeSaver(server.Provider, tt.welcome)(playlist.Track{Path: tt.path, Title: "Two"}, 42, context, 1)
			if got := resume.Load(); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("saved state = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// The list of a long queue goes to resume.json once for each track. The saves
// of the next seconds change only the position.
func TestServerResumeSaverWritesTheListOnce(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	server := emby.NewFromConfig(config.EmbyConfig{
		URL: "https://emby.example.com", Token: "token", UserID: "user-1",
	})
	context := make([]playlist.Track, 1000)
	for i := range context {
		id := fmt.Sprintf("song-%d", i)
		context[i] = playlist.Track{
			Path: "emby:track:" + id, Title: "Song", Stream: true,
			ProviderMeta: map[string]string{"emby.id": id},
		}
	}
	save := serverResumeSaver(server.Provider, "")
	save(context[7], 0, context, 7)
	list, err := os.ReadFile(filepath.Join(dir, "resume.json"))
	if err != nil {
		t.Fatal(err)
	}

	for secs := 2; secs <= 60; secs += 2 {
		save(context[7], secs, context, 7)
		if now, err := os.ReadFile(filepath.Join(dir, "resume.json")); err != nil || !bytes.Equal(now, list) {
			t.Fatalf("the save at %d s wrote the list of %d tracks again (%d bytes, %v)", secs, len(context), len(now), err)
		}
	}
	want := resume.State{Path: context[7].Path, PositionSec: 60, Context: context, ContextIndex: 7}
	if got := resume.Load(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Load() = %q at %d s with %d tracks, want %q at 60 s with %d tracks", got.Path, got.PositionSec, len(got.Context), want.Path, len(context))
	}
}

// TestBuildProvidersNavidromeStartView checks that start_view makes Navidrome
// open its browser, and that no value or an unknown value keeps the pane.
func TestBuildProvidersNavidromeStartView(t *testing.T) {
	tests := []struct {
		view string
		want provider.BrowseMode
	}{
		{"", 0},
		{"playlists", 0},
		{"genre", 0},
		{"artist", provider.BrowseArtists},
		{"album", provider.BrowseAlbums},
		{"artist_album", provider.BrowseArtistAlbums},
	}
	for _, tt := range tests {
		t.Run("view="+tt.view, func(t *testing.T) {
			isolateProviderEnv(t)
			set := buildProviders(config.Config{Navidrome: config.NavidromeConfig{
				URL: "https://music.example.com", User: "a", Password: "b", StartView: tt.view,
			}})
			t.Cleanup(set.Close)
			var found bool
			for _, e := range set.entries {
				if e.Key != "navidrome" {
					continue
				}
				found = true
				d, ok := e.Provider.(provider.DefaultBrowseModeProvider)
				if ok != (tt.want != 0) || (ok && d.DefaultBrowseMode() != tt.want) {
					t.Errorf("default browse mode = %v/%v, want %v", d, ok, tt.want)
				}
			}
			if !found {
				t.Fatal("no navidrome entry")
			}
		})
	}
}

func TestJellyfinStartView(t *testing.T) {
	tests := []struct {
		view string
		want provider.BrowseMode
	}{
		{"", provider.BrowseArtistAlbums},
		{"artist_album", provider.BrowseArtistAlbums},
		{"artist", provider.BrowseArtists},
		{"album", provider.BrowseAlbums},
		{"playlists", 0},
	}
	for _, tt := range tests {
		t.Run("view="+tt.view, func(t *testing.T) {
			isolateProviderEnv(t)
			set := buildProviders(config.Config{Jellyfin: config.JellyfinConfig{
				URL: "https://jelly.example.com", Token: "tok", StartView: tt.view,
			}})
			t.Cleanup(set.Close)
			if set.resumeServer("jellyfin") == nil {
				t.Fatal("resumeServer(jellyfin) = nil")
			}
			var found bool
			for _, e := range set.entries {
				if e.Key != "jellyfin" {
					continue
				}
				found = true
				d, ok := e.Provider.(provider.DefaultBrowseModeProvider)
				if ok != (tt.want != 0) || (ok && d.DefaultBrowseMode() != tt.want) {
					t.Errorf("default browse mode = %v/%v, want %v", d, ok, tt.want)
				}
			}
			if !found {
				t.Fatal("no jellyfin entry")
			}
		})
	}
}

// TestNavidromeHostHeadersWithStartView checks that a stream request of the
// player carries the headers of the Navidrome provider that buildProviders
// registers, with and without a start_view wrapper.
func TestNavidromeHostHeadersWithStartView(t *testing.T) {
	for _, view := range []string{"", "artist"} {
		t.Run("view="+view, func(t *testing.T) {
			isolateProviderEnv(t)
			t.Setenv("NO_PROXY", "127.0.0.1")
			got := make(chan string, 4)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				select {
				case got <- r.Header.Get("CF-Access-Client-Secret"):
				default:
				}
				http.Error(w, "no audio", http.StatusNotFound)
			}))
			defer srv.Close()
			set := buildProviders(config.Config{Navidrome: config.NavidromeConfig{
				URL: srv.URL, User: "a", Password: "b", StartView: view,
				Headers: map[string]string{"CF-Access-Client-Secret": "s3cret"},
			}})
			t.Cleanup(set.Close)
			engine := &player.Player{}
			set.registerPlayerHooks(engine)
			engine.SetPlaybackGeneration(1)
			for _, path := range []string{"navidrome:track:1", srv.URL + "/rest/stream?id=1"} {
				// The server answers 404, so the play call fails. The header check follows.
				_ = engine.PlayAtForGeneration(path, time.Minute, 0, 1)
				select {
				case v := <-got:
					if v != "s3cret" {
						t.Fatalf("%s: stream request header = %q, want the configured value", path, v)
					}
				case <-time.After(5 * time.Second):
					t.Fatalf("%s: the server got no stream request", path)
				}
			}
		})
	}
}
