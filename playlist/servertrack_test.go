package playlist

import (
	"reflect"
	"strings"
	"testing"
)

const savedNavidromeURL = "http://music.example.com/nav/rest/stream?c=cliamp&f=json&id=s%2F1&s=abcd&t=0123&u=alice&v=1.0.0"

// setNavidromeOwner makes the server of savedNavidromeURL the configured one.
func setNavidromeOwner(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { SetStreamOwner(nil) })
	SetStreamOwner(func(rawURL string) (server, id string, ok bool) {
		return "navidrome", "s/1", strings.HasPrefix(rawURL, "http://music.example.com/nav/rest/stream?")
	})
}

func TestStableTrack(t *testing.T) {
	setNavidromeOwner(t)
	saved := func(rawURL string, meta map[string]string) Track {
		return Track{Path: rawURL, Title: "Song", Stream: true, Realtime: true, ProviderMeta: meta}
	}
	navidromeMeta := map[string]string{"navidrome.id": "s/1"}
	navidrome := Track{Path: "navidrome:track:s%2F1", Title: "Song", Stream: true, ProviderMeta: navidromeMeta}
	same := func(track Track) [2]Track { return [2]Track{track, track} }

	tests := map[string][2]Track{ // the saved track and the result
		"Navidrome URL": {saved(savedNavidromeURL, navidromeMeta), navidrome},
		// A file that an old version or an M3U export wrote has no metadata.
		"Navidrome URL without metadata": {saved(savedNavidromeURL, nil), navidrome},
		"Navidrome URL with a cover": {
			func() Track {
				track := saved(savedNavidromeURL+"&format=raw", navidromeMeta)
				track.AlbumArtURL = "http://music.example.com/nav/rest/getCoverArt?c=cliamp&id=al-1&s=ab&t=cd&u=alice"
				return track
			}(),
			navidrome,
		},
		"Navidrome URI without metadata": {
			{Path: "navidrome:track:s%2F1", Title: "Song", ProviderMeta: map[string]string{"other.key": "x"}},
			{Path: "navidrome:track:s%2F1", Title: "Song", Stream: true, ProviderMeta: map[string]string{"other.key": "x", "navidrome.id": "s/1"}},
		},
		"Navidrome URI": same(navidrome),
		"Jellyfin URI without metadata": {
			{Path: "jellyfin:track:s1", Title: "Song"},
			{Path: "jellyfin:track:s1", Title: "Song", Stream: true, ProviderMeta: map[string]string{"jellyfin.id": "s1"}},
		},
		"Emby URI without metadata": {
			{Path: "emby:track:42", Title: "Song"},
			{Path: "emby:track:42", Title: "Song", Stream: true, ProviderMeta: map[string]string{"emby.id": "42"}},
		},
		"Spotify episode as a stream": {
			{Path: "spotify:episode:512o", Title: "Song", Stream: true},
			{Path: "spotify:episode:512o", Title: "Song"},
		},

		"stream of another server":     same(saved("http://other.example.com/rest/stream?c=cliamp&id=1&t=cd", navidromeMeta)),
		"stream of a Subsonic plugin":  same(saved(savedNavidromeURL, map[string]string{"plugin.id": "subsonic"})),
		"radio stream":                 same(saved("https://radio.example.com/stream?c=cliamp&id=1", nil)),
		"local file":                   same(Track{Path: "/music/rest/stream", Title: "Song"}),
		"Plex track":                   same(Track{Path: "plex:track:server:42", Title: "Song", Stream: true}),
		"Spotify track":                same(Track{Path: "spotify:track:4uLU", Title: "Song"}),
		"URI without an ID":            same(Track{Path: "navidrome:track:", Title: "Song"}),
		"URI with an incorrect escape": same(Track{Path: "navidrome:track:%zz", Title: "Song"}),
		"empty track":                  same(Track{}),
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			before := len(tt[0].ProviderMeta)
			if got := StableTrack(tt[0]); !reflect.DeepEqual(got, tt[1]) {
				t.Errorf("StableTrack = %+v, want %+v", got, tt[1])
			}
			if len(tt[0].ProviderMeta) != before {
				t.Error("StableTrack changed the metadata of its argument")
			}
			if got := StableTrack(tt[1]); !reflect.DeepEqual(got, tt[1]) {
				t.Errorf("a second StableTrack = %+v, want no change", got)
			}
		})
	}
}

func TestServerTrackID(t *testing.T) {
	for _, id := range []string{"4f1c", "a/b", "a:track:b", "100%", "ø 1"} {
		if got, ok := ServerTrackID("navidrome", ServerTrackURI("navidrome", id)); !ok || got != id {
			t.Errorf("ServerTrackID of the URI for %q = %q, %v", id, got, ok)
		}
	}
	for _, path := range []string{"", "navidrome:track:", "navidrome:track:%", "navidrome:4f1c", "plex:track:4f1c", savedNavidromeURL} {
		if got, ok := ServerTrackID("navidrome", path); ok {
			t.Errorf("ServerTrackID(%q) = %q, want none", path, got)
		}
	}
}

func TestIsProviderURI(t *testing.T) {
	tests := map[string]bool{
		"plugin://example/42":            true,
		"plugin+https://example/42":      true,
		"plex:track:server:42":           true,
		"navidrome:track:4f1c":           true,
		"jellyfin:track:4f1c":            true,
		"emby:track:42":                  true,
		"spotify:track:4uLU":             true,
		"spotify:episode:512o":           true,
		"yandex:track:42":                true,
		"qobuz://track/42":               true,
		"telegram:ch:1:-2:42":            true,
		"navidrome:track:":               false,
		"spotify:track:":                 false,
		"spotify:album:4uLU":             false,
		"qobuz://album/42":               false,
		"telegram: 01 Song.flac":         false,
		"telegram:@music 01:30.flac":     false,
		"plugin+example":                 false,
		"other:track:01 Song.flac":       false,
		"/music/plex:track:01 Song.flac": false,
		"https://example.com/a.mp3":      false,
		"":                               false,
	}
	for path, want := range tests {
		if got := IsProviderURI(path); got != want {
			t.Errorf("IsProviderURI(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestTrackFromPathServerURI(t *testing.T) {
	setNavidromeOwner(t)
	tests := map[string]Track{
		"navidrome:track:4f1c": {Path: "navidrome:track:4f1c", Title: "navidrome:track:4f1c", Stream: true, ProviderMeta: map[string]string{"navidrome.id": "4f1c"}},
		"plex:track:server:42": {Path: "plex:track:server:42", Title: "plex:track:server:42", Stream: true},
		"yandex:track:42":      {Path: "yandex:track:42", Title: "yandex:track:42", Stream: true},
		"spotify:track:4uLU":   {Path: "spotify:track:4uLU", Title: "spotify:track:4uLU"},
		savedNavidromeURL:      {Path: "navidrome:track:s%2F1", Title: "music.example.com", Stream: true, ProviderMeta: map[string]string{"navidrome.id": "s/1"}},
		// The URL of another server plays as it is.
		"http://other.example.com/rest/stream?id=1&t=cd": {Path: "http://other.example.com/rest/stream?id=1&t=cd", Title: "other.example.com", Stream: true},
	}
	for path, want := range tests {
		if got := TrackFromPath(path); !reflect.DeepEqual(got, want) {
			t.Errorf("TrackFromPath(%q) = %+v, want %+v", path, got, want)
		}
	}
}
