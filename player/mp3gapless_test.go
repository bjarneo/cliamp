package player

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// mp3TestFrame builds the start of a first frame. hdr is the 4-byte frame
// header, tag is written at the Xing offset, and lame (when set) adds a LAME
// tag with the given delay and padding after a Xing header with no fields.
func mp3TestFrame(hdr [4]byte, sideInfo int, tag string, lame bool, delay, padding int) []byte {
	f := make([]byte, mp3FrameProbe)
	copy(f, hdr[:])
	off := 4 + sideInfo
	if tag == "VBRI" {
		off = 36
	}
	copy(f[off:], tag)
	off += 8 // tag and zero flags
	if lame {
		copy(f[off:], "LAME3.100")
		f[off+21] = byte(delay >> 4)
		f[off+22] = byte(delay&0x0f)<<4 | byte(padding>>8)
		f[off+23] = byte(padding)
	}
	return f
}

var (
	mpeg1Stereo = [4]byte{0xff, 0xfb, 0x90, 0x00}
	mpeg1Mono   = [4]byte{0xff, 0xfb, 0x90, 0xc0}
	mpeg2Stereo = [4]byte{0xff, 0xf3, 0x90, 0x00}
)

func TestParseMP3Frame(t *testing.T) {
	tests := []struct {
		name  string
		frame []byte
		want  mp3Gapless
	}{
		{"info with lame", mp3TestFrame(mpeg1Stereo, 32, "Info", true, 576, 672), mp3Gapless{skip: 1152 + 576 + 529, padding: 672 - 529}},
		{"xing mono with lame", mp3TestFrame(mpeg1Mono, 17, "Xing", true, 576, 1000), mp3Gapless{skip: 1152 + 576 + 529, padding: 1000 - 529}},
		{"mpeg2 with lame", mp3TestFrame(mpeg2Stereo, 17, "Info", true, 576, 600), mp3Gapless{skip: 576 + 576 + 529, padding: 600 - 529}},
		{"padding below decoder delay", mp3TestFrame(mpeg1Stereo, 32, "Info", true, 576, 100), mp3Gapless{skip: 1152 + 576 + 529}},
		{"xing without lame", mp3TestFrame(mpeg1Stereo, 32, "Xing", false, 0, 0), mp3Gapless{skip: 1152}},
		{"vbri", mp3TestFrame(mpeg1Stereo, 32, "VBRI", false, 0, 0), mp3Gapless{skip: 1152}},
		{"audio frame", mp3TestFrame(mpeg1Stereo, 32, "", false, 0, 0), mp3Gapless{}},
		{"xing at wrong offset", mp3TestFrame(mpeg1Stereo, 17, "Xing", true, 576, 672), mp3Gapless{}},
		{"not a frame", []byte("not an mp3 frame"), mp3Gapless{}},
		{"truncated", mp3TestFrame(mpeg1Stereo, 32, "Info", true, 576, 672)[:40], mp3Gapless{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseMP3Frame(tt.frame); got != tt.want {
				t.Errorf("parseMP3Frame = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseMP3GaplessSkipsID3AndJunk(t *testing.T) {
	frame := mp3TestFrame(mpeg1Stereo, 32, "Info", true, 576, 672)
	id3 := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0x01, 0x00} // 128-byte tag
	var b bytes.Buffer
	b.Write(id3)
	b.Write(make([]byte, 128))
	b.Write([]byte{0, 0, 0xff, 0x00}) // junk with a false sync byte
	b.Write(frame)
	want := mp3Gapless{skip: 1152 + 576 + 529, padding: 672 - 529}
	if got := parseMP3Gapless(&b); got != want {
		t.Errorf("parseMP3Gapless = %+v, want %+v", got, want)
	}
}

// nonSeekableFile hides the Seek method of an *os.File, like an ssh pipe.
type nonSeekableFile struct{ f *os.File }

func (n nonSeekableFile) Read(p []byte) (int, error) { return n.f.Read(p) }
func (n nonSeekableFile) Close() error               { return n.f.Close() }

func TestDecodeMP3TrimsGaplessSamples(t *testing.T) {
	path := filepath.Join("testdata", "cliamp_whips_terminal_ass.mp3")
	// ffmpeg -i cliamp_whips_terminal_ass.mp3 -f s16le - | wc -c, over 4 bytes.
	// The file has a LAME tag with delay 576 and padding 738.
	const want = 102366

	drain := func(rc io.ReadCloser) ([][2]float64, int) {
		t.Helper()
		d, _, err := decodeWithExt(rc, ".mp3")
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		var out [][2]float64
		buf := make([][2]float64, 1000)
		for {
			n, ok := d.Stream(buf)
			out = append(out, buf[:n]...)
			if !ok {
				break
			}
		}
		if d.Position() != len(out) {
			t.Errorf("Position = %d after %d samples", d.Position(), len(out))
		}
		return out, d.Len()
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	seekable, n := drain(f)
	if len(seekable) != want || n != want {
		t.Errorf("seekable: streamed %d samples, Len %d, want %d", len(seekable), n, want)
	}

	// A non-seekable source has no known length, but its tag has a frame count.
	f, err = os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	piped, _ := drain(nonSeekableFile{f})
	if !slices.Equal(piped, seekable) {
		t.Errorf("non-seekable: streamed %d samples, want the %d samples of the seekable source", len(piped), want)
	}

	// The tag of joined files describes only the first one.
	joined, _ := drain(io.NopCloser(io.MultiReader(bytes.NewReader(testMP3(t)), bytes.NewReader(testMP3(t)))))
	if len(joined) < 2*want {
		t.Errorf("joined files: streamed %d samples, want %d or more", len(joined), 2*want)
	}
}

// ffmpeg reads a download from a pipe. A pipe has no size, so ffmpeg took each
// file for joined files and played the padding at its end.
func TestDownloadedMP3HasNoPadding(t *testing.T) {
	if !ffmpegAvailable() {
		t.Skip("ffmpeg not found")
	}
	const want = 102366 // as in TestDecodeMP3TrimsGaplessSamples
	song := testMP3(t)
	for _, tt := range []struct {
		name     string
		data     []byte
		min, max int
	}{
		{"file", song, want, want},
		{"file with a cover", append(makeID3v2MP3(200<<10, nil), song[id3v2TagSize(song):]...), want, want},
		{"joined files", append(slices.Clip(song), song...), 2 * want, 3 * want},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.ServeContent(w, r, "song.mp3", time.Time{}, bytes.NewReader(tt.data))
			}))
			defer srv.Close()
			p := &Player{sr: 44100, bitDepth: 16, resampleQuality: 1}
			tp, err := p.buildPipeline(srv.URL+"/song.mp3", 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tp.close()
			if n := streamToEnd(t, tp.stream); n < tt.min || n > tt.max {
				t.Errorf("streamed %d samples, want %d to %d", n, tt.min, tt.max)
			}
		})
	}
}

// go-mp3 takes a connection that breaks for the end of the file.
func TestBrokenMP3ConnectionIsAnError(t *testing.T) {
	song := testMP3(t)
	for _, tt := range []struct {
		name string
		size int // the bytes before the connection breaks
		want string
	}{
		{"in the middle", len(song) / 2, "unexpected EOF"},
		{"in the first frames", 3000, "unexpected EOF"},
		{"never", len(song), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(song[:tt.size])
				w.(http.Flusher).Flush() // The response then has no Content-Length.
				if tt.size < len(song) {
					panic(http.ErrAbortHandler)
				}
			}))
			t.Cleanup(srv.Close)
			checkTrackEnd(t, srv.URL+"/song.mp3", tt.want)
		})
	}
}

func testMP3(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "cliamp_whips_terminal_ass.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// checkTrackEnd plays the track at path to its end. want is a part of the error
// that ends it, or "" for a clean end.
func checkTrackEnd(t *testing.T, path, want string) {
	t.Helper()
	p := &Player{sr: 44100, bitDepth: 16, resampleQuality: 1}
	tp, err := p.buildSource(path, 0, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tp.close()
	samples := make([][2]float64, 4096)
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, ok := tp.stream.Stream(samples); !ok {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the track does not end")
		}
	}
	if err := tp.streamErr(); want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
		t.Errorf("the track ends with the error %v, want %q", err, want)
	}
}

func TestMP3GaplessDecoderSeek(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "cliamp_whips_terminal_ass.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := decodeWithExt(f, ".mp3")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	if err := d.Seek(5000); err != nil {
		t.Fatal(err)
	}
	if d.Position() != 5000 {
		t.Errorf("Position after Seek(5000) = %d", d.Position())
	}
	if err := d.Seek(d.Len()); err != nil {
		t.Fatal(err)
	}
	if n, ok := d.Stream(make([][2]float64, 10)); n != 0 || ok {
		t.Errorf("Stream at end = (%d, %v), want (0, false)", n, ok)
	}
	if err := d.Seek(d.Len() + 1); err == nil {
		t.Error("Seek past end succeeded")
	}
}

type countingReadSeeker struct {
	data      []byte
	pos       int64
	bytesRead int
}

func (c *countingReadSeeker) Read(p []byte) (int, error) {
	if c.pos >= int64(len(c.data)) {
		return 0, io.EOF
	}
	n := copy(p, c.data[c.pos:])
	c.pos += int64(n)
	c.bytesRead += n
	return n, nil
}

func (c *countingReadSeeker) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = c.pos + offset
	case io.SeekEnd:
		next = int64(len(c.data)) + offset
	}
	if next < 0 {
		return 0, io.ErrUnexpectedEOF
	}
	c.pos = next
	return next, nil
}

func (c *countingReadSeeker) Close() error { return nil }

type nonSeekableCountingReader struct {
	data      []byte
	pos       int
	bytesRead int
}

func (r *nonSeekableCountingReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.pos:])
	r.pos += n
	r.bytesRead += n
	return n, nil
}

func (r *nonSeekableCountingReader) Close() error { return nil }

func makeID3v2MP3(tagBodySize int, frame []byte) []byte {
	hdr := [10]byte{
		'I', 'D', '3', 4, 0, 0,
		byte((tagBodySize >> 21) & 0x7f),
		byte((tagBodySize >> 14) & 0x7f),
		byte((tagBodySize >> 7) & 0x7f),
		byte(tagBodySize & 0x7f),
	}
	buf := make([]byte, 0, 10+tagBodySize+len(frame))
	buf = append(buf, hdr[:]...)
	buf = append(buf, make([]byte, tagBodySize)...)
	buf = append(buf, frame...)
	return buf
}

func TestReadMP3GaplessID3LimitsAndSeek(t *testing.T) {
	frame := mp3TestFrame(mpeg1Stereo, 32, "Info", true, 576, 672)
	wantGapless := mp3Gapless{skip: 1152 + 576 + 529, padding: 672 - 529}

	tests := []struct {
		name         string
		seekable     bool
		tagBodySize  int
		wantGapless  mp3Gapless
		maxBytesRead int
	}{
		{
			name:         "seekable giant ID3 uses Seek without reading body",
			seekable:     true,
			tagBodySize:  256 << 10,
			wantGapless:  wantGapless,
			maxBytesRead: 8192,
		},
		{
			name:         "non-seekable small ID3 parses gapless",
			seekable:     false,
			tagBodySize:  128,
			wantGapless:  wantGapless,
			maxBytesRead: 8192,
		},
		{
			name:         "non-seekable giant ID3 parses gapless",
			seekable:     false,
			tagBodySize:  256 << 10,
			wantGapless:  wantGapless,
			maxBytesRead: 256<<10 + 8192,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := makeID3v2MP3(tt.tagBodySize, frame)
			if tt.seekable {
				src := &countingReadSeeker{data: raw}
				rc, got := readMP3Gapless(src)
				if got != tt.wantGapless {
					t.Fatalf("readMP3Gapless() = %+v, want %+v", got, tt.wantGapless)
				}
				if src.bytesRead > tt.maxBytesRead {
					t.Fatalf("seekable read %d bytes during ID3 skip, want <= %d", src.bytesRead, tt.maxBytesRead)
				}
				replayed, err := io.ReadAll(rc)
				if err != nil || !bytes.Equal(replayed, raw) {
					t.Fatalf("replayed bytes mismatch (len=%d, want %d, err=%v)", len(replayed), len(raw), err)
				}
				return
			}

			src := &nonSeekableCountingReader{data: raw}
			rc, got := readMP3Gapless(src)
			if got != tt.wantGapless {
				t.Fatalf("readMP3Gapless() = %+v, want %+v", got, tt.wantGapless)
			}
			if src.bytesRead > tt.maxBytesRead {
				t.Fatalf("non-seekable read %d bytes, want <= %d", src.bytesRead, tt.maxBytesRead)
			}
			// The replay drops the tag, so the probe never holds it in memory.
			replayed, err := io.ReadAll(rc)
			if err != nil || !bytes.Equal(replayed, frame) {
				t.Fatalf("replayed bytes mismatch (len=%d, want %d, err=%v)", len(replayed), len(frame), err)
			}
		})
	}
}

// readMP3Gapless reads the gapless metadata at the start of rc and returns a
// reader for the decoder.
func readMP3Gapless(rc io.ReadCloser) (io.ReadCloser, mp3Gapless) {
	rc, p := probeMP3(rc)
	return rc, p.gapless
}

// parseMP3Gapless skips an ID3v2 tag, finds the first MPEG audio frame, and
// parses its gapless metadata. It returns the zero value when there is none.
func parseMP3Gapless(r io.Reader) mp3Gapless {
	return parseMP3Probe(r).gapless
}
