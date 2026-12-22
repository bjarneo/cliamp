package player

import (
	"errors"
	"io"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/wav"
)

func decodeWAV(rc io.ReadCloser) (beep.StreamSeekCloser, beep.Format, error) {
	return wav.Decode(fullReader{rc})
}

// fullReader fills each read. A pipe or an HTTP body can end a read inside a
// frame. The WAV decoder of beep then drops the rest of that frame, and all
// later samples are noise.
type fullReader struct {
	io.ReadCloser
}

func (r fullReader) Read(p []byte) (n int, err error) {
	for n < len(p) && err == nil {
		var m int
		m, err = r.ReadCloser.Read(p[n:])
		n += m
	}
	return n, err
}

// Seek seeks in a local file.
func (r fullReader) Seek(offset int64, whence int) (int64, error) {
	s, ok := r.ReadCloser.(io.Seeker)
	if !ok {
		return 0, errors.New("wav: the source cannot seek")
	}
	return s.Seek(offset, whence)
}
