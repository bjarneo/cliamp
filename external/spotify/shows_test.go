package spotify

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestBrowseShow(t *testing.T) {
	p := New(stubSession(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		var body string
		switch r.URL.Path {
		case "/v1/search":
			if q.Get("q") != "Test Show" || q.Get("type") != "album,track,episode,show" {
				t.Fatal(q)
			}
			body = `{"albums":{"items":[{"id":"album"}]},"tracks":{"items":[{"id":"track"}]},"shows":{"items":[null,{"id":"abc","name":"Test Show"}]}}`
		case "/v1/shows/abc/episodes":
			switch q.Get("offset") {
			case "0":
				body = `{"items":[null],"next":"more"}`
			case "1":
				body = `{"items":[null,{"id":"one","name":"First","duration_ms":60000,"release_date":"2026-01-01"}],"next":"more"}`
			case "3":
				body = `{"items":[{"id":"two","name":"Second"}]}`
			default:
				t.Fatal(q)
			}
		default:
			t.Fatal(r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Request: r, Header: make(http.Header)}, nil
	})), "client", 320)
	shows, err := p.SearchTracks(context.Background(), "Test Show", 10)
	if err != nil || len(shows) != 3 || !shows[0].IsAlbum() || shows[1].Path != "spotify:track:track" || !shows[2].IsPodcastShow() || shows[2].IsAlbum() || shows[2].Title != "Test Show" {
		t.Fatal(shows, err)
	}
	rows, next, err := p.ShowEpisodes(t.Context(), shows[2], 0)
	if err != nil || next != 3 || len(rows) != 1 || rows[0].Path != "spotify:episode:one" || rows[0].DurationSecs != 60 || rows[0].Title != "First" {
		t.Fatal(rows, err)
	}
	rows, next, err = p.ShowEpisodes(t.Context(), shows[2], next)
	if err != nil || len(rows) != 1 || rows[0].Path != "spotify:episode:two" || rows[0].Artist != "Test Show" || next != 0 {
		t.Fatal(rows, err)
	}
}
