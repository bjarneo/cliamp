package httpclient

import (
	"errors"
	"net/http"
	"net/url"
)

// SameServer returns a copy of base that follows a redirect only on the server
// of the first request. Go sends a header such as X-Emby-Token to each
// redirect target, and after a 307 or 308 also the body with the password. A
// redirect that turns a POST into a GET stops too, because Go drops the body.
// The caller gets the 3xx response, which it must treat as an error.
func SameServer(base *http.Client) *http.Client {
	client := *base
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !staysOnServer(via[0].URL, req.URL) || req.Method != via[0].Method {
			return http.ErrUseLastResponse
		}
		return CheckRedirect(req, via)
	}
	return &client
}

// CheckRedirect is the redirect rule of Streaming and NewAPI. Go sends the
// previous URL as the Referer, and its query can hold the login of a server.
// Another server therefore gets no Referer, unless the caller set one.
func CheckRedirect(req *http.Request, via []*http.Request) error {
	if via[0].Header.Get("Referer") == "" && !staysOnServer(via[0].URL, req.URL) {
		req.Header.Del("Referer")
	}
	// A CheckRedirect function replaces the limit of net/http.
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	return nil
}

// staysOnServer reports whether to has the scheme, host and port of from, or
// upgrades http to https on the same host. An upgrade can change the port.
func staysOnServer(from, to *url.URL) bool {
	if asciiLower(from.Hostname()) != asciiLower(to.Hostname()) {
		return false
	}
	if from.Scheme == "http" && to.Scheme == "https" {
		return true
	}
	return from.Scheme == to.Scheme && originPort(from) == originPort(to)
}

// Status returns the status of resp for an error text. After a redirect that
// SameServer refused, the text also names the new address, so that the user can
// correct the configured one. When only the path is new, the text has the path,
// which shows a missing base path. It never has the query, which can hold a
// login.
func Status(resp *http.Response) string {
	if resp.StatusCode/100 != 3 {
		return resp.Status
	}
	to, err := resp.Location()
	if err != nil {
		return resp.Status
	}
	address := url.URL{Scheme: to.Scheme, Host: to.Host}
	if req := resp.Request; req != nil && req.URL.Scheme == to.Scheme && req.URL.Host == to.Host {
		address.Path = to.Path
	}
	return resp.Status + " to " + address.String()
}
