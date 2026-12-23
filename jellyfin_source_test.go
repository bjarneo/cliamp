package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/emby"
	"github.com/bjarneo/cliamp/external/jellyfin"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

func TestJellyfinSourceResolutionForPlayAndPreload(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // the sign-in creates the device ID
	var authCalls, streamCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/media/Users/AuthenticateByName":
			authCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"User":{"Id":"user-1"},"AccessToken":"new-token"}`)
		case "/media/Items/one/Download", "/media/Items/two/Download":
			streamCalls.Add(1)
			if got := r.URL.Query().Get("api_key"); got != "new-token" {
				t.Errorf("engine requested stream with token %q, want new-token", got)
			}
			// Stop after observing the engine's HTTP request, before decoding or audio output.
			http.Error(w, "stop before decoding", http.StatusServiceUnavailable)
		default:
			t.Errorf("unexpected request: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	prov := jellyfin.NewFromConfig(config.JellyfinConfig{
		URL: srv.URL + "/media", User: "user", Password: "password",
	})
	ids := []string{"one", "two"}
	tracks := make([]playlist.Track, len(ids))
	for i, id := range ids {
		track, ok := prov.RestoreTrack(playlist.Track{Path: srv.URL + "/media/Items/" + id + "/Download?api_key=old-token"})
		if !ok || track.Path != "jellyfin:track:"+id {
			t.Fatalf("RestoreTrack() = (%+v, %v), want jellyfin:track:%s", track, ok, id)
		}
		tracks[i] = track
	}
	if authCalls.Load() != 0 || streamCalls.Load() != 0 {
		t.Fatal("restoring context made a network request")
	}

	engine := &player.Player{}
	set := &providerSet{entries: []provider.Entry{{Key: "jellyfin", Name: "Jellyfin", Provider: prov}}}
	set.registerPlayerHooks(engine)
	engine.SetPlaybackGeneration(1)
	for _, tt := range []struct {
		name string
		open func() error
	}{
		{name: "play", open: func() error {
			return engine.PlayAtForGeneration(tracks[0].Path, 3*time.Minute, 95*time.Second, 1)
		}},
		{name: "preload", open: func() error {
			return engine.PreloadForGeneration(tracks[1].Path, 3*time.Minute, engine.BeginPreload())
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.open(); err == nil || !strings.Contains(err.Error(), "nav buffer: http status 503 Service Unavailable") {
				t.Fatalf("engine source open error = %v, want deliberate stream rejection", err)
			}
		})
	}
	if authCalls.Load() != 1 || streamCalls.Load() != 2 {
		t.Fatalf("authentication/stream requests = %d/%d, want 1/2", authCalls.Load(), streamCalls.Load())
	}
	for i, track := range tracks {
		if want := "jellyfin:track:" + ids[i]; track.Path != want {
			t.Fatalf("logical path changed to %q, want %q", track.Path, want)
		}
	}
}

// With Jellyfin and Emby both configured, the player opens a track path and a
// download URL with the token of the server that owns it. A URL of another
// host plays as saved.
func TestServerSourceResolutionPicksOwner(t *testing.T) {
	newServer := func(t *testing.T) (*httptest.Server, *atomic.Value) {
		t.Helper()
		var token atomic.Value
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token.Store(r.URL.Query().Get("api_key"))
			http.Error(w, "stop before decoding", http.StatusServiceUnavailable)
		}))
		t.Cleanup(srv.Close)
		return srv, &token
	}
	jf, jfToken := newServer(t)
	em, emToken := newServer(t)
	other, otherToken := newServer(t)

	set := &providerSet{entries: []provider.Entry{
		{Key: "jellyfin", Name: "Jellyfin", Provider: jellyfin.NewFromConfig(config.JellyfinConfig{URL: jf.URL, Token: "jf-token", UserID: "user-1"})},
		{Key: "emby", Name: "Emby", Provider: emby.NewFromConfig(config.EmbyConfig{URL: em.URL, Token: "emby-token", UserID: "user-2"})},
	}}
	engine := &player.Player{}
	set.registerPlayerHooks(engine)
	engine.SetPlaybackGeneration(1)

	for _, tt := range []struct {
		name  string
		path  string
		token *atomic.Value
		want  string
	}{
		{name: "jellyfin", path: "jellyfin:track:one", token: jfToken, want: "jf-token"},
		{name: "emby", path: "emby:track:two", token: emToken, want: "emby-token"},
		{name: "jellyfin URL", path: jf.URL + "/Items/one/Download?api_key=old", token: jfToken, want: "jf-token"},
		{name: "emby URL", path: em.URL + "/Items/two/Download?api_key=old", token: emToken, want: "emby-token"},
		{name: "other host", path: other.URL + "/Items/three/Download?api_key=old", token: otherToken, want: "old"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.token.Store("no request")
			if err := engine.PlayAtForGeneration(tt.path, time.Minute, 0, 1); err == nil {
				t.Fatal("engine opened the stream, want the deliberate rejection")
			}
			if got, _ := tt.token.Load().(string); got != tt.want {
				t.Fatalf("server got token %q, want %q", got, tt.want)
			}
		})
	}
}

// The player sends the download request itself. When the server ended the
// session, the provider signs in again and the player repeats the download.
func TestServerSourceSignsInAgain(t *testing.T) {
	for _, tt := range []struct {
		name string
		prov func(url string) (playlist.Provider, func(string) (string, error))
	}{
		{"jellyfin", func(url string) (playlist.Provider, func(string) (string, error)) {
			p := jellyfin.NewFromConfig(config.JellyfinConfig{URL: url, User: "user", Password: "password"})
			return p, p.ResolveSource
		}},
		{"emby", func(url string) (playlist.Provider, func(string) (string, error)) {
			p := emby.NewFromConfig(config.EmbyConfig{URL: url, User: "user", Password: "password"})
			return p, p.ResolveSource
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir()) // the sign-in creates the device ID
			var mu sync.Mutex
			var signIns int
			var session string
			var downloads []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch {
				case r.URL.Path == "/Users/AuthenticateByName":
					signIns++
					session = fmt.Sprintf("session-%d", signIns)
					fmt.Fprintf(w, `{"User":{"Id":"user-1"},"AccessToken":%q}`, session)
				case strings.HasSuffix(r.URL.Path, "/Download"):
					token := r.URL.Query().Get("api_key")
					downloads = append(downloads, token)
					if token != session {
						http.Error(w, "session ended", http.StatusUnauthorized)
						return
					}
					http.Error(w, "stop before decoding", http.StatusServiceUnavailable)
				case r.Header.Get("X-Emby-Token") != session:
					http.Error(w, "session ended", http.StatusUnauthorized)
				default:
					io.WriteString(w, `{}`)
				}
			}))
			defer srv.Close()

			prov, resolve := tt.prov(srv.URL)
			path, err := resolve(srv.URL + "/Items/one/Download")
			if err != nil {
				t.Fatalf("ResolveSource() error: %v", err)
			}
			engine := &player.Player{}
			set := &providerSet{entries: []provider.Entry{{Key: tt.name, Name: tt.name, Provider: prov}}}
			set.registerPlayerHooks(engine)
			engine.SetPlaybackGeneration(1)

			for i, source := range []string{path, playlist.ServerTrackURI(tt.name, "one")} {
				mu.Lock()
				session, downloads = "", nil // an administrator ends the session
				mu.Unlock()
				err = engine.PlayAtForGeneration(source, time.Minute, 0, 1)
				if err == nil || !strings.Contains(err.Error(), "http status 503") {
					t.Fatalf("engine error = %v, want the deliberate rejection of the repeated download", err)
				}
				if want := []string{fmt.Sprintf("session-%d", i+1), fmt.Sprintf("session-%d", i+2)}; !slices.Equal(downloads, want) {
					t.Fatalf("downloads of source %d with the tokens %q, want %q", i, downloads, want)
				}
			}
			if signIns != 3 {
				t.Fatalf("sign-ins = %d, want 3", signIns)
			}
		})
	}
}
