package radio

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// directoryServers sends the requests for each host name to its own local
// server and records the hosts in the order of the requests.
type directoryServers struct {
	mu      sync.Mutex
	asked   []string
	targets map[string]string // host name to the address of a local server
}

func (d *directoryServers) RoundTrip(req *http.Request) (*http.Response, error) {
	d.mu.Lock()
	d.asked = append(d.asked, req.URL.Host)
	d.mu.Unlock()
	clone := req.Clone(req.Context())
	clone.URL.Scheme, clone.URL.Host = "http", d.targets[req.URL.Host]
	return http.DefaultTransport.RoundTrip(clone)
}

func (d *directoryServers) take() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	asked := d.asked
	d.asked = nil
	return asked
}

// installDirectoryServers makes one directory server for each handler, with the
// names a, b, c and so on. A nil handler is a server that refuses connections.
func installDirectoryServers(t *testing.T, handlers ...http.HandlerFunc) *directoryServers {
	t.Helper()
	d := &directoryServers{targets: map[string]string{}}
	var hosts []string
	for i, handler := range handlers {
		srv := httptest.NewServer(handler)
		if handler == nil {
			srv.Close()
		} else {
			t.Cleanup(srv.Close)
		}
		host := string(rune('a' + i))
		hosts = append(hosts, host)
		d.targets[host] = strings.TrimPrefix(srv.URL, "http://")
	}
	oldClient, oldServers := catalogClient, catalogServers
	catalogClient = &http.Client{Timeout: 30 * time.Second, Transport: d}
	catalogServers = &serverList{hosts: hosts}
	t.Cleanup(func() { catalogClient, catalogServers = oldClient, oldServers })
	return d
}

func answer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func TestDirectoryAsksTheNextServer(t *testing.T) {
	ok := answer(http.StatusOK, `[{"stationuuid":"1","name":"Jazz FM","url_resolved":"https://jazz.example/live"}]`)
	cut := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1000")
		_, _ = io.WriteString(w, `[{"name":"Jazz`)
	}
	down := answer(http.StatusServiceUnavailable, "down")

	for _, tt := range []struct {
		name    string
		servers []http.HandlerFunc
		asked   []string // by the first request
		next    []string // by the request after it
		wantErr string
	}{
		{"the first server works", []http.HandlerFunc{ok, ok, ok}, []string{"a"}, []string{"a"}, ""},
		{"no connection", []http.HandlerFunc{nil, ok, ok}, []string{"a", "b"}, []string{"b"}, ""},
		{"server error", []http.HandlerFunc{down, ok, ok}, []string{"a", "b"}, []string{"b"}, ""},
		{"a response that ends early", []http.HandlerFunc{cut, ok, ok}, []string{"a", "b"}, []string{"b"}, ""},
		{"2 servers down", []http.HandlerFunc{nil, down, ok}, []string{"a", "b", "c"}, []string{"c"}, ""},
		{"every server down", []http.HandlerFunc{nil, nil, down}, []string{"a", "b", "c"}, []string{"a", "b", "c"}, "radio-browser: HTTP 503"},
		// Each server gives the same answer to a request that is wrong.
		{"client error", []http.HandlerFunc{answer(http.StatusNotFound, ""), ok}, []string{"a"}, []string{"a"}, "radio-browser: HTTP 404"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := installDirectoryServers(t, tt.servers...)
			for _, want := range [][]string{tt.asked, tt.next} {
				stations, err := Stations(StationQuery{Name: "jazz"})
				if tt.wantErr != "" {
					if err == nil || err.Error() != tt.wantErr {
						t.Fatalf("Stations error = %v, want %q", err, tt.wantErr)
					}
				} else if err != nil || len(stations) != 1 || stations[0].Name != "Jazz FM" {
					t.Fatalf("Stations = %+v, %v", stations, err)
				}
				if got := d.take(); !slices.Equal(got, want) {
					t.Errorf("servers asked = %q, want %q", got, want)
				}
			}
		})
	}
}

func TestEveryDirectoryRequestAsksTheNextServer(t *testing.T) {
	for _, tt := range []struct {
		name string
		path string
		call func() error
	}{
		{"stations", "/json/stations/search", func() error { _, err := Stations(StationQuery{}); return err }},
		{"station", "/json/stations/byuuid/1", func() error {
			_, _, err := StationByUUID(context.Background(), "1")
			return err
		}},
		{"countries", "/json/countries", func() error { _, err := FetchCountries(); return err }},
		{"states", "/json/states/The Netherlands/", func() error { _, err := FetchStates("The Netherlands"); return err }},
		{"tags", "/json/tags", func() error { _, err := FetchTags(); return err }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var path string
			d := installDirectoryServers(t, nil, func(w http.ResponseWriter, r *http.Request) {
				path = r.URL.Path
				_, _ = io.WriteString(w, "[]")
			})
			if err := tt.call(); err != nil {
				t.Fatal(err)
			}
			if got := d.take(); !slices.Equal(got, []string{"a", "b"}) || path != tt.path {
				t.Errorf("servers asked = %q for %q, want a and b for %q", got, path, tt.path)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// slowBody gives its data after a delay.
type slowBody struct {
	io.Reader
	delay time.Duration
}

func (b *slowBody) Read(p []byte) (int, error) {
	time.Sleep(b.delay)
	b.delay = 0
	return b.Reader.Read(p)
}

func (*slowBody) Close() error { return nil }

// A server that accepts the connection and never answers must not use up the
// time of a caller with a deadline, such as the refresh of a favorite. A slow
// download is not a failure, and neither is a slow start of the last server.
func TestDirectoryWaitsForAServer(t *testing.T) {
	response := func(delay time.Duration) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: &slowBody{strings.NewReader("[]"), delay}}, nil
	}
	hang := func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	slowStart := func(*http.Request) (*http.Response, error) {
		time.Sleep(2 * serverWait)
		return response(0)
	}
	slowDownload := func(*http.Request) (*http.Response, error) { return response(2 * serverWait) }

	for _, tt := range []struct {
		name    string
		servers map[string]roundTripFunc
		asked   []string
		took    time.Duration
	}{
		{"no answer", map[string]roundTripFunc{"a": hang, "b": slowDownload}, []string{"a", "b"}, 3 * serverWait},
		{"slow download", map[string]roundTripFunc{"a": slowDownload}, []string{"a"}, 2 * serverWait},
		{"slow last server", map[string]roundTripFunc{"a": hang, "b": slowStart}, []string{"a", "b"}, 3 * serverWait},
	} {
		t.Run(tt.name, func(t *testing.T) {
			installDirectoryServers(t, nil, nil)
			synctest.Test(t, func(t *testing.T) {
				var asked []string
				catalogClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					asked = append(asked, req.URL.Host)
					return tt.servers[req.URL.Host](req)
				})}
				start := time.Now()
				if _, err := Stations(StationQuery{}); err != nil {
					t.Fatal(err)
				}
				if took := time.Since(start); !slices.Equal(asked, tt.asked) || took != tt.took {
					t.Errorf("asked %q in %v, want %q in %v", asked, took, tt.asked, tt.took)
				}
			})
		})
	}
}

func TestDirectoryStopsWhenTheCallerDoes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := installDirectoryServers(t, func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	}, answer(http.StatusOK, "[]"))

	if _, err := stationsContext(ctx, StationQuery{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if got := d.take(); !slices.Equal(got, []string{"a"}) {
		t.Errorf("servers asked = %q, want only a", got)
	}
	// The listener stopped the request, so the server did not fail.
	if got := catalogServers.order(); got[0] != "a" {
		t.Errorf("order = %q, want a first", got)
	}
}

func TestDirectoryServerNames(t *testing.T) {
	hosts := newServerList().order()
	if len(hosts) < 2 || hosts[len(hosts)-1] != "all.api.radio-browser.info" {
		t.Fatalf("servers = %q, want the name of all servers last", hosts)
	}
	for _, host := range hosts {
		u, err := url.Parse("https://" + host + "/json")
		if err != nil || u.Host != host || !strings.HasSuffix(host, ".api.radio-browser.info") {
			t.Errorf("server name %q is not a Radio Browser host", host)
		}
	}
}
