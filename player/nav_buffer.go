package player

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bjarneo/cliamp/internal/httpclient"
)

// readStallTimeout is how long a navReader waits for new data before it
// returns an error. The deadline resets whenever the download goroutine
// delivers new bytes, so slow-but-progressing downloads are not affected.
// Only a true stall (no new data for this duration) triggers the timeout.
const readStallTimeout = 5 * time.Second

var (
	errNavBufferClosed      = errors.New("nav buffer: closed")
	errNavBufferReadStalled = errors.New("nav buffer: read stalled waiting for data")
	errSourceSuperseded     = errors.New("nav buffer: a newer request replaced this one")
)

const navBufferChunkSize = 32 * 1024

// bufferFilePrefix starts the name of each file that holds a download.
const bufferFilePrefix = "cliamp-nav-"

// BufferError reports that cliamp cannot write the audio of a stream to Dir,
// for example because the disk is full. A restart of the stream fails too.
type BufferError struct {
	Dir string
	Err error
}

func (e *BufferError) Error() string { return fmt.Sprintf("%v in %s", e.Err, e.Dir) }
func (e *BufferError) Unwrap() error { return e.Err }

func bufferError(dir string, err error) error {
	if pathErr, ok := errors.AsType[*os.PathError](err); ok {
		err = pathErr.Err
	}
	return &BufferError{Dir: dir, Err: err}
}

// navBuffer is a progressive download backed by a temporary file. Bytes are
// written to the file as they arrive. Each ffmpeg process reads through its
// own navReader from newReader, and a read blocks until the requested
// position has been downloaded.
//
// Lock ordering: navBuffer.mu is a leaf lock. It must never be acquired
// while holding speaker.Lock() or player.mu.
type navBuffer struct {
	mu           sync.Mutex
	readMu       sync.Mutex // serializes file reads against Close without blocking downloads
	wait         chan struct{}
	downloadDone chan struct{}
	file         *os.File
	path         string
	downloaded   int64 // bytes available in file
	total        int64 // Content-Length from HTTP response (-1 if unknown)
	done         bool  // true when download goroutine has finished
	err          error // first error from download goroutine
	closed       bool
	cancel       context.CancelFunc
	bytesIn      atomic.Int64 // mirrors downloaded; safe for unsynchronised UI reads
	stallTimeout time.Duration
	start        time.Time    // download start, for the average-rate estimate
	rateSamples  []rateSample // recent throughput observations, newest last
	lastRateAt   time.Time    // throttles rate sampling to about one per second
	closeOnce    sync.Once
	closeErr     error
}

// newNavBufferWith sends an HTTP GET request for rawURL with client, starts
// downloading in a background goroutine, and returns immediately. The caller
// may begin reading from the buffer before the download completes. The end of
// start ends the wait for the server, but not the download.
//
// Returns (buffer, contentLength, error). contentLength is -1 when the server
// does not send a Content-Length header (e.g. chunked transfer encoding).
func newNavBufferWith(start context.Context, client *http.Client, rawURL string) (*navBuffer, int64, error) {
	return openNavBuffer(start, func(ctx context.Context) (io.ReadCloser, int64, error) {
		resp, err := navBufferGetWith(ctx, client, rawURL)
		if err != nil {
			return nil, 0, err
		}
		if err := subsonicStreamError(rawURL, resp); err != nil {
			resp.Body.Close()
			return nil, 0, err
		}
		return resp.Body, resp.ContentLength, nil
	})
}

// requestContext returns the context of a request that can outlive the start of
// its track. Until answered runs, the end of start also ends the request, so a
// skipped track does not wait for a server that sends no answer.
func requestContext(start context.Context) (ctx context.Context, cancel context.CancelFunc, answered func() bool) {
	ctx, cancel = context.WithCancel(context.Background())
	return ctx, cancel, context.AfterFunc(start, cancel)
}

func openNavBuffer(start context.Context, open func(context.Context) (io.ReadCloser, int64, error)) (*navBuffer, int64, error) {
	ctx, cancel, answered := requestContext(start)
	body, size, err := open(ctx)
	answered()
	if err != nil {
		cancel()
		return nil, 0, err
	}

	b, err := downloadNavBuffer(body, size, cancel)
	return b, size, err
}

// downloadNavBuffer starts the download of an open response. cancel ends the
// request. On error the body is closed.
func downloadNavBuffer(body io.ReadCloser, size int64, cancel context.CancelFunc) (*navBuffer, error) {
	b, err := newNavBufferFor(body, size, cancel)
	if err != nil {
		return nil, err
	}
	go b.download(body)
	return b, nil
}

// newNavBufferSegments is like newNavBufferWith for an ordered list of segment
// URLs whose concatenated bytes form one progressive stream (e.g. an fMP4
// init segment followed by unencrypted media segments). The total length is
// unknown up front, so the returned contentLength is always -1.
func newNavBufferSegments(start context.Context, urls []string) (*navBuffer, int64, error) {
	if len(urls) == 0 {
		return nil, 0, fmt.Errorf("nav buffer: no segment urls")
	}
	ctx, cancel, answered := requestContext(start)
	resp, err := navBufferGet(ctx, urls[0])
	answered()
	if err != nil {
		cancel()
		return nil, 0, err
	}

	b, err := newNavBufferFor(resp.Body, -1, cancel)
	if err != nil {
		return nil, 0, err
	}

	go b.downloadSegments(ctx, resp.Body, urls[1:])

	return b, -1, nil
}

// navBufferGet performs the HTTP GET for a navBuffer download source.
func navBufferGet(ctx context.Context, rawURL string) (*http.Response, error) {
	return navBufferGetWith(ctx, httpClient, rawURL)
}

// navBufferGetWith is navBufferGet with the client that sends the request.
func navBufferGetWith(ctx context.Context, client *http.Client, rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("nav buffer request: %w", httpclient.SanitizeURLError(err))
	}
	req.Header.Set("User-Agent", httpclient.UserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("nav buffer connect: %w", httpclient.SanitizeURLError(err))
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, &httpStatusError{code: resp.StatusCode, status: resp.Status}
	}
	return resp, nil
}

// httpStatusError is the answer of a server that does not send the download.
type httpStatusError struct {
	code   int
	status string
}

func (e *httpStatusError) Error() string { return "nav buffer: http status " + e.status }

// downloadStatus returns the HTTP status that a server sent instead of a
// download, or 0 for another error.
func downloadStatus(err error) int {
	if e, ok := errors.AsType[*httpStatusError](err); ok {
		return e.code
	}
	return 0
}

// newNavBufferFor builds the file-backed buffer for an opened response.
// On error the response body is closed and cancel invoked.
func newNavBufferFor(body io.ReadCloser, size int64, cancel context.CancelFunc) (*navBuffer, error) {
	file, err := createBufferFile()
	if err != nil {
		body.Close()
		cancel()
		return nil, bufferError(os.TempDir(), err)
	}
	// Without a lock, another cliamp can take the file for a leftover.
	_ = lockBufferFile(file)
	removeLeftoverBuffers(filepath.Dir(file.Name()))

	return &navBuffer{
		total:        size, // -1 if unknown
		cancel:       cancel,
		wait:         make(chan struct{}),
		downloadDone: make(chan struct{}),
		file:         file,
		path:         file.Name(),
		stallTimeout: readStallTimeout,
		start:        time.Now(),
	}, nil
}

// createBufferFile creates the file for a download. A track can be large, and
// on Linux /tmp is often in memory, so the file goes to /var/tmp there. TMPDIR
// overrides both.
func createBufferFile() (*os.File, error) {
	if runtime.GOOS == "linux" && os.Getenv("TMPDIR") == "" {
		if file, err := os.CreateTemp("/var/tmp", bufferFilePrefix); err == nil {
			return file, nil
		}
	}
	return os.CreateTemp("", bufferFilePrefix)
}

// removeLeftoverBuffers deletes the downloads in dir that a crash left. A
// cliamp that runs holds a lock on its files. A file of the last minute stays,
// because its cliamp can still be about to lock it.
func removeLeftoverBuffers(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), bufferFilePrefix) || !entry.Type().IsRegular() {
			continue
		}
		if info, err := entry.Info(); err != nil || time.Since(info.ModTime()) < time.Minute {
			continue
		}
		file, err := os.OpenFile(filepath.Join(dir, entry.Name()), os.O_RDWR, 0)
		if err != nil {
			continue
		}
		unused := lockBufferFile(file) == nil
		_ = file.Close()
		if unused {
			_ = os.Remove(file.Name())
		}
	}
}

// download reads the HTTP response body in bounded chunks and appends them to
// the temporary file. It signals blocked readers after each write.
func (b *navBuffer) download(body io.ReadCloser) {
	defer close(b.downloadDone)
	if _, ok := b.copyBody(body, 0); ok {
		b.finish(nil)
	}
}

// downloadSegments appends the first segment's body, then fetches and appends
// each remaining segment URL in order, so the file holds the segments'
// concatenated bytes. Records the first error and stops on close.
func (b *navBuffer) downloadSegments(ctx context.Context, first io.ReadCloser, rest []string) {
	defer close(b.downloadDone)
	offset, ok := b.copyBody(first, 0)
	if !ok {
		return
	}
	for _, u := range rest {
		resp, err := navBufferGet(ctx, u)
		if err != nil {
			b.finish(err)
			return
		}
		if offset, ok = b.copyBody(resp.Body, offset); !ok {
			return
		}
	}
	b.finish(nil)
}

// copyBody appends one response body to the temporary file starting at
// offset. Returns the new offset and whether the caller should continue;
// on failure the error has already been recorded via finish.
func (b *navBuffer) copyBody(body io.ReadCloser, offset int64) (int64, bool) {
	defer body.Close()
	chunk := make([]byte, navBufferChunkSize)
	for {
		b.mu.Lock()
		closed := b.closed
		b.mu.Unlock()
		if closed {
			return offset, false
		}

		n, err := body.Read(chunk)
		if n > 0 {
			written := 0
			for written < n {
				b.mu.Lock()
				file := b.file
				closed := b.closed
				b.mu.Unlock()
				if closed || file == nil {
					return offset, false
				}

				wn, writeErr := file.WriteAt(chunk[written:n], offset)
				if wn > 0 {
					written += wn
					offset += int64(wn)
					b.publish(offset)
				}
				if writeErr == nil && wn == 0 {
					writeErr = io.ErrShortWrite
				}
				if writeErr != nil {
					b.finish(bufferError(filepath.Dir(file.Name()), writeErr))
					return offset, false
				}
			}
		}
		if err == io.EOF {
			return offset, true
		}
		if err != nil {
			b.finish(err)
			return offset, false
		}
	}
}

func (b *navBuffer) publish(downloaded int64) {
	b.mu.Lock()
	if !b.closed && downloaded > b.downloaded {
		b.downloaded = downloaded
		b.bytesIn.Store(downloaded)
		b.sampleRateLocked(time.Now())
		b.signalLocked()
	}
	b.mu.Unlock()
}

func (b *navBuffer) finish(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	if err != nil && b.err == nil {
		b.err = err
	}
	b.done = true
	b.signalLocked()
}

func (b *navBuffer) signalLocked() {
	close(b.wait)
	b.wait = make(chan struct{})
}

// waitFor blocks until target bytes are available or the download finishes.
// The stall timer resets only on byte progress.
func (b *navBuffer) waitFor(target int64, cancel <-chan struct{}) error {
	stallTimeout := b.stallTimeout
	if stallTimeout <= 0 {
		stallTimeout = readStallTimeout
	}
	timer := time.NewTimer(stallTimeout)
	defer stopTimer(timer)

	b.mu.Lock()
	lastDownloaded := b.downloaded
	b.mu.Unlock()
	expired := false

	for {
		if isCanceled(cancel) {
			return errNavBufferClosed
		}
		b.mu.Lock()
		if b.closed {
			b.mu.Unlock()
			return errNavBufferClosed
		}
		if b.downloaded >= target {
			b.mu.Unlock()
			return nil
		}
		if b.err != nil {
			err := b.err
			b.mu.Unlock()
			return err
		}
		if b.done {
			b.mu.Unlock()
			return nil
		}

		downloaded := b.downloaded
		wait := b.wait
		b.mu.Unlock()

		if downloaded > lastDownloaded {
			lastDownloaded = downloaded
			resetTimer(timer, stallTimeout)
			expired = false
		}
		if expired {
			return errNavBufferReadStalled
		}

		select {
		case <-wait:
		case <-timer.C:
			expired = true
		case <-cancel:
			return errNavBufferClosed
		}
	}
}

func isCanceled(cancel <-chan struct{}) bool {
	if cancel == nil {
		return false
	}
	select {
	case <-cancel:
		return true
	default:
		return false
	}
}

func resetTimer(timer *time.Timer, duration time.Duration) {
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	timer.Reset(duration)
}

func stopTimer(timer *time.Timer) {
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
}

// navReader is a per-FFmpeg cursor over a navBuffer. Closing it interrupts a
// blocked read without closing the shared progressive download.
type navReader struct {
	buffer    *navBuffer
	pos       int64
	cancel    chan struct{}
	closeOnce sync.Once
}

// rateWindow is how far back recent throughput is measured for the seek-wait
// estimate.
const rateWindow = 30 * time.Second

// rateSample is one throughput observation: bytes downloaded at a point in
// time.
type rateSample struct {
	at    time.Time
	bytes int64
}

func (b *navBuffer) newReader() *navReader {
	return &navReader{buffer: b, cancel: make(chan struct{})}
}

// newReaderAt returns a reader that starts at the given byte offset. Used to
// resume decoding from (near) a seek target instead of re-decoding from byte
// zero, for frame-synced formats where ffmpeg can resync on the next frame.
func (b *navBuffer) newReaderAt(offset int64) *navReader {
	return &navReader{buffer: b, pos: offset, cancel: make(chan struct{})}
}

// downloadedBytes returns the number of bytes spooled to disk so far.
func (b *navBuffer) downloadedBytes() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.downloaded
}

// averageRate estimates the download rate in bytes per second since the
// download started.
func (b *navBuffer) averageRate() float64 {
	b.mu.Lock()
	downloaded := b.downloaded
	b.mu.Unlock()
	elapsed := time.Since(b.start).Seconds()
	if elapsed <= 0 {
		return 0
	}
	return float64(downloaded) / elapsed
}

// sampleRateLocked records a throughput observation, throttled to about one
// per second. The caller holds b.mu.
func (b *navBuffer) sampleRateLocked(now time.Time) {
	if !b.lastRateAt.IsZero() && now.Sub(b.lastRateAt) < time.Second {
		return
	}
	b.lastRateAt = now
	b.rateSamples = append(b.rateSamples, rateSample{at: now, bytes: b.downloaded})
	cutoff := now.Add(-rateWindow)
	i := 0
	for i < len(b.rateSamples) && b.rateSamples[i].at.Before(cutoff) {
		i++
	}
	if i > 0 {
		b.rateSamples = b.rateSamples[i:]
	}
}

// recentRate estimates throughput over the last rateWindow. It returns 0 when
// there is not enough history yet; callers then fall back to averageRate. A
// pause stops new samples from arriving, so a newest sample older than the
// window means the retained history no longer describes the current rate and
// must be treated as expired.
func (b *navBuffer) recentRate() float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.rateSamples) < 2 {
		return 0
	}
	last := b.rateSamples[len(b.rateSamples)-1]
	if time.Since(last.at) > rateWindow {
		return 0
	}
	first := b.rateSamples[0]
	span := last.at.Sub(first.at).Seconds()
	if span < 5 {
		return 0
	}
	if last.bytes <= first.bytes {
		return 0
	}
	return float64(last.bytes-first.bytes) / span
}

// isMP3 reports whether the buffered content is MPEG Layer III audio (an
// ID3v2 tag followed by an MPEG Layer III frame, or a raw Layer III frame).
// MP3 is the only format the seek path resumes from a byte offset: its frames
// resync from a mid-file suffix without a container header. WAV, Matroska/WebM,
// FLAC, Ogg, MP4 and AAC/ADTS all need their container header to decode, so
// they keep the output-side seek path. The ID3 signature alone, or a raw sync
// shared with ADTS (0xFFF), does not establish Layer III.
func (b *navBuffer) isMP3() bool {
	start := b.audioStart()
	b.readMu.Lock()
	defer b.readMu.Unlock()
	var hdr [4]byte
	n, _ := b.readAt(hdr[:], start, nil)
	if n < 4 {
		return false
	}
	return mpegFrameSideInfoSize(hdr) > 0
}

// audioStart returns the byte offset where the audio data begins, skipping a
// leading ID3v2 tag. It is 0 when there is no tag.
func (b *navBuffer) audioStart() int64 {
	b.readMu.Lock()
	defer b.readMu.Unlock()
	var hdr [10]byte
	n, _ := b.readAt(hdr[:], 0, nil)
	if n < 10 || hdr[0] != 'I' || hdr[1] != 'D' || hdr[2] != '3' {
		return 0
	}
	// ID3v2 header: 10 bytes; the syncsafe size at bytes 6..9 excludes both the
	// header and any footer. ID3v2.4 (version byte 4) may carry a 10-byte
	// footer, signalled by the 0x10 flag at byte 5.
	size := int64(hdr[6]&0x7F)<<21 | int64(hdr[7]&0x7F)<<14 | int64(hdr[8]&0x7F)<<7 | int64(hdr[9]&0x7F)
	total := int64(10) + size
	if hdr[3] >= 4 && hdr[5]&0x10 != 0 {
		total += 10
	}
	return total
}

// readAt reads currently available data. The caller holds readMu so Close
// cannot close the temporary file during the operation.
func (b *navBuffer) readAt(p []byte, pos int64, cancel <-chan struct{}) (int, error) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return 0, errNavBufferClosed
	}
	available := b.downloaded - pos
	file := b.file
	b.mu.Unlock()
	if available <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > available {
		p = p[:available]
	}

	n, err := file.ReadAt(p, pos)
	if err == nil {
		return n, nil
	}
	if isCanceled(cancel) {
		return n, errNavBufferClosed
	}
	b.mu.Lock()
	closed := b.closed
	b.mu.Unlock()
	if closed {
		return n, errNavBufferClosed
	}
	return n, fmt.Errorf("nav buffer tempfile read: %w", err)
}

func (r *navReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(p) > navBufferChunkSize {
		p = p[:navBufferChunkSize]
	}

	b := r.buffer
	if err := b.waitFor(r.pos+1, r.cancel); err != nil {
		return 0, err
	}

	// Per-process readers have independent cursors. Serialize only the file
	// operation against Close, not the wait for progressive data, so a seek
	// replacement can read while the old FFmpeg input is stalled.
	b.readMu.Lock()
	defer b.readMu.Unlock()
	n, err := b.readAt(p, r.pos, r.cancel)
	r.pos += int64(n)
	return n, err
}

func (r *navReader) Close() error {
	r.closeOnce.Do(func() { close(r.cancel) })
	return nil
}

// completedPath returns the temporary file's path once the whole download has
// finished, and false when the buffer was closed, errored, or stopped short.
// It blocks until the download goroutine exits.
//
// The path is only valid until Close removes the file, so a caller must treat
// a vanished file as an ordinary failure rather than a bug.
func (b *navBuffer) completedPath() (string, bool) {
	return b.completedPathContext(context.Background())
}

// finishedPath is completedPath without the wait. It returns false while the
// download runs.
func (b *navBuffer) finishedPath() (string, bool) {
	select {
	case <-b.downloadDone:
		return b.completedPath()
	default:
		return "", false
	}
}

// completedPathContext waits for downloadDone or ctx cancellation.
func (b *navBuffer) completedPathContext(ctx context.Context) (string, bool) {
	select {
	case <-b.downloadDone:
	case <-ctx.Done():
		return "", false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || !b.done || b.err != nil || b.path == "" {
		return "", false
	}
	if b.total >= 0 && b.downloaded < b.total {
		return "", false
	}
	return b.path, true
}

// waitComplete blocks until the whole download is in the temporary file and
// returns the path of the file. It returns errSourceSuperseded once stale
// reports true. A nil stale never does. As with a read, the wait fails when
// the download fails or gets no data for the stall timeout.
func (b *navBuffer) waitComplete(stale func() bool) (string, error) {
	ctx, stop := staleContext(stale)
	defer stop()
	for {
		b.mu.Lock()
		done, next := b.done, b.downloaded+1
		b.mu.Unlock()
		err := b.waitFor(next, ctx.Done())
		if ctx.Err() != nil {
			return "", errSourceSuperseded
		}
		if err != nil {
			return "", err
		}
		if done {
			break
		}
	}
	path, ok := b.completedPath()
	if !ok {
		return "", errors.New("nav buffer: download ended early")
	}
	return path, nil
}

// Close cancels the download, unblocks waiters, and removes the temporary file.
func (b *navBuffer) Close() error {
	b.closeOnce.Do(func() {
		b.mu.Lock()
		b.closed = true
		b.done = true
		if b.err == nil {
			b.err = errNavBufferClosed
		}
		cancel := b.cancel
		b.cancel = nil
		b.signalLocked()
		b.mu.Unlock()

		if cancel != nil {
			cancel()
		}
		<-b.downloadDone

		// No file operation may overlap Close or Remove. This ordering is
		// required on Windows, where an open file cannot be removed.
		b.readMu.Lock()
		b.mu.Lock()
		file := b.file
		b.file = nil
		path := b.path
		b.path = ""
		b.mu.Unlock()
		var closeErr, removeErr error
		if file != nil {
			closeErr = file.Close()
		}
		if path != "" {
			removeErr = os.Remove(path)
			if errors.Is(removeErr, os.ErrNotExist) {
				removeErr = nil
			}
		}
		b.closeErr = errors.Join(closeErr, removeErr)
		b.readMu.Unlock()
	})
	return b.closeErr
}
