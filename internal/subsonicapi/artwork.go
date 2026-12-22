package subsonicapi

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

const (
	artworkTimeout = 30 * time.Second
	maxArtworkBody = 20 << 20
)

var _ provider.ArtworkProvider = (*Client)(nil)

// artwork holds the cover of the song that ArtworkFor looked up last.
type artwork struct {
	mu     sync.Mutex
	songID string
	url    string // empty while the cover loads and for a song without one
}

// ArtworkFor returns the file URL of the cover of track. The cover URL of the
// server holds the login, and the result goes to the media controls and the
// plugins, so cliamp downloads the cover into its album art cache. The first
// call for a song starts the download. It does not wait, because the UI calls
// ArtworkFor on the Update goroutine with each state change.
func (c *Client) ArtworkFor(track playlist.Track) (string, bool) {
	id := track.Meta(c.d.metaKey())
	if id == "" {
		return "", false
	}
	c.art.mu.Lock()
	defer c.art.mu.Unlock()
	if c.art.songID != id {
		c.art.songID, c.art.url = id, ""
		go c.loadArtwork(id)
	}
	return c.art.url, c.art.url != ""
}

// loadArtwork downloads the cover of a song for ArtworkFor.
func (c *Client) loadArtwork(songID string) {
	ctx, cancel := context.WithTimeout(context.Background(), artworkTimeout)
	defer cancel()
	data, err := c.coverArt(ctx, songID)
	if err != nil {
		applog.Debug("%s: cover: %v", c.prefix(), err)
		return
	}
	cached := playlist.CacheAlbumArt(data)
	c.art.mu.Lock()
	defer c.art.mu.Unlock()
	if c.art.songID == songID {
		c.art.url = cached
	}
}

// coverArt returns the cover image of a song, or no data for a song without
// one. The cover has its own ID, which a saved track does not hold.
func (c *Client) coverArt(ctx context.Context, songID string) ([]byte, error) {
	var song struct {
		SubsonicResponse struct {
			Song struct {
				CoverArt string `json:"coverArt"`
			} `json:"song"`
		} `json:"subsonic-response"`
	}
	if err := c.subsonicGet(ctx, "getSong", url.Values{"id": {songID}}, &song); err != nil {
		return nil, err
	}
	coverID := song.SubsonicResponse.Song.CoverArt
	if coverID == "" {
		return nil, nil
	}
	resp, err := c.get(ctx, c.buildURL("getCoverArt", url.Values{"id": {coverID}}))
	if err != nil {
		return nil, fmt.Errorf("getCoverArt: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, c.d.httpError("getCoverArt", resp.StatusCode, resp.Status)
	}
	return httpclient.ReadBody(resp.Body, maxArtworkBody)
}
