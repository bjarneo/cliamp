package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/internal/plugintrust"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/playlist"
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
