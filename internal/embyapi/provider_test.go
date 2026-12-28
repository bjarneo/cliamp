package embyapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// providerDialects runs a provider test once for each server dialect.
var providerDialects = []struct {
	name      string
	metaKey   string
	newClient func(baseURL, token, userID, user, password string) *Client
}{
	{"jellyfin", provider.MetaJellyfinID, NewJellyfinClient},
	{"emby", provider.MetaEmbyID, NewEmbyClient},
}

func TestProviderName(t *testing.T) {
	p := NewProvider(NewEmbyClient("https://emby.example.com", "tok", "user-1", "", ""), "Emby")
	if p.Name() != "Emby" {
		t.Fatalf("Name() = %q, want Emby", p.Name())
	}
}

func TestProviderPlaylists(t *testing.T) {
	for _, d := range providerDialects {
		t.Run(d.name, func(t *testing.T) {
			c := mock(d.newClient("https://media.example.com", "tok", "", "", ""), func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/Users/Me":
					return jsonResponse(`{"Id":"user-1","Name":"Nomad"}`), nil
				case "/Users/user-1/Views":
					return jsonResponse(`{"Items":[{"Id":"lib-1","Name":"Music","CollectionType":"music"}]}`), nil
				case "/Items":
					if req.URL.Query().Get("includeItemTypes") == "Playlist" {
						return jsonResponse(`{"Items":[
							{"Id":"mix-1","Name":"Porch","MediaType":"Audio","ChildCount":40},
							{"Id":"films","Name":"Films","MediaType":"Video","ChildCount":3},
							{"Id":"mix-2","Name":"Empty","MediaType":"Unknown"}]}`), nil
					}
					return jsonResponse(`{"Items":[{"Id":"album-1","Name":"Kind of Blue","AlbumArtist":"Miles Davis","ProductionYear":1959,"ChildCount":5}]}`), nil
				default:
					t.Fatalf("unexpected path %s", req.URL.Path)
					return nil, nil
				}
			})

			lists, err := NewProvider(c, d.name).Playlists()
			if err != nil {
				t.Fatalf("Playlists() error: %v", err)
			}
			want := []playlist.PlaylistInfo{
				{ID: FavoritesID, Name: "Favorites", Section: "Playlists"},
				{ID: "pl:mix-1", Name: "Porch", TrackCount: 40, Section: "Playlists"},
				{ID: "pl:mix-2", Name: "Empty", Section: "Playlists"},
				{ID: "album-1", Name: "Miles Davis — Kind of Blue (1959)", TrackCount: 5, Section: "Albums"},
			}
			if !slices.Equal(lists, want) {
				t.Fatalf("Playlists() = %+v, want %+v", lists, want)
			}
		})
	}
}

func TestProviderTracks(t *testing.T) {
	for _, d := range providerDialects {
		t.Run(d.name, func(t *testing.T) {
			c := mock(d.newClient("https://media.example.com", "tok", "user-1", "", ""), func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != "/Items" {
					t.Fatalf("unexpected path %s", req.URL.Path)
				}
				return jsonResponse(`{"Items":[{"Id":"track-1","Name":"So What","Album":"Kind of Blue","Artists":["Miles Davis"],"ProductionYear":1959,"IndexNumber":1,"RunTimeTicks":5650000000}]}`), nil
			})

			tracks, err := NewProvider(c, d.name).Tracks("album-1")
			if err != nil {
				t.Fatalf("Tracks() error: %v", err)
			}
			if len(tracks) != 1 {
				t.Fatalf("expected 1 track, got %d", len(tracks))
			}
			tr := tracks[0]
			if tr.Title != "So What" || tr.Artist != "Miles Davis" || tr.Album != "Kind of Blue" || tr.TrackNumber != 1 || !tr.Stream {
				t.Fatalf("track = %+v", tr)
			}
			if got := tr.Meta(d.metaKey); got != "track-1" {
				t.Fatalf("track meta %s = %q, want track-1", d.metaKey, got)
			}
		})
	}
}

// TestProviderWrapsErrors verifies that provider errors name the operation and
// keep the client error.
func TestProviderWrapsErrors(t *testing.T) {
	failure := errors.New("server unreachable")
	for _, d := range providerDialects {
		c := mock(d.newClient("https://media.example.com", "tok", "user-1", "", ""), func(*http.Request) (*http.Response, error) {
			return nil, failure
		})
		p := NewProvider(c, d.name)
		tests := []struct {
			op   string
			call func() error
		}{
			{"playlists", func() error { _, err := p.Playlists(); return err }},
			{"tracks", func() error { _, err := p.Tracks("album-1"); return err }},
			{"playlist tracks", func() error { _, err := p.Tracks("pl:mix-1"); return err }},
			{"artists", func() error { _, err := p.Artists(); return err }},
			{"artist albums", func() error { _, err := p.ArtistAlbums("artist-1"); return err }},
			{"album list", func() error { _, err := p.AlbumList(SortAlbumsByName, 0, 10); return err }},
			{"search", func() error { _, err := p.SearchTracks(t.Context(), "blue", 10); return err }},
		}
		for _, tt := range tests {
			t.Run(d.name+"/"+tt.op, func(t *testing.T) {
				err := tt.call()
				if !errors.Is(err, failure) || !strings.HasPrefix(err.Error(), tt.op+": "+d.name+": ") {
					t.Fatalf("error = %v, want prefix %q and the client error", err, tt.op+": "+d.name+": ")
				}
			})
		}
	}
}

func TestProviderCanReportPlayback(t *testing.T) {
	for _, d := range providerDialects {
		p := NewProvider(d.newClient("https://media.example.com", "tok", "user-1", "", ""), d.name)
		tests := []struct {
			name  string
			track playlist.Track
			want  bool
		}{
			{"own track", trackWithMeta(d.metaKey, "track-1"), true},
			{"navidrome track", trackWithMeta(provider.MetaNavidromeID, "nav-1"), false},
			{"no metadata", playlist.Track{}, false},
		}
		for _, tt := range tests {
			t.Run(d.name+"/"+tt.name, func(t *testing.T) {
				if got := p.CanReportPlayback(tt.track); got != tt.want {
					t.Fatalf("CanReportPlayback() = %v, want %v", got, tt.want)
				}
			})
		}
	}
}

// TestProviderRestoreTrack verifies that restoring a saved stream URL gives
// the path with no login and preserves track metadata.
func TestProviderRestoreTrack(t *testing.T) {
	tests := []struct {
		name  string
		track playlist.Track
		want  bool
	}{
		{
			name:  "current history URL",
			track: playlist.Track{Title: "Song", Path: "https://media.example.com/media/Items/track-1/Download?api_key=new-token"},
			want:  true,
		},
		{
			name:  "legacy history URL",
			track: playlist.Track{Title: "Song", Path: "https://media.example.com/media/Items/track-2/Download?api_key=old-token"},
			want:  true,
		},
		{
			name:  "other server",
			track: playlist.Track{Path: "https://other.example.com/Items/track-3/Download"},
		},
	}
	for _, d := range providerDialects {
		p := NewProvider(d.newClient("https://media.example.com/media", "new-token", "user-1", "", ""), d.name)
		for _, tt := range tests {
			t.Run(d.name+"/"+tt.name, func(t *testing.T) {
				got, ok := p.RestoreTrack(tt.track)
				if ok != tt.want {
					t.Fatalf("RestoreTrack() ok = %v, want %v", ok, tt.want)
				}
				if !ok {
					return
				}
				if got.Title != tt.track.Title || !got.Stream {
					t.Fatalf("restored track = %+v", got)
				}
				if got.Meta(d.metaKey) == "" {
					t.Fatalf("restored track is missing %s metadata", d.metaKey)
				}
				if want := d.name + ":track:" + got.Meta(d.metaKey); got.Path != want {
					t.Fatalf("restored path = %q, want %q", got.Path, want)
				}
			})
		}
	}
}

// A track path belongs to the server that it names, at any address.
func TestProviderRestoreTrackPath(t *testing.T) {
	for _, d := range providerDialects {
		p := NewProvider(d.newClient("https://media.example.com", "", "", "nomad", "secret"), d.name)
		for _, server := range []string{"jellyfin", "emby", "plex"} {
			saved := playlist.Track{Title: "Song", Path: server + ":track:track-1"}
			got, ok := p.RestoreTrack(saved)
			if ok != (server == d.name) {
				t.Errorf("%s: RestoreTrack(%q) ok = %v", d.name, saved.Path, ok)
			}
			if ok && (got.Path != saved.Path || got.Title != "Song" || !got.Stream || got.Meta(d.metaKey) != "track-1") {
				t.Errorf("%s: restored track = %+v", d.name, got)
			}
		}
	}
}

// TestProviderRestoreTrackDefersAuthenticationUntilSourceResolution verifies
// that restoring a saved stream URL performs no startup requests and defers
// password authentication until source resolution.
func TestProviderRestoreTrackDefersAuthenticationUntilSourceResolution(t *testing.T) {
	for _, d := range providerDialects {
		t.Run(d.name, func(t *testing.T) {
			c := mock(d.newClient("https://media.example.com", "", "", "user", "password"), func(req *http.Request) (*http.Response, error) {
				t.Fatalf("unexpected startup request: %s", req.URL)
				return nil, nil
			})
			p := NewProvider(c, d.name)
			oldURL := "https://media.example.com/Items/track-1/Download?api_key=old-token"
			got, ok := p.RestoreTrack(playlist.Track{Path: oldURL, Title: "Song"})
			if !ok {
				t.Fatal("RestoreTrack() did not recognize history URL")
			}
			trackPath := d.name + ":track:track-1"
			if got.Path != trackPath {
				t.Fatalf("RestoreTrack() path = %q, want %q", got.Path, trackPath)
			}
			mock(c, func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != "/Users/AuthenticateByName" {
					t.Fatalf("unexpected request: %s", req.URL)
				}
				return jsonResponse(`{"User":{"Id":"user-1"},"AccessToken":"new-token"}`), nil
			})
			source, err := p.ResolveSource(got.Path)
			if err != nil {
				t.Fatalf("ResolveSource() error: %v", err)
			}
			if want := "https://media.example.com/Items/track-1/Download?ApiKey=new-token&api_key=new-token"; source != want {
				t.Fatalf("ResolveSource() = %q, want %q", source, want)
			}
			if got.Path != trackPath || got.Title != "Song" || got.Meta(d.metaKey) != "track-1" || !got.Stream {
				t.Fatalf("source resolution changed the logical restored track: %+v", got)
			}
		})
	}
}

func TestProviderResolveSourcePropagatesAuthenticationFailure(t *testing.T) {
	authErr := errors.New("authentication unavailable")
	for _, d := range providerDialects {
		t.Run(d.name, func(t *testing.T) {
			c := mock(d.newClient("https://media.example.com", "", "", "user", "password"), func(*http.Request) (*http.Response, error) {
				return nil, authErr
			})
			got, err := NewProvider(c, d.name).ResolveSource("https://media.example.com/Items/track-1/Download?api_key=old-token")
			if !errors.Is(err, authErr) || got != "" {
				t.Fatalf("ResolveSource() = (%q, %v), want no source and authentication error", got, err)
			}
		})
	}
}

func trackWithMeta(key, value string) playlist.Track {
	return playlist.Track{ProviderMeta: map[string]string{key: value}}
}

// TestProviderCachesReturnCopies verifies that a caller that changes a
// returned slice does not change the provider cache.
func TestProviderCachesReturnCopies(t *testing.T) {
	c := mock(NewJellyfinClient("https://media.example.com", "tok", "user-1", "", ""), func(req *http.Request) (*http.Response, error) {
		switch {
		case req.URL.Path == "/Users/user-1/Views":
			return jsonResponse(`{"Items":[{"Id":"lib-1","Name":"Music","CollectionType":"music"}]}`), nil
		case req.URL.Query().Get("includeItemTypes") == "MusicAlbum":
			return jsonResponse(`{"Items":[{"Id":"album-1","Name":"Kind of Blue"}]}`), nil
		default:
			return jsonResponse(`{"Items":[{"Id":"track-1","Name":"So What"}]}`), nil
		}
	})
	p := NewProvider(c, "Jellyfin")
	tests := []struct {
		name string
		call func() (*string, error)
	}{
		{"playlists", func() (*string, error) {
			lists, err := p.Playlists()
			if err != nil {
				return nil, err
			}
			return &lists[0].Name, nil
		}},
		{"tracks", func() (*string, error) {
			tracks, err := p.Tracks("album-1")
			if err != nil {
				return nil, err
			}
			return &tracks[0].Title, nil
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Change the result of the fetch, then the result of a cache hit.
			// Each later call must still return the value of the first call.
			got, err := tt.call()
			if err != nil {
				t.Fatalf("first call error: %v", err)
			}
			want := *got
			for _, source := range []string{"fetched", "cached"} {
				*got = "changed"
				got, err = tt.call()
				if err != nil {
					t.Fatalf("call after a change to the %s slice: %v", source, err)
				}
				if *got != want {
					t.Fatalf("a change to the %s slice changed the cache: got %q, want %q", source, *got, want)
				}
			}
		})
	}
}

func TestSearchTracksThreadsContext(t *testing.T) {
	for _, d := range providerDialects {
		t.Run(d.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				select {
				case <-r.Context().Done():
				case <-time.After(5 * time.Second):
				}
			}))
			defer srv.Close()

			p := NewProvider(d.newClient(srv.URL, "tok", "user-1", "", ""), d.name)
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()

			_, err := p.SearchTracks(ctx, "jazz", 10)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("SearchTracks() error = %v, want context.DeadlineExceeded", err)
			}
		})
	}
}

// favoritesServer fakes a server whose favorite songs are the given IDs. It
// honors startIndex and limit and counts the favorites requests.
// The server behavior is assumed: /Items accepts filters=IsFavorite.
func favoritesServer(t *testing.T, ids []string, requests *int) roundTripFunc {
	t.Helper()
	return func(req *http.Request) (*http.Response, error) {
		q := req.URL.Query()
		if req.URL.Path != "/Items" || q.Get("filters") != "IsFavorite" {
			t.Fatalf("unexpected request %s", req.URL)
		}
		if q.Get("includeItemTypes") != "Audio" || q.Get("recursive") != "true" || q.Get("userId") != "user-1" {
			t.Fatalf("favorites query = %s", req.URL.RawQuery)
		}
		*requests++
		start, _ := strconv.Atoi(q.Get("startIndex"))
		limit, _ := strconv.Atoi(q.Get("limit"))
		var items []string
		for i := start; i < len(ids) && i < start+limit; i++ {
			items = append(items, fmt.Sprintf(`{"Id":%q,"Name":"Song %s","RunTimeTicks":1800000000}`, ids[i], ids[i]))
		}
		return jsonResponse(`{"Items":[` + strings.Join(items, ",") + `]}`), nil
	}
}

func TestProviderFavorites(t *testing.T) {
	// A full page needs one more request. 1 page of 500 songs needs 2 requests.
	for _, n := range []int{0, 3, trackPageSize, 2*trackPageSize + 100} {
		for _, d := range providerDialects {
			t.Run(fmt.Sprintf("%s/%d", d.name, n), func(t *testing.T) {
				ids := make([]string, n)
				for i := range ids {
					ids[i] = fmt.Sprintf("s%d", i)
				}
				var requests int
				c := mock(d.newClient("https://media.example.com", "tok", "user-1", "", ""), favoritesServer(t, ids, &requests))
				p := NewProvider(c, d.name)

				tracks, err := p.Tracks(FavoritesID)
				if err != nil {
					t.Fatalf("Tracks(favorites) error: %v", err)
				}
				if len(tracks) != n {
					t.Fatalf("got %d favorites, want %d", len(tracks), n)
				}
				if n > 0 {
					last := tracks[n-1]
					if last.Meta(d.metaKey) != ids[n-1] || !last.Stream || last.Path == "" {
						t.Fatalf("last track = %+v", last)
					}
				}
				wantRequests := n/trackPageSize + 1
				if requests != wantRequests {
					t.Fatalf("requests = %d, want %d", requests, wantRequests)
				}

				// A second call asks the server again. Nothing is cached.
				if _, err := p.Tracks(FavoritesID); err != nil {
					t.Fatalf("second Tracks(favorites) error: %v", err)
				}
				if requests != 2*wantRequests {
					t.Fatalf("requests after second call = %d, want %d", requests, 2*wantRequests)
				}
			})
		}
	}
}

// TestProviderFavoritesAfterRefresh checks that a new favorite shows after
// the user refreshes the pane.
func TestProviderFavoritesAfterRefresh(t *testing.T) {
	ids := []string{"a"}
	var requests int
	// Build the server again for each request, so it sees the new favorite.
	c := mock(NewJellyfinClient("https://media.example.com", "tok", "user-1", "", ""), func(req *http.Request) (*http.Response, error) {
		switch {
		case req.URL.Path == "/Users/user-1/Views":
			return jsonResponse(`{"Items":[{"Id":"lib-1","Name":"Music","CollectionType":"music"}]}`), nil
		case req.URL.Query().Get("includeItemTypes") == "MusicAlbum":
			return jsonResponse(`{"Items":[]}`), nil
		case req.URL.Query().Get("includeItemTypes") == "Playlist":
			return jsonResponse(`{"Items":[]}`), nil
		}
		return favoritesServer(t, ids, &requests)(req)
	})
	p := NewProvider(c, "Jellyfin")
	if _, err := p.Playlists(); err != nil {
		t.Fatalf("Playlists() error: %v", err)
	}
	if tracks, _ := p.Tracks(FavoritesID); len(tracks) != 1 {
		t.Fatalf("favorites = %d, want 1", len(tracks))
	}
	ids = append(ids, "b")
	p.Refresh()
	lists, err := p.Playlists()
	if err != nil || len(lists) == 0 || lists[0].ID != FavoritesID {
		t.Fatalf("Playlists() after refresh = %+v, %v", lists, err)
	}
	if tracks, _ := p.Tracks(FavoritesID); len(tracks) != 2 {
		t.Fatalf("favorites after refresh = %d, want 2", len(tracks))
	}
}

// A refresh can run while a request still waits for its answer. That answer is
// older than the refresh, so it must not come back from a cache.
func TestRefreshDropsAnOlderAnswer(t *testing.T) {
	loads := map[string]func(p *Provider) (int, error){
		"playlists": func(p *Provider) (int, error) {
			lists, err := p.Playlists()
			return len(lists) - 1, err // without the Favorites row
		},
		"album browser": func(p *Provider) (int, error) {
			albums, err := p.AlbumList(SortAlbumsByName, 0, 0)
			return len(albums), err
		},
		"album tracks": func(p *Provider) (int, error) {
			tracks, err := p.Tracks("album-1")
			return len(tracks), err
		},
	}
	for name, load := range loads {
		t.Run(name, func(t *testing.T) {
			var p *Provider
			requests := 0
			p = NewProvider(mock(NewJellyfinClient("https://media.example.com", "tok", "user-1", "", ""), func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/Users/user-1/Views" {
					return jsonResponse(`{"Items":[{"Id":"lib-1","Name":"Music","CollectionType":"music"}]}`), nil
				}
				if req.URL.Query().Get("includeItemTypes") == "Playlist" {
					return jsonResponse(`{"Items":[]}`), nil
				}
				if requests++; requests > 1 {
					return jsonResponse(`{"Items":[{"Id":"1","Name":"Old"},{"Id":"2","Name":"New"}]}`), nil
				}
				p.Refresh()
				return jsonResponse(`{"Items":[{"Id":"1","Name":"Old"}]}`), nil
			}), "Jellyfin")

			for i, want := range []int{1, 2, 2} {
				if got, err := load(p); err != nil || got != want {
					t.Fatalf("load %d = %d rows, %v, want %d", i+1, got, err, want)
				}
			}
			if requests != 2 {
				t.Errorf("requests = %d, want 2, the last load reads the cache", requests)
			}
		})
	}
}

// TestProviderFavoritesFailure checks that a failed favorites request returns
// an error and that the album rows still load.
func TestProviderFavoritesFailure(t *testing.T) {
	for _, d := range providerDialects {
		t.Run(d.name, func(t *testing.T) {
			c := mock(d.newClient("https://media.example.com", "tok", "user-1", "", ""), func(req *http.Request) (*http.Response, error) {
				switch {
				case req.URL.Path == "/Users/user-1/Views":
					return jsonResponse(`{"Items":[{"Id":"lib-1","Name":"Music","CollectionType":"music"}]}`), nil
				case req.URL.Query().Get("filters") == "IsFavorite":
					return &http.Response{StatusCode: http.StatusInternalServerError, Status: "500 Internal Server Error", Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
				case req.URL.Query().Get("includeItemTypes") == "MusicAlbum":
					return jsonResponse(`{"Items":[{"Id":"album-1","Name":"Kind of Blue"}]}`), nil
				case req.URL.Query().Get("includeItemTypes") == "Playlist":
					return jsonResponse(`{"Items":[]}`), nil
				}
				t.Fatalf("unexpected request %s", req.URL)
				return nil, nil
			})
			p := NewProvider(c, d.name)
			lists, err := p.Playlists()
			if err != nil || len(lists) != 2 || lists[0].ID != FavoritesID || lists[1].ID != "album-1" {
				t.Fatalf("Playlists() = %+v, %v", lists, err)
			}
			if _, err := p.Tracks(FavoritesID); err == nil || !strings.Contains(err.Error(), "favorites") {
				t.Fatalf("Tracks(favorites) error = %v, want a favorites error", err)
			}
		})
	}
}

// TestFavoritesRejectsIgnoredStartIndex checks that a server that ignores
// startIndex ends the loop with an error and not with a repeated list.
func TestFavoritesRejectsIgnoredStartIndex(t *testing.T) {
	page := make([]string, trackPageSize)
	for i := range page {
		page[i] = fmt.Sprintf(`{"Id":"s%d","Name":"x"}`, i)
	}
	body := `{"Items":[` + strings.Join(page, ",") + `]}`
	c := mock(NewJellyfinClient("https://media.example.com", "tok", "user-1", "", ""), func(*http.Request) (*http.Response, error) {
		return jsonResponse(body), nil
	})
	if _, err := c.Favorites(); err == nil || !strings.Contains(err.Error(), "ignored startIndex") {
		t.Fatalf("Favorites() error = %v, want ignored startIndex", err)
	}
}

// playlistServer fakes a server with one playlist that holds the given item
// IDs. It honors startIndex and limit. IDs that start with "video" are films.
// The page is cut before the IDs that start with "hidden" are dropped, as
// Jellyfin before 10.10.2 does. The total counts the hidden items too. The
// PlaylistItemId is the ID of the song, as in Jellyfin 10.10.2 and later.
func playlistServer(t *testing.T, ids *[]string, sendTotal bool, requests *int) roundTripFunc {
	t.Helper()
	return func(req *http.Request) (*http.Response, error) {
		q := req.URL.Query()
		if req.URL.Path != "/Playlists/mix-1/Items" || q.Get("userId") != "user-1" {
			t.Fatalf("unexpected request %s", req.URL)
		}
		*requests++
		start, _ := strconv.Atoi(q.Get("startIndex"))
		limit, _ := strconv.Atoi(q.Get("limit"))
		var items []string
		for i := start; i < len(*ids) && i < start+limit; i++ {
			id, kind := (*ids)[i], "Audio"
			if strings.HasPrefix(id, "hidden") {
				continue
			}
			if strings.HasPrefix(id, "video") {
				kind = "Movie"
			}
			items = append(items, fmt.Sprintf(`{"Id":%q,"Name":"x","Type":%q,"PlaylistItemId":%q}`, id, kind, id))
		}
		total := 0
		if sendTotal {
			total = len(*ids)
		}
		return jsonResponse(fmt.Sprintf(`{"Items":[%s],"TotalRecordCount":%d}`, strings.Join(items, ","), total)), nil
	}
}

func TestProviderPlaylistTracks(t *testing.T) {
	songs := func(n int) []string {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = fmt.Sprintf("s%d", i)
		}
		return ids
	}
	// The same song starts both pages.
	repeated := songs(trackPageSize + 2)
	repeated[trackPageSize] = "s0"
	// The first page is short, because the user cannot see one of its songs.
	hidden := songs(2*trackPageSize + 2)
	hidden[3] = "hidden-1"
	visible := slices.Delete(slices.Clone(hidden), 3, 4)
	// Both pages hold the same songs.
	doubled := append(songs(trackPageSize), songs(trackPageSize)...)

	tests := []struct {
		name         string
		ids, want    []string
		sendTotal    bool
		wantRequests int
	}{
		{"empty", nil, nil, true, 1},
		{"server order with a repeated song", []string{"b", "a", "b"}, []string{"b", "a", "b"}, true, 1},
		{"films are left out", []string{"b", "video-1", "a"}, []string{"b", "a"}, true, 1},
		{"1 full page", songs(trackPageSize), songs(trackPageSize), true, 1},
		{"1 full page without a total", songs(trackPageSize), songs(trackPageSize), false, 2},
		{"the same song starts 2 pages", repeated, repeated, true, 2},
		{"the same song starts 2 pages without a total", repeated, repeated, false, 2},
		{"a short page before the last page", hidden, visible, true, 3},
		{"2 equal pages", doubled, doubled, true, 2},
	}
	for _, d := range providerDialects {
		for _, tt := range tests {
			t.Run(d.name+"/"+tt.name, func(t *testing.T) {
				var requests int
				c := mock(d.newClient("https://media.example.com", "tok", "user-1", "", ""), playlistServer(t, &tt.ids, tt.sendTotal, &requests))
				tracks, err := NewProvider(c, d.name).Tracks("pl:mix-1")
				if err != nil {
					t.Fatalf("Tracks() error: %v", err)
				}
				var got []string
				for _, tr := range tracks {
					got = append(got, tr.Meta(d.metaKey))
				}
				if !slices.Equal(got, tt.want) {
					t.Fatalf("got %d tracks %v, want %d tracks", len(got), got, len(tt.want))
				}
				if requests != tt.wantRequests {
					t.Fatalf("requests = %d, want %d", requests, tt.wantRequests)
				}
			})
		}
	}
}

// Another program can change a playlist, so each load asks the server.
func TestProviderPlaylistTracksAreNotCached(t *testing.T) {
	ids := []string{"a"}
	var requests int
	p := NewProvider(mock(NewJellyfinClient("https://media.example.com", "tok", "user-1", "", ""), playlistServer(t, &ids, true, &requests)), "Jellyfin")
	for want := 1; want <= 2; want++ {
		tracks, err := p.Tracks("pl:mix-1")
		if err != nil || len(tracks) != want {
			t.Fatalf("Tracks() = %d tracks, %v, want %d", len(tracks), err, want)
		}
		ids = append(ids, "b")
	}
}

func TestPlaylistTracksRejects(t *testing.T) {
	item := `{"Id":"s","Name":"x","Type":"Audio"}`
	fullPage := `{"Items":[` + strings.Repeat(item+",", trackPageSize-1) + item + `]}`
	tests := []struct {
		name, id, want string
		wantRequests   int
	}{
		{"a server that ignores startIndex", "mix-1", "ignored startIndex", 2},
		{"an ID that changes the request path", "../Users", "invalid playlist ID", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests int
			c := mock(NewJellyfinClient("https://media.example.com", "tok", "user-1", "", ""), func(*http.Request) (*http.Response, error) {
				requests++
				return jsonResponse(fullPage), nil
			})
			if _, err := c.PlaylistTracks(tt.id); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("PlaylistTracks() error = %v, want %q", err, tt.want)
			}
			if requests != tt.wantRequests {
				t.Fatalf("requests = %d, want %d", requests, tt.wantRequests)
			}
		})
	}
}

// A failed playlists request must not hide the albums, and the next load must
// ask for the playlists again.
func TestProviderPlaylistsFailureKeepsAlbums(t *testing.T) {
	fail := true
	p := NewProvider(mock(NewJellyfinClient("https://media.example.com", "tok", "user-1", "", ""), func(req *http.Request) (*http.Response, error) {
		switch {
		case req.URL.Path == "/Users/user-1/Views":
			return jsonResponse(`{"Items":[{"Id":"lib-1","Name":"Music","CollectionType":"music"}]}`), nil
		case req.URL.Query().Get("includeItemTypes") == "MusicAlbum":
			return jsonResponse(`{"Items":[{"Id":"album-1","Name":"Kind of Blue"}]}`), nil
		case fail:
			return nil, errors.New("server unreachable")
		}
		return jsonResponse(`{"Items":[{"Id":"mix-1","Name":"Porch"}]}`), nil
	}), "Jellyfin")

	if lists, err := p.Playlists(); err == nil || len(lists) != 2 || lists[1].ID != "album-1" {
		t.Fatalf("Playlists() = %+v, %v, want the album and an error", lists, err)
	}
	fail = false
	if lists, err := p.Playlists(); err != nil || len(lists) != 3 || lists[1].ID != "pl:mix-1" {
		t.Fatalf("Playlists() after recovery = %+v, %v", lists, err)
	}
}

// The album catalog and the server playlists are independent requests, so the
// pane does not wait for one round trip before starting the other.
func TestProviderPlaylistsRequestsRunTogether(t *testing.T) {
	for _, d := range providerDialects {
		t.Run(d.name, func(t *testing.T) {
			var albumOnce, playlistOnce sync.Once
			albumStarted, playlistStarted := make(chan struct{}), make(chan struct{})
			wait := func(started <-chan struct{}, other <-chan struct{}, what string) error {
				select {
				case <-other:
					return nil
				case <-time.After(2 * time.Second):
					return errors.New(what + " did not start with the other request")
				}
			}
			c := mock(d.newClient("https://media.example.com", "tok", "user-1", "", ""), func(req *http.Request) (*http.Response, error) {
				switch {
				case req.URL.Path == "/Users/user-1/Views":
					albumOnce.Do(func() { close(albumStarted) })
					if err := wait(albumStarted, playlistStarted, "playlist"); err != nil {
						return nil, err
					}
					return jsonResponse(`{"Items":[{"Id":"lib-1","Name":"Music","CollectionType":"music"}]}`), nil
				case req.URL.Path == "/Items" && req.URL.Query().Get("includeItemTypes") == "Playlist":
					playlistOnce.Do(func() { close(playlistStarted) })
					if err := wait(playlistStarted, albumStarted, "album"); err != nil {
						return nil, err
					}
					return jsonResponse(`{"Items":[]}`), nil
				case req.URL.Path == "/Items":
					return jsonResponse(`{"Items":[]}`), nil
				}
				return nil, fmt.Errorf("unexpected path %s", req.URL.Path)
			})
			lists, err := NewProvider(c, d.name).Playlists()
			if err != nil {
				t.Fatalf("Playlists() error: %v", err)
			}
			if len(lists) != 1 || lists[0].ID != FavoritesID {
				t.Fatalf("Playlists() = %+v, want only Favorites", lists)
			}
		})
	}
}
