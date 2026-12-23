package player

import (
	"errors"
	"io"
	"os"
	"strings"

	"github.com/gopxl/beep/v2"
	"github.com/jfreymuth/oggvorbis"
)

// Compile-time interface checks.
var (
	_ io.ReadCloser         = noCloseReader{}
	_ beep.StreamSeekCloser = (*chainedOggStreamer)(nil)
)

// noCloseReader wraps an io.Reader with a Close that is a no-op.
// This prevents the underlying HTTP body from being closed when we
// re-initialize the decoder for a new logical bitstream.
type noCloseReader struct{ io.Reader }

func (noCloseReader) Close() error { return nil }

// chainedOggStreamer handles chained OGG/Vorbis streams (e.g., Icecast radio).
// When the current decoder hits EOS (end of a logical bitstream), it
// re-initializes the vorbis decoder on the same underlying reader to
// continue with the next song — achieving seamless chain transitions.
//
// Unlike the beep/vorbis.Decode wrapper, this uses jfreymuth/oggvorbis
// directly so it can read Vorbis comment headers (TITLE, ARTIST) at each
// chain boundary and report them via the onMeta callback.
type chainedOggStreamer struct {
	rc              io.ReadCloser      // underlying HTTP body (stays open across chains)
	reader          *oggvorbis.Reader  // current logical bitstream
	raw             *rawVorbisStreamer // raw audio from reader
	format          beep.Format
	targetSR        beep.SampleRate
	resampleQuality int
	stream          beep.Streamer // raw or resampled (fed to gapless)
	onMeta          func(string)  // called with "Artist - Title" on chain
	live            bool          // a radio stream, whose end is a lost connection
	local           bool          // a local file, which can end inside a page
	err             error
}

func newChainedOggStreamer(rc io.ReadCloser, targetSR beep.SampleRate, resampleQuality int, onMeta func(string)) (_ *chainedOggStreamer, _ beep.Format, err error) {
	defer recoverDecoder(&err)
	reader, err := oggvorbis.NewReader(noCloseReader{rc})
	if err != nil {
		return nil, beep.Format{}, err
	}

	_, local := rc.(*os.File)
	cs := &chainedOggStreamer{
		rc:              rc,
		targetSR:        targetSR,
		resampleQuality: resampleQuality,
		onMeta:          onMeta,
		local:           local,
	}
	cs.initDecoder(reader)
	cs.notifyMeta()

	return cs, cs.format, nil
}

// vorbisBatchFrames is the number of frames of one read. Reader.Read decodes
// packets for as long as its buffer has room for the largest packet, which is
// 32 frames or more. A larger batch can therefore go past the last packet of a
// stream and use up the first page of the next song.
const vorbisBatchFrames = 32

type vorbisFloatReader interface {
	Read([]float32) (int, error)
}

// initDecoder sets up the raw decoder and resampler for a new logical bitstream.
func (cs *chainedOggStreamer) initDecoder(reader *oggvorbis.Reader) {
	cs.reader = reader
	cs.raw, cs.format = newRawVorbisStreamer(reader)
	cs.stream = resampled(cs.resampleQuality, cs.format.SampleRate, cs.targetSR, cs.raw)
}

// notifyMeta extracts ARTIST/TITLE from Vorbis comments and fires onMeta.
func (cs *chainedOggStreamer) notifyMeta() {
	if cs.onMeta == nil {
		return
	}
	title := vorbisCommentTitle(cs.reader.CommentHeader().Comments)
	if title != "" {
		cs.onMeta(title)
	}
}

// Stream fills the sample buffer, chaining to the next logical bitstream
// when the current one is exhausted. It always fills the full buffer for
// live radio — this prevents the gapless streamer from treating a partial
// fill at a chain boundary as track exhaustion.
func (cs *chainedOggStreamer) Stream(samples [][2]float64) (int, bool) {
	if cs.err != nil {
		return 0, false
	}
	if len(samples) == 0 {
		return 0, true
	}
	total := 0
	for total < len(samples) {
		n, ok := cs.stream.Stream(samples[total:])
		total += n
		if ok {
			continue
		}
		if cs.raw != nil && cs.raw.err != nil {
			if cs.local && errors.Is(cs.raw.err, io.ErrUnexpectedEOF) {
				// A recording stops at any byte, so the file ends here.
				cs.raw.err = nil
				break
			}
			cs.err = cs.raw.err
			break
		}
		// Chain to the next logical bitstream after clean EOS.
		if err := cs.chain(); err != nil {
			// A file ends here. An error starts a reconnect, which plays the
			// file from the start again.
			if cs.live {
				cs.err = err
			}
			break
		}
	}
	return total, total > 0
}

// chain re-initializes the decoder for the next logical bitstream in the
// chained OGG stream and extracts its Vorbis comment metadata.
func (cs *chainedOggStreamer) chain() error {
	reader, err := oggvorbis.NewReader(noCloseReader{cs.rc})
	if err != nil {
		return err
	}
	cs.initDecoder(reader)
	cs.notifyMeta()
	return nil
}

func (cs *chainedOggStreamer) Err() error {
	if cs.err != nil {
		return cs.err
	}
	if cs.raw != nil {
		return cs.raw.err
	}
	return nil
}

// Len returns 0 — live streams have no known length.
func (cs *chainedOggStreamer) Len() int { return 0 }

// Position returns 0 — live streams are not seekable.
func (cs *chainedOggStreamer) Position() int { return 0 }

// Seek is a no-op for live streams.
func (cs *chainedOggStreamer) Seek(int) error { return nil }

// Close closes the underlying HTTP body.
func (cs *chainedOggStreamer) Close() error {
	return cs.rc.Close()
}

// rawVorbisStreamer reads batched audio frames from a Vorbis reader.
type rawVorbisStreamer struct {
	reader      vorbisFloatReader
	channels    int
	tmp         []float32 // multi-frame batch buffer
	left, right int       // channel indices
	err         error
}

func newRawVorbisStreamer(reader *oggvorbis.Reader) (*rawVorbisStreamer, beep.Format) {
	ch := reader.Channels()
	left, right := vorbisChannelIndices(ch)
	raw := &rawVorbisStreamer{
		reader:   vorbisReader{reader},
		channels: ch,
		tmp:      make([]float32, vorbisBatchFrames*ch),
		left:     left,
		right:    right,
	}
	return raw, beep.Format{
		SampleRate:  beep.SampleRate(reader.SampleRate()),
		NumChannels: ch,
		Precision:   2,
	}
}

func (s *rawVorbisStreamer) Stream(samples [][2]float64) (int, bool) {
	if s.err != nil {
		return 0, false
	}
	if len(samples) == 0 {
		return 0, true
	}
	ch := s.channels
	if ch <= 0 {
		return 0, false
	}
	n := 0
	for n < len(samples) {
		wantFrames := len(samples) - n
		maxFrames := len(s.tmp) / ch
		if maxFrames == 0 {
			maxFrames = 1
			s.tmp = make([]float32, ch)
		}
		if wantFrames > maxFrames {
			wantFrames = maxFrames
		}
		dn, err := s.reader.Read(s.tmp[:wantFrames*ch])
		frames := dn / ch
		for i := range frames {
			base := i * ch
			samples[n+i][0] = float64(s.tmp[base+s.left])
			samples[n+i][1] = float64(s.tmp[base+s.right])
		}
		n += frames
		if err != nil {
			if err != io.EOF {
				s.err = err
			}
			break
		}
		if frames == 0 {
			break
		}
	}
	return n, n > 0
}

func (s *rawVorbisStreamer) Err() error { return s.err }

// vorbisChannelIndices returns the left and right channel indices for
// the given channel count, matching the Vorbis I spec channel mapping.
func vorbisChannelIndices(channels int) (left, right int) {
	switch channels {
	case 1:
		return 0, 0
	case 2, 4:
		return 0, 1
	default:
		return 0, 2
	}
}

// vorbisCommentTitle extracts a display title from Vorbis comment fields.
// Returns "Artist - Title" if both are present, just the title otherwise.
func vorbisCommentTitle(comments []string) string {
	var artist, title string
	for _, c := range comments {
		k, v, ok := strings.Cut(c, "=")
		if !ok {
			continue
		}
		switch strings.ToUpper(k) {
		case "TITLE":
			title = v
		case "ARTIST":
			artist = v
		}
	}
	if title == "" {
		return ""
	}
	if artist != "" {
		return artist + " - " + title
	}
	return title
}
