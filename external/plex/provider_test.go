package plex

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

const testServerID = "srv-1"

// withIdentity answers the Plex /identity probe used to build and check
// token-free track paths, and delegates every other request to handler.
func withIdentity(t *testing.T, handler http.HandlerFunc) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/identity" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"MediaContainer":{"machineIdentifier":"` + testServerID + `"}}`))
			return
		}
		handler(w, r)
	}
}

// sectionsHandler returns a handler that serves a single music section
// plus one audio playlist (and one video playlist that must be filtered out).
func sectionsHandler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/identity":
			w.Write([]byte(`{"MediaContainer":{"machineIdentifier":"` + testServerID + `"}}`))
		case strings.HasSuffix(r.URL.Path, "/playlists/24872/items"):
			w.Write([]byte(`{
				"MediaContainer": {
					"totalSize": 1,
					"Metadata": [
						{
							"ratingKey":"300","title":"Highway to Hell","grandparentTitle":"AC/DC",
							"parentTitle":"Highway to Hell","parentYear":1979,"index":1,"duration":208000,
							"Media":[{"Part":[{"key":"/library/parts/3/333/HighwayToHell.flac"}]}]
						}
					]
				}
			}`))
		case strings.HasSuffix(r.URL.Path, "/playlists"):
			w.Write([]byte(`{
				"MediaContainer": {
					"Metadata": [
						{"ratingKey":"24872","title":"GOOD","smart":true,"playlistType":"audio","leafCount":3,"duration":600000},
						{"ratingKey":"9001","title":"Movies","smart":false,"playlistType":"video","leafCount":5,"duration":9000000}
					]
				}
			}`))
		case strings.HasSuffix(r.URL.Path, "/library/sections"):
			w.Write([]byte(`{"MediaContainer":{"Directory":[{"key":"3","type":"artist","title":"Music"}]}}`))
		case r.URL.Path == "/hubs/sections/3":
			// The section has no radio stations.
			w.Write([]byte(`{"MediaContainer":{"Hub":[]}}`))
		case strings.HasSuffix(r.URL.Path, "/library/sections/3/all"):
			w.Write([]byte(`{
				"MediaContainer": {
					"totalSize": 2,
					"Metadata": [
						{"ratingKey":"100","title":"Kind of Blue","parentTitle":"Miles Davis","year":1959,"leafCount":5},
						{"ratingKey":"101","title":"Bitches Brew","parentTitle":"Miles Davis","year":1970,"leafCount":4}
					]
				}
			}`))
		case strings.Contains(r.URL.Path, "/library/metadata/100/children"):
			w.Write([]byte(`{
				"MediaContainer": {
					"Metadata": [
						{
							"ratingKey":"200","title":"So What","grandparentTitle":"Miles Davis",
							"parentTitle":"Kind of Blue","year":1959,"index":1,"duration":565000,
							"Media":[{"Part":[{"key":"/library/parts/1/111/SoWhat.flac"}]}]
						}
					]
				}
			}`))
		case strings.Contains(r.URL.Path, "/library/metadata/101/children"):
			w.Write([]byte(`{
				"MediaContainer": {
					"Metadata": [
						{
							"ratingKey":"201","title":"Pharaoh's Dance","grandparentTitle":"Miles Davis",
							"parentTitle":"Bitches Brew","year":1970,"index":1,"duration":1140000,
							"Media":[{"Part":[{"key":"/library/parts/2/222/PharaohsDance.flac"}]}]
						}
					]
				}
			}`))
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func TestProvider_Name(t *testing.T) {
	p := newProvider(NewClient("http://localhost:32400", "tok"))
	if p.Name() != "Plex" {
		t.Errorf("Name() = %q, want %q", p.Name(), "Plex")
	}
}

func TestProvider_Playlists(t *testing.T) {
	srv := httptest.NewServer(sectionsHandler(t))
	defer srv.Close()

	p := newProvider(NewClient(srv.URL, "tok"))
	lists, err := p.Playlists()
	if err != nil {
		t.Fatalf("Playlists() error: %v", err)
	}
	if len(lists) != 3 {
		t.Fatalf("expected 3 entries (1 playlist + 2 albums), got %d", len(lists))
	}

	// First entry is the audio playlist, tagged with its section.
	if lists[0].ID != "pl:24872" {
		t.Errorf("lists[0].ID = %q, want %q", lists[0].ID, "pl:24872")
	}
	if lists[0].Name != "GOOD" {
		t.Errorf("lists[0].Name = %q, want %q", lists[0].Name, "GOOD")
	}
	if lists[0].TrackCount != 3 {
		t.Errorf("lists[0].TrackCount = %d, want 3", lists[0].TrackCount)
	}
	if lists[0].DurationSecs != 600 {
		t.Errorf("lists[0].DurationSecs = %d, want 600", lists[0].DurationSecs)
	}
	if lists[0].Section != "Playlists" {
		t.Errorf("lists[0].Section = %q, want %q", lists[0].Section, "Playlists")
	}

	// Then the albums from the music library.
	if lists[1].ID != "100" {
		t.Errorf("lists[1].ID = %q, want %q", lists[1].ID, "100")
	}
	if !strings.Contains(lists[1].Name, "Miles Davis") {
		t.Errorf("lists[1].Name %q missing artist", lists[1].Name)
	}
	if !strings.Contains(lists[1].Name, "Kind of Blue") {
		t.Errorf("lists[1].Name %q missing album title", lists[1].Name)
	}
	if !strings.Contains(lists[1].Name, "1959") {
		t.Errorf("lists[1].Name %q missing year", lists[1].Name)
	}
	if lists[1].TrackCount != 5 {
		t.Errorf("lists[1].TrackCount = %d, want 5", lists[1].TrackCount)
	}
	if lists[1].Section != "Albums" {
		t.Errorf("lists[1].Section = %q, want %q", lists[1].Section, "Albums")
	}
}

func TestProvider_Playlists_Cached(t *testing.T) {
	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/library/sections") {
			callCount++
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/playlists"):
			w.Write([]byte(`{"MediaContainer":{"Metadata":[]}}`))
		case strings.HasSuffix(r.URL.Path, "/library/sections"):
			w.Write([]byte(`{"MediaContainer":{"Directory":[{"key":"3","type":"artist","title":"Music"}]}}`))
		case strings.HasSuffix(r.URL.Path, "/library/sections/3/all"):
			w.Write([]byte(`{"MediaContainer":{"totalSize":1,"Metadata":[{"ratingKey":"1","title":"Album","parentTitle":"Artist","year":2020,"leafCount":1}]}}`))
		case strings.HasPrefix(r.URL.Path, "/hubs/sections/"):
			w.Write([]byte(`{"MediaContainer":{}}`))
		}
	}))
	defer srv.Close()

	p := newProvider(NewClient(srv.URL, "tok"))
	if _, err := p.Playlists(); err != nil {
		t.Fatalf("first Playlists() error: %v", err)
	}
	if _, err := p.Playlists(); err != nil {
		t.Fatalf("second Playlists() error: %v", err)
	}
	if callCount != 1 {
		t.Errorf("expected /library/sections called once, called %d times", callCount)
	}
}

// A refresh can run while a request still waits for its answer. That answer is
// older than the refresh, so it must not come back from a cache.
func TestProviderRefreshDropsAnOlderAnswer(t *testing.T) {
	const (
		album = `{"ratingKey":"1","title":"Old","parentTitle":"Artist","Media":[{"Part":[{"key":"/library/parts/1/1/a.flac"}]}]}`
		added = `,{"ratingKey":"2","title":"New","parentTitle":"Artist","Media":[{"Part":[{"key":"/library/parts/2/2/b.flac"}]}]}`
	)
	tests := []struct {
		name string
		path string // the request that the refresh overtakes
		load func(p *Provider) (int, error)
	}{
		{"playlists", "/library/sections/3/all", func(p *Provider) (int, error) {
			lists, err := p.Playlists()
			return len(lists), err
		}},
		{"album tracks", "/library/metadata/100/children", func(p *Provider) (int, error) {
			tracks, err := p.Tracks("100")
			return len(tracks), err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var p *Provider
			var requests atomic.Int64
			srv := httptest.NewServer(withIdentity(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case tt.path:
					if requests.Add(1) == 1 {
						p.Refresh()
						w.Write([]byte(`{"MediaContainer":{"totalSize":1,"Metadata":[` + album + `]}}`))
						return
					}
					w.Write([]byte(`{"MediaContainer":{"totalSize":2,"Metadata":[` + album + added + `]}}`))
				case "/library/sections":
					w.Write([]byte(`{"MediaContainer":{"Directory":[{"key":"3","type":"artist","title":"Music"}]}}`))
				default:
					w.Write([]byte(`{"MediaContainer":{}}`))
				}
			}))
			defer srv.Close()

			p = newProvider(NewClient(srv.URL, "tok"))
			for i, want := range []int{1, 2, 2} {
				if got, err := tt.load(p); err != nil || got != want {
					t.Fatalf("load %d = %d rows, %v, want %d", i+1, got, err, want)
				}
			}
			if got := requests.Load(); got != 2 {
				t.Errorf("requests = %d, want 2, the last load reads the cache", got)
			}
		})
	}
}

func TestProvider_Playlists_NoMusicSections(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"MediaContainer":{"Directory":[{"key":"1","type":"movie","title":"Movies"}]}}`))
	}))
	defer srv.Close()

	p := newProvider(NewClient(srv.URL, "tok"))
	_, err := p.Playlists()
	if err == nil {
		t.Fatal("expected error for no music sections, got nil")
	}
	if !strings.Contains(err.Error(), "no matching music libraries") {
		t.Errorf("unexpected error message: %q", err.Error())
	}
}

func TestProvider_Tracks(t *testing.T) {
	srv := httptest.NewServer(sectionsHandler(t))
	defer srv.Close()

	p := newProvider(NewClient(srv.URL, "tok"))
	tracks, err := p.Tracks("100")
	if err != nil {
		t.Fatalf("Tracks() error: %v", err)
	}
	if len(tracks) != 1 {
		t.Fatalf("expected 1 track, got %d", len(tracks))
	}

	tr := tracks[0]
	if tr.Title != "So What" {
		t.Errorf("Title = %q, want %q", tr.Title, "So What")
	}
	if tr.Artist != "Miles Davis" {
		t.Errorf("Artist = %q, want %q", tr.Artist, "Miles Davis")
	}
	if tr.Album != "Kind of Blue" {
		t.Errorf("Album = %q, want %q", tr.Album, "Kind of Blue")
	}
	if tr.Year != 1959 {
		t.Errorf("Year = %d, want 1959", tr.Year)
	}
	if tr.TrackNumber != 1 {
		t.Errorf("TrackNumber = %d, want 1", tr.TrackNumber)
	}
	if tr.DurationSecs != 565 {
		t.Errorf("DurationSecs = %d, want 565", tr.DurationSecs)
	}
	if !tr.Stream {
		t.Error("Stream = false, want true")
	}
	if tr.Path != TrackURIPrefix+testServerID+":200" {
		t.Errorf("Path = %q, want %q", tr.Path, TrackURIPrefix+testServerID+":200")
	}
	got, err := p.ResolveSource(tr.Path)
	if err != nil {
		t.Fatalf("ResolveSource: %v", err)
	}
	if !strings.HasPrefix(got, srv.URL+"/library/parts/1/111/SoWhat.flac?") || !strings.Contains(got, "X-Plex-Token=tok") {
		t.Errorf("ResolveSource = %q, want the authenticated part URL", got)
	}
}

func TestProvider_Tracks_Playlist(t *testing.T) {
	srv := httptest.NewServer(sectionsHandler(t))
	defer srv.Close()

	p := newProvider(NewClient(srv.URL, "tok"))
	tracks, err := p.Tracks("pl:24872")
	if err != nil {
		t.Fatalf("Tracks(pl:...) error: %v", err)
	}
	if len(tracks) != 1 {
		t.Fatalf("expected 1 track, got %d", len(tracks))
	}

	tr := tracks[0]
	if tr.Title != "Highway to Hell" {
		t.Errorf("Title = %q, want %q", tr.Title, "Highway to Hell")
	}
	if tr.Artist != "AC/DC" {
		t.Errorf("Artist = %q, want %q", tr.Artist, "AC/DC")
	}
	if tr.Album != "Highway to Hell" {
		t.Errorf("Album = %q, want %q", tr.Album, "Highway to Hell")
	}
	// Playlist items carry the album year as parentYear, with no year.
	if tr.Year != 1979 {
		t.Errorf("Year = %d, want the album's 1979", tr.Year)
	}
	if tr.DurationSecs != 208 {
		t.Errorf("DurationSecs = %d, want 208", tr.DurationSecs)
	}
	if !tr.Stream {
		t.Error("Stream = false, want true")
	}
	if tr.Path != TrackURIPrefix+testServerID+":300" {
		t.Errorf("Path = %q, want %q", tr.Path, TrackURIPrefix+testServerID+":300")
	}
}

// After a restart the queue holds only plex:track: paths. ResolveSource
// reads the track's part from the server and adds the token.
func TestProviderResolveSourceRestoresAfterRestart(t *testing.T) {
	srv := httptest.NewServer(withIdentity(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/library/metadata/200" {
			t.Errorf("path = %q, want the metadata lookup", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"200","Media":[{"Part":[{"key":"/library/parts/1/111/file.flac"}]}]}]}}`))
	}))
	defer srv.Close()

	p := newProvider(NewClient(srv.URL, "tok"))
	got, err := p.ResolveSource(TrackURIPrefix + testServerID + ":200")
	if err != nil {
		t.Fatalf("ResolveSource: %v", err)
	}
	if !strings.HasPrefix(got, srv.URL+"/library/parts/1/111/file.flac?") || !strings.Contains(got, "X-Plex-Token=tok") {
		t.Fatalf("ResolveSource = %q, want the authenticated part URL", got)
	}
}

// Refresh forgets the cached parts: a file replaced in Plex keeps its
// ratingKey but gets a new part, and the next play must use the new one.
func TestProviderRefreshForgetsParts(t *testing.T) {
	part := "/library/parts/1/111/old.flac"
	srv := httptest.NewServer(withIdentity(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"200","Media":[{"Part":[{"key":"` + part + `"}]}]}]}}`))
	}))
	defer srv.Close()

	p := newProvider(NewClient(srv.URL, "tok"))
	if _, err := p.ResolveSource(TrackURIPrefix + testServerID + ":200"); err != nil {
		t.Fatalf("ResolveSource: %v", err)
	}
	part = "/library/parts/2/222/new.flac"
	p.Refresh()
	got, err := p.ResolveSource(TrackURIPrefix + testServerID + ":200")
	if err != nil {
		t.Fatalf("ResolveSource after Refresh: %v", err)
	}
	if !strings.HasPrefix(got, srv.URL+part+"?") {
		t.Fatalf("ResolveSource after Refresh = %q, want the new part", got)
	}
}

// A file that the user replaces in Plex gets a new part under the ratingKey of
// the track. A play that fails with a 404 reads the part again.
func TestProviderSourceMissing(t *testing.T) {
	const (
		uri     = TrackURIPrefix + testServerID + ":200"
		oldPart = "/library/parts/1/111/old.mp3"
		newPart = "/library/parts/2/222/new.flac"
	)
	gone := errors.New("http status 404 Not Found")
	for _, tt := range []struct {
		name string
		part string // the part after the 404, "" when the track is gone too
		want error
	}{
		{name: "replaced file", part: newPart},
		{name: "same part", part: oldPart, want: gone},
		{name: "deleted track"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			part := oldPart
			srv := httptest.NewServer(withIdentity(t, func(w http.ResponseWriter, r *http.Request) {
				if part == "" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"200","Media":[{"Part":[{"key":"` + part + `"}]}]}]}}`))
			}))
			defer srv.Close()

			p := newProvider(NewClient(srv.URL, "tok"))
			first, err := p.ResolveSource(uri)
			if err != nil {
				t.Fatalf("ResolveSource: %v", err)
			}
			part = tt.part
			got, err := p.SourceMissing(uri, first, gone)
			if tt.part != newPart {
				if got != "" || err == nil || tt.want != nil && err != tt.want {
					t.Fatalf("SourceMissing = (%q, %v), want no URL and the error %v", got, err, tt.want)
				}
				return
			}
			if err != nil || !strings.HasPrefix(got, srv.URL+newPart+"?") {
				t.Fatalf("SourceMissing = (%q, %v), want the new part", got, err)
			}
			if again, err := p.ResolveSource(uri); err != nil || again != got {
				t.Fatalf("the next ResolveSource = (%q, %v), want %q", again, err, got)
			}
		})
	}
}

// A malformed path never reaches the server.
func TestProviderResolveSourceRejectsBadPaths(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s", r.URL.Path)
	}))
	defer srv.Close()

	p := newProvider(NewClient(srv.URL, "tok"))
	for _, path := range []string{
		TrackURIPrefix,
		TrackURIPrefix + "../200",
		TrackURIPrefix + "200?x=1",
		TrackURIPrefix + testServerID + ":../200",
		TrackURIPrefix + testServerID + ":200:extra",
		"yandex:track:200",
	} {
		if _, err := p.ResolveSource(path); err == nil {
			t.Errorf("ResolveSource(%q): got no error", path)
		}
	}
}

// A well-formed path saved from another server is refused instead of being
// played against this one.
func TestProviderResolveSourceRejectsOtherServer(t *testing.T) {
	srv := httptest.NewServer(withIdentity(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s", r.URL.Path)
	}))
	defer srv.Close()

	p := newProvider(NewClient(srv.URL, "tok"))
	_, err := p.ResolveSource(TrackURIPrefix + "other-server:200")
	if err == nil || !strings.Contains(err.Error(), "belongs to server") {
		t.Fatalf("ResolveSource(other server) error = %v, want a server mismatch", err)
	}
}

func TestProvider_Tracks_Playlist_NotCached(t *testing.T) {
	callCount := 0
	srv := httptest.NewServer(withIdentity(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/playlists/24872/items"):
			callCount++
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"MediaContainer":{"totalSize":1,"Metadata":[{"ratingKey":"300","title":"Highway to Hell","grandparentTitle":"AC/DC","parentTitle":"Highway to Hell","index":1,"duration":208000,"Media":[{"Part":[{"key":"/library/parts/3/333/HighwayToHell.flac"}]}]}]}}`))
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	p := newProvider(NewClient(srv.URL, "tok"))
	if _, err := p.Tracks("pl:24872"); err != nil {
		t.Fatalf("first Tracks() error: %v", err)
	}
	if _, err := p.Tracks("pl:24872"); err != nil {
		t.Fatalf("second Tracks() error: %v", err)
	}
	if callCount != 2 {
		t.Errorf("expected playlist items endpoint called twice (smart playlists not cached), got %d", callCount)
	}
}

func TestProvider_Tracks_SkipsMissingPart(t *testing.T) {
	srv := httptest.NewServer(withIdentity(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{
			"MediaContainer": {
				"Metadata": [
					{"ratingKey":"1","title":"Has Part","Media":[{"Part":[{"key":"/library/parts/1/1/file.mp3"}]}]},
					{"ratingKey":"2","title":"No Part","Media":[]},
					{"ratingKey":"3","title":"Also No Part"}
				]
			}
		}`))
	}))
	defer srv.Close()

	p := newProvider(NewClient(srv.URL, "tok"))
	tracks, err := p.Tracks("42")
	if err != nil {
		t.Fatalf("Tracks() error: %v", err)
	}
	if len(tracks) != 1 {
		t.Errorf("expected 1 track (skipping those with no part), got %d", len(tracks))
	}
	if tracks[0].Title != "Has Part" {
		t.Errorf("expected 'Has Part', got %q", tracks[0].Title)
	}
}

func TestProvider_Tracks_Cached(t *testing.T) {
	callCount := 0
	srv := httptest.NewServer(withIdentity(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/library/metadata/99/children") {
			callCount++
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"1","title":"T","Media":[{"Part":[{"key":"/p/1/1/f.mp3"}]}]}]}}`))
	}))
	defer srv.Close()

	p := newProvider(NewClient(srv.URL, "tok"))
	if _, err := p.Tracks("99"); err != nil {
		t.Fatalf("first Tracks() error: %v", err)
	}
	if _, err := p.Tracks("99"); err != nil {
		t.Fatalf("second Tracks() error: %v", err)
	}
	if callCount != 1 {
		t.Errorf("expected children endpoint called once, called %d times", callCount)
	}
}

func TestProvider_Tracks_ClientError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	p := newProvider(NewClient(srv.URL, "bad-token"))
	_, err := p.Tracks("42")
	if err == nil {
		t.Fatal("expected error on 401, got nil")
	}
}

func TestNewFromConfig_NilWhenMissing(t *testing.T) {
	tests := []struct {
		name string
		cfg  config.PlexConfig
	}{
		{"empty", config.PlexConfig{}},
		{"no token", config.PlexConfig{URL: "http://localhost:32400"}},
		{"no url", config.PlexConfig{Token: "tok"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if p := NewFromConfig(tt.cfg); p != nil {
				t.Errorf("NewFromConfig(%+v) = non-nil, want nil", tt.cfg)
			}
		})
	}
}

func TestNewFromConfig_OK(t *testing.T) {
	cfg := config.PlexConfig{URL: "http://localhost:32400", Token: "mytoken"}
	if p := NewFromConfig(cfg); p == nil {
		t.Error("NewFromConfig() returned nil for valid config")
	}
}

func TestNewFromConfig_LibrariesWired(t *testing.T) {
	tests := []struct {
		name      string
		libraries []string
		wantLen   int
	}{
		{"no filter returns all", nil, 2},
		{"filter to Jazz", []string{"Jazz"}, 1},
		{"filter to jazz case-insensitive", []string{"jazz"}, 1},
		{"filter to both", []string{"Music", "Jazz"}, 2},
		{"no match returns error", []string{"Classical"}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.HasSuffix(r.URL.Path, "/playlists"):
					w.Write([]byte(`{"MediaContainer":{"Metadata":[]}}`))
				case strings.HasSuffix(r.URL.Path, "/library/sections"):
					w.Write([]byte(`{"MediaContainer":{"Directory":[
						{"key":"1","type":"artist","title":"Music"},
						{"key":"2","type":"artist","title":"Jazz"}
					]}}`))
				case strings.HasSuffix(r.URL.Path, "/library/sections/1/all"):
					w.Write([]byte(`{"MediaContainer":{"totalSize":1,"Metadata":[
						{"ratingKey":"11","title":"Bitches Brew","parentTitle":"Miles Davis","year":1970,"leafCount":4}
					]}}`))
				case strings.HasSuffix(r.URL.Path, "/library/sections/2/all"):
					w.Write([]byte(`{"MediaContainer":{"totalSize":1,"Metadata":[
						{"ratingKey":"10","title":"Kind of Blue","parentTitle":"Miles Davis","year":1959,"leafCount":5}
					]}}`))
				case strings.HasPrefix(r.URL.Path, "/hubs/sections/"):
					w.Write([]byte(`{"MediaContainer":{}}`))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer srv.Close()

			cfg := config.PlexConfig{
				URL:       srv.URL,
				Token:     "tok",
				Libraries: tt.libraries,
			}
			p := NewFromConfig(cfg)
			if p == nil {
				t.Fatal("NewFromConfig() returned nil for valid config")
			}

			lists, err := p.Playlists()
			if tt.wantLen == 0 {
				if err == nil {
					t.Errorf("expected error for no matching libraries, got %d playlists", len(lists))
				}
				return
			}
			if err != nil {
				t.Fatalf("Playlists() error: %v", err)
			}
			if len(lists) != tt.wantLen {
				t.Fatalf("got %d playlists, want %d", len(lists), tt.wantLen)
			}
		})
	}
}

func TestNewFromConfig_Account(t *testing.T) {
	cfg := config.PlexConfig{
		URL:      "https://old.plex.direct:32400",
		Token:    "account-token",
		ClientID: "client-1",
		ServerID: "server-1",
	}
	if p := NewFromConfig(cfg); p == nil || p.client.account == nil {
		t.Fatal("NewFromConfig() did not create an account-backed client")
	}
}

func TestProvider_AlbumCollections(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/library/sections":
			w.Write([]byte(`{"MediaContainer":{"Directory":[
				{"key":"3","type":"artist","title":"Music"},
				{"key":"4","type":"artist","title":"Books"}
			]}}`))
		case "/library/sections/3/collections":
			w.Write([]byte(`{"MediaContainer":{"totalSize":3,"Metadata":[
				{"ratingKey":"7","title":"Jazz","subtype":"album","childCount":"2"},
				{"ratingKey":"8","title":"Bands","subtype":"artist"},
				{"ratingKey":"9","title":"Rock","subtype":"album","childCount":3}
			]}}`))
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := newProvider(NewClient(srv.URL, "token", "Music"))
	collections, err := p.Artists()
	if err != nil {
		t.Fatal(err)
	}
	if len(collections) != 2 || collections[0].Name != "Jazz" || collections[0].AlbumCount != 2 ||
		collections[1].Name != "Rock" || collections[1].AlbumCount != 3 {
		t.Fatalf("album collections = %+v", collections)
	}
}

// pagedServer serves one music section with the key 3. pages holds the body
// for a request, with the key "<path>#<X-Plex-Container-Start>". A request
// with no body in pages gets HTTP 500.
func pagedServer(t *testing.T, pages map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/library/sections" {
			w.Write([]byte(`{"MediaContainer":{"Directory":[{"key":"3","type":"artist","title":"Music"}]}}`))
			return
		}
		body, ok := pages[r.URL.Path+"#"+r.URL.Query().Get("X-Plex-Container-Start")]
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// catalogPage builds one page of a library listing. total is the totalSize
// key with its comma, or empty to leave it out.
func catalogPage(total string, items ...string) string {
	return `{"MediaContainer":{` + total + `"Metadata":[` + strings.Join(items, ",") + `]}}`
}

func TestProviderArtists(t *testing.T) {
	const (
		path = "/library/sections/3/collections"
		jazz = `{"ratingKey":"7","title":"Jazz","subtype":"album","childCount":"2"}`
		rock = `{"ratingKey":"9","title":"Rock","subtype":"album","childCount":3}`
	)
	both := []provider.ArtistInfo{
		{ID: "7", Name: "Jazz", AlbumCount: 2},
		{ID: "9", Name: "Rock", AlbumCount: 3},
	}
	tests := []struct {
		name    string
		pages   map[string]string
		want    []provider.ArtistInfo
		wantErr string
	}{
		{
			name:  "collections keep the order of the server",
			pages: map[string]string{path + "#0": catalogPage(`"totalSize":2,`, jazz, rock)},
			want:  both,
		},
		{
			name: "artist and track collections are left out",
			pages: map[string]string{path + "#0": catalogPage(`"totalSize":4,`,
				`{"ratingKey":"5","title":"Bands","subtype":"artist"}`, jazz,
				`{"ratingKey":"6","title":"Singles","subtype":"track"}`, rock)},
			want: both,
		},
		{
			name: "a collection with no count shows none",
			pages: map[string]string{path + "#0": catalogPage(`"totalSize":1,`,
				`{"ratingKey":"8","title":"Empty","subtype":"album"}`)},
			want: []provider.ArtistInfo{{ID: "8", Name: "Empty"}},
		},
		{
			name: "the second page is read",
			pages: map[string]string{
				path + "#0": catalogPage(`"totalSize":2,`, jazz),
				path + "#1": catalogPage(`"totalSize":2,`, rock),
			},
			want: both,
		},
		{
			name:  "a library with no collections",
			pages: map[string]string{path + "#0": catalogPage(`"totalSize":0,`)},
		},
		{
			name:    "a failed request",
			wantErr: "plex: /library/sections/3/collections: HTTP 500 Internal Server Error",
		},
		{
			name:    "a failed second page",
			pages:   map[string]string{path + "#0": catalogPage(`"totalSize":2,`, jazz)},
			wantErr: "plex: /library/sections/3/collections: HTTP 500 Internal Server Error",
		},
		{
			name: "a server that ignores the start",
			pages: map[string]string{
				path + "#0": catalogPage("", jazz),
				path + "#1": catalogPage("", jazz),
			},
			wantErr: "plex: section 3 collections: server ignored X-Plex-Container-Start 1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newProvider(NewClient(pagedServer(t, tt.pages).URL, "token"))
			got, err := p.Artists()
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("Artists() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Artists() error: %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Artists() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestProviderArtistAlbums(t *testing.T) {
	const (
		path        = "/library/collections/7/children"
		kindOfBlue  = `{"ratingKey":"101","title":"Kind of Blue","parentTitle":"Miles Davis","year":1959,"leafCount":5,"type":"album"}`
		bitchesBrew = `{"ratingKey":"100","title":"Bitches Brew","parentTitle":"Miles Davis","year":1970,"leafCount":7,"type":"album"}`
	)
	both := []provider.AlbumInfo{
		{ID: "101", Name: "Kind of Blue", Artist: "Miles Davis", Year: 1959, TrackCount: 5},
		{ID: "100", Name: "Bitches Brew", Artist: "Miles Davis", Year: 1970, TrackCount: 7},
	}
	tests := []struct {
		name    string
		pages   map[string]string
		want    []provider.AlbumInfo
		wantErr string
	}{
		{
			name:  "albums keep the order of the server",
			pages: map[string]string{path + "#0": catalogPage(`"totalSize":2,`, kindOfBlue, bitchesBrew)},
			want:  both,
		},
		{
			name: "a member that is not an album is left out",
			pages: map[string]string{path + "#0": catalogPage(`"totalSize":3,`,
				kindOfBlue, `{"ratingKey":"55","title":"Blue in Green","type":"track"}`, bitchesBrew)},
			want: both,
		},
		{
			name:  "a member with no type counts as an album",
			pages: map[string]string{path + "#0": catalogPage(`"totalSize":1,`, `{"ratingKey":"102","title":"Untyped"}`)},
			want:  []provider.AlbumInfo{{ID: "102", Name: "Untyped"}},
		},
		{
			name: "the second page is read",
			pages: map[string]string{
				path + "#0": catalogPage(`"totalSize":2,`, kindOfBlue),
				path + "#1": catalogPage(`"totalSize":2,`, bitchesBrew),
			},
			want: both,
		},
		{
			name:  "an empty collection",
			pages: map[string]string{path + "#0": catalogPage(`"totalSize":0,`)},
		},
		{
			name:    "a failed request",
			wantErr: "plex: /library/collections/7/children: HTTP 500 Internal Server Error",
		},
		{
			name:    "a failed second page",
			pages:   map[string]string{path + "#0": catalogPage(`"totalSize":2,`, kindOfBlue)},
			wantErr: "plex: /library/collections/7/children: HTTP 500 Internal Server Error",
		},
		{
			name: "a server that ignores the start",
			pages: map[string]string{
				path + "#0": catalogPage("", kindOfBlue),
				path + "#1": catalogPage("", kindOfBlue),
			},
			wantErr: "plex: collection 7 albums: server ignored X-Plex-Container-Start 1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newProvider(NewClient(pagedServer(t, tt.pages).URL, "token"))
			got, err := p.ArtistAlbums("7")
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("ArtistAlbums() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ArtistAlbums() error: %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("ArtistAlbums() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// roundTripFunc is a fake transport, so a test needs no listening server.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// fakeTransport swaps the package HTTP client for one that answers from fn.
func fakeTransport(t *testing.T, fn roundTripFunc) {
	t.Helper()
	old := apiClient
	apiClient = &http.Client{Transport: fn}
	t.Cleanup(func() { apiClient = old })
}

func fakeResponse(r *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     strconv.Itoa(status) + " " + http.StatusText(status),
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    r,
	}
}

const testToken = "secret-token"

// reportClients returns the two kinds of client: a manual one, which reads
// the server ID from /identity, and one from a browser sign-in.
func reportClients() map[string]func() *Client {
	return map[string]func() *Client{
		"manual": func() *Client { return NewClient("http://plex.test:32400", testToken) },
		"account": func() *Client {
			// The plex.tv lookups go through the fake transport of the test.
			api := &AccountAPI{baseURL: "https://plex.tv.test", client: &http.Client{
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					return apiClient.Transport.RoundTrip(r)
				}),
			}}
			c := newAccountClient("account-token", "client-1", testServerID, api)
			// An HTTPS address needs no identity check before a request.
			c.baseURL, c.token, c.account.connected = "https://plex.test:32400", testToken, true
			return c
		},
	}
}

func TestProviderPlaybackReports(t *testing.T) {
	track := playlist.Track{Path: TrackURIPrefix + testServerID + ":200", Title: "So What", DurationSecs: 202}
	tests := []struct {
		name   string
		report func(*Provider) error
		want   []string
	}{
		{
			name:   "now playing",
			report: func(p *Provider) error { return p.ReportNowPlaying(track, 0, true) },
			want:   []string{"POST /:/timeline?duration=202000&key=%2Flibrary%2Fmetadata%2F200&ratingKey=200&state=playing&time=0"},
		},
		{
			// A resumed track starts away from 0.
			name:   "now playing at a position",
			report: func(p *Provider) error { return p.ReportNowPlaying(track, 45*time.Second, true) },
			want:   []string{"POST /:/timeline?duration=202000&key=%2Flibrary%2Fmetadata%2F200&ratingKey=200&state=playing&time=45000"},
		},
		{
			name:   "progress",
			report: func(p *Provider) error { return p.ReportProgress(track, 30500*time.Millisecond) },
			want:   []string{"POST /:/timeline?duration=202000&key=%2Flibrary%2Fmetadata%2F200&ratingKey=200&state=playing&time=30500"},
		},
		{
			// The track list knows a 202.945 s track as 202 s.
			name:   "progress past the whole-second duration",
			report: func(p *Provider) error { return p.ReportProgress(track, 202500*time.Millisecond) },
			want:   []string{"POST /:/timeline?duration=202000&key=%2Flibrary%2Fmetadata%2F200&ratingKey=200&state=playing&time=202000"},
		},
		{
			name:   "negative position",
			report: func(p *Provider) error { return p.ReportProgress(track, -time.Second) },
			want:   []string{"POST /:/timeline?duration=202000&key=%2Flibrary%2Fmetadata%2F200&ratingKey=200&state=playing&time=0"},
		},
		{
			// Without a length the server cannot place the position.
			name: "unknown length",
			report: func(p *Provider) error {
				noLength := playlist.Track{Path: track.Path}
				return errors.Join(p.ReportNowPlaying(noLength, 0, true), p.ReportProgress(noLength, time.Minute))
			},
		},
		{
			name: "scrobble",
			report: func(p *Provider) error {
				return p.ReportScrobble(track, 203*time.Second, 202945*time.Millisecond, true)
			},
			want: []string{
				"POST /:/timeline?duration=202945&key=%2Flibrary%2Fmetadata%2F200&ratingKey=200&state=stopped&time=202945",
				"PUT /:/scrobble?identifier=com.plexapp.plugins.library&key=200",
			},
		},
	}
	for kind, newClient := range reportClients() {
		for _, tt := range tests {
			t.Run(kind+"/"+tt.name, func(t *testing.T) {
				var got []string
				fakeTransport(t, func(r *http.Request) (*http.Response, error) {
					if r.URL.Path == "/identity" {
						return fakeResponse(r, http.StatusOK, `{"MediaContainer":{"machineIdentifier":"`+testServerID+`"}}`), nil
					}
					if r.URL.Path == "/library/metadata/200" {
						return fakeResponse(r, http.StatusOK, `{"MediaContainer":{"Metadata":[{"viewCount":3}]}}`), nil
					}
					if r.Header.Get("X-Plex-Token") != testToken || r.Header.Get("X-Plex-Client-Identifier") == "" {
						t.Errorf("%s: headers = %v, want the token and a client identifier", r.URL.Path, r.Header)
					}
					if strings.Contains(r.URL.String(), testToken) {
						t.Errorf("token in the request URL %s", r.URL)
					}
					got = append(got, r.Method+" "+r.URL.RequestURI())
					if r.Method == http.MethodPut {
						return fakeResponse(r, http.StatusNoContent, ""), nil
					}
					return fakeResponse(r, http.StatusOK, ""), nil
				})
				if err := tt.report(newProvider(newClient())); err != nil {
					t.Fatalf("report: %v", err)
				}
				if !slices.Equal(got, tt.want) {
					t.Errorf("requests =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
				}
			})
		}
	}
}

func TestProviderCanReportPlayback(t *testing.T) {
	fakeTransport(t, func(r *http.Request) (*http.Response, error) {
		t.Errorf("CanReportPlayback sent %s %s", r.Method, r.URL.Path)
		return nil, errors.New("no network")
	})
	p := newProvider(NewClient("http://plex.test:32400", testToken))
	tests := []struct {
		path string
		want bool
	}{
		{TrackURIPrefix + testServerID + ":200", true},
		// The reports refuse another server; this check does no I/O.
		{TrackURIPrefix + "other:200", true},
		{TrackURIPrefix + "200", false},
		{TrackURIPrefix + testServerID + ":2/00", false},
		{"http://plex.test:32400/library/parts/1/2/file.flac?X-Plex-Token=" + testToken, false},
		{"/music/file.flac", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := p.CanReportPlayback(playlist.Track{Path: tt.path}); got != tt.want {
			t.Errorf("CanReportPlayback(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

// A track path saved from another server must not report a play of the
// track that has the same ratingKey on this one.
func TestProviderReportsRefuseOtherServer(t *testing.T) {
	for kind, newClient := range reportClients() {
		t.Run(kind, func(t *testing.T) {
			fakeTransport(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/identity" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				return fakeResponse(r, http.StatusOK, `{"MediaContainer":{"machineIdentifier":"`+testServerID+`"}}`), nil
			})
			p := newProvider(newClient())
			track := playlist.Track{Path: TrackURIPrefix + "other:200", DurationSecs: 60}
			if err := p.ReportNowPlaying(track, 0, true); err == nil {
				t.Error("ReportNowPlaying accepted a track of another server")
			}
			if err := p.ReportProgress(track, time.Second); err == nil {
				t.Error("ReportProgress accepted a track of another server")
			}
			if err := p.ReportScrobble(track, time.Minute, time.Minute, true); err == nil {
				t.Error("ReportScrobble accepted a track of another server")
			}
			if err := p.ReportProgress(playlist.Track{Path: "/music/file.flac", DurationSecs: 60}, time.Second); err == nil {
				t.Error("ReportProgress accepted a path that is not a Plex track")
			}
		})
	}
}

// A failed report names neither the token nor the query, and the scrobble
// still goes out when the timeline before it failed. A report that gets an
// answer is sent once. So is one that gets no answer on a manual setup, which
// has no other address to retry on.
func TestProviderReportFailures(t *testing.T) {
	track := playlist.Track{Path: TrackURIPrefix + testServerID + ":200", DurationSecs: 60}
	tests := []struct {
		name     string
		client   string
		answer   func(*http.Request) (*http.Response, error)
		wantSubs []string
	}{
		{
			name:   "timeout",
			client: "manual",
			answer: func(r *http.Request) (*http.Response, error) {
				return nil, context.DeadlineExceeded
			},
			wantSubs: []string{"/:/timeline", "/:/scrobble", "server unreachable"},
		},
		{
			name:   "bad request",
			client: "account",
			answer: func(r *http.Request) (*http.Response, error) {
				return fakeResponse(r, http.StatusBadRequest, ""), nil
			},
			wantSubs: []string{"/:/timeline: HTTP 400", "/:/scrobble: HTTP 400"},
		},
		{
			name:   "unauthorized",
			client: "account",
			answer: func(r *http.Request) (*http.Response, error) {
				return fakeResponse(r, http.StatusUnauthorized, ""), nil
			},
			wantSubs: []string{"token invalid or expired"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			fakeTransport(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/identity" {
					return fakeResponse(r, http.StatusOK, `{"MediaContainer":{"machineIdentifier":"`+testServerID+`"}}`), nil
				}
				got = append(got, r.Method+" "+r.URL.Path)
				return tt.answer(r)
			})
			err := newProvider(reportClients()[tt.client]()).ReportScrobble(track, time.Minute, time.Minute, true)
			if err == nil {
				t.Fatal("ReportScrobble error = nil")
			}
			if want := []string{"POST /:/timeline", "PUT /:/scrobble"}; !slices.Equal(got, want) {
				t.Errorf("requests = %v, want %v: each write goes out once", got, want)
			}
			for _, sub := range tt.wantSubs {
				if !strings.Contains(err.Error(), sub) {
					t.Errorf("error %q misses %q", err, sub)
				}
			}
			for _, ban := range []string{testToken, "X-Plex-Token", "ratingKey=", "?", "\n"} {
				if strings.Contains(err.Error(), ban) {
					t.Errorf("error %q leaks %q", err, ban)
				}
			}
		})
	}
}

// Every request of a report has a time limit, the server-ID lookup of a
// manual setup included: reports run one at a time, so a silent server must
// not hold back the reports behind it.
func TestProviderReportsHaveTimeLimit(t *testing.T) {
	track := playlist.Track{Path: TrackURIPrefix + testServerID + ":200", DurationSecs: 60}
	var got []string
	fakeTransport(t, func(r *http.Request) (*http.Response, error) {
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) > reportTimeout {
			t.Errorf("%s %s has no time limit within %s", r.Method, r.URL.Path, reportTimeout)
		}
		got = append(got, r.URL.Path)
		if r.URL.Path == "/identity" {
			return fakeResponse(r, http.StatusOK, `{"MediaContainer":{"machineIdentifier":"`+testServerID+`"}}`), nil
		}
		return fakeResponse(r, http.StatusOK, ""), nil
	})
	p := newProvider(reportClients()["manual"]())
	if err := p.ReportScrobble(track, time.Minute, time.Minute, true); err != nil {
		t.Fatalf("ReportScrobble: %v", err)
	}
	// The last read is the start count of a replay.
	if want := []string{"/identity", "/:/timeline", "/:/scrobble", "/library/metadata/200"}; !slices.Equal(got, want) {
		t.Errorf("requests = %v, want %v", got, want)
	}
}

// The play count read before a scrobble has its own time limit. A read that
// used up a shared limit would leave none for the scrobble.
func TestProviderScrobbleHasOwnTimeLimit(t *testing.T) {
	track := playlist.Track{Path: TrackURIPrefix + testServerID + ":200", DurationSecs: 60}
	var readDone <-chan struct{}
	scrobbled := false
	fakeTransport(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/identity":
			return fakeResponse(r, http.StatusOK, `{"MediaContainer":{"machineIdentifier":"`+testServerID+`"}}`), nil
		case "/library/metadata/200":
			readDone = r.Context().Done()
			return fakeResponse(r, http.StatusOK, `{"MediaContainer":{"Metadata":[{"viewCount":3}]}}`), nil
		case "/:/scrobble":
			scrobbled = true
			if r.Context().Done() == readDone {
				t.Error("the scrobble shares the time limit of the play count read")
			}
		}
		return fakeResponse(r, http.StatusOK, ""), nil
	})
	p := newProvider(reportClients()["manual"]())
	if err := p.ReportNowPlaying(track, 0, false); err != nil {
		t.Fatalf("ReportNowPlaying: %v", err)
	}
	if err := p.ReportScrobble(track, time.Minute, time.Minute, true); err != nil {
		t.Fatalf("ReportScrobble: %v", err)
	}
	if !scrobbled {
		t.Fatal("no scrobble was sent")
	}
}

// The server counts some plays by itself from the playing reports. The
// scrobble goes out only when the play count has not grown since the track
// started, so one play is counted once.
func TestProviderScrobbleCountsPlayOnce(t *testing.T) {
	track := playlist.Track{Path: TrackURIPrefix + testServerID + ":200", DurationSecs: 60}
	other := playlist.Track{Path: TrackURIPrefix + testServerID + ":201", DurationSecs: 60}
	count := func(n int) string {
		return `{"MediaContainer":{"Metadata":[{"viewCount":` + strconv.Itoa(n) + `}]}}`
	}
	tests := []struct {
		name string
		// counts are the answers to the play count reads, in order. An empty
		// answer is a failed read.
		counts       []string
		start        []playlist.Track // tracks that report now playing, in order
		scrobbles    int              // ReportScrobble calls for track
		wantScrobble int
	}{
		{name: "the server counted the play", counts: []string{count(3), count(4)},
			start: []playlist.Track{track}, scrobbles: 1, wantScrobble: 0},
		{name: "the server did not count it", counts: []string{count(3), count(3), count(4)},
			start: []playlist.Track{track}, scrobbles: 1, wantScrobble: 1},
		{name: "a first play that the server did not count", counts: []string{count(0), count(0), count(1)},
			start: []playlist.Track{track}, scrobbles: 1, wantScrobble: 1},
		{name: "no count at the start", counts: []string{"", count(4)},
			start: []playlist.Track{track}, scrobbles: 1, wantScrobble: 1},
		{name: "no count at the end", counts: []string{count(3), "", count(4)},
			start: []playlist.Track{track}, scrobbles: 1, wantScrobble: 1},
		{name: "no start report", counts: []string{count(4)}, scrobbles: 1, wantScrobble: 1},
		{name: "another track started last", counts: []string{count(3), count(7)},
			start: []playlist.Track{track, other}, scrobbles: 1, wantScrobble: 1},
		// A rewind with previous scrobbles the play and starts a replay with
		// no new start report. The count after the play is its start count.
		{name: "a replay that the server counted", counts: []string{count(3), count(3), count(4), count(5)},
			start: []playlist.Track{track}, scrobbles: 2, wantScrobble: 1},
		{name: "a replay that the server did not count", counts: []string{count(3), count(3), count(4), count(4), count(5)},
			start: []playlist.Track{track}, scrobbles: 2, wantScrobble: 2},
		{name: "a play and its replay that the server counted", counts: []string{count(3), count(4), count(5)},
			start: []playlist.Track{track}, scrobbles: 2, wantScrobble: 0},
		{name: "a counted play, then a replay that the server did not count", counts: []string{count(3), count(4), count(4), count(5)},
			start: []playlist.Track{track}, scrobbles: 2, wantScrobble: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			counts, scrobbles := tt.counts, 0
			fakeTransport(t, func(r *http.Request) (*http.Response, error) {
				switch {
				case strings.HasPrefix(r.URL.Path, "/library/metadata/"):
					if len(counts) == 0 {
						t.Errorf("unexpected play count read of %s", r.URL.Path)
						return fakeResponse(r, http.StatusInternalServerError, ""), nil
					}
					answer := counts[0]
					counts = counts[1:]
					if answer == "" {
						return fakeResponse(r, http.StatusInternalServerError, ""), nil
					}
					return fakeResponse(r, http.StatusOK, answer), nil
				case r.URL.Path == "/:/scrobble":
					if got := r.URL.Query().Get("key"); got != "200" {
						t.Errorf("scrobble key = %q, want 200", got)
					}
					scrobbles++
				}
				return fakeResponse(r, http.StatusOK, ""), nil
			})
			p := newProvider(reportClients()["account"]())
			for _, started := range tt.start {
				// A failed count read must not fail the start report.
				if err := p.ReportNowPlaying(started, 0, true); err != nil {
					t.Fatalf("ReportNowPlaying: %v", err)
				}
			}
			for range tt.scrobbles {
				if err := p.ReportScrobble(track, time.Minute, time.Minute, true); err != nil {
					t.Fatalf("ReportScrobble: %v", err)
				}
			}
			if scrobbles != tt.wantScrobble {
				t.Errorf("scrobbles sent = %d, want %d", scrobbles, tt.wantScrobble)
			}
			if len(counts) != 0 {
				t.Errorf("%d play count reads were not made", len(counts))
			}
		})
	}
}

// The server playlists and the library sections are independent requests, so
// they run in parallel on the first Playlists call.
func TestProvider_PlaylistsRequestsRunTogether(t *testing.T) {
	var playlistOnce, sectionsOnce sync.Once
	playlistsStarted, sectionsStarted := make(chan struct{}), make(chan struct{})
	wait := func(ch <-chan struct{}) bool {
		select {
		case <-ch:
			return true
		case <-time.After(time.Second):
			return false
		}
	}
	srv := httptest.NewServer(withIdentity(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/playlists":
			playlistOnce.Do(func() { close(playlistsStarted) })
			if !wait(sectionsStarted) {
				http.Error(w, "sections request did not overlap", http.StatusServiceUnavailable)
				return
			}
			w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"1","title":"Mix","playlistType":"audio"}]}}`))
		case "/library/sections":
			sectionsOnce.Do(func() { close(sectionsStarted) })
			if !wait(playlistsStarted) {
				http.Error(w, "playlists request did not overlap", http.StatusServiceUnavailable)
				return
			}
			w.Write([]byte(`{"MediaContainer":{"Directory":[{"key":"3","type":"artist","title":"Music"}]}}`))
		case "/library/sections/3/all":
			w.Write([]byte(`{"MediaContainer":{"Metadata":[]}}`))
		default:
			w.Write([]byte(`{"MediaContainer":{}}`))
		}
	}))
	defer srv.Close()
	p := newProvider(NewClient(srv.URL, "tok"))
	lists, err := p.Playlists()
	if err != nil {
		t.Fatalf("Playlists() error: %v", err)
	}
	if len(lists) != 1 || lists[0].ID != "pl:1" {
		t.Fatalf("Playlists() = %+v, want the server playlist", lists)
	}
}
