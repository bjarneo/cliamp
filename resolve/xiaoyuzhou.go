package resolve

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/bjarneo/cliamp/playlist"
)

var (
	xiaoyuzhouSchemaScriptRe = regexp.MustCompile(`(?s)<script[^>]+name="schema:podcast-show"[^>]*>(.*?)</script>`)
	isoDurationRe            = regexp.MustCompile(`^PT(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?$`)
	metaTagRe                = regexp.MustCompile(`<meta\s[^>]*>`)
	metaAttrRe               = regexp.MustCompile(`(\w+)="([^"]+)"`)
)

func resolveXiaoyuzhouEpisode(ctx context.Context, pageURL string) ([]playlist.Track, error) {
	resp, err := httpGet(ctx, pageURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http status %s", resp.Status)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20)) // 2 MB cap
	if err != nil {
		return nil, fmt.Errorf("reading page: %w", err)
	}

	track, err := parseXiaoyuzhouEpisodeHTML(pageURL, string(body))
	if err != nil {
		return nil, err
	}
	return []playlist.Track{track}, nil
}

func parseXiaoyuzhouEpisodeHTML(pageURL, doc string) (playlist.Track, error) {
	audioURL := extractMetaContent(doc, "property", "og:audio")
	title := extractMetaContent(doc, "property", "og:title")

	var schema struct {
		Name            string `json:"name"`
		TimeRequired    string `json:"timeRequired"`
		AssociatedMedia struct {
			ContentURL string `json:"contentUrl"`
		} `json:"associatedMedia"`
		PartOfSeries struct {
			Name string `json:"name"`
		} `json:"partOfSeries"`
	}
	if raw := extractXiaoyuzhouSchemaJSON(doc); raw != "" {
		if err := json.Unmarshal([]byte(raw), &schema); err != nil && audioURL == "" {
			return playlist.Track{}, fmt.Errorf("parsing schema.org JSON-LD: %w", err)
		}
	}

	if audioURL == "" {
		audioURL = schema.AssociatedMedia.ContentURL
	}
	if audioURL == "" {
		return playlist.Track{}, fmt.Errorf("audio URL not found")
	}
	if !isValidXiaoyuzhouAudioURL(audioURL) {
		return playlist.Track{}, fmt.Errorf("invalid audio URL %q", audioURL)
	}
	if title == "" {
		title = schema.Name
	}
	if title == "" {
		title = pageURL
	}

	return playlist.Track{
		Path:         audioURL,
		Title:        title,
		Artist:       schema.PartOfSeries.Name,
		Stream:       true,
		DurationSecs: parseISODurationSeconds(schema.TimeRequired),
	}, nil
}

// isValidXiaoyuzhouAudioURL requires an http or https URL with a host and no userinfo.
func isValidXiaoyuzhouAudioURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "http" || scheme == "https") && u.Host != "" && u.User == nil
}

func extractXiaoyuzhouSchemaJSON(doc string) string {
	m := xiaoyuzhouSchemaScriptRe.FindStringSubmatch(doc)
	if len(m) < 2 {
		return ""
	}
	return strings.TrimSpace(m[1])
}

func extractMetaContent(doc, attr, value string) string {
	for _, tag := range metaTagRe.FindAllString(doc, -1) {
		attrs := make(map[string]string)
		for _, m := range metaAttrRe.FindAllStringSubmatch(tag, -1) {
			attrs[m[1]] = m[2]
		}
		if attrs[attr] == value {
			if c := attrs["content"]; c != "" {
				return html.UnescapeString(c)
			}
		}
	}
	return ""
}

func parseISODurationSeconds(raw string) int {
	m := isoDurationRe.FindStringSubmatch(strings.TrimSpace(raw))
	if len(m) == 0 {
		return 0
	}
	// Each part is at most the bound, so the sum of 3 scaled parts fits an int64.
	var total int64
	for i, scale := range [...]int64{3600, 60, 1} {
		if m[i+1] == "" {
			continue
		}
		part, err := strconv.ParseInt(m[i+1], 10, 64)
		if err != nil || part > playlist.MaxDurationSecs {
			return 0
		}
		total += part * scale
	}
	if total > playlist.MaxDurationSecs {
		return 0
	}
	return int(total)
}
