package radio

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
)

func newRefreshProvider(t *testing.T, stations ...CatalogStation) (*Provider, *Favorites) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	favorites := &Favorites{byURL: make(map[string]struct{}), path: filepath.Join(t.TempDir(), favoritesFile)}
	for _, station := range stations {
		if added, err := favorites.Toggle(station); err != nil || !added {
			t.Fatalf("Toggle(%s) = %v, %v", station.Name, added, err)
		}
	}
	return New(Options{Favorites: favorites, Country: CountryDeclined}), favorites
}

func TestRefreshStationUsesTheDirectoryUUID(t *testing.T) {
	old := CatalogStation{
		StationUUID: "uuid-1",
		Name:        "Power FM",
		URL:         "https://old.example/live",
		Homepage:    "https://power.example/",
	}
	p, favorites := newRefreshProvider(t, old)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/stations/byuuid/uuid-1" {
			t.Errorf("path = %q, want byuuid", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"stationuuid":"uuid-1","name":"Power FM","url_resolved":"https://new.example/live","homepage":"https://power.example/","codec":"AAC"}]`))
	}))
	defer srv.Close()
	installCatalogClient(t, srv.URL)

	next, ok := p.RefreshStation(stationTrack(old))
	if !ok {
		t.Fatal("RefreshStation reported no change")
	}
	if next.Path != "https://new.example/live" {
		t.Fatalf("track path = %q, want the directory URL", next.Path)
	}
	if got := favorites.Stations(); len(got) != 1 || got[0].URL != "https://new.example/live" || got[0].StationUUID != "uuid-1" {
		t.Fatalf("favorite = %+v, want the moved station", got)
	}

	// The old f:<URL> ID stays playable until the provider list reloads.
	tracks, err := p.Tracks("f:" + old.URL)
	if err != nil || len(tracks) != 1 || tracks[0].Path != "https://new.example/live" {
		t.Fatalf("old favorite ID = %+v, %v", tracks, err)
	}
}

func TestRefreshStationFallsBackToNameAndHomepage(t *testing.T) {
	old := CatalogStation{
		Name:     "Power FM",
		URL:      "https://old.example/live",
		Homepage: "https://power.example/",
	}
	p, favorites := newRefreshProvider(t, old)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/stations/search" {
			t.Errorf("path = %q, want search", r.URL.Path)
		}
		if got := r.URL.Query().Get("hidebroken"); got != "false" {
			t.Errorf("hidebroken = %q, want false", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"stationuuid":"uuid-1","name":"Power FM","url_resolved":"https://new.example/live","homepage":"https://power.example/"}]`))
	}))
	defer srv.Close()
	installCatalogClient(t, srv.URL)

	next, ok := p.RefreshStation(stationTrack(old))
	if !ok || next.Path != "https://new.example/live" {
		t.Fatalf("RefreshStation = %q, %v; want the moved station", next.Path, ok)
	}
	got := favorites.Stations()
	if len(got) != 1 || got[0].StationUUID != "uuid-1" {
		t.Fatalf("favorite = %+v, want the UUID attached", got)
	}
}

func TestRefreshStationKeepsAnUnchangedURL(t *testing.T) {
	old := CatalogStation{
		StationUUID: "uuid-1",
		Name:        "Power FM",
		URL:         "https://same.example/live",
		Homepage:    "https://power.example/",
	}
	p, _ := newRefreshProvider(t, old)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"stationuuid":"uuid-1","name":"Power FM","url_resolved":"https://same.example/live","homepage":"https://power.example/"}]`))
	}))
	defer srv.Close()
	installCatalogClient(t, srv.URL)

	if next, ok := p.RefreshStation(stationTrack(old)); ok {
		t.Fatalf("RefreshStation = %q, true; want no change", next.Path)
	}
}

// The directory can drop a station and still list one with the same name in
// another country. That one must not replace the saved favorite.
func TestRefreshStationKeepsAFavoriteFromAnotherCountry(t *testing.T) {
	old := CatalogStation{
		StationUUID: "dropped",
		Name:        "Classic FM",
		URL:         "https://uk.example/classicfm",
		Country:     "The United Kingdom",
		CountryCode: "GB",
	}
	p, favorites := newRefreshProvider(t, old)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/json/stations/byuuid/dropped" {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		if got := r.URL.Query().Get("countrycode"); got != "GB" {
			t.Errorf("countrycode = %q, want the country of the favorite", got)
		}
		_, _ = w.Write([]byte(`[{"stationuuid":"za","name":"Classic FM","url_resolved":"https://za.example/live","country":"South Africa","countrycode":"ZA","lastcheckok":1}]`))
	}))
	defer srv.Close()
	installCatalogClient(t, srv.URL)

	if next, ok := p.RefreshStation(stationTrack(old)); ok {
		t.Errorf("RefreshStation = %q, true; want no change", next.Path)
	}
	if got := favorites.Stations(); len(got) != 1 || got[0] != old {
		t.Errorf("favorite = %+v, want %+v", got, old)
	}
}

func TestRefreshStationIgnoresNonStationTracks(t *testing.T) {
	p, _ := newRefreshProvider(t)
	track := playlist.Track{Path: "/music/song.flac", Title: "Song"}
	if p.CanRefreshStation(track) {
		t.Fatal("CanRefreshStation accepted a local track")
	}
	if next, ok := p.RefreshStation(track); ok || next.Path != track.Path {
		t.Fatalf("RefreshStation = %q, %v; want the track unchanged", next.Path, ok)
	}
}
