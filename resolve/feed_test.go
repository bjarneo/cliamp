package resolve

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

func TestFeedMetadata(t *testing.T) {
	const body = `<rss version="2.0" xmlns:p="http://www.itunes.com/dtds/podcast-1.0.dtd">
<channel>
  <item>
    <title> Zulu &amp; friends </title><guid isPermaLink="false"> episode-id </guid>
    <pubDate>Tue, 08 Sep 2026 09:30:00 +0200</pubDate>
    <p:duration>01:35:02</p:duration><p:episode> 42 </p:episode>
    <p:image href=" https://example.com/episode.jpg "/>
    <enclosure url="https://example.com/cover.jpg" type="image/jpeg"/>
    <enclosure url="ssh://example.com/audio.mp3" type="audio/mpeg"/>
    <enclosure url="https://example.com/first?x=1&amp;y=2" type="audio/mpeg"/>
    <enclosure url="https://example.com/second.mp3" type="audio/mpeg"/>
  </item>
  <item><title>Not playable</title><p:duration>300</p:duration></item>
  <item><title> </title><guid> </guid><enclosure url="https://example.com/untitled.mp3"/></item>
  <item><title>Alpha</title><enclosure url="http://example.com/alpha.ogg"/></item>
  <title> Channel &amp; show </title>
  <p:image href="https://example.com/channel.jpg"/>
  <description><title>Not the channel title</title><item><enclosure url="https://example.com/nested.mp3"/></item></description>
</channel></rss>`
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET without classification probes", r.Method)
		}
		if got := r.UserAgent(); got != httpclient.UserAgent {
			t.Errorf("User-Agent = %q, want %q", got, httpclient.UserAgent)
		}
		if r.URL.Path == "/show" {
			http.Redirect(w, r, "/publisher", http.StatusFound)
			return
		}
		// Feed must parse publisher XML regardless of extension or Content-Type.
		w.Header().Set("Content-Type", "application/octet-stream")
		io.WriteString(w, body)
	}))
	defer srv.Close()
	feedURL := srv.URL + "/show?token=original"
	want := []playlist.Track{
		{
			Path: "https://example.com/first?x=1&y=2", Title: "Zulu & friends",
			Artist: "Channel & show", Album: "Channel & show", Stream: true,
			DurationSecs: 5702, TrackNumber: 42, AlbumArtURL: "https://example.com/episode.jpg",
			ProviderMeta: map[string]string{"podcast.feed": feedURL, "podcast.guid": "episode-id", "podcast.published": "2026-09-08"},
		},
		{
			Path: "https://example.com/untitled.mp3", Title: "Untitled episode",
			Artist: "Channel & show", Album: "Channel & show", Stream: true,
			AlbumArtURL:  "https://example.com/channel.jpg",
			ProviderMeta: map[string]string{"podcast.feed": feedURL, "podcast.guid": "https://example.com/untitled.mp3"},
		},
		{
			Path: "http://example.com/alpha.ogg", Title: "Alpha",
			Artist: "Channel & show", Album: "Channel & show", Stream: true,
			AlbumArtURL:  "https://example.com/channel.jpg",
			ProviderMeta: map[string]string{"podcast.feed": feedURL, "podcast.guid": "http://example.com/alpha.ogg"},
		},
	}
	for _, resolve := range []struct {
		name string
		call func(string) ([]playlist.Track, error)
	}{
		{"Feed", func(u string) ([]playlist.Track, error) { return Feed(context.Background(), u) }},
		{"Remote", func(u string) ([]playlist.Track, error) { return Remote([]string{u}) }},
	} {
		t.Run(resolve.name, func(t *testing.T) {
			got, err := resolve.call(feedURL)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("tracks = %#v, want %#v", got, want)
			}
		})
	}
	if got := requests.Load(); got != 4 {
		t.Errorf("requests = %d, want 4 (one GET and redirect per call)", got)
	}
}

func TestFeedTitleEntities(t *testing.T) {
	// HTML entities inside CDATA reach the decoder as literal text.
	body := `<rss><channel><title><![CDATA[Show &amp; Tell]]></title>
  <item><title><![CDATA[Hans Kloss w &quot;Wieczorze&quot; &#8211; part 1]]></title><enclosure url="https://example.com/a.mp3"/></item>
  <item><title>AT&amp;T &lt;live&gt;</title><enclosure url="https://example.com/b.mp3"/></item>
</channel></rss>`
	tracks, err := Feed(context.Background(), serveFeed(t, body))
	if err != nil || len(tracks) != 2 {
		t.Fatalf("got %d tracks, err = %v; want 2", len(tracks), err)
	}
	if got, want := tracks[0].Title, `Hans Kloss w "Wieczorze" – part 1`; got != want {
		t.Errorf("title = %q, want %q", got, want)
	}
	if got, want := tracks[1].Title, "AT&T <live>"; got != want {
		t.Errorf("plain title = %q, want %q", got, want)
	}
	if got, want := tracks[0].Artist, "Show & Tell"; got != want {
		t.Errorf("show = %q, want %q", got, want)
	}
}

func TestFeedItunesTitle(t *testing.T) {
	const enclosure = `<enclosure url="https://example.com/a.mp3"/>`
	for _, tc := range []struct{ name, item, want string }{
		{"iTunes title last", `<title>#42 - Jane Doe</title><p:title>Jane Doe</p:title>`, "#42 - Jane Doe"},
		{"iTunes title first", `<p:title>Jane Doe</p:title><title>#42 - Jane Doe</title>`, "#42 - Jane Doe"},
		{"empty iTunes title", `<title>#42 - Jane Doe</title><p:title/>`, "#42 - Jane Doe"},
		{"empty title", `<p:title>Jane &amp;amp; Doe</p:title><title> </title>`, "Jane & Doe"},
		{"title of only a space entity", `<title><![CDATA[&nbsp;]]></title><p:title>Jane Doe</p:title>`, "Jane Doe"},
		{"iTunes title only", `<p:title>Jane Doe</p:title>`, "Jane Doe"},
		{"unrelated title", `<p:title>Jane Doe</p:title><o:title xmlns:o="urn:other">Other</o:title>`, "Jane Doe"},
		{"both empty", `<title/><p:title/>`, "Untitled episode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `<rss xmlns:p="http://www.itunes.com/dtds/podcast-1.0.dtd"><channel><item>` + tc.item + enclosure + `</item></channel></rss>`
			tracks, err := Feed(context.Background(), serveFeed(t, body))
			if err != nil || len(tracks) != 1 {
				t.Fatalf("got %d tracks, err = %v; want 1", len(tracks), err)
			}
			if got := tracks[0].Title; got != tc.want {
				t.Errorf("title = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFeedPublicationDates(t *testing.T) {
	for _, tt := range []struct {
		name, pubDate, want string
	}{
		{"RFC1123Z", "<pubDate>Tue, 08 Sep 2026 09:30:00 +0200</pubDate>", "2026-09-08"},
		{"RFC1123", "<pubDate>Tue, 08 Sep 2026 09:30:00 GMT</pubDate>", "2026-09-08"},
		{"RFC822", "<pubDate>08 Sep 26 09:30 GMT</pubDate>", "2026-09-08"},
		{"RFC3339", "<pubDate>2026-09-08T09:30:00Z</pubDate>", "2026-09-08"},
		{"publisher timezone", "<pubDate>2026-09-08T00:30:00+14:00</pubDate>", "2026-09-08"},
		{"whitespace", "<pubDate> \n2026-09-08T09:30:00Z\t </pubDate>", "2026-09-08"},
		{"escaped offset", "<pubDate>Tue, 08 Sep 2026 09:30:00 &#43;0200</pubDate>", "2026-09-08"},
		{"missing", "", ""},
		{"empty", "<pubDate/>", ""},
		{"blank", "<pubDate> \n\t </pubDate>", ""},
		{"invalid", "<pubDate>not a date</pubDate>", ""},
		{"invalid calendar date", "<pubDate>2026-02-30T09:30:00Z</pubDate>", ""},
		{"escaped markup", "<pubDate>&lt;script&gt;2026-09-08&lt;/script&gt;</pubDate>", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body := `<rss><channel><item><enclosure url="https://example.com/audio.mp3"/>` + tt.pubDate + `</item></channel></rss>`
			feedURL := serveFeed(t, body)
			tracks, err := Feed(context.Background(), feedURL)
			if err != nil || len(tracks) != 1 {
				t.Fatalf("tracks = %+v, err = %v", tracks, err)
			}
			wantMeta := map[string]string{"podcast.feed": feedURL, "podcast.guid": "https://example.com/audio.mp3"}
			if tt.want != "" {
				wantMeta["podcast.published"] = tt.want
			}
			if !reflect.DeepEqual(tracks[0].ProviderMeta, wantMeta) {
				t.Errorf("ProviderMeta = %v, want %v", tracks[0].ProviderMeta, wantMeta)
			}
			if tracks[0].Year != 0 {
				t.Errorf("Year = %d, want unchanged zero value", tracks[0].Year)
			}
		})
	}
}

func TestFeedEnclosures(t *testing.T) {
	tests := []struct {
		name, enclosures, want string
	}{
		{"missing", "", ""},
		{"empty", `<enclosure url="" type="audio/mpeg"/>`, ""},
		{"audio MIME", `<enclosure url="https://example.com/audio" type="Audio/MPEG; charset=utf-8"/>`, "https://example.com/audio"},
		{"extension and query", `<enclosure url=" HTTPS://example.com/audio.MP3?x=1&amp;y=2#part "/>`, "https://example.com/audio.MP3?x=1&y=2#part"},
		{"blank MIME", `<enclosure url="http://example.com/audio.opus" type=" "/>`, "http://example.com/audio.opus"},
		{"IPv6", `<enclosure url="http://[::1]:8000/audio.flac"/>`, "http://[::1]:8000/audio.flac"},
		{"image before audio", `<enclosure url="https://example.com/cover.jpg" type="image/jpeg"/><enclosure url="https://example.com/audio.m4a"/>`, "https://example.com/audio.m4a"},
		{"first audio wins", `<enclosure url="https://example.com/first.wav"/><enclosure url="https://example.com/second.aac"/>`, "https://example.com/first.wav"},
		{"video MIME", `<enclosure url="https://example.com/audio.mp3" type="video/mp4"/>`, ""},
		{"generic MIME", `<enclosure url="https://example.com/audio.mp3" type="application/octet-stream"/>`, "https://example.com/audio.mp3"},
		{"binary MIME", `<enclosure url="https://example.com/audio.m4a" type="binary/octet-stream"/>`, "https://example.com/audio.m4a"},
		{"OGG MIME", `<enclosure url="https://example.com/audio" type="application/ogg"/>`, "https://example.com/audio"},
		{"generic MIME unknown extension", `<enclosure url="https://example.com/audio.bin" type="application/octet-stream"/>`, ""},
		{"not audio slash", `<enclosure url="https://example.com/audio.mp3" type="audiobook"/>`, ""},
		{"invalid MIME", `<enclosure url="https://example.com/audio.mp3" type="audio/"/>`, ""},
		{"unknown extension", `<enclosure url="https://example.com/audio.bin"/>`, ""},
		{"extension only in query", `<enclosure url="https://example.com/download?file=audio.mp3"/>`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := serveFeed(t, `<rss><channel><item>`+tt.enclosures+`</item></channel></rss>`)
			tracks, err := Feed(context.Background(), u)
			if err != nil {
				t.Fatal(err)
			}
			if tt.want == "" {
				if len(tracks) != 0 {
					t.Fatalf("got %d tracks, want none", len(tracks))
				}
				return
			}
			if len(tracks) != 1 || tracks[0].Path != tt.want || tracks[0].Title != "Untitled episode" {
				t.Fatalf("tracks = %+v, want untitled episode at %q", tracks, tt.want)
			}
			if !playlist.IsURL(tracks[0].Path) {
				t.Errorf("playback does not recognize %q as an HTTP(S) URL", tracks[0].Path)
			}
		})
	}
}

func TestFeedURLSafety(t *testing.T) {
	for _, raw := range []string{
		"", "/local/audio.mp3", "relative.mp3", "//example.com/audio.mp3",
		"file:///etc/passwd", "ssh://example.com/audio.mp3", "data:audio/mpeg,AAAA",
		"ftp://example.com/audio.mp3", "javascript:alert(1)", "https:audio.mp3",
		"https:///audio.mp3", "https://:443/audio.mp3", "https://example.com:bad/audio.mp3",
		"https://user:password@example.com/audio.mp3", "https://@example.com/audio.mp3",
		"https://example.com/%zz", "https://exam ple.com/audio.mp3", "https://example.com/a\nb.mp3",
	} {
		t.Run(raw, func(t *testing.T) {
			if tracks, err := Feed(context.Background(), raw); err == nil || !strings.Contains(err.Error(), "feed URL") || tracks != nil {
				t.Fatalf("Feed(%q) = %+v, %v; want URL validation error", raw, tracks, err)
			}
			escaped := html.EscapeString(raw)
			body := fmt.Sprintf(`<rss xmlns:i="%s"><channel>
<i:image href="%s"/>
<item><enclosure url="%s" type="audio/mpeg"/></item>
<item><enclosure url="https://example.com/safe.mp3"/><i:image href="%s"/></item>
</channel></rss>`, itunesNS, escaped, escaped, escaped)
			tracks, err := Feed(context.Background(), serveFeed(t, body))
			if err != nil {
				t.Fatal(err)
			}
			if len(tracks) != 1 || tracks[0].Path != "https://example.com/safe.mp3" || tracks[0].AlbumArtURL != "" {
				t.Fatalf("unsafe enclosure or artwork survived: %+v", tracks)
			}
		})
	}
}

func TestFeedArtwork(t *testing.T) {
	tests := []struct {
		name, channel, episode, want string
	}{
		{"RSS image", `<image><title>Image title</title><url> https://example.com/rss.jpg </url></image>`, "", "https://example.com/rss.jpg"},
		{"iTunes image", `<i:image href="https://example.com/show.jpg"/>`, "", "https://example.com/show.jpg"},
		{"episode override", `<i:image href="https://example.com/show.jpg"/>`, `<i:image href="HTTPS://example.com/episode.jpg"/>`, "https://example.com/episode.jpg"},
		{"invalid episode fallback", `<i:image href="https://example.com/show.jpg"/>`, `<i:image href="/relative.jpg"/>`, "https://example.com/show.jpg"},
		{"invalid channel fallback", `<i:image href="file:///cover.jpg"/><image><url>https://example.com/rss.jpg</url></image>`, "", "https://example.com/rss.jpg"},
		{"first valid episode image", "", `<i:image href="/relative.jpg"/><i:image href="https://example.com/episode.jpg"/>`, "https://example.com/episode.jpg"},
		{"unrelated namespace", "", `<other:image xmlns:other="urn:other" href="https://example.com/wrong.jpg"/>`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := fmt.Sprintf(`<rss xmlns:i="%s"><channel><title>Show</title>%s<item><enclosure url="https://example.com/audio.mp3"/>%s</item></channel></rss>`, itunesNS, tt.channel, tt.episode)
			tracks, err := Feed(context.Background(), serveFeed(t, body))
			if err != nil || len(tracks) != 1 {
				t.Fatalf("tracks = %+v, err = %v", tracks, err)
			}
			if tracks[0].AlbumArtURL != tt.want || tracks[0].Artist != "Show" {
				t.Errorf("track = %+v, want artwork %q and artist Show", tracks[0], tt.want)
			}
		})
	}
}

func TestFeedDurationsAndEpisodeNumbers(t *testing.T) {
	tests := []struct {
		duration, episode string
		seconds, number   int
	}{
		{"01:35:02", "42", 5702, 42},
		{"36:12", " 7 ", 2172, 7},
		{" 2712 ", "", 2712, 0},
		{"61.9", "0", 61, 0},
		{"1:01.5", "invalid", 61, 0},
		{"", "-3", 0, 0},
		{"nonsense", "1.5", 0, 0},
		{"1:2:3:4", "9999999999999999999999999999", 0, 0},
		{"-10", "1", 0, 1},
	}
	for _, tt := range tests {
		t.Run(tt.duration+"/"+tt.episode, func(t *testing.T) {
			body := fmt.Sprintf(`<rss xmlns:i="%s"><channel><item><enclosure url="https://example.com/audio.mp3"/><i:duration>%s</i:duration><i:episode>%s</i:episode></item></channel></rss>`, itunesNS, tt.duration, tt.episode)
			tracks, err := Feed(context.Background(), serveFeed(t, body))
			if err != nil || len(tracks) != 1 {
				t.Fatalf("tracks = %+v, err = %v", tracks, err)
			}
			if tracks[0].DurationSecs != tt.seconds || tracks[0].TrackNumber != tt.number {
				t.Errorf("duration = %d, number = %d; want %d, %d", tracks[0].DurationSecs, tracks[0].TrackNumber, tt.seconds, tt.number)
			}
		})
	}
}

func TestFeedEncodings(t *testing.T) {
	tests := []struct {
		encoding, prefix, title, want string
	}{
		{"UTF-8", "", "Caf\u00e9", "Caf\u00e9"},
		{"UTF-8", "\xef\xbb\xbf", "Caf\u00e9", "Caf\u00e9"},
		{"ISO-8859-1", "", "Caf\xe9", "Caf\u00e9"},
		{"windows-1252", "", "Publisher\x92s show", "Publisher\u2019s show"},
	}
	for _, tt := range tests {
		t.Run(tt.encoding+tt.prefix, func(t *testing.T) {
			body := tt.prefix + fmt.Sprintf(`<?xml version="1.0" encoding="%s"?><rss><channel><title>%s</title><item><title>%s</title><enclosure url="https://example.com/audio.mp3"/></item></channel></rss>`, tt.encoding, tt.title, tt.title)
			tracks, err := Feed(context.Background(), serveFeed(t, body))
			if err != nil || len(tracks) != 1 {
				t.Fatalf("tracks = %+v, err = %v", tracks, err)
			}
			if tracks[0].Title != tt.want || tracks[0].Artist != tt.want || tracks[0].Album != tt.want {
				t.Errorf("decoded metadata = %+v, want %q", tracks[0], tt.want)
			}
		})
	}
}

func TestFeedErrors(t *testing.T) {
	const emptyRSS = `<rss><channel/></rss>`
	tests := []struct {
		name, body, wantErr string
		status              int
	}{
		{"valid empty RSS", emptyRSS, "", 200},
		{"valid comments", `<!--before-->` + emptyRSS + `<!--after-->`, "", 200},
		{"no playable episodes", `<rss><channel><item><title>Only text</title></item></channel></rss>`, "", 200},
		{"open enclosure", `<rss><channel><item><enclosure></item></channel></rss>`, "", 200},
		{"unknown entity", `<rss><channel><title>&unknown;</title></channel></rss>`, "", 200},
		{"empty", "", "parsing feed", 200},
		{"text", "not XML", "parsing feed", 200},
		{"HTML", `<html><body>Not RSS</body></html>`, "parsing feed", 200},
		{"Atom", `<feed xmlns="http://www.w3.org/2005/Atom"/>`, "parsing feed: cliamp does not support Atom feeds", 200},
		{"missing channel", `<rss/>`, "parsing feed", 200},
		{"nested channel", `<rss><wrapper><channel/></wrapper></rss>`, "parsing feed", 200},
		{"wrong namespace", `<rss xmlns="urn:other"><channel/></rss>`, "parsing feed", 200},
		{"multiple channels", `<rss><channel/><channel/></rss>`, "parsing feed", 200},
		{"multiple roots", emptyRSS + emptyRSS, "parsing feed", 200},
		{"trailing text", emptyRSS + "not XML", "parsing feed", 200},
		{"truncated", `<rss><channel><item>`, "parsing feed", 200},
		{"truncated after episode", `<rss><channel><item><enclosure url="https://example.com/audio.mp3"/></item>`, "parsing feed", 200},
		{"truncated in CDATA after episode", `<rss><channel><item><enclosure url="https://example.com/audio.mp3"/></item><item><description><![CDATA[Two`, "parsing feed", 200},
		{"invalid UTF-8", "<rss><channel><title>\xff</title></channel></rss>", "parsing feed", 200},
		{"unknown charset", `<?xml version="1.0" encoding="not-an-encoding"?>` + emptyRSS, "parsing feed", 200},
		{"not found", emptyRSS, "http status 404", 404},
		{"server error", emptyRSS, "http status 500", 500},
		{"no content", "", "http status 204", 204},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				io.WriteString(w, tt.body)
			}))
			defer srv.Close()
			tracks, err := Feed(context.Background(), srv.URL)
			if tt.wantErr == "" {
				if err != nil || len(tracks) != 0 {
					t.Fatalf("tracks = %+v, err = %v; want empty valid feed", tracks, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.wantErr) || tracks != nil {
				t.Fatalf("tracks = %+v, err = %v; want nil tracks and error containing %q", tracks, err, tt.wantErr)
			}
		})
	}
}

// Publishers put HTML, a bare & and control characters in a feed. They do not
// hide an episode. The parser stops at other mistakes, and it keeps the episodes
// before them.
func TestFeedMistakes(t *testing.T) {
	all := func(title string) []string { return []string{"First", title, "Last"} }
	tests := []struct {
		name, title, rest string // the second of 3 episodes
		want              []string
	}{
		{"HTML entity", "B&nbsp;side", "", all("B\u00a0side")},
		{"bare ampersand", "Q & A", "", all("Q & A")},
		{"ampersand in the URL", "Second", `<link>https://example.com/?a=1&b=2</link>`, all("Second")},
		{"open tag", "Second", "<description>One<br>two</description>", all("Second")},
		{"control character", "Side\vB", "", all("Side B")},
		{"end tag without a start", "Second", "<description>One</p>two</description>", []string{"First"}},
		{"text that is not UTF-8", "Caf\xe9", "", []string{"First"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const audio = `<enclosure url="https://example.com/audio.mp3"/></item>`
			tracks, err := Feed(context.Background(), serveFeed(t, `<rss><channel><item><title>First</title>`+audio+
				`<item><title>`+tt.title+`</title>`+tt.rest+audio+`<item><title>Last</title>`+audio+`</channel></rss>`))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, track := range tracks {
				got = append(got, track.Title)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("episodes = %q, want %q", got, tt.want)
			}
		})
	}
}

// The next try of a download that failed can give the whole feed.
func TestFeedCutDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		io.WriteString(w, `<rss><channel><item><enclosure url="https://example.com/audio.mp3"/></item>`)
	}))
	defer srv.Close()
	if tracks, err := Feed(context.Background(), srv.URL); err == nil {
		t.Fatalf("got %d tracks and no error; want the failed download", len(tracks))
	}
}

func TestFeedRedirectSafety(t *testing.T) {
	for _, target := range []string{"http://user:secret@%s/blocked", "http://@%s/blocked", "ftp://%s/blocked", "file:///blocked"} {
		t.Run(target, func(t *testing.T) {
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.URL.Path == "/blocked" {
					io.WriteString(w, `<rss><channel/></rss>`)
					return
				}
				http.Redirect(w, r, strings.ReplaceAll(target, "%s", r.Host), http.StatusFound)
			}))
			defer srv.Close()
			if _, err := Feed(context.Background(), srv.URL); err == nil {
				t.Fatal("accepted unsafe redirect")
			}
			if got := requests.Load(); got != 1 {
				t.Errorf("made %d requests, want only the original request", got)
			}
		})
	}
}

// The address of a private feed holds a token, so a redirect to another host
// must not send that address along as the Referer.
func TestFeedRedirectHidesTheFeedURL(t *testing.T) {
	var referer []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		referer = r.Header["Referer"]
		io.WriteString(w, `<rss><channel/></rss>`)
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/feed", http.StatusFound)
	}))
	defer srv.Close()
	if _, err := Feed(context.Background(), srv.URL+"/private?token=secret"); err != nil {
		t.Fatal(err)
	}
	if referer != nil {
		t.Errorf("another host got the Referer %q", referer)
	}
}

func TestFeedHTTPSErrorsAndRedirectLimit(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/short":
			w.Header().Set("Content-Length", "1000")
			io.WriteString(w, `<rss><channel/></rss>`)
		default:
			io.WriteString(w, `<rss><channel/></rss>`)
		}
	}))
	defer srv.Close()
	oldClient := httpClient
	client := *httpClient
	client.Transport = srv.Client().Transport
	httpClient = &client
	defer func() { httpClient = oldClient }()
	if client.Timeout != 30*time.Second {
		t.Fatalf("client timeout = %v, want 30s", client.Timeout)
	}
	if _, err := Feed(context.Background(), srv.URL); err != nil {
		t.Fatalf("HTTPS feed: %v", err)
	}
	if _, err := Feed(context.Background(), srv.URL+"/loop"); err == nil || !strings.Contains(err.Error(), "10 redirects") {
		t.Fatalf("redirect loop error = %v", err)
	}
	if _, err := Feed(context.Background(), srv.URL+"/short"); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short response error = %v, want unexpected EOF", err)
	}
	srv.Close()
	if _, err := Feed(context.Background(), srv.URL); err == nil || !strings.Contains(err.Error(), "fetching feed") {
		t.Fatalf("closed server error = %v", err)
	}
}

func TestFeedContextCancellation(t *testing.T) {
	for _, stage := range []string{"before request", "waiting for headers", "reading body"} {
		t.Run(stage, func(t *testing.T) {
			started := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if stage == "reading body" {
					io.WriteString(w, `<rss><channel>`)
					w.(http.Flusher).Flush()
				}
				close(started)
				<-r.Context().Done()
			}))
			defer srv.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if stage == "before request" {
				cancel()
			}
			result := make(chan error, 1)
			go func() {
				_, err := Feed(ctx, srv.URL)
				result <- err
			}()
			if stage != "before request" {
				select {
				case <-started:
				case <-time.After(5 * time.Second):
					t.Fatal("request did not start")
				}
				cancel()
			}
			select {
			case err := <-result:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("error = %v, want context.Canceled", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Feed did not honor cancellation")
			}
		})
	}
}

func TestFeedLimitAndOrder(t *testing.T) {
	var body strings.Builder
	body.WriteString(`<rss><channel><title>Show</title>`)
	for i := 305; i > 0; i-- {
		body.WriteString(`<item><title>Skip</title></item><item><enclosure url="file:///skip.mp3" type="audio/mpeg"/></item>`)
		fmt.Fprintf(&body, `<item><title>Episode %d</title><enclosure url="https://example.com/%d.mp3"/></item>`, i, i)
	}
	body.WriteString(`</channel></rss>`)
	tracks, err := Feed(context.Background(), serveFeed(t, body.String()))
	if err != nil || len(tracks) != 300 {
		t.Fatalf("got %d tracks, err = %v; want 300", len(tracks), err)
	}
	for i, track := range tracks {
		if track.Title != fmt.Sprintf("Episode %d", 305-i) || track.Path != fmt.Sprintf("https://example.com/%d.mp3", 305-i) {
			t.Errorf("track %d = %+v, want episode %d", i, track, 305-i)
		}
	}
}

// Two episodes with one GUID would share their stored position, also when only
// one of them is in the list.
func TestFeedRepeatedGUID(t *testing.T) {
	var body strings.Builder
	body.WriteString(`<rss><channel>
  <item><title>First</title><guid>same</guid><enclosure url="https://example.com/first.mp3"/></item>
  <item><title>Second</title><guid> same </guid><enclosure url="https://example.com/second.mp3"/></item>
  <item><title>Own</title><guid>own</guid><enclosure url="https://example.com/own.mp3"/></item>
  <item><title>Not playable</title><guid>own</guid></item>
  <item><title>No GUID</title><enclosure url="https://example.com/none.mp3"/></item>
  <item><title>Past the limit too</title><guid>old</guid><enclosure url="https://example.com/new.mp3"/></item>`)
	for i := range maxFeedEpisodes {
		fmt.Fprintf(&body, `<item><guid>%d</guid><enclosure url="https://example.com/%d.mp3"/></item>`, i, i)
	}
	body.WriteString(`<item><guid>old</guid><enclosure url="https://example.com/old.mp3"/></item></channel></rss>`)
	tracks, err := Feed(t.Context(), serveFeed(t, body.String()))
	if err != nil || len(tracks) != maxFeedEpisodes {
		t.Fatalf("got %d tracks, err = %v; want %d", len(tracks), err, maxFeedEpisodes)
	}
	for i, want := range []string{
		"https://example.com/first.mp3", "https://example.com/second.mp3", "own",
		"https://example.com/none.mp3", "https://example.com/new.mp3", "0",
	} {
		if got := tracks[i].Meta(provider.MetaPodcastGUID); got != want {
			t.Errorf("%s: GUID = %q, want %q", tracks[i].Title, got, want)
		}
	}
}

func TestAtFeedLimit(t *testing.T) {
	feed := func(n int) []playlist.Track {
		var body strings.Builder
		body.WriteString(`<rss><channel>`)
		for i := range n {
			fmt.Fprintf(&body, `<item><enclosure url="https://example.com/%d.mp3"/></item>`, i)
		}
		body.WriteString(`</channel></rss>`)
		tracks, err := Feed(context.Background(), serveFeed(t, body.String()))
		if err != nil {
			t.Fatal(err)
		}
		return tracks
	}
	long, short := feed(400), feed(299)
	for _, tt := range []struct {
		name   string
		tracks []playlist.Track
		want   bool
	}{
		{"long feed", long, true},
		{"short feed", short, false},
		{"2 feeds", append(short[:299:299], long[0]), false},
		{"no feed", make([]playlist.Track, len(long)), false},
		{"nothing", nil, false},
	} {
		if got := AtFeedLimit(tt.tracks); got != tt.want {
			t.Errorf("%s: AtFeedLimit = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestFeedOldestFirstKeepsNewest(t *testing.T) {
	// A long-running show listing oldest-first: the newest episodes sit past
	// the limit and must still be the ones returned, newest first.
	start := time.Date(2020, 1, 29, 21, 26, 0, 0, time.UTC)
	var body strings.Builder
	body.WriteString(`<rss><channel><title>Show</title>`)
	for i := 1; i <= 2076; i++ {
		fmt.Fprintf(&body, `<item><title>Episode %d</title><pubDate>%s</pubDate><enclosure url="https://example.com/%d.mp3"/></item>`,
			i, start.AddDate(0, 0, i).Format(time.RFC1123Z), i)
	}
	body.WriteString(`</channel></rss>`)
	tracks, err := Feed(context.Background(), serveFeed(t, body.String()))
	if err != nil || len(tracks) != 300 {
		t.Fatalf("got %d tracks, err = %v; want 300", len(tracks), err)
	}
	for i, track := range tracks {
		if want := fmt.Sprintf("Episode %d", 2076-i); track.Title != want {
			t.Fatalf("track %d = %q, want %q", i, track.Title, want)
		}
	}
	if got, want := tracks[0].Meta(provider.MetaPodcastPublished), start.AddDate(0, 0, 2076).Format(time.DateOnly); got != want {
		t.Errorf("newest published = %q, want %q", got, want)
	}
}

func TestFeedDateOrder(t *testing.T) {
	// Full timestamps order same-day episodes, zones are honoured, equal
	// times keep feed order, and undated episodes trail in feed order.
	body := `<rss><channel>
  <item><title>Undated A</title><enclosure url="https://example.com/a.mp3"/></item>
  <item><title>Morning</title><pubDate>Fri, 18 Sep 2026 09:00:00 +0000</pubDate><enclosure url="https://example.com/b.mp3"/></item>
  <item><title>Evening</title><pubDate>Fri, 18 Sep 2026 19:30:00 +0200</pubDate><enclosure url="https://example.com/c.mp3"/></item>
  <item><title>Unparseable</title><pubDate>sometime</pubDate><enclosure url="https://example.com/d.mp3"/></item>
  <item><title>Evening again</title><pubDate>2026-09-18T17:30:00Z</pubDate><enclosure url="https://example.com/e.mp3"/></item>
  <item><title>Noon, earlier by zone</title><pubDate>Fri, 18 Sep 2026 12:00:00 +0400</pubDate><enclosure url="https://example.com/f.mp3"/></item>
</channel></rss>`
	tracks, err := Feed(context.Background(), serveFeed(t, body))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Evening", "Evening again", "Morning", "Noon, earlier by zone", "Undated A", "Unparseable"}
	got := make([]string, len(tracks))
	for i, track := range tracks {
		got[i] = track.Title
	}
	if !slices.Equal(got, want) {
		t.Fatalf("order = %q, want %q", got, want)
	}
}

func TestFeedBodyLimit(t *testing.T) {
	const prefix = `<rss><channel><item><enclosure url="https://example.com/audio.mp3"/></item><description>`
	const suffix = `</description></channel></rss>`
	for _, size := range []int{maxFeedBody, maxFeedBody + 1} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(size))
				io.WriteString(w, prefix)
				chunk := strings.Repeat(" ", 8192)
				for remaining := size - len(prefix) - len(suffix); remaining > 0; {
					n := min(remaining, len(chunk))
					if _, err := io.WriteString(w, chunk[:n]); err != nil {
						return
					}
					remaining -= n
				}
				io.WriteString(w, suffix)
			}))
			defer srv.Close()
			// Over the cap, the read stops inside the description; the
			// episode parsed before it is kept.
			tracks, err := Feed(context.Background(), srv.URL)
			if err != nil || len(tracks) != 1 {
				t.Fatalf("%d bytes: got %d tracks, err = %v; want 1 track", size, len(tracks), err)
			}
		})
	}
}

func TestFeedBodyLimitKeepsNewestParsed(t *testing.T) {
	// An oldest-first feed past the cap: the cap cuts an item short, and the
	// newest 300 of the episodes parsed before it come back, newest first.
	start := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<rss><channel><title>Show</title>`)
		for i := 1; i <= 305; i++ {
			fmt.Fprintf(w, `<item><title>Episode %d</title><pubDate>%s</pubDate><enclosure url="https://example.com/%d.mp3"/></item>`,
				i, start.AddDate(0, 0, i).Format(time.RFC1123Z), i)
		}
		io.WriteString(w, `<item><title>Cut off</title><pubDate>`+start.AddDate(0, 0, 400).Format(time.RFC1123Z)+`</pubDate><description>`)
		chunk := strings.Repeat(" ", 8192)
		for written := 0; written <= maxFeedBody; written += len(chunk) {
			if _, err := io.WriteString(w, chunk); err != nil {
				return
			}
		}
		io.WriteString(w, `</description><enclosure url="https://example.com/cut.mp3"/></item></channel></rss>`)
	}))
	defer srv.Close()
	tracks, err := Feed(context.Background(), srv.URL)
	if err != nil || len(tracks) != 300 {
		t.Fatalf("got %d tracks, err = %v; want 300", len(tracks), err)
	}
	for i, track := range tracks {
		if want := fmt.Sprintf("Episode %d", 305-i); track.Title != want {
			t.Fatalf("track %d = %q, want %q", i, track.Title, want)
		}
	}
}

func TestFeedBoundedSelectionMatchesFullSort(t *testing.T) {
	// More episodes than the bounded buffer holds, in scrambled order, with many equal
	// publication times and some undated episodes: the result must equal sorting them
	// all at once, keeping feed order for equal times and undated ones last.
	type entry struct {
		title  string
		date   time.Time
		undate bool
	}
	start := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC)
	var entries []entry
	var body strings.Builder
	body.WriteString(`<rss><channel><title>Show</title>`)
	for i := range 2000 {
		e := entry{title: fmt.Sprintf("Episode %d", i), date: start.AddDate(0, 0, (i*37)%90), undate: i%13 == 0}
		entries = append(entries, e)
		if e.undate {
			fmt.Fprintf(&body, `<item><title>%s</title><enclosure url="https://example.com/%d.mp3"/></item>`, e.title, i)
		} else {
			fmt.Fprintf(&body, `<item><title>%s</title><pubDate>%s</pubDate><enclosure url="https://example.com/%d.mp3"/></item>`,
				e.title, e.date.Format(time.RFC1123Z), i)
		}
	}
	body.WriteString(`</channel></rss>`)
	slices.SortStableFunc(entries, func(a, b entry) int {
		if a.undate || b.undate {
			switch {
			case a.undate && b.undate:
				return 0
			case a.undate:
				return 1
			}
			return -1
		}
		return b.date.Compare(a.date)
	})
	tracks, err := Feed(context.Background(), serveFeed(t, body.String()))
	if err != nil || len(tracks) != maxFeedEpisodes {
		t.Fatalf("got %d tracks, err = %v; want %d", len(tracks), err, maxFeedEpisodes)
	}
	for i, track := range tracks {
		if track.Title != entries[i].title {
			t.Fatalf("track %d = %q, want %q", i, track.Title, entries[i].title)
		}
	}
}

func TestFeedBoundedSelectionKeepsUndatedOrder(t *testing.T) {
	// 200 dated and 500 undated episodes, more than the intermediate trim holds: the
	// undated ones kept follow the dated ones in feed order.
	start := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC)
	var body strings.Builder
	body.WriteString(`<rss><channel><title>Show</title>`)
	for i := range 700 {
		if i < 200 {
			fmt.Fprintf(&body, `<item><title>Episode %d</title><pubDate>%s</pubDate><enclosure url="https://example.com/%d.mp3"/></item>`,
				i, start.AddDate(0, 0, i).Format(time.RFC1123Z), i)
			continue
		}
		fmt.Fprintf(&body, `<item><title>Episode %d</title><enclosure url="https://example.com/%d.mp3"/></item>`, i, i)
	}
	body.WriteString(`</channel></rss>`)
	tracks, err := Feed(context.Background(), serveFeed(t, body.String()))
	if err != nil || len(tracks) != maxFeedEpisodes {
		t.Fatalf("got %d tracks, err = %v; want %d", len(tracks), err, maxFeedEpisodes)
	}
	var want []string
	for i := 199; i >= 0; i-- {
		want = append(want, fmt.Sprintf("Episode %d", i))
	}
	for i := 200; i < maxFeedEpisodes; i++ {
		want = append(want, fmt.Sprintf("Episode %d", i))
	}
	for i, track := range tracks {
		if track.Title != want[i] {
			t.Fatalf("track %d = %q, want %q", i, track.Title, want[i])
		}
	}
}

func TestFeedClientTimeout(t *testing.T) {
	// The server sends some episodes, then stalls until the client times out: past
	// maxFeedEpisodes the parsed ones stand, as main returned them; before, it fails.
	oldClient := httpClient
	client := *httpClient
	client.Timeout = 500 * time.Millisecond
	httpClient = &client
	defer func() { httpClient = oldClient }()
	start := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, sent := range []int{305, 10} {
		t.Run(strconv.Itoa(sent), func(t *testing.T) {
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, `<rss><channel><title>Show</title>`)
				for i := 1; i <= sent; i++ {
					fmt.Fprintf(w, `<item><title>Episode %d</title><pubDate>%s</pubDate><enclosure url="https://example.com/%d.mp3"/></item>`,
						i, start.AddDate(0, 0, i).Format(time.RFC1123Z), i)
				}
				w.(http.Flusher).Flush()
				<-release
			}))
			defer srv.Close()
			defer close(release)
			tracks, err := Feed(context.Background(), srv.URL)
			if sent < maxFeedEpisodes {
				if err == nil {
					t.Fatalf("got %d tracks and no error; want the timeout", len(tracks))
				}
				return
			}
			if err != nil || len(tracks) != maxFeedEpisodes || tracks[0].Title != fmt.Sprintf("Episode %d", sent) {
				t.Fatalf("got %d tracks, err = %v; want %d, newest first", len(tracks), err, maxFeedEpisodes)
			}
		})
	}
}

func TestFeedKeepsEpisodesBeforeXMLError(t *testing.T) {
	start := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, broken := range []string{"<item><title>Not UTF-8: \xff</title></item></channel></rss>", "</wrong>"} {
		for _, sent := range []int{305, 10, 1} {
			t.Run(fmt.Sprintf("%d and %q", sent, broken), func(t *testing.T) {
				var b strings.Builder
				b.WriteString(`<rss><channel><title>Show</title>`)
				for i := 1; i <= sent; i++ {
					fmt.Fprintf(&b, `<item><title>Episode %d</title><pubDate>%s</pubDate><enclosure url="https://example.com/%d.mp3"/></item>`,
						i, start.AddDate(0, 0, i).Format(time.RFC1123Z), i)
				}
				b.WriteString(broken)
				tracks, err := Feed(context.Background(), serveFeed(t, b.String()))
				want := min(sent, maxFeedEpisodes)
				if err != nil || len(tracks) != want || tracks[0].Title != fmt.Sprintf("Episode %d", sent) {
					t.Fatalf("got %d tracks, err = %v; want %d, newest first", len(tracks), err, want)
				}
			})
		}
	}
}

func TestFeedStructureErrorAfterLimit(t *testing.T) {
	// Bad structure past maxFeedEpisodes keeps the parsed episodes, as the old
	// 300-item read never reached it; before that, the feed fails.
	start := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC)
	for name, tail := range map[string]string{
		"text after root": `</channel></rss>trailing text`,
		"second root":     `</channel></rss><rss></rss>`,
		"second channel":  `</channel><channel></channel></rss>`,
	} {
		for _, sent := range []int{305, 10} {
			t.Run(fmt.Sprintf("%s/%d", name, sent), func(t *testing.T) {
				var b strings.Builder
				b.WriteString(`<rss><channel><title>Show</title>`)
				for i := 1; i <= sent; i++ {
					fmt.Fprintf(&b, `<item><title>Episode %d</title><pubDate>%s</pubDate><enclosure url="https://example.com/%d.mp3"/></item>`,
						i, start.AddDate(0, 0, i).Format(time.RFC1123Z), i)
				}
				b.WriteString(tail)
				tracks, err := Feed(context.Background(), serveFeed(t, b.String()))
				if sent < maxFeedEpisodes {
					if err == nil {
						t.Fatalf("got %d tracks and no error; want the structure error", len(tracks))
					}
					return
				}
				if err != nil || len(tracks) != maxFeedEpisodes || tracks[0].Title != fmt.Sprintf("Episode %d", sent) {
					t.Fatalf("got %d tracks, err = %v; want %d, newest first", len(tracks), err, maxFeedEpisodes)
				}
			})
		}
	}
}

func TestFeedCallerDeadline(t *testing.T) {
	// The server stalls after some episodes until the caller's deadline: past
	// maxFeedEpisodes the parsed ones stand; before, the deadline is the error.
	start := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, sent := range []int{305, 10} {
		t.Run(strconv.Itoa(sent), func(t *testing.T) {
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, `<rss><channel><title>Show</title>`)
				for i := 1; i <= sent; i++ {
					fmt.Fprintf(w, `<item><title>Episode %d</title><pubDate>%s</pubDate><enclosure url="https://example.com/%d.mp3"/></item>`,
						i, start.AddDate(0, 0, i).Format(time.RFC1123Z), i)
				}
				w.(http.Flusher).Flush()
				<-release
			}))
			defer srv.Close()
			defer close(release)
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			tracks, err := Feed(ctx, srv.URL)
			if sent < maxFeedEpisodes {
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("got %d tracks, err = %v; want context.DeadlineExceeded", len(tracks), err)
				}
				return
			}
			if err != nil || len(tracks) != maxFeedEpisodes || tracks[0].Title != fmt.Sprintf("Episode %d", sent) {
				t.Fatalf("got %d tracks, err = %v; want %d, newest first", len(tracks), err, maxFeedEpisodes)
			}
		})
	}
}

func TestFeedNamedZones(t *testing.T) {
	// 09:30 EST is 14:30 UTC, after 12:00 GMT, whether or not the system knows EST.
	body := `<rss><channel>
  <item><title>Noon GMT</title><pubDate>Thu, 01 Oct 2026 12:00:00 GMT</pubDate><enclosure url="https://example.com/a.mp3"/></item>
  <item><title>Morning EST</title><pubDate>Thu, 01 Oct 2026 09:30:00 EST</pubDate><enclosure url="https://example.com/b.mp3"/></item>
  <item><title>Early PDT</title><pubDate>Thu, 01 Oct 2026 05:30:00 PDT</pubDate><enclosure url="https://example.com/c.mp3"/></item>
</channel></rss>`
	tracks, err := Feed(context.Background(), serveFeed(t, body))
	if err != nil {
		t.Fatal(err)
	}
	got := []string{tracks[0].Title, tracks[1].Title, tracks[2].Title}
	if want := []string{"Morning EST", "Early PDT", "Noon GMT"}; !slices.Equal(got, want) {
		t.Errorf("order = %q, want %q", got, want)
	}
	if got := tracks[0].Meta(provider.MetaPodcastPublished); got != "2026-10-01" {
		t.Errorf("published = %q, want the date as written", got)
	}
}

func serveFeed(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/feed"
}
