package ibroadcast

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bjarneo/cliamp/internal/authurl"
	"github.com/bjarneo/cliamp/internal/browser"
)

// oauthScope is the access that cliamp asks for: read the library. Streaming
// needs no other scope.
const oauthScope = "user.library:read"

// Grant types for the device-code token request. iBroadcast documents the
// short form. The RFC 8628 form is the fallback when the server rejects it.
const (
	grantDeviceCode    = "device_code"
	grantDeviceCodeRFC = "urn:ietf:params:oauth:grant-type:device_code"
)

// authURLObserver receives the device-code URL when a sign-in begins.
var authURLObserver authurl.Observer

// pollUnit is the unit of the poll interval that the OAuth server sends in
// seconds. Tests shorten it.
var pollUnit = time.Second

// openBrowser opens the sign-in URL. Tests replace it.
var openBrowser = browser.Open

// SetAuthURLObserver registers fn to receive the device-code URL at the
// start of each interactive sign-in. Pass nil to remove it.
func SetAuthURLObserver(fn func(string)) { authURLObserver.Set(fn) }

// Errors of the OAuth server. errAuthPending and errSlowDown drive the
// device-code poll loop. errCodeExpired ends it when the user did not approve
// the code in time. errAuthRevoked means the refresh token no longer works,
// so the user must sign in again.
var (
	errAuthPending = errors.New("ibroadcast: authorization pending")
	errSlowDown    = errors.New("ibroadcast: polling too fast")
	errCodeExpired = errors.New("ibroadcast: the sign-in code expired before approval")
	errAuthRevoked = errors.New("ibroadcast: authorization revoked")
	errBadGrant    = errors.New("ibroadcast: grant type rejected")
)

// deviceCode is the response of the device-code request.
type deviceCode struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	Interval                int    `json:"interval"`
	ExpiresIn               int    `json:"expires_in"`
}

// tokenResponse is the response of the token endpoint. Error is set when the
// OAuth server refuses the request.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

// requestDeviceCode starts a device-code sign-in.
func (c *client) requestDeviceCode(ctx context.Context) (deviceCode, error) {
	q := url.Values{"client_id": {c.clientID}, "scope": {oauthScope}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.ep.oauth+"/device/code?"+q.Encode(), nil)
	if err != nil {
		return deviceCode{}, fmt.Errorf("ibroadcast: build device code request: %w", err)
	}
	var dc deviceCode
	status, err := c.doJSON(req, &dc, maxResponseBody)
	if err != nil {
		return deviceCode{}, fmt.Errorf("ibroadcast: device code request: %w", err)
	}
	if status != http.StatusOK || dc.DeviceCode == "" {
		return deviceCode{}, fmt.Errorf("ibroadcast: device code request failed (HTTP %d); check [ibroadcast] client_id", status)
	}
	return dc, nil
}

// requestToken posts form to the token endpoint and maps the OAuth errors to
// the sentinel errors.
func (c *client) requestToken(ctx context.Context, form url.Values) (tokenResponse, error) {
	if c.clientSecret != "" {
		form.Set("client_secret", c.clientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.ep.oauth+"/token", strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, fmt.Errorf("ibroadcast: build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var tok tokenResponse
	status, err := c.doJSON(req, &tok, maxResponseBody)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("ibroadcast: token request: %w", err)
	}
	switch tok.Error {
	case "":
	case "authorization_pending":
		return tokenResponse{}, errAuthPending
	case "slow_down":
		return tokenResponse{}, errSlowDown
	case "unsupported_grant_type":
		return tokenResponse{}, errBadGrant
	case "expired_token":
		return tokenResponse{}, errCodeExpired
	case "invalid_grant", "access_denied":
		return tokenResponse{}, fmt.Errorf("%w: %s %s", errAuthRevoked, tok.Error, tok.ErrorDesc)
	default:
		return tokenResponse{}, fmt.Errorf("ibroadcast: %s: %s", tok.Error, tok.ErrorDesc)
	}
	if tok.AccessToken == "" {
		return tokenResponse{}, fmt.Errorf("ibroadcast: token response has no access_token (HTTP %d)", status)
	}
	return tok, nil
}

// pollDeviceToken polls the token endpoint until the user approves dc, it
// expires or ctx ends.
func (c *client) pollDeviceToken(ctx context.Context, dc deviceCode) (tokenResponse, error) {
	grant := grantDeviceCode
	interval := time.Duration(dc.Interval) * pollUnit
	if interval <= 0 {
		interval = 5 * pollUnit // RFC 8628 §3.2 default
	}
	expiry := time.Duration(dc.ExpiresIn) * time.Second
	if expiry <= 0 {
		expiry = 5 * time.Minute
	}
	deadline := time.Now().Add(expiry)

	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return tokenResponse{}, fmt.Errorf("ibroadcast: sign-in cancelled: %w", ctx.Err())
		case <-timer.C:
		}
		if time.Now().After(deadline) {
			return tokenResponse{}, errCodeExpired
		}
		tok, err := c.requestToken(ctx, url.Values{
			"grant_type":  {grant},
			"device_code": {dc.DeviceCode},
			"client_id":   {c.clientID},
		})
		wait := interval
		switch {
		case errors.Is(err, errAuthPending):
		case errors.Is(err, errSlowDown):
			interval += 5 * pollUnit
			wait = interval
		case errors.Is(err, errBadGrant) && grant == grantDeviceCode:
			// Retry at once with the other grant type, then keep the
			// server's interval.
			grant = grantDeviceCodeRFC
			wait = 0
		case err != nil:
			return tokenResponse{}, err
		default:
			return tok, nil
		}
		timer.Reset(wait)
	}
}

// refreshLocked swaps the refresh token for a new token pair. The caller
// holds c.mu.
func (c *client) refreshLocked(ctx context.Context) error {
	if c.refreshToken == "" {
		return fmt.Errorf("%w: no refresh token", errAuthRevoked)
	}
	tok, err := c.requestToken(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {c.refreshToken},
		"client_id":     {c.clientID},
	})
	if err != nil {
		return err
	}
	c.applyTokenLocked(tok)
	c.saveLocked()
	return nil
}

// applyTokenLocked stores tok. A response without a refresh token keeps the
// old one. The caller holds c.mu.
func (c *client) applyTokenLocked(tok tokenResponse) {
	c.accessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		c.refreshToken = tok.RefreshToken
	}
	if tok.ExpiresIn > 0 {
		c.expiresAt = c.now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	} else {
		c.expiresAt = time.Time{}
	}
}

// normalizeVerificationURL adds https to a URL without a scheme, as
// iBroadcast sends verification_uri, and accepts only an https URL with a
// host.
func normalizeVerificationURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("ibroadcast: empty verification URL")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
		return "", fmt.Errorf("ibroadcast: invalid verification URL %q", raw)
	}
	return u.String(), nil
}

// doJSON sends req and decodes a JSON body of at most limit bytes into out,
// straight from the stream. It returns the HTTP status. OAuth errors arrive
// with 4xx codes and a JSON body, so a 4xx with a JSON body is not an error
// here.
func (c *client) doJSON(req *http.Request, out any, limit int64) (int, error) {
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, limit)).Decode(out); err != nil {
		return resp.StatusCode, fmt.Errorf("HTTP %d: decode response: %w", resp.StatusCode, err)
	}
	return resp.StatusCode, nil
}
