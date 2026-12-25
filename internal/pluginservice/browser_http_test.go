package pluginservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/httpclient"
)

const browserTarget = "https://api.example.org"

type browserTransport func(*http.Request) (*http.Response, error)

func (f browserTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func browserResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func browserService(t *testing.T, id string, origins ...string) (*Service, *atomic.Int32) {
	t.Helper()
	s := New(id, map[string]map[string]string{id: {"cookies_from": "firefox:synthetic", "access_token": "config-secret"}}, nil, []string{"http"})
	t.Cleanup(s.Close)
	loads := new(atomic.Int32)
	s.loadCookies = func(_ context.Context, browser string) (http.CookieJar, error) {
		n := loads.Add(1)
		if browser != "firefox:synthetic" {
			t.Errorf("cookie source = %q", browser)
		}
		jar, _ := cookiejar.New(nil)
		for _, origin := range origins {
			u, _ := url.Parse(origin)
			jar.SetCookies(u, []*http.Cookie{{Name: "session", Value: fmt.Sprintf("%s-%d", id, n), Path: "/", Secure: true, HttpOnly: true}})
		}
		u, _ := url.Parse("https://unrelated.example")
		jar.SetCookies(u, []*http.Cookie{{Name: "unrelated", Value: "other-secret"}})
		return jar, nil
	}
	s.client.Transport = browserTransport(func(*http.Request) (*http.Response, error) { return browserResponse(200, "ok"), nil })
	return s, loads
}

type browserHTTPReply struct {
	Status  int             `json:"status"`
	Body    json.RawMessage `json:"body"`
	Headers http.Header     `json:"headers"`
}

func browserParams(params args) args {
	params["browser_cookies"], params["binary"] = true, true
	return params
}

func browserCall(t *testing.T, s *Service, params args) any {
	t.Helper()
	return call(t, s, "http.get", browserParams(params))
}

func browserInvoke(t *testing.T, s *Service, params args) (any, error) {
	t.Helper()
	return invoke(t, s, "http.get", browserParams(params))
}

func browserCallError(t *testing.T, s *Service, params args) string {
	t.Helper()
	return callError(t, s, "http.get", browserParams(params))
}

func browserCached(s *Service) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

func TestHTTPBrowserCookiesRejectsMethodsAndBodies(t *testing.T) {
	s, loads := browserService(t, "invalid-mode", browserTarget)
	for _, tc := range []struct {
		op    string
		extra args
	}{
		{"post", nil}, {"request", args{"method": "POST"}}, {"request", args{"method": "HEAD"}},
		{"get", args{"method": "POST"}}, {"get", args{"body": ""}}, {"get", args{"json": args{"n": 1}}},
	} {
		params := args{"url": browserTarget, "browser_cookies": true}
		for key, value := range tc.extra {
			params[key] = value
		}
		callError(t, s, "http."+tc.op, params)
	}
	if loads.Load() != 0 {
		t.Fatal("invalid browser-cookie mode exported cookies")
	}
}

func TestHTTPBrowserCookiesContractAndReload(t *testing.T) {
	s, loads := browserService(t, "independent-plugin", browserTarget)
	paths := []string{"/items/%2Fopaque?cursor=a%2Bb&x=2&x=1", "/items?cursor=next%2Fpage", "/another?fresh=true"}
	requests := 0
	s.client.Transport = browserTransport(func(r *http.Request) (*http.Response, error) {
		n := requests
		requests++
		if r.Method != http.MethodGet || r.Body != nil || r.URL.String() != browserTarget+paths[n] || r.RequestURI != "" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
		}
		deadline, bounded := r.Context().Deadline()
		if !bounded || time.Until(deadline) <= 0 || time.Until(deadline) > requestTimeout {
			t.Fatal("browser request has no bounded deadline")
		}
		wantSession := "session=independent-plugin-1"
		if n == 1 {
			wantSession = "session=rotated-secret"
		}
		if n == 2 {
			wantSession = "session=independent-plugin-2"
		}
		if r.Header.Get("Cookie") != wantSession || r.Header.Get("Authorization") != "" || r.Header.Get("Accept") != "application/json" {
			t.Fatalf("unexpected browser headers: %v", r.Header)
		}
		body := "\x00\xffbinary"
		if n == 1 {
			body = "text body"
		}
		resp := browserResponse(201, body)
		resp.Header = http.Header{"set-cookie": {"secret=reply-secret"}, "Set-Cookie": {"session=rotated-secret; Path=/; Secure; HttpOnly"}, "Set-Cookie2": {"secret=reply-secret"}, "Cookie": {"secret=reply-secret"}, "Retry-After": {"17"}, "Content-Type": {"application/octet-stream"}}
		return resp, nil
	})
	for n, path := range paths {
		op, wantBody := "http.get", `"AP9iaW5hcnk="`
		params := args{"url": browserTarget + path, "browser_cookies": true, "binary": true, "headers": map[string]string{"Accept": "application/json"}, "reload": n == 2}
		if n == 1 {
			op, wantBody = "http.request", `"text body"`
			params["method"] = "GET"
			delete(params, "binary") // Text is the default, including through http.request.
		}
		wire, err := json.Marshal(call(t, s, op, params))
		var reply browserHTTPReply
		if err != nil || json.Unmarshal(wire, &reply) != nil || reply.Status != 201 || string(reply.Body) != wantBody || reply.Headers.Get("Retry-After") != "17" || len(reply.Headers) != 2 {
			t.Fatalf("invalid reply: %s, %v", wire, err)
		}
		if strings.Contains(string(wire), "secret") || strings.Contains(string(wire), "independent-plugin-") {
			t.Fatalf("unsafe or non-binary ABI reply: %s", wire)
		}
	}
	if loads.Load() != 2 || requests != 3 || browserCached(s) != 1 {
		t.Fatalf("exports=%d requests=%d cached=%d", loads.Load(), requests, browserCached(s))
	}
}

func TestHTTPBrowserCookiesInvalidArgumentsClearOnlyTargetSession(t *testing.T) {
	other := "https://other.example.org"
	s, loads := browserService(t, "invalid-request", browserTarget, other)
	browserCall(t, s, args{"url": browserTarget})
	browserCall(t, s, args{"url": other})
	browserCallError(t, s, args{"url": browserTarget, "body": "not-allowed"})
	if browserCached(s) != 1 || loads.Load() != 2 {
		t.Fatal("invalid request retained its session or cleared another origin")
	}
	browserCall(t, s, args{"url": other + "/next"})
	if loads.Load() != 2 {
		t.Fatal("invalid request invalidated an unrelated origin")
	}
}

func TestHTTPBrowserCookiesValidatesBeforeCookieExport(t *testing.T) {
	s, loads := browserService(t, "generic", browserTarget)
	for _, target := range []string{
		"http://api.example.org/items", "https://api.example.org:0/items", "https://api.example.org:65536/items",
		"https://user:password-secret@api.example.org/items",
		"https://api.example.org/items#fragment-secret", "https://api.example.org/%zz?token=secret",
	} {
		if err := browserCallError(t, s, args{"url": target}); strings.Contains(err, "secret") {
			t.Fatalf("URL leaked: %s", err)
		}
	}
	for key, value := range (args{"method": "POST", "body": "secret", "browser": "another", "cookies_from": "another", "cookies": "secret", "query": "guest-schema"}) {
		browserCallError(t, s, args{"url": browserTarget, key: value})
	}
	for _, raw := range []string{`null`, `[]`, `{}`, `{"url":1}`, `{"url":"https://api.example.org"} {}`, `{"url":"https://api.example.org","browser_cookies":true,"reload":"true"}`} {
		if got, err := s.Call(t.Context(), "http.get", json.RawMessage(raw)); got != nil || err == nil {
			t.Errorf("accepted %s: %v %v", raw, got, err)
		}
	}
	for _, header := range []string{"Cookie", "cOoKiE2", "AUTHORIZATION", "proxy-authorization", "hOsT", "Bad Header", "Cookie "} {
		if err := browserCallError(t, s, args{"url": browserTarget, "headers": map[string]string{header: "override-secret"}}); strings.Contains(err, "secret") {
			t.Fatal(err)
		}
	}
	browserCallError(t, s, args{"url": browserTarget, "headers": map[string]string{"Accept": "x\r\nCookie: secret"}})
	if loads.Load() != 0 {
		t.Fatalf("invalid input exported cookies %d times", loads.Load())
	}
}

func TestHTTPBrowserCookiesCapturesHostPolicy(t *testing.T) {
	cfg := map[string]map[string]string{"arbitrary": {"cookies_from": "firefox:original"}}
	permissions := []string{"http"}
	s := New("arbitrary", cfg, nil, permissions)
	defer s.Close()
	cfg["arbitrary"]["cookies_from"] = "changed"
	s.loadCookies = func(_ context.Context, source string) (http.CookieJar, error) {
		if source != "firefox:original" {
			t.Fatalf("configuration not captured: %s", source)
		}
		jar, _ := cookiejar.New(nil)
		u, _ := url.Parse(browserTarget)
		jar.SetCookies(u, []*http.Cookie{{Name: "session", Value: "synthetic"}})
		return jar, nil
	}
	s.client.Transport = browserTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.example.org" {
			t.Fatalf("authority not normalized: %s", r.URL)
		}
		return browserResponse(200, "ok"), nil
	})
	browserCall(t, s, args{"url": "https://API.EXAMPLE.ORG:443/items"})
	browserCallError(t, s, args{"url": "https://other.example/items"})
}

func TestHTTPBrowserCookiesPluginAndOriginIsolation(t *testing.T) {
	other := "https://second.example.org"
	first, firstLoads := browserService(t, "first", browserTarget, other)
	second, secondLoads := browserService(t, "second", browserTarget)
	for _, s := range []*Service{first, second} {
		s.client.Transport = browserTransport(func(r *http.Request) (*http.Response, error) {
			want := "session=first-1"
			if s == second {
				want = "session=second-1"
			} else if r.URL.Host == "second.example.org" {
				want = "session=first-2"
			}
			if r.Header.Get("Cookie") != want {
				t.Fatalf("cross-session cookie: %s, want %s", r.Header.Get("Cookie"), want)
			}
			return browserResponse(200, "ok"), nil
		})
	}
	browserCall(t, first, args{"url": browserTarget + "/one"})
	browserCall(t, second, args{"url": browserTarget + "/two"})
	browserCall(t, first, args{"url": other + "/one"})
	browserCall(t, first, args{"url": browserTarget + "/three"})
	browserCallError(t, first, args{"url": other, "headers": map[string]string{"Cookie": "forbidden"}})
	browserCallError(t, first, args{"url": other, "browser": "not-allowed"})
	if firstLoads.Load() != 2 || secondLoads.Load() != 1 || browserCached(first) != 1 || browserCached(second) != 1 {
		t.Fatal("failure was not isolated to the relevant plugin and origin")
	}
}

func TestHTTPBrowserCookiesDoesNotChangeOrdinaryHTTP(t *testing.T) {
	s, loads := browserService(t, "ordinary", browserTarget)
	browserCall(t, s, args{"url": browserTarget})
	s.client.Transport = browserTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "caller=value" || r.Header.Get("Authorization") != "Bearer ordinary-token" {
			t.Fatalf("ordinary HTTP changed: %v", r.Header)
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != "ordinary request" {
			t.Fatalf("ordinary request body changed: %q", body)
		}
		resp := browserResponse(202, "ordinary body")
		resp.Header.Set("Set-Cookie", "ordinary=response")
		return resp, nil
	})
	for _, tc := range []struct {
		op                    string
		binary, explicitFalse bool
	}{
		{"get", false, false}, {"get", true, true}, {"post", true, false}, {"request", false, true},
	} {
		params := args{"url": browserTarget, "method": "GET", "binary": tc.binary, "body": "ordinary request", "reload": "ignored outside browser mode", "headers": map[string]string{"Cookie": "caller=value", "Authorization": "Bearer ordinary-token"}}
		if tc.explicitFalse {
			params["browser_cookies"] = false
		}
		got := call(t, s, "http."+tc.op, params).(map[string]any)
		if got["status"] != 202 || got["headers"].(http.Header).Get("Set-Cookie") != "ordinary=response" || s.client.Jar != nil || loads.Load() != 1 {
			t.Fatalf("ordinary HTTP ABI or session changed: %v", got)
		}
		if tc.binary {
			if body, ok := got["body"].([]byte); !ok || string(body) != "ordinary body" {
				t.Fatalf("ordinary binary body = %T %v", got["body"], got["body"])
			}
		} else if got["body"] != "ordinary body" {
			t.Fatalf("ordinary text body = %T %v", got["body"], got["body"])
		}
	}
}

func TestHTTPBrowserCookiesRedirectsStatusAndBounds(t *testing.T) {
	for _, tc := range []struct {
		status, size int
		provider     bool
	}{
		{302, 0, false}, {307, 0, false}, {401, 4, false}, {429, 4, false}, {503, 4, false},
		{200, maxResponseBody, false}, {200, maxResponseBody + 1, false},
		{200, maxProviderResponseBody, true}, {200, maxProviderResponseBody + 1, true},
	} {
		t.Run(fmt.Sprintf("%d-%d", tc.status, tc.size), func(t *testing.T) {
			s, _ := browserService(t, "bounded", browserTarget)
			if tc.provider {
				limits := New("provider", nil, nil, []string{"provider", "http"})
				t.Cleanup(limits.Close)
				s.maxBody, s.client.Timeout = limits.maxBody, limits.client.Timeout
			}
			requests := 0
			s.client.Transport = browserTransport(func(*http.Request) (*http.Response, error) {
				requests++
				if requests > 1 {
					t.Fatal("followed browser-session redirect")
				}
				resp := browserResponse(tc.status, strings.Repeat("x", tc.size))
				resp.Header.Set("Location", "https://unrelated.example/items")
				resp.Header.Set("Retry-After", "Wed, 21 Oct 2030 07:28:00 GMT")
				return resp, nil
			})
			got, err := browserInvoke(t, s, args{"url": browserTarget})
			if int64(tc.size) > s.maxBody {
				if got != nil || !errors.Is(err, httpclient.ErrTooLarge) || browserCached(s) != 0 {
					t.Fatalf("body limit = %v %v", got, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			reply := got.(map[string]any)
			if reply["status"] != tc.status || len(reply["body"].([]byte)) != tc.size || reply["headers"].(http.Header).Get("Retry-After") != "Wed, 21 Oct 2030 07:28:00 GMT" {
				t.Fatalf("reply lost status/body/headers: %+v", reply)
			}
			if tc.status != 200 && browserCached(s) != 0 {
				t.Fatal("failed status retained browser session")
			}
		})
	}
}

func TestHTTPBrowserCookiesKeepsDNSAndPrivateAddressGuard(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("blocked target received browser cookies") }))
	defer server.Close()
	for _, target := range []string{server.URL, browserTarget} {
		s, _ := browserService(t, "guard", target)
		s.client = newHTTPClient(nil, requestTimeout)
		if target == browserTarget {
			// A public name resolving to loopback is still blocked at the dial hook.
			transport := s.client.Transport.(*http.Transport)
			dialer := &net.Dialer{Control: privateAddrs(nil).ssrfGuard}
			transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, server.Listener.Addr().String())
			}
		}
		if err := browserCallError(t, s, args{"url": target}); strings.Contains(err, "127.0.0.1") || browserCached(s) != 0 {
			t.Fatalf("unsafe private-target error/cache: %s", err)
		}
	}
}

func TestHTTPBrowserCookiesEmptyExpiredAndExportFailures(t *testing.T) {
	s, loads := browserService(t, "expiry", browserTarget)
	browserCall(t, s, args{"url": browserTarget})
	u, _ := url.Parse(browserTarget)
	s.sessions[browserTarget].client.Jar.SetCookies(u, []*http.Cookie{{Name: "session", Path: "/", MaxAge: -1}})
	browserCallError(t, s, args{"url": browserTarget + "/next"})
	if browserCached(s) != 0 || loads.Load() != 1 {
		t.Fatal("expired session was used or silently refreshed")
	}
	browserCall(t, s, args{"url": browserTarget})
	if loads.Load() != 2 {
		t.Fatal("cleared session was not loaded again")
	}
	for _, exporter := range []func(context.Context, string) (http.CookieJar, error){
		func(context.Context, string) (http.CookieJar, error) { return nil, errors.New("cookie-secret") },
		func(context.Context, string) (http.CookieJar, error) { return nil, nil },
		func(context.Context, string) (http.CookieJar, error) { return cookiejar.New(nil) },
	} {
		s.loadCookies = exporter
		if err := browserCallError(t, s, args{"url": browserTarget, "reload": true}); strings.Contains(err, "cookie-secret") || browserCached(s) != 0 {
			t.Fatal(err)
		}
	}
	s.browser = ""
	if err := browserCallError(t, s, args{"url": browserTarget}); !strings.Contains(err, "cookies_from") {
		t.Fatal(err)
	}
}

func TestHTTPBrowserCookiesSanitizesErrorsAndPreservesCategories(t *testing.T) {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded, errors.New("proxy-secret"), &net.DNSError{Err: "dns-secret", Name: "private-secret", IsTimeout: true}} {
		for _, stage := range []string{"export", "transport", "body"} {
			t.Run(stage+"/"+cause.Error(), func(t *testing.T) {
				s, _ := browserService(t, "errors", browserTarget)
				wrapped := &url.Error{Op: "Get", URL: "https://example.org/?token=url-secret", Err: cause}
				switch stage {
				case "export":
					s.loadCookies = func(context.Context, string) (http.CookieJar, error) { return nil, wrapped }
				case "transport":
					s.client.Transport = browserTransport(func(*http.Request) (*http.Response, error) { return nil, wrapped })
				case "body":
					s.client.Transport = browserTransport(func(*http.Request) (*http.Response, error) {
						resp := browserResponse(200, "")
						resp.Body = io.NopCloser(browserErrorReader{wrapped})
						return resp, nil
					})
				}
				got, err := browserInvoke(t, s, args{"url": browserTarget})
				if got != nil || err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "https://") || browserCached(s) != 0 {
					t.Fatalf("unsafe failure: %v %v", got, err)
				}
				if cause.Error() == "proxy-secret" {
					want := map[string]string{"export": "cannot read browser session; check cookies_from, browser profile and keyring", "transport": "browser HTTP request failed", "body": "browser HTTP response failed"}[stage]
					if err.Error() != want {
						t.Fatalf("error message = %q, want %q", err, want)
					}
				}
				want := cause
				if timeout, ok := cause.(net.Error); ok && timeout.Timeout() {
					want = context.DeadlineExceeded
				}
				if (want == context.Canceled || want == context.DeadlineExceeded) && !errors.Is(err, want) {
					t.Fatalf("lost category: %v, want %v", err, want)
				}
			})
		}
	}
}

type browserErrorReader struct{ err error }

func (r browserErrorReader) Read([]byte) (int, error) { return 0, r.err }

func TestHTTPBrowserCookiesCancellationAndCleanup(t *testing.T) {
	for _, stage := range []string{"before dispatch", "export", "transport"} {
		t.Run(stage, func(t *testing.T) {
			s, _ := browserService(t, "cancel", browserTarget)
			browserCall(t, s, args{"url": browserTarget})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reached := make(chan struct{})
			switch stage {
			case "before dispatch":
				cancel()
			case "export":
				s.loadCookies = func(ctx context.Context, _ string) (http.CookieJar, error) {
					close(reached)
					<-ctx.Done()
					return nil, ctx.Err()
				}
			case "transport":
				s.sessions[browserTarget].client.Transport = browserTransport(func(r *http.Request) (*http.Response, error) {
					close(reached)
					<-r.Context().Done()
					return nil, r.Context().Err()
				})
			}
			// Refresh only for the export case; other cases exercise a cached jar.
			params := fmt.Appendf(nil, `{"url":%q,"browser_cookies":true,"binary":true,"reload":%t}`, browserTarget, stage == "export")
			done := make(chan error, 1)
			go func() { _, err := s.Call(ctx, "http.get", params); done <- err }()
			if stage != "before dispatch" {
				<-reached
				cancel()
			}
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) || browserCached(s) != 0 {
					t.Fatalf("cancel = %v, cache=%d", err, browserCached(s))
				}
			case <-time.After(5 * time.Second):
				t.Fatal("browser read ignored caller cancellation")
			}
		})
	}
	for _, closeService := range []bool{false, true} {
		s, loads := browserService(t, "cleanup", browserTarget)
		browserCall(t, s, args{"url": browserTarget})
		if closeService {
			s.Close()
		} else {
			s.ReleaseConnections()
		}
		if browserCached(s) != 0 {
			t.Fatal("cleanup retained browser cookies")
		}
		if !closeService {
			browserCall(t, s, args{"url": browserTarget})
			if loads.Load() != 2 {
				t.Fatal("released session reused cookies")
			}
		}
	}
}

func TestHTTPBrowserCookiesCloseCancelsActiveRequest(t *testing.T) {
	s, _ := browserService(t, "close-active", browserTarget)
	reached := make(chan struct{})
	s.client.Transport = browserTransport(func(r *http.Request) (*http.Response, error) {
		close(reached)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	done := make(chan error, 1)
	go func() {
		_, err := s.Call(t.Context(), "http.get", json.RawMessage(`{"browser_cookies":true,"binary":true,"url":"https://api.example.org"}`))
		done <- err
	}()
	<-reached
	s.Close()
	if err := <-done; !errors.Is(err, context.Canceled) || browserCached(s) != 0 {
		t.Fatalf("Close left active request/session: %v", err)
	}
}

func TestHTTPBrowserCookiesInvalidationSupersedesRequestInFlight(t *testing.T) {
	for _, reload := range []bool{false, true} {
		t.Run(fmt.Sprintf("reload=%t", reload), func(t *testing.T) {
			s, loads := browserService(t, "in-flight-request", browserTarget)
			browserCall(t, s, args{"url": browserTarget})
			reached, release := make(chan struct{}), make(chan struct{})
			s.sessions[browserTarget].client.Transport = browserTransport(func(*http.Request) (*http.Response, error) {
				close(reached)
				<-release
				return browserResponse(401, "stale response"), nil
			})
			done := make(chan error, 1)
			go func() {
				_, err := s.Call(t.Context(), "http.get", json.RawMessage(`{"browser_cookies":true,"url":"https://api.example.org"}`))
				done <- err
			}()
			<-reached
			if !reload {
				s.ReleaseConnections()
			}
			browserCall(t, s, args{"url": browserTarget, "reload": reload})
			close(release)
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatalf("superseded request = %v, want cancellation", err)
			}
			browserCall(t, s, args{"url": browserTarget + "/next"})
			if loads.Load() != 2 || browserCached(s) != 1 {
				t.Fatalf("stale request removed replacement: exports=%d cache=%d", loads.Load(), browserCached(s))
			}
		})
	}
}

func TestHTTPBrowserCookiesReloadSupersedesExportInFlight(t *testing.T) {
	s, _ := browserService(t, "concurrent", browserTarget)
	reached, release := make(chan struct{}), make(chan struct{})
	var exports, stale atomic.Int32
	s.loadCookies = func(context.Context, string) (http.CookieJar, error) {
		n := exports.Add(1)
		if n == 1 {
			close(reached)
			<-release
		}
		jar, _ := cookiejar.New(nil)
		u, _ := url.Parse(browserTarget)
		jar.SetCookies(u, []*http.Cookie{{Name: "session", Value: fmt.Sprint(n)}})
		return jar, nil
	}
	s.client.Transport = browserTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "session=2" {
			stale.Add(1)
		}
		return browserResponse(200, "ok"), nil
	})
	done := make(chan error, 1)
	go func() {
		_, err := s.Call(t.Context(), "http.get", json.RawMessage(`{"browser_cookies":true,"binary":true,"url":"https://api.example.org"}`))
		done <- err
	}()
	<-reached
	browserCall(t, s, args{"url": browserTarget, "reload": true})
	close(release)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("superseded export = %v, want cancellation", err)
	}
	browserCall(t, s, args{"url": browserTarget + "/next"})
	if exports.Load() != 2 || stale.Load() != 0 {
		t.Errorf("reload reused stale browser cookies: exports=%d stale requests=%d", exports.Load(), stale.Load())
	}
}

func TestHTTPBrowserCookiesReleaseDuringExportCannotRestoreSession(t *testing.T) {
	s, _ := browserService(t, "in-flight", browserTarget)
	reached, release := make(chan struct{}), make(chan struct{})
	load := s.loadCookies
	s.loadCookies = func(ctx context.Context, source string) (http.CookieJar, error) {
		close(reached)
		<-release
		return load(ctx, source)
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.Call(t.Context(), "http.get", json.RawMessage(`{"browser_cookies":true,"binary":true,"url":"https://api.example.org"}`))
		done <- err
	}()
	<-reached
	s.ReleaseConnections()
	close(release)
	if err := <-done; !errors.Is(err, context.Canceled) || browserCached(s) != 0 {
		t.Fatalf("released export restored session: %v", err)
	}
}

func TestHTTPBrowserOriginNormalization(t *testing.T) {
	for raw, want := range map[string]string{
		"https://EXAMPLE.org:0443/":               "https://example.org",
		"https://example.org:08443/items?a=2&a=1": "https://example.org:8443",
		"https://[2001:0db8::1]:443/items":        "https://[2001:db8::1]",
		"https://127.0.0.1:443/":                  "https://127.0.0.1",
		"https://b\u00fccher.example/":            "https://xn--bcher-kva.example",
		"https://example.org./":                   "https://example.org.",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		before := u.String()
		got, err := browserOrigin(u)
		if err != nil || got != want || u.String() != before {
			t.Errorf("browserOrigin(%q) = %q, %v; want %q without rewriting URL", raw, got, err, want)
		}
	}
}

func TestHTTPBrowserOriginRejectsMalformedAuthority(t *testing.T) {
	for _, raw := range []string{
		"", "//example.org", "http://example.org", "https:example.org", "https:///items", "https://user@example.org",
		"https://example.org:", "https://example.org:0", "https://example.org:65536", "https://[fe80::1%25en0]",
		"https://*.example.org", "https://example..org", "https://-example.org", "https://example-.org", "https://foo_bar.example",
		"https://[example.org]", "https://example.org/#secret",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		if origin, err := browserOrigin(u); err == nil {
			t.Errorf("accepted %q as %q", raw, origin)
		}
	}
	if _, err := browserOrigin(nil); err == nil {
		t.Fatal("accepted nil URL")
	}
}
