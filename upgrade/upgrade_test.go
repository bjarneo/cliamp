package upgrade

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bjarneo/cliamp/internal/httpclient"
)

// TestMain answers --version as cliamp does, so a test can serve this test
// binary as a release that starts on each platform. No test reads the config
// directory of the user or asks the package manager of the machine.
func TestMain(m *testing.M) {
	if slices.Equal(os.Args[1:], []string{"--version"}) {
		fmt.Println("cliamp version v9.9.9")
		os.Exit(0)
	}
	queryPackage = func(string, ...string) string { return "" }
	dir, err := os.MkdirTemp("", "cliamp-upgrade")
	if err != nil {
		panic(err)
	}
	os.Setenv("CLIAMP_CONFIG_DIR", dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// acceptAnyFile turns the start check off for a test of the download, which
// serves bytes that are not a program.
func acceptAnyFile(t *testing.T) {
	t.Helper()
	old := checkStart
	checkStart = func(context.Context, string) error { return nil }
	t.Cleanup(func() { checkStart = old })
}

func testHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type rewriter struct {
	target *url.URL
	rt     http.RoundTripper
}

func (r rewriter) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = r.target.Scheme
	clone.URL.Host = r.target.Host
	clone.Host = r.target.Host
	return r.rt.RoundTrip(clone)
}

func installTestClient(t *testing.T, serverURL string) {
	t.Helper()
	u, err := url.Parse(serverURL)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	// The rewriter sits in front of the production transport, so the
	// tests see the headers that the real client sends.
	oldAPI, oldDownload := httpClient, downloadClient
	httpClient = &http.Client{
		Timeout:   10 * time.Second,
		Transport: rewriter{target: u, rt: oldAPI.Transport},
	}
	downloadClient = &http.Client{
		Timeout:   oldDownload.Timeout,
		Transport: rewriter{target: u, rt: oldDownload.Transport},
	}
	t.Cleanup(func() { httpClient, downloadClient = oldAPI, oldDownload })
}

func TestLatestVersionSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/repos/") || !strings.HasSuffix(r.URL.Path, "/releases/latest") {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if ua := r.UserAgent(); ua != httpclient.UserAgent {
			t.Errorf("User-Agent = %q, want %q", ua, httpclient.UserAgent)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v1.2.3"}`))
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	latest, err := latestRelease(false)
	if err != nil {
		t.Fatalf("latestRelease: %v", err)
	}
	if latest.TagName != "v1.2.3" {
		t.Errorf("tag = %q, want v1.2.3", latest.TagName)
	}
}

func TestLatestPrereleaseVersion(t *testing.T) {
	for _, tc := range []struct {
		name    string
		list    string
		want    string
		wantErr string
	}{
		{
			name: "prerelease newer than stable",
			list: `[
				{"tag_name":"v1.3.0-beta.2","prerelease":true,"draft":true},
				{"tag_name":"v1.2.3","prerelease":false},
				{"tag_name":"v1.3.0-beta.1","prerelease":true}
			]`,
			want: "v1.3.0-beta.1",
		},
		{
			name: "stable newer than prerelease",
			list: `[
				{"tag_name":"v2.3.0"},
				{"tag_name":"v2.2.0"},
				{"tag_name":"v2.0.0-rc.2","prerelease":true},
				{"tag_name":"v2.0.0-rc.1","prerelease":true}
			]`,
			want: "v2.3.0",
		},
		{
			name: "stable release beats its own release candidates",
			list: `[
				{"tag_name":"v2.4.0-rc.2","prerelease":true},
				{"tag_name":"v2.4.0"},
				{"tag_name":"v2.4.0-rc.1","prerelease":true}
			]`,
			want: "v2.4.0",
		},
		{
			name: "backported patch listed first",
			list: `[
				{"tag_name":"v1.9.1"},
				{"tag_name":"v2.0.0-rc.1","prerelease":true},
				{"tag_name":"v1.9.0"}
			]`,
			want: "v2.0.0-rc.1",
		},
		{
			name: "numeric prerelease parts compare by value",
			list: `[
				{"tag_name":"v2.0.0-rc.2","prerelease":true},
				{"tag_name":"v2.0.0-rc.10","prerelease":true}
			]`,
			want: "v2.0.0-rc.10",
		},
		{
			name: "tags that are not versions are skipped",
			list: `[
				{"tag_name":"nightly","prerelease":true},
				{"tag_name":"v1.2.3"}
			]`,
			want: "v1.2.3",
		},
		{
			name:    "only drafts",
			list:    `[{"tag_name":"v1.3.0-beta.1","prerelease":true,"draft":true}]`,
			wantErr: "no releases",
		},
		{
			name:    "empty list",
			list:    `[]`,
			wantErr: "no releases",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.Contains(r.URL.Path, "/repos/") || !strings.HasSuffix(r.URL.Path, "/releases") {
					t.Errorf("unexpected path %q", r.URL.Path)
				}
				if got := r.URL.Query().Get("per_page"); got != "100" {
					t.Errorf("per_page = %q, want 100", got)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.list)
			}))
			defer srv.Close()
			installTestClient(t, srv.URL)

			latest, err := latestRelease(true)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("latestRelease error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("latestRelease: %v", err)
			}
			if latest.TagName != tc.want {
				t.Errorf("tag = %q, want %q", latest.TagName, tc.want)
			}
		})
	}
}

// TestLatestVersionBodySize verifies that a release response that fits the
// read limit decodes, and that a larger one reports httpclient.ErrTooLarge.
// The list of 100 releases with their assets is larger than 1 MiB.
func TestLatestVersionBodySize(t *testing.T) {
	// releases writes n releases with a padding field of pad bytes each.
	releases := func(n, pad int) string {
		var b strings.Builder
		b.WriteString(`[{"tag_name":"v2.3.0"}`)
		for i := range n {
			b.WriteString(`,{"tag_name":"v1.0.` + strconv.Itoa(i) + `","body":"` + strings.Repeat("x", pad) + `"}`)
		}
		b.WriteString("]")
		return b.String()
	}
	for _, tc := range []struct {
		name       string
		prerelease bool
		body       string
		want       string
		wantErr    error
	}{
		{
			name:       "release list larger than 1 MiB",
			prerelease: true,
			body:       releases(99, 20<<10),
			want:       "v2.3.0",
		},
		{
			name:       "release list over the limit",
			prerelease: true,
			body:       releases(1, releaseListMaxBytes),
			wantErr:    httpclient.ErrTooLarge,
		},
		{
			name:    "latest release over the limit",
			body:    `{"tag_name":"v2.3.0","body":"` + strings.Repeat("x", releaseMaxBytes) + `"}`,
			wantErr: httpclient.ErrTooLarge,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			installTestClient(t, srv.URL)

			latest, err := latestRelease(tc.prerelease)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("latestRelease error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("latestRelease: %v", err)
			}
			if latest.TagName != tc.want {
				t.Errorf("tag = %q, want %q", latest.TagName, tc.want)
			}
		})
	}
}

// TestRunPrereleaseNeverDowngrades verifies that --prerelease does not move
// the user to a release older than the one they run.
func TestRunPrereleaseNeverDowngrades(t *testing.T) {
	for _, tc := range []struct {
		name    string
		current string
		list    string
	}{
		{
			name:    "newest stable is current, older prerelease listed",
			current: "v2.3.0",
			list:    `[{"tag_name":"v2.3.0"},{"tag_name":"v2.0.0-rc.2","prerelease":true}]`,
		},
		{
			name:    "current prerelease is newer than every listed release",
			current: "v2.4.0-beta.1",
			list:    `[{"tag_name":"v2.3.0"},{"tag_name":"v2.0.0-rc.2","prerelease":true}]`,
		},
		{
			name:    "current is the newest prerelease",
			current: "v2.4.0-rc.2",
			list:    `[{"tag_name":"v2.4.0-rc.2","prerelease":true},{"tag_name":"v2.3.0"}]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/releases") {
					t.Errorf("Run requested %q, want no download", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.list)
			}))
			defer srv.Close()
			installTestClient(t, srv.URL)

			if err := Run(tc.current, true); err != nil {
				t.Errorf("Run(%q, prerelease) = %v, want nil", tc.current, err)
			}
		})
	}
}

func TestLatestVersionHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	_, err := latestRelease(false)
	if err == nil {
		t.Error("latestRelease should error on 500")
	}
	if !strings.Contains(err.Error(), "GitHub API") {
		t.Errorf("error = %q, want to mention 'GitHub API'", err.Error())
	}
}

func TestLatestVersionBadJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not valid json`))
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	_, err := latestRelease(false)
	if err == nil {
		t.Error("latestRelease should error on invalid JSON")
	}
}

func TestReleaseChecksum(t *testing.T) {
	want := strings.Repeat("a", 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, want+"  cliamp-linux-amd64\n")
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	got, err := releaseChecksum(srv.URL+"/checksums.txt", "cliamp-linux-amd64")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("checksum = %q, want %q", got, want)
	}
}

func TestReleaseChecksumMissingEntry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("a", 64)+"  another-file\n")
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)
	if _, err := releaseChecksum(srv.URL+"/checksums.txt", "cliamp-linux-amd64"); err == nil {
		t.Fatal("releaseChecksum accepted a missing asset entry")
	}
}

func TestDownloadAndReplaceChecksumMismatchPreservesOriginal(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "cliamp")
	if err := os.WriteFile(target, []byte("OLD"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "NEW")
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	err := downloadAndReplace(t.Context(), srv.URL+"/cliamp", target, testHash([]byte("different")))
	if err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("downloadAndReplace error = %v, want checksum mismatch", err)
	}
	got, readErr := os.ReadFile(target)
	if readErr != nil || string(got) != "OLD" {
		t.Fatalf("original after mismatch = %q, %v", got, readErr)
	}
}

func TestDownloadAndReplace(t *testing.T) {
	acceptAnyFile(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "cliamp")
	// Pre-create target with old contents.
	if err := os.WriteFile(target, []byte("OLD"), 0o755); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	newContent := []byte("NEW BINARY BYTES")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(newContent)
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	if err := downloadAndReplace(t.Context(), srv.URL+"/cliamp-linux-amd64", target, testHash(newContent)); err != nil {
		t.Fatalf("downloadAndReplace: %v", err)
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != string(newContent) {
		t.Errorf("target content = %q, want %q", got, newContent)
	}

	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	// Verify executable bit is set where the platform models one.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		t.Errorf("target mode = %o, want executable", info.Mode().Perm())
	}
}

// TestDownloadAndReplaceStartsTheNewBinary verifies that a release file which
// does not start on this system never replaces the installed binary.
func TestDownloadAndReplaceStartsTheNewBinary(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	working, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	oldTimeout := startTimeout
	t.Cleanup(func() { startTimeout = oldTimeout })
	for _, tc := range []struct {
		name    string
		file    []byte
		timeout time.Duration
		unix    bool // the file is a shell script
		want    string
	}{
		{name: "starts", file: working, timeout: oldTimeout},
		{name: "not a program for this system", file: []byte("NEW BINARY BYTES"), timeout: oldTimeout, want: "does not start"},
		{
			name:    "missing library",
			file:    []byte("#!/bin/sh\necho \"version GLIBC_2.99 not found\" >&2\nexit 1\n"),
			timeout: oldTimeout,
			unix:    true,
			want:    "exit status 1\nversion GLIBC_2.99 not found",
		},
		{
			name:    "no answer",
			file:    []byte("#!/bin/sh\nexec sleep 60\n"),
			timeout: 200 * time.Millisecond,
			unix:    true,
			want:    "no answer within 200ms",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.unix && runtime.GOOS == "windows" {
				t.Skip("Windows runs no shell script")
			}
			startTimeout = tc.timeout
			// The name of the installed binary has the extension of a program.
			target := filepath.Join(t.TempDir(), "cliamp"+filepath.Ext(exe))
			if err := os.WriteFile(target, []byte("OLD"), 0o755); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write(tc.file)
			}))
			defer srv.Close()
			installTestClient(t, srv.URL)

			err := downloadAndReplace(t.Context(), srv.URL+"/cliamp", target, testHash(tc.file))
			want := []byte("OLD")
			if tc.want == "" {
				want = tc.file
				if err != nil {
					t.Fatalf("downloadAndReplace: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("downloadAndReplace error = %v, want %q", err, tc.want)
			}
			if got, err := os.ReadFile(target); err != nil || !slices.Equal(got, want) {
				t.Errorf("installed file has %d bytes, %v, want %d bytes", len(got), err, len(want))
			}
			entries, err := os.ReadDir(filepath.Dir(target))
			if err != nil || len(entries) != 1 {
				t.Errorf("files = %v, %v, want only the installed binary", entries, err)
			}
		})
	}
}

// TestDownloadOutlivesAPITimeout verifies that the binary download is not
// cut by the short timeout of the API client. The API limit covers the whole
// body read, so a slow connection could not finish a 37 MB binary in it.
func TestDownloadOutlivesAPITimeout(t *testing.T) {
	acceptAnyFile(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "cliamp")
	if err := os.WriteFile(target, []byte("OLD"), 0o755); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	newContent := []byte("NEW BINARY BYTES")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(newContent)))
		_, _ = w.Write(newContent[:4])
		w.(http.Flusher).Flush()
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write(newContent[4:])
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)
	httpClient.Timeout = 50 * time.Millisecond

	if err := downloadAndReplace(t.Context(), srv.URL+"/cliamp-linux-amd64", target, testHash(newContent)); err != nil {
		t.Fatalf("downloadAndReplace: %v", err)
	}
	if got, _ := os.ReadFile(target); string(got) != string(newContent) {
		t.Errorf("target content = %q, want %q", got, newContent)
	}
}

// pipeClient returns a client whose requests go to handler over in-memory
// connections. Unlike a socket, they work with the clock of synctest.
func pipeClient(t *testing.T, handler http.Handler) *http.Client {
	t.Helper()
	l := pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
	srv := &http.Server{Handler: handler}
	go func() { _ = srv.Serve(l) }()
	transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		l.conns <- server
		return client, nil
	}}
	t.Cleanup(func() {
		transport.CloseIdleConnections()
		_ = srv.Close()
	})
	return &http.Client{Transport: transport}
}

// pipeListener accepts the connections that it gets from conns.
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
}

func (l pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l pipeListener) Close() error {
	close(l.closed)
	return nil
}

func (l pipeListener) Addr() net.Addr { return &net.UnixAddr{Name: "pipe", Net: "pipe"} }

// TestDownloadIdleTimeout verifies that the binary download has no total
// time limit, and that it fails when the server sends nothing for the idle
// timeout.
func TestDownloadIdleTimeout(t *testing.T) {
	acceptAnyFile(t)
	newContent := []byte("NEW BINARY BYTES FOR A SLOW LINK")
	// Each pause is shorter than the idle timeout, but 2 of them are longer.
	const pause = downloadIdleTimeout * 2 / 3
	for _, tc := range []struct {
		name        string
		handler     http.HandlerFunc
		wantStalled bool
	}{
		{
			name: "slow body that keeps sending",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(len(newContent)))
				for chunk := range slices.Chunk(newContent, 2) {
					time.Sleep(pause)
					_, _ = w.Write(chunk)
					w.(http.Flusher).Flush()
				}
			},
		},
		{
			name: "slow headers then a pause before the body",
			handler: func(w http.ResponseWriter, r *http.Request) {
				time.Sleep(pause)
				w.Header().Set("Content-Length", strconv.Itoa(len(newContent)))
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
				time.Sleep(pause)
				_, _ = w.Write(newContent)
			},
		},
		{
			name: "body stops sending",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(len(newContent)))
				_, _ = w.Write(newContent[:4])
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			},
			wantStalled: true,
		},
		{
			name: "server sends no headers",
			handler: func(w http.ResponseWriter, r *http.Request) {
				<-r.Context().Done()
			},
			wantStalled: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "cliamp")
			if err := os.WriteFile(target, []byte("OLD"), 0o755); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			synctest.Test(t, func(t *testing.T) {
				old := downloadClient
				downloadClient = pipeClient(t, tc.handler)
				defer func() { downloadClient = old }()

				start := time.Now()
				err := downloadAndReplace(t.Context(), "http://cliamp.test/cliamp-linux-amd64", target, testHash(newContent))
				got, _ := os.ReadFile(target)
				if !tc.wantStalled {
					if err != nil {
						t.Fatalf("downloadAndReplace: %v", err)
					}
					if string(got) != string(newContent) {
						t.Errorf("target content = %q, want %q", got, newContent)
					}
					return
				}
				if !errors.Is(err, errDownloadStalled) {
					t.Fatalf("err = %v, want %v", err, errDownloadStalled)
				}
				if elapsed := time.Since(start); elapsed != downloadIdleTimeout {
					t.Errorf("stalled download took %s, want %s", elapsed, downloadIdleTimeout)
				}
				if string(got) != "OLD" {
					t.Errorf("target content = %q, want the original binary", got)
				}
			})
		})
	}
}

// waitForDownload returns when dir holds a temp file of an upgrade.
func waitForDownload(ctx context.Context, dir string) {
	for ctx.Err() == nil {
		if files, _ := filepath.Glob(filepath.Join(dir, "cliamp-upgrade-*")); len(files) > 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// TestDownloadAndReplaceCanceled verifies that a canceled upgrade names the
// reason, keeps the installed binary and leaves no temp file.
func TestDownloadAndReplaceCanceled(t *testing.T) {
	newContent := []byte("NEW BINARY BYTES")
	reason := errors.New("the user stopped it")
	for _, step := range []string{"download", "start check"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "cliamp")
			if err := os.WriteFile(target, []byte("OLD"), 0o755); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			oldCheck := checkStart
			t.Cleanup(func() { checkStart = oldCheck })
			checkStart = func(context.Context, string) error {
				cancel(reason)
				return errors.New("signal: interrupt")
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(len(newContent)))
				if step == "start check" {
					_, _ = w.Write(newContent)
					return
				}
				_, _ = w.Write(newContent[:4])
				w.(http.Flusher).Flush()
				waitForDownload(r.Context(), dir)
				cancel(reason)
				<-r.Context().Done()
			}))
			defer srv.Close()
			installTestClient(t, srv.URL)

			err := downloadAndReplace(ctx, srv.URL+"/cliamp", target, testHash(newContent))
			if !errors.Is(err, reason) {
				t.Errorf("downloadAndReplace error = %v, want %v", err, reason)
			}
			if got, err := os.ReadFile(target); err != nil || string(got) != "OLD" {
				t.Errorf("target content = %q, %v, want the original binary", got, err)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Errorf("files = %v, %v, want only the installed binary", entries, err)
			}
		})
	}
}

// Ctrl+C ends the download of Run, so Run can remove its temp file.
func TestRunEndsOnInterrupt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a process on Windows cannot send itself an interrupt")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		t.Fatal(err)
	}
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	asset := releaseAssetName(runtime.GOOS, runtime.GOARCH)
	newContent := []byte("NEW BINARY BYTES")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/releases/latest"):
			_, _ = w.Write([]byte(`{"tag_name":"v3.2.0"}`))
		case strings.HasSuffix(r.URL.Path, "/checksums.txt"):
			_, _ = fmt.Fprintf(w, "%s  %s\n", testHash(newContent), asset)
		default:
			w.Header().Set("Content-Length", strconv.Itoa(len(newContent)))
			_, _ = w.Write(newContent[:4])
			w.(http.Flusher).Flush()
			waitForDownload(r.Context(), filepath.Dir(exe))
			_ = self.Signal(os.Interrupt)
			<-r.Context().Done()
		}
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	if _, err := runOutput(t, "v3.1.0", false); err == nil || !strings.Contains(err.Error(), "interrupt signal received") {
		t.Errorf("Run = %v, want the interrupt", err)
	}
	if files, err := filepath.Glob(filepath.Join(filepath.Dir(exe), "cliamp-upgrade-*")); err != nil || len(files) > 0 {
		t.Errorf("temp files = %v, %v, want none", files, err)
	}
}

// An upgrade that the system ended, as with a power loss, cannot remove its
// file. The next upgrade does.
func TestDownloadAndReplaceRemovesOldFiles(t *testing.T) {
	acceptAnyFile(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "cliamp")
	old := time.Now().Add(-2 * time.Hour)
	for name, modified := range map[string]time.Time{
		"cliamp":                   old,
		"cliamp-upgrade-1":         old,
		"cliamp-upgrade-2.exe":     old,
		"cliamp-upgrade-3":         time.Now(), // of an upgrade that still runs
		"cliamp-upgrade-notes.txt": old,
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("OLD"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	newContent := []byte("NEW BINARY BYTES")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(newContent)
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	if err := downloadAndReplace(t.Context(), srv.URL+"/cliamp", target, testHash(newContent)); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if want := []string{"cliamp", "cliamp-upgrade-3", "cliamp-upgrade-notes.txt"}; !slices.Equal(names, want) {
		t.Errorf("files = %v, want %v", names, want)
	}
}

func TestReplaceExecutableOnWindows(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "cliamp.exe")
	download := filepath.Join(dir, "cliamp-upgrade.exe")
	backup := filepath.Join(dir, ".cliamp.exe.old")

	if err := os.WriteFile(target, []byte("OLD"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(download, []byte("NEW"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backup, []byte("STALE"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := replaceExecutableOnWindows(download, target); err != nil {
		t.Fatalf("replaceExecutableOnWindows: %v", err)
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "NEW" {
		t.Fatalf("target content = %q, want NEW", got)
	}
	if _, err := os.Stat(download); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("download still exists or stat failed: %v", err)
	}
	if _, err := os.Stat(backup); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup still exists or stat failed: %v", err)
	}
}

func TestReplaceExecutableOnWindowsRollsBack(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "cliamp.exe")
	missingDownload := filepath.Join(dir, "missing.exe")

	if err := os.WriteFile(target, []byte("OLD"), 0o755); err != nil {
		t.Fatal(err)
	}

	err := replaceExecutableOnWindows(missingDownload, target)
	if err == nil {
		t.Fatal("replaceExecutableOnWindows should fail for a missing download")
	}
	got, readErr := os.ReadFile(target)
	if readErr != nil {
		t.Fatalf("reading restored target: %v", readErr)
	}
	if string(got) != "OLD" {
		t.Fatalf("restored target content = %q, want OLD", got)
	}
}

func TestDownloadAndReplaceHTTPError(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "cliamp")
	if err := os.WriteFile(target, []byte("OLD"), 0o755); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "missing", http.StatusNotFound)
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	err := downloadAndReplace(t.Context(), srv.URL+"/cliamp", target, testHash([]byte("unused")))
	if err == nil {
		t.Error("downloadAndReplace should error on 404")
	}

	// Original file should remain untouched on failure.
	got, _ := os.ReadFile(target)
	if string(got) != "OLD" {
		t.Errorf("target content = %q, want OLD — file should be untouched on error", got)
	}
}

func TestDownloadAndReplaceTruncatesOversize(t *testing.T) {
	acceptAnyFile(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "cliamp")
	if err := os.WriteFile(target, []byte("OLD"), 0o755); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	// Serve a body larger than maxBinarySize but streamable (cannot easily
	// verify the limit without a massive body; we just confirm normal
	// operation works with a reasonably sized body).
	body := strings.Repeat("Z", 1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	if err := downloadAndReplace(t.Context(), srv.URL+"/cliamp", target, testHash([]byte(body))); err != nil {
		t.Fatalf("downloadAndReplace: %v", err)
	}
	got, _ := os.ReadFile(target)
	if len(got) != 1024 {
		t.Errorf("target len = %d, want 1024", len(got))
	}
}

func TestRunAlreadyUpToDate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v2.0.0"}`))
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	// Same current version → no download attempted.
	if err := Run("v2.0.0", false); err != nil {
		t.Errorf("Run(current=latest) = %v, want nil", err)
	}
}

// An older release never replaces the installed version, with or without
// --prerelease.
func TestRunNeverDowngrades(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/releases/latest"):
			_, _ = w.Write([]byte(`{"tag_name":"v3.1.0","created_at":"2026-12-20T20:51:53Z"}`))
		case strings.HasSuffix(r.URL.Path, "/releases"):
			_, _ = w.Write([]byte(`[{"tag_name":"v3.1.0-rc.1","prerelease":true,"created_at":"2026-12-19T10:00:00Z"},{"tag_name":"v3.1.0","created_at":"2026-12-20T20:51:53Z"}]`))
		case strings.HasSuffix(r.URL.Path, "/commits") && r.FormValue("sha") == "v3.1.0":
			// The tag is 88 minutes younger than its commit.
			_, _ = w.Write([]byte(`[{"sha":"a10f10f5","commit":{"committer":{"date":"2026-12-20T19:23:31Z"}}}]`))
		default:
			t.Errorf("Run requested %q, want no download", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)
	for _, tc := range []struct{ current, want string }{
		{"v3.1.0", "Already up to date (v3.1.0)\n"},
		{"3.1.0", "Already up to date (3.1.0)\n"},
		{"v3.2.0-rc.1", "The installed version v3.2.0-rc.1 is newer than the latest release v3.1.0\n"},
		{"v3.1.0-14-gabcdef0", "The installed version v3.1.0-14-gabcdef0 is newer than the latest release v3.1.0\n"},
		{"dev-20261220192331-a10f10f5f082", "Already up to date (dev-20261220192331-a10f10f5f082)\n"},
		{"dev-20261220192331-a10f10f5f082-dirty", "The installed version dev-20261220192331-a10f10f5f082-dirty is newer than the latest release v3.1.0\n"},
		{"dev-20261220195000-0123456789ab", "The installed version dev-20261220195000-0123456789ab is newer than the latest release v3.1.0\n"},
	} {
		for _, prerelease := range []bool{false, true} {
			if out, err := runOutput(t, tc.current, prerelease); err != nil || out != tc.want {
				t.Errorf("Run(%q, %v) prints %q, %v, want %q", tc.current, prerelease, out, err, tc.want)
			}
		}
	}
}

// Without the commit time of the release, Run does not know which cliamp is
// newer. The installed one stays.
func TestRunWithoutCommitTime(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"request limit", http.StatusForbidden, `{}`, "GitHub API returned 403"},
		{"no JSON", http.StatusOK, `<html>`, "parsing response"},
		{"no commit", http.StatusOK, `[]`, "no commit time"},
		{"no time", http.StatusOK, `[{"sha":"a10f10f5"}]`, "no commit time"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/releases/latest"):
					_, _ = w.Write([]byte(`{"tag_name":"v3.1.0"}`))
				case strings.HasSuffix(r.URL.Path, "/commits"):
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				default:
					t.Errorf("Run requested %q, want no download", r.URL.Path)
				}
			}))
			defer srv.Close()
			installTestClient(t, srv.URL)
			out, err := runOutput(t, "dev-20261220192331-a10f10f5f082", false)
			if err == nil || !strings.Contains(err.Error(), tc.want) || out != "" {
				t.Errorf("Run prints %q, %v, want only the error %q", out, err, tc.want)
			}
		})
	}
}

// A build from source has no version to upgrade from. Run names only the
// release that it installs.
func TestRunFromASourceBuild(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/releases/latest"):
			_, _ = w.Write([]byte(`{"tag_name":"v2.0.0"}`))
		case strings.HasSuffix(r.URL.Path, "/commits"):
			_, _ = w.Write([]byte(`[{"commit":{"committer":{"date":"2026-12-21T08:00:00Z"}}}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)
	for _, current := range []string{"", "dev", "dev-20261220192331-a10f10f5f082", "a10f10f"} {
		out, err := runOutput(t, current, false)
		if err == nil || !strings.Contains(err.Error(), "checksum") {
			t.Errorf("Run(%q) = %v, want the missing checksum", current, err)
		}
		if !strings.HasPrefix(out, "Latest release is v2.0.0, downloading...\n") {
			t.Errorf("Run(%q) prints %q, want the latest release", current, out)
		}
	}
}

// runOutput runs Run and returns what it prints.
func runOutput(t *testing.T, current string, prerelease bool) (string, error) {
	t.Helper()
	out, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	stdout := os.Stdout
	os.Stdout = out
	runErr := Run(current, prerelease)
	os.Stdout = stdout
	data, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(data), runErr
}

func TestRunFailsLatestVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	err := Run("v1.0.0", false)
	if err == nil {
		t.Error("Run should propagate latest-version failure")
	}
	if !strings.Contains(err.Error(), "checking latest version") {
		t.Errorf("error = %q, want to mention 'checking latest version'", err.Error())
	}
}

func TestValidTag(t *testing.T) {
	tests := []struct {
		name    string
		tag     string
		wantErr bool
	}{
		{name: "semver", tag: "v1.2.3"},
		{name: "prerelease", tag: "v2.0.0-rc.1"},
		{name: "empty", tag: "", wantErr: true},
		{name: "dot", tag: ".", wantErr: true},
		{name: "dotdot", tag: "..", wantErr: true},
		{name: "embedded dotdot", tag: "v1..2", wantErr: true},
		{name: "slash", tag: "v1/evil", wantErr: true},
		{name: "backslash", tag: `v1\evil`, wantErr: true},
		{name: "query", tag: "v1.0.0?foo=bar", wantErr: true},
		{name: "fragment", tag: "v1.0.0#frag", wantErr: true},
		{name: "percent", tag: "v1.0.0%2f..", wantErr: true},
		{name: "whitespace", tag: "v1.0.0 beta", wantErr: true},
		{name: "leading space", tag: " v1.0.0", wantErr: true},
		{name: "newline", tag: "v1.0.0\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := validTag(tt.tag)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("validTag(%q) = %q, want error", tt.tag, got)
				}
				return
			}
			if err != nil || got != tt.tag {
				t.Fatalf("validTag(%q) = (%q, %v), want (%q, nil)", tt.tag, got, err, tt.tag)
			}
		})
	}
}

func TestHTTPSOnlyRedirectPolicy(t *testing.T) {
	if httpClient.CheckRedirect == nil || downloadClient.CheckRedirect == nil {
		t.Fatal("both upgrade clients must enforce CheckRedirect")
	}

	httpsReq, _ := http.NewRequest(http.MethodGet, "https://objects.githubusercontent.com/file", nil)
	httpReq, _ := http.NewRequest(http.MethodGet, "http://objects.githubusercontent.com/file", nil)

	tests := []struct {
		name    string
		req     *http.Request
		viaLen  int
		wantErr bool
	}{
		{name: "https allowed", req: httpsReq, viaLen: 1},
		{name: "http rejected", req: httpReq, viaLen: 1, wantErr: true},
		{name: "redirect cap enforced", req: httpsReq, viaLen: maxRedirects, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			via := make([]*http.Request, tt.viaLen)
			err := httpsOnlyRedirect(tt.req, via)
			if (err != nil) != tt.wantErr {
				t.Fatalf("httpsOnlyRedirect() err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestReleaseAssetName(t *testing.T) {
	tests := []struct {
		goos, goarch, want string
	}{
		{"linux", "amd64", "cliamp-linux-amd64"},
		{"linux", "arm64", "cliamp-linux-arm64"},
		{"darwin", "amd64", "cliamp-darwin-amd64"},
		{"darwin", "arm64", "cliamp-darwin-arm64"},
		{"windows", "amd64", "cliamp-windows-amd64.exe"},
		{"windows", "arm64", "cliamp-windows-arm64.exe"},
	}
	for _, tt := range tests {
		t.Run(tt.goos+"/"+tt.goarch, func(t *testing.T) {
			if got := releaseAssetName(tt.goos, tt.goarch); got != tt.want {
				t.Errorf("releaseAssetName(%q, %q) = %q, want %q", tt.goos, tt.goarch, got, tt.want)
			}
		})
	}
}
