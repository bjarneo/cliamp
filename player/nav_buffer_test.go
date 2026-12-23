package player

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"

	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/playlist"
)

// newNavBuffer is newNavBufferWith with the client that most requests use.
func newNavBuffer(rawURL string) (*navBuffer, int64, error) {
	return newNavBufferWith(context.Background(), httpClient, rawURL)
}

// startNavRead reads n bytes from r in a goroutine. started closes before the
// read begins, and result receives the bytes and the error.
func startNavRead(r io.Reader, n int) (<-chan struct{}, <-chan navReadResult) {
	started := make(chan struct{})
	result := make(chan navReadResult, 1)
	go func() {
		close(started)
		buf := make([]byte, n)
		got, err := io.ReadFull(r, buf)
		result <- navReadResult{data: string(buf[:got]), err: err}
	}()
	return started, result
}

type navReadResult struct {
	data string
	err  error
}

// assertNavReadBlocked fails when the read returns before the test lets it.
func assertNavReadBlocked(t *testing.T, result <-chan navReadResult) {
	t.Helper()
	select {
	case r := <-result:
		t.Fatalf("read returned before its data arrived: (%q, %v)", r.data, r.err)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestNavBufferProgressiveRead(t *testing.T) {
	firstSent := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseDownload := func() { releaseOnce.Do(func() { close(release) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.UserAgent(); got != httpclient.UserAgent {
			t.Errorf("User-Agent = %q, want %q", got, httpclient.UserAgent)
		}
		w.Header().Set("Content-Length", "10")
		_, _ = io.WriteString(w, "abcd")
		w.(http.Flusher).Flush()
		close(firstSent)
		<-release
		_, _ = io.WriteString(w, "efghij")
	}))
	t.Cleanup(server.Close)

	b, total, err := newNavBuffer(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	t.Cleanup(releaseDownload)
	path := b.path

	if total != 10 {
		t.Fatalf("newNavBuffer() total = %d, want 10", total)
	}
	<-firstSent

	reader := b.newReader()
	first := make([]byte, 4)
	if _, err := io.ReadFull(reader, first); err != nil {
		t.Fatalf("read first chunk: %v", err)
	}
	if got := string(first); got != "abcd" {
		t.Fatalf("first chunk = %q, want %q", got, "abcd")
	}

	started, result := startNavRead(reader, 6)
	<-started
	assertNavReadBlocked(t, result)

	releaseDownload()
	select {
	case r := <-result:
		if r.err != nil {
			t.Fatalf("read after the download continued: %v", r.err)
		}
		if r.data != "efghij" {
			t.Fatalf("read after the download continued = %q, want %q", r.data, "efghij")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("read did not unblock after requested data arrived")
	}

	// A seek starts a new reader, which replays the buffer from byte 0.
	replay := make([]byte, 2)
	if _, err := io.ReadFull(b.newReader(), replay); err != nil {
		t.Fatalf("read from a second reader: %v", err)
	}
	if got := string(replay); got != "ab" {
		t.Fatalf("second reader = %q, want %q", got, "ab")
	}
	if got := b.bytesIn.Load(); got != 10 {
		t.Fatalf("bytesIn = %d, want 10", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat temporary file: %v", err)
	}
	if info.Size() != 10 {
		t.Fatalf("temporary file size = %d, want 10", info.Size())
	}

	if err := b.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary file still exists after Close: %v", err)
	}
}

func TestNavBufferReadsUnknownLengthToEOF(t *testing.T) {
	firstSent := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseDownload := func() { releaseOnce.Do(func() { close(release) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "abc")
		w.(http.Flusher).Flush()
		close(firstSent)
		<-release
		_, _ = io.WriteString(w, "def")
	}))
	t.Cleanup(server.Close)

	b, total, err := newNavBuffer(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	t.Cleanup(releaseDownload)
	if total != -1 {
		t.Fatalf("newNavBuffer() total = %d, want -1", total)
	}
	<-firstSent

	result := make(chan navReadResult, 1)
	go func() {
		data, err := io.ReadAll(b.newReader())
		result <- navReadResult{data: string(data), err: err}
	}()
	assertNavReadBlocked(t, result)

	releaseDownload()
	select {
	case r := <-result:
		if r.err != nil {
			t.Fatalf("ReadAll: %v", r.err)
		}
		if r.data != "abcdef" {
			t.Fatalf("ReadAll = %q, want %q", r.data, "abcdef")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("read did not reach EOF after the download completed")
	}
}

func TestNavBufferCloseCancelsAndUnblocks(t *testing.T) {
	requestStarted := make(chan struct{})
	requestCanceled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(requestStarted)
		<-r.Context().Done()
		close(requestCanceled)
	}))
	t.Cleanup(server.Close)

	b, _, err := newNavBuffer(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	path := b.path
	<-requestStarted

	// 2 readers stand for the old and the replacement ffmpeg of a seek.
	var results []<-chan navReadResult
	for range 2 {
		started, result := startNavRead(b.newReader(), 1)
		<-started
		results = append(results, result)
	}
	for _, result := range results {
		assertNavReadBlocked(t, result)
	}

	const closeCallers = 8
	closeErrs := make(chan error, closeCallers)
	var closeWG sync.WaitGroup
	for range closeCallers {
		closeWG.Add(1)
		go func() {
			defer closeWG.Done()
			closeErrs <- b.Close()
		}()
	}
	closeWG.Wait()
	close(closeErrs)
	for err := range closeErrs {
		if err != nil {
			t.Errorf("Close: %v", err)
		}
	}
	if err := b.Close(); err != nil {
		t.Fatalf("Close after concurrent calls: %v", err)
	}
	for i, result := range results {
		select {
		case r := <-result:
			if !errors.Is(r.err, errNavBufferClosed) {
				t.Fatalf("blocked read %d error = %v, want %v", i, r.err, errNavBufferClosed)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("Close did not unblock read %d", i)
		}
	}
	select {
	case <-requestCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not cancel the HTTP request")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary file still exists after Close: %v", err)
	}
	select {
	case <-b.downloadDone:
	default:
		t.Fatal("Close returned before the download goroutine stopped")
	}
}

func TestNavBufferStalls(t *testing.T) {
	tests := []struct {
		name string
		sent string // bytes the server sends before it stalls
	}{
		{name: "before any data"},
		{name: "after partial data", sent: "ab"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, tt.sent)
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}))
			t.Cleanup(server.Close)

			b, _, err := newNavBuffer(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = b.Close() })
			b.stallTimeout = 25 * time.Millisecond

			got, err := io.ReadAll(b.newReader())
			if !errors.Is(err, errNavBufferReadStalled) {
				t.Fatalf("read error = %v, want %v", err, errNavBufferReadStalled)
			}
			if string(got) != tt.sent {
				t.Fatalf("read before the stall = %q, want %q", got, tt.sent)
			}
		})
	}
}

func TestNavBufferTempfileInitializationErrorCancelsRequest(t *testing.T) {
	missingTempDir := filepath.Join(t.TempDir(), "missing")
	t.Setenv("TMPDIR", missingTempDir)
	t.Setenv("TMP", missingTempDir)
	t.Setenv("TEMP", missingTempDir)

	requestCanceled := make(chan struct{})
	stop := make(chan struct{})
	var stopOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			close(requestCanceled)
		case <-stop:
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { stopOnce.Do(func() { close(stop) }) })

	if b, _, err := newNavBuffer(server.URL); err == nil {
		_ = b.Close()
		t.Fatal("newNavBuffer() error = nil, want tempfile error")
	}
	select {
	case <-requestCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("tempfile initialization error did not cancel the HTTP request")
	}
}

// On Linux, /tmp is often in memory, so a track goes to /var/tmp. TMPDIR wins.
func TestNavBufferDirectory(t *testing.T) {
	dir := t.TempDir()
	want := map[string]string{dir: dir}
	if runtime.GOOS == "linux" {
		if probe, err := os.CreateTemp("/var/tmp", "cliamp-nav-*"); err == nil {
			_, _ = probe.Close(), os.Remove(probe.Name())
			want[""] = "/var/tmp"
		}
	}
	for tmpdir, want := range want {
		t.Setenv("TMPDIR", tmpdir)
		t.Setenv("TMP", tmpdir)
		file, err := createBufferFile()
		if err != nil {
			t.Fatal(err)
		}
		if got := filepath.Dir(file.Name()); got != want {
			t.Errorf("directory with TMPDIR %q = %q, want %q", tmpdir, got, want)
		}
		if err := errors.Join(file.Close(), os.Remove(file.Name())); err != nil {
			t.Error(err)
		}
	}
}

// A crash leaves the file of a download, and the next download deletes it. The
// files of a cliamp that runs stay.
func TestDownloadDeletesLeftoverFiles(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("TMP", dir)
	download := func() string {
		b, err := newNavBufferFor(io.NopCloser(strings.NewReader("")), 0, func() {})
		if err != nil {
			t.Fatal(err)
		}
		close(b.downloadDone)
		t.Cleanup(func() { _ = b.Close() })
		return filepath.Base(b.path)
	}

	files := []struct {
		name, file string
		age        time.Duration
		stays      bool
	}{
		{"after a crash", "cliamp-nav-1", time.Hour, false},
		{"in use", download(), time.Hour, true},
		{"not locked yet", "cliamp-nav-2", 0, true},
		{"of another program", "other-nav-1", time.Hour, true},
	}
	for _, f := range files {
		file, err := os.OpenFile(filepath.Join(dir, f.file), os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_ = file.Close()
		written := time.Now().Add(-f.age)
		if err := os.Chtimes(file.Name(), written, written); err != nil {
			t.Fatal(err)
		}
	}
	download()
	for _, f := range files {
		if _, err := os.Stat(filepath.Join(dir, f.file)); (err == nil) != f.stays {
			t.Errorf("file %s: stays = %v, want %v", f.name, err == nil, f.stays)
		}
	}
}

// fullDiskBuffer downloads body to a disk with no free space.
func fullDiskBuffer(t *testing.T, body []byte) *navBuffer {
	t.Helper()
	full, err := os.OpenFile("/dev/full", os.O_RDWR, 0)
	if err != nil {
		t.Skip(err)
	}
	t.Setenv("TMPDIR", t.TempDir())
	b, err := newNavBufferFor(io.NopCloser(bytes.NewReader(body)), int64(len(body)), func() {})
	if err != nil {
		t.Fatal(err)
	}
	_ = b.file.Close()
	b.file = full
	go b.download(io.NopCloser(bytes.NewReader(body)))
	t.Cleanup(func() { _ = b.Close() })
	return b
}

// A write error names its reason and the directory. ffmpeg then fails because
// its input ends, and that error does not hide the cause.
func TestNavBufferOnAFullDisk(t *testing.T) {
	const want = "no space left on device in /dev"
	b := fullDiskBuffer(t, make([]byte, 100_000))
	_, err := io.ReadAll(b.newReader())
	if full, ok := errors.AsType[*BufferError](err); !ok || full.Dir != "/dev" || err.Error() != want {
		t.Fatalf("read error = %v, want %s", err, want)
	}

	if !ffmpegAvailable() {
		t.Skip("ffmpeg is not installed")
	}
	stream, _, err := decodeNavFFmpeg(fullDiskBuffer(t, fixtureMP3(t)), beep.SampleRate(44100), 16)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	samples := make([][2]float64, 512)
	for ok := true; ok; {
		_, ok = stream.Stream(samples)
	}
	if err := stream.Err(); err == nil || err.Error() != want {
		t.Fatalf("stream error = %v, want %s", err, want)
	}
}

func TestNavBufferSegmentsConcatenatesInOrder(t *testing.T) {
	segments := map[string]string{
		"/init.mp4": "INIT",
		"/seg1.m4s": "AAAA",
		"/seg2.m4s": "BBBBBB",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := segments[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "audio/mp4")
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()

	nb, contentLen, err := newNavBufferSegments(t.Context(), []string{
		server.URL + "/init.mp4",
		server.URL + "/seg1.m4s",
		server.URL + "/seg2.m4s",
	})
	if err != nil {
		t.Fatalf("newNavBufferSegments: %v", err)
	}
	defer nb.Close()

	if contentLen != -1 {
		t.Errorf("contentLength = %d, want -1 (unknown)", contentLen)
	}

	got, err := io.ReadAll(nb.newReader())
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if want := "INITAAAABBBBBB"; string(got) != want {
		t.Errorf("concatenated bytes = %q, want %q", got, want)
	}
}

func TestNavBufferSegmentsSurfacesMidStreamError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/init.mp4" {
			_, _ = io.WriteString(w, "INIT")
			return
		}
		http.Error(w, "expired", http.StatusForbidden)
	}))
	defer server.Close()

	nb, _, err := newNavBufferSegments(t.Context(), []string{server.URL + "/init.mp4", server.URL + "/gone.m4s"})
	if err != nil {
		t.Fatalf("newNavBufferSegments: %v", err)
	}
	defer nb.Close()

	if _, err := io.ReadAll(nb.newReader()); err == nil {
		t.Fatal("expected mid-stream segment error to surface on read")
	}
}

func TestNavBufferSegmentsRejectsEmptyList(t *testing.T) {
	if _, _, err := newNavBufferSegments(t.Context(), nil); err == nil {
		t.Fatal("expected error for empty segment list")
	}
}

// TestSourceErrorsHideTheQuery checks the errors of a stream request. The
// query of a provider URL holds the login, and the errors reach the log, the
// footer and the IPC clients.
func TestSourceErrorsHideTheQuery(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()

	p := &Player{sr: 44100, bitDepth: 16}
	open := map[string]func(rawURL string) error{
		"ffmpeg":   func(u string) error { _, err := p.ffmpegURLPipeline(t.Context(), u, false); return err },
		"buffered": func(u string) error { _, _, err := newNavBuffer(u); return err },
		"segments": func(u string) error { _, _, err := newNavBufferSegments(t.Context(), []string{u}); return err },
		"direct":   func(u string) error { _, err := openSource(t.Context(), u, nil); return err },
	}
	urls := map[string]string{
		"connect": srv.URL + "/rest/stream?id=1&t=secret",
		"invalid": "http://[::1/rest/stream?id=1&t=secret",
	}
	for how, open := range open {
		for name, rawURL := range urls {
			t.Run(how+" "+name, func(t *testing.T) {
				err := open(rawURL)
				if err == nil {
					t.Fatal("no error")
				}
				if strings.Contains(err.Error(), "secret") {
					t.Errorf("error holds the query: %v", err)
				}
			})
		}
	}
}

// TestHostHeadersOnStreamRequests checks the headers on the stream download:
// the first request, a redirect on the same host, and a redirect to another
// host, which must carry none.
func TestHostHeadersOnStreamRequests(t *testing.T) {
	var other http.Header
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		other = r.Header.Clone()
		w.Write([]byte("0123456789"))
	}))
	defer otherSrv.Close()

	var hits []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.Header.Clone())
		switch r.URL.Path {
		case "/rest/stream.view":
			w.Write([]byte("0123456789"))
		case "/same":
			http.Redirect(w, r, "/rest/stream.view", http.StatusFound)
		case "/away":
			http.Redirect(w, r, otherSrv.URL+"/file", http.StatusFound)
		}
	}))
	defer srv.Close()

	p := &Player{}
	p.RegisterHostHeaders(httpclient.NewHostHeaders(srv.URL, map[string]string{"CF-Access-Client-Secret": "s3cret"}, nil))

	client, ok := p.hostClient(srv.URL + "/rest/stream.view")
	if !ok {
		t.Fatal("hostClient: server URL not matched")
	}
	if _, ok := p.hostClient(otherSrv.URL + "/file"); ok {
		t.Fatal("hostClient: other server matched")
	}

	read := func(path string) {
		t.Helper()
		b, size, err := newNavBufferWith(t.Context(), client, srv.URL+path)
		if err != nil {
			t.Fatalf("newNavBufferWith(%s): %v", path, err)
		}
		defer b.Close()
		if size != 10 {
			t.Fatalf("size = %d, want 10", size)
		}
	}
	read("/rest/stream.view")
	read("/same")
	for i, h := range hits {
		if h.Get("Cf-Access-Client-Secret") != "s3cret" {
			t.Errorf("hit %d lacks the header: %v", i, h)
		}
	}
	hits = nil
	read("/away")
	if other == nil {
		t.Fatal("redirect target not reached")
	}
	if other.Get("Cf-Access-Client-Secret") != "" {
		t.Errorf("redirect target got the header: %v", other)
	}
	if hits[0].Get("Cf-Access-Client-Secret") != "s3cret" {
		t.Error("first hop of the redirect lacks the header")
	}
}

func TestHostClientWithoutHeaders(t *testing.T) {
	p := &Player{}
	if c, ok := p.hostClient("http://example.com/x"); ok || c != httpClient {
		t.Errorf("hostClient = %v, %v; want the shared client and false", c, ok)
	}
	p.RegisterHostHeaders(nil)
	if _, ok := p.hostClient("http://example.com/x"); ok {
		t.Error("nil headers matched")
	}
}

// TestBufferedRouteHostHeaders checks which URLs change route with a headers
// table. Only a Subsonic stream URL on the headers origin does.
func TestBufferedRouteHostHeaders(t *testing.T) {
	const secret = "s3cret"
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
	}))
	defer srv.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
	}))
	defer other.Close()

	headers := httpclient.NewHostHeaders(srv.URL+"/navidrome/", map[string]string{"X-Secret": secret}, nil)
	tests := []struct {
		name       string
		path       string
		matcher    func(string) bool // nil registers none
		withTable  bool
		wantBuffer bool
		wantHeader bool
	}{
		{"stream.view with table, no matcher", srv.URL + "/navidrome/rest/stream.view?id=1", nil, true, true, true},
		{"stream outside the base path", srv.URL + "/rest/stream?id=1", nil, true, false, false},
		{"stream of another app on the origin", srv.URL + "/other/rest/stream?id=1", nil, true, false, false},
		{"stream under a similar base path", srv.URL + "/navidrome2/rest/stream?id=1", nil, true, false, false},
		{"stream with dot segments out of the base", srv.URL + "/navidrome/../other/rest/stream", nil, true, false, false},
		{"download.view with table", srv.URL + "/navidrome/rest/download.view?id=1", nil, true, true, true},
		{"radio on same origin with table", srv.URL + "/live/radio.mp3", nil, true, false, false},
		{"icy stream with table", srv.URL + "/stream", nil, true, false, false},
		{"podcast file with table", srv.URL + "/podcasts/ep1.mp3", nil, true, false, false},
		{"other origin stream with table", other.URL + "/rest/stream.view?id=1", nil, true, false, false},
		{"stream with table and matcher", srv.URL + "/navidrome/rest/stream.view?id=1", playlist.IsSubsonicStreamURL, true, true, true},
		{"radio with table and matcher", srv.URL + "/live/radio.mp3", playlist.IsSubsonicStreamURL, true, false, false},
		{"stream without table, matcher", srv.URL + "/rest/stream.view?id=1", playlist.IsSubsonicStreamURL, false, true, false},
		{"stream without table, no matcher", srv.URL + "/rest/stream.view?id=1", nil, false, false, false},
		{"radio without table", srv.URL + "/live/radio.mp3", playlist.IsSubsonicStreamURL, false, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &Player{}
			if tt.matcher != nil {
				p.RegisterBufferedURLMatcher(tt.matcher)
			}
			if tt.withTable {
				p.RegisterHostHeaders(headers)
			}
			client, buffer := p.bufferedRoute(tt.path, false)
			if buffer != tt.wantBuffer {
				t.Errorf("buffered route = %v, want %v", buffer, tt.wantBuffer)
			}
			got = nil
			resp, err := client.Get(tt.path)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			resp.Body.Close()
			if has := got.Get("X-Secret") == secret; has != tt.wantHeader {
				t.Errorf("request carries the header = %v, want %v", has, tt.wantHeader)
			}
		})
	}
}
