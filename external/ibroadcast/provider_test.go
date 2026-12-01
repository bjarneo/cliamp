package ibroadcast

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

func titles(tracks []playlist.Track) []string {
	out := make([]string, len(tracks))
	for i, t := range tracks {
		out[i] = t.Title
	}
	return out
}

func TestNewFromConfig(t *testing.T) {
	if p := NewFromConfig(config.IBroadcastConfig{}); p != nil {
		t.Error("NewFromConfig without client_id returned a provider")
	}
	if p := NewFromConfig(config.IBroadcastConfig{ClientID: " id "}); p == nil || p.clientID != "id" || p.bitrate != bitrate128 {
		t.Errorf("NewFromConfig = %+v", p)
	}
}

func TestNormalizeBitrate(t *testing.T) {
	tests := []struct {
		in, want string
		ok       bool
	}{
		{"", bitrate128, true},
		{"128", bitrate128, true},
		{" ORIG ", bitrateOrig, true},
		{"original", bitrateOrig, true},
		{"96", "96", true},
		{"192", "192", true},
		{"256", "256", true},
		{" 320 ", "320", true},
		{"160", bitrate128, false},
		{"320k", bitrate128, false},
	}
	for _, tt := range tests {
		if got, ok := normalizeBitrate(tt.in); got != tt.want || ok != tt.ok {
			t.Errorf("normalizeBitrate(%q) = %q, %v; want %q, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestNeedsAuthWithoutStoredCredentials(t *testing.T) {
	f := newFakeServer(t)
	p := testProvider(t, f, config.IBroadcastConfig{})
	if _, err := p.Playlists(); !errors.Is(err, playlist.ErrNeedsAuth) {
		t.Fatalf("Playlists err = %v, want ErrNeedsAuth", err)
	}
}

func TestPlaylists(t *testing.T) {
	f := newFakeServer(t)
	p := signedInProvider(t, f, config.IBroadcastConfig{})
	lists, err := p.Playlists()
	if err != nil {
		t.Fatalf("Playlists: %v", err)
	}
	want := []playlist.PlaylistInfo{
		{ID: recentID, Name: "Recently Added", TrackCount: 3, Section: "Library"},
		{ID: "playlist:329378", Name: "Starter Songs", TrackCount: 2, DurationSecs: 305, Section: "Playlists"},
		{ID: "tag:455976", Name: "Test Tag", TrackCount: 1, DurationSecs: 200, Section: "Tags"},
	}
	if !slices.Equal(lists, want) {
		t.Errorf("Playlists =\n%+v\nwant\n%+v", lists, want)
	}
	for _, l := range lists {
		if !p.CanRefreshPlaylist(l.ID) {
			t.Errorf("CanRefreshPlaylist(%q) = false", l.ID)
		}
	}
	if p.CanRefreshPlaylist(browseAlbumsID) {
		t.Error("a browse entry is refreshable")
	}
}

func TestTracks(t *testing.T) {
	f := newFakeServer(t)
	p := signedInProvider(t, f, config.IBroadcastConfig{})
	tests := []struct {
		id      string
		want    []string
		wantErr bool
	}{
		{id: recentID, want: []string{"Second", "Pop Up", "Feature"}},
		// Playlist order stays; the unknown track 999 is skipped.
		{id: "playlist:329378", want: []string{"Second", "Pop Up"}},
		{id: "tag:455976", want: []string{"Second"}},
		{id: "playlist:1", wantErr: true},
		{id: "tag:x", wantErr: true},
		{id: "nope", wantErr: true},
	}
	for _, tt := range tests {
		got, err := p.Tracks(tt.id)
		if (err != nil) != tt.wantErr {
			t.Errorf("Tracks(%q) err = %v, wantErr %v", tt.id, err, tt.wantErr)
			continue
		}
		if !slices.Equal(titles(got), tt.want) {
			t.Errorf("Tracks(%q) = %v, want %v", tt.id, titles(got), tt.want)
		}
	}

	tracks, _ := p.Tracks("playlist:329378")
	want := playlist.Track{
		Path: TrackURIPrefix + "211504300", Title: "Pop Up", Artist: "Zoe.LeelA", Album: "Digital Guilt",
		Genre: "Pop", Year: 2013, TrackNumber: 1, DurationSecs: 105, Stream: true,
	}
	got := tracks[1]
	if got.ProviderMeta[provider.MetaIBroadcastID] != "211504300" {
		t.Errorf("ProviderMeta = %v", got.ProviderMeta)
	}
	got.ProviderMeta = nil
	if got.Path != want.Path || got.Title != want.Title || got.Artist != want.Artist || got.Album != want.Album ||
		got.Genre != want.Genre || got.Year != want.Year || got.TrackNumber != want.TrackNumber ||
		got.DurationSecs != want.DurationSecs || got.Stream != want.Stream {
		t.Errorf("track = %+v\nwant  %+v", got, want)
	}

	// The library downloads once and Refresh drops it.
	if f.libraryHits != 1 {
		t.Errorf("library downloads = %d, want 1", f.libraryHits)
	}
	p.Refresh()
	if _, err := p.Tracks(recentID); err != nil || f.libraryHits != 2 {
		t.Errorf("after Refresh: err %v, library downloads %d, want 2", err, f.libraryHits)
	}
}

func TestSearchTracks(t *testing.T) {
	f := newFakeServer(t)
	p := signedInProvider(t, f, config.IBroadcastConfig{})
	tests := []struct {
		query string
		limit int
		want  []string
	}{
		{query: "pop", want: []string{"Pop Up", "Second"}},
		{query: "  GUILT second ", want: []string{"Second"}},
		{query: "guest rock", want: []string{"Feature"}},
		{query: "deleted", want: []string{}},
		{query: "pop", limit: 1, want: []string{"Pop Up"}},
		{query: "   ", want: []string{}},
	}
	for _, tt := range tests {
		got, err := p.SearchTracks(context.Background(), tt.query, tt.limit)
		if err != nil {
			t.Fatalf("SearchTracks(%q): %v", tt.query, err)
		}
		if !slices.Equal(titles(got), tt.want) {
			t.Errorf("SearchTracks(%q, %d) = %v, want %v", tt.query, tt.limit, titles(got), tt.want)
		}
	}
}

func TestBrowse(t *testing.T) {
	f := newFakeServer(t)
	p := signedInProvider(t, f, config.IBroadcastConfig{})

	artists, err := p.Artists()
	if err != nil {
		t.Fatalf("Artists: %v", err)
	}
	wantArtists := []provider.ArtistInfo{
		{ID: "22917503", Name: "Guest", AlbumCount: 1},
		{ID: "22917502", Name: "Zoe.LeelA", AlbumCount: 1},
	}
	if !slices.Equal(artists, wantArtists) {
		t.Errorf("Artists = %+v, want %+v", artists, wantArtists)
	}

	albums, err := p.ArtistAlbums("22917502")
	if err != nil || len(albums) != 1 || albums[0].Name != "Digital Guilt" || albums[0].TrackCount != 2 || albums[0].Artist != "Zoe.LeelA" {
		t.Errorf("ArtistAlbums = %+v, %v", albums, err)
	}

	for _, tt := range []struct {
		sort string
		want []string
	}{
		{"alphabeticalByArtist", []string{"Collab (Disc 2)", "Digital Guilt"}},
		{"alphabeticalByName", []string{"Collab (Disc 2)", "Digital Guilt"}},
		{"newest", []string{"Digital Guilt", "Collab (Disc 2)"}},
		{"byYear", []string{"Collab (Disc 2)", "Digital Guilt"}},
	} {
		got, err := p.AlbumList(tt.sort, 0, 10)
		if err != nil {
			t.Fatalf("AlbumList(%q): %v", tt.sort, err)
		}
		var names []string
		for _, a := range got {
			names = append(names, a.Name)
		}
		if !slices.Equal(names, tt.want) {
			t.Errorf("AlbumList(%q) = %v, want %v", tt.sort, names, tt.want)
		}
	}
	if page, _ := p.AlbumList("alphabeticalByName", 1, 1); len(page) != 1 || page[0].Name != "Digital Guilt" {
		t.Errorf("AlbumList page 2 = %+v", page)
	}
	if page, _ := p.AlbumList("alphabeticalByName", 5, 1); len(page) != 0 {
		t.Errorf("AlbumList past the end = %+v", page)
	}

	tracks, err := p.AlbumTracks("78903103")
	if err != nil || !slices.Equal(titles(tracks), []string{"Pop Up", "Second"}) {
		t.Errorf("AlbumTracks = %v, %v", titles(tracks), err)
	}
	if _, err := p.AlbumTracks("1"); err == nil {
		t.Error("AlbumTracks of an unknown album did not fail")
	}

	if a, ok := p.ArtistForTrack(tracks[0]); !ok || a.ID != "22917502" || a.Name != "Zoe.LeelA" {
		t.Errorf("ArtistForTrack = %+v, %v", a, ok)
	}
	if _, ok := p.ArtistForTrack(playlist.Track{Path: "/music/a.mp3"}); ok {
		t.Error("ArtistForTrack answered for a local track")
	}
}

// TestArtworkDuringRefresh checks that ArtworkFor, which runs on the UI
// goroutine, answers while a token refresh is in flight.
func TestArtworkDuringRefresh(t *testing.T) {
	f := newFakeServer(t)
	p := signedInProvider(t, f, config.IBroadcastConfig{})
	if _, err := p.Playlists(); err != nil {
		t.Fatal(err)
	}
	c, _ := p.ensureClient()
	c.mu.Lock()
	c.expiresAt = time.Now().Add(-time.Minute)
	c.mu.Unlock()
	f.mu.Lock()
	f.refreshStarted = make(chan struct{})
	f.refreshRelease = make(chan struct{})
	started, release := f.refreshStarted, f.refreshRelease
	f.mu.Unlock()

	refreshed := make(chan error, 1)
	go func() {
		_, err := c.token(context.Background())
		refreshed <- err
	}()
	<-started

	answered := make(chan bool, 1)
	go func() {
		_, ok := p.ArtworkFor(playlist.Track{Path: TrackURIPrefix + "211504300"})
		answered <- ok
	}()
	timedOut := false
	select {
	case ok := <-answered:
		if !ok {
			t.Error("ArtworkFor found no artwork during the refresh")
		}
	case <-time.After(2 * time.Second):
		t.Error("ArtworkFor waited for the token refresh")
		timedOut = true
	}
	close(release)
	if err := <-refreshed; err != nil {
		t.Fatalf("token refresh: %v", err)
	}
	if timedOut {
		<-answered // let the blocked call finish before the server closes
	}
}

func TestArtworkFor(t *testing.T) {
	f := newFakeServer(t)
	p := signedInProvider(t, f, config.IBroadcastConfig{})
	track := playlist.Track{Path: TrackURIPrefix + "211504300"}
	if _, ok := p.ArtworkFor(track); ok {
		t.Error("ArtworkFor answered before the library loaded")
	}
	if _, err := p.Playlists(); err != nil {
		t.Fatal(err)
	}
	if u, ok := p.ArtworkFor(track); !ok || u != "https://art.example.test/artwork/160155-300" {
		t.Errorf("ArtworkFor = %q, %v", u, ok)
	}
	if _, ok := p.ArtworkFor(playlist.Track{Path: TrackURIPrefix + "211504301"}); ok {
		t.Error("ArtworkFor answered for a track without artwork")
	}
}

func TestResolveSource(t *testing.T) {
	for _, tt := range []struct {
		bitrate, wantPath string
	}{
		{"", "/128/74c/fdd/10026629"},
		{"orig", "/orig/74c/fdd/10026629"},
		{"320", "/320/74c/fdd/10026629"},
	} {
		t.Run("bitrate "+tt.bitrate, func(t *testing.T) {
			f := newFakeServer(t)
			p := signedInProvider(t, f, config.IBroadcastConfig{Bitrate: tt.bitrate})
			raw, err := p.ResolveSource(TrackURIPrefix + "211504300")
			if err != nil {
				t.Fatalf("ResolveSource: %v", err)
			}
			u, err := url.Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			if u.Scheme != "https" || u.Host != "stream.example.test" || u.Path != tt.wantPath {
				t.Errorf("stream URL = %s", raw)
			}
			q := u.Query()
			for key, want := range map[string]string{
				"Signature": "access-1", "file_id": "211504300", "user_id": "8675309", "platform": "cliamp",
			} {
				if got := q.Get(key); got != want {
					t.Errorf("%s = %q, want %q", key, got, want)
				}
			}
			if q.Get("version") == "" {
				t.Errorf("stream URL lacks version: %s", raw)
			}
			// Expires is in Unix milliseconds, as iBroadcast's streaming
			// reference shows.
			exp, err := strconv.ParseInt(q.Get("Expires"), 10, 64)
			if now := time.Now().UnixMilli(); err != nil || exp < now-60_000 || exp > now+60_000 {
				t.Errorf("Expires = %q, want Unix milliseconds near %d", q.Get("Expires"), now)
			}
		})
	}

	f := newFakeServer(t)
	p := signedInProvider(t, f, config.IBroadcastConfig{})
	for _, uri := range []string{"ibroadcast://track/", "ibroadcast://track/x", "tidal://track/211504300", TrackURIPrefix + "5"} {
		if _, err := p.ResolveSource(uri); err == nil {
			t.Errorf("ResolveSource(%q) did not fail", uri)
		}
	}
}

func TestStaleTokenRefreshes(t *testing.T) {
	f := newFakeServer(t)
	p := signedInProvider(t, f, config.IBroadcastConfig{})
	f.mu.Lock()
	f.staleTokens["access-1"] = true
	f.mu.Unlock()

	if _, err := p.Playlists(); err != nil {
		t.Fatalf("Playlists with a stale token: %v", err)
	}
	if !slices.Contains(f.grants, "refresh_token") {
		t.Errorf("grants = %v, want a refresh", f.grants)
	}
	creds, err := credsFile.Load()
	if err != nil || creds.AccessToken != "access-2" || creds.RefreshToken != "refresh-2" {
		t.Errorf("stored credentials after refresh = %+v, %v", creds, err)
	}
}

// TestBareUnauthorizedRefreshes checks that a 401 without a JSON body, as a
// proxy might send, still refreshes the token.
func TestBareUnauthorizedRefreshes(t *testing.T) {
	f := newFakeServer(t)
	p := signedInProvider(t, f, config.IBroadcastConfig{})
	f.mu.Lock()
	f.staleTokens["access-1"] = true
	f.bareUnauthorized = true
	f.mu.Unlock()

	if _, err := p.Playlists(); err != nil {
		t.Fatalf("Playlists after a bare 401: %v", err)
	}
	if !slices.Contains(f.grants, "refresh_token") {
		t.Errorf("grants = %v, want a refresh", f.grants)
	}
}

// TestColdStartRefreshesOnce starts several calls at once with an expired
// stored token. Only one may sign in from the stored credentials, so the
// stored refresh token is spent once.
func TestColdStartRefreshesOnce(t *testing.T) {
	f := newFakeServer(t)
	signedInProvider(t, f, config.IBroadcastConfig{}) // sets CLIAMP_CONFIG_DIR and stores tokens
	creds, err := credsFile.Load()
	if err != nil {
		t.Fatal(err)
	}
	creds.ExpiresAt = time.Now().Add(-time.Hour)
	if err := credsFile.Save(creds); err != nil {
		t.Fatal(err)
	}

	p := newProvider(config.IBroadcastConfig{ClientID: "app-id"}, f.endpoints())
	const calls = 8
	clients := make(chan *client, calls)
	var wg sync.WaitGroup
	for range calls {
		wg.Go(func() {
			c, err := p.ensureClient()
			if err != nil {
				t.Errorf("ensureClient: %v", err)
			}
			clients <- c
		})
	}
	wg.Wait()
	close(clients)

	first := <-clients
	for c := range clients {
		if c != first {
			t.Fatal("concurrent cold starts returned different clients")
		}
	}
	f.mu.Lock()
	refreshes := 0
	for _, g := range f.grants {
		if g == "refresh_token" {
			refreshes++
		}
	}
	f.mu.Unlock()
	if refreshes != 1 {
		t.Errorf("refresh grants = %d, want 1", refreshes)
	}
}

// TestRefreshDuringLoadIsNotLost runs Refresh while the library downloads.
// The download still answers its caller, but it is not cached, so the next
// call downloads again.
func TestRefreshDuringLoadIsNotLost(t *testing.T) {
	f := newFakeServer(t)
	p := signedInProvider(t, f, config.IBroadcastConfig{})
	f.mu.Lock()
	f.libraryStarted = make(chan struct{})
	f.libraryRelease = make(chan struct{})
	started, release := f.libraryStarted, f.libraryRelease
	f.mu.Unlock()

	done := make(chan error, 1)
	go func() {
		_, err := p.library()
		done <- err
	}()
	<-started
	p.Refresh()
	f.mu.Lock()
	f.libraryStarted = nil
	f.mu.Unlock()
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("library: %v", err)
	}

	if p.loadedLibrary() != nil {
		t.Error("a download that spanned Refresh was cached")
	}
	if _, err := p.library(); err != nil {
		t.Fatalf("library after Refresh: %v", err)
	}
	f.mu.Lock()
	hits := f.libraryHits
	f.mu.Unlock()
	if hits != 2 {
		t.Errorf("library downloads = %d, want 2", hits)
	}
}

func TestExpiredTokenRefreshesBeforeUse(t *testing.T) {
	f := newFakeServer(t)
	p := signedInProvider(t, f, config.IBroadcastConfig{})
	c, _ := p.ensureClient()
	c.mu.Lock()
	c.expiresAt = time.Now().Add(30 * time.Second) // inside tokenSkew
	c.mu.Unlock()

	raw, err := p.ResolveSource(TrackURIPrefix + "211504300")
	if err != nil {
		t.Fatalf("ResolveSource: %v", err)
	}
	u, _ := url.Parse(raw)
	if got := u.Query().Get("Signature"); got != "access-2" {
		t.Errorf("Signature = %q, want the refreshed token", got)
	}
}

func TestRevokedRefreshNeedsAuth(t *testing.T) {
	f := newFakeServer(t)
	p := signedInProvider(t, f, config.IBroadcastConfig{})
	c, _ := p.ensureClient()
	c.mu.Lock()
	c.refreshToken = "revoked"
	c.mu.Unlock()
	f.mu.Lock()
	f.staleTokens["access-1"] = true
	f.mu.Unlock()

	if _, err := p.Playlists(); !errors.Is(err, playlist.ErrNeedsAuth) {
		t.Fatalf("Playlists err = %v, want ErrNeedsAuth", err)
	}
	p.mu.Lock()
	dropped := p.client == nil
	p.mu.Unlock()
	if !dropped {
		t.Error("the revoked client was kept")
	}
}

func TestSilentSignInFromStoredCredentials(t *testing.T) {
	f := newFakeServer(t)
	signedInProvider(t, f, config.IBroadcastConfig{}) // sets CLIAMP_CONFIG_DIR and stores tokens

	again := newProvider(config.IBroadcastConfig{ClientID: "app-id"}, f.endpoints())
	if _, err := again.Playlists(); err != nil {
		t.Fatalf("Playlists from stored credentials: %v", err)
	}
	if got := f.modes[len(f.modes)-2:]; !slices.Equal(got, []string{"status", "library"}) {
		t.Errorf("modes = %v, want a status check before the library", f.modes)
	}

	other := newProvider(config.IBroadcastConfig{ClientID: "another-app"}, f.endpoints())
	if _, err := other.Playlists(); !errors.Is(err, playlist.ErrNeedsAuth) {
		t.Errorf("Playlists with another client_id err = %v, want ErrNeedsAuth", err)
	}
}
