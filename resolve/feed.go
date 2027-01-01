package resolve

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"golang.org/x/net/html/charset"
)

const (
	maxFeedBody     = 32 << 20
	maxFeedEpisodes = 300
	itunesNS        = "http://www.itunes.com/dtds/podcast-1.0.dtd"
)

// Feed fetches a publisher RSS feed directly, including extensionless URLs.
// It accepts only absolute HTTP(S) URLs without userinfo, including redirects,
// and uses the shared 30-second client with caller-controlled cancellation.
// It reads at most 32 MiB, keeping the episodes parsed before the cap cuts a
// larger feed short, before the client times out once 300 are parsed, or
// before an XML error that the parser cannot pass, and
// returns the newest 300 playable episodes, newest first by publication date. Feeds do not promise an order, and long-running
// shows often list oldest-first, so the whole feed is read before the limit
// applies. Episodes sharing a publication time keep their feed order, and
// undated episodes follow the dated ones in feed order. Tracks retain the
// original feed URL and episode GUID in podcast.feed and podcast.guid
// metadata; a GUID that is missing, or that the feed gives to more than one
// episode, falls back to the audio URL.
// Valid publication dates are retained as YYYY-MM-DD in podcast.published.
func Feed(ctx context.Context, feedURL string) ([]playlist.Track, error) {
	u := feedHTTPURL(feedURL)
	if u == nil {
		return nil, fmt.Errorf("feed URL must be an absolute HTTP(S) URL without userinfo")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("creating feed request: %w", err)
	}
	// Keep the stricter redirect policy local to feeds, not M3U/PLS requests.
	client := *httpClient
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if feedHTTPURL(req.URL.String()) == nil {
			return fmt.Errorf("feed redirect must be an absolute HTTP(S) URL without userinfo")
		}
		return httpclient.CheckRedirect(req, via)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching feed: %w", httpclient.SanitizeURLError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http status %s", resp.Status)
	}

	body := &io.LimitedReader{R: resp.Body, N: maxFeedBody}
	dec := xml.NewDecoder(feedText{body})
	dec.CharsetReader = charset.NewReaderLabel
	// Publishers put HTML in a feed, such as &nbsp;, a bare & or an open <br>.
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	var episodes []feedEpisode
	// guids counts each GUID in the whole feed, also past the episode limit.
	guids := map[string]int{}
	var channelTitle, channelArt string
	var seenRSS, seenChannel bool
	// keepParsed reports whether err only cut the feed short, so the episodes
	// parsed so far stand: the cap stopped the read, or any error, a deadline included,
	// came after maxFeedEpisodes, where parsing used to stop. An XML error comes back
	// with each download, so the episodes before it stand too. A cancellation stays an
	// error. A failed download and a feed without its end do too, because the next try
	// can give the whole feed.
	keepParsed := func(err error) bool {
		if !seenChannel || errors.Is(ctx.Err(), context.Canceled) {
			return false
		}
		if syntax, ok := errors.AsType[*xml.SyntaxError](err); ok && len(episodes) > 0 && !strings.HasPrefix(syntax.Msg, "unexpected EOF") {
			return true
		}
		return body.N == 0 || len(episodes) >= maxFeedEpisodes
	}
	depth := 0
	for {
		if err := ctx.Err(); err != nil {
			if keepParsed(err) {
				break
			}
			return nil, fmt.Errorf("parsing feed: %w", err)
		}
		token, err := dec.Token()
		if err == io.EOF {
			if !seenRSS || !seenChannel {
				return nil, fmt.Errorf("parsing feed: expected RSS with a channel")
			}
			break
		}
		if err != nil {
			if keepParsed(err) {
				break
			}
			return nil, fmt.Errorf("parsing feed: %w", err)
		}
		switch token := token.(type) {
		case xml.StartElement:
			switch depth {
			case 0:
				if !seenRSS && token.Name.Local == "feed" {
					err = errors.New("cliamp does not support Atom feeds")
					break
				}
				if seenRSS || token.Name != (xml.Name{Local: "rss"}) {
					err = errors.New("expected a single RSS root")
					break
				}
				seenRSS = true
				depth++
			case 1:
				if token.Name != (xml.Name{Local: "channel"}) {
					err = dec.Skip()
					break
				}
				if seenChannel {
					err = errors.New("multiple RSS channels")
					break
				}
				seenChannel = true
				depth++
			case 2:
				switch token.Name {
				case xml.Name{Local: "title"}:
					err = dec.DecodeElement(&channelTitle, &token)
					// Decoded once here, so the tracks share one string.
					channelTitle = html.UnescapeString(channelTitle)
				case xml.Name{Local: "image"}, xml.Name{Space: itunesNS, Local: "image"}:
					var image struct {
						Href string `xml:"href,attr"`
						URL  string `xml:"url"`
					}
					err = dec.DecodeElement(&image, &token)
					for _, raw := range []string{image.Href, image.URL} {
						if art := feedHTTPURL(raw); channelArt == "" && art != nil {
							channelArt = art.String()
						}
					}
				case xml.Name{Local: "item"}:
					var item struct {
						Title    itemTitle `xml:"title"`
						GUID     string    `xml:"guid"`
						PubDate  string    `xml:"pubDate"`
						Duration string    `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd duration"`
						Episode  string    `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd episode"`
						Images   []struct {
							Href string `xml:"href,attr"`
						} `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd image"`
						Enclosures []struct {
							URL  string `xml:"url,attr"`
							Type string `xml:"type,attr"`
						} `xml:"enclosure"`
					}
					if err = dec.DecodeElement(&item, &token); err != nil {
						break
					}
					for _, enclosure := range item.Enclosures {
						audio := feedHTTPURL(enclosure.URL)
						if audio == nil {
							continue
						}
						mediaType := strings.TrimSpace(enclosure.Type)
						if mediaType != "" {
							var err error
							mediaType, _, err = mime.ParseMediaType(mediaType)
							if err != nil {
								continue
							}
						}
						switch {
						case mediaType == "", mediaType == "application/octet-stream", mediaType == "binary/octet-stream":
							if !playlist.IsAudioFile(audio.Path) {
								continue
							}
						case strings.HasPrefix(mediaType, "audio/"), mediaType == "application/ogg":
						default:
							continue
						}
						title := item.Title.plain
						if title == "" {
							title = item.Title.itunes
						}
						if title == "" {
							title = "Untitled episode"
						}
						guid := strings.TrimSpace(item.GUID)
						if guid == "" {
							guid = audio.String()
						}
						guids[guid]++
						number, err := strconv.Atoi(strings.TrimSpace(item.Episode))
						if err != nil || number < 0 {
							number = 0
						}
						track := playlist.Track{
							Path:         audio.String(),
							Title:        title,
							Stream:       true,
							DurationSecs: parseItunesDuration(item.Duration),
							TrackNumber:  number,
							ProviderMeta: map[string]string{provider.MetaPodcastFeed: feedURL, provider.MetaPodcastGUID: guid},
						}
						pubDate := strings.TrimSpace(item.PubDate)
						published, err := mail.ParseDate(pubDate)
						if err != nil {
							published, err = time.Parse(time.RFC3339, pubDate)
						}
						if err == nil {
							published = withRFC822Offset(published)
							track.ProviderMeta[provider.MetaPodcastPublished] = published.Format(time.DateOnly)
						} else {
							published = time.Time{}
						}
						for _, image := range item.Images {
							if art := feedHTTPURL(image.Href); art != nil {
								track.AlbumArtURL = art.String()
								break
							}
						}
						episodes = append(episodes, feedEpisode{track: track, published: published})
						// Keep memory bounded on a feed of many small items: trimming to the
						// newest maxFeedEpisodes at twice that size gives the same result as
						// one sort at the end, since the sort is stable.
						if len(episodes) == 2*maxFeedEpisodes {
							episodes = newestEpisodes(episodes)
						}
						break
					}
				default:
					err = dec.Skip()
				}
			}
		case xml.EndElement:
			depth--
		case xml.CharData:
			text := strings.TrimSpace(string(token))
			if depth == 0 && text != "" && !(!seenRSS && text == "\ufeff") {
				err = errors.New("text outside RSS root")
			}
		}
		if err != nil {
			if keepParsed(err) {
				break
			}
			return nil, fmt.Errorf("parsing feed: %w", err)
		}
	}
	episodes = newestEpisodes(episodes)
	tracks := make([]playlist.Track, len(episodes))
	for i, episode := range episodes {
		tracks[i] = episode.track
		// A GUID that the feed repeats does not tell its episodes apart.
		if meta := tracks[i].ProviderMeta; guids[meta[provider.MetaPodcastGUID]] > 1 {
			meta[provider.MetaPodcastGUID] = tracks[i].Path
		}
	}
	// Channel metadata may follow items; apply it after the whole feed is read.
	for i := range tracks {
		tracks[i].Artist = strings.TrimSpace(channelTitle)
		tracks[i].Album = tracks[i].Artist
		if tracks[i].AlbumArtURL == "" {
			tracks[i].AlbumArtURL = channelArt
		}
	}
	return tracks, nil
}

// feedText reads a feed and replaces the control characters that XML does not
// allow with spaces. The escape character stays, because some encodings use it.
type feedText struct{ r io.Reader }

func (t feedText) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	for i, c := range p[:n] {
		if c < ' ' && c != '\t' && c != '\n' && c != '\r' && c != '\x1b' {
			p[i] = ' '
		}
	}
	return n, err
}

// rfc822Offsets are the named zones RFC 822 defines, in seconds east of UTC.
var rfc822Offsets = map[string]int{
	"EST": -5 * 3600, "EDT": -4 * 3600, "CST": -6 * 3600, "CDT": -5 * 3600,
	"MST": -7 * 3600, "MDT": -6 * 3600, "PST": -8 * 3600, "PDT": -7 * 3600,
}

// withRFC822Offset gives a time parsed with one of those zone names its offset.
// time.Parse sets offset zero for a zone name the local system does not know,
// which would put 09:30 EST five hours before it happened.
func withRFC822Offset(t time.Time) time.Time {
	name, offset := t.Zone()
	if fixed, ok := rfc822Offsets[name]; ok && offset == 0 {
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.FixedZone(name, fixed))
	}
	return t
}

// itemTitle holds the titles of a feed item. The tag `xml:"title"` also matches
// <itunes:title>, which must not replace the plain <title>, and titles in other namespaces.
type itemTitle struct{ plain, itunes string }

func (t *itemTitle) UnmarshalXML(dec *xml.Decoder, start xml.StartElement) error {
	var text string
	if err := dec.DecodeElement(&text, &start); err != nil {
		return err
	}
	// Publishers put HTML entities such as &quot; inside CDATA, where XML leaves them as is.
	text = strings.TrimSpace(html.UnescapeString(text))
	switch {
	case text == "":
	case start.Name.Space == "":
		t.plain = text
	case start.Name.Space == itunesNS:
		t.itunes = text
	}
	return nil
}

// newestEpisodes sorts episodes newest first, undated ones last, keeping feed order
// for equal times, and returns the first maxFeedEpisodes of them.
func newestEpisodes(episodes []feedEpisode) []feedEpisode {
	slices.SortStableFunc(episodes, func(a, b feedEpisode) int {
		switch aUndated, bUndated := a.published.IsZero(), b.published.IsZero(); {
		case aUndated && bUndated:
			return 0
		case aUndated:
			return 1
		case bUndated:
			return -1
		}
		return b.published.Compare(a.published)
	})
	return episodes[:min(len(episodes), maxFeedEpisodes)]
}

// AtFeedLimit reports whether tracks are as many episodes of 1 feed as Feed
// returns. The feed can then hold older episodes.
func AtFeedLimit(tracks []playlist.Track) bool {
	if len(tracks) != maxFeedEpisodes {
		return false
	}
	feed := tracks[0].Meta(provider.MetaPodcastFeed)
	return feed != "" && !slices.ContainsFunc(tracks, func(track playlist.Track) bool {
		return track.Meta(provider.MetaPodcastFeed) != feed
	})
}

// feedEpisode pairs a parsed episode with its full publication time, which
// orders same-day episodes that the YYYY-MM-DD metadata cannot. A zero time
// means the item had no parseable date.
type feedEpisode struct {
	track     playlist.Track
	published time.Time
}

func feedHTTPURL(raw string) *url.URL {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return nil
	}
	return u
}
