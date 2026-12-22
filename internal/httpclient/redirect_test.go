package httpclient

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// redirectOnce answers /start with a redirect to target. It records the
// request that reaches any other path.
type redirectOnce struct {
	code   int
	target string
	got    *http.Request
	body   string
}

func (r *redirectOnce) RoundTrip(req *http.Request) (*http.Response, error) {
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: req}
	if req.URL.Path == "/start" {
		resp.StatusCode = r.code
		resp.Header.Set("Location", r.target)
		return resp, nil
	}
	r.got = req
	if req.Body != nil {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		r.body = string(body)
	}
	return resp, nil
}

var redirectTargets = []struct {
	name, from, to string
	sameServer     bool
}{
	{"relative", "http://nas:8096", "/next", true},
	{"same address", "http://nas:8096", "http://nas:8096/next", true},
	{"other letter case and default port", "http://nas", "http://NAS:80/next", true},
	{"upgrade to https", "http://nas", "https://nas/next", true},
	{"upgrade to https on another port", "http://nas:8096", "https://nas:8920/next", true},
	{"downgrade to http", "https://nas", "http://nas/next", false},
	{"other port", "http://nas:8096", "http://nas:8097/next", false},
	{"other host", "https://nas.example.com", "https://proxy.example.com/next", false},
	{"upgrade on another host", "http://nas", "https://nas.example.com/next", false},
	{"host with the same start", "https://nas.example.com", "https://nas.example.com.evil.test/next", false},
}

func TestSameServerKeepsTheLogin(t *testing.T) {
	for _, tt := range redirectTargets {
		for _, code := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				t.Run(tt.name+"/"+method+"/"+http.StatusText(code), func(t *testing.T) {
					var body io.Reader
					want := ""
					if method == http.MethodPost {
						want = "password"
						body = strings.NewReader(want)
					}
					req, err := http.NewRequest(method, tt.from+"/start?token=secret", body)
					if err != nil {
						t.Fatal(err)
					}
					req.Header.Set("X-Emby-Token", "secret")
					transport := &redirectOnce{code: code, target: tt.to}
					resp, err := SameServer(&http.Client{Transport: transport}).Do(req)
					if err != nil {
						t.Fatal(err)
					}
					// Go sends no body after a 301 or 302, so a POST cannot go on.
					follow := tt.sameServer && (method == http.MethodGet || code >= http.StatusTemporaryRedirect)
					if !follow {
						if transport.got != nil || resp.StatusCode != code {
							t.Fatalf("%s got a request, status %d, want no request and the status %d", tt.to, resp.StatusCode, code)
						}
						return
					}
					if transport.got == nil || transport.got.Method != method || transport.body != want ||
						transport.got.Header.Get("X-Emby-Token") != "secret" {
						t.Fatalf("%s got %+v with the body %q, want the complete request", tt.to, transport.got, transport.body)
					}
				})
			}
		}
	}
}

// Streaming and NewAPI follow a redirect to any server. The URL that sent the
// redirect can hold a login, so another server must not get it as the Referer.
func TestRedirectSendsNoRefererToAnotherServer(t *testing.T) {
	for name, client := range map[string]*http.Client{"Streaming": Streaming, "NewAPI": NewAPI(time.Second)} {
		for _, tt := range redirectTargets {
			t.Run(name+"/"+tt.name, func(t *testing.T) {
				c := *client
				transport := &redirectOnce{code: http.StatusFound, target: tt.to}
				c.Transport = transport
				if _, err := c.Get(tt.from + "/start?token=secret"); err != nil {
					t.Fatal(err)
				}
				if transport.got == nil {
					t.Fatal("the client did not follow the redirect")
				}
				if referer := transport.got.Header.Get("Referer"); !tt.sameServer && referer != "" {
					t.Errorf("Referer = %q, want none", referer)
				}
			})
		}
	}
}

// A Referer that the caller sets is not the previous URL, so it stays. The
// NetEase lyrics request needs its own.
func TestRedirectKeepsAnExplicitReferer(t *testing.T) {
	const want = "https://music.example.com"
	transport := &redirectOnce{code: http.StatusFound, target: "https://other.example.com/next"}
	c := NewAPI(time.Second)
	c.Transport = transport
	req, err := http.NewRequest(http.MethodGet, want+"/start", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Referer", want)
	if _, err := c.Do(req); err != nil {
		t.Fatal(err)
	}
	if got := transport.got.Header.Get("Referer"); got != want {
		t.Fatalf("Referer = %q, want %q", got, want)
	}
}

func TestRedirectLimit(t *testing.T) {
	for name, client := range map[string]*http.Client{
		"SameServer": SameServer(&http.Client{}), "Streaming": Streaming, "NewAPI": NewAPI(time.Second),
	} {
		t.Run(name, func(t *testing.T) {
			requests := 0
			c := *client
			c.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests++
				return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {"/again"}}, Body: http.NoBody, Request: req}, nil
			})
			_, err := c.Get("http://nas/again")
			if err == nil || !strings.Contains(err.Error(), "stopped after 10 redirects") || requests != 10 {
				t.Fatalf("Get() error = %v after %d requests, want the limit of 10", err, requests)
			}
		})
	}
}

func TestStatusNamesTheNewAddress(t *testing.T) {
	server, err := url.Parse("https://nas.example.com/rest/ping?t=secret")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name     string
		code     int
		status   string
		location string
		want     string
	}{
		{"redirect", 308, "308 Permanent Redirect", "https://new.example.com:8443/rest/ping?t=secret", "308 Permanent Redirect to https://new.example.com:8443"},
		{"user in the target", 302, "302 Found", "https://user:pass@new.example.com/", "302 Found to https://new.example.com"},
		{"path on the same server", 302, "302 Found", "https://nas.example.com/jellyfin/web/?t=secret", "302 Found to https://nas.example.com/jellyfin/web/"},
		{"relative target", 302, "302 Found", "/login?t=secret", "302 Found to https://nas.example.com/login"},
		{"no target", 302, "302 Found", "", "302 Found"},
		{"location without a redirect", 201, "201 Created", "https://new.example.com/1", "201 Created"},
		{"error", 401, "401 Unauthorized", "", "401 Unauthorized"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resp := &http.Response{StatusCode: tt.code, Status: tt.status, Header: http.Header{}, Request: &http.Request{URL: server}}
			if tt.location != "" {
				resp.Header.Set("Location", tt.location)
			}
			if got := Status(resp); got != tt.want {
				t.Fatalf("Status() = %q, want %q", got, tt.want)
			}
		})
	}
}
