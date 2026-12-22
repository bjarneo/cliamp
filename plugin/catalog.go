package plugin

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/resolve"
)

// The guest gets catalog entries. The player selects and runs the downloader.
func (p *guest) catalog(ctx context.Context, op string, params json.RawMessage) (any, error) {
	var in struct {
		URL          string
		Start, Count int
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, err
	}
	switch op {
	case "playlists":
		if p.ID != "ytmusic" {
			return nil, errUnavailable
		}
		return resolve.FetchUserPlaylistsContext(ctx, p.config["cookies_from"])
	case "batch":
		if in.Start < 0 || in.Count < 0 || in.Count > 500 {
			return nil, errors.New("invalid catalog range")
		}
		u, err := url.Parse(in.URL)
		if !playlist.IsYTSearch(in.URL) && (err != nil || u.Scheme != "https" || !playlist.IsYTDL(in.URL)) {
			return nil, errors.New("expected a supported media URL or search")
		}
		if in.Count == 0 {
			in.Count = 500
		}
		tracks, n, err := resolve.ResolveYTDLBatchPageContext(ctx, in.URL, in.Start, in.Count, "")
		return args{"tracks": tracks, "entries": n}, err
	default:
		return nil, errUnavailable
	}
}

// authorize owns one ephemeral loopback callback. The guest exchanges the code
// with its own service. Neither the code nor the redirect enters the event bus.
func authorize(ctx context.Context, params json.RawMessage, open func(string) error) (any, error) {
	var in struct{ URL, Parameter string }
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, err
	}
	u, err := url.Parse(in.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return nil, errors.New("invalid authorization endpoint")
	}
	if in.Parameter == "" {
		in.Parameter = "redirect_uri"
	}
	if in.Parameter != "redirect_uri" && in.Parameter != "redirect_url" {
		return nil, errors.New("invalid redirect parameter")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer listener.Close()
	state := rand.Text()
	host := listener.Addr().String()
	if in.Parameter == "redirect_url" {
		host = strings.Replace(host, "127.0.0.1", "localhost", 1)
	}
	redirect := "http://" + host + "/" + state
	query := u.Query()
	query.Set("state", state)
	query.Set(in.Parameter, redirect)
	u.RawQuery = query.Encode()
	result := make(chan url.Values, 1)
	server := &http.Server{ReadHeaderTimeout: 3 * time.Second, MaxHeaderBytes: 8192, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.Host != host || r.URL.Path != "/"+state || (q.Get("state") != state && !(in.Parameter == "redirect_url" && q.Get("state") == "")) {
			http.NotFound(w, r)
			return
		}
		if q.Get("code") == "" && q.Get("error") == "" {
			http.Error(w, "Missing authorization code", http.StatusBadRequest)
			return
		}
		values := url.Values{"code": {q.Get("code")}, "redirect_uri": {redirect}, "error": {q.Get("error")}}
		// The result closes the server, so send the complete page first.
		const page = "Return to cliamp.\n"
		w.Header().Set("Content-Length", strconv.Itoa(len(page)))
		_, _ = io.WriteString(w, page)
		_ = http.NewResponseController(w).Flush()
		select {
		case result <- values:
		default:
		}
	})}
	defer server.Close()
	stopped := make(chan error, 1)
	go func() { stopped <- server.Serve(listener) }()
	if err := open(u.String()); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case err := <-stopped:
		return nil, err
	case v := <-result:
		if v.Get("error") != "" {
			return nil, errors.New("authorization declined")
		}
		return v, nil
	}
}
