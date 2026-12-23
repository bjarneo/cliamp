package player

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/vorbis"
)

// testdata/tone.ogg is a tone of 16480 samples at 16 kHz in mono. Its packets
// cross the page limits, as in a file from libogg.
const toneOggFrames = 16480

func readToneOgg(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "tone.ogg"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// streamToEnd reads s until it ends and returns the number of samples.
func streamToEnd(t *testing.T, s beep.Streamer) int {
	t.Helper()
	buf := make([][2]float64, 4096)
	frames := 0
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		n, ok := s.Stream(buf)
		frames += n
		if !ok || n < len(buf) {
			return frames
		}
	}
	t.Fatalf("the stream did not end after %d samples", frames)
	return 0
}

func TestVorbisDecoderMatchesBeep(t *testing.T) {
	open := func(decode func(io.ReadCloser) (beep.StreamSeekCloser, beep.Format, error)) (beep.StreamSeekCloser, beep.Format) {
		f, err := os.Open(filepath.Join("testdata", "tone.ogg"))
		if err != nil {
			t.Fatal(err)
		}
		d, format, err := decode(f)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d, format
	}
	got, gotFormat := open(decodeVorbis)
	want, wantFormat := open(vorbis.Decode)
	if gotFormat != wantFormat || got.Len() != want.Len() || got.Len() != toneOggFrames {
		t.Fatalf("format %+v with %d samples, want %+v with %d", gotFormat, got.Len(), wantFormat, want.Len())
	}
	for _, start := range []int{0, 5000, toneOggFrames - 100} {
		if err := got.Seek(start); err != nil {
			t.Fatal(err)
		}
		if err := want.Seek(start); err != nil {
			t.Fatal(err)
		}
		a, b := make([][2]float64, toneOggFrames+1), make([][2]float64, toneOggFrames+1)
		n, _ := got.Stream(a)
		m, _ := want.Stream(b)
		if n != m || n != toneOggFrames-start || got.Position() != want.Position() {
			t.Fatalf("from %d: %d samples to position %d, want %d to %d", start, n, got.Position(), m, want.Position())
		}
		for i := range a[:n] {
			if a[i] != b[i] {
				t.Fatalf("from %d: sample %d = %v, want %v", start, i, a[i], b[i])
			}
		}
		if err := got.Err(); err != nil {
			t.Fatalf("Err() = %v at the end of a complete file", err)
		}
	}
}

// The decoder of beep dropped the error of a damaged page. The resampler and
// the prefetch then read again, and oggvorbis panicked.
func TestDamagedVorbisEndsWithAnError(t *testing.T) {
	const at = 4900 // in the second page with audio
	changed := readToneOgg(t)
	changed[at] ^= 0x55
	cut := readToneOgg(t)[:at]

	dir := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	tests := []struct{ name, path string }{
		{"changed byte", write("changed.ogg", changed)},
		{"cut file", write("cut.ogg", cut)},
	}
	if runtime.GOOS != "windows" {
		writeExecutable(t, filepath.Join(dir, "ssh"), "#!/bin/sh\ncat \"$TEST_SSH_PAYLOAD\"\n")
		t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
		t.Setenv("TEST_SSH_PAYLOAD", tests[1].path)
		tests = append(tests, struct{ name, path string }{"dropped ssh connection", "ssh://host/tone.ogg"})
	}
	for _, tt := range tests {
		for _, sr := range []beep.SampleRate{16000, 44100} {
			t.Run(fmt.Sprintf("%s at %d Hz", tt.name, sr), func(t *testing.T) {
				p := &Player{sr: sr, bitDepth: 16, resampleQuality: 1}
				tp, err := p.buildPipeline(tt.path, 0, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer tp.close()
				if frames := streamToEnd(t, tp.stream); frames == 0 {
					t.Error("no samples before the damage")
				}
				if tp.streamErr() == nil {
					t.Error("the stream ended early without an error")
				}
			})
		}
	}
}

// A seek to a damaged page fails. Playback continues at the old position.
func TestVorbisSeekToDamageKeepsPosition(t *testing.T) {
	data := readToneOgg(t)
	data[4900] ^= 0x55 // in the page before the target of the seek
	path := filepath.Join(t.TempDir(), "changed.ogg")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := decodeWithExt(f, ".ogg")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	buf := make([][2]float64, 512)
	if n, _ := d.Stream(buf); n != len(buf) {
		t.Fatalf("Stream = %d samples, want %d", n, len(buf))
	}
	if err := d.Seek(5000); err == nil {
		t.Fatal("the seek to a damaged page succeeded")
	}
	if n, _ := d.Stream(buf); n != len(buf) || d.Err() != nil || d.Position() != 2*len(buf) {
		t.Errorf("after the seek: %d samples to position %d with error %v, want %d to %d", n, d.Position(), d.Err(), len(buf), 2*len(buf))
	}
}

// ffmpeg can trim the start of an Ogg file without a new encode. The last page
// then holds a position below the number of samples, and oggvorbis panicked at
// that page.
func TestTrimmedVorbisEndsWithoutAnError(t *testing.T) {
	const position = toneOggFrames - 2000
	data := readToneOgg(t)
	page := data[bytes.LastIndex(data, []byte("OggS")):]
	binary.LittleEndian.PutUint64(page[6:], position)
	clear(page[22:26])
	binary.LittleEndian.PutUint32(page[22:], oggCRC(page))
	path := filepath.Join(t.TempDir(), "trimmed.ogg")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := decodeWithExt(f, ".ogg")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if frames := streamToEnd(t, d); frames < position || d.Err() != nil {
		t.Errorf("%d samples with error %v, want at least %d and no error", frames, d.Err(), position)
	}
}

// One read of 1024 frames went past the last packet of a stream with short
// packets. It then used up the first page of the next song.
func TestChainedOggLowRatePlaysNextSong(t *testing.T) {
	song := readToneOgg(t)
	rc := io.NopCloser(bytes.NewReader(append(bytes.Clone(song), song...)))
	cs, _, err := newChainedOggStreamer(rc, 16000, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if frames := streamToEnd(t, cs); frames != 2*toneOggFrames {
		t.Errorf("streamed %d samples, want 2 songs of %d", frames, toneOggFrames)
	}
}

// withSerial returns an Ogg file whose pages have another serial number.
func withSerial(file []byte, serial uint32) []byte {
	file = bytes.Clone(file)
	for page := file; len(page) > 0; {
		size := 27 + int(page[26])
		for _, segment := range page[27:size] {
			size += int(segment)
		}
		binary.LittleEndian.PutUint32(page[14:], serial)
		clear(page[22:26])
		binary.LittleEndian.PutUint32(page[22:], oggCRC(page[:size]))
		page = page[size:]
	}
	return file
}

// A recording of a station has 1 Ogg stream for each song. Only its first song
// played, and the length was the length of its last song.
func TestRecordingPlaysEachSong(t *testing.T) {
	song, dir := readToneOgg(t), t.TempDir()
	recording := filepath.Join(dir, "recording.ogg")
	if err := os.WriteFile(recording, append(withSerial(song, 1), withSerial(song, 2)...), 0o600); err != nil {
		t.Fatal(err)
	}
	const length = time.Second * toneOggFrames / 16000
	tests := []struct {
		path             string
		played, duration time.Duration
		seekable         bool
	}{
		{filepath.Join("testdata", "tone.ogg"), length, length, true},
		{recording, 2 * length, 0, false},
	}
	if runtime.GOOS != "windows" {
		writeExecutable(t, filepath.Join(dir, "ssh"), "#!/bin/sh\ncat \"$TEST_SSH_PAYLOAD\"\n")
		t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
		t.Setenv("TEST_SSH_PAYLOAD", recording)
		tests = append(tests, tests[1])
		tests[2].path = "ssh://host/recording.ogg"
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			p := &Player{sr: 16000, bitDepth: 16, resampleQuality: 1}
			tp, err := p.buildPipeline(tt.path, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tp.close()
			streamToEnd(t, tp.stream)
			if err := tp.streamErr(); err != nil {
				t.Errorf("stream error = %v", err)
			}
			if played, duration := tp.positionAndDuration(); played != tt.played || duration != tt.duration {
				t.Errorf("played %v of %v, want %v of %v", played, duration, tt.played, tt.duration)
			}
			if tp.seekable != tt.seekable {
				t.Errorf("seekable = %v, want %v", tp.seekable, tt.seekable)
			}
		})
	}
}

// A recording of a station stops at any byte, so its last page is often cut. A
// local file ends there without an error. From a server, a cut page also means
// that the connection broke.
func TestRecordingWithACutPageEnds(t *testing.T) {
	song := readToneOgg(t)
	data := append(withSerial(song, 1), withSerial(song, 2)...)
	data = data[:len(data)-100]
	recording := filepath.Join(t.TempDir(), "recording.ogg")
	if err := os.WriteFile(recording, data, 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.(http.Flusher).Flush()
		_, _ = w.Write(data)
	}))
	defer srv.Close()

	for _, tt := range []struct {
		name, path string
		want       error
	}{
		{"local file", recording, nil},
		{"server", srv.URL + "/recording.ogg", io.ErrUnexpectedEOF},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := &Player{sr: 16000, bitDepth: 16, resampleQuality: 1}
			tp, err := p.buildPipeline(tt.path, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tp.close()
			if frames := streamToEnd(t, tp.stream); frames <= toneOggFrames {
				t.Errorf("streamed %d samples, want a part of the second song", frames)
			}
			if err := tp.streamErr(); !errors.Is(err, tt.want) {
				t.Errorf("stream error = %v, want %v", err, tt.want)
			}
		})
	}
}

// The end of a file was an error, so cliamp reconnected and played the file
// from the start again. The end of a radio stream is a lost connection.
func TestOggURLWithoutLengthEnds(t *testing.T) {
	file := readToneOgg(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := file
		switch r.URL.Path {
		case "/radio.ogg":
			w.Header().Set("Icy-Name", "Test Radio")
		case "/dropped.ogg":
			body = file[:4900]
		}
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	tests := []struct {
		name, path string
		duration   time.Duration
		wantErr    bool
	}{
		{name: "file", path: "/file.ogg"},
		{name: "file with ICY headers", path: "/radio.ogg", duration: time.Second},
		{name: "radio", path: "/radio.ogg", wantErr: true},
		{name: "dropped connection", path: "/dropped.ogg", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &Player{sr: 16000, bitDepth: 16, resampleQuality: 1}
			tp, err := p.buildPipeline(srv.URL+tt.path, tt.duration, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tp.close()
			streamToEnd(t, tp.stream)
			if err := tp.streamErr(); (err != nil) != tt.wantErr {
				t.Errorf("stream error = %v, want an error: %v", err, tt.wantErr)
			}
		})
	}
}
