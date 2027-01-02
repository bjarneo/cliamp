package plugin

import (
	"testing"

	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

func TestArtistForTrack(t *testing.T) {
	f := features{Source: &Source{guest: &guest{Manifest: wasm.Manifest{ID: "p"}}}}
	for _, tc := range []struct {
		name  string
		track playlist.Track
		want  provider.ArtistInfo
		ok    bool
	}{
		{
			name:  "named artist",
			track: playlist.Track{Artist: "A, B", ProviderMeta: map[string]string{"plugin.id": "p", "p.artist_id": "7", "p.artist_name": "A"}},
			want:  provider.ArtistInfo{ID: "7", Name: "A"},
			ok:    true,
		},
		{
			name:  "track artist as name",
			track: playlist.Track{Path: "plugin://p/1", Artist: "A", ProviderMeta: map[string]string{"p.artist_id": "7"}},
			want:  provider.ArtistInfo{ID: "7", Name: "A"},
			ok:    true,
		},
		{name: "no artist id", track: playlist.Track{Path: "plugin://p/1"}},
		{name: "another provider", track: playlist.Track{Path: "plugin://q/1", ProviderMeta: map[string]string{"q.artist_id": "7"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := f.ArtistForTrack(tc.track)
			if got != tc.want || ok != tc.ok {
				t.Errorf("ArtistForTrack = %+v, %v, want %+v, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}
