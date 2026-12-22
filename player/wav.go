package player

import (
	"errors"
	"io"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/wav"
)

func decodeWAV(rc io.ReadCloser) (beep.StreamSeekCloser, beep.Format, error) {
	d, format, err := wav.Decode(fullReader{rc})
	if err != nil {
		return nil, beep.Format{}, err
	}
	// The decoder takes the data size as a signed 32-bit number and plays
	// nothing when the size is not above 0. Files over 2 GiB, files from a pipe
	// and unfinished recordings have such a size. Leave them to ffmpeg. An
	// empty track has no data after its header.
	if d.Len() <= 0 {
		if n, _ := rc.Read(make([]byte, 1)); n > 0 {
			return nil, beep.Format{}, errors.New("wav: the header has no usable data size")
		}
	}
	return d, format, nil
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
