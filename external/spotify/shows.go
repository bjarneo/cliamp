package spotify

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/bjarneo/cliamp/playlist"
)

const (
	showOffset = "spotify.showOffset"
	showPrefix = "spotify:show:"
)

func showRow(id, name, publisher string, offset int) playlist.Track {
	row := playlist.Track{
		Path:         showPrefix + id,
		Title:        name,
		Artist:       publisher,
		Album:        name,
		ProviderMeta: map[string]string{playlist.MetaKind: playlist.MetaKindPodcastShow, showOffset: strconv.Itoa(offset)},
	}
	if offset > 0 {
		row.Title = "More episodes…"
	}
	return row
}

// ShowEpisodes returns a page of episodes in Spotify's order.
func (p *SpotifyProvider) ShowEpisodes(ctx context.Context, show playlist.Track) ([]playlist.Track, error) {
	id, ok := strings.CutPrefix(show.Path, showPrefix)
	offset, err := strconv.Atoi(show.Meta(showOffset))
	if !ok || id == "" || err != nil || offset < 0 {
		return nil, fmt.Errorf("spotify: invalid show page")
	}
	if err := p.ensureSession(); err != nil {
		return nil, err
	}
	q := url.Values{"limit": {strconv.Itoa(spotifyTrackPageSize)}, "offset": {strconv.Itoa(offset)}}
	resp, err := p.webAPI(ctx, "GET", "/v1/shows/"+url.PathEscape(id)+"/episodes", q)
	if err != nil {
		return nil, fmt.Errorf("spotify: load episodes: %w", err)
	}
	var page struct {
		Items []*spotifyItem `json:"items"`
		Next  string         `json:"next"`
	}
	if err := decodeBody(resp, &page); err != nil {
		return nil, fmt.Errorf("spotify: parse episodes: %w", err)
	}
	var rows []playlist.Track
	for _, item := range page.Items {
		if item == nil || item.ID == "" {
			continue
		}
		item.Type = "episode"
		item.Show.Name = show.Album
		if item.URI == "" {
			item.URI = "spotify:episode:" + item.ID
		}
		rows = append(rows, trackFromItem(item))
	}
	if page.Next != "" && len(page.Items) > 0 {
		rows = append(rows, showRow(id, show.Album, "", offset+len(page.Items)))
	}
	return rows, nil
}
