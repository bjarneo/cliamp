package audioinfo

import (
	"bytes"
	"os"
)

// ChainedOgg reports whether f is an Ogg file with 2 or more streams in a row,
// such as a recording of a station with 1 stream for each song. Each stream has
// its own serial number. The streams of a video are side by side, and the file
// then starts with the first page of each one. The read position of f stays.
func ChainedOgg(f *os.File) bool {
	const page, firstPage, serial = "OggS", 2, 14
	head := make([]byte, 1024)
	n, _ := f.ReadAt(head, 0)
	if n < 27 || string(head[:4]) != page {
		return false
	}
	second := 27 + int(head[26])
	for _, size := range head[27:second] {
		second += int(size)
	}
	if second+6 > n || string(head[second:second+4]) != page || head[second+5]&firstPage != 0 {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	// A page has at most 65307 bytes, so the last page starts in the tail.
	tail := make([]byte, min(info.Size(), 65307))
	n, _ = f.ReadAt(tail, info.Size()-int64(len(tail)))
	last := bytes.LastIndex(tail[:n], []byte(page))
	return last >= 0 && last+serial+4 <= n && !bytes.Equal(tail[last+serial:last+serial+4], head[serial:serial+4])
}
