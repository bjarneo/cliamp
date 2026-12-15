package plex

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/playlist"
)

const (
	stationTestURL   = "http://plex.test:32400"
	stationTestToken = "secret-station-token"
	randomAlbumRadio = prefixStation + "/library/sections/3/stations/3"
)

// fakeTransport answers the package's API calls with rt instead of a server.
func fakeTransport(t *testing.T, rt http.RoundTripper) {
	t.Helper()
	old := apiClient.Transport
	apiClient.Transport = rt
	t.Cleanup(func() { apiClient.Transport = old })
}

func jsonResponse(r *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     strconv.Itoa(status) + " " + http.StatusText(status),
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    r,
	}
}

// stationPlex is a fake server with the music libraries Music (3) and Jazz
// (4), their stations and play queues. It counts the play queues started.
type stationPlex struct {
	t         *testing.T
	hubStatus int   // status of the station hubs, 200 when zero
	queueErr  error // when set, reading a play queue fails
	// centerFirst makes a continuation window start with its center item.
	centerFirst bool
	// noItemIDs makes the play queue items come without a playQueueItemID.
	noItemIDs bool
	queues    int
	hubs      int // station hub requests
}

func (s *stationPlex) RoundTrip(r *http.Request) (*http.Response, error) {
	if got := r.Header.Get("X-Plex-Token"); got != stationTestToken {
		s.t.Errorf("%s %s: token header = %q", r.Method, r.URL.Path, got)
	}
	if strings.Contains(r.URL.String(), stationTestToken) {
		s.t.Errorf("%s %s: the URL carries the token", r.Method, r.URL.Path)
	}
	q := r.URL.Query()
	switch {
	case r.URL.Path == "/identity":
		return jsonResponse(r, 200, `{"MediaContainer":{"machineIdentifier":"`+testServerID+`"}}`), nil
	case r.URL.Path == "/playlists":
		return jsonResponse(r, 200, `{"MediaContainer":{"Metadata":[{"ratingKey":"5","title":"Mix","playlistType":"audio","leafCount":2}]}}`), nil
	case r.URL.Path == "/library/sections":
		return jsonResponse(r, 200, `{"MediaContainer":{"Directory":[
			{"key":"3","type":"artist","title":"Music"},
			{"key":"4","type":"artist","title":"Jazz"}
		]}}`), nil
	case strings.HasSuffix(r.URL.Path, "/all"):
		return jsonResponse(r, 200, `{"MediaContainer":{"totalSize":1,"Metadata":[{"ratingKey":"1","title":"Album","parentTitle":"Artist","leafCount":1}]}}`), nil
	case r.URL.Path == "/hubs/sections/3":
		s.hubs++
		if s.hubStatus != 0 {
			return jsonResponse(r, s.hubStatus, ""), nil
		}
		if q.Get("includeStations") != "1" {
			s.t.Errorf("hubs request lacks includeStations=1: %s", r.URL.RawQuery)
		}
		return jsonResponse(r, 200, `{"MediaContainer":{"Hub":[
			{"type":"album","Metadata":[
				{"key":"/library/metadata/1","title":"Album"},
				{"key":"/library/sections/3/albums","title":"Not a station"}
			]},
			{"type":"station","Metadata":[
				{"key":"/library/sections/3/stations/1","title":"Library Radio"},
				{"key":"/library/sections/3/stations/8","title":"Deep Cuts Radio"},
				{"key":"/library/sections/3/stations/3","title":"Random Album Radio"},
				{"key":"/somewhere/else","title":"Foreign key"},
				{"key":"/library/sections/3/stations/9","title":""}
			]}
		]}}`), nil
	case r.URL.Path == "/hubs/sections/4":
		s.hubs++
		return jsonResponse(r, 200, `{"MediaContainer":{"Hub":[{"type":"station","Metadata":[
			{"key":"/library/sections/4/stations/1","title":"Library Radio"}
		]}]}}`), nil
	case r.Method == http.MethodPost && r.URL.Path == "/playQueues":
		if got, want := q.Get("uri"), "server://"+testServerID+"/com.plexapp.plugins.library/library/sections/3/stations/3"; got != want {
			s.t.Errorf("play queue uri = %q, want %q", got, want)
		}
		if got := q.Get("type"); got != "audio" {
			s.t.Errorf("play queue type = %q, want audio", got)
		}
		s.queues++
		return jsonResponse(r, 200, fmt.Sprintf(`{"MediaContainer":{"playQueueID":%d}}`, 3300+s.queues)), nil
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/playQueues/"):
		if s.queueErr != nil {
			return nil, s.queueErr
		}
		if got, want := r.URL.Path, "/playQueues/"+strconv.Itoa(3300+s.queues); got != want {
			s.t.Errorf("play queue path = %q, want %q", got, want)
		}
		// The first window holds the items 100*queue and the one after it.
		// A continuation window holds the two items after its center.
		wantWindow, first := strconv.Itoa(stationBatch-1), 100*s.queues
		var items []string
		if center := q.Get("center"); center != "" {
			if q.Get("includeBefore") != "0" || q.Get("includeAfter") != "1" {
				s.t.Errorf("continuation query = %s, want includeBefore=0 and includeAfter=1", r.URL.RawQuery)
			}
			wantWindow = strconv.Itoa(stationBatch)
			first, _ = strconv.Atoi(center)
			if s.centerFirst {
				items = append(items, stationItem(first))
			}
			first++
		}
		if got := q.Get("window"); got != wantWindow {
			s.t.Errorf("window = %q, want %s", got, wantWindow)
		}
		items = append(items, stationItem(first), stationItem(first+1))
		if s.noItemIDs {
			for i := range items {
				items[i] = strings.Replace(items[i], `"playQueueItemID":`, `"other":`, 1)
			}
		}
		return jsonResponse(r, 200, `{"MediaContainer":{"Metadata":[`+strings.Join(items, ",")+`]}}`), nil
	}
	s.t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
	return jsonResponse(r, 404, ""), nil
}

// stationItem is the play queue item n. Its track has the ratingKey 7<n>.
func stationItem(n int) string {
	return fmt.Sprintf(`{"ratingKey":"7%d","title":"Song","grandparentTitle":"Band","duration":1000,"playQueueItemID":%d,"Media":[{"Part":[{"key":"/library/parts/7/file.flac"}]}]}`, n, n)
}

func newStationProvider(t *testing.T, s *stationPlex, libraries ...string) *Provider {
	t.Helper()
	s.t = t
	fakeTransport(t, s)
	return newProvider(NewClient(stationTestURL, stationTestToken, libraries...))
}

func trackPaths(tracks []playlist.Track) []string {
	paths := make([]string, len(tracks))
	for i, track := range tracks {
		paths[i] = track.Path
	}
	return paths
}

func stationPath(item int) string {
	return TrackURIPrefix + testServerID + ":7" + strconv.Itoa(item)
}

func TestProviderStationLists(t *testing.T) {
	tests := []struct {
		name      string
		stations  []string
		libraries []string
		hubStatus int
		want      []string
	}{
		{name: "all by default", libraries: []string{"Music"},
			want: []string{"Library Radio", "Deep Cuts Radio", "Random Album Radio"}},
		{name: "picked in setting order", libraries: []string{"Music"},
			stations: []string{"random album radio", "Library Radio", "Missing"},
			want:     []string{"Random Album Radio", "Library Radio"}},
		{name: "empty setting shows none", libraries: []string{"Music"}, stations: []string{}},
		{name: "unreadable hubs are skipped", libraries: []string{"Music"}, hubStatus: http.StatusNotFound},
		{name: "one unreadable library keeps the others", hubStatus: http.StatusNotFound,
			want: []string{"Library Radio · Jazz"}},
		{name: "only the selected library", libraries: []string{"jazz"}, want: []string{"Library Radio"}},
		{name: "library name with several libraries", stations: []string{"Library Radio"},
			want: []string{"Library Radio · Music", "Library Radio · Jazz"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newStationProvider(t, &stationPlex{hubStatus: tt.hubStatus}, tt.libraries...)
			p.stations = tt.stations
			lists, err := p.Playlists()
			if err != nil {
				t.Fatalf("Playlists: %v", err)
			}
			var got, sections []string
			for _, l := range lists {
				if !slices.Contains(sections, l.Section) {
					sections = append(sections, l.Section)
				}
				if l.Section != sectionRadio {
					continue
				}
				got = append(got, l.Name)
				if !strings.HasPrefix(l.ID, prefixStation+stationKeyPrefix) {
					t.Errorf("station ID %q lacks the prefix", l.ID)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("stations = %v, want %v", got, tt.want)
			}
			wantSections := []string{sectionPlaylists, sectionRadio, sectionAlbums}
			if len(tt.want) == 0 {
				wantSections = []string{sectionPlaylists, sectionAlbums}
			}
			if !slices.Equal(sections, wantSections) {
				t.Fatalf("sections = %v, want %v", sections, wantSections)
			}
		})
	}
}

func TestNewFromConfigKeepsStations(t *testing.T) {
	p := NewFromConfig(config.PlexConfig{URL: stationTestURL, Token: stationTestToken, Stations: []string{}})
	if p.stations == nil || len(p.stations) != 0 {
		t.Fatalf("stations = %#v, want an empty list that is not nil", p.stations)
	}
}

// A station is a new play queue on each load, so it is never cached.
func TestProviderStationTracksStartFreshQueues(t *testing.T) {
	server := &stationPlex{}
	p := newStationProvider(t, server)

	first, err := p.Tracks(randomAlbumRadio)
	if err != nil {
		t.Fatalf("Tracks: %v", err)
	}
	second, err := p.Tracks(randomAlbumRadio)
	if err != nil {
		t.Fatalf("second Tracks: %v", err)
	}
	if server.queues != 2 {
		t.Fatalf("play queues started = %d, want 2", server.queues)
	}
	if got, want := trackPaths(first), []string{stationPath(100), stationPath(101)}; !slices.Equal(got, want) {
		t.Fatalf("first load = %v, want %v", got, want)
	}
	if got, want := trackPaths(second), []string{stationPath(200), stationPath(201)}; !slices.Equal(got, want) {
		t.Fatalf("second load = %v, want %v", got, want)
	}
	if !first[0].Stream || first[0].Artist != "Band" {
		t.Fatalf("station track = %+v, want a stream by Band", first[0])
	}
}

func TestProviderStationRefusesForeignKey(t *testing.T) {
	server := &stationPlex{}
	p := newStationProvider(t, server)
	if _, err := p.Tracks(prefixStation + "/playQueues/1"); err == nil {
		t.Fatal("Tracks accepted a station key outside the library sections")
	}
	if server.queues != 0 {
		t.Fatalf("play queues started = %d, want 0", server.queues)
	}
}

// The empty stations setting asks the server for no stations.
func TestProviderEmptyStationsSettingSendsNoRequest(t *testing.T) {
	server := &stationPlex{}
	p := newStationProvider(t, server)
	p.stations = []string{}
	if _, err := p.Playlists(); err != nil {
		t.Fatalf("Playlists: %v", err)
	}
	if server.hubs != 0 {
		t.Fatalf("station hub requests = %d, want 0", server.hubs)
	}
}

// The last track of a station batch carries the mark that continues the same
// server play queue. The same song without the mark, as in an album or a
// playlist, continues nothing.
func TestProviderStationContinuesAfterLastTrack(t *testing.T) {
	tests := []struct {
		name        string
		centerFirst bool
	}{
		{name: "window starts after the center"},
		{name: "window starts with the center", centerFirst: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := &stationPlex{centerFirst: tt.centerFirst}
			p := newStationProvider(t, server)
			batch, err := p.Tracks(randomAlbumRadio)
			if err != nil {
				t.Fatalf("Tracks: %v", err)
			}
			last := batch[len(batch)-1]
			if !p.CanContinueAfter(last) || p.CanContinueAfter(batch[0]) {
				t.Fatal("CanContinueAfter does not single out the last track of the batch")
			}
			if got, want := last.Meta(metaPlayQueue), "3301:101"; got != want {
				t.Fatalf("mark = %q, want %q", got, want)
			}
			if p.CanContinueAfter(playlist.Track{Path: last.Path}) {
				t.Fatal("the same song without the mark continues a station")
			}

			next, err := p.ContinueAfter(context.Background(), last)
			if err != nil {
				t.Fatalf("ContinueAfter: %v", err)
			}
			if got, want := trackPaths(next), []string{stationPath(102), stationPath(103)}; !slices.Equal(got, want) {
				t.Fatalf("next batch = %v, want %v", got, want)
			}
			if server.queues != 1 {
				t.Fatalf("play queues started = %d, want 1: a continuation uses the same queue", server.queues)
			}
			if p.CanContinueAfter(next[0]) || !p.CanContinueAfter(next[1]) {
				t.Fatal("the new batch does not continue after its last track only")
			}
		})
	}
}

func TestPlayQueueMark(t *testing.T) {
	path := stationPath(101)
	tests := []struct {
		name  string
		path  string
		mark  string
		queue int
		item  int
		ok    bool
	}{
		{name: "mark", path: path, mark: "3301:101", queue: 3301, item: 101, ok: true},
		{name: "no mark", path: path},
		{name: "no item", path: path, mark: "3301"},
		{name: "not numbers", path: path, mark: "a:b"},
		{name: "zero queue", path: path, mark: "0:101"},
		{name: "zero item", path: path, mark: "3301:0"},
		{name: "negative", path: path, mark: "-1:101"},
		{name: "not a plex track", path: "/music/a.flac", mark: "3301:101"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			track := playlist.Track{Path: tt.path}
			if tt.mark != "" {
				track.ProviderMeta = map[string]string{metaPlayQueue: tt.mark}
			}
			queue, item, ok := playQueueMark(track)
			if queue != tt.queue || item != tt.item || ok != tt.ok {
				t.Fatalf("playQueueMark = %d, %d, %v; want %d, %d, %v", queue, item, ok, tt.queue, tt.item, tt.ok)
			}
		})
	}
}

// A play queue whose items name no item ID cannot be continued, so its
// tracks play as a plain list.
func TestProviderStationWithoutItemIDsDoesNotContinue(t *testing.T) {
	p := newStationProvider(t, &stationPlex{noItemIDs: true})
	batch, err := p.Tracks(randomAlbumRadio)
	if err != nil {
		t.Fatalf("Tracks: %v", err)
	}
	if len(batch) != 2 {
		t.Fatalf("batch = %v, want 2 tracks", trackPaths(batch))
	}
	for _, track := range batch {
		if p.CanContinueAfter(track) {
			t.Fatalf("%s continues without an item ID", track.Path)
		}
	}
}

// A failed continuation changes nothing, so starting the track again asks
// again. The caller's context reaches the request.
func TestProviderStationContinueFailureCanRetry(t *testing.T) {
	server := &stationPlex{}
	p := newStationProvider(t, server)
	batch, err := p.Tracks(randomAlbumRadio)
	if err != nil {
		t.Fatalf("Tracks: %v", err)
	}
	last := batch[len(batch)-1]

	server.queueErr = errors.New("network down")
	_, err = p.ContinueAfter(context.Background(), last)
	if err == nil {
		t.Fatal("ContinueAfter succeeded without a network")
	}
	if !p.CanContinueAfter(last) {
		t.Fatal("a failed continuation dropped the mark")
	}

	server.queueErr = nil
	next, err := p.ContinueAfter(context.Background(), last)
	if err != nil || len(next) != 2 {
		t.Fatalf("retry = %v, %v; want the next batch", trackPaths(next), err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fakeTransport(t, roundTripContext(func(r *http.Request) (*http.Response, error) {
		if r.Context().Err() == nil {
			t.Errorf("%s runs without the caller's context", r.URL.Path)
		}
		return nil, r.Context().Err()
	}))
	if _, err := p.ContinueAfter(ctx, last); err == nil {
		t.Fatal("ContinueAfter ignored a cancelled context")
	}
}

// roundTripContext is a transport made of one function.
type roundTripContext func(*http.Request) (*http.Response, error)

func (f roundTripContext) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
