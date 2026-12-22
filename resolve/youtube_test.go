package resolve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/playlist"
)

const (
	testVideoID   = "5NV6Rdv1a3I"
	testVideoPage = "https://www.youtube.com/watch?v=" + testVideoID

	playerVideo    = `{"playabilityStatus":{"status":"OK"},"videoDetails":{"title":"Get Lucky","author":"Daft Punk","lengthSeconds":"249"},"streamingData":{"adaptiveFormats":[{"itag":140}]}}`
	playerAgeLimit = `{"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"Sign in to confirm your age"}}`
	playerNoVideo  = `{"playabilityStatus":{"status":"ERROR","reason":"Video unavailable"}}`
)

// fakeYouTube answers the YouTube library. It gives player as the response for
// testVideoID, and no video for another id. A playlist request fails.
func fakeYouTube(t *testing.T, player string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		answer := player
		if !strings.Contains(r.URL.RawQuery+string(body), testVideoID) {
			answer = playerNoVideo
		}
		switch r.URL.Path {
		case "/": // The library looks for a visitor id and does not need one.
		case "/youtubei/v1/player":
			_, _ = io.WriteString(w, answer)
		case "/watch":
			_, _ = fmt.Fprintf(w, "<script>var ytInitialPlayerResponse = %s;</script>", answer)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	old := httpClient
	httpClient = &http.Client{Transport: rewriteHostTransport{target: target, rt: http.DefaultTransport}}
	t.Cleanup(func() { httpClient = old })
}

// fakeVideoYTDL puts a yt-dlp on PATH that lists testVideoID, except for a URL
// that contains fail. It returns the URLs that yt-dlp got.
func fakeVideoYTDL(t *testing.T, fail string) (calls func() []string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "urls.log")
	fakeYTDL(t, `for page; do :; done
echo "$page" >> "`+log+`"
case "$page" in *"`+fail+`"*) echo 'ERROR: Sign in to confirm your age' >&2; exit 1 ;; esac
echo '{"webpage_url":"`+testVideoPage+`","title":"Get Lucky","uploader":"Daft Punk","duration":249}'`)
	return func() []string {
		data, err := os.ReadFile(log)
		if err != nil {
			return nil
		}
		return strings.Fields(string(data))
	}
}

func TestYouTubeVideoLinks(t *testing.T) {
	const list = "list=PLx0sYbCqOb8TBPRdmBHs5Iftvv9TPboYG"
	tests := []struct {
		name, link string
		player     string
		ytdlFail   string
		wantCalls  []string
		wantErr    string
	}{
		{name: "watch", link: testVideoPage + "&t=43", player: playerVideo},
		{name: "short link", link: "https://youtu.be/" + testVideoID + "?si=abc", player: playerVideo},
		{name: "live link", link: "https://www.youtube.com/live/" + testVideoID + "?si=abc", player: playerVideo},
		{name: "shorts", link: "https://www.youtube.com/shorts/" + testVideoID, player: playerVideo},

		{name: "refused watch", link: testVideoPage + "&t=43", player: playerAgeLimit, wantCalls: []string{testVideoPage}},
		{name: "refused short link", link: "https://youtu.be/" + testVideoID, player: playerAgeLimit, wantCalls: []string{testVideoPage}},
		{name: "refused live link", link: "https://www.youtube.com/live/" + testVideoID, player: playerAgeLimit, wantCalls: []string{testVideoPage}},
		{name: "broken library", link: testVideoPage, player: "{", wantCalls: []string{testVideoPage}},
		{
			name: "refused video in a playlist", link: testVideoPage + "&" + list, player: playerAgeLimit, ytdlFail: "list=",
			wantCalls: []string{testVideoPage + "&" + list, testVideoPage},
		},
		{
			name: "refused by yt-dlp too", link: testVideoPage, player: playerAgeLimit, ytdlFail: "watch",
			wantCalls: []string{testVideoPage}, wantErr: "age restriction",
		},
		{
			name: "playlist without a video", link: "https://www.youtube.com/playlist?" + list, player: playerVideo, ytdlFail: "list=",
			wantCalls: []string{"https://www.youtube.com/playlist?" + list}, wantErr: "youtube resolve",
		},
		{name: "channel", link: "https://www.youtube.com/@daftpunk", player: playerVideo, wantErr: "youtube resolve"},
	}
	want := []playlist.Track{{Path: testVideoPage, Title: "Get Lucky", Artist: "Daft Punk", Stream: true, DurationSecs: 249}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeYouTube(t, tt.player)
			fail := tt.ytdlFail
			if fail == "" {
				fail = "no such text"
			}
			calls := fakeVideoYTDL(t, fail)
			got, err := Remote([]string{tt.link})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("Remote(%q) = %+v, %v, want an error with %q", tt.link, got, err, tt.wantErr)
				}
			} else if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("Remote(%q) = %+v, %v, want %+v", tt.link, got, err, want)
			}
			if got := calls(); !reflect.DeepEqual(got, tt.wantCalls) {
				t.Errorf("yt-dlp got %q, want %q", got, tt.wantCalls)
			}
		})
	}
}

// Only a stream that is live now has an HLS manifest and no length.
func TestYouTubeVideoLive(t *testing.T) {
	const manifest = "https://manifest.example.com/live.m3u8"
	tests := []struct {
		name, length, manifest string
		want                   bool
		wantSecs               int
	}{
		{name: "live", length: "0", manifest: manifest, want: true},
		{name: "live without a length field", manifest: manifest, want: true},
		{name: "past live stream", length: "3600", manifest: manifest, wantSecs: 3600},
		{name: "video", length: "249", wantSecs: 249},
		{name: "video without a length", length: "0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeYouTube(t, fmt.Sprintf(`{"playabilityStatus":{"status":"OK"},"videoDetails":{"title":"Radio","author":"Channel","lengthSeconds":%q},"streamingData":{"hlsManifestUrl":%q,"adaptiveFormats":[{"itag":140}]}}`, tt.length, tt.manifest))
			got, err := Remote([]string{testVideoPage})
			if err != nil {
				t.Fatalf("Remote: %v", err)
			}
			want := []playlist.Track{{Path: testVideoPage, Title: "Radio", Artist: "Channel", Stream: true, Realtime: tt.want, DurationSecs: tt.wantSecs}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("tracks = %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestYouTubeVideoFallbackStopsAtCancel(t *testing.T) {
	fakeYouTube(t, playerAgeLimit)
	fakeYTDL(t, "exec sleep 30")
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(300*time.Millisecond, cancel)
	start := time.Now()
	if _, err := RemoteContext(ctx, []string{testVideoPage}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("returned after %v, want it to stop at the cancel", elapsed)
	}
}
