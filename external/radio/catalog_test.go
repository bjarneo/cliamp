package radio

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/httpclient"
)

type hostRewriter struct {
	target *url.URL
	rt     http.RoundTripper
}

func (h hostRewriter) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = h.target.Scheme
	clone.URL.Host = h.target.Host
	clone.Host = h.target.Host
	return h.rt.RoundTrip(clone)
}

func installCatalogClient(t *testing.T, serverURL string) {
	t.Helper()
	oldCatalog := catalogClient
	oldChannel := channelClient
	c := testHTTPClient(t, serverURL)
	catalogClient = c
	channelClient = c
	t.Cleanup(func() {
		catalogClient = oldCatalog
		channelClient = oldChannel
	})
}

func testHTTPClient(t *testing.T, serverURL string) *http.Client {
	t.Helper()
	u, err := url.Parse(serverURL)
	if err != nil {
		t.Fatalf("parse server URL: %v", err)
	}
	return &http.Client{
		Timeout:   5 * time.Second,
		Transport: hostRewriter{target: u, rt: http.DefaultTransport},
	}
}

func TestStationsSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/stations/search" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if got := r.URL.Query().Get("name"); got != "jazz" {
			t.Errorf("name = %q, want jazz", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"name":"Jazz FM","url_resolved":"https://jazz.example/stream","country":"UK","countrycode":"GB","bitrate":128}]`))
	}))
	defer srv.Close()
	installCatalogClient(t, srv.URL)

	stations, err := Stations(StationQuery{Name: "jazz", Limit: 10})
	if err != nil {
		t.Fatalf("Stations: %v", err)
	}
	if len(stations) != 1 {
		t.Fatalf("got %d stations, want 1", len(stations))
	}
	got := stations[0]
	if got.Name != "Jazz FM" || got.URL != "https://jazz.example/stream" {
		t.Errorf("station = %+v", got)
	}
	if got.Bitrate != 128 || got.CountryCode != "GB" {
		t.Errorf("station = %+v, want bitrate 128 and country code GB", got)
	}
}

func TestBodyTooLarge(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name  string
		limit int
		fetch func(srv *httptest.Server) error
	}{
		{name: "stations", limit: maxCatalogBody, fetch: func(*httptest.Server) error {
			_, err := Stations(StationQuery{Name: "jazz"})
			return err
		}},
		{name: "channels", limit: maxChannelsBody, fetch: func(srv *httptest.Server) error {
			_, err := fetchChannels(ctx, srv.Client(), srv.URL)
			return err
		}},
		{name: "channel tracks", limit: maxChannelTracksBody, fetch: func(srv *httptest.Server) error {
			_, err := fetchChannelTracks(ctx, srv.Client(), srv.URL)
			return err
		}},
		{name: "track statistics", limit: maxStatsBody, fetch: func(*httptest.Server) error {
			_, err := FetchTrackStatistics(ctx)
			return err
		}},
		{name: "statistics", limit: maxStatsBody, fetch: func(srv *httptest.Server) error {
			_, _, err := fetchStatistics(ctx, srv.Client(), srv.URL)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("[" + strings.Repeat(" ", tt.limit) + "]"))
			}))
			defer srv.Close()
			installCatalogClient(t, srv.URL)

			if err := tt.fetch(srv); !errors.Is(err, httpclient.ErrTooLarge) {
				t.Fatalf("error = %v, want httpclient.ErrTooLarge", err)
			}
		})
	}
}

func TestStationsHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer srv.Close()
	installCatalogClient(t, srv.URL)

	if _, err := Stations(StationQuery{Name: "jazz"}); err == nil {
		t.Error("Stations should return an error on 500")
	}
}

func TestStationsInvalidJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{not valid`))
	}))
	defer srv.Close()
	installCatalogClient(t, srv.URL)

	if _, err := Stations(StationQuery{Name: "x"}); err == nil {
		t.Error("Stations should error on invalid JSON")
	}
}

func TestStationByUUID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/stations/byuuid/uuid-1" {
			t.Errorf("path = %q, want byuuid", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"stationuuid":"uuid-1","name":"Power FM","url_resolved":"https://new.example/live","homepage":"https://power.example/"}]`))
	}))
	defer srv.Close()
	installCatalogClient(t, srv.URL)

	got, ok, err := StationByUUID(context.Background(), "uuid-1")
	if err != nil || !ok {
		t.Fatalf("StationByUUID = %+v, %v, %v", got, ok, err)
	}
	if got.StationUUID != "uuid-1" || got.URL != "https://new.example/live" {
		t.Fatalf("StationByUUID = %+v", got)
	}
}

func TestFindStationMatchesHomepageIncludingBrokenEntries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("hidebroken"); got != "false" {
			t.Errorf("hidebroken = %q, want false", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"stationuuid":"uuid-other","name":"Power FM","url_resolved":"https://other.example/live","homepage":"https://other.example/"},
			{"stationuuid":"uuid-1","name":"Power FM","url_resolved":"https://new.example/live","homepage":"https://power.example/"}
		]`))
	}))
	defer srv.Close()
	installCatalogClient(t, srv.URL)

	got, ok, err := FindStation(context.Background(), CatalogStation{Name: "Power FM", Homepage: "https://power.example/"})
	if err != nil || !ok {
		t.Fatalf("FindStation = %+v, %v, %v", got, ok, err)
	}
	if got.StationUUID != "uuid-1" {
		t.Fatalf("StationUUID = %q, want uuid-1", got.StationUUID)
	}
}

func TestFindStationNeedsAUniqueMatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"stationuuid":"a","name":"Power FM","url_resolved":"https://a.example/live"},
			{"stationuuid":"b","name":"Power FM","url_resolved":"https://b.example/live"}
		]`))
	}))
	defer srv.Close()
	installCatalogClient(t, srv.URL)

	if got, ok, err := FindStation(context.Background(), CatalogStation{Name: "Power FM"}); err != nil || ok {
		t.Fatalf("FindStation = %+v, %v, %v; want no match", got, ok, err)
	}
}

func TestFindStationPrefersAWorkingDuplicate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"stationuuid":"old","name":"Power FM","url_resolved":"https://old.example/live","homepage":"https://power.example/","lastcheckok":0},
			{"stationuuid":"new","name":"Power FM","url_resolved":"https://new.example/live","homepage":"https://power.example/","lastcheckok":1}
		]`))
	}))
	defer srv.Close()
	installCatalogClient(t, srv.URL)

	got, ok, err := FindStation(context.Background(), CatalogStation{
		Name: "Power FM", URL: "https://old.example/live", Homepage: "https://power.example/",
	})
	if err != nil || !ok {
		t.Fatalf("FindStation = %+v, %v, %v", got, ok, err)
	}
	if got.URL != "https://new.example/live" {
		t.Fatalf("URL = %q, want the working duplicate", got.URL)
	}
}

func TestFindStationWithoutAHomepageStaysInTheCountry(t *testing.T) {
	const (
		uk    = `{"stationuuid":"uk","name":"Classic FM","url_resolved":"https://uk.example/new","country":"The United Kingdom","countrycode":"GB","lastcheckok":1}`
		ukOld = `{"stationuuid":"uk-old","name":"Classic FM","url_resolved":"https://uk.example/old","country":"The United Kingdom","countrycode":"GB"}`
		za    = `{"stationuuid":"za","name":"Classic FM","url_resolved":"https://za.example/live","country":"South Africa","countrycode":"ZA","lastcheckok":1}`
	)
	byCode := CatalogStation{Name: "Classic FM", URL: "https://uk.example/old", Country: "The United Kingdom", CountryCode: "GB"}
	// Favorites from before version 3.0 hold the country name and no code.
	byName := byCode
	byName.CountryCode = ""
	unknown := byName
	unknown.Country = ""

	for _, tc := range []struct {
		name      string
		want      CatalogStation
		directory string
		uuid      string // empty when no station may match
	}{
		{name: "code picks the country", want: byCode, directory: za + "," + uk, uuid: "uk"},
		{name: "name picks the country", want: byName, directory: za + "," + uk, uuid: "uk"},
		{name: "code rejects another country", want: byCode, directory: za},
		{name: "name rejects another country", want: byName, directory: za},
		{name: "unknown country rejects a known one", want: unknown, directory: za},
		{name: "a working duplicate is not the same station", want: byCode, directory: ukOld + "," + uk},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var query url.Values
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query = r.URL.Query()
				_, _ = w.Write([]byte("[" + tc.directory + "]"))
			}))
			defer srv.Close()
			installCatalogClient(t, srv.URL)

			got, ok, err := FindStation(context.Background(), tc.want)
			if err != nil {
				t.Fatalf("FindStation: %v", err)
			}
			if ok != (tc.uuid != "") || got.StationUUID != tc.uuid {
				t.Errorf("FindStation = %q, %v; want %q", got.StationUUID, ok, tc.uuid)
			}
			// A partial name search can hide a second match behind its limit.
			if query.Get("nameExact") != "true" || query.Get("countrycode") != tc.want.CountryCode {
				t.Errorf("query = %v, want the exact name and country code %q", query, tc.want.CountryCode)
			}
		})
	}
}
