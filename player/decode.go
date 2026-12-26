package player

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/internal/sshurl"

	"github.com/gopxl/beep/v2"

	"github.com/bjarneo/cliamp/internal/httpclient"
)

// httpClient is the shared streaming HTTP client. See internal/httpclient
// for configuration rationale (no overall timeout, HTTP/2 disabled for Icecast).
var httpClient = httpclient.Streaming

// isURL reports whether path is an HTTP or HTTPS URL.
func isURL(path string) bool {
	return strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://")
}

// isSSH reports whether path is an SSH remote path (ssh://host/path).
func isSSH(path string) bool {
	return strings.HasPrefix(path, "ssh://")
}

// sshStderrWait bounds the wait for the last message of ssh. A shared
// connection, as ControlPersist opens it, can keep stderr open.
const sshStderrWait = time.Second

// sshReadCloser wraps an SSH subprocess stdout pipe as an io.ReadCloser.
// Close kills the SSH process and reaps the child once.
type sshReadCloser struct {
	pipe      io.ReadCloser // cmd.StdoutPipe()
	reader    *bufio.Reader // reads pipe
	cmd       *exec.Cmd
	host      string
	stderr    limitedBuffer
	drained   chan struct{} // closed when stderr holds the last message of ssh
	end       error         // what each read returns after the last byte
	closeOnce sync.Once
	closeErr  error
}

// Read reads the remote file. The pipe also ends when the connection drops, so
// the end is io.EOF only when ssh exits without an error.
func (s *sshReadCloser) Read(p []byte) (int, error) {
	if s.end != nil {
		return 0, s.end
	}
	n, err := s.reader.Read(p)
	if err == io.EOF {
		if reason, exitErr := s.exit(); exitErr != nil {
			err = cmp.Or(reason, exitErr)
		}
		s.end = err
	}
	return n, err
}

// awaitData waits for the first byte of the remote file. When ssh ends without
// one, it closes s and returns the last message of ssh. The end of ctx stops
// ssh, which has no time limit after the connection.
func (s *sshReadCloser) awaitData(ctx context.Context) error {
	stop := context.AfterFunc(ctx, s.interrupt)
	defer stop()
	if _, err := s.reader.Peek(1); err == nil {
		return nil
	}
	reason, exitErr := s.exit()
	return cmp.Or(reason, exitErr, fmt.Errorf("ssh %s: the remote file is empty", s.host))
}

// exit waits for the end of ssh after the end of its output. It closes s and
// returns the last message of ssh, or nil without one, and the exit error.
func (s *sshReadCloser) exit() (reason, exitErr error) {
	select {
	case <-s.drained:
	case <-time.After(sshStderrWait):
	}
	exitErr = s.Close()
	if msg := sshurl.LastMessage(s.stderr.String()); msg != "" {
		reason = fmt.Errorf("ssh %s: %s", s.host, strings.TrimPrefix(msg, "ssh: "))
	}
	return reason, exitErr
}

// interrupt stops the SSH child and closes its pipe without waiting for exit.
func (s *sshReadCloser) interrupt() {
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	if s.pipe != nil {
		_ = s.pipe.Close()
	}
}

func (s *sshReadCloser) Close() error {
	s.closeOnce.Do(func() {
		s.interrupt()
		if s.cmd == nil || s.cmd.Process == nil {
			return
		}
		waitErr := s.cmd.Wait() // reap child process
		if waitErr != nil {
			if exitErr, ok := waitErr.(*exec.ExitError); ok && exitErr.ExitCode() != -1 {
				s.closeErr = fmt.Errorf("ssh %s: %w", s.host, waitErr)
			}
		}
	})
	return s.closeErr
}

// shellQuoteSSH wraps a string in single quotes for safe use in a remote shell command.
// Single quotes inside the string are escaped as '\” (end quote, escaped quote, start quote).
func shellQuoteSSH(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// openSSHSource opens a remote file via SSH by running "ssh host cat remotePath"
// and returning the stdout pipe as an io.ReadCloser.
// Path format: ssh://hostname/absolute/path/to/file
func openSSHSource(path string) (sourceResult, error) {
	parsed, err := sshurl.Parse(path)
	if err != nil {
		return sourceResult{}, err
	}

	// Defense-in-depth: reject hosts that start with - or contain =, which would
	// indicate ssh option injection (e.g. -oProxyCommand=...) injected via the URL host.
	if strings.HasPrefix(parsed.Host, "-") || strings.Contains(parsed.Host, "=") {
		return sourceResult{}, fmt.Errorf("invalid ssh URL %q: host %q contains disallowed characters", path, parsed.Host)
	}

	catCmd := "cat -- " + shellQuoteSSH(parsed.Path)
	args := parsed.SSHArgs()
	args = append(args, catCmd)
	cmd := exec.Command("ssh", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return sourceResult{}, fmt.Errorf("ssh stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return sourceResult{}, fmt.Errorf("ssh stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return sourceResult{}, fmt.Errorf("ssh start: %w", err)
	}
	rc := &sshReadCloser{pipe: stdout, reader: bufio.NewReader(stdout), cmd: cmd, host: parsed.Host, drained: make(chan struct{})}
	// Close ends this read, because cmd.Wait closes the pipe.
	go func() {
		defer close(rc.drained)
		_, _ = io.Copy(&rc.stderr, stderr)
	}()
	return sourceResult{body: rc, contentLength: -1, cancel: rc.interrupt}, nil
}

// matchCustomURI returns the StreamerFactory for the given path if it matches
// a registered custom URI scheme prefix, or nil if no scheme matches.
func (p *Player) matchCustomURI(path string) StreamerFactory {
	p.mu.Lock()
	defer p.mu.Unlock()
	for scheme, factory := range p.customFactories {
		if strings.HasPrefix(path, scheme) {
			return factory
		}
	}
	return nil
}

// matchSourceResolver returns the SourceResolver with the longest registered
// scheme prefix of path, or nil if no scheme matches.
func (p *Player) matchSourceResolver(path string) SourceResolver {
	p.mu.Lock()
	defer p.mu.Unlock()
	var match SourceResolver
	longest := 0
	for scheme, r := range p.sourceResolvers {
		if len(scheme) > longest && strings.HasPrefix(path, scheme) {
			match, longest = r, len(scheme)
		}
	}
	return match
}

// matchExternalPlayer returns the ExternalPlayer for path if it matches a
// registered scheme prefix, or nil otherwise.
func (p *Player) matchExternalPlayer(path string) ExternalPlayer {
	p.mu.Lock()
	defer p.mu.Unlock()
	for scheme, ext := range p.externalPlayers {
		if strings.HasPrefix(path, scheme) {
			return ext
		}
	}
	return nil
}

// isNoPreload reports whether path matches a scheme registered with
// RegisterNoPreloadScheme.
func (p *Player) isNoPreload(path string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for scheme := range p.noPreloadSchemes {
		if strings.HasPrefix(path, scheme) {
			return true
		}
	}
	return false
}

// sourceResult holds the opened stream and optional HTTP metadata.
type sourceResult struct {
	body          io.ReadCloser
	contentType   string // e.g. "audio/aacp"; empty for local files
	contentLength int64  // -1 if unknown; from Content-Length header for HTTP
	live          bool   // true when ICY headers identify a live radio response
	cancel        func() // ends a read of body that waits; nil for local files
}

// streamStallTimeout bounds how long a single Read on a live HTTP stream may
// block before the connection is treated as dead. Live radio connections can go
// half-open (no FIN/RST) behind CDNs and load balancers; without a deadline the
// audio-callback goroutine parks in Read forever while holding the beep speaker
// mutex, which then deadlocks every caller that needs that mutex (Position,
// Stop, reconnect) and freezes the whole app. On timeout the request context is
// cancelled so the blocked Read returns an error, which surfaces via StreamErr
// and drives the existing auto-reconnect path. ffmpeg gets the same limit for
// the URLs that it opens itself.
//
// This is the live pass-through counterpart to navBuffer's readStallTimeout,
// which detects stalls in the buffered (seekable) download path; the two use
// different mechanisms and are tuned independently.
const streamStallTimeout = 10 * time.Second

// stallReader wraps a streaming HTTP body and enforces a per-read stall timeout.
// Each Read resets one reusable timer that cancels the request on a stall.
// A healthy Read stops the timer before it fires.
type stallReader struct {
	rc      io.ReadCloser
	cancel  context.CancelFunc
	timeout time.Duration

	mu       sync.Mutex
	timer    *time.Timer
	deadline time.Time
	closed   bool
}

func (s *stallReader) onTimeout() {
	s.mu.Lock()
	fire := !s.closed && !s.deadline.IsZero() && !time.Now().Before(s.deadline)
	s.mu.Unlock()
	if fire && s.cancel != nil {
		s.cancel()
	}
}

func (s *stallReader) Read(p []byte) (int, error) {
	s.mu.Lock()
	if !s.closed && s.timeout > 0 {
		s.deadline = time.Now().Add(s.timeout)
		if s.timer == nil {
			s.timer = time.AfterFunc(s.timeout, s.onTimeout)
		} else {
			s.timer.Reset(s.timeout)
		}
	}
	s.mu.Unlock()

	n, err := s.rc.Read(p)

	s.mu.Lock()
	s.deadline = time.Time{}
	if s.timer != nil {
		s.timer.Stop()
	}
	s.mu.Unlock()
	return n, err
}

func (s *stallReader) Close() error {
	s.mu.Lock()
	s.closed = true
	s.deadline = time.Time{}
	if s.timer != nil {
		s.timer.Stop()
	}
	s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
	return s.rc.Close()
}

// openSource opens a ReadCloser for the given path, handling local files,
// HTTP URLs, and SSH paths. The end of start ends the wait for an HTTP server
// and for data over SSH.
func openSource(start context.Context, path string, onMeta func(string)) (sourceResult, error) {
	if isSSH(path) {
		src, err := openSSHSource(path)
		if err != nil {
			return src, err
		}
		return src, src.body.(*sshReadCloser).awaitData(start)
	}
	if !isURL(path) {
		f, err := os.Open(path)
		return sourceResult{body: f, contentLength: -1}, err
	}
	// A cancellable request context lets the stallReader below abort a
	// half-open live connection whose Read has hung (see streamStallTimeout).
	ctx, cancel, answered := requestContext(start)
	defer answered()
	req, err := http.NewRequestWithContext(ctx, "GET", path, nil)
	if err != nil {
		cancel()
		return sourceResult{}, fmt.Errorf("http request: %w", httpclient.SanitizeURLError(err))
	}
	req.Header.Set("User-Agent", httpclient.UserAgent)
	// Request ICY metadata — servers that don't support it simply ignore this header.
	req.Header.Set("Icy-MetaData", "1")
	resp, err := httpClient.Do(req)
	if err != nil {
		cancel()
		return sourceResult{}, fmt.Errorf("http get: %w", httpclient.SanitizeURLError(err))
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		cancel()
		return sourceResult{}, fmt.Errorf("http status %s", resp.Status)
	}

	// Guard the body with a stall timeout so a stalled/half-open live stream
	// can't park a Read forever. Close() cancels the request, so this also
	// cleans up the context. Jitter in a live-but-slow connection (data
	// arriving in small delayed bursts, well under streamStallTimeout) is
	// handled further up the chain by livePrefetchStreamer, which decodes
	// off the audio-callback goroutine so this Read never blocks the
	// speaker's mutex — see its doc comment for the full rationale.
	var body io.ReadCloser = &stallReader{rc: resp.Body, cancel: cancel, timeout: streamStallTimeout}

	// Wrap in ICY reader if the server provides a metaint interval.
	if metaStr := resp.Header.Get("Icy-Metaint"); metaStr != "" && onMeta != nil {
		if metaInt, err := strconv.Atoi(metaStr); err == nil && metaInt > 0 {
			body = newIcyReader(body, metaInt, onMeta)
		}
	}

	live := false
	for key := range resp.Header {
		if strings.HasPrefix(strings.ToLower(key), "icy-") {
			live = true
			break
		}
	}
	return sourceResult{
		body:          body,
		contentType:   resp.Header.Get("Content-Type"),
		contentLength: resp.ContentLength,
		live:          live,
		cancel:        cancel,
	}, nil
}

// extFromContentType maps an HTTP Content-Type to a file extension.
// Returns "" if the type is unrecognized.
func extFromContentType(ct string) string {
	// Strip parameters (e.g. "audio/aacp; charset=utf-8" → "audio/aacp").
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	ct = strings.TrimSpace(strings.ToLower(ct))
	switch ct {
	case "audio/aac", "audio/aacp", "audio/x-aac":
		return ".aac"
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/ogg", "application/ogg":
		return ".ogg"
	case "audio/flac":
		return ".flac"
	case "audio/wav", "audio/x-wav":
		return ".wav"
	case "audio/mp4", "audio/x-m4a":
		return ".m4a"
	case "audio/opus":
		return ".opus"
	}
	return ""
}

// formatExt returns the audio format extension for a path.
// For URLs, it parses the path component (ignoring query params),
// checks a "format" query param as fallback, and defaults to ".mp3".
func formatExt(rawPath string) string {
	if !isURL(rawPath) {
		return strings.ToLower(filepath.Ext(rawPath))
	}
	u, err := url.Parse(rawPath)
	if err != nil {
		return ".mp3"
	}
	ext := strings.ToLower(path.Ext(u.Path))
	if !isKnownAudioExt(ext) {
		if f := u.Query().Get("format"); f != "" {
			return "." + strings.ToLower(f)
		}
		return ".mp3"
	}
	return ext
}

// isKnownAudioExt reports whether ext names a format that the player routes
// directly without consulting HTTP Content-Type or MP3 header probing.
func isKnownAudioExt(ext string) bool {
	switch ext {
	case ".mp3", ".wav", ".flac", ".ogg":
		return true
	}
	return needsFFmpeg(ext) || isHLS(ext)
}

// needsFFmpeg reports whether the given extension requires ffmpeg to decode.
func needsFFmpeg(ext string) bool {
	switch ext {
	case ".m4a", ".mp4", ".aac", ".aacp", ".m4b", ".alac", ".wma", ".opus", ".webm", ".wv", ".mka", ".mkv":
		return true
	}
	return false
}

// PlaysOverSSH reports whether the player decodes the format of path from an
// ssh:// track. ffmpeg opens only a local file or an HTTP URL.
func PlaysOverSSH(path string) bool {
	return !needsFFmpeg(formatExt(path))
}

// isHLS reports whether the extension denotes an HLS playlist that ffmpeg must
// open by URL (so it can fetch and demux the segments itself).
func isHLS(ext string) bool { return ext == ".m3u8" }

// isBufferedURL reports whether the given URL requires the buffered download
// + ffmpeg pipeline. Returns true if a registered matcher matches the URL.
func (p *Player) isBufferedURL(path string) bool {
	p.mu.Lock()
	match := p.bufferedURLMatch
	p.mu.Unlock()
	return match != nil && match(path)
}

// decodeWithExt selects the native decoder using an explicit extension.
// Extensions that need ffmpeg never reach it.
func decodeWithExt(rc io.ReadCloser, ext string) (d beep.StreamSeekCloser, format beep.Format, err error) {
	defer recoverDecoder(&err)
	switch ext {
	case ".wav":
		d, format, err = decodeWAV(rc)
	case ".flac":
		d, format, err = decodeFLAC(rc)
	case ".ogg":
		d, format, err = decodeVorbis(rc)
	default:
		return decodeMP3(rc)
	}
	if err != nil {
		return nil, beep.Format{}, err
	}
	return &nativeDecoder{StreamSeekCloser: d}, format, nil
}
