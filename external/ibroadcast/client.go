package ibroadcast

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/appmeta"
	"github.com/bjarneo/cliamp/internal/httpclient"
)

// clientName identifies cliamp to iBroadcast in the client and platform
// fields that every request and stream URL carry.
const clientName = "cliamp"

// maxLibraryBody limits the library response, which holds the whole
// library: iBroadcast estimates about 150 bytes for each track.
// maxResponseBody limits every other JSON response.
const (
	maxLibraryBody  = 256 << 20
	maxResponseBody = 1 << 20
)

// tokenSkew refreshes an access token this long before it expires.
const tokenSkew = time.Minute

// Default server addresses. API responses can name other streaming and
// artwork servers in their settings.
const (
	defaultOAuthURL     = "https://oauth.ibroadcast.com"
	defaultAPIURL       = "https://api.ibroadcast.com"
	defaultLibraryURL   = "https://library.ibroadcast.com"
	defaultStreamingURL = "https://streaming.ibroadcast.com"
	defaultArtworkURL   = "https://artwork.ibroadcast.com"
)

// endpoints holds the server addresses. Tests point them at httptest servers.
type endpoints struct {
	oauth, api, library string
}

var defaultEndpoints = endpoints{oauth: defaultOAuthURL, api: defaultAPIURL, library: defaultLibraryURL}

// errNotAuthenticated means the JSON API refused the access token.
var errNotAuthenticated = errors.New("ibroadcast: not authenticated")

// client talks to the iBroadcast OAuth server and JSON API for one user.
type client struct {
	http         *http.Client
	ep           endpoints
	clientID     string
	clientSecret string
	deviceName   string
	now          func() time.Time
	save         func(*storedCreds) error // persists tokens; nil saves nothing

	mu           sync.Mutex
	accessToken  string
	refreshToken string
	expiresAt    time.Time
	userID       string

	// settingsMu guards the server addresses. A token refresh holds mu for
	// its whole request, and artworkURL runs on the UI goroutine, so the
	// addresses must not wait on mu.
	settingsMu sync.Mutex
	streaming  string // streaming server from the API settings
	artwork    string // artwork server from the API settings
}

func newClient(ep endpoints, clientID, clientSecret string) *client {
	name := clientName
	if host, err := os.Hostname(); err == nil && host != "" {
		name = clientName + " on " + host
	}
	return &client{
		http:         httpclient.NewAPI(2 * time.Minute),
		ep:           ep,
		clientID:     clientID,
		clientSecret: clientSecret,
		deviceName:   name,
		now:          time.Now,
		save:         credsFile.Save,
		streaming:    defaultStreamingURL,
		artwork:      defaultArtworkURL,
	}
}

// credsLocked returns the state to persist. The caller holds c.mu.
func (c *client) credsLocked() *storedCreds {
	return &storedCreds{
		ClientID:     c.clientID,
		AccessToken:  c.accessToken,
		RefreshToken: c.refreshToken,
		ExpiresAt:    c.expiresAt,
		UserID:       c.userID,
	}
}

// saveLocked persists the tokens. A failure is logged: the session still
// works until cliamp exits. The caller holds c.mu.
func (c *client) saveLocked() {
	if c.save == nil {
		return
	}
	if err := c.save(c.credsLocked()); err != nil {
		applog.UserError("ibroadcast: failed to save credentials: %v", err)
	}
}

// token returns a usable access token, and refreshes it first when it
// expires within tokenSkew.
func (c *client) token(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.accessToken == "" || (!c.expiresAt.IsZero() && c.now().Add(tokenSkew).After(c.expiresAt)) {
		if err := c.refreshLocked(ctx); err != nil {
			return "", err
		}
	}
	return c.accessToken, nil
}

// forceRefresh refreshes the token unless another call already replaced
// stale.
func (c *client) forceRefresh(ctx context.Context, stale string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.accessToken != stale {
		return nil
	}
	return c.refreshLocked(ctx)
}

// apiResponse holds the members that every JSON API response can carry.
type apiResponse struct {
	Result        *bool       `json:"result"`
	Authenticated *bool       `json:"authenticated"`
	Message       string      `json:"message"`
	Settings      apiSettings `json:"settings"`
	User          struct {
		ID json.RawMessage `json:"id"`
	} `json:"user"`
	Library json.RawMessage `json:"library"`
}

type apiSettings struct {
	StreamingServer string `json:"streaming_server"`
	ArtworkServer   string `json:"artwork_server"`
}

// call posts a JSON API request with mode to endpoint. When the API reports
// the token as invalid, call refreshes it once and repeats the request.
func (c *client) call(ctx context.Context, endpoint, mode string) (*apiResponse, error) {
	tok, err := c.token(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := c.post(ctx, endpoint, mode, tok)
	if errors.Is(err, errNotAuthenticated) {
		if err := c.forceRefresh(ctx, tok); err != nil {
			return nil, err
		}
		if tok, err = c.token(ctx); err != nil {
			return nil, err
		}
		resp, err = c.post(ctx, endpoint, mode, tok)
		if errors.Is(err, errNotAuthenticated) {
			return nil, fmt.Errorf("%w: the API refused a fresh token", errAuthRevoked)
		}
	}
	if err != nil {
		return nil, err
	}
	c.applySettings(resp.Settings)
	return resp, nil
}

func (c *client) post(ctx context.Context, endpoint, mode, token string) (*apiResponse, error) {
	body, err := json.Marshal(map[string]string{
		"client":      clientName,
		"version":     appmeta.Version(),
		"device_name": c.deviceName,
		"user_agent":  httpclient.UserAgent,
		"mode":        mode,
	})
	if err != nil {
		return nil, fmt.Errorf("ibroadcast: encode %s request: %w", mode, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("ibroadcast: build %s request: %w", mode, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", httpclient.UserAgent)
	req.Header.Set("Authorization", "Bearer "+token)

	limit := int64(maxResponseBody)
	if mode == "library" {
		limit = maxLibraryBody
	}
	var resp apiResponse
	status, err := c.doJSON(req, &resp, limit)
	if err != nil {
		// A 401 from a proxy or gateway may carry no JSON body. It still
		// means the token was refused, so let call refresh it.
		if status == http.StatusUnauthorized {
			return nil, errNotAuthenticated
		}
		return nil, fmt.Errorf("ibroadcast: %s: %w", mode, err)
	}
	if resp.Authenticated != nil && !*resp.Authenticated {
		return nil, errNotAuthenticated
	}
	if status == http.StatusUnauthorized {
		return nil, errNotAuthenticated
	}
	if resp.Result != nil && !*resp.Result {
		msg := resp.Message
		if msg == "" {
			msg = "request failed"
		}
		return nil, fmt.Errorf("ibroadcast: %s: %s", mode, msg)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("ibroadcast: %s: HTTP %d", mode, status)
	}
	return &resp, nil
}

func (c *client) applySettings(s apiSettings) {
	c.settingsMu.Lock()
	defer c.settingsMu.Unlock()
	if v := strings.TrimRight(strings.TrimSpace(s.StreamingServer), "/"); v != "" {
		c.streaming = v
	}
	if v := strings.TrimRight(strings.TrimSpace(s.ArtworkServer), "/"); v != "" {
		c.artwork = v
	}
}

// loadStatus calls the status mode, which checks the token and returns the
// user ID that stream URLs need.
func (c *client) loadStatus(ctx context.Context) error {
	resp, err := c.call(ctx, c.ep.api+"/status", "status")
	if err != nil {
		return err
	}
	id := rawInt(resp.User.ID)
	if id == 0 {
		return errors.New("ibroadcast: status response has no user ID")
	}
	c.mu.Lock()
	c.userID = fmt.Sprint(id)
	c.saveLocked()
	c.mu.Unlock()
	return nil
}

// fetchLibrary downloads and decodes the whole library.
func (c *client) fetchLibrary(ctx context.Context) (*library, error) {
	resp, err := c.call(ctx, c.ep.library+"/", "library")
	if err != nil {
		return nil, err
	}
	if len(resp.Library) == 0 {
		return nil, errors.New("ibroadcast: library response has no library")
	}
	return decodeLibrary(resp.Library)
}

// streamURL builds the signed URL of a track file. trackID is the library
// track ID, which the server expects in file_id. file is the track path from
// the library, such as "/128/74c/fdd/10026629". bitrate replaces its first
// segment. The signature is the access token, so build the URL when playback
// starts.
func (c *client) streamURL(ctx context.Context, trackID int64, file, bitrate string) (string, error) {
	parts := strings.Split(strings.Trim(file, "/"), "/")
	if len(parts) < 2 {
		return "", fmt.Errorf("ibroadcast: invalid track file %q", file)
	}
	if bitrate != "" {
		parts[0] = bitrate
	}
	tok, err := c.token(ctx)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	userID := c.userID
	c.mu.Unlock()
	c.settingsMu.Lock()
	server := c.streaming
	c.settingsMu.Unlock()
	if userID == "" {
		return "", errors.New("ibroadcast: user ID unknown; sign in again")
	}
	q := url.Values{
		"Expires":   {strconv.FormatInt(c.now().UnixMilli(), 10)},
		"Signature": {tok},
		"file_id":   {strconv.FormatInt(trackID, 10)},
		"user_id":   {userID},
		"platform":  {clientName},
		"version":   {appmeta.Version()},
	}
	return server + "/" + strings.Join(parts, "/") + "?" + q.Encode(), nil
}

// artworkURL returns the URL of an artwork ID at size pixels: 150, 300 or
// 1000.
func (c *client) artworkURL(id int64, size int) string {
	c.settingsMu.Lock()
	defer c.settingsMu.Unlock()
	return fmt.Sprintf("%s/artwork/%d-%d", c.artwork, id, size)
}
