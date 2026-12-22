package radio

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/playlist"
)

// directory is a stand-in Radio Browser server that records the query it was
// asked, so tests can assert on how a request was narrowed.
type directory struct {
	countries []Country
	states    []State
	tags      []Tag
	stations  []CatalogStation
	lastPath  string
	lastQuery url.Values
}

func (d *directory) serve(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.lastPath, d.lastQuery = r.URL.Path, r.URL.Query()
		w.Header().Set("Content-Type", "application/json")

		var body any
		switch {
		case strings.HasSuffix(r.URL.Path, "/countries"):
			body = d.countries
		case strings.HasSuffix(r.URL.Path, "/tags"):
			body = d.tags
		case strings.Contains(r.URL.Path, "/states/"):
			body = d.states
		default:
			body = d.stations
		}
		if err := json.NewEncoder(w).Encode(body); err != nil {
			t.Errorf("encode response: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	installCatalogClient(t, srv.URL)
}

// newPlaceProvider builds a provider whose location question is already
// answered: with a country when home is set, declined when it is empty. Tests
// that want the unanswered state say so explicitly.
func newPlaceProvider(t *testing.T, home string) *Provider {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	if home == "" {
		home = CountryDeclined
	}
	return New(Options{Country: home})
}

func TestFetchCountriesMergesDuplicatesAndSortsByStationCount(t *testing.T) {
	d := &directory{countries: []Country{
		{Name: "Norway", Code: "NO", StationCount: 247},
		{Name: "The United States Of America", Code: "US", StationCount: 7974},
		{Name: "The United States Of America", Code: "us", StationCount: 1},
		{Name: "", Code: "XX", StationCount: 1},
		{Name: "Nowhere", Code: "", StationCount: 5},
	}}
	d.serve(t)

	countries, err := FetchCountries()
	if err != nil {
		t.Fatalf("FetchCountries: %v", err)
	}
	if len(countries) != 2 {
		t.Fatalf("countries = %+v, want US and NO only", countries)
	}
	// The lowercase duplicate folds into the uppercase entry, counts added.
	if countries[0].Code != "US" || countries[0].StationCount != 7975 {
		t.Errorf("first country = %+v, want US with 7975 stations", countries[0])
	}
	if countries[0].Name != "United States Of America" {
		t.Errorf("name = %q, want the article trimmed", countries[0].Name)
	}
	if countries[1].Code != "NO" {
		t.Errorf("second country = %+v, want NO", countries[1])
	}
}

func TestFetchStatesDropsThePlaceholderBucket(t *testing.T) {
	d := &directory{states: []State{
		{Name: "- None -", Country: "Norway", StationCount: 1},
		{Name: "Innlandet", Country: "Norway", StationCount: 16},
		{Name: "oslo", Country: "Norway", StationCount: 11},
		{Name: "Oslo", Country: "Norway", StationCount: 4},
		{Name: "Møre og Romsdal", Country: "Norway", StationCount: 3},
		{Name: "  ", Country: "Norway", StationCount: 3},
		{Name: "Empty", Country: "Norway", StationCount: 0},
	}}
	d.serve(t)

	states, err := FetchStates("Norway")
	if err != nil {
		t.Fatalf("FetchStates: %v", err)
	}
	if len(states) != 3 {
		t.Fatalf("states = %+v, want Innlandet, Oslo and Møre og Romsdal", states)
	}
	// Sorted by station count: Innlandet 16, then Oslo 11+4.
	if states[0].Name != "Innlandet" {
		t.Errorf("states = %+v, want most stations first", states)
	}
	// "oslo" and "Oslo" are one region; the API matches them case-insensitively.
	if states[1].Name != "Oslo" || states[1].StationCount != 15 {
		t.Errorf("second state = %+v, want Oslo with both spellings counted", states[1])
	}
	// A local spelling that already carries capitals is left alone.
	if states[2].Name != "Møre og Romsdal" {
		t.Errorf("third state = %+v, want its original spelling", states[2])
	}
	if !strings.Contains(d.lastPath, "/states/Norway/") {
		t.Errorf("path = %q, want the country name escaped into it", d.lastPath)
	}
}

func TestFetchStatesWithoutACountryMakesNoRequest(t *testing.T) {
	d := &directory{}
	d.serve(t)
	states, err := FetchStates("  ")
	if err != nil || states != nil {
		t.Fatalf("FetchStates(\"\") = (%+v, %v), want (nil, nil)", states, err)
	}
	if d.lastPath != "" {
		t.Errorf("requested %q, want no request at all", d.lastPath)
	}
}

func TestStationQueryValues(t *testing.T) {
	for _, tc := range []struct {
		name   string
		query  StationQuery
		want   map[string]string
		absent []string
	}{
		{
			name:   "defaults",
			query:  StationQuery{},
			want:   map[string]string{"limit": "50", "offset": "0", "order": SortVotes, "reverse": "true", "hidebroken": "true"},
			absent: []string{"name", "tag", "tagExact", "countrycode", "state"},
		},
		{
			name:  "country and region are matched exactly",
			query: StationQuery{CountryCode: "no", State: "Oslo", Limit: 25, Offset: 50},
			want: map[string]string{
				"countrycode": "NO", "state": "Oslo", "stateExact": "true",
				"limit": "25", "offset": "50",
			},
		},
		{
			name:  "tag is matched exactly",
			query: StationQuery{Tag: "smooth jazz"},
			want:  map[string]string{"tag": "smooth jazz", "tagExact": "true"},
		},
		{
			name:   "a name matches a part of the station name",
			query:  StationQuery{Name: " jazz "},
			want:   map[string]string{"name": "jazz"},
			absent: []string{"nameExact"},
		},
		{
			name:  "an exact name keeps the spaces that the directory compares",
			query: StationQuery{Name: " Radio One", NameExact: true},
			want:  map[string]string{"name": " Radio One", "nameExact": "true"},
		},
		{
			name:   "names sort ascending",
			query:  StationQuery{Order: SortName},
			want:   map[string]string{"order": SortName},
			absent: []string{"reverse"},
		},
		{
			name:   "random needs no direction",
			query:  StationQuery{Order: SortRandom},
			absent: []string{"reverse"},
		},
		{
			name:   "an unusable country code is dropped, not sent",
			query:  StationQuery{CountryCode: "XX"},
			absent: []string{"countrycode"},
		},
		{
			name:  "a negative offset is clamped",
			query: StationQuery{Offset: -10},
			want:  map[string]string{"offset": "0"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := tc.query.values()
			for key, want := range tc.want {
				if got := v.Get(key); got != want {
					t.Errorf("%s = %q, want %q", key, got, want)
				}
			}
			for _, key := range tc.absent {
				if v.Has(key) {
					t.Errorf("%s = %q, want it absent", key, v.Get(key))
				}
			}
		})
	}
}

func TestGenresListsCountriesGroupedByRegion(t *testing.T) {
	d := &directory{countries: []Country{
		{Name: "Germany", Code: "DE", StationCount: 6233},
		{Name: "Norway", Code: "NO", StationCount: 247},
		{Name: "Japan", Code: "JP", StationCount: 300},
		{Name: "Ghost", Code: "GH", StationCount: 0},
	}}
	d.serve(t)

	p := newPlaceProvider(t, "")
	genres, err := p.Genres()
	if err != nil {
		t.Fatalf("Genres: %v", err)
	}
	if len(genres) != 3 {
		t.Fatalf("genres = %+v, want the three countries with stations", genres)
	}
	if genres[0].ID != "DE" || genres[0].Name != "Germany (6233)" {
		t.Errorf("first genre = %+v, want Germany with its station count", genres[0])
	}
	// Sorted by station count: Germany, Japan, Norway.
	if genres[1].ID != "JP" || genres[1].Group != "Asia" {
		t.Errorf("second genre = %+v, want Japan in Asia", genres[1])
	}
	if genres[2].ID != "NO" || genres[2].Group != "Europe" {
		t.Errorf("third genre = %+v, want Norway in Europe", genres[2])
	}
	for _, g := range genres {
		if g.Favorite {
			t.Errorf("%s is marked pinned with an empty pin store", g.ID)
		}
	}
}

func TestGenresPutsTheHomeCountrysRegionsFirst(t *testing.T) {
	d := &directory{
		countries: []Country{
			{Name: "Germany", Code: "DE", StationCount: 6233},
			{Name: "Norway", Code: "NO", StationCount: 247},
		},
		states: []State{{Name: "Oslo", Country: "Norway", StationCount: 11}},
	}
	d.serve(t)

	p := newPlaceProvider(t, "NO")
	genres, err := p.Genres()
	if err != nil {
		t.Fatalf("Genres: %v", err)
	}
	if len(genres) != 3 {
		t.Fatalf("genres = %+v, want Oslo plus the two countries", genres)
	}
	// The listener's own regions lead, grouped under their country's name so
	// they read as one block.
	if genres[0].ID != "NO/Oslo" || genres[0].Group != "Norway" {
		t.Errorf("first genre = %+v, want Oslo grouped under Norway", genres[0])
	}
	if genres[0].Name != "Oslo (11)" {
		t.Errorf("name = %q, want the station count", genres[0].Name)
	}
	if genres[1].ID != "DE" {
		t.Errorf("countries should follow the home regions, got %+v", genres[1])
	}
}

func TestGenresSurvivesAStateLookupFailure(t *testing.T) {
	// Regions are a convenience; losing them must not cost the country list.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/states/") {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"name":"Norway","iso_3166_1":"NO","stationcount":247}]`))
	}))
	defer srv.Close()
	installCatalogClient(t, srv.URL)

	p := newPlaceProvider(t, "NO")
	genres, err := p.Genres()
	if err != nil {
		t.Fatalf("Genres: %v", err)
	}
	if len(genres) != 1 || genres[0].ID != "NO" {
		t.Fatalf("genres = %+v, want just the country", genres)
	}
}

func TestGenreTracksQueriesOnePlace(t *testing.T) {
	d := &directory{stations: []CatalogStation{
		{Name: "NRK P3", URL: "https://nrk.example/p3", Country: "Norway", Bitrate: 192, Codec: "MP3", State: "Oslo", Tags: "pop,rock"},
		{Name: "Hostile", URL: "ssh://attacker.example/payload"},
	}}
	d.serve(t)

	p := newPlaceProvider(t, "")
	tracks, err := p.GenreTracks("NO/Oslo", SortClicks)
	if err != nil {
		t.Fatalf("GenreTracks: %v", err)
	}
	if d.lastQuery.Get("countrycode") != "NO" || d.lastQuery.Get("state") != "Oslo" {
		t.Errorf("query = %v, want it narrowed to NO/Oslo", d.lastQuery)
	}
	if d.lastQuery.Get("order") != SortClicks {
		t.Errorf("order = %q, want %q", d.lastQuery.Get("order"), SortClicks)
	}
	// The non-HTTP entry is a command-execution risk, not a station.
	if len(tracks) != 1 {
		t.Fatalf("tracks = %+v, want only the streamable station", tracks)
	}
	want := playlist.Track{
		Path: "https://nrk.example/p3", Title: "NRK P3 [192k] · Norway", Genre: "pop,rock", Stream: true, Realtime: true,
		ProviderMeta: map[string]string{"radio.name": "NRK P3", "radio.url": "https://nrk.example/p3", "radio.country": "Norway", "radio.codec": "MP3", "radio.bitrate": "192", "radio.state": "Oslo"},
	}
	if !reflect.DeepEqual(tracks[0], want) {
		t.Errorf("track = %+v, want %+v", tracks[0], want)
	}
}

func TestGenreTracksRejectsAnUnknownPlace(t *testing.T) {
	p := newPlaceProvider(t, "")
	if _, err := p.GenreTracks("browse:countries", SortVotes); err == nil {
		t.Error("GenreTracks should reject an ID that is not a place")
	}
}

func TestToggleGenreFavoriteNamesThePlaceFromTheIndex(t *testing.T) {
	d := &directory{countries: []Country{{Name: "Norway", Code: "NO", StationCount: 247}}}
	d.serve(t)

	p := newPlaceProvider(t, "")
	if _, err := p.Genres(); err != nil { // warms the country index
		t.Fatalf("Genres: %v", err)
	}

	pinned, err := p.ToggleGenreFavorite("NO/Oslo")
	if err != nil || !pinned {
		t.Fatalf("ToggleGenreFavorite = (%v, %v), want pinned", pinned, err)
	}
	places := p.pins.Places()
	if len(places) != 1 || places[0].Name != "Oslo, Norway" {
		t.Fatalf("pins = %+v, want the region named with its country", places)
	}

	if pinned, err := p.ToggleGenreFavorite("NO/Oslo"); err != nil || pinned {
		t.Fatalf("second toggle = (%v, %v), want unpinned", pinned, err)
	}
}

func TestGenreSortTypesAreAcceptedByTheQueryBuilder(t *testing.T) {
	p := newPlaceProvider(t, "")
	valid := []string{SortVotes, SortClicks, SortTrend, SortName, SortRandom}
	for _, sort := range p.GenreSortTypes() {
		if !slices.Contains(valid, sort.ID) {
			t.Errorf("sort %+v is not an order the directory accepts", sort)
		}
		if sort.Label == "" {
			t.Errorf("sort %+v has no label", sort)
		}
	}
}

// A Refresh during a country or region fetch must not let that fetch store
// its stale result, as the tag index already guarantees.
func TestRefreshDoesNotRestoreAnInFlightPlaceIndex(t *testing.T) {
	for _, tc := range []struct {
		name  string
		match func(path string) bool
		stale string
		fresh string
	}{
		{
			name:  "countries",
			match: func(path string) bool { return strings.HasSuffix(path, "/countries") },
			stale: `[{"name":"Norway","iso_3166_1":"NO","stationcount":1}]`,
			fresh: `[{"name":"Norway","iso_3166_1":"NO","stationcount":2}]`,
		},
		{
			name:  "regions",
			match: func(path string) bool { return strings.Contains(path, "/states/") },
			stale: `[{"name":"Stale","country":"Norway","stationcount":1}]`,
			fresh: `[{"name":"Fresh","country":"Norway","stationcount":2}]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			firstStarted := make(chan struct{})
			releaseFirst := make(chan struct{})
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(releaseFirst) }) }
			t.Cleanup(release)

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case !tc.match(r.URL.Path) && strings.HasSuffix(r.URL.Path, "/countries"):
					_, _ = w.Write([]byte(`[{"name":"Norway","iso_3166_1":"NO","stationcount":2}]`))
				case !tc.match(r.URL.Path):
					_, _ = w.Write([]byte(`[{"name":"Fresh","country":"Norway","stationcount":2}]`))
				case calls.Add(1) == 1:
					close(firstStarted)
					<-releaseFirst
					_, _ = w.Write([]byte(tc.stale))
				default:
					_, _ = w.Write([]byte(tc.fresh))
				}
			}))
			t.Cleanup(srv.Close)
			installCatalogClient(t, srv.URL)

			p := newPlaceProvider(t, "NO")
			firstDone := make(chan error, 1)
			go func() {
				_, err := p.Genres()
				firstDone <- err
			}()
			select {
			case <-firstStarted:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for the first request")
			}
			p.Refresh()
			release()
			if err := <-firstDone; err != nil {
				t.Fatalf("first Genres: %v", err)
			}

			genres, err := p.Genres()
			if err != nil {
				t.Fatalf("second Genres: %v", err)
			}
			names := make([]string, 0, len(genres))
			for _, g := range genres {
				names = append(names, g.Name)
			}
			if want := []string{"Fresh (2)", "Norway (2)"}; !slices.Equal(names, want) {
				t.Errorf("genres after Refresh = %q, want %q", names, want)
			}
			if got := calls.Load(); got != 2 {
				t.Errorf("requests = %d, want 2", got)
			}
		})
	}
}

// The region cache belongs to one country. When the home country changes, the
// next browse must fetch the regions of the new country.
func TestHomeRegionsFollowTheHomeCountry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/countries"):
			_, _ = w.Write([]byte(`[{"name":"Norway","iso_3166_1":"NO","stationcount":247},` +
				`{"name":"Germany","iso_3166_1":"DE","stationcount":6233}]`))
		case strings.HasSuffix(r.URL.Path, "/states/Norway/"):
			_, _ = w.Write([]byte(`[{"name":"Oslo","country":"Norway","stationcount":11}]`))
		case strings.HasSuffix(r.URL.Path, "/states/Germany/"):
			_, _ = w.Write([]byte(`[{"name":"Bavaria","country":"Germany","stationcount":90}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	installCatalogClient(t, srv.URL)

	p := newPlaceProvider(t, "NO")
	for _, tc := range []struct {
		zone string
		want string
	}{
		{zone: "Europe/Oslo", want: "NO/Oslo"},
		{zone: "Europe/Berlin", want: "DE/Bavaria"},
		{zone: "Europe/Oslo", want: "NO/Oslo"},
	} {
		t.Setenv("TZ", tc.zone)
		if _, err := p.SetLocationConsent(true); err != nil {
			t.Fatalf("SetLocationConsent: %v", err)
		}
		genres, err := p.Genres()
		if err != nil {
			t.Fatalf("Genres: %v", err)
		}
		if len(genres) == 0 || genres[0].ID != tc.want {
			t.Errorf("home %s: genres = %+v, want %s first", tc.zone, genres, tc.want)
		}
	}
}

func TestGenresFetchesStatesWithRawCountryName(t *testing.T) {
	tests := []struct {
		name         string
		code         string
		rawCountry   string
		displayName  string
		wantEscaped  string
		stateName    string
		stationCount int
	}{
		{
			name:         "United States preserves leading article for states query",
			code:         "US",
			rawCountry:   "The United States Of America",
			displayName:  "United States Of America",
			wantEscaped:  "/json/states/The%20United%20States%20Of%20America/",
			stateName:    "California",
			stationCount: 420,
		},
		{
			name:         "Netherlands preserves leading article for states query",
			code:         "NL",
			rawCountry:   "The Netherlands",
			displayName:  "Netherlands",
			wantEscaped:  "/json/states/The%20Netherlands/",
			stateName:    "Noord-Holland",
			stationCount: 180,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotStatesPath string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.HasSuffix(r.URL.Path, "/countries"):
					_ = json.NewEncoder(w).Encode([]Country{
						{Name: tt.rawCountry, Code: tt.code, StationCount: 1000},
					})
				case strings.Contains(r.URL.Path, "/states/"):
					gotStatesPath = r.URL.EscapedPath()
					if gotStatesPath == tt.wantEscaped {
						_ = json.NewEncoder(w).Encode([]State{
							{Name: tt.stateName, Country: tt.rawCountry, StationCount: tt.stationCount},
						})
						return
					}
					_ = json.NewEncoder(w).Encode([]State{})
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			installCatalogClient(t, srv.URL)

			p := newPlaceProvider(t, tt.code)
			genres, err := p.Genres()
			if err != nil {
				t.Fatalf("Genres: %v", err)
			}
			if gotStatesPath != tt.wantEscaped {
				t.Fatalf("states request path = %q, want %q", gotStatesPath, tt.wantEscaped)
			}
			if len(genres) != 2 {
				t.Fatalf("genres = %+v, want state and country rows", genres)
			}
			if genres[0].ID != tt.code+"/"+tt.stateName || genres[0].Group != tt.displayName {
				t.Errorf("state genre = %+v, want ID %q and Group %q", genres[0], tt.code+"/"+tt.stateName, tt.displayName)
			}
			wantCountryLabel := tt.displayName + " (1000)"
			if genres[1].ID != tt.code || genres[1].Name != wantCountryLabel {
				t.Errorf("country genre = %+v, want ID %q and Name %q", genres[1], tt.code, wantCountryLabel)
			}
		})
	}
}
