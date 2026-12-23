package player

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopxl/beep/v2"

	"github.com/bjarneo/cliamp/internal/audioinfo"
)

// pipelineMeta stores inline metadata reported by one pipeline so only the
// active pipeline updates Player.streamTitle.
type pipelineMeta struct {
	latest atomic.Value // stores string
	icy    atomic.Bool  // inline ICY metadata has arrived
}

// trackPipeline bundles a decoded track's resources.
type trackPipeline struct {
	decoder         beep.StreamSeekCloser // raw decoder (for Position/Duration/Seek)
	stream          beep.Streamer         // decoder + optional resample (fed to gapless)
	format          beep.Format
	seekable        bool
	knownDuration   time.Duration // metadata duration hint (0 = unknown); used when decoder.Len()==0
	decodedDuration time.Duration // decoder length captured before background prefetch starts

	contentLength int64         // Content-Length from the initial HTTP response
	path          string        // original local path or URL
	streamOffset  time.Duration // playback origin for yt-dlp seek-by-restart

	// ytdlSeek is true for a yt-dlp page. A seek then starts a new ffmpeg on the
	// direct media URL, or a new yt-dlp pipe whose ffmpeg skips the audio before
	// the target. See buildYTDLSeekPipeline.
	ytdlSeek bool

	// ytdlMedia is the direct media URL of a yt-dlp page, kept so a seek can
	// restart ffmpeg at the offset without running yt-dlp again. It is set
	// when the pipeline reads that URL, and nil when it plays the yt-dlp pipe.
	// ytdlNoDirect records that the page has no usable direct format, so later
	// seeks skip the resolve.
	ytdlMedia    *ytdlMedia
	ytdlNoDirect bool

	// Network byte counter — incremented by countingReader for HTTP streams.
	// nil for local files.
	bytesRead *atomic.Int64

	// gaplessToken identifies this pipeline while it is registered as the
	// pending gapless stream. Delayed transition callbacks use it to avoid
	// clobbering a newer manual selection.
	gaplessToken uint64

	live bool

	// meta tracks inline ICY or Vorbis titles for this pipeline.
	meta *pipelineMeta

	// sourceInterrupt unblocks an underlying source process such as ssh.
	sourceInterrupt func()

	// replayGainDB is the gain applied to this track, and replayGainFrom the
	// value it came from; "" when none was applied.
	replayGainDB   float64
	replayGainFrom string

	// download is the buffered HTTP download behind the pipeline, nil for
	// other sources. applyReplayGain reads the stream's tags from it.
	download *navBuffer

	// missedStart is the start position that the decoder could not seek to,
	// and missedErr is the error of that seek. The track then plays from its
	// beginning.
	missedStart time.Duration
	missedErr   error

	// livePrefetch is set when stream is a livePrefetchStreamer. Only its fill
	// goroutine uses the decoder then, and close() stops that goroutine. It is
	// nil for a streamer from a StreamerFactory, which has its own buffer.
	livePrefetch *livePrefetchStreamer
}

// positionAndDuration is the clock of the pipeline. Without a prefetch, the
// caller holds the speaker lock, so the audio goroutine cannot move the decoder
// during the read. A prefetch reports the audio that the speaker took from it.
// The length of a file comes from its decoder. For a stream without a
// Content-Length, the metadata duration comes first.
func (tp *trackPipeline) positionAndDuration() (time.Duration, time.Duration) {
	if tp.livePrefetch != nil {
		dur := tp.decoderDuration()
		if tp.knownDuration > 0 && (dur <= 0 || !tp.seekable && tp.contentLength <= 0) {
			dur = tp.knownDuration
		}
		return tp.livePrefetch.Position() + tp.streamOffset, dur
	}
	pos := framesToDuration(int64(tp.decoder.Position()), tp.format.SampleRate) + tp.streamOffset
	if n := tp.decoder.Len(); n > 0 {
		return pos, framesToDuration(int64(n), tp.format.SampleRate)
	}
	return pos, tp.knownDuration
}

// decoderDuration is the length of the decoder, or 0 when it is unknown. While
// a prefetch uses the decoder, only an atomic clock gives the present length.
// The length of another decoder does not change.
func (tp *trackPipeline) decoderDuration() time.Duration {
	if _, ok := tp.decoder.(atomicClock); !ok && tp.livePrefetch != nil {
		return tp.decodedDuration
	}
	return framesToDuration(int64(tp.decoder.Len()), tp.format.SampleRate)
}

// countingReader wraps an io.ReadCloser and atomically counts bytes read.
type countingReader struct {
	inner io.ReadCloser
	count *atomic.Int64
}

func (cr *countingReader) Read(p []byte) (int, error) {
	n, err := cr.inner.Read(p)
	cr.count.Add(int64(n))
	return n, err
}

func (cr *countingReader) Close() error {
	return cr.inner.Close()
}

func (cr *countingReader) interrupt() {
	if intr, ok := cr.inner.(interface{ interrupt() }); ok {
		intr.interrupt()
	}
}

// close releases the pipeline's resources. Behind a prefetch, a read of a file
// on a dead network share can hang, and the close of that file then waits for
// the read. close leaves both to a goroutine after prefetchCloseWait.
func (tp *trackPipeline) close() {
	if tp.livePrefetch == nil {
		if tp.decoder != nil {
			tp.decoder.Close()
		}
		return
	}
	tp.livePrefetch.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		tp.decoder.Close()
		<-tp.livePrefetch.fillDone
	}()
	select {
	case <-done:
	case <-time.After(prefetchCloseWait):
	}
}

// streamErr is the error of the stream, for example a dropped connection. A
// live prefetch reports it once the audio it buffered has played.
func (tp *trackPipeline) streamErr() error {
	if tp.livePrefetch != nil {
		return tp.livePrefetch.Err()
	}
	return tp.decoder.Err()
}

// interrupt unblocks a pipe decoder without waiting for its process, or a
// custom streamer that implements Interrupter. It is safe to call before
// speaker.Lock; close reaps the interrupted process later.
func (tp *trackPipeline) interrupt() {
	switch decoder := tp.decoder.(type) {
	case interface{ interrupt() }:
		decoder.interrupt()
	case Interrupter:
		decoder.Interrupt()
	}
	if tp.sourceInterrupt != nil {
		tp.sourceInterrupt()
	}
}

// setKnownDuration stores the metadata duration hint and fills missing frame
// counts on seekable ffmpeg decoders so Len and seeking keep working.
func (tp *trackPipeline) setKnownDuration(d time.Duration) {
	if d <= 0 {
		return
	}
	tp.knownDuration = d
	switch s := tp.decoder.(type) {
	case *navFFmpegStreamer:
		if s.total.Load() == 0 {
			s.total.CompareAndSwap(0, durationToFrames(d, int(s.sr)))
		}
	case *localFFmpegStreamer:
		if s.total.Load() == 0 {
			s.total.CompareAndSwap(0, durationToFrames(d, int(s.sr)))
		}
	}
}

// closePipelines closes one or more pipelines that are no longer in use. It
// closes them at the same time, so 2 sources that hang take 1 prefetchCloseWait.
func closePipelines(ps ...*trackPipeline) {
	var closes sync.WaitGroup
	for _, tp := range ps {
		if tp != nil {
			closes.Go(tp.close)
		}
	}
	closes.Wait()
}

// prefetchNetworkPipeline decodes a stream that cannot seek ahead of the
// speaker callback.
func (p *Player) prefetchNetworkPipeline(tp *trackPipeline) *trackPipeline {
	tp.decodedDuration = tp.decoderDuration()
	tp.livePrefetch = newLivePrefetchStreamer(tp.stream, p.sr, p.speakerRead())
	tp.stream = tp.livePrefetch
	return tp
}

// prefetchFile decodes a local file or a download ahead of the speaker callback.
// The callback holds the speaker lock, so a read of a dead network share there
// holds up each caller that needs the lock. The prefetch starts at the position
// of the decoder, and prefetchFile waits for its first audio.
func (p *Player) prefetchFile(tp *trackPipeline) {
	at, _ := tp.positionAndDuration()
	tp.decodedDuration = tp.decoderDuration()
	tp.livePrefetch = newFilePrefetchStreamer(tp.stream, p.sr, p.speakerRead(), at)
	tp.stream = tp.livePrefetch
	tp.livePrefetch.waitReady()
}

// bufferedPipeline decodes a progressive navBuffer download through ffmpeg.
// ffmpeg reads from the buffer through stdin and produces PCM as soon as the
// first frames arrive, so playback does not wait for the full download.
// navFFmpegStreamer.Seek restarts ffmpeg from the buffered header with a time
// offset, so a seek needs no HTTP reconnect. An MP4 file with its moov box
// after its audio cannot play from a pipe, so decodeDownloaded plays it after
// the download. stale is as in decodeDownloaded.
func (p *Player) bufferedPipeline(path string, nb *navBuffer, contentLen int64, stale func() bool) (*trackPipeline, error) {
	// The server can keep the first bytes back, so a stale start ends the read.
	ctx, stop := staleContext(stale)
	head := nb.newReader()
	context.AfterFunc(ctx, func() { _ = head.Close() })
	mdatFirst := readMdatFirst(head)
	stop()

	var decoder beep.StreamSeekCloser
	var format beep.Format
	var err error
	if mdatFirst {
		decoder, format, err = decodeDownloaded(nb, p.sr, p.bitDepth, stale)
	} else {
		decoder, format, err = decodeNavFFmpeg(nb, p.sr, p.bitDepth)
	}
	if err != nil {
		nb.Close()
		return nil, fmt.Errorf("decode source: %w", err)
	}
	return &trackPipeline{
		decoder:       decoder,
		stream:        decoder,
		format:        format,
		seekable:      true,
		path:          path,
		bytesRead:     &nb.bytesIn,
		contentLength: contentLen,
		download:      nb,
	}, nil
}

// ffmpegURLPipeline lets ffmpeg open path by URL and waits for the first PCM.
// The pipeline cannot seek. live marks an ICY radio response. The end of ctx
// ends the wait.
func (p *Player) ffmpegURLPipeline(ctx context.Context, path string, live bool) (*trackPipeline, error) {
	decoder, format, err := decodeFFmpegStream(path, p.sr, p.bitDepth)
	if err != nil {
		return nil, err
	}
	if err := decoder.waitForInitialAudio(ctx, ffmpegPipeTimeout); err != nil {
		return nil, err
	}
	return p.prefetchNetworkPipeline(&trackPipeline{
		decoder: decoder,
		stream:  decoder,
		format:  format,
		path:    path,
		live:    live,
	}), nil
}

// localFFmpegPipeline streams a local file through ffmpeg, so playback starts
// at once instead of after the whole file is decoded to memory. A seek
// restarts ffmpeg with -ss.
func (p *Player) localFFmpegPipeline(path string) (*trackPipeline, error) {
	decoder, format, err := decodeFFmpegLocal(path, p.sr, p.bitDepth)
	if err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	return &trackPipeline{
		decoder:  decoder,
		stream:   decoder, // decodeFFmpegLocal outputs at the target sample rate
		format:   format,
		seekable: true,
		path:     path,
	}, nil
}

// buildSource opens path on the pipeline that its source needs. It is the one
// place that routes a path. A page URL that the yt-dlp matcher claims plays
// through the yt-dlp | ffmpeg chain, which starts at 0. Any other path goes
// through buildPipeline and starts at offset when its decoder can seek.
// knownDuration is the metadata duration (use 0 if unknown). With
// probeDuration, a yt-dlp source with no known duration asks yt-dlp for one.
// stale reports that a newer request replaced this one. A nil stale never
// does.
func (p *Player) buildSource(path string, knownDuration, offset time.Duration, probeDuration bool, stale func() bool) (*trackPipeline, error) {
	if p.isYTDLURL(path) {
		return p.buildYTDLSource(path, knownDuration, probeDuration, stale)
	}
	tp, err := p.buildPipeline(path, knownDuration, stale)
	if err != nil {
		if stale != nil && stale() {
			return nil, errSourceSuperseded
		}
		return nil, fmt.Errorf("play at %v: %w", offset, err)
	}
	p.applyReplayGain(tp, stale)
	tp.setKnownDuration(knownDuration)
	if offset > 0 && tp.seekable {
		if err := tp.startAt(offset, stale); err != nil {
			tp.close()
			return nil, fmt.Errorf("play at %v: %w", offset, err)
		}
	}
	if tp.seekable && p.matchCustomURI(path) == nil {
		p.prefetchFile(tp)
	}
	return tp, nil
}

// realTime reports whether the source delivers its audio only in real time.
func (tp *trackPipeline) realTime() bool {
	if tp == nil {
		return false
	}
	_, ok := tp.decoder.(RealTime)
	return ok
}

// startAt moves a new pipeline to offset. A failed seek starts the track from
// its beginning and does not refuse to play it. missedStart then keeps offset,
// so the caller does not take the low position for the place of the listener.
// startAt returns an error only when stale reports that a newer request
// replaced this one.
func (tp *trackPipeline) startAt(offset time.Duration, stale func() bool) error {
	sample := relativeSeekSample(tp, offset)
	if sample <= 0 {
		return nil
	}
	var err error
	if s, ok := tp.decoder.(*navFFmpegStreamer); ok {
		err = s.seekBeforeStart(sample, stale)
	} else {
		err = tp.decoder.Seek(sample)
	}
	if err == nil {
		return nil
	}
	if stale != nil && stale() {
		return errSourceSuperseded
	}
	tp.missedStart, tp.missedErr = offset, err
	return nil
}

// buildPipeline opens and decodes a track, returning a ready-to-play pipeline.
// bufferedPipeline, ffmpegURLPipeline and localFFmpegPipeline build the
// routes that more than one source type shares. knownDuration is the metadata
// duration (use 0 if unknown). stale is as in buildSource.
func (p *Player) buildPipeline(path string, knownDuration time.Duration, stale func() bool) (*trackPipeline, error) {
	// Custom URI schemes (e.g., spotify:track:xxx) are handled by a
	// registered StreamerFactory, bypassing normal file/HTTP decoding.
	if factory := p.matchCustomURI(path); factory != nil {
		if stale != nil && stale() {
			return nil, errSourceSuperseded
		}
		decoder, format, dur, err := factory(path)
		if err != nil {
			return nil, fmt.Errorf("custom streamer: %w", err)
		}
		s := resampled(p.resampleQuality, format.SampleRate, p.sr, decoder)
		return &trackPipeline{
			decoder:       decoder,
			stream:        s,
			format:        format,
			seekable:      true, // StreamerFactory returns beep.StreamSeekCloser — Seek() is supported
			knownDuration: dur,
		}, nil
	}

	// Custom URIs with a registered SourceResolver (e.g. tidal://track/123)
	// resolve to their actual bytes at play time, so short-lived signed URLs
	// are always fresh. Segment lists get a concatenating navBuffer; direct
	// URLs fall through to the normal HTTP handling below. A Buffered URL
	// takes the buffered route there without a URL matcher.
	buffered := false
	var refused, missing func(error) (string, error)
	ctx, stop := staleContext(stale)
	defer stop()
	if resolver := p.matchSourceResolver(path); resolver != nil {
		src, err := resolver(ctx, path)
		if err != nil && stale != nil && stale() {
			return nil, errSourceSuperseded
		}
		if err != nil {
			return nil, fmt.Errorf("resolve source: %w", err)
		}
		if src.Open != nil {
			nb, size, err := openNavBuffer(ctx, src.Open)
			if err != nil {
				return nil, fmt.Errorf("open provider stream: %w", err)
			}
			return p.bufferedPipeline(path, nb, size, stale)
		}
		if len(src.Segments) > 0 {
			nb, contentLen, err := newNavBufferSegments(ctx, src.Segments)
			if err != nil {
				return nil, fmt.Errorf("segment buffer: %w", err)
			}
			return p.bufferedPipeline(path, nb, contentLen, stale)
		}
		if src.URL == "" {
			return nil, fmt.Errorf("resolve source: empty result for %s", path)
		}
		path = src.URL
		buffered = src.Buffered
		refused, missing = src.Refused, src.Missing
	}

	remote := isURL(path)

	// Buffered HTTP tracks (e.g. Subsonic streams) download in the background
	// while they play. A Subsonic stream URL on a server with custom headers
	// takes this route: the download sends the headers, and ffmpeg never
	// gets the URL. Other URLs on that server keep their usual route.
	client, useBuffer := p.bufferedRoute(path, buffered)
	if remote && useBuffer {
		nb, contentLen, err := newNavBufferWith(ctx, client, path)
		var replace func(error) (string, error)
		switch downloadStatus(err) {
		case http.StatusUnauthorized, http.StatusForbidden:
			replace = refused
		case http.StatusNotFound:
			replace = missing
		}
		if replace != nil {
			if path, err = replace(err); err == nil {
				nb, contentLen, err = newNavBufferWith(ctx, client, path)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("buffer source: %w", err)
		}
		return p.bufferedPipeline(path, nb, contentLen, stale)
	}

	ext := formatExt(path)

	// HLS playlists must be opened by ffmpeg directly from the URL so it can
	// resolve relative chunklist/segment URIs and follow the live segment
	// window. Feeding the playlist bytes via stdin (the needsFFmpeg path below)
	// would strip the base URL and break relative segment resolution.
	if remote && isHLS(ext) {
		tp, err := p.ffmpegURLPipeline(ctx, path, false)
		if err != nil {
			return nil, fmt.Errorf("open hls: %w", err)
		}
		return tp, nil
	}

	if isSSH(path) && !PlaysOverSSH(path) {
		// SSH streams with ffmpeg-required formats cannot be decoded: ffmpeg
		// expects a local file path or HTTP URL, not ssh:// pipes.
		return nil, fmt.Errorf("SSH streaming does not support %s format (requires ffmpeg)", ext)
	}

	// Gate inline metadata updates so only the active pipeline changes streamTitle.
	var meta *pipelineMeta
	var onTitle, onMeta func(string)
	if remote {
		meta = &pipelineMeta{}
		onTitle = func(title string) {
			meta.latest.Store(title)
			p.setStreamTitleFor(meta, title)
		}
		onMeta = func(title string) {
			meta.icy.Store(true)
			onTitle(title)
		}
	}
	src, err := openSource(ctx, path, onMeta)
	if err != nil {
		return nil, fmt.Errorf("open source: %w", err)
	}
	if src.cancel != nil {
		// The server can also hang in the tag or the header of the file.
		defer context.AfterFunc(ctx, src.cancel)()
	}

	// A finite HTTP source is a file, not a broadcast, so it belongs on the
	// buffered pipeline where it can be seeked. The response itself is the only
	// reliable signal: podcast CDNs rewrite enclosure URLs per request, with
	// tracking prefixes and signed parameters, so a URL cannot be recognized
	// from one play to the next.
	//
	// The headers have arrived but no audio has been read, so the download goes
	// on with this response. It leaves the stallReader out, because a reader of
	// the buffer has its own time limit.
	if resp, ok := src.body.(*stallReader); ok && !src.live && src.contentLength > 0 && ffmpegAvailable() {
		nb, err := downloadNavBuffer(resp.rc, src.contentLength, resp.cancel)
		if err != nil {
			return nil, fmt.Errorf("buffer source: %w", err)
		}
		return p.bufferedPipeline(path, nb, src.contentLength, stale)
	}

	rc := src.body
	var sourceInterrupt func()
	if intr, ok := src.body.(interface{ interrupt() }); ok {
		sourceInterrupt = intr.interrupt
	}

	// Wrap HTTP streams with a counting reader for network stats.
	var byteCounter *atomic.Int64
	if remote {
		byteCounter = new(atomic.Int64)
		rc = &countingReader{inner: rc, count: byteCounter}
	}

	// Determine format: prefer URL extension, fall back to Content-Type.
	if remote && ext == ".mp3" && src.contentType != "" {
		if ctExt := extFromContentType(src.contentType); ctExt != "" {
			ext = ctExt
		}
	}

	// A station starts a new OGG stream for each song, and so does a recording
	// of it. The chained decoder goes on across these boundaries instead of
	// stopping at EOS. If Vorbis init fails (e.g. OggFLAC or OggOpus), fall back
	// to ffmpeg, which cannot open an SSH source.
	file, local := rc.(*os.File)
	if ext == ".ogg" && (!local || audioinfo.ChainedOgg(file)) {
		// Vorbis comments are not inline ICY metadata. A known duration
		// identifies a file, as for the ffmpeg pipe below.
		tp, err := p.buildChainedOggPipeline(rc, src.live && knownDuration <= 0, onTitle)
		if err != nil && isSSH(path) {
			return nil, fmt.Errorf("decode ssh: %w", err)
		}
		if err != nil {
			// buildChainedOggPipeline has closed rc.
			if local {
				return p.localFFmpegPipeline(path)
			}
			tp, err := p.ffmpegURLPipeline(ctx, path, src.live)
			if err != nil {
				return nil, fmt.Errorf("decode: %w", err)
			}
			return tp, nil
		}
		tp.bytesRead = byteCounter
		tp.contentLength = src.contentLength
		tp.path = path
		tp.live = src.live
		tp.meta = meta
		tp.sourceInterrupt = sourceInterrupt
		return p.prefetchNetworkPipeline(tp), nil
	}

	// Probe MP3 streams once for gapless metadata and low-rate MPEG-2/2.5
	// frames. go-mp3 miscomputes padded MPEG-2 frame sizes and outputs garbled
	// audio without erroring, so such a stream needs ffmpeg. Route the other
	// low-rate MP3s through ffmpeg when available while keeping go-mp3 as
	// fallback when ffmpeg is absent. An unknown extension plays as MP3.
	var probedMP3 *mp3Probe
	useFFmpeg := needsFFmpeg(ext)
	if !useFFmpeg && (ext == ".mp3" || !isKnownAudioExt(ext)) {
		var probe mp3Probe
		rc, probe = probeMP3(rc)
		probedMP3 = &probe
		if probe.misread || (probe.lowRate && ffmpegAvailable()) {
			useFFmpeg = true
		}
	}

	// For HTTP streams that need ffmpeg (e.g. AAC+ or MPEG-2 MP3), use the
	// streaming pipe decoder so playback starts immediately instead of
	// buffering the entire (potentially infinite) stream. Feed ffmpeg from the
	// existing reader chain via stdin rather than handing it the URL: this
	// keeps the ICY metadata reader attached so live radio StreamTitle parsing
	// works for ffmpeg-decoded streams.
	if remote && useFFmpeg {
		// A duration identifies a finite HTTP source even when the server also
		// sends ICY headers. Its clean EOF must remain an ordinary track end.
		// The decoder gets this before the prefetch starts to read it.
		decoder, format, err := decodeFFmpegPipeStream(rc, p.sr, p.bitDepth, src.live && knownDuration <= 0)
		if err != nil {
			rc.Close()
			return nil, fmt.Errorf("decode: %w", err)
		}
		if err := decoder.waitForInitialAudio(ctx, ffmpegPipeTimeout); err != nil {
			return nil, fmt.Errorf("decode: %w", err)
		}
		return p.prefetchNetworkPipeline(&trackPipeline{
			decoder:         decoder,
			stream:          decoder,
			format:          format,
			path:            path,
			bytesRead:       byteCounter,
			contentLength:   src.contentLength,
			live:            src.live,
			meta:            meta,
			sourceInterrupt: sourceInterrupt,
		}), nil
	}

	if useFFmpeg {
		if isSSH(path) {
			decoder, format, err := decodeFFmpegPipeStream(rc, p.sr, p.bitDepth, false)
			if err != nil {
				rc.Close()
				return nil, fmt.Errorf("decode ssh: %w", err)
			}
			if err := decoder.waitForInitialAudio(ctx, ffmpegPipeTimeout); err != nil {
				return nil, fmt.Errorf("decode ssh: %w", err)
			}
			return p.prefetchNetworkPipeline(&trackPipeline{
				decoder:         decoder,
				stream:          decoder,
				format:          format,
				path:            path,
				sourceInterrupt: sourceInterrupt,
			}), nil
		}
		rc.Close()
		return p.localFFmpegPipeline(path)
	}

	var (
		decoder beep.StreamSeekCloser
		format  beep.Format
	)
	if probedMP3 != nil {
		decoder, format, err = decodeMP3WithGapless(rc, probedMP3.gapless)
	} else {
		decoder, format, err = decodeWithExt(rc, ext)
	}
	if err != nil {
		rc.Close()
		if remote {
			tp, err := p.ffmpegURLPipeline(ctx, path, src.live)
			if err != nil {
				return nil, fmt.Errorf("decode: %w", err)
			}
			return tp, nil
		}
		if isSSH(path) {
			return nil, fmt.Errorf("decode ssh: %w", err)
		}
		// Native local decoder failed (e.g., IEEE float WAV). Fall back to a
		// streaming ffmpeg process, which handles more formats without buffering
		// the whole decoded track in memory.
		return p.localFFmpegPipeline(path)
	}

	// The native decoders play the first 2 channels of a surround file and drop
	// the others. ffmpeg mixes all channels to stereo, but it cannot open an SSH
	// source. The native decoder stays when ffmpeg fails.
	if format.NumChannels > 2 && !isSSH(path) {
		var tp *trackPipeline
		if remote {
			tp, err = p.ffmpegURLPipeline(ctx, path, src.live)
		} else {
			tp, err = p.localFFmpegPipeline(path)
		}
		if err == nil {
			tp.setKnownDuration(framesToDuration(int64(decoder.Len()), format.SampleRate))
			_ = decoder.Close()
			return tp, nil
		}
	}

	// Native HTTP and SSH streams read from non-seekable pipes.
	seekable := !remote && !isSSH(path)

	s := resampled(p.resampleQuality, format.SampleRate, p.sr, decoder)

	tp := &trackPipeline{
		decoder:         decoder,
		stream:          s,
		format:          format,
		seekable:        seekable,
		path:            path,
		bytesRead:       byteCounter,
		contentLength:   src.contentLength,
		live:            src.live,
		meta:            meta,
		sourceInterrupt: sourceInterrupt,
	}

	if seekable {
		return tp, nil
	}
	return p.prefetchNetworkPipeline(tp), nil
}

// buildChainedOggPipeline creates a pipeline with a chainedOggStreamer for
// Icecast OGG/Vorbis radio streams and their recordings. It re-initializes the
// decoder at each logical bitstream boundary. live is false for a file, which
// ends with its last bitstream.
func (p *Player) buildChainedOggPipeline(rc io.ReadCloser, live bool, onMeta func(string)) (*trackPipeline, error) {
	cs, format, err := newChainedOggStreamer(rc, p.sr, p.resampleQuality, onMeta)
	if err != nil {
		rc.Close()
		return nil, fmt.Errorf("decode chained ogg: %w", err)
	}
	cs.live = live

	decoder := &nativeDecoder{StreamSeekCloser: cs}
	return &trackPipeline{
		decoder:  decoder,
		stream:   decoder, // already resampled internally if needed
		format:   format,
		seekable: false,
	}, nil
}
