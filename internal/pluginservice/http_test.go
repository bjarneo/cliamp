package pluginservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/wasm"
)

func allowServer(srv *httptest.Server) map[string]map[string]string {
	return map[string]map[string]string{"": {"allowed_private_addresses": srv.Listener.Addr().String()}}
}

func TestHTTPCalls(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("redirect reached a private address outside the allowlist")
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, other.URL, http.StatusFound)
		case "/large":
			io.WriteString(w, strings.Repeat("x", maxResponseBody+1))
		default:
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			w.WriteHeader(http.StatusTeapot)
			io.WriteString(w, strings.Join([]string{r.Method, r.Header.Get("X-Test"), r.Header.Get("Content-Type"), string(data)}, "/"))
		}
	}))
	defer srv.Close()
	s := testService(t, "allowed", allowServer(srv), nil)
	blocked := testService(t, "blocked", nil, nil)
	for _, tc := range []struct {
		s   *Service
		url string
	}{
		{blocked, srv.URL}, {s, srv.URL + "/redirect"}, {s, other.URL},
	} {
		if err := callError(t, tc.s, "http.get", args{"url": tc.url}); !strings.Contains(err, "non-public") {
			t.Fatalf("private request: %s", err)
		}
	}
	callError(t, s, "http.get", args{"url": "file:///tmp/example"})
	for _, tt := range []struct {
		method string
		params args
		want   string
	}{
		{"http.get", args{"headers": args{"X-Test": "ok"}}, "GET/ok//"},
		{"http.post", args{"json": args{"n": 1}}, `POST//application/json/{"n":1}`},
		{"http.post", args{"body": "text", "headers": args{"Content-Type": "text/plain"}}, "POST//text/plain/text"},
	} {
		tt.params["url"] = srv.URL
		got := call(t, s, tt.method, tt.params).(args)
		if got["body"] != tt.want || got["status"] != http.StatusTeapot {
			t.Errorf("%s: got %v, want status 418, body %s", tt.method, got, tt.want)
		}
	}
	if _, err := invoke(t, s, "http.get", args{"url": srv.URL + "/large"}); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("body over the limit: %v", err)
	}
}

// The URL of a request can hold a token. After a redirect to another server,
// that server must not get the URL as the Referer.
func TestHTTPRedirectSendsNoReferer(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "referer="+r.Header.Get("Referer"))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer srv.Close()
	s := testService(t, "allowed", map[string]map[string]string{"": {
		"allowed_private_addresses": srv.Listener.Addr().String() + "," + other.Listener.Addr().String(),
	}}, nil)
	got := call(t, s, "http.get", args{"url": srv.URL + "/audio?token=secret"}).(args)
	if got["body"] != "referer=" {
		t.Errorf("the other server got %q, want no referer", got["body"])
	}
}

// A provider loads whole playlists, so its requests have larger limits than
// the requests of other plugins. No request returns a part of a body.
func TestHTTPLimits(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		size, err := strconv.Atoi(r.URL.Query().Get("size"))
		if err != nil {
			t.Error(err)
		}
		w.Write(make([]byte, size))
	}))
	defer srv.Close()
	for _, tt := range []struct {
		name        string
		permissions []string
		body        int
		timeout     time.Duration
	}{
		{"plugin", []string{"http"}, 1 << 20, 5 * time.Second},
		{"provider", []string{"provider", "http"}, 6_000_000, 30 * time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := New("test", allowServer(srv), nil, tt.permissions)
			t.Cleanup(s.Close)
			if s.client.Timeout != tt.timeout {
				t.Errorf("request timeout = %s, want %s", s.client.Timeout, tt.timeout)
			}
			get := func(size int, binary bool) args {
				return args{"method": "GET", "binary": binary, "url": fmt.Sprintf("%s/?size=%d", srv.URL, size)}
			}
			if got := call(t, s, "http.request", get(tt.body, false)).(args); len(got["body"].(string)) != tt.body {
				t.Errorf("text body has %d bytes, want %d", len(got["body"].(string)), tt.body)
			}
			got := call(t, s, "http.request", get(tt.body, true)).(args)
			if len(got["body"].([]byte)) != tt.body {
				t.Errorf("binary body has %d bytes, want %d", len(got["body"].([]byte)), tt.body)
			}
			// The guest refuses a reply over 8 MiB. Leave room for long headers.
			reply, err := json.Marshal(args{"result": got})
			if err != nil || len(reply) > wasm.MaxMessage-256<<10 {
				t.Errorf("the reply has %d bytes, error %v", len(reply), err)
			}
			for _, binary := range []bool{false, true} {
				if _, err := invoke(t, s, "http.request", get(tt.body+1, binary)); err == nil || !strings.Contains(err.Error(), "too large") {
					t.Errorf("binary %v, 1 byte over the limit: error = %v", binary, err)
				}
			}
		})
	}
}

func TestHTTPCancellation(t *testing.T) {
	for _, mode := range []string{"context", "close"} {
		t.Run(mode, func(t *testing.T) {
			started := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(started)
				<-r.Context().Done()
			}))
			defer srv.Close()
			s := testService(t, "test", allowServer(srv), nil)
			params, err := json.Marshal(args{"url": srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := s.Call(ctx, "http.get", params)
				done <- err
			}()
			select {
			case <-started:
			case err := <-done:
				t.Fatalf("request failed before cancellation: %v", err)
			}
			if mode == "context" {
				cancel()
			} else {
				s.Close()
			}
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("request error = %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("request did not stop")
			}
		})
	}
}

func TestSSRFGuardAllowedPrivateAddrs(t *testing.T) {
	cases := []struct {
		address string
		allowed map[string]bool
		ok      bool
	}{
		{"1.1.1.1:443", nil, true},
		{"127.0.0.1:8085", nil, false},
		{"192.168.1.20:8096", nil, false},
		{"127.0.0.1:8085", map[string]bool{"127.0.0.1:8085": true}, true},
		// only that exact address and port
		{"127.0.0.1:8086", map[string]bool{"127.0.0.1:8085": true}, false},
		{"192.168.1.20:8096", map[string]bool{"127.0.0.1:8085": true}, false},
		{"[::1]:8085", map[string]bool{"[::1]:8085": true}, true},
	}
	for _, c := range cases {
		err := privateAddrs(c.allowed).ssrfGuard("tcp", c.address, nil)
		if (err == nil) != c.ok {
			t.Errorf("ssrfGuard(%s) with %v: err = %v, want allowed = %v", c.address, c.allowed, err, c.ok)
		}
	}
}

func TestResolveAllowedPrivateAddrs(t *testing.T) {
	cfg := map[string]map[string]string{"": {
		"allowed_private_addresses": "127.0.0.1:8085, [::1]:9000, 10.0.0.2:08080, 0:0:0:0:0:0:0:1:7000, localhost:80, 10.0.0.1, ,bad, 10.0.0.3:notaport, 10.0.0.4:0, 10.0.0.5:70000",
	}}
	allowed, invalid := resolveAllowedPrivateAddrs(cfg)

	// a zero-padded port is stored the way the dialer reports it
	want := map[string]bool{"127.0.0.1:8085": true, "[::1]:9000": true, "10.0.0.2:8080": true}
	if len(allowed) != len(want) {
		t.Fatalf("allowed = %v, want %v", allowed, want)
	}
	for addr := range want {
		if !allowed[addr] {
			t.Errorf("allowed is missing %s: %v", addr, allowed)
		}
	}
	// a host name, a missing or out-of-range port and junk are reported, never allowed;
	// an unbracketed IPv6 address with a port is ambiguous and reported too
	wantInvalid := []string{"0:0:0:0:0:0:0:1:7000", "localhost:80", "10.0.0.1", "bad", "10.0.0.3:notaport", "10.0.0.4:0", "10.0.0.5:70000"}
	if !slices.Equal(invalid, wantInvalid) {
		t.Errorf("invalid = %v, want %v", invalid, wantInvalid)
	}

	if allowed, invalid := resolveAllowedPrivateAddrs(nil); len(allowed) != 0 || len(invalid) != 0 {
		t.Errorf("nil config: allowed = %v, invalid = %v, want both empty", allowed, invalid)
	}
}

func TestSSRFGuardSpecialRanges(t *testing.T) {
	tests := []struct {
		name    string
		address string
		ok      bool
	}{
		{"public IPv4", "1.1.1.1:443", true},
		{"public IPv6", "[2606:4700:4700::1111]:443", true},
		{"mapped public IPv4", "[::ffff:1.1.1.1]:443", true},
		{"CGNAT start", "100.64.0.1:80", false},
		{"CGNAT end", "100.127.255.254:443", false},
		{"mapped CGNAT", "[::ffff:100.64.0.1]:80", false},
		{"this network", "0.0.0.1:80", false},
		{"mapped this network", "[::ffff:0.0.0.1]:80", false},
		{"benchmarking", "198.18.0.1:80", false},
		{"benchmarking upper", "198.19.255.254:80", false},
		{"mapped benchmarking", "[::ffff:198.18.0.1]:80", false},
		{"reserved 240/4", "240.0.0.1:80", false},
		{"limited broadcast", "255.255.255.255:80", false},
		{"mapped reserved", "[::ffff:240.0.0.1]:80", false},
		{"NAT64 well-known", "[64:ff9b::1.2.3.4]:80", false},
		{"NAT64 local", "[64:ff9b:1::1]:80", false},
		{"deprecated IPv4-compatible", "[::1.2.3.4]:80", false},
		{"6to4", "[2002:0102:0304::1]:80", false},
		{"Teredo", "[2001:0000:4136:e378::1]:80", false},
		{"site-local fec0", "[fec0::1]:80", false},
		{"mapped loopback", "[::ffff:127.0.0.1]:80", false},
		{"mapped RFC1918", "[::ffff:10.0.0.1]:80", false},
		{"zoned link-local", "[fe80::1%eth0]:80", false},
		{"zoned public IPv6", "[2606:4700:4700::1111%eth0]:443", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := privateAddrs(nil).ssrfGuard("tcp", tt.address, nil)
			if (err == nil) != tt.ok {
				t.Errorf("ssrfGuard(%q) err = %v, want ok = %v", tt.address, err, tt.ok)
			}
		})
	}

	// Mapped IPv4 matches an allowlisted IPv4 entry after Unmap.
	allowed := privateAddrs{"127.0.0.1:8085": true}
	if err := allowed.ssrfGuard("tcp", "[::ffff:127.0.0.1]:8085", nil); err != nil {
		t.Errorf("ssrfGuard mapped allowlisted IPv4 returned %v, want nil", err)
	}
}
