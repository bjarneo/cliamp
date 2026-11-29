package player

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/ytdlbin"
	"github.com/bjarneo/cliamp/playlist"
)

// ytdlMediaExpiryMargin is how long before its expire time a resolved media
// URL is treated as stale. A seek near the deadline resolves a fresh URL
// rather than starting a read that the server may cut off.
const ytdlMediaExpiryMargin = time.Minute

// ytdlMediaEndSlack is how much shorter than its exact length a direct read
// may end without counting as cut short. It covers the start of a seek and the
// padding at the end of the encoded audio.
const ytdlMediaEndSlack = time.Second

// errNoDirectYTDLMedia reports that yt-dlp picked a format ffmpeg cannot open
// by itself: separate video and audio URLs, or a scheme other than http(s).
var errNoDirectYTDLMedia = errors.New("no direct http format")

// ytdlMedia is the direct media URL that yt-dlp resolved for a page, with the
// request headers yt-dlp would send. ffmpeg opens it with -ss before -i, so it
// requests the byte range of the offset instead of downloading up to it.
type ytdlMedia struct {
	url       string
	userAgent string
	headers   string        // other request headers as "Key: Value\r\n" lines
	expires   time.Time     // zero when the URL carries no expire parameter
	duration  time.Duration // zero when yt-dlp reports none
	length    time.Duration // exact length from the dur parameter; zero when absent
}

// usable reports whether m can still be opened at now.
func (m *ytdlMedia) usable(now time.Time) bool {
	return m != nil && (m.expires.IsZero() || now.Before(m.expires.Add(-ytdlMediaExpiryMargin)))
}

// remaining is the audio that a read from startSec must produce before it may
// end: the exact length less startSec and ytdlMediaEndSlack. It is zero when
// the length is unknown, as for the HLS URL of a live stream.
func (m *ytdlMedia) remaining(startSec int) time.Duration {
	if m.length <= 0 {
		return 0
	}
	return max(m.length-time.Duration(startSec)*time.Second-ytdlMediaEndSlack, 0)
}

// inputArgs returns the ffmpeg input arguments that open m at startSec.
func (m *ytdlMedia) inputArgs(startSec int) []string {
	var args []string
	if m.userAgent != "" {
		args = append(args, "-user_agent", m.userAgent)
	}
	if m.headers != "" {
		args = append(args, "-headers", m.headers)
	}
	// Reconnect a read that drops mid-track. The ffmpeg stage of the yt-dlp
	// pipe never needed this because yt-dlp owned the download. -rw_timeout
	// (15 s, in microseconds) ends a read that stalls on a connection that
	// never closed, as --socket-timeout 15 does for yt-dlp, so ffmpeg
	// reconnects or reports the error.
	args = append(args, "-rw_timeout", "15000000", "-reconnect", "1", "-reconnect_on_network_error", "1", "-reconnect_delay_max", "5")
	if startSec > 0 {
		args = append(args, "-ss", strconv.Itoa(startSec))
	}
	return append(args, "-i", m.url)
}

// resolveYTDLMedia asks yt-dlp for the direct URL and request headers of the
// format that the yt-dlp pipe downloads for pageURL.
func resolveYTDLMedia(parent context.Context, pageURL string) (*ytdlMedia, error) {
	if _, err := ytdlbin.LookPath(); err != nil {
		return nil, ytdlbin.NotFoundError(err)
	}
	ctx, cancel := context.WithTimeout(parent, ytdlPipeTimeout)
	defer cancel()
	args := []string{
		"-f", ytdlAudioFormat,
		"--no-playlist",
		// No --no-warnings: the warnings explain a persistent 403, as on the
		// pipe, and the log keeps them while the error shows the fatal line.
		"--quiet",
		"--socket-timeout", "15",
		// --print implies --simulate, but a --no-simulate in the user's
		// yt-dlp config would make the resolve download the media.
		"--simulate",
		"--print", "duration",
		"--print", "urls",
		"--print", "%(http_headers)j",
	}
	args, cleanup, err := appendYTDLCookieArgs(args, pageURL)
	defer cleanup()
	if err != nil {
		return nil, fmt.Errorf("yt-dlp cookies: %w", err)
	}
	// "--" stops yt-dlp parsing pageURL as a flag, as in probeYTDLDuration.
	args = append(args, "--", pageURL)
	cmd := ytdlbin.CommandContext(ctx, args...)
	cmd.WaitDelay = 3 * time.Second
	var stderr limitedBuffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("timed out after %v: %w", ytdlPipeTimeout, err)
		}
		trimmed := strings.TrimSpace(stderr.String())
		if parent.Err() != nil {
			// A superseded start or seek, not a failure of the page.
			applog.Debug("yt-dlp resolve: %v: %s", err, trimmed)
		} else {
			applog.Error("yt-dlp resolve: %v: %s", err, trimmed)
		}
		// The pipe classifies the same error type, so a fatal 403 still goes
		// on to its retries and a 403 in a warning does not.
		return nil, &ytdlExitError{cause: err, diagnostic: ytdlFatalDiagnostic(trimmed)}
	}
	return parseYTDLMedia(string(out))
}

// isPermanentYTDLError reports whether a failed resolve already answers for
// the page. The resolve runs the same extraction as the yt-dlp pipe, with the
// same format selector and cookies, so when yt-dlp itself fails (a dead or
// private video, a bot wall, a timeout) the pipe would fail the same way. The
// caller reports the error instead of running yt-dlp again. Two failures still
// go to the pipe: a 403, which the pipe retries, and a yt-dlp that did not run,
// which the pipe reports with an install hint.
func isPermanentYTDLError(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && !isTransientYTDL403(err)
}

// parseYTDLMedia reads the output of `--print duration --print urls --print
// %(http_headers)j`: the duration in seconds ("NA" when unknown), one URL
// line, then the headers as a JSON object. A format with separate video and
// audio prints more than one URL and is not direct. An HLS URL, the only
// format of a live stream, is direct: ffmpeg fetches its segments itself.
func parseYTDLMedia(out string) (*ytdlMedia, error) {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 {
		return nil, errNoDirectYTDLMedia
	}
	var duration time.Duration
	if secs, err := strconv.ParseFloat(strings.TrimSpace(lines[0]), 64); err == nil && secs > 0 {
		duration = time.Duration(secs * float64(time.Second))
	}
	lines = lines[1:]
	u, err := url.Parse(strings.TrimSpace(lines[0]))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, errNoDirectYTDLMedia
	}
	var headers map[string]string
	if err := json.Unmarshal([]byte(lines[1]), &headers); err != nil {
		return nil, fmt.Errorf("yt-dlp headers: %w", err)
	}

	m := &ytdlMedia{url: u.String(), duration: duration}
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		v := headers[k]
		// A CR or LF would split the header block that ffmpeg sends.
		if strings.ContainsAny(k+v, "\r\n") {
			continue
		}
		if strings.EqualFold(k, "User-Agent") {
			m.userAgent = v
			continue
		}
		b.WriteString(k + ": " + v + "\r\n")
	}
	m.headers = b.String()
	if exp, err := strconv.ParseInt(u.Query().Get("expire"), 10, 64); err == nil && exp > 0 {
		m.expires = time.Unix(exp, 0)
	}
	// dur carries milliseconds, where yt-dlp rounds the duration to seconds.
	if secs, err := strconv.ParseFloat(u.Query().Get("dur"), 64); err == nil && secs > 0 {
		m.length = time.Duration(math.Round(secs*1000)) * time.Millisecond
	}
	return m, nil
}

// directSeekPage reports whether a seek may read the direct media URL of
// pageURL. Only YouTube and YouTube Music pages qualify. Other yt-dlp sites
// keep the pipe: Mixcloud, for one, limits seeking on its own player, and the
// pipe discards input up to the target as its docs describe.
func directSeekPage(pageURL string) bool {
	return playlist.IsYouTubeURL(pageURL) || playlist.IsYouTubeMusicURL(pageURL)
}

// buildYTDLSeekPipeline restarts the yt-dlp page of cur at startSec. When the
// direct media URL is known, or can be resolved, ffmpeg reads it from the
// offset: a later seek then costs one ffmpeg start instead of a full yt-dlp
// run plus a download from the start of the track up to the offset. It falls
// back to the yt-dlp pipe when the page has no direct format or the direct
// read fails. A kept URL that fails, for example after it expired, is resolved
// again on the next seek. A URL that fails right after it was resolved stops
// the direct reads for this track, so a seek never pays for a resolve, a
// failed read and the pipe each time. A permanent resolve error fails the seek
// without running yt-dlp again.
func (p *Player) buildYTDLSeekPipeline(cur *trackPipeline, startSec int) (*trackPipeline, error) {
	media, noDirect := cur.ytdlMedia, cur.ytdlNoDirect || !directSeekPage(cur.path)
	fresh := false
	if !noDirect && !media.usable(time.Now()) {
		var err error
		media, err = resolveYTDLMedia(context.Background(), cur.path)
		if isPermanentYTDLError(err) {
			return nil, err
		}
		noDirect = errors.Is(err, errNoDirectYTDLMedia)
		fresh = media != nil
	}
	if media != nil {
		if tp, err := p.buildYTDLDirectPipeline(context.Background(), cur.path, media, startSec); err == nil {
			return tp, nil
		}
		noDirect = fresh
	}
	tp, err := p.buildYTDLPipeline(cur.path, startSec)
	if err != nil {
		return nil, err
	}
	tp.ytdlNoDirect = noDirect
	return tp, nil
}

// buildYTDLDirectSource starts a YouTube page at 0 from its direct media URL,
// so the pipeline holds the URL from the start and the first seek needs no
// yt-dlp run. It costs the same single yt-dlp run as the pipe, and that run
// also reports the duration, so no separate probe runs. It falls back to the
// pipe as buildYTDLSeekPipeline does, and also returns a permanent resolve
// error without running yt-dlp again. When stale reports true, it cancels the
// setup as buildYTDLPipeSource does.
func (p *Player) buildYTDLDirectSource(pageURL string, knownDuration time.Duration, probe bool, stale func() bool) (*trackPipeline, error) {
	if stale != nil && stale() {
		return nil, errSourceSuperseded
	}
	ctx, cancel := staleContext(stale)
	defer cancel()
	superseded := func() bool { return ctx.Err() != nil || (stale != nil && stale()) }

	media, err := resolveYTDLMedia(ctx, pageURL)
	if superseded() {
		return nil, errSourceSuperseded
	}
	if isPermanentYTDLError(err) {
		return nil, err
	}
	noDirect := errors.Is(err, errNoDirectYTDLMedia)
	var duration time.Duration
	if media != nil {
		tp, directErr := p.buildYTDLDirectPipeline(ctx, pageURL, media, 0)
		if superseded() {
			if tp != nil {
				tp.close()
			}
			return nil, errSourceSuperseded
		}
		if directErr == nil {
			tp.knownDuration = cmp.Or(knownDuration, media.duration)
			return tp, nil
		}
		// A URL that fails right after its resolve would fail on a seek too.
		noDirect, duration = true, media.duration
	}

	// No direct URL, or its read failed: play the pipe.
	tp, err := p.buildYTDLPipeSource(pageURL, knownDuration, probe && duration == 0, stale)
	if err != nil {
		return nil, err
	}
	tp.ytdlNoDirect = noDirect
	// The pipe may already hold a known or probed duration.
	tp.knownDuration = cmp.Or(tp.knownDuration, duration)
	return tp, nil
}

// buildYTDLDirectPipeline starts ffmpeg on the direct media URL of pageURL at
// startSec and waits for its first audio, as buildYTDLPipeline does for the
// pipe.
func (p *Player) buildYTDLDirectPipeline(ctx context.Context, pageURL string, media *ytdlMedia, startSec int) (*trackPipeline, error) {
	if err := requireFFmpeg(); err != nil {
		return nil, err
	}
	decoder := &ffmpegPipeStreamer{}
	format, err := initFFmpegPipeArgs(&decoder.ffmpegPipe, media.inputArgs(startSec), nil, p.sr, p.bitDepth)
	if err != nil {
		return nil, err
	}
	decoder.minFrames = int64(format.SampleRate.N(media.remaining(startSec)))
	if err := decoder.waitForAudioBytesContext(ctx, 1, ytdlPipeTimeout); err != nil {
		_ = decoder.Close()
		return nil, err
	}
	return p.prefetchNetworkPipeline(&trackPipeline{
		decoder:      decoder,
		stream:       decoder,
		format:       format,
		seekable:     false,
		path:         pageURL,
		ytdlSeek:     true,
		ytdlMedia:    media,
		streamOffset: time.Duration(startSec) * time.Second,
	}, true), nil
}

// noteYTDLDirectFailure records the page of tp when tp read its direct media
// URL and the read failed, so the next start of that page uses the pipe. The
// page stays recorded until the direct read of another page fails: a page
// that failed once plays as it did before the direct reads existed.
func (p *Player) noteYTDLDirectFailure(tp *trackPipeline) {
	if tp.ytdlMedia == nil || tp.streamErr() == nil {
		return
	}
	p.mu.Lock()
	p.ytdlDirectFailed = tp.path
	p.mu.Unlock()
}

// ytdlDirectFailedFor reports whether the direct read of pageURL failed
// mid-track.
func (p *Player) ytdlDirectFailedFor(pageURL string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ytdlDirectFailed == pageURL
}
