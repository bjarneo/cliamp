package pluginservice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/bjarneo/cliamp/internal/httpclient"
	"golang.org/x/net/http/httpguts"
	"golang.org/x/net/idna"
)

// Pointer identity prevents a canceled, refreshed or released session from being
// restored by a cookie export or request that was already in flight.
type browserSession struct {
	client *http.Client
}

func (s *Service) forgetBrowserSession(origin string, session *browserSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions[origin] == session {
		delete(s.sessions, origin)
	}
}

func (s *Service) browserHTTPCall(ctx context.Context, op string, params json.RawMessage) (_ any, err error) {
	var p struct {
		httpParams
		Reload bool
	}
	decoder := json.NewDecoder(bytes.NewReader(params))
	decoder.DisallowUnknownFields()
	validParams := decoder.Decode(&p) == nil && decoder.Decode(new(any)) == io.EOF
	u, parseErr := url.Parse(p.URL)
	if parseErr != nil {
		return nil, errors.New("invalid browser-cookie HTTP URL")
	}
	origin, err := browserOrigin(u)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	state := s.sessions[origin]
	if p.Reload || state == nil {
		state = &browserSession{}
		s.sessions[origin] = state
	}
	session := state.client
	s.mu.Unlock()
	defer func() {
		if err != nil {
			s.forgetBrowserSession(origin, state)
		}
	}()
	if !validParams {
		return nil, errors.New("invalid browser-cookie HTTP parameters")
	}
	if (op != "get" && op != "request") || (op == "request" && !strings.EqualFold(p.Method, "GET")) || (op == "get" && p.Method != "" && !strings.EqualFold(p.Method, "GET")) || p.Body != nil || p.JSON != nil {
		return nil, errors.New("browser cookies require a GET request without a body")
	}

	ctx, cancel := context.WithTimeout(ctx, s.client.Timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for name, value := range p.Headers {
		if !httpguts.ValidHeaderFieldName(name) || !httpguts.ValidHeaderFieldValue(value) {
			return nil, errors.New("invalid browser-cookie HTTP header")
		}
		switch strings.ToLower(name) {
		case "cookie", "cookie2", "authorization", "proxy-authorization", "host":
			return nil, errors.New("browser-cookie HTTP forbids credential and Host headers")
		}
	}
	// Normalize only the authority; keep the provider's path and raw query intact.
	u.Host = strings.TrimPrefix(origin, "https://")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errors.New("invalid browser-cookie HTTP request")
	}
	req.Header = requestHeaders(p.Headers)
	if session == nil {
		if strings.TrimSpace(s.browser) == "" {
			return nil, errors.New("browser-cookie HTTP requires cookies_from in the plugin's host configuration")
		}
		jar, err := s.loadCookies(ctx, s.browser)
		if err != nil {
			return nil, browserHTTPError(ctx, err, "cannot read browser session; check cookies_from, browser profile and keyring")
		}
		client := *s.client
		client.Jar = jar
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		session = &client
		s.mu.Lock()
		if s.sessions[origin] != state || ctx.Err() != nil {
			s.mu.Unlock()
			return nil, browserHTTPError(ctx, context.Canceled, "browser session released")
		}
		state.client = session
		s.mu.Unlock()
	}
	if session.Jar == nil || len(session.Jar.Cookies(req.URL)) == 0 {
		return nil, errors.New("browser session is empty or expired; check cookies_from or reload")
	}
	resp, body, err := doHTTP(session, req, s.maxBody)
	if err != nil {
		message := "browser HTTP request failed"
		if resp != nil {
			message = "browser HTTP response failed"
		}
		return nil, browserHTTPError(ctx, err, message)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	released := s.sessions[origin] != state
	s.mu.Unlock()
	if released {
		return nil, context.Canceled
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		s.forgetBrowserSession(origin, state)
	}
	headers := resp.Header.Clone()
	for name := range headers {
		switch strings.ToLower(name) {
		case "set-cookie", "set-cookie2", "cookie":
			delete(headers, name)
		}
	}
	return httpResult(resp.StatusCode, body, headers, p.Binary), nil
}

// browserOrigin validates a request URL and normalizes only its authority.
func browserOrigin(u *url.URL) (string, error) {
	invalid := errors.New("browser cookies require a valid HTTPS URL without credentials or fragments")
	if u == nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Fragment != "" || u.Host == "" || strings.HasSuffix(u.Host, ":") {
		return "", invalid
	}
	host := u.Hostname()
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" {
			return "", invalid
		}
		host = addr.String()
	} else {
		var err error
		host, err = idna.Lookup.ToASCII(host)
		if err != nil || len(host) == 0 || len(host) > 253 {
			return "", invalid
		}
		host = strings.ToLower(host)
		for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				return "", invalid
			}
			for _, c := range label {
				if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
					return "", invalid
				}
			}
		}
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", invalid
		}
		port = strconv.Itoa(n)
	}
	if port == "443" {
		port = ""
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return "https://" + host, nil
}

// Keep URLs, cookie-export diagnostics and nested transport errors host-side.
func browserHTTPError(ctx context.Context, err error, message string) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(err, httpclient.ErrTooLarge):
		return httpclient.ErrTooLarge
	default:
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			return fmt.Errorf("browser HTTP request timed out: %w", context.DeadlineExceeded)
		}
		return errors.New(message)
	}
}
