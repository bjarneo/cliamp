package player

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"
)

// startSeekPlayer returns a Player that buffers every URL. Its ffmpeg runs
// seekScript when it starts at a position, and then writes 1 PCM frame.
func startSeekPlayer(t *testing.T, seekScript string) *Player {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell fixtures")
	}
	fixtures := installPipelineRouteFixtures(t)
	writeExecutable(t, filepath.Join(fixtures, "ffmpeg"), `#!/bin/sh
case "$*" in *"-ss "*)
`+seekScript+`
;; esac
printf '\000\100\000\300'
exec sleep 30
`)
	p := &Player{sr: beep.SampleRate(100), bitDepth: 16}
	p.RegisterBufferedURLMatcher(func(string) bool { return true })
	return p
}

// heldServer sends the start of a file and then holds the response open. The
// channel closes when the client drops the download.
func heldServer(t *testing.T) (string, <-chan struct{}) {
	t.Helper()
	dropped, done := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("audio"), 1000))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			close(dropped)
		case <-done:
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(done) })
	return srv.URL, dropped
}

// A saved position can lie far into a download, and ffmpeg has to read the
// data before it. The start waits for that data.
func TestStartSeekWaitsForTheDownload(t *testing.T) {
	limit := ffmpegPipeTimeout
	ffmpegPipeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { ffmpegPipeTimeout = limit })
	const offset = 90 * time.Second

	tests := []struct {
		name string
		// pause is the time between the 2 halves of the download. With 0 the
		// second half never comes.
		pause      time.Duration
		seekScript string
		wantErr    string // error of the missed start, empty for none
	}{
		{name: "the download takes longer than the limit", pause: 3 * ffmpegPipeTimeout, seekScript: "cat > /dev/null"},
		{name: "the position arrives before the end", seekScript: "head -c 1000 > /dev/null"},
		{name: "ffmpeg cannot seek", pause: time.Millisecond, seekScript: "echo 'no seek' >&2; exit 1", wantErr: "no seek"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := startSeekPlayer(t, tt.seekScript)
			half := bytes.Repeat([]byte("audio"), 1000)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write(half)
				w.(http.Flusher).Flush()
				if tt.pause == 0 {
					<-r.Context().Done()
					return
				}
				time.Sleep(tt.pause)
				_, _ = w.Write(half)
			}))
			t.Cleanup(srv.Close)

			tp, err := p.buildSource(srv.URL, time.Hour, offset, false, nil)
			if err != nil {
				t.Fatalf("buildSource() error = %v", err)
			}
			t.Cleanup(tp.close)

			position, _ := tp.positionAndDuration()
			if tt.wantErr != "" {
				if position != 0 {
					t.Errorf("position = %v after a failed seek, want 0", position)
				}
				if tp.missedStart != offset || tp.missedErr == nil || !strings.Contains(tp.missedErr.Error(), tt.wantErr) {
					t.Errorf("missed start = %v, %v, want %v and an error with %q", tp.missedStart, tp.missedErr, offset, tt.wantErr)
				}
			} else {
				if position != offset {
					t.Errorf("position = %v, want %v", position, offset)
				}
				if tp.missedStart != 0 || tp.missedErr != nil {
					t.Errorf("missed start = %v, %v, want none", tp.missedStart, tp.missedErr)
				}
			}
			samples := make([][2]float64, 1)
			if n, ok := tp.stream.Stream(samples); n != 1 || !ok {
				t.Errorf("Stream() = (%d, %v), want (1, true)", n, ok)
			}
		})
	}
}

// A seek of the listener waits only for the time limit. The error then names the
// download, and the track continues at the old position.
func TestSeekPastTheDownloadKeepsThePosition(t *testing.T) {
	p := startSeekPlayer(t, "cat > /dev/null")
	url, _ := heldServer(t)
	tp, err := p.buildSource(url, time.Hour, 0, false, nil)
	if err != nil {
		t.Fatalf("buildSource() error = %v", err)
	}
	t.Cleanup(tp.close)
	limit := ffmpegPipeTimeout
	ffmpegPipeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { ffmpegPipeTimeout = limit })

	decoder := tp.decoder.(*navFFmpegStreamer)
	old := decoder.proc
	const want = "the download did not reach the new position within 200ms"
	if err := decoder.Seek(9000); err == nil || err.Error() != want {
		t.Fatalf("Seek() error = %v, want %q", err, want)
	}
	if decoder.proc != old || decoder.Position() != 0 {
		t.Fatalf("position = %d and a new process = %v after the failed seek, want the old ones", decoder.Position(), decoder.proc != old)
	}
}

// A download without new data ends the wait of a start.
func TestStartSeekEndsWhenTheDownloadStalls(t *testing.T) {
	p := startSeekPlayer(t, "cat > /dev/null; exit 0")
	nb := newStalledTestNavBuffer(t)
	nb.downloadDone = make(chan struct{})
	nb.stallTimeout = 50 * time.Millisecond
	decoder, _, err := decodeNavFFmpeg(nb, p.sr, p.bitDepth)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		close(nb.downloadDone)
		_ = decoder.Close()
	})
	if err := decoder.seekBeforeStart(9000, nil); !errors.Is(err, errNavBufferReadStalled) {
		t.Fatalf("seekBeforeStart() error = %v, want %v", err, errNavBufferReadStalled)
	}
}

// A newer request ends the wait of a start, and the download stops.
func TestStartSeekEndsWhenSuperseded(t *testing.T) {
	p := startSeekPlayer(t, "cat > /dev/null")
	url, dropped := heldServer(t)

	p.playGen.Store(1)
	time.AfterFunc(100*time.Millisecond, func() { p.playGen.Store(2) })
	start := time.Now()
	tp, err := p.buildSource(url, time.Hour, 90*time.Second, false, staleFor(&p.playGen, 1))
	if err == nil {
		tp.close()
		t.Fatal("buildSource() error = nil, want the superseded error")
	}
	if !errors.Is(err, errSourceSuperseded) {
		t.Fatalf("buildSource() error = %v, want %v", err, errSourceSuperseded)
	}
	if elapsed := time.Since(start); elapsed > readStallTimeout {
		t.Errorf("the wait ended after %v, want it to end before the stall timeout", elapsed)
	}
	select {
	case <-dropped:
	case <-time.After(5 * time.Second):
		t.Fatal("the download went on after the wait ended")
	}
}

// A plugin resolves 1 track at a time, so a newer request must end the resolve
// of the track that it replaces.
func TestResolveEndsWhenSuperseded(t *testing.T) {
	p := newTestPlayer()
	started := make(chan struct{}, 1)
	p.RegisterSourceResolver("slow://", func(ctx context.Context, _ string) (ResolvedSource, error) {
		started <- struct{}{}
		select {
		case <-ctx.Done():
			return ResolvedSource{}, ctx.Err()
		case <-time.After(5 * time.Second):
			t.Error("the resolve goes on")
			return ResolvedSource{}, errors.New("late")
		}
	})
	tests := []struct {
		name    string
		current *atomic.Uint64
		run     func() error
		want    error
	}{
		{"start", &p.playGen, func() error {
			_, err := p.buildSource("slow://track", 0, 0, false, staleFor(&p.playGen, 1))
			return err
		}, errSourceSuperseded},
		{"preload", &p.preloadGen, func() error { return p.PreloadForGeneration("slow://track", 0, 1) }, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.current.Store(1)
			go func() {
				<-started
				tt.current.Store(2)
			}()
			if err := tt.run(); !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
		})
	}
}

// A server can take 30 seconds to answer a request, and it can hang after the
// answer too. A newer request ends the wait of the start that it replaces.
func TestHTTPStartEndsWhenSuperseded(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell fixture")
	}
	writeExecutable(t, filepath.Join(installPipelineRouteFixtures(t), "ffmpeg"), "#!/bin/sh\nexec sleep 30\n")
	dropped := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := strings.CutPrefix(r.URL.Path, "/station/"); ok {
			w.Header().Set("Icy-Name", name)
			_, _ = io.WriteString(w, "ID3\x04\x00\x00\x00\x7f\x7f\x7f") // part of a tag
			w.(http.Flusher).Flush()
		}
		<-r.Context().Done()
		dropped <- struct{}{}
	}))
	t.Cleanup(srv.Close)
	p := newTestPlayer()
	sources := map[string]ResolvedSource{
		"test://buffered": {URL: srv.URL, Buffered: true},
		"test://segments": {Segments: []string{srv.URL}},
		"test://opened": {Open: func(ctx context.Context) (io.ReadCloser, int64, error) {
			resp, err := navBufferGet(ctx, srv.URL)
			if err != nil {
				return nil, 0, err
			}
			return resp.Body, resp.ContentLength, nil
		}},
	}
	p.RegisterSourceResolver("test://", func(_ context.Context, uri string) (ResolvedSource, error) { return sources[uri], nil })
	for _, tt := range []struct{ name, path string }{
		{"no answer", srv.URL + "/song.mp3"},
		{"no answer to a buffered download", "test://buffered"},
		{"no answer to the first segment", "test://segments"},
		{"no answer to a provider", "test://opened"},
		{"part of the audio for the decoder", srv.URL + "/station/a.mp3"},
		{"part of the audio for ffmpeg", srv.URL + "/station/a.aac"},
		{"an HLS list", srv.URL + "/live.m3u8"}, // ffmpeg sends the request
	} {
		t.Run(tt.name, func(t *testing.T) {
			p.playGen.Store(1)
			time.AfterFunc(200*time.Millisecond, func() { p.playGen.Store(2) })
			start := time.Now()
			if _, err := p.buildSource(tt.path, 0, 0, false, staleFor(&p.playGen, 1)); !errors.Is(err, errSourceSuperseded) {
				t.Errorf("buildSource() error = %v, want %v", err, errSourceSuperseded)
			}
			if elapsed := time.Since(start); elapsed > 5*time.Second {
				t.Errorf("the wait ended after %v, want it to end with the start", elapsed)
			}
			if strings.HasSuffix(tt.path, ".m3u8") {
				return
			}
			select {
			case <-dropped:
			case <-time.After(5 * time.Second):
				t.Error("the request goes on")
			}
		})
	}
}

// The disk of a remote host can hang, and ssh then waits without a limit. A
// newer request ends the wait and the ssh of the replaced start.
func TestSSHStartEndsWhenSuperseded(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell fixture")
	}
	tests := []struct{ name, file, data string }{
		{"no data", "song.mp3", ""},
		{"part of an MP3 tag", "song.mp3", `ID3\004\000\000\000\177\177\177`},
		{"part of a FLAC header", "song.flac", "fLaC"},
		{"part of an Ogg page", "song.ogg", "OggS"},
		{"part of a WAV header", "song.wav", "RIFF"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			pidFile := filepath.Join(dir, "pid")
			writeExecutable(t, filepath.Join(dir, "ssh"), "#!/bin/sh\nprintf '"+tt.data+"'\necho $$ > '"+pidFile+"'\nexec sleep 30\n")
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			p := newTestPlayer()
			p.playGen.Store(1)
			go func() {
				for {
					if data, _ := os.ReadFile(pidFile); len(data) > 0 {
						time.Sleep(100 * time.Millisecond) // the start reads the data
						p.playGen.Store(2)
						return
					}
					time.Sleep(time.Millisecond)
				}
			}()
			start := time.Now()
			if _, err := p.buildSource("ssh://nas/music/"+tt.file, 0, 0, false, staleFor(&p.playGen, 1)); !errors.Is(err, errSourceSuperseded) {
				t.Errorf("buildSource() error = %v, want %v", err, errSourceSuperseded)
			}
			if elapsed := time.Since(start); elapsed > 15*time.Second {
				t.Errorf("the wait ended after %v, want it to end with the start", elapsed)
			}
		})
	}
}

// Close ends a start that waits for its download, and no temporary file stays.
func TestCloseEndsAStartInFlight(t *testing.T) {
	useTestOutput(t)
	p := startSeekPlayer(t, "cat > /dev/null")
	p.gapless = &gaplessStreamer{}
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	url, _ := heldServer(t)
	downloads := func() []string {
		files, err := filepath.Glob(filepath.Join(temp, "cliamp-nav-*"))
		if err != nil {
			t.Fatal(err)
		}
		return files
	}

	p.SetPlaybackGeneration(1)
	go func() { _ = p.PlayAtForGeneration(url, time.Hour, 90*time.Second, 1) }()
	for deadline := time.Now().Add(5 * time.Second); len(downloads()) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the download did not start")
		}
	}
	p.Close()

	if files := downloads(); len(files) != 0 {
		t.Fatalf("temporary files after Close = %v, want none", files)
	}
	if p.IsPlaying() {
		t.Fatal("the start landed after Close")
	}
}

// A quit closes the player 2 times. A start that still connects holds it for
// 1 limit in all.
func TestSecondCloseDoesNotWaitAgain(t *testing.T) {
	useTestOutput(t)
	p := &Player{gapless: &gaplessStreamer{}}
	p.building.Add(1)
	p.Close()
	begin := time.Now()
	p.Close()
	if took := time.Since(begin); took >= closeBuildLimit {
		t.Errorf("the second Close took %v, want less than %v", took, closeBuildLimit)
	}
}

// MissedStart keeps the position that the track was to start at.
func TestMissedStartOfTheCurrentTrack(t *testing.T) {
	useTestOutput(t)
	p := startSeekPlayer(t, "exit 1")
	p.gapless = &gaplessStreamer{}
	file := filepath.Join(t.TempDir(), "book.m4a")
	if err := os.WriteFile(file, []byte("container bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, offset := range []time.Duration{90 * time.Second, 0} {
		if err := p.PlayAt(file, time.Hour, offset); err != nil {
			t.Fatalf("PlayAt(%v) error = %v", offset, err)
		}
		if got, err := p.MissedStart(); got != offset || (err != nil) != (offset > 0) {
			t.Errorf("MissedStart() after PlayAt(%v) = %v, %v", offset, got, err)
		}
	}
	p.Stop()
	if got, err := p.MissedStart(); got != 0 || err != nil {
		t.Errorf("MissedStart() after Stop = %v, %v, want none", got, err)
	}
}
