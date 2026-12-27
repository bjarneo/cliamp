package spotify

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/bjarneo/cliamp/playlist"
)

const showPrefix = "spotify:show:"

func showRow(id, name, publisher string) playlist.Track {
	return playlist.Track{
		Path:         showPrefix + id,
		Title:        name,
		Artist:       publisher,
		Album:        name,
		ProviderMeta: map[string]string{playlist.MetaKind: playlist.MetaKindPodcastShow},
	}
}

// ShowEpisodes returns a page of episodes in Spotify's order.
func (p *SpotifyProvider) ShowEpisodes(ctx context.Context, show playlist.Track, offset int) ([]playlist.Track, int, error) {
	id, ok := strings.CutPrefix(show.Path, showPrefix)
	if !ok || id == "" || offset < 0 {
		return nil, 0, fmt.Errorf("spotify: invalid show page")
	}
	if err := p.ensureSession(); err != nil {
		return nil, 0, err
	}
	// A page of unavailable episodes can still have a successor.
	for {
		rows, next, err := p.showEpisodesPage(ctx, id, show.Title, offset)
		if err != nil || len(rows) > 0 || next <= offset {
			return rows, next, err
		}
		offset = next
	}
}

func (p *SpotifyProvider) showEpisodesPage(ctx context.Context, id, name string, offset int) ([]playlist.Track, int, error) {
	q := url.Values{"limit": {strconv.Itoa(spotifyTrackPageSize)}, "offset": {strconv.Itoa(offset)}}
	resp, err := p.webAPI(ctx, "GET", "/v1/shows/"+url.PathEscape(id)+"/episodes", q)
	if err != nil {
		return nil, 0, fmt.Errorf("spotify: load episodes: %w", err)
	}
	var page struct {
		Items []*spotifyItem `json:"items"`
		Next  string         `json:"next"`
	}
	if err := decodeBody(resp, &page); err != nil {
		return nil, 0, fmt.Errorf("spotify: parse episodes: %w", err)
	}
	var rows []playlist.Track
	for _, item := range page.Items {
		if item == nil || item.ID == "" {
			continue
		}
		item.Type = "episode"
		item.Show.Name = name
		if item.URI == "" {
			item.URI = "spotify:episode:" + item.ID
		}
		rows = append(rows, trackFromItem(item))
	}
	if page.Next != "" && len(page.Items) > 0 {
		return rows, offset + len(page.Items), nil
	}
	return rows, 0, nil
}
