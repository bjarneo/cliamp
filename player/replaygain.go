package player

import (
	"bytes"
	"math"
	"sync"

	"github.com/gopxl/beep/v2"

	"github.com/bjarneo/cliamp/internal/replaygain"
	"github.com/bjarneo/cliamp/internal/tags"
)

// replayGainState is the player's normalisation setting.
type replayGainState struct {
	mu     sync.Mutex
	mode   string
	preamp float64
}

// SetReplayGain sets the normalisation mode ("off", "track" or "album") and the
// preamp in dB. It applies from the next track that starts or is preloaded.
func (p *Player) SetReplayGain(mode string, preampDB float64) {
	p.replayGain.mu.Lock()
	defer p.replayGain.mu.Unlock()
	p.replayGain.mode, p.replayGain.preamp = mode, preampDB
}

// applyReplayGain scales a freshly built pipeline by its track's ReplayGain,
// read from the tags at the head of a buffered stream or from a local file.
// The gain belongs to the pipeline, so a gapless transition changes it on the
// first sample of the next track. stale is as in buildSource.
func (p *Player) applyReplayGain(tp *trackPipeline, stale func() bool) {
	p.replayGain.mu.Lock()
	mode, preamp := p.replayGain.mode, p.replayGain.preamp
	p.replayGain.mu.Unlock()

	if mode == "" || mode == replaygain.ModeOff {
		return
	}
	var v replaygain.Values
	if d, ok := tp.decoder.(*localFFmpegStreamer); ok && tp.download != nil {
		// An MP4 file with its audio first plays from the complete
		// download, and its tags follow the audio.
		v = replaygain.ReadFile(d.path)
	} else if tp.download != nil {
		v = streamReplayGain(tp.download, stale)
	} else if !isURL(tp.path) {
		v = replaygain.ReadFile(tp.path)
	}
	db, used, ok := v.GainFrom(mode, preamp)
	if !ok {
		return
	}
	tp.replayGainDB, tp.replayGainFrom = db, used
	if db != 0 {
		tp.stream = &gainStreamer{s: tp.stream, gain: math.Pow(10, db/20)}
	}
}

// ReplayGainMode returns the normalisation mode.
func (p *Player) ReplayGainMode() string {
	p.replayGain.mu.Lock()
	defer p.replayGain.mu.Unlock()
	return p.replayGain.mode
}

// ReplayGainApplied reports the gain applied to the current track and the
// value it came from, ModeTrack or ModeAlbum; used is "" when the track plays
// without one.
func (p *Player) ReplayGainApplied() (db float64, used string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.current == nil {
		return 0, ""
	}
	return p.current.replayGainDB, p.current.replayGainFrom
}

// gainStreamer applies a fixed linear gain.
type gainStreamer struct {
	s    beep.Streamer
	gain float64
}

func (g *gainStreamer) Stream(samples [][2]float64) (int, bool) {
	n, ok := g.s.Stream(samples)
	for i := range n {
		samples[i][0] *= g.gain
		samples[i][1] *= g.gain
	}
	return n, ok
}

func (g *gainStreamer) Err() error { return g.s.Err() }

// Reset clears the resampler behind the gain, so a seek leaves no old samples.
func (g *gainStreamer) Reset() {
	if r, ok := g.s.(interface{ Reset() }); ok {
		r.Reset()
	}
}

// streamHeadSize is how much of a stream streamReplayGain reads when the
// format does not say where its tags end.
const streamHeadSize = 64 << 10

// streamTagLimit caps the tag section streamReplayGain waits for. A tag
// larger than this, such as one carrying very large cover art, is skipped.
const streamTagLimit = 16 << 20

// streamReplayGain reads the ReplayGain tags at the start of a downloading
// stream. ID3v2, FLAC, Ogg and MP4 state where their tags end. Those bytes
// come before the first audio frame, so the decoder needs them too. A stream
// of another format, or an MP4 stream whose moov box does not end within
// streamTagLimit, gives the values in its first streamHeadSize bytes. An MP4
// file with its audio first gives no values here: applyReplayGain reads its
// tags from the complete download. The wait ends without values when stale
// reports true.
func streamReplayGain(nb *navBuffer, stale func() bool) replaygain.Values {
	ctx, stop := staleContext(stale)
	defer stop()
	cancel := ctx.Done()
	size := streamHeadSize
	head := readStream(nb, 0, 10, cancel)
	switch {
	case len(head) == 10 && string(head[:3]) == "ID3":
		// ID3v2 header: the tag size is a 28-bit syncsafe integer, plus
		// a 10-byte footer when flag 0x10 is set.
		size = 10 + (int(head[6])<<21 | int(head[7])<<14 | int(head[8])<<7 | int(head[9]))
		if head[5]&0x10 != 0 {
			size += 10
		}
	case len(head) >= 4 && string(head[:4]) == "fLaC":
		size = flacMetadataSize(nb, cancel)
	case len(head) >= 4 && string(head[:4]) == "OggS":
		size = oggCommentSize(nb, cancel)
	case len(head) >= 8 && string(head[4:8]) == "ftyp":
		// A moov box that does not end within the limit can still hold
		// its tags before its large track box, as in a long audiobook.
		if end := mp4MoovEnd(nb, cancel); end > 0 {
			size = end
		}
	}
	if size <= 0 || size > streamTagLimit {
		return replaygain.Values{}
	}
	m, err := tags.Read(bytes.NewReader(readStream(nb, 0, size, cancel)), false)
	if err != nil || m == nil {
		return replaygain.Values{}
	}
	return replaygain.FromTags(m.Raw())
}

// mp4MoovEnd walks the top-level MP4 boxes and returns where the moov box
// ends. The tags are in that box. It returns 0 when the mdat box comes first,
// when the stream ends first or when the size passes the limit.
func mp4MoovEnd(nb *navBuffer, cancel <-chan struct{}) int {
	for off := 0; off <= streamTagLimit; {
		h := readStream(nb, off, 16, cancel)
		boxSize, headerLen, ok := mp4BoxSize(h)
		// A size of 0 means that the box runs to the end of the file.
		if !ok || string(h[4:8]) == "mdat" || boxSize < headerLen || boxSize > streamTagLimit {
			return 0
		}
		off += int(boxSize)
		if string(h[4:8]) == "moov" && off <= streamTagLimit {
			return off
		}
	}
	return 0
}

// flacMetadataSize walks the FLAC metadata block headers and returns where the
// last block ends, or 0 when the stream ends first or the size passes the
// limit.
func flacMetadataSize(nb *navBuffer, cancel <-chan struct{}) int {
	for off := 4; off <= streamTagLimit; {
		h := readStream(nb, off, 4, cancel)
		if len(h) < 4 {
			return 0
		}
		off += 4 + (int(h[1])<<16 | int(h[2])<<8 | int(h[3]))
		if h[0]&0x80 != 0 {
			return off
		}
	}
	return 0
}

// oggCommentSize walks the Ogg page headers and returns where the page that
// completes the second packet ends, or 0 when the stream ends first or the
// size passes the limit. Vorbis and Opus keep their comments in that packet.
// It returns at least streamHeadSize, because in a file with several streams
// the comments can follow the other streams' first packets.
func oggCommentSize(nb *navBuffer, cancel <-chan struct{}) int {
	const headerSize = 27
	packets := 0
	for off := 0; off <= streamTagLimit; {
		h := readStream(nb, off, headerSize, cancel)
		if len(h) < headerSize || string(h[:4]) != "OggS" {
			return 0
		}
		segments := readStream(nb, off+headerSize, int(h[26]), cancel)
		if len(segments) < int(h[26]) {
			return 0
		}
		off += headerSize + len(segments)
		for _, s := range segments {
			off += int(s)
			// A segment shorter than 255 bytes ends its packet.
			if s < 255 {
				packets++
			}
		}
		if packets >= 2 {
			return max(off, streamHeadSize)
		}
	}
	return 0
}

// readStream returns n bytes of the download from off, waiting for them, or
// fewer when the stream is shorter, the download fails or cancel closes.
func readStream(nb *navBuffer, off, n int, cancel <-chan struct{}) []byte {
	_ = nb.waitFor(int64(off+n), cancel)
	nb.readMu.Lock()
	defer nb.readMu.Unlock()
	buf := make([]byte, n)
	got, _ := nb.readAt(buf, int64(off), cancel)
	return buf[:got]
}
