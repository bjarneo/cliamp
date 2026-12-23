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
	"syscall"
	"time"

	"github.com/bjarneo/cliamp/internal/httpclient"
)

const (
	requestTimeout  = 5 * time.Second
	maxResponseBody = 1 << 20

	// A provider loads whole playlists and libraries, so its HTTP requests
	// have larger limits. A host reply has at most 8 MiB, base64 adds 1/3 to
	// a binary body, and the headers need the rest.
	providerRequestTimeout  = 30 * time.Second
	maxProviderResponseBody = 6_000_000
)

type privateAddrs map[string]bool

// blockedPrefixes lists special-purpose IP ranges that ssrfGuard blocks in
// addition to loopback, private, link-local, multicast, and unspecified ranges.
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("255.255.255.255/32"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("fec0::/10"),
}

// isNonPublicAddr reports whether addr falls in a non-public or special range.
func isNonPublicAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if addr.Zone() != "" {
		return true
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsInterfaceLocalMulticast() ||
		addr.IsMulticast() || addr.IsUnspecified() {
		return true
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// ssrfGuard rejects connections to non-public addresses. It runs as the
// dialer's Control hook so it inspects the resolved IP after redirects and DNS
// resolution. Only exact IP:port entries permit a private address.
func (allowed privateAddrs) ssrfGuard(_, address string, _ syscall.RawConn) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("cannot resolve dial address %q", address)
	}
	if addr.Zone() != "" {
		return fmt.Errorf("blocked request to zoned address %s", addr)
	}
	addr = addr.Unmap()
	if isNonPublicAddr(addr) && !allowed[net.JoinHostPort(addr.String(), port)] {
		return fmt.Errorf("blocked request to non-public address %s", addr)
	}
	return nil
}

// resolveAllowedPrivateAddrs parses [plugins] allowed_private_addresses as a
// comma-separated list of ip:port pairs and returns valid entries plus invalid
// entries to log.
func resolveAllowedPrivateAddrs(pluginCfg map[string]map[string]string) (allowed map[string]bool, invalid []string) {
	raw := pluginCfg[""]["allowed_private_addresses"]
	allowed = make(map[string]bool)
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		host, port, err := net.SplitHostPort(entry)
		addr, addrErr := netip.ParseAddr(host)
		number, portErr := strconv.Atoi(port)
		if err != nil || addrErr != nil || addr.Zone() != "" || portErr != nil || number < 1 || number > 65535 {
			invalid = append(invalid, entry)
			continue
		}
		addr = addr.Unmap()
		allowed[net.JoinHostPort(addr.String(), strconv.Itoa(number))] = true
	}
	return allowed, invalid
}

func newHTTPClient(allowed privateAddrs, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: requestTimeout, Control: allowed.ssrfGuard}
	return &http.Client{
		Timeout:       timeout,
		Transport:     &http.Transport{DialContext: dialer.DialContext},
		CheckRedirect: httpclient.CheckRedirect,
	}
}

func requestHeaders(headers map[string]string) http.Header {
	h := make(http.Header, len(headers))
	for k, v := range headers {
		h.Set(k, v)
	}
	return h
}

type httpParams struct {
	Method         string
	Binary         bool
	URL            string
	Headers        map[string]string
	Body           *string
	JSON           json.RawMessage
	BrowserCookies bool `json:"browser_cookies"`
}

func (s *Service) httpCall(ctx context.Context, op string, params json.RawMessage) (any, error) {
	if op != "get" && op != "post" && op != "request" {
		return nil, fmt.Errorf("unknown http method %q", op)
	}
	var p httpParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	if p.BrowserCookies {
		return s.browserHTTPCall(ctx, op, params)
	}
	if op == "request" {
		op = strings.ToLower(p.Method)
		switch op {
		case "get", "head", "put", "post", "patch", "delete":
		default:
			return nil, errors.New("unsupported HTTP method")
		}
	}
	if u, err := url.Parse(p.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("only http and https URLs are allowed")
	}
	var body io.Reader
	if p.Body != nil {
		body = strings.NewReader(*p.Body)
	} else if p.JSON != nil {
		body = bytes.NewReader(p.JSON)
	}
	req, err := http.NewRequestWithContext(ctx, strings.ToUpper(op), p.URL, body)
	if err != nil {
		return nil, err
	}
	req.Header = requestHeaders(p.Headers)
	if p.JSON != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, data, err := doHTTP(s.client, req, s.maxBody)
	if err != nil {
		return nil, err
	}
	return httpResult(resp.StatusCode, data, resp.Header, p.Binary), nil
}

// A non-nil response distinguishes a body-read failure from a request failure.
func doHTTP(client *http.Client, req *http.Request, maxBody int64) (*http.Response, []byte, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, err := httpclient.ReadBody(resp.Body, maxBody)
	return resp, data, err
}

func httpResult(status int, data []byte, headers http.Header, binary bool) map[string]any {
	var body any = data
	if !binary {
		body = string(data)
	}
	return map[string]any{"status": status, "body": body, "headers": headers}
}
