package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// Run the actual distribution files against offline service responses. No
// test reads a real account, opens a browser or contacts a remote endpoint.
func TestProviderDistributions(t *testing.T) {
	dir := os.Getenv("CLIAMP_TEST_PROVIDER_ROOT")
	if dir == "" {
		t.Skip("set CLIAMP_TEST_PROVIDER_ROOT to the directory of provider repositories")
	}
	for _, known := range ProviderPlugins {
		id := known.ID
		t.Run(id, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(dir, "provider-"+id, id+".wasm"))
			if err != nil {
				t.Fatal(err)
			}
			instance, err := wasm.Compile(data, nil, id)
			if err != nil {
				t.Fatal(err)
			}
			defer instance.Close()
			if instance.ID != id || instance.Provider == nil {
				t.Fatalf("invalid manifest: %+v", instance.Manifest)
			}
			var views []string
			for _, v := range instance.Provider.Views {
				views = append(views, v.ID)
			}
			if instance.Name != known.Name || instance.Provider.LegacyPrefix != known.LegacyPrefix || !slices.Equal(views, known.Views) {
				t.Errorf("the manifest is %+v, want %+v", instance.Manifest, known)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			cfg := map[string]string{"user": "test", "url": "https://example.org", "client_id": "demo", "app_id": "demo"}
			if id == "ytmusic" {
				delete(cfg, "client_id")
			}
			err = instance.Start(ctx, func(_ context.Context, method string, params json.RawMessage) (any, error) {
				var a struct{ URL, Key string }
				if err := json.Unmarshal(params, &a); err != nil {
					return nil, err
				}
				switch method {
				case "config":
					return cfg, nil
				case "log", "store.get":
					return nil, nil
				case "credentials.get":
					if a.Key == "account" {
						return nil, nil
					}
					return "test", nil
				case "catalog.batch":
					return args{"tracks": []playlist.Track{{Title: "Sample", Path: "https://example.org/track"}}, "entries": 1}, nil
				case "http.request":
					var body string
					switch id {
					case "lyrion":
						body = `{"result":{"count":1,"playlists_loop":[{"id":1,"playlist":"Demo"}],"playlisttracks_loop":[{"id":3,"title":"Sample","duration":42}]}}`
					case "audiobookshelf":
						book := `{"id":"b1","mediaType":"book","media":{"metadata":{"title":"Sample"},"tracks":[{"index":1,"duration":30,"ino":"42"}]}}`
						switch {
						case strings.Contains(a.URL, "/api/libraries/lib/items"):
							body = `{"total":1,"results":[` + book + `]}`
						case strings.Contains(a.URL, "/api/items/"):
							body = book
						default:
							body = `{"libraries":[{"id":"lib","name":"Books","mediaType":"book"}]}`
						}
					case "bandcamp":
						body = `{"subsonic-response":{"status":"ok","playlists":{"playlist":[{"id":"one","name":"Demo"}]},"playlist":{"entry":[{"id":"song","title":"Sample"}]}}}`
					case "netease":
						body = `{"code":200,"result":{"songs":[{"id":1,"name":"Sample","duration":1000}]}}`
					case "yandex":
						if strings.Contains(a.URL, "/account/status") {
							body = `{"result":{"account":{"uid":123}}}`
						} else {
							body = `{"result":[]}`
						}
					case "mixcloud":
						body = `{"username":"artist","data":[{"key":"/artist/test/","name":"Sample","url":"https://www.mixcloud.com/artist/test/","user":{"name":"Artist"}}]}`
					default:
						return nil, errors.New("unexpected HTTP request")
					}
					return args{"status": 200, "body": []byte(body)}, nil
				}
				return nil, fmt.Errorf("unexpected host method %s", method)
			})
			if err != nil {
				t.Fatal(err)
			}
			request := func(method string, a args) json.RawMessage {
				t.Helper()
				v, err := instance.Invoke(ctx, "provider."+method, a)
				if err != nil {
					t.Fatal(err)
				}
				return v
			}
			lists, err := instance.Invoke(ctx, "provider.playlists", args{"view": id})
			switch id {
			case "telegram":
				if err == nil || !strings.Contains(err.Error(), "api_id") {
					t.Fatalf("missing application ID: %v", err)
				}
				return
			case "qobuz", "tidal", "ibroadcast":
				if err == nil || err.Error() != "auth_required" {
					t.Fatalf("signed out: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var entries []playlist.PlaylistInfo
			if err := json.Unmarshal(lists, &entries); err != nil || len(entries) == 0 {
				t.Fatalf("playlists: %s, %v", lists, err)
			}
			var tracks json.RawMessage
			switch id {
			case "yandex":
				if len(entries) < 2 {
					t.Fatal("missing personal lists")
				}
				return
			case "ytmusic":
				for _, v := range instance.Provider.Views {
					var other []playlist.PlaylistInfo
					if err := json.Unmarshal(request("playlists", args{"view": v.ID}), &other); err != nil || len(other) == 0 {
						t.Fatalf("missing view %s", v.ID)
					}
				}
				fallthrough
			case "netease", "soundcloud", "mixcloud":
				tracks = request("search", args{"query": "test", "limit": 2})
			case "bandcamp":
				tracks = request("tracks", args{"id": "one"})
			default:
				tracks = request("tracks", args{"id": entries[0].ID})
			}
			var items []item
			if err := json.Unmarshal(tracks, &items); err != nil || len(items) == 0 {
				t.Fatalf("tracks: %s, %v", tracks, err)
			}
			manager := Manager{plugins: []*guest{{Manifest: instance.Manifest}}}
			s := manager.Providers()[0].Provider.(*Source)
			converted, err := s.convert(items)
			if err != nil {
				t.Fatal(err)
			}
			if s.has("resolve") {
				if !strings.HasPrefix(converted[0].Path, "plugin://"+id+"/") {
					t.Fatal("expected stable URI")
				}
				var result struct{ URL string }
				if err := json.Unmarshal(request("resolve", args{"id": items[0].ID}), &result); err != nil || !webURL(result.URL) {
					t.Fatal("invalid stream URL")
				}
			}
			if _, ok := provider.As[provider.Searcher](s); !ok {
				t.Error("missing search capability")
			}
		})
	}
}

func TestProviderTidalSearchDistribution(t *testing.T) {
	dir := os.Getenv("CLIAMP_TEST_PROVIDER_ROOT")
	if dir == "" {
		t.Skip("set CLIAMP_TEST_PROVIDER_ROOT to the directory of provider repositories")
	}
	data, err := os.ReadFile(filepath.Join(dir, "provider-tidal", "tidal.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	instance, err := wasm.Compile(data, nil, "tidal")
	if err != nil {
		t.Fatal(err)
	}
	defer instance.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	account := map[string]any{
		"client_id":     "demo",
		"client_secret": "secret",
		"access_token":  "tok",
		"refresh_token": "ref",
		"token_type":    "Bearer",
		"expires_at":    time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		"user_id":       "1",
		"country_code":  "US",
	}
	err = instance.Start(ctx, func(_ context.Context, method string, params json.RawMessage) (any, error) {
		var a struct{ URL, Key string }
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		switch method {
		case "config":
			return map[string]string{"client_id": "demo", "quality": "lossless"}, nil
		case "log", "store.get":
			return nil, nil
		case "credentials.get":
			if a.Key == "account" {
				return account, nil
			}
			return "secret", nil
		case "http.request":
			switch {
			case strings.Contains(a.URL, "/sessions"):
				return args{"status": 200, "body": []byte(`{"sessionId":"s1","userId":1,"countryCode":"US"}`)}, nil
			case strings.Contains(a.URL, "/search/albums"):
				return args{"status": 200, "body": []byte(`{"items":[{"id":123,"title":"Sample Album","artist":{"id":1,"name":"Artist"}}]}`)}, nil
			case strings.Contains(a.URL, "/search/tracks"):
				return args{"status": 200, "body": []byte(`{"items":[{"id":456,"title":"Sample Track","duration":180,"allowStreaming":true,"streamReady":true,"artist":{"name":"Artist"}}]}`)}, nil
			case strings.Contains(a.URL, "/albums/123/tracks"):
				return args{"status": 200, "body": []byte(`{"items":[{"id":789,"title":"Album Track","duration":200,"allowStreaming":true,"streamReady":true,"artist":{"name":"Artist"}}]}`)}, nil
			case strings.Contains(a.URL, "/albums/123"):
				return args{"status": 200, "body": []byte(`{"id":123,"title":"Sample Album","artist":{"id":1,"name":"Artist"}}`)}, nil
			default:
				return nil, fmt.Errorf("unexpected HTTP request %s", a.URL)
			}
		default:
			return nil, fmt.Errorf("unexpected host method %s", method)
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	raw, err := instance.Invoke(ctx, "provider.search", args{"view": "tidal", "query": "sample", "limit": 10})
	if err != nil {
		t.Fatalf("provider.search: %v", err)
	}
	var items []item
	if err := json.Unmarshal(raw, &items); err != nil {
		t.Fatalf("unmarshal search items: %v", err)
	}
	manager := Manager{plugins: []*guest{{Manifest: instance.Manifest}}}
	s := manager.Providers()[0].Provider.(*Source)
	tracks, err := s.convert(items)
	if err != nil {
		t.Fatalf("convert tidal search results: %v", err)
	}
	if len(tracks) != 2 {
		t.Fatalf("len(tracks) = %d, want 2", len(tracks))
	}
	if !tracks[0].IsAlbum() || tracks[0].AlbumID() != "123" || tracks[0].Path != "" {
		t.Errorf("tracks[0] = %+v, want album placeholder 123 with empty path", tracks[0])
	}
	if tracks[1].IsAlbum() || tracks[1].Path != "plugin://tidal/456" {
		t.Errorf("tracks[1] = %+v, want track plugin://tidal/456", tracks[1])
	}

	rawAlbum, err := instance.Invoke(ctx, "provider.album_tracks", args{"view": "tidal", "id": tracks[0].AlbumID()})
	if err != nil {
		t.Fatalf("provider.album_tracks: %v", err)
	}
	var albumItems []item
	if err := json.Unmarshal(rawAlbum, &albumItems); err != nil {
		t.Fatalf("unmarshal album tracks: %v", err)
	}
	albumTracks, err := s.convert(albumItems)
	if err != nil {
		t.Fatalf("convert tidal album tracks: %v", err)
	}
	if len(albumTracks) != 1 || albumTracks[0].Path != "plugin://tidal/789" {
		t.Fatalf("albumTracks = %+v, want one track plugin://tidal/789", albumTracks)
	}
}
