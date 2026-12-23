package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bjarneo/cliamp/internal/plugintrust"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// InstalledProvider needs no compile for an approved file. The code section of
// this module is broken, so a compile fails.
func TestInstalledProviderDoesNotCompile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	plugins := filepath.Join(dir, "plugins")
	if err := os.Mkdir(plugins, 0o700); err != nil {
		t.Fatal(err)
	}
	permissions := []string{"provider"}
	module := append(wasmtest.Module(t, wasm.Manifest{ID: "p", Permissions: permissions, Provider: &wasm.Provider{}}), 10, 1, 0xff)
	path := filepath.Join(plugins, "p.wasm")
	if err := os.WriteFile(path, module, 0o600); err != nil {
		t.Fatal(err)
	}
	if InstalledProvider("p") {
		t.Error("accepted a provider without an approval")
	}
	if err := plugintrust.ApproveHash(plugins, "p", path, plugintrust.Hash(module), permissions); err != nil {
		t.Fatal(err)
	}
	if !InstalledProvider("p") {
		t.Error("refused the approved provider")
	}
}

// The UI binds the lists of a provider to a context. The worker of this plugin
// is busy, so only the end of the context ends a list.
func TestListsEndWithTheirContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		g := &guest{Manifest: wasm.Manifest{ID: "p", Name: "P"}, manager: &Manager{requests: context.Background()}, queue: make(chan func(), eventQueueSize)}
		f := features{Source: &Source{guest: g}}.WithContext(ctx).(features)
		for name, list := range map[string]func() error{
			"artists":       func() error { _, err := f.Artists(); return err },
			"artist albums": func() error { _, err := f.ArtistAlbums("1"); return err },
			"albums":        func() error { _, err := f.AlbumList("name", 0, 10); return err },
			"album tracks":  func() error { _, err := f.AlbumTracks("1"); return err },
			"genres":        func() error { _, err := f.Genres(); return err },
			"genre tracks":  func() error { _, err := f.GenreTracks("1", "name"); return err },
			"page":          func() error { _, _, err := f.TracksPage("1", 0); return err },
			"dialogs":       func() error { _, err := f.Dialogs(); return err },
			"chats":         func() error { _, err := f.Chats(); return err },
		} {
			if err := list(); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%s: %v, want the end of the context", name, err)
			}
		}
	})
}

// Each list of the library and each edit keeps the context of its call. The host
// then refuses the call of a plugin to its own provider, which could never run.
func TestLibraryCallsKeepTheirContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &guest{Manifest: wasm.Manifest{ID: "p", Name: "P"}, manager: &Manager{requests: context.Background()}, queue: make(chan func(), eventQueueSize)}
		ctx := context.WithValue(t.Context(), workerKey{}, g)
		s := &Source{guest: g}
		f := features{Source: s}.WithContext(ctx).(features)
		for name, call := range map[string]func() error{
			"playlists":     func() error { _, err := s.PlaylistsContext(ctx); return err },
			"artists":       func() error { _, err := f.Artists(); return err },
			"artist albums": func() error { _, err := f.ArtistAlbums("1"); return err },
			"albums":        func() error { _, err := f.AlbumList("name", 0, 10); return err },
			"rename":        func() error { return f.RenamePlaylist("1", "New") },
			"delete":        func() error { return f.DeletePlaylist("1") },
			"remove":        func() error { return f.RemoveTrack("1", 0) },
			"save":          func() error { return f.SavePlaylist("1", nil) },
		} {
			if err := call(); !errors.Is(err, errOwnCall) {
				t.Errorf("%s: %v, want %v", name, err, errOwnCall)
			}
		}
	})
}

func TestSourceConvert(t *testing.T) {
	newSource := func(features ...string) *Source {
		return &Source{
			guest: &guest{
				Manifest: wasm.Manifest{
					ID:   "tidal",
					Name: "Tidal",
					Provider: &wasm.Provider{
						Features: features,
					},
				},
			},
		}
	}

	tests := []struct {
		name        string
		features    []string
		item        item
		wantErr     string
		wantPath    string
		wantStream  bool
		wantIsAlbum bool
		wantAlbumID string
	}{
		{
			name:       "resolved track from opaque ID",
			features:   []string{"resolve"},
			item:       item{Track: Track{Title: "Song"}, ID: "42"},
			wantPath:   "plugin://tidal/42",
			wantStream: true,
		},
		{
			name:       "already prefixed track",
			features:   []string{"resolve"},
			item:       item{Track: Track{Title: "Song", Path: "plugin://tidal/42"}},
			wantPath:   "plugin://tidal/42",
			wantStream: true,
		},
		{
			name:       "direct HTTPS URL without resolver",
			features:   []string{"search"},
			item:       item{Track: Track{Title: "Stream", Path: "https://example.org/track.flac"}},
			wantPath:   "https://example.org/track.flac",
			wantStream: true,
		},
		{
			name:     "album placeholder with tidal album URI strips non-web path",
			features: []string{"search", "albums", "resolve"},
			item: item{
				Track: Track{Title: "Album", Path: "tidal://album/12345"},
				Meta: map[string]string{
					playlist.MetaKind:    playlist.MetaKindAlbum,
					playlist.MetaAlbumID: "12345",
				},
			},
			wantPath:    "",
			wantStream:  false,
			wantIsAlbum: true,
			wantAlbumID: "12345",
		},
		{
			name:     "album placeholder with empty path and artists feature",
			features: []string{"search", "artists", "resolve"},
			item: item{
				Track: Track{Title: "Album"},
				Meta: map[string]string{
					playlist.MetaKind:    playlist.MetaKindAlbum,
					playlist.MetaAlbumID: "67890",
				},
			},
			wantPath:    "",
			wantStream:  false,
			wantIsAlbum: true,
			wantAlbumID: "67890",
		},
		{
			name:     "album placeholder strips local file path",
			features: []string{"search", "albums"},
			item: item{
				Track: Track{Title: "Album", Path: "/etc/passwd"},
				Meta: map[string]string{
					playlist.MetaKind:    playlist.MetaKindAlbum,
					playlist.MetaAlbumID: "12345",
				},
			},
			wantPath:    "",
			wantStream:  false,
			wantIsAlbum: true,
			wantAlbumID: "12345",
		},
		{
			name:     "album placeholder keeps HTTPS URL",
			features: []string{"search", "albums"},
			item: item{
				Track: Track{Title: "Show", Path: "https://example.org/feed.xml"},
				Meta: map[string]string{
					playlist.MetaKind:    playlist.MetaKindAlbum,
					playlist.MetaAlbumID: "https://example.org/feed.xml",
				},
			},
			wantPath:    "https://example.org/feed.xml",
			wantStream:  true,
			wantIsAlbum: true,
			wantAlbumID: "https://example.org/feed.xml",
		},
		{
			name:     "album placeholder with ID does not become playable track URI",
			features: []string{"search", "albums", "resolve"},
			item: item{
				Track: Track{Title: "Album"},
				ID:    "12345",
				Meta: map[string]string{
					playlist.MetaKind:    playlist.MetaKindAlbum,
					playlist.MetaAlbumID: "12345",
				},
			},
			wantPath:    "",
			wantStream:  false,
			wantIsAlbum: true,
			wantAlbumID: "12345",
		},
		{
			name:     "album placeholder without albumID is rejected",
			features: []string{"search", "albums", "resolve"},
			item: item{
				Track: Track{Title: "Album", Path: "tidal://album/12345"},
				Meta: map[string]string{
					playlist.MetaKind: playlist.MetaKindAlbum,
				},
			},
			wantErr: "invalid track path or missing resolver",
		},
		{
			name:     "album placeholder without album loader feature is rejected",
			features: []string{"search", "resolve"},
			item: item{
				Track: Track{Title: "Album", Path: "tidal://album/12345"},
				Meta: map[string]string{
					playlist.MetaKind:    playlist.MetaKindAlbum,
					playlist.MetaAlbumID: "12345",
				},
			},
			wantErr: "invalid track path or missing resolver",
		},
		{
			name:     "non-album local path is rejected",
			features: []string{"search", "albums", "resolve"},
			item:     item{Track: Track{Title: "Secret", Path: "/etc/passwd"}},
			wantErr:  "invalid track path or missing resolver",
		},
		{
			name:     "track ID without resolve feature is rejected",
			features: []string{"search"},
			item:     item{Track: Track{Title: "Song"}, ID: "42"},
			wantErr:  "invalid track path or missing resolver",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newSource(tc.features...)
			tracks, err := s.convert([]item{tc.item})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("convert() error = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("convert() error = %v", err)
			}
			if len(tracks) != 1 {
				t.Fatalf("len(tracks) = %d, want 1", len(tracks))
			}
			got := tracks[0]
			if got.Path != tc.wantPath {
				t.Errorf("Path = %q, want %q", got.Path, tc.wantPath)
			}
			if got.Stream != tc.wantStream {
				t.Errorf("Stream = %v, want %v", got.Stream, tc.wantStream)
			}
			if got.IsAlbum() != tc.wantIsAlbum {
				t.Errorf("IsAlbum() = %v, want %v", got.IsAlbum(), tc.wantIsAlbum)
			}
			if got.AlbumID() != tc.wantAlbumID {
				t.Errorf("AlbumID() = %q, want %q", got.AlbumID(), tc.wantAlbumID)
			}
		})
	}
}

// A bad row costs only that row. Each row keeps its place, because a plugin
// removes a track by its index.
func TestBadRowKeepsTheList(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{
		ID: "library", Permissions: []string{"provider"}, Provider: &wasm.Provider{Features: []string{"albums", "resolve"}},
	})
	m, err := New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	library, ok := provider.As[provider.AlbumTrackLoader](m.Providers()[0].Provider)
	if !ok {
		t.Fatal("the plugin has no albums")
	}

	const good = `{"id":"1","title":"Good","duration":60}`
	const noPath = "invalid track path or missing resolver"
	for _, tt := range []struct {
		name, row, reason string
		plays             bool
	}{
		{"no path and no ID", `{"title":"Bad"}`, noPath, false},
		{"local path", `{"title":"Bad","path":"file:///etc/passwd"}`, noPath, false},
		{"album without an ID", `{"title":"Bad","meta":{"kind":"album"}}`, noPath, false},
		{"number as the ID", `{"title":"Bad","id":7}`, "cannot unmarshal number", false},
		{"negative duration", `{"title":"Bad","id":"2","duration":-1}`, "invalid duration", true},
		{"rating above 5", `{"title":"Bad","id":"2","rating":6}`, "invalid rating", true},
		{"fraction as the duration", `{"title":"Bad","id":"2","duration":200.5}`, "cannot unmarshal number 200.5", true},
		{"text as the year", `{"title":"Bad","id":"2","year":"2001"}`, "cannot unmarshal string", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			log := filepath.Join(dir, pluginLogName)
			if err := os.Truncate(log, 0); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			tracks, err := library.AlbumTracks("[" + good + "," + tt.row + "," + good + "]")
			if err != nil || len(tracks) != 3 {
				t.Fatalf("%d tracks, %v", len(tracks), err)
			}
			for i, want := range []string{"Good", "Bad", "Good"} {
				if got := tracks[i]; got.Title != want || got.Unplayable != (i == 1 && !tt.plays) || got.IsAlbum() {
					t.Errorf("track %d = %+v", i, got)
				}
			}
			if bad := tracks[1]; !strings.HasPrefix(bad.Path, "plugin://library/") || bad.DurationSecs != 0 || bad.UserRating != 0 {
				t.Errorf("bad track = %+v", bad)
			}
			data, err := os.ReadFile(log)
			if err != nil || !strings.Contains(string(data), "1 of 3 tracks have bad values. The first is track 2: ") || !strings.Contains(string(data), tt.reason) {
				t.Errorf("log = %q, %v, want %q", data, err, tt.reason)
			}

			tracks, err = library.AlbumTracks("[" + tt.row + "]")
			if tt.plays != (err == nil) || !tt.plays && !strings.Contains(err.Error(), tt.reason) {
				t.Errorf("a list with only this row = %d tracks, %v", len(tracks), err)
			}
		})
	}
}

// The chat picker shows the new filter only after the plugin saved it, so
// SetChats waits for the answer.
func TestSetChatsReturnsTheError(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{
		ID: "chat", Permissions: []string{"provider"}, Provider: &wasm.Provider{Features: []string{"chats"}},
	})
	m, err := New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	chats, ok := provider.As[provider.ChatFilter](m.Providers()[0].Provider)
	if !ok {
		t.Fatal("the plugin has no chat filter")
	}
	if err := chats.SetChats([]string{"1", "2"}); err != nil {
		t.Errorf("SetChats: %v", err)
	}
	if err := chats.SetChats([]string{"full"}); err == nil || !strings.Contains(err.Error(), "disk is full") {
		t.Errorf("SetChats = %v, want the error of the plugin", err)
	}
}

// The server of a plugin can fail, and a plugin can load its library after the
// track started. The lookup of the cover then repeats while the track plays.
func TestArtworkLookupRepeats(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{
		ID: "covers", Permissions: []string{"provider"}, Provider: &wasm.Provider{Features: []string{"artwork"}},
	})
	synctest.Test(t, func(t *testing.T) {
		m, err := New(nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		covers, ok := provider.As[provider.ArtworkProvider](m.Providers()[0].Provider)
		if !ok {
			t.Fatal("the plugin has no covers")
		}
		// The Model asks on each tick, here each second. The guest answers the
		// third lookup.
		track, start := playlist.Track{Path: "plugin://covers/1"}, time.Now()
		var art string
		for time.Since(start) < time.Minute && art == "" {
			time.Sleep(time.Second)
			covers.ArtworkFor(track)
			synctest.Wait()
			art, _ = covers.ArtworkFor(track)
		}
		if wait := time.Since(start); art != "https://example.org/cover.png" || wait != 31*time.Second {
			t.Errorf("cover %q after %v, want the third lookup after 31s", art, wait)
		}
	})
}
