package player

import (
	"fmt"
	"io"

	"github.com/gopxl/beep/v2"
	"github.com/jfreymuth/oggvorbis"
)

// vorbisDecoder decodes an Ogg Vorbis file. The decoder of beep drops the
// error of a damaged page, so a caller takes the damage for a short read and
// reads again. oggvorbis panics on that read.
type vorbisDecoder struct {
	*rawVorbisStreamer
	reader *oggvorbis.Reader
	rc     io.Closer
}

func decodeVorbis(rc io.ReadCloser) (beep.StreamSeekCloser, beep.Format, error) {
	reader, err := oggvorbis.NewReader(rc)
	if err != nil {
		return nil, beep.Format{}, fmt.Errorf("ogg/vorbis: %w", err)
	}
	raw, format := newRawVorbisStreamer(reader)
	return &vorbisDecoder{rawVorbisStreamer: raw, reader: reader, rc: rc}, format, nil
}

func (d *vorbisDecoder) Len() int { return int(d.reader.Length()) }

func (d *vorbisDecoder) Position() int { return int(d.reader.Position()) }

func (d *vorbisDecoder) Seek(p int) error {
	pos := d.reader.Position()
	if err := d.reader.SetPosition(int64(p)); err != nil {
		// The page at p is damaged, and a read after this error can panic too.
		// Go back, so playback continues where it was.
		d.err = d.reader.SetPosition(pos)
		return fmt.Errorf("ogg/vorbis: %w", err)
	}
	d.err = nil
	return nil
}

func (d *vorbisDecoder) Close() error { return d.rc.Close() }

// vorbisReader ends a trimmed file without a panic. When ffmpeg trims the start
// of an Ogg file without a new encode, the position in the last page is below
// the number of samples. oggvorbis then computes a negative length for the last
// packet and panics.
type vorbisReader struct{ *oggvorbis.Reader }

func (r vorbisReader) Read(p []float32) (n int, err error) {
	defer func() {
		if cause := recover(); cause != nil {
			// A read after the last packet returns io.EOF.
			if n, err = r.Reader.Read(p); err != io.EOF {
				panic(cause)
			}
		}
	}()
	return r.Reader.Read(p)
}
