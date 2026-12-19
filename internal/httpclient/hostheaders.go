package httpclient

import (
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// HostHeaders holds custom request headers for one server. The headers go
// on a request only when its scheme, host and port equal those of the
// server URL and its path is under the path of the server URL. A request
// to any other origin gets none of them, also when the server redirects to
// that origin.
//
// A nil *HostHeaders is valid. It holds no headers.
type HostHeaders struct {
	scheme string
	host   string
	port   string
	base   string // escaped path of the server URL without a trailing slash; empty for the root
	header http.Header
}

// reservedHeaders are the headers that cliamp or Go set themselves, or that
// change how a request is framed. NewHostHeaders drops them. Authorization
// and Cookie stay allowed, because a proxy in front of the server may need
// them and the Subsonic login travels in the URL query.
var reservedHeaders = map[string]bool{
	"Host":                true,
	"Content-Length":      true,
	"Transfer-Encoding":   true,
	"Connection":          true,
	"Keep-Alive":          true,
	"Proxy-Authorization": true,
	"Proxy-Connection":    true,
	"Te":                  true,
	"Trailer":             true,
	"Upgrade":             true,
	"Expect":              true,
	"Range":               true,
	"If-Range":            true,
	"User-Agent":          true,
	"Accept-Encoding":     true,
	"Icy-Metadata":        true,
}

// NewHostHeaders returns the headers of raw bound to the origin of
// serverURL. It returns nil when serverURL has no host or no header
// remains. When names differ only in letter case, the first in sort order
// wins. It calls warn once for each dropped header, with the header name
// and the reason. warn never gets a header value. A nil warn is allowed.
func NewHostHeaders(serverURL string, raw map[string]string, warn func(name, reason string)) *HostHeaders {
	if len(raw) == 0 {
		return nil
	}
	u, err := url.Parse(serverURL)
	if err != nil || u.Hostname() == "" {
		return nil
	}
	if warn == nil {
		warn = func(string, string) {}
	}
	names := make([]string, 0, len(raw))
	for name := range raw {
		names = append(names, name)
	}
	sort.Strings(names)

	h := &HostHeaders{
		scheme: asciiLower(u.Scheme),
		host:   asciiLower(u.Hostname()),
		port:   originPort(u),
		base:   strings.TrimRight(u.EscapedPath(), "/"),
		header: http.Header{},
	}
	for i, name := range names {
		value := raw[name]
		if !validHeaderName(name) {
			// The name may hold a credential, so the warning never shows it.
			warn("entry "+strconv.Itoa(i+1)+" in sorted order", "invalid header name, the name is not logged, a valid name has only ASCII letters, digits and !#$%&'*+-.^_`|~")
			continue
		}
		shown := shortName(name)
		switch {
		// The name is a valid token here, so it is ASCII and the canonical
		// form is safe to compare.
		case reservedHeaders[http.CanonicalHeaderKey(name)]:
			warn(shown, "cliamp sets this header itself")
		case value == "":
			warn(shown, "empty value, check that the environment variable is set")
		case !validHeaderValue(value):
			warn(shown, "invalid value, control characters are not allowed")
		case h.header.Get(name) != "":
			warn(shown, "same name as an earlier header, only the letter case differs")
		default:
			h.header.Set(name, value)
		}
	}
	if len(h.header) == 0 {
		return nil
	}
	return h
}

// shortName bounds a header name for a log line.
func shortName(name string) string {
	const limit = 64
	if len(name) > limit {
		name = name[:limit] + "..."
	}
	return strings.ToValidUTF8(name, "?")
}

// validHeaderName reports whether name is an HTTP token.
func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// validHeaderValue reports whether v has no control character other than
// a tab. This rejects CR, LF and NUL.
func validHeaderValue(v string) bool {
	for i := 0; i < len(v); i++ {
		if c := v[i]; (c < 0x20 && c != '\t') || c == 0x7f {
			return false
		}
	}
	return true
}

// originPort returns the explicit port of u, or the default of its scheme.
func originPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch asciiLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	}
	return ""
}

// asciiLower folds the letters A to Z only. strings.ToLower also maps
// non-ASCII runes such as U+0130 and U+212A to ASCII letters, but net/http
// converts the host name with IDNA and connects to another host. A host
// with a non-ASCII byte therefore matches only the same bytes.
func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if b[j] >= 'A' && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

// Matches reports whether u has the origin of the server and a path under
// the path of the server URL. It compares the path as Go sends it, byte for
// byte, so a server or proxy reads the same path. The path must equal the
// base path or continue it with plain segments. A plain segment has only
// ASCII letters, digits and the characters . _ ~ and -, and it is not . or
// .. . One trailing slash is allowed. A path with %, a backslash, a
// semicolon or an empty segment does not match. A server URL with no path
// matches every path on its origin.
func (h *HostHeaders) Matches(u *url.URL) bool {
	if h == nil || u == nil ||
		asciiLower(u.Scheme) != h.scheme ||
		asciiLower(u.Hostname()) != h.host ||
		originPort(u) != h.port {
		return false
	}
	if h.base == "" {
		return true
	}
	p := u.EscapedPath()
	if p == h.base {
		return true
	}
	if !strings.HasPrefix(p, h.base+"/") {
		return false
	}
	rest := p[len(h.base)+1:]
	if rest == "" {
		return true
	}
	rest = strings.TrimSuffix(rest, "/")
	for _, seg := range strings.Split(rest, "/") {
		if !plainSegment(seg) {
			return false
		}
	}
	return true
}

// plainSegment reports whether seg is a non-empty path segment of ASCII
// letters, digits and the characters . _ ~ and -, other than . and .. .
func plainSegment(seg string) bool {
	if seg == "" || seg == "." || seg == ".." {
		return false
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '_', c == '~', c == '-':
		default:
			return false
		}
	}
	return true
}

// MatchesURL is Matches for a raw URL string.
func (h *HostHeaders) MatchesURL(rawURL string) bool {
	if h == nil {
		return false
	}
	u, err := url.Parse(rawURL)
	return err == nil && h.Matches(u)
}

// Wrap returns a RoundTripper that adds the headers to each request whose
// origin matches the server. The check runs for every hop of a redirect,
// so a hop to another origin carries none of them. The wrapper adds the
// headers to a copy of the request, never to the original.
func (h *HostHeaders) Wrap(base http.RoundTripper) http.RoundTripper {
	if h == nil {
		return base
	}
	return hostHeadersTransport{h: h, base: base}
}

// String describes h without any header value, so a log line cannot leak
// a secret.
func (h *HostHeaders) String() string {
	if h == nil {
		return "HostHeaders(none)"
	}
	names := make([]string, 0, len(h.header))
	for name := range h.header {
		names = append(names, name)
	}
	sort.Strings(names)
	return "HostHeaders(" + h.scheme + "://" + net.JoinHostPort(h.host, h.port) + " headers=" + strings.Join(names, ",") + ")"
}

// GoString makes %#v print the same text as String.
func (h *HostHeaders) GoString() string { return h.String() }

// Client returns a copy of c whose requests carry the headers for the
// server origin. It returns c when h is nil.
func (h *HostHeaders) Client(c *http.Client) *http.Client {
	if h == nil {
		return c
	}
	cp := *c
	base := cp.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	cp.Transport = h.Wrap(base)
	return &cp
}

type hostHeadersTransport struct {
	h    *HostHeaders
	base http.RoundTripper
}

func (t hostHeadersTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !t.h.Matches(req.URL) {
		return t.base.RoundTrip(req)
	}
	req = req.Clone(req.Context())
	for name, values := range t.h.header {
		req.Header[name] = append([]string(nil), values...)
	}
	return t.base.RoundTrip(req)
}

// CloseIdleConnections passes the call on to the wrapped transport.
func (t hostHeadersTransport) CloseIdleConnections() {
	if base, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		base.CloseIdleConnections()
	}
}
