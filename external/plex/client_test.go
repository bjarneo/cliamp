package plex

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/playlist"
)

// newTestClient returns a Client pointed at the given test server.
func newTestClient(srv *httptest.Server) *Client {
	return NewClient(srv.URL, "test-token")
}

func TestPing_OK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Token") != "test-token" {
			t.Errorf("expected X-Plex-Token header, got %q", r.Header.Get("X-Plex-Token"))
		}
		if r.URL.Query().Get("X-Plex-Token") != "" {
			t.Errorf("X-Plex-Token must not appear in query, got %q", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"MediaContainer":{"friendlyName":"My Plex"}}`))
	}))
	defer srv.Close()

	if err := newTestClient(srv).Ping(); err != nil {
		t.Fatalf("Ping() unexpected error: %v", err)
	}
}

func TestPing_Unauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	err := newTestClient(srv).Ping()
	if err == nil {
		t.Fatal("Ping() expected error on 401, got nil")
	}
	if !strings.Contains(err.Error(), "token invalid") {
		t.Errorf("expected 'token invalid' in error, got %q", err.Error())
	}
}

func TestPing_ServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	err := newTestClient(srv).Ping()
	if err == nil {
		t.Fatal("Ping() expected error on 500, got nil")
	}
}

func TestMusicSections_FiltersByType(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{
			"MediaContainer": {
				"Directory": [
					{"key": "1", "type": "artist", "title": "Music"},
					{"key": "2", "type": "movie",  "title": "Movies"},
					{"key": "3", "type": "artist", "title": "Jazz"}
				]
			}
		}`))
	}))
	defer srv.Close()

	sections, err := newTestClient(srv).MusicSections()
	if err != nil {
		t.Fatalf("MusicSections() error: %v", err)
	}
	if len(sections) != 2 {
		t.Fatalf("expected 2 music sections, got %d", len(sections))
	}
	if sections[0].Key != "1" || sections[0].Title != "Music" {
		t.Errorf("unexpected section[0]: %+v", sections[0])
	}
	if sections[1].Key != "3" || sections[1].Title != "Jazz" {
		t.Errorf("unexpected section[1]: %+v", sections[1])
	}
}

func TestMusicSections_Empty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"MediaContainer":{"Directory":[{"key":"1","type":"movie","title":"Movies"}]}}`))
	}))
	defer srv.Close()

	sections, err := newTestClient(srv).MusicSections()
	if err != nil {
		t.Fatalf("MusicSections() unexpected error: %v", err)
	}
	if len(sections) != 0 {
		t.Errorf("expected 0 music sections, got %d", len(sections))
	}
}

func TestMusicSections_LibraryFilter(t *testing.T) {
	serverJSON := `{"MediaContainer":{"Directory":[
		{"key":"1","type":"artist","title":"Music"},
		{"key":"2","type":"artist","title":"Jazz"},
		{"key":"3","type":"artist","title":"Classical"}
	]}}`

	tests := []struct {
		name       string
		libraries  []string
		wantLen    int
		wantTitles []string
		wantKeys   []string
	}{
		{
			name:       "filter to subset",
			libraries:  []string{"Jazz", "Classical"},
			wantLen:    2,
			wantTitles: []string{"Jazz", "Classical"},
		},
		{
			name:      "case-insensitive match",
			libraries: []string{"MUSIC"},
			wantLen:   1,
			wantKeys:  []string{"1"},
		},
		{
			name:      "no match returns empty",
			libraries: []string{"DoesNotExist"},
			wantLen:   0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(serverJSON))
			}))
			defer srv.Close()

			sections, err := NewClient(srv.URL, "test-token", tt.libraries...).MusicSections()
			if err != nil {
				t.Fatalf("MusicSections() error: %v", err)
			}
			if len(sections) != tt.wantLen {
				t.Fatalf("got %d sections, want %d: %v", len(sections), tt.wantLen, sections)
			}
			for i, title := range tt.wantTitles {
				if sections[i].Title != title {
					t.Errorf("sections[%d].Title = %q, want %q", i, sections[i].Title, title)
				}
			}
			for i, key := range tt.wantKeys {
				if sections[i].Key != key {
					t.Errorf("sections[%d].Key = %q, want %q", i, sections[i].Key, key)
				}
			}
		})
	}
}

func TestAlbums_RequestsType9(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("type") != "9" {
			t.Errorf("expected type=9 in request, got %q", r.URL.Query().Get("type"))
		}
		if !strings.HasSuffix(r.URL.Path, "/library/sections/3/all") {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{
			"MediaContainer": {
				"totalSize": 2,
				"Metadata": [
					{
						"ratingKey": "456",
						"title": "Kind of Blue",
						"parentTitle": "Miles Davis",
						"year": 1959,
						"leafCount": 5
					},
					{
						"ratingKey": "457",
						"title": "Bitches Brew",
						"parentTitle": "Miles Davis",
						"year": 1970,
						"leafCount": 4
					}
				]
			}
		}`))
	}))
	defer srv.Close()

	albums, err := newTestClient(srv).Albums("3")
	if err != nil {
		t.Fatalf("Albums() error: %v", err)
	}
	if len(albums) != 2 {
		t.Fatalf("expected 2 albums, got %d", len(albums))
	}
	a := albums[0]
	if a.RatingKey != "456" || a.Title != "Kind of Blue" || a.ArtistName != "Miles Davis" || a.Year != 1959 || a.TrackCount != 5 {
		t.Errorf("unexpected album[0]: %+v", a)
	}
}

func TestAlbums_Paginates(t *testing.T) {
	seenStarts := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := r.URL.Query().Get("X-Plex-Container-Start")
		seenStarts[start] = true
		w.Header().Set("Content-Type", "application/json")
		switch start {
		case "0", "":
			// Two albums for a page of 300: the server returned fewer
			// items than were asked for, which is the case that used to
			// make the loop skip straight past the remainder.
			w.Write([]byte(`{"MediaContainer":{"totalSize":3,"Metadata":[{"ratingKey":"1","title":"A","parentTitle":"Art","year":2000,"leafCount":1},{"ratingKey":"2","title":"B","parentTitle":"Art","year":2001,"leafCount":2}]}}`))
		case "2":
			w.Write([]byte(`{"MediaContainer":{"totalSize":3,"Metadata":[{"ratingKey":"3","title":"C","parentTitle":"Art","year":2002,"leafCount":3}]}}`))
		default:
			t.Errorf("unexpected start %q", start)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	albums, err := newTestClient(srv).Albums("1")
	if err != nil {
		t.Fatalf("Albums() error: %v", err)
	}
	if len(albums) != 3 {
		t.Fatalf("expected 3 albums, got %d", len(albums))
	}
	if albums[2].Title != "C" || albums[2].TrackCount != 3 {
		t.Errorf("unexpected albums[2]: %+v", albums[2])
	}
	if !seenStarts["0"] || !seenStarts["2"] {
		t.Errorf("expected pagination to hit starts 0 and 2, got %v", seenStarts)
	}
}

func TestAlbums_PaginatesWithoutTotalSize(t *testing.T) {
	var starts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := r.URL.Query().Get("X-Plex-Container-Start")
		starts = append(starts, start)
		w.Header().Set("Content-Type", "application/json")
		switch start {
		case "0", "":
			w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"1","title":"A"}]}}`))
		case "1":
			w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"2","title":"B"}]}}`))
		case "2":
			w.Write([]byte(`{"MediaContainer":{"Metadata":[]}}`))
		default:
			t.Errorf("unexpected start %q", start)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	albums, err := newTestClient(srv).Albums("1")
	if err != nil {
		t.Fatalf("Albums() error: %v", err)
	}
	if len(albums) != 2 {
		t.Fatalf("expected 2 albums, got %d", len(albums))
	}
	wantStarts := []string{"0", "1", "2"}
	if !slices.Equal(starts, wantStarts) {
		t.Fatalf("starts = %v, want %v", starts, wantStarts)
	}
}

func TestAlbums_StopsWhenTotalSizeReached(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"MediaContainer":{"totalSize":1,"Metadata":[{"ratingKey":"1","title":"A"}]}}`))
	}))
	defer srv.Close()

	albums, err := newTestClient(srv).Albums("1")
	if err != nil {
		t.Fatalf("Albums() error: %v", err)
	}
	if len(albums) != 1 {
		t.Fatalf("expected 1 album, got %d", len(albums))
	}
	if calls != 1 {
		t.Fatalf("expected 1 API call once totalSize was reached, got %d", calls)
	}
}

func TestPlaylists_FiltersAudio(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/playlists") {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{
			"MediaContainer": {
				"Metadata": [
					{"ratingKey":"1","title":"GOOD","smart":true,"playlistType":"audio","leafCount":3,"duration":600000},
					{"ratingKey":"2","title":"drums","smart":false,"playlistType":"audio","leafCount":28,"duration":6000000},
					{"ratingKey":"3","title":"Home Movies","smart":false,"playlistType":"video","leafCount":4,"duration":12000000}
				]
			}
		}`))
	}))
	defer srv.Close()

	playlists, err := newTestClient(srv).Playlists()
	if err != nil {
		t.Fatalf("Playlists() error: %v", err)
	}
	if len(playlists) != 2 {
		t.Fatalf("expected 2 audio playlists, got %d", len(playlists))
	}
	a := playlists[0]
	if a.RatingKey != "1" || a.Title != "GOOD" || !a.Smart || a.TrackCount != 3 || a.DurationSecs != 600 {
		t.Errorf("unexpected playlist[0]: %+v", a)
	}
	b := playlists[1]
	if b.RatingKey != "2" || b.Title != "drums" || b.Smart || b.TrackCount != 28 || b.DurationSecs != 6000 {
		t.Errorf("unexpected playlist[1]: %+v", b)
	}
}

func TestPlaylistTracks_Paginates(t *testing.T) {
	seenStarts := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/playlists/42/items") {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		start := r.URL.Query().Get("X-Plex-Container-Start")
		size := r.URL.Query().Get("X-Plex-Container-Size")
		if size != "1000" {
			t.Errorf("expected size=1000, got %q", size)
		}
		seenStarts[start] = true
		w.Header().Set("Content-Type", "application/json")
		switch start {
		case "0", "":
			w.Write([]byte(`{"MediaContainer":{"totalSize":3,"Metadata":[{"ratingKey":"1","title":"One","grandparentTitle":"A","parentTitle":"Al","index":1,"duration":1000,"Media":[{"Part":[{"key":"/library/parts/1/1/one.flac"}]}]},{"ratingKey":"2","title":"Two","grandparentTitle":"B","parentTitle":"Alb","index":2,"duration":2000,"Media":[{"Part":[{"key":"/library/parts/2/2/two.flac"}]}]}]}}`))
		case "2":
			w.Write([]byte(`{"MediaContainer":{"totalSize":3,"Metadata":[{"ratingKey":"3","title":"Three","grandparentTitle":"C","parentTitle":"Album","index":3,"duration":3000,"Media":[{"Part":[{"key":"/library/parts/3/3/three.flac"}]}]}]}}`))
		default:
			t.Errorf("unexpected start %q", start)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	tracks, err := newTestClient(srv).PlaylistTracks("42")
	if err != nil {
		t.Fatalf("PlaylistTracks() error: %v", err)
	}
	if len(tracks) != 3 {
		t.Fatalf("expected 3 tracks, got %d", len(tracks))
	}
	if tracks[0].Title != "One" || tracks[0].PartKey != "/library/parts/1/1/one.flac" {
		t.Errorf("unexpected tracks[0]: %+v", tracks[0])
	}
	if tracks[1].Title != "Two" || tracks[1].ArtistName != "B" || tracks[1].Duration != 2000 {
		t.Errorf("unexpected tracks[1]: %+v", tracks[1])
	}
	if tracks[2].Title != "Three" {
		t.Errorf("unexpected tracks[2]: %+v", tracks[2])
	}
	if !seenStarts["0"] || !seenStarts["2"] {
		t.Errorf("expected pagination to hit starts 0 and 2, got %v", seenStarts)
	}
}

func TestPlaylistTracks_PaginatesWithoutTotalSize(t *testing.T) {
	var starts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := r.URL.Query().Get("X-Plex-Container-Start")
		starts = append(starts, start)
		w.Header().Set("Content-Type", "application/json")
		switch start {
		case "0", "":
			w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"1","title":"One"}]}}`))
		case "1":
			w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"2","title":"Two"}]}}`))
		case "2":
			w.Write([]byte(`{"MediaContainer":{"Metadata":[]}}`))
		default:
			t.Errorf("unexpected start %q", start)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	tracks, err := newTestClient(srv).PlaylistTracks("42")
	if err != nil {
		t.Fatalf("PlaylistTracks() error: %v", err)
	}
	if len(tracks) != 2 {
		t.Fatalf("expected 2 tracks, got %d", len(tracks))
	}
	wantStarts := []string{"0", "1", "2"}
	if !slices.Equal(starts, wantStarts) {
		t.Fatalf("starts = %v, want %v", starts, wantStarts)
	}
}

// TestPagingStopsWhenServerIgnoresStart covers a server or proxy that drops
// X-Plex-Container-Start. Each page then repeats the first one, and without
// a totalSize no page ends the loop.
func TestPagingStopsWhenServerIgnoresStart(t *testing.T) {
	albums := func(c *Client) (int, error) {
		got, err := c.Albums("7")
		return len(got), err
	}
	playlistTracks := func(c *Client) (int, error) {
		got, err := c.PlaylistTracks("42")
		return len(got), err
	}
	tests := []struct {
		name      string
		fetch     func(c *Client) (int, error)
		page      func(start int) string // the Metadata items for a start
		total     string                 // the totalSize key, or empty to omit it
		wantItems int
		wantErr   string
		wantCalls int
	}{
		{
			name:      "albums repeat the first page",
			fetch:     albums,
			page:      func(int) string { return `{"ratingKey":"1"},{"ratingKey":"2"}` },
			wantErr:   "plex: section 7 albums: server ignored X-Plex-Container-Start 2",
			wantCalls: 2,
		},
		{
			name:      "albums repeat the first page with a totalSize",
			fetch:     albums,
			page:      func(int) string { return `{"ratingKey":"1"},{"ratingKey":"2"}` },
			total:     `"totalSize":10,`,
			wantErr:   "server ignored X-Plex-Container-Start 2",
			wantCalls: 2,
		},
		{
			name:      "albums stop at the page cap",
			fetch:     albums,
			page:      func(start int) string { return fmt.Sprintf(`{"ratingKey":"%d"}`, start) },
			wantItems: maxPages,
			wantCalls: maxPages,
		},
		{
			name:      "playlist items repeat the first page",
			fetch:     playlistTracks,
			page:      func(int) string { return `{"ratingKey":"1","playlistItemID":11},{"ratingKey":"2","playlistItemID":12}` },
			wantErr:   "plex: playlist 42 items: server ignored X-Plex-Container-Start 2",
			wantCalls: 2,
		},
		{
			name:      "playlist items without entry IDs repeat the first page",
			fetch:     playlistTracks,
			page:      func(int) string { return `{"ratingKey":"1"}` },
			wantErr:   "server ignored X-Plex-Container-Start 1",
			wantCalls: 2,
		},
		{
			name:  "one track at the start of two pages",
			fetch: playlistTracks,
			page: func(start int) string {
				if start > 2 {
					return ""
				}
				return fmt.Sprintf(`{"ratingKey":"1","playlistItemID":%d}`, 100+start)
			},
			wantItems: 3,
			wantCalls: 4,
		},
		{
			name:      "playlist items stop at the page cap",
			fetch:     playlistTracks,
			page:      func(start int) string { return fmt.Sprintf(`{"ratingKey":"%d"}`, start) },
			wantItems: maxPages,
			wantCalls: maxPages,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				start, _ := strconv.Atoi(r.URL.Query().Get("X-Plex-Container-Start"))
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"MediaContainer":{%s"Metadata":[%s]}}`, tt.total, tt.page(start))
			}))
			defer srv.Close()

			n, err := tt.fetch(newTestClient(srv))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatalf("error = %v", err)
			}
			if n != tt.wantItems {
				t.Errorf("items = %d, want %d", n, tt.wantItems)
			}
			if calls != tt.wantCalls {
				t.Errorf("requests = %d, want %d", calls, tt.wantCalls)
			}
		})
	}
}

func TestTracks_MapsAllFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/library/metadata/456/children") {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{
			"MediaContainer": {
				"Metadata": [
					{
						"ratingKey": "789",
						"title": "So What",
						"grandparentTitle": "Miles Davis",
						"parentTitle": "Kind of Blue",
						"year": 1959,
						"index": 1,
						"duration": 565000,
						"Media": [{"Part": [{"key": "/library/parts/100/111/So_What.flac"}]}]
					},
					{
						"ratingKey": "790",
						"title": "Freddie Freeloader",
						"grandparentTitle": "Miles Davis",
						"parentTitle": "Kind of Blue",
						"year": 1959,
						"index": 2,
						"duration": 586000,
						"Media": [{"Part": [{"key": "/library/parts/101/222/Freddie.flac"}]}]
					}
				]
			}
		}`))
	}))
	defer srv.Close()

	tracks, err := newTestClient(srv).Tracks("456")
	if err != nil {
		t.Fatalf("Tracks() error: %v", err)
	}
	if len(tracks) != 2 {
		t.Fatalf("expected 2 tracks, got %d", len(tracks))
	}
	tr := tracks[0]
	if tr.RatingKey != "789" {
		t.Errorf("RatingKey: got %q, want %q", tr.RatingKey, "789")
	}
	if tr.Title != "So What" {
		t.Errorf("Title: got %q, want %q", tr.Title, "So What")
	}
	if tr.ArtistName != "Miles Davis" {
		t.Errorf("ArtistName: got %q, want %q", tr.ArtistName, "Miles Davis")
	}
	if tr.AlbumName != "Kind of Blue" {
		t.Errorf("AlbumName: got %q, want %q", tr.AlbumName, "Kind of Blue")
	}
	if tr.Year != 1959 {
		t.Errorf("Year: got %d, want 1959", tr.Year)
	}
	if tr.TrackNumber != 1 {
		t.Errorf("TrackNumber: got %d, want 1", tr.TrackNumber)
	}
	if tr.Duration != 565000 {
		t.Errorf("Duration: got %d, want 565000", tr.Duration)
	}
	if tr.PartKey != "/library/parts/100/111/So_What.flac" {
		t.Errorf("PartKey: got %q, want /library/parts/100/111/So_What.flac", tr.PartKey)
	}
}

func TestTracks_MissingMedia(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{
			"MediaContainer": {
				"Metadata": [
					{"ratingKey": "1", "title": "Track Without Media", "Media": []}
				]
			}
		}`))
	}))
	defer srv.Close()

	tracks, err := newTestClient(srv).Tracks("42")
	if err != nil {
		t.Fatalf("Tracks() error: %v", err)
	}
	if len(tracks) != 1 {
		t.Fatalf("expected 1 track, got %d", len(tracks))
	}
	if tracks[0].PartKey != "" {
		t.Errorf("expected empty PartKey for track with no media, got %q", tracks[0].PartKey)
	}
}

func TestStreamURL_Format(t *testing.T) {
	c := NewClient("http://192.168.1.10:32400", "mytoken")
	got := c.StreamURL("/library/parts/100/111/file.flac")
	want := "http://192.168.1.10:32400/library/parts/100/111/file.flac?download=1&X-Plex-Token=mytoken"
	if got != want {
		t.Errorf("StreamURL:\n got  %q\n want %q", got, want)
	}
}

func TestStreamURL_TokenEncoded(t *testing.T) {
	c := NewClient("http://192.168.1.10:32400", "tok en+special")
	got := c.StreamURL("/library/parts/1/2/file.mp3")
	if !strings.Contains(got, "X-Plex-Token=tok+en%2Bspecial") {
		t.Errorf("StreamURL token not URL-encoded: %q", got)
	}
}

func TestSearch_UsesTrackHub(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/hubs/search" {
			t.Errorf("expected /hubs/search, got %q", r.URL.Path)
		}
		if r.URL.Query().Get("query") != "Miles Davis" {
			t.Errorf("expected query=Miles Davis, got %q", r.URL.Query().Get("query"))
		}
		if r.URL.Query().Get("limit") != strconv.Itoa(searchHubLimit) {
			t.Errorf("expected limit=%d, got %q", searchHubLimit, r.URL.Query().Get("limit"))
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"MediaContainer":{"Hub":[
			{"type":"album","Metadata":[{"ratingKey":"10","title":"An album"}]},
			{"type":"track","Metadata":[{
				"ratingKey":"11","title":"So What","grandparentTitle":"Miles Davis",
				"parentTitle":"Kind of Blue","index":1,"duration":545000,
				"Media":[{"Part":[{"key":"/library/parts/11/1/file.flac"}]}]}]},
			{"type":"episode","Metadata":[{"ratingKey":"12","title":"An episode"}]}
		]}}`))
	}))
	defer srv.Close()

	tracks, err := newTestClient(srv).Search("Miles Davis")
	if err != nil {
		t.Fatalf("Search() error: %v", err)
	}
	if len(tracks) != 1 {
		t.Fatalf("expected only the track hub's 1 track, got %d: %+v", len(tracks), tracks)
	}
	got := tracks[0]
	if got.RatingKey != "11" || got.Title != "So What" || got.ArtistName != "Miles Davis" ||
		got.AlbumName != "Kind of Blue" || got.PartKey != "/library/parts/11/1/file.flac" {
		t.Errorf("unexpected track: %+v", got)
	}
}

func TestSearch_NoTrackHub(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"MediaContainer":{"Hub":[{"type":"album","Metadata":[{"ratingKey":"10"}]}]}}`))
	}))
	defer srv.Close()

	tracks, err := newTestClient(srv).Search("nothing")
	if err != nil {
		t.Fatalf("Search() error: %v", err)
	}
	if len(tracks) != 0 {
		t.Errorf("expected 0 tracks, got %d", len(tracks))
	}
}

func TestSearch_LibraryFilter(t *testing.T) {
	const searchBody = `{"MediaContainer":{"Hub":[
		{"type":"album","Metadata":[{"ratingKey":"9","title":"Album hit","librarySectionID":2}]},
		{"type":"track","Metadata":[
			{"ratingKey":"1","title":"Music track","librarySectionID":1},
			{"ratingKey":"2","title":"Audiobook track","librarySectionID":2},
			{"ratingKey":"3","title":"Quoted id","librarySectionID":"1"},
			{"ratingKey":"4","title":"No section id"}
		]}
	]}}`
	const sectionsBody = `{"MediaContainer":{"Directory":[
		{"key":"1","type":"artist","title":"Music"},
		{"key":"2","type":"artist","title":"Audiobooks"},
		{"key":"3","type":"movie","title":"Movies"}
	]}}`

	tests := []struct {
		name         string
		libraries    []string
		wantTitles   []string
		wantSections bool
	}{
		{
			name:       "no filter keeps every library",
			wantTitles: []string{"Music track", "Audiobook track", "Quoted id", "No section id"},
		},
		{
			name:         "filter drops tracks from other libraries",
			libraries:    []string{"music"},
			wantTitles:   []string{"Music track", "Quoted id", "No section id"},
			wantSections: true,
		},
		{
			name:         "filter naming two libraries keeps both",
			libraries:    []string{"Music", "Audiobooks"},
			wantTitles:   []string{"Music track", "Audiobook track", "Quoted id", "No section id"},
			wantSections: true,
		},
		{
			name:         "filter matching no library drops every labelled track",
			libraries:    []string{"DoesNotExist"},
			wantTitles:   []string{"No section id"},
			wantSections: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sectionsCalled := false
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/hubs/search":
					w.Write([]byte(searchBody))
				case "/library/sections":
					sectionsCalled = true
					w.Write([]byte(sectionsBody))
				default:
					t.Errorf("unexpected request %q", r.URL.Path)
				}
			}))
			defer srv.Close()

			tracks, err := NewClient(srv.URL, "test-token", tt.libraries...).Search("anything")
			if err != nil {
				t.Fatalf("Search() error: %v", err)
			}
			var got []string
			for _, tr := range tracks {
				got = append(got, tr.Title)
			}
			if !slices.Equal(got, tt.wantTitles) {
				t.Errorf("titles = %q, want %q", got, tt.wantTitles)
			}
			if sectionsCalled != tt.wantSections {
				t.Errorf("/library/sections requested = %v, want %v", sectionsCalled, tt.wantSections)
			}
		})
	}
}

func TestSearch_EmptyQueryNoRequest(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	tracks, err := newTestClient(srv).Search("")
	if err != nil {
		t.Fatalf("Search(\"\") unexpected error: %v", err)
	}
	if tracks != nil {
		t.Errorf("expected nil tracks for empty query, got %v", tracks)
	}
	if called {
		t.Error("Search(\"\") should not make an HTTP request")
	}
}

func TestRequestHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "application/json" {
			t.Errorf("expected Accept: application/json, got %q", r.Header.Get("Accept"))
		}
		if r.Header.Get("X-Plex-Product") != "cliamp" {
			t.Errorf("expected X-Plex-Product: cliamp, got %q", r.Header.Get("X-Plex-Product"))
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"MediaContainer":{}}`))
	}))
	defer srv.Close()

	_ = newTestClient(srv).Ping()
}

func TestClientSendsUserAgent(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.UserAgent()
		w.Write([]byte(`{"MediaContainer":{"friendlyName":"test"}}`))
	}))
	defer srv.Close()

	if err := NewClient(srv.URL, "tok").Ping(); err != nil {
		t.Fatalf("Ping() error: %v", err)
	}
	if got != httpclient.UserAgent {
		t.Errorf("User-Agent = %q, want %q", got, httpclient.UserAgent)
	}
}

func TestPingRejectsOversizedBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"MediaContainer":{"friendlyName":"` + strings.Repeat("x", maxResponseBody) + `"}}`))
	}))
	defer srv.Close()

	if err := newTestClient(srv).Ping(); !errors.Is(err, httpclient.ErrTooLarge) {
		t.Fatalf("Ping() error = %v, want httpclient.ErrTooLarge", err)
	}
}

func TestScrubURLErrorStripsQuery(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantSubs []string
		banSubs  []string
	}{
		{
			name:     "strips query params",
			err:      &url.Error{Op: "Get", URL: "http://plex.local/library/search?query=secret&X-Plex-Token=tok", Err: errors.New("dial failed")},
			wantSubs: []string{"http://plex.local/library/search", "dial failed"},
			banSubs:  []string{"secret", "tok", "X-Plex-Token"},
		},
		{
			name:     "leaves non-url error intact",
			err:      errors.New("plain error"),
			wantSubs: []string{"plain error"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := scrubURLError(tt.err).Error()
			for _, sub := range tt.wantSubs {
				if !strings.Contains(got, sub) {
					t.Errorf("error %q missing %q", got, sub)
				}
			}
			for _, ban := range tt.banSubs {
				if strings.Contains(got, ban) {
					t.Errorf("error %q leaked %q", got, ban)
				}
			}
		})
	}
}

func TestSearchTracksRespectsContextCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()

	p := newProvider(NewClient(srv.URL, "super-secret-token"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := p.SearchTracks(ctx, "miles", 10)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("SearchTracks() error = %v, want context.Canceled", err)
	}
	if strings.Contains(err.Error(), "super-secret-token") || strings.Contains(err.Error(), "query=miles") {
		t.Fatalf("SearchTracks() error leaked secret or query: %v", err)
	}
}

// A part whose analyzed stream fails Plex's generic client profile answers
// 500 to a plain request; the original file request with download=1, as
// Plexamp sends it, plays.
func TestStreamURLPlaysAnalyzedFLAC(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("download") != "1" {
			http.Error(w, "No direct play music profile exists for protocol http, with container flac", http.StatusInternalServerError)
			return
		}
		if got := r.URL.Query().Get("X-Plex-Token"); got != "tok" {
			t.Errorf("token = %q", got)
		}
		w.Header().Set("Content-Type", "audio/flac")
		_, _ = w.Write([]byte("fLaC"))
	}))
	defer srv.Close()

	resp, err := http.Get(NewClient(srv.URL, "tok").StreamURL("/library/parts/60716/1793101096/file.flac"))
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if !IsStreamURL(resp.Request.URL.String()) {
		t.Fatal("stream URL no longer routes through the buffered pipeline")
	}
}

// accountFixture serves plex.tv resources for one server at media and counts
// the discoveries.
func accountFixture(t *testing.T, media *httptest.Server) (*Client, *atomic.Int32) {
	t.Helper()
	var discoveries atomic.Int32
	account := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		discoveries.Add(1)
		if got := r.Header.Get("X-Plex-Client-Identifier"); got != "client-1" {
			t.Errorf("account client identifier = %q, want client-1", got)
		}
		if got := r.Header.Get("X-Plex-Token"); got != "account-token" {
			t.Errorf("account token = %q, want account-token", got)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `[{"name":"Home","clientIdentifier":"server-1","provides":"server","owned":true,"accessToken":"server-token","connections":[{"uri":%q,"protocol":"http","local":true}]}]`, media.URL)
	}))
	t.Cleanup(account.Close)
	api := &AccountAPI{baseURL: account.URL, client: account.Client(), pollInterval: time.Millisecond}
	return newAccountClient("account-token", "client-1", "server-1", api), &discoveries
}

func TestAccountClientFindsSelectedServer(t *testing.T) {
	var serverRequests atomic.Int32
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverRequests.Add(1)
		if got := r.Header.Get("X-Plex-Client-Identifier"); got != "client-1" {
			t.Errorf("server client identifier = %q, want client-1", got)
		}
		if r.URL.Path == "/identity" {
			if got := r.Header.Get("X-Plex-Token"); got != "" {
				t.Errorf("probe token = %q, want none", got)
			}
			identityHandler("server-1")(w, r)
			return
		}
		if got := r.Header.Get("X-Plex-Token"); got != "server-token" {
			t.Errorf("request token = %q, want server-token", got)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"MediaContainer":{"friendlyName":"Home"}}`))
	}))
	defer media.Close()

	client, discoveries := accountFixture(t, media)
	for i := range 2 {
		if err := client.Ping(); err != nil {
			t.Fatalf("Ping %d: %v", i+1, err)
		}
	}
	if got := discoveries.Load(); got != 1 {
		t.Fatalf("resource discoveries = %d, want 1", got)
	}
	// The discovery probe, then for each request on this plain-HTTP
	// address the tokenless check and the request.
	if got := serverRequests.Load(); got != 5 {
		t.Fatalf("server requests = %d, want 5", got)
	}

	// A refresh finds the address again on the next request.
	client.RefreshConnection()
	if err := client.Ping(); err != nil {
		t.Fatalf("Ping after refresh: %v", err)
	}
	if got := discoveries.Load(); got != 2 {
		t.Fatalf("resource discoveries after refresh = %d, want 2", got)
	}
	want := media.URL + "/library/parts/1/2/file.flac?download=1&X-Plex-Token=server-token"
	if got := client.StreamURL("/library/parts/1/2/file.flac"); got != want {
		t.Fatalf("StreamURL() = %q, want %q", got, want)
	}
}

// The selected server's ID from plex.tv is its machine identifier, so an
// account-backed client names track paths without asking the server.
func TestAccountClientMachineIdentifier(t *testing.T) {
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected server request %s", r.URL.Path)
	}))
	defer media.Close()

	client, discoveries := accountFixture(t, media)
	id, err := client.MachineIdentifier()
	if err != nil || id != "server-1" {
		t.Fatalf("MachineIdentifier() = %q, %v, want server-1", id, err)
	}
	if got := discoveries.Load(); got != 0 {
		t.Fatalf("resource discoveries = %d, want 0", got)
	}
}

func TestAccountClientReportsMissingServer(t *testing.T) {
	media := httptest.NewServer(http.NotFoundHandler())
	defer media.Close()

	client, _ := accountFixture(t, media)
	client.account.serverID = "server-2"
	err := client.Ping()
	if err == nil || !strings.Contains(err.Error(), "no longer available") {
		t.Fatalf("Ping() error = %v, want a missing-server error", err)
	}
}

// Go copies a custom header to a redirect target, so a redirect to another
// host must not be followed: it would carry the token there.
func TestClientKeepsTokenOnOrigin(t *testing.T) {
	var foreign atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		foreign.Add(1)
		if got := r.Header.Get("X-Plex-Token"); got != "" {
			t.Errorf("another host received the token")
		}
	}))
	defer other.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/moved":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"MediaContainer":{"friendlyName":"Home"}}`))
		case "/same":
			http.Redirect(w, r, "/moved", http.StatusTemporaryRedirect)
		default:
			http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
		}
	}))
	defer srv.Close()

	c := newTestClient(srv)
	var result struct{}
	if err := c.get(context.Background(), "/same", nil, &result); err != nil {
		t.Fatalf("same-origin redirect: %v", err)
	}
	err := c.get(context.Background(), "/library/sections", nil, &result)
	if err == nil || !strings.Contains(err.Error(), "307") {
		t.Fatalf("cross-origin redirect error = %v, want HTTP 307", err)
	}
	if got := foreign.Load(); got != 0 {
		t.Fatalf("another host received %d requests, want 0", got)
	}
}

// fakeNet answers requests by host name without opening a port. A host with
// no handler refuses the connection, and a handler that panics with
// http.ErrAbortHandler breaks it.
type fakeNet map[string]http.HandlerFunc

func (n fakeNet) RoundTrip(req *http.Request) (*http.Response, error) {
	handler, ok := n[req.URL.Host]
	if !ok {
		return nil, errors.New("connection refused")
	}
	type result struct {
		resp *http.Response
		err  error
	}
	done := make(chan result, 1)
	go func() {
		defer func() {
			if r := recover(); r == http.ErrAbortHandler {
				done <- result{err: io.ErrUnexpectedEOF}
			} else if r != nil {
				panic(r)
			}
		}()
		rec := httptest.NewRecorder()
		handler(rec, req)
		resp := rec.Result()
		resp.Request = req
		done <- result{resp: resp}
	}()
	select {
	case r := <-done:
		return r.resp, r.err
	case <-req.Context().Done():
		return nil, req.Context().Err()
	}
}

const (
	plexTVURL = "http://plex.tv.test"
	deadURL   = "http://dead.test"
	aliveURL  = "http://alive.test"
)

// useFakeNet routes the server requests and the plex.tv requests of one
// test through n, and counts the lookups at plex.tv.
func useFakeNet(t *testing.T, n fakeNet) (*AccountAPI, *atomic.Int32) {
	t.Helper()
	old := apiClient
	apiClient = httpclient.SameServer(&http.Client{Transport: n, Timeout: 30 * time.Second})
	t.Cleanup(func() { apiClient = old })
	discoveries := new(atomic.Int32)
	if tv, ok := n["plex.tv.test"]; ok {
		n["plex.tv.test"] = func(w http.ResponseWriter, r *http.Request) {
			discoveries.Add(1)
			tv(w, r)
		}
	}
	return &AccountAPI{baseURL: plexTVURL, client: &http.Client{Transport: n}, pollInterval: time.Millisecond}, discoveries
}

// connectedClient returns an account client that already uses baseURL.
func connectedClient(api *AccountAPI, baseURL string) *Client {
	c := newAccountClient("account-token", "client-1", "server-1", api)
	c.baseURL = baseURL
	c.token = "server-token"
	c.account.connected = true
	return c
}

// plexTVLists answers a lookup with server-1 at the given addresses.
func plexTVLists(addresses ...string) http.HandlerFunc {
	connections := make([]string, len(addresses))
	for i, address := range addresses {
		connections[i] = fmt.Sprintf(`{"uri":%q,"protocol":"http","local":true}`, address)
	}
	body := `[{"name":"Home","clientIdentifier":"server-1","provides":"server","owned":true,"accessToken":"server-token","connections":[` +
		strings.Join(connections, ",") + `]}]`
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, body)
	}
}

func plexTVDown(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "down", http.StatusServiceUnavailable)
}

const sectionsBody = `{"MediaContainer":{"Directory":[{"key":"3","type":"artist","title":"Music"}]}}`

func aliveServer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/identity":
		io.WriteString(w, `{"MediaContainer":{"machineIdentifier":"server-1"}}`)
	case "/library/sections":
		io.WriteString(w, sectionsBody)
	case "/library/metadata/200":
		io.WriteString(w, `{"MediaContainer":{"Metadata":[{"ratingKey":"200","Media":[{"Part":[{"key":"/library/parts/1/111/file.flac"}]}]}]}}`)
	default:
		http.NotFound(w, r)
	}
}

// failingServer answers /identity as server-1. It passes the first failures
// requests for anything else to fail, and then answers as aliveServer.
func failingServer(failures int32, fail http.HandlerFunc) http.HandlerFunc {
	var seen atomic.Int32
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/identity" && seen.Add(1) <= failures {
			fail(w, r)
			return
		}
		aliveServer(w, r)
	}
}

func dropConnection(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }

func hang(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }

func shortHeaderDeadline(t *testing.T, d time.Duration) {
	t.Helper()
	old := responseHeaderTimeout
	responseHeaderTimeout = d
	t.Cleanup(func() { responseHeaderTimeout = old })
}

// failoverFixture returns a client on the dead address, which dead serves:
// nil refuses the connection. plex.tv lists the dead and the live address.
func failoverFixture(t *testing.T, dead http.HandlerFunc) (*Client, *atomic.Int32) {
	t.Helper()
	n := fakeNet{"alive.test": aliveServer, "plex.tv.test": plexTVLists(deadURL, aliveURL)}
	if dead != nil {
		n["dead.test"] = dead
	}
	api, discoveries := useFakeNet(t, n)
	return connectedClient(api, deadURL), discoveries
}

func TestClientFailsOverFromDeadRoute(t *testing.T) {
	for _, tt := range []struct {
		name string
		dead http.HandlerFunc
	}{
		{"connection refused", nil},
		{"no response", hang},
	} {
		t.Run(tt.name, func(t *testing.T) {
			shortHeaderDeadline(t, 50*time.Millisecond)
			c, discoveries := failoverFixture(t, tt.dead)
			sections, err := c.MusicSections()
			if err != nil || len(sections) != 1 {
				t.Fatalf("MusicSections = %v, %v; want the live route's library", sections, err)
			}
			if c.baseURL != aliveURL || discoveries.Load() != 1 {
				t.Fatalf("route = %q after %d discoveries, want %q after 1", c.baseURL, discoveries.Load(), aliveURL)
			}
		})
	}
}

// A write that got no answer may have reached the server, so it is not sent
// again. Its address is dropped all the same, so the next request looks the
// server up.
func TestClientSendsWriteOnce(t *testing.T) {
	var writes atomic.Int32
	count := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				writes.Add(1)
			}
			next(w, r)
		}
	}
	n := fakeNet{
		"dead.test":    count(failingServer(1, dropConnection)),
		"alive.test":   count(aliveServer),
		"plex.tv.test": plexTVLists(deadURL, aliveURL),
	}
	api, discoveries := useFakeNet(t, n)
	c := connectedClient(api, deadURL)

	if err := c.call(context.Background(), http.MethodPost, "/playQueues", nil, nil); err == nil {
		t.Fatal("call error = nil, want the broken connection's failure")
	}
	if writes.Load() != 1 || discoveries.Load() != 0 {
		t.Fatalf("writes = %d after %d discoveries, want 1 after 0", writes.Load(), discoveries.Load())
	}
	if sections, err := c.MusicSections(); err != nil || len(sections) != 1 {
		t.Fatalf("MusicSections = %v, %v; want the live route's library", sections, err)
	}
	if writes.Load() != 1 || discoveries.Load() != 1 {
		t.Fatalf("writes = %d after %d discoveries, want 1 after 1", writes.Load(), discoveries.Load())
	}
}

// A write on an address that fails its check did not go out, so it goes to
// the next address. It still goes out one time only.
func TestClientSendsUnsentWriteToNextRoute(t *testing.T) {
	var writes atomic.Int32
	n := fakeNet{
		"alive.test": func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				writes.Add(1)
				return
			}
			aliveServer(w, r)
		},
		"plex.tv.test": plexTVLists(deadURL, aliveURL),
	}
	api, discoveries := useFakeNet(t, n)
	c := connectedClient(api, deadURL)

	if err := c.call(context.Background(), http.MethodPost, "/playQueues", nil, nil); err != nil {
		t.Fatalf("call: %v, want the write sent to the live route", err)
	}
	if c.baseURL != aliveURL || writes.Load() != 1 || discoveries.Load() != 1 {
		t.Fatalf("route = %q with %d writes after %d discoveries, want %q with 1 after 1",
			c.baseURL, writes.Load(), discoveries.Load(), aliveURL)
	}
}

func TestClientKeepsRouteOnHTTPError(t *testing.T) {
	c, discoveries := failoverFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/identity" {
			aliveServer(w, r)
			return
		}
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	if _, err := c.MusicSections(); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("MusicSections error = %v, want the server's HTTP 500", err)
	}
	if discoveries.Load() != 0 || c.baseURL != deadURL {
		t.Fatalf("an HTTP error rediscovered the route: %d discoveries, route %q", discoveries.Load(), c.baseURL)
	}
}

// The server answers 404 for an ID that it does not know.
func TestClientReportsAnUnknownID(t *testing.T) {
	for status, want := range map[int]bool{http.StatusNotFound: true, http.StatusInternalServerError: false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
		}))
		_, err := NewClient(srv.URL, "test-token").Tracks("9")
		srv.Close()
		if err == nil || errors.Is(err, playlist.ErrNotFound) != want {
			t.Errorf("Tracks after HTTP %d = %v, want not found: %v", status, err, want)
		}
	}
}

func TestManualClientDoesNotFailOver(t *testing.T) {
	useFakeNet(t, fakeNet{})
	_, err := NewClient(deadURL, "secret-token").MusicSections()
	if err == nil || !strings.Contains(err.Error(), "server unreachable") {
		t.Fatalf("MusicSections error = %v, want server unreachable", err)
	}
	if strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("MusicSections error = %v names the token", err)
	}
}

func mustRequest(t *testing.T, target string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

// A route that died while a track played is found before the next track:
// ResolveSource builds its URL on the route that answers.
func TestResolveSourceMovesOffDeadRoute(t *testing.T) {
	c, discoveries := failoverFixture(t, nil)
	p := newProvider(c)
	p.partKeys = map[string]string{"200": "/library/parts/1/111/file.flac"}

	got, err := p.ResolveSource(TrackURIPrefix + "server-1:200")
	if err != nil {
		t.Fatalf("ResolveSource: %v", err)
	}
	if !strings.HasPrefix(got, aliveURL+"/library/parts/1/111/file.flac?") || discoveries.Load() != 1 {
		t.Fatalf("ResolveSource = %q after %d discoveries, want the live route after 1", got, discoveries.Load())
	}
}

// A manual client checks no route before a track.
func TestManualResolveSourceSendsNoRequest(t *testing.T) {
	useFakeNet(t, fakeNet{"manual.test": func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s", r.URL.Path)
	}})
	client := NewClient("http://manual.test", "tok")
	client.machineID = "server-1"
	p := newProvider(client)
	p.partKeys = map[string]string{"200": "/library/parts/1/111/file.flac"}
	if _, err := p.ResolveSource(TrackURIPrefix + "server-1:200"); err != nil {
		t.Fatalf("ResolveSource: %v", err)
	}
}

// After a network change the cached plain-HTTP address can belong to
// another Plex server. No request sends it the token: not a library request,
// not the metadata lookup of a track whose part is unknown, not the check
// before a track. Each moves to the route that answers as the selected
// server.
func TestPlainRouteGetsNoTokenFromAnotherServer(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T, c *Client) string
	}{
		{"library request", func(t *testing.T, c *Client) string {
			sections, err := c.MusicSections()
			if err != nil || len(sections) != 1 {
				t.Fatalf("MusicSections = %v, %v", sections, err)
			}
			return ""
		}},
		{"track with a known part", func(t *testing.T, c *Client) string {
			p := newProvider(c)
			p.partKeys = map[string]string{"200": "/library/parts/1/111/file.flac"}
			got, err := p.ResolveSource(TrackURIPrefix + "server-1:200")
			if err != nil {
				t.Fatalf("ResolveSource: %v", err)
			}
			return got
		}},
		{"track after a restart", func(t *testing.T, c *Client) string {
			got, err := newProvider(c).ResolveSource(TrackURIPrefix + "server-1:200")
			if err != nil {
				t.Fatalf("ResolveSource: %v", err)
			}
			return got
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, discoveries := failoverFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if got := r.URL.Query().Get("X-Plex-Token") + r.Header.Get("X-Plex-Token"); got != "" {
					t.Errorf("other server got token %q on %s", got, r.URL.Path)
				}
				identityHandler("other-server")(w, r)
			})

			got := tt.run(t, c)
			if got != "" && !strings.HasPrefix(got, aliveURL+"/library/parts/1/111/file.flac?") {
				t.Fatalf("stream URL = %q, want the selected server", got)
			}
			if c.baseURL != aliveURL || discoveries.Load() != 1 {
				t.Fatalf("route = %q after %d discoveries, want %q after 1", c.baseURL, discoveries.Load(), aliveURL)
			}
		})
	}
}

// An HTTPS route needs no identity check: its certificate belongs to the
// server. A manual client makes none either.
func TestVerifyPlainRouteSkipsHTTPSAndManual(t *testing.T) {
	var probes atomic.Int32
	api, _ := useFakeNet(t, fakeNet{"plain.test": func(http.ResponseWriter, *http.Request) { probes.Add(1) }})
	account := newAccountClient("account-token", "client-1", "server-1", api)
	if err := account.verifyPlainRoute(t.Context(), "https://192-168-1-10.abc.plex.direct:32400"); err != nil {
		t.Fatalf("https route: %v", err)
	}
	if err := NewClient("http://plain.test", "tok").verifyPlainRoute(t.Context(), "http://plain.test"); err != nil || probes.Load() != 0 {
		t.Fatalf("manual client: err = %v, probes = %d", err, probes.Load())
	}
	if err := account.verifyPlainRoute(t.Context(), "http://plain.test"); err == nil || probes.Load() != 1 {
		t.Fatalf("plain route with no identity: err = %v, probes = %d; want an error after 1", err, probes.Load())
	}
}

// Ctrl+R calls RefreshConnection on the UI goroutine. It returns at once
// even while a discovery holds the client, and the next request rediscovers.
func TestRefreshConnectionDoesNotWaitForDiscovery(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var once atomic.Bool
	lists := plexTVLists(aliveURL)
	api, discoveries := useFakeNet(t, fakeNet{
		"alive.test": aliveServer,
		"plex.tv.test": func(w http.ResponseWriter, r *http.Request) {
			if once.CompareAndSwap(false, true) {
				close(entered)
				<-release
			}
			lists(w, r)
		},
	})
	c := newAccountClient("account-token", "client-1", "server-1", api)

	first := make(chan error, 1)
	go func() {
		_, err := c.MusicSections()
		first <- err
	}()
	<-entered
	refreshed := make(chan struct{})
	go func() {
		c.RefreshConnection()
		close(refreshed)
	}()
	select {
	case <-refreshed:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("RefreshConnection waited for the discovery")
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatalf("first request: %v", err)
	}
	if _, err := c.MusicSections(); err != nil {
		t.Fatalf("second request: %v", err)
	}
	if got := discoveries.Load(); got != 2 {
		t.Fatalf("discoveries = %d, want 2: the refresh must reach the next request", got)
	}
}

// Ctrl+R reaches the client through the provider's Refresh.
func TestProviderRefreshFindsServerAgain(t *testing.T) {
	api, discoveries := useFakeNet(t, fakeNet{"alive.test": aliveServer, "plex.tv.test": plexTVLists(aliveURL)})
	c := connectedClient(api, aliveURL)
	newProvider(c).Refresh()
	if _, err := c.MusicSections(); err != nil {
		t.Fatalf("MusicSections: %v", err)
	}
	if discoveries.Load() != 1 {
		t.Fatalf("discoveries = %d after Refresh, want 1", discoveries.Load())
	}
}

// When the retry fails too, its route is dropped as well, so the next
// request rediscovers instead of waiting on a known dead route.
func TestClientDropsRouteWhenRetryFails(t *testing.T) {
	api, _ := useFakeNet(t, fakeNet{
		"alive.test":   failingServer(1, dropConnection),
		"plex.tv.test": plexTVLists(aliveURL),
	})
	c := connectedClient(api, deadURL)
	if _, err := c.MusicSections(); err == nil {
		t.Fatal("MusicSections: want an error from the failing retry")
	}
	if c.baseURL != aliveURL || c.account.connected {
		t.Fatalf("route %q, connected = %v; want the retry's route dropped", c.baseURL, c.account.connected)
	}
}

// dropRoute leaves a route that another request has already replaced.
func TestDropRouteKeepsNewerRoute(t *testing.T) {
	c := connectedClient(nil, aliveURL)
	if !c.dropRoute(deadURL) || !c.account.connected {
		t.Fatalf("dropping the old route: connected = %v, want the newer route kept", c.account.connected)
	}
	if !c.dropRoute(aliveURL) || c.account.connected {
		t.Fatalf("dropping the current route: connected = %v, want false", c.account.connected)
	}
	if NewClient(aliveURL, "tok").dropRoute(aliveURL) {
		t.Fatal("a manual client reports another route to try")
	}
}

// With plex.tv out of reach, a server that still answers keeps its address:
// one broken connection or a Ctrl+R must not end a working session.
func TestClientKeepsLastRouteWhenDiscoveryFails(t *testing.T) {
	t.Run("after a broken connection", func(t *testing.T) {
		api, discoveries := useFakeNet(t, fakeNet{"alive.test": failingServer(1, dropConnection), "plex.tv.test": plexTVDown})
		c := connectedClient(api, aliveURL)
		for i := range 2 {
			if sections, err := c.MusicSections(); err != nil || len(sections) != 1 {
				t.Fatalf("MusicSections %d = %v, %v; want one library", i+1, sections, err)
			}
		}
		if c.baseURL != aliveURL || discoveries.Load() != 1 {
			t.Fatalf("route = %q after %d discoveries, want %q after 1", c.baseURL, discoveries.Load(), aliveURL)
		}
	})

	t.Run("after a refresh", func(t *testing.T) {
		api, discoveries := useFakeNet(t, fakeNet{"alive.test": aliveServer, "plex.tv.test": plexTVDown})
		c := connectedClient(api, aliveURL)
		c.RefreshConnection()
		if _, err := c.MusicSections(); err != nil {
			t.Fatalf("MusicSections: %v", err)
		}
		if err := c.CheckRoute(); err != nil {
			t.Fatalf("CheckRoute: %v", err)
		}
		if discoveries.Load() != 1 {
			t.Fatalf("discoveries = %d, want 1", discoveries.Load())
		}
	})

	// The lookup error is reported, and the dead address gets one tokenless
	// check and no request.
	t.Run("not when the address is dead too", func(t *testing.T) {
		var requests atomic.Int32
		api, _ := useFakeNet(t, fakeNet{"plex.tv.test": plexTVDown, "dead.test": func(http.ResponseWriter, *http.Request) {
			requests.Add(1)
			panic(http.ErrAbortHandler)
		}})
		c := connectedClient(api, deadURL)
		c.RefreshConnection()
		_, err := c.MusicSections()
		if err == nil || !strings.Contains(err.Error(), "503") {
			t.Fatalf("MusicSections error = %v, want the lookup's HTTP 503", err)
		}
		if c.account.connected || requests.Load() != 1 {
			t.Fatalf("connected = %v after %d requests to the dead address, want false after 1", c.account.connected, requests.Load())
		}
	})
}

// An answer from plex.tv is final. A rejected token or a server that left
// the account is reported, not hidden behind the last address.
func TestClientReportsPlexTVAnswer(t *testing.T) {
	for _, tt := range []struct {
		name string
		tv   http.HandlerFunc
		want string
	}{
		{"token rejected", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "no", http.StatusUnauthorized)
		}, "401"},
		{"server gone", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `[]`)
		}, "no longer available"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			api, _ := useFakeNet(t, fakeNet{"alive.test": aliveServer, "plex.tv.test": tt.tv})
			c := connectedClient(api, aliveURL)
			c.RefreshConnection()
			if _, err := c.MusicSections(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("MusicSections error = %v, want %q", err, tt.want)
			}
		})
	}
}

// A server that needs longer than the header deadline is slow, not dead,
// when its address still answers the check. The request waits for the
// answer: there is no second attempt and no lookup at plex.tv.
func TestSlowServerKeepsItsRequest(t *testing.T) {
	// The check starts at half of the deadline and has the other half to
	// answer.
	shortHeaderDeadline(t, 200*time.Millisecond)
	var requests atomic.Int32
	api, discoveries := useFakeNet(t, fakeNet{
		"alive.test": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/identity" {
				requests.Add(1)
				time.Sleep(400 * time.Millisecond)
			}
			aliveServer(w, r)
		},
		"plex.tv.test": plexTVLists(aliveURL),
	})
	c := connectedClient(api, aliveURL)
	sections, err := c.MusicSections()
	if err != nil || len(sections) != 1 {
		t.Fatalf("MusicSections = %v, %v; want one library", sections, err)
	}
	if requests.Load() != 1 || discoveries.Load() != 0 {
		t.Fatalf("%d requests and %d discoveries, want 1 and 0", requests.Load(), discoveries.Load())
	}
}

// When the address also gives no answer to the check, the first attempt
// gives up and looks the address up again. The retry waits for the answer of
// a slow server.
func TestSlowServerAnswersOnRetry(t *testing.T) {
	// The deadline is long enough that a stall of a slow runner does not
	// fail the address check before the request.
	const deadline = 400 * time.Millisecond
	shortHeaderDeadline(t, deadline)
	// The check before the request ends before the request starts. The
	// check at half of the deadline is the next check, and it always comes
	// before the lookup at plex.tv. The test hangs that one check, and it
	// does not depend on when a handler starts.
	var checks atomic.Int32
	var lookedUp atomic.Bool
	lists := plexTVLists(aliveURL)
	api, discoveries := useFakeNet(t, fakeNet{
		"alive.test": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/identity" {
				// Every request answers after 2 times the deadline. A
				// request that the client cancels returns at once.
				select {
				case <-time.After(2 * deadline):
				case <-r.Context().Done():
					return
				}
			} else if !lookedUp.Load() && checks.Add(1) == 2 {
				hang(w, r)
				return
			}
			aliveServer(w, r)
		},
		"plex.tv.test": func(w http.ResponseWriter, r *http.Request) {
			lookedUp.Store(true)
			lists(w, r)
		},
	})
	c := connectedClient(api, aliveURL)
	sections, err := c.MusicSections()
	if err != nil || len(sections) != 1 {
		t.Fatalf("MusicSections = %v, %v; want one library", sections, err)
	}
	// The first attempt must fail at the deadline. Then one discovery
	// happens, and the retry waits past the deadline for its answer.
	if discoveries.Load() != 1 {
		t.Fatalf("discoveries = %d, want 1", discoveries.Load())
	}
}

// A 408 or 429 answer asks the client to try again later. It says nothing
// about the account or the server, so the last address that answers stays,
// and a sign-in keeps its poll.
func TestTransient(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want bool
	}{
		{errors.New("connection refused"), true},
		{&statusError{code: http.StatusRequestTimeout}, true},
		{&statusError{code: http.StatusTooManyRequests}, true},
		{&statusError{code: http.StatusInternalServerError}, true},
		{&statusError{code: http.StatusServiceUnavailable}, true},
		{&statusError{code: http.StatusUnauthorized}, false},
		{&statusError{code: http.StatusNotFound}, false},
	} {
		if got := transient(tt.err); got != tt.want {
			t.Errorf("transient(%v) = %v, want %v", tt.err, got, tt.want)
		}
	}
}

// A request the caller cancelled says nothing about the address.
func TestCancelledRequestKeepsRoute(t *testing.T) {
	api, discoveries := useFakeNet(t, fakeNet{"alive.test": failingServer(1, hang), "plex.tv.test": plexTVDown})
	c := connectedClient(api, aliveURL)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	var out struct{}
	if err := c.get(ctx, "/library/sections", nil, &out); err == nil {
		t.Fatal("get: want an error from the cancelled request")
	}
	if !c.account.connected || discoveries.Load() != 0 {
		t.Fatalf("connected = %v after %d discoveries, want the route kept with none", c.account.connected, discoveries.Load())
	}
}

// A manual client has no other route, so a slow server keeps the full API
// timeout instead of the account client's header deadline.
func TestManualClientWaitsPastHeaderDeadline(t *testing.T) {
	shortHeaderDeadline(t, 20*time.Millisecond)
	useFakeNet(t, fakeNet{"alive.test": func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		aliveServer(w, r)
	}})
	if sections, err := NewClient(aliveURL, "tok").MusicSections(); err != nil || len(sections) != 1 {
		t.Fatalf("MusicSections = %v, %v; want one library", sections, err)
	}
}

// lateTransport returns a response after the header deadline has fired,
// ignoring the cancel, as a response that races the timer would.
type lateTransport struct{ delay time.Duration }

func (lt lateTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	time.Sleep(lt.delay)
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}")), Request: req}, nil
}

// deadAddress is the check of an address that does not answer.
func deadAddress(context.Context) error { return errors.New("no answer") }

// A response that arrives after the deadline fired is not returned: its
// body could already be cancelled.
func TestHeaderDeadlineWinsOverLateResponse(t *testing.T) {
	shortHeaderDeadline(t, 10*time.Millisecond)
	client := &http.Client{Transport: lateTransport{delay: 50 * time.Millisecond}}
	resp, err := doWithHeaderDeadline(client, mustRequest(t, "http://plex.invalid/"), deadAddress)
	if err == nil {
		resp.Body.Close()
		t.Fatal("a response after the deadline was returned")
	}
	if !strings.HasPrefix(err.Error(), "no response in 5ms") {
		t.Fatalf("error = %v, want no response in 5ms", err)
	}
}

// slowBody fails a read when the request context was cancelled during it,
// as the body of a real response does.
type slowBody struct {
	ctx   context.Context
	delay time.Duration
	done  bool
}

func (b *slowBody) Read(p []byte) (int, error) {
	if b.done {
		return 0, io.EOF
	}
	time.Sleep(b.delay)
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	b.done = true
	return copy(p, "{}"), nil
}

func (b *slowBody) Close() error { return nil }

type slowBodyTransport struct{ delay time.Duration }

func (st slowBodyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: &slowBody{ctx: req.Context(), delay: st.delay}, Request: req}, nil
}

// The deadline covers the headers only: a body that takes longer is read
// to its end.
func TestHeaderDeadlineLeavesBodyAlone(t *testing.T) {
	shortHeaderDeadline(t, 20*time.Millisecond)
	client := &http.Client{Transport: slowBodyTransport{delay: 100 * time.Millisecond}}
	resp, err := doWithHeaderDeadline(client, mustRequest(t, "http://plex.invalid/"), deadAddress)
	if err != nil {
		t.Fatalf("doWithHeaderDeadline: %v", err)
	}
	defer resp.Body.Close()
	if body, err := io.ReadAll(resp.Body); err != nil || string(body) != "{}" {
		t.Fatalf("body = %q, %v; want {}", body, err)
	}
}

// countingNet counts the calls that drop the connections kept for reuse.
type countingNet struct {
	fakeNet
	closed *atomic.Int32
}

func (n countingNet) CloseIdleConnections() { n.closed.Add(1) }

// A lookup after the first one starts on fresh connections: the kept ones
// can be dead after a network change.
func TestRediscoveryDropsIdleConnections(t *testing.T) {
	n := countingNet{fakeNet{"alive.test": aliveServer, "plex.tv.test": plexTVLists(aliveURL)}, new(atomic.Int32)}
	api, _ := useFakeNet(t, n.fakeNet)
	api.client = &http.Client{Transport: n}
	apiClient = httpclient.SameServer(&http.Client{Transport: n})
	c := newAccountClient("account-token", "client-1", "server-1", api)
	if _, err := c.MusicSections(); err != nil {
		t.Fatalf("MusicSections: %v", err)
	}
	if got := n.closed.Load(); got != 0 {
		t.Fatalf("the first lookup dropped connections %d times, want 0", got)
	}
	c.RefreshConnection()
	if _, err := c.MusicSections(); err != nil {
		t.Fatalf("MusicSections after a refresh: %v", err)
	}
	// The API client and the plex.tv client both use n here.
	if got := n.closed.Load(); got != 2 {
		t.Fatalf("the second lookup dropped connections %d times, want 2", got)
	}
}
