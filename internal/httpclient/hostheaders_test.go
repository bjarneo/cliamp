package httpclient

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewHostHeadersValidation(t *testing.T) {
	const secret = "SECRET-VALUE"
	tests := []struct {
		name     string
		raw      map[string]string
		wantKept []string
		wantWarn []string
	}{
		{"valid", map[string]string{"CF-Access-Client-Id": secret, "x-custom": secret}, []string{"Cf-Access-Client-Id", "X-Custom"}, nil},
		{"invalid name", map[string]string{"Bad Name": secret, "Bad:Name": secret, "": secret}, nil, []string{"entry 1 in sorted order", "entry 2 in sorted order", "entry 3 in sorted order"}},
		{"credential in name", map[string]string{"Authorization: Basic dXNlcjpwYXNz": "x"}, nil, []string{"entry 1 in sorted order"}},
		{"CR in value", map[string]string{"X-A": "a\rb"}, nil, []string{"X-A"}},
		{"LF in value", map[string]string{"X-A": "a\nX-B: c"}, nil, []string{"X-A"}},
		{"NUL in value", map[string]string{"X-A": "a\x00b"}, nil, []string{"X-A"}},
		{"tab in value", map[string]string{"X-A": "a\tb"}, []string{"X-A"}, nil},
		{"case duplicate", map[string]string{"x-foo": secret, "X-Foo": secret}, []string{"X-Foo"}, []string{"x-foo"}},
		{"case duplicate three", map[string]string{"x-foo": secret, "X-FOO": secret, "X-Foo": secret}, []string{"X-Foo"}, []string{"X-Foo", "x-foo"}},
		{"empty value", map[string]string{"X-A": ""}, nil, []string{"X-A"}},
		{
			"reserved",
			map[string]string{"Host": secret, "authorization": secret, "Range": secret, "Content-Length": secret, "user-agent": secret, "Cookie": secret},
			[]string{"Authorization", "Cookie"},
			[]string{"Host", "Range", "Content-Length", "user-agent"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var warned []string
			h := NewHostHeaders("https://music.example.com", tt.raw, func(name, reason string) {
				if strings.Contains(name+reason, secret) {
					t.Errorf("warning leaks a value: %q %q", name, reason)
				}
				if strings.Contains(name+reason, "dXNlcjpwYXNz") {
					t.Errorf("warning leaks a credential in a name: %q %q", name, reason)
				}
				warned = append(warned, name)
			})
			var kept []string
			if h != nil {
				for k := range h.header {
					kept = append(kept, k)
				}
			}
			if !sameSet(kept, tt.wantKept) {
				t.Errorf("kept = %v, want %v", kept, tt.wantKept)
			}
			if !sameSet(warned, tt.wantWarn) {
				t.Errorf("warned = %v, want %v", warned, tt.wantWarn)
			}
			if (h == nil) != (len(tt.wantKept) == 0) {
				t.Errorf("h == nil is %v, want %v", h == nil, len(tt.wantKept) == 0)
			}
		})
	}
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]int{}
	for _, s := range a {
		m[s]++
	}
	for _, s := range b {
		m[s]--
	}
	for _, n := range m {
		if n != 0 {
			return false
		}
	}
	return true
}

func TestNewHostHeadersEmpty(t *testing.T) {
	if NewHostHeaders("https://x.example", nil, nil) != nil {
		t.Error("nil map must give nil")
	}
	if NewHostHeaders("not a url", map[string]string{"X-A": "1"}, nil) != nil {
		t.Error("URL without host must give nil")
	}
	var h *HostHeaders
	if h.MatchesURL("https://x.example") {
		t.Error("nil HostHeaders must match nothing")
	}
	c := &http.Client{}
	if h.Client(c) != c {
		t.Error("nil HostHeaders must return the same client")
	}
}

func TestHostHeadersMatches(t *testing.T) {
	h := NewHostHeaders("https://Music.Example.com", map[string]string{"X-A": "1"}, nil)
	tests := []struct {
		url  string
		want bool
	}{
		{"https://music.example.com/rest/stream", true},
		{"https://MUSIC.example.com:443/rest/stream", true},
		{"http://music.example.com/rest/stream", false},
		{"https://music.example.com:8443/rest/stream", false},
		{"https://other.example.com/rest/stream", false},
		{"https://music.example.com.evil.test/", false},
		{"https://evil.test@music.example.com/", true},
		{"https://music.example.com@evil.test/", false},
		{"%zz", false},
		// U+0130 and U+212A fold to ASCII under strings.ToLower, but
		// net/http connects to another host.
		{"https://mus\u0130c.example.com/rest/stream", false},
		{"https://mus%C4%B0c.example.com/rest/stream", false},
		{"https://MUSIC.example.com/rest/stream", true},
	}
	for _, tt := range tests {
		if got := h.MatchesURL(tt.url); got != tt.want {
			t.Errorf("MatchesURL(%q) = %v, want %v", tt.url, got, tt.want)
		}
	}
	k := NewHostHeaders("https://kmusic.example.com", map[string]string{"X-A": "1"}, nil)
	for _, u := range []string{"https://\u212Amusic.example.com/rest/stream", "https://%E2%84%AAmusic.example.com/rest/stream"} {
		if k.MatchesURL(u) {
			t.Errorf("MatchesURL(%q) = true, want false", u)
		}
	}
	if !k.MatchesURL("https://KMUSIC.example.com/rest/stream") {
		t.Error("an upper-case ASCII host must match")
	}
	if strings.ToLower("mus\u0130c") == "music" {
		// Documents the cause: the Unicode fold maps U+0130 to i.
		t.Log("strings.ToLower folds U+0130 to i")
	}
	p := NewHostHeaders("http://127.0.0.1:4533", map[string]string{"X-A": "1"}, nil)
	if !p.MatchesURL("http://127.0.0.1:4533/x") || p.MatchesURL("http://127.0.0.1:4534/x") || p.MatchesURL("http://127.0.0.1/x") {
		t.Error("port must match exactly")
	}
}

// TestHostHeadersBasePath checks that the headers stay under the base path
// of the server URL.
func TestHostHeadersBasePath(t *testing.T) {
	tests := []struct {
		server, url string
		want        bool
	}{
		{"https://h", "https://h/other/rest/stream", true},
		{"https://h/", "https://h/other/rest/stream", true},
		{"https://h/navidrome", "https://h/navidrome/rest/stream", true},
		{"https://h/navidrome/", "https://h/navidrome/rest/stream", true},
		{"https://h/navidrome", "https://h/navidrome", true},
		{"https://h/navidrome", "https://h/other/rest/stream", false},
		{"https://h/navidrome", "https://h/rest/stream", false},
		{"https://h/navidrome", "https://h/navidrome2/rest/stream", false},
		{"https://h/navidrome", "https://h/navidrome/../other/rest/stream", false},
		{"https://h/navidrome", "https://h/navidrome/%2e%2e/other/rest/stream", false},
		{"https://h/navidrome", "https://h/navidrome/sub/rest/stream", true},
	}
	for _, tt := range tests {
		h := NewHostHeaders(tt.server, map[string]string{"X-A": "1"}, nil)
		if got := h.MatchesURL(tt.url); got != tt.want {
			t.Errorf("server %q MatchesURL(%q) = %v, want %v", tt.server, tt.url, got, tt.want)
		}
	}
}

// TestHostHeadersBasePathWire checks that a URL matches only when the path
// that Go sends is under the base path with plain segments.
func TestHostHeadersBasePathWire(t *testing.T) {
	paths := []struct {
		path string
		base bool // match when the server URL has a base path
	}{
		{"/navidrome/rest/stream", true},
		{"/navidrome", true},
		{"/navidrome/", true},
		{"/navidrome/rest/stream/", true},
		{"/navidrome//", false},
		{"/navidrome/rest/stream//", false},
		{"/navidrome/rest/getCoverArt.view", true},
		{"/navidrome2/rest/stream", false},
		{"/other/rest/stream", false},
		{"/navidrome/../other/rest/stream", false},
		{"/navidrome/%2e%2e/other/rest/stream", false},
		{"/navidrome/%2E%2E%2Fother/rest/stream", false},
		{"//navidrome/rest/stream", false},
		{"/Navidrome/rest/stream", false},
		{"/navidrome%2Frest/stream", false},
		{"/navidrome//rest/stream", false},
		{"/navidrome/..;/other/rest/stream", false},
		{"/navidrome/rest%5C..%5Cother", false},
		{"", false},
	}
	for _, server := range []string{"https://h/navidrome", "https://h/navidrome/", "https://h", "https://h/"} {
		h := NewHostHeaders(server, map[string]string{"X-A": "1"}, nil)
		rooted := server == "https://h" || server == "https://h/"
		for _, tt := range paths {
			want := tt.base || rooted
			if got := h.MatchesURL("https://h" + tt.path); got != want {
				t.Errorf("server %q MatchesURL(%q) = %v, want %v", server, tt.path, got, want)
			}
		}
	}
}

// TestHostHeadersUnicodeHostGetsNone checks at the transport level that a
// request to a look-alike host carries no header.
func TestHostHeadersUnicodeHostGetsNone(t *testing.T) {
	var sent http.Header
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sent = r.Header.Clone()
		return &http.Response{StatusCode: 200, Body: http.NoBody, Request: r}, nil
	})
	h := NewHostHeaders("https://music.example.com", map[string]string{"X-Secret": "v"}, nil)
	client := h.Client(&http.Client{Transport: rt})
	for _, u := range []string{"https://mus%C4%B0c.example.com/rest/stream", "https://music.example.com/rest/stream"} {
		sent = nil
		resp, err := client.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		want := u == "https://music.example.com/rest/stream"
		if got := sent.Get("X-Secret") != ""; got != want {
			t.Errorf("%s carries the header = %v, want %v", u, got, want)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestHostHeadersClientRedirect checks that a redirect to another origin
// carries no header, and that the original request is not changed.
func TestHostHeadersClientRedirect(t *testing.T) {
	var other http.Header
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		other = r.Header.Clone()
		io.WriteString(w, "other")
	}))
	defer otherSrv.Close()

	var first, second http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			first = r.Header.Clone()
			http.Redirect(w, r, "/again", http.StatusFound)
		case "/again":
			second = r.Header.Clone()
			http.Redirect(w, r, otherSrv.URL+"/final", http.StatusFound)
		}
	}))
	defer srv.Close()

	h := NewHostHeaders(srv.URL, map[string]string{"CF-Access-Client-Secret": "s3cret", "Authorization": "Basic abc"}, nil)
	client := h.Client(&http.Client{})
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/start", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(req.Header) != 0 {
		t.Errorf("original request header changed: %v", req.Header)
	}
	for name, hdr := range map[string]http.Header{"first hop": first, "same-host hop": second} {
		if hdr.Get("Cf-Access-Client-Secret") != "s3cret" || hdr.Get("Authorization") != "Basic abc" {
			t.Errorf("%s lacks headers: %v", name, hdr)
		}
	}
	if other == nil {
		t.Fatal("redirect target not reached")
	}
	if v := other.Get("Cf-Access-Client-Secret"); v != "" {
		t.Errorf("cross-origin hop got the secret header %q", v)
	}
	if v := other.Get("Authorization"); v != "" {
		t.Errorf("cross-origin hop got Authorization %q", v)
	}
}

// TestHostHeadersOtherPortGetsNone covers a second server on the same host
// name with another port: it is another origin.
func TestHostHeadersOtherPortGetsNone(t *testing.T) {
	var got http.Header
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Clone() }))
	defer otherSrv.Close()
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	h := NewHostHeaders(srv.URL, map[string]string{"X-Secret": "v"}, nil)
	resp, err := h.Client(&http.Client{}).Get(otherSrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got.Get("X-Secret") != "" {
		t.Errorf("another port got the header: %v", got)
	}
}

func TestHostHeadersCaseDuplicateWinner(t *testing.T) {
	for i := 0; i < 20; i++ {
		h := NewHostHeaders("https://m.example.com", map[string]string{"x-foo": "lower", "X-Foo": "upper"}, nil)
		if got := h.header.Get("X-Foo"); got != "upper" {
			t.Fatalf("run %d: value = %q, want upper", i, got)
		}
	}
}

func TestHostHeadersStringHidesValues(t *testing.T) {
	const secret = "SECRET-VALUE"
	h := NewHostHeaders("https://music.example.com", map[string]string{"CF-Access-Client-Secret": secret, "X-A": secret}, nil)
	for _, got := range []string{
		h.String(),
		fmt.Sprintf("%v", h),
		fmt.Sprintf("%+v", h),
		fmt.Sprintf("%#v", h),
		fmt.Sprintf("%+v", struct{ H *HostHeaders }{h}),
	} {
		if strings.Contains(got, secret) {
			t.Errorf("output leaks a value: %q", got)
		}
	}
	if got, want := h.String(), "HostHeaders(https://music.example.com:443 headers=Cf-Access-Client-Secret,X-A)"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
	var none *HostHeaders
	if got := none.String(); got != "HostHeaders(none)" {
		t.Errorf("nil String() = %q", got)
	}
}
