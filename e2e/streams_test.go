//go:build linux

package e2e

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// mediaServer serves audio files, playlists, a podcast feed and an ICY radio
// stream on 127.0.0.1, so the tests need no internet.
type mediaServer struct {
	*httptest.Server
	radioMP3 []byte // a loop of MP3 frames with no tags, or nil without ffmpeg
}

const (
	icyMetaInt   = 8000
	icyStation   = "E2E Radio"
	icyFirst     = "E2E Artist - Live Song"
	icySecond    = "Second Artist - Next Song"
	icySwitchSec = 3
	radioFreq    = 500
)

func newMediaServer(t *testing.T) *mediaServer {
	t.Helper()
	ms := &mediaServer{}
	if haveFFmpeg {
		dir := t.TempDir()
		src := tone{path: filepath.Join(dir, "radio.wav"), freq: radioFreq, secs: 3}
		if err := writeTone(src); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(dir, "radio.mp3")
		cmd := exec.Command("ffmpeg", "-loglevel", "error", "-y", "-i", src.path, "-c:a", "libmp3lame", "-b:a", "128k", "-write_xing", "0", "-id3v2_version", "0", out)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg: %v: %s", err, b)
		}
		var err error
		if ms.radioMP3, err = os.ReadFile(out); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	files := map[string]string{
		"/tone.wav": fx.library[2].path,
		"/ep1.wav":  fx.short[0].path,
		"/ep2.wav":  fx.short[1].path,
	}
	for route, path := range files {
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "audio/wav")
			http.ServeFile(w, r, path)
		})
	}
	text := func(route, contentType string, body func(base string) string) {
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", contentType)
			fmt.Fprint(w, body("http://"+r.Host))
		})
	}
	text("/list.m3u", "audio/x-mpegurl", func(base string) string {
		return "#EXTM3U\n#EXTINF:12,Remote Charlie\n" + base + "/tone.wav\n#EXTINF:3,Remote Echo\n" + base + "/ep1.wav\n"
	})
	text("/list.pls", "audio/x-scpls", func(base string) string {
		return "[playlist]\nFile1=" + base + "/ep2.wav\nTitle1=Remote Foxtrot\nLength1=3\nNumberOfEntries=1\nVersion=2\n"
	})
	text("/feed.xml", "application/rss+xml", func(base string) string {
		item := func(title, file, date string) string {
			return `<item><title>` + title + `</title><pubDate>` + date + `</pubDate><guid>` + file + `</guid>` +
				`<enclosure url="` + base + file + `" type="audio/wav" length="100000"/></item>`
		}
		return `<?xml version="1.0"?><rss version="2.0"><channel><title>E2E Podcast</title>` +
			item("Episode Two", "/ep2.wav", "Tue, 02 Jan 2024 10:00:00 GMT") +
			item("Episode One", "/ep1.wav", "Mon, 01 Jan 2024 10:00:00 GMT") +
			`</channel></rss>`
	})
	mux.HandleFunc("/radio", ms.serveRadio)
	ms.Server = httptest.NewServer(mux)
	t.Cleanup(ms.Close)
	return ms
}

// serveRadio sends the MP3 loop at 2.5 times its bit rate. When the client
// asks for ICY metadata, it adds a metadata block every icyMetaInt bytes. The
// title changes after icySwitchSec seconds.
func (ms *mediaServer) serveRadio(w http.ResponseWriter, r *http.Request) {
	if ms.radioMP3 == nil {
		http.NotFound(w, r)
		return
	}
	icy := r.Header.Get("Icy-MetaData") == "1"
	w.Header().Set("Content-Type", "audio/mpeg")
	w.Header().Set("icy-name", icyStation)
	if icy {
		w.Header().Set("icy-metaint", fmt.Sprint(icyMetaInt))
	}
	w.WriteHeader(http.StatusOK)
	start := time.Now()
	pos, sinceMeta := 0, 0
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
		var chunk []byte
		for budget := 4000; budget > 0; {
			n := min(budget, len(ms.radioMP3)-pos)
			if icy {
				n = min(n, icyMetaInt-sinceMeta)
			}
			chunk = append(chunk, ms.radioMP3[pos:pos+n]...)
			pos, sinceMeta, budget = (pos+n)%len(ms.radioMP3), sinceMeta+n, budget-n
			if icy && sinceMeta == icyMetaInt {
				title := icyFirst
				if time.Since(start) > icySwitchSec*time.Second {
					title = icySecond
				}
				meta := []byte("StreamTitle='" + title + "';")
				blocks := (len(meta) + 15) / 16
				chunk = append(chunk, byte(blocks))
				chunk = append(chunk, meta...)
				chunk = append(chunk, make([]byte, blocks*16-len(meta))...)
				sinceMeta = 0
			}
		}
		if _, err := w.Write(chunk); err != nil {
			return
		}
		w.(http.Flusher).Flush()
	}
}

// TestHTTPSources plays HTTP files and loads M3U, PLS and podcast feeds from
// URLs, from files and from cliamp:// links.
func TestHTTPSources(t *testing.T) {
	srv := newMediaServer(t)
	base := srv.URL
	e := newEnv(t)
	e.writeConfig("provider = \"local\"\n")
	e.startDaemon()
	if s := e.state(); s.Queue.Length != 0 || s.Player.State != "stopped" {
		t.Fatalf("start state = %s, want an empty queue", s)
	}

	t.Log("an HTTP file plays")
	e.ok("queue", "add", base+"/tone.wav")
	mark := e.sink.mark()
	e.do("queue.play", map[string]any{"index": 0})
	s := e.waitState("HTTP playback", func(s state) bool { return s.Player.State == "playing" })
	if s.Track == nil || s.Track.Path != base+"/tone.wav" {
		t.Fatalf("state = %s, want the HTTP track", s)
	}
	e.sink.waitTone(t, mark, fx.library[2].freq, 10*time.Second)

	t.Log("track.save refuses a stream")
	if f := e.reject("track.save", nil); f.Code != "failed" {
		t.Fatalf("track.save of an HTTP track error = %s, want failed", f.Code)
	}

	t.Log("queue.add appends M3U, PLS and feed entries")
	e.do("queue.add", map[string]any{"paths": []string{base + "/list.m3u"}})
	e.do("queue.add", map[string]any{"paths": []string{base + "/list.pls"}})
	e.do("queue.add", map[string]any{"paths": []string{base + "/feed.xml"}})
	want := []string{"tone", "Remote Charlie", "Remote Echo", "Remote Foxtrot", "Episode Two", "Episode One"}
	got := e.queueTitles()
	if len(got) != len(want) || !sameList(got[1:], want[1:]) {
		t.Fatalf("queue after queue.add = %v, want %v", got, want)
	}
	if s := e.state(); s.title() != got[0] || s.Player.State != "playing" {
		t.Fatalf("queue.add without play changed the playback: %s", s)
	}
	mark = e.sink.mark()
	e.do("queue.play", map[string]any{"index": 4})
	e.waitState("the episode", func(s state) bool { return s.title() == "Episode Two" })
	e.sink.waitTone(t, mark, fx.short[1].freq, 10*time.Second)
	if f := e.reject("queue.add", map[string]any{"paths": []string{base + "/missing.m3u"}}); f.Code != "failed" {
		t.Fatalf("queue.add of a missing playlist error = %s, want failed", f.Code)
	}

	t.Log("cliamp open performs play and queue links")
	mark = e.sink.mark()
	e.ok("open", "cliamp://play?url="+url.QueryEscape(base+"/tone.wav"))
	e.waitState("the play link", func(s state) bool {
		return s.Player.State == "playing" && s.Track != nil && s.Track.Path == base+"/tone.wav" && s.Player.Position < 3
	})
	e.sink.waitTone(t, mark, fx.library[2].freq, 10*time.Second)
	total := e.state().Queue.Length
	e.ok("open", "cliamp://queue?url="+url.QueryEscape(base+"/ep2.wav"))
	s = e.waitState("the queue link", func(s state) bool { return s.Queue.Length == total+1 || s.Queue.PlayNext == 1 })
	if s.Track == nil || s.Track.Path != base+"/tone.wav" {
		t.Fatalf("the queue link interrupted playback: %s", s)
	}
	e.fails("open", "cliamp://play")
	e.fails("open", "https://example.com/not-a-cliamp-link.mp3")
}

// TestStartupSources passes local M3U and PLS files and a feed URL as
// arguments.
func TestStartupSources(t *testing.T) {
	srv := newMediaServer(t)
	e := newEnv(t)
	lib := fx.library
	m3u := filepath.Join(e.music, "local.m3u")
	if err := os.WriteFile(m3u, []byte("#EXTM3U\n#EXTINF:12,First Entry\n"+lib[0].path+"\n"+lib[1].path+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pls := filepath.Join(e.music, "local.pls")
	if err := os.WriteFile(pls, []byte("[playlist]\nFile1="+lib[2].path+"\nTitle1=PLS Entry\nNumberOfEntries=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.startDaemon("--auto-play", m3u, pls, srv.URL+"/feed.xml")
	e.waitState("the M3U plays", func(s state) bool { return s.Player.State == "playing" && s.title() == "First Entry" })
	e.sink.waitTone(t, 0, lib[0].freq, 10*time.Second)
	// The feed resolves in the background after the start.
	s := e.waitState("the feed entries", func(s state) bool { return s.Queue.Length == 5 })
	got := e.queueTitles()
	if want := []string{"First Entry", lib[1].title, "PLS Entry", "Episode Two", "Episode One"}; !sameList(got, want) {
		t.Fatalf("queue = %v, want %v (state %s)", got, want, s)
	}
}

// TestSlowStart gives a URL whose server answers late. cliamp asks for its type
// before the player starts, so a line on stderr names the URL without its login.
func TestSlowStart(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1500 * time.Millisecond)
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	p := newEnv(t).startDaemon(srv.URL + "/stream?api_key=secret")
	if want := "cliamp: loading " + srv.URL + "/stream\n"; !strings.Contains(p.out.String(), want) {
		t.Fatalf("output = %q, want %q", p.out.String(), want)
	}
}

// TestSkippedArguments gives a file that cliamp cannot play and a song.
func TestSkippedArguments(t *testing.T) {
	e := newEnv(t)
	ape := filepath.Join(e.music, "song.ape")
	if err := os.WriteFile(ape, []byte("APE"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := e.startDaemon(ape, fx.library[0].path)
	if want := "cliamp: no playable audio in " + ape + "\n"; !strings.Contains(p.out.String(), want) {
		t.Errorf("output = %q, want %q", p.out.String(), want)
	}
	if got := e.queueTitles(); !sameList(got, []string{fx.library[0].title}) {
		t.Errorf("queue = %q, want the song", got)
	}
}

// TestICYRadio plays a live MP3 stream with ICY metadata.
func TestICYRadio(t *testing.T) {
	requireFFmpeg(t)
	srv := newMediaServer(t)
	e := newEnv(t)
	e.writeConfig("provider = \"local\"\n")
	e.startDaemon()
	mark := e.sink.mark()
	e.do("queue.add", map[string]any{"paths": []string{srv.URL + "/radio"}, "play": true})
	e.sink.waitTone(t, mark, radioFreq, 15*time.Second)
	s := e.waitState("the first ICY title", func(s state) bool { return s.Track != nil && s.Track.StreamTitle == icyFirst })
	if s.Track.Title != "Live Song" || s.Track.Artist != "E2E Artist" || !s.Track.Stream {
		t.Fatalf("track = %+v, want the split ICY title", *s.Track)
	}
	if s.Player.Seekable {
		t.Errorf("a live stream reports seekable")
	}
	e.waitState("the second ICY title", func(s state) bool {
		return s.Track != nil && s.Track.Title == "Next Song" && s.Track.Artist == "Second Artist"
	})
	status := e.ok("status")
	if fields := statusFields(status); fields["Track"] != "Next Song" || fields["Artist"] != "Second Artist" {
		t.Fatalf("status:\n%s", status)
	}
	if f := e.reject("player.seek", map[string]any{"delta": 5}); f.Code != "conflict" {
		t.Fatalf("seek in a live stream error = %s, want conflict", f.Code)
	}
	e.ok("pause")
	e.waitState("pause", func(s state) bool { return s.Player.State == "paused" })
	mark = e.sink.mark()
	e.ok("play")
	e.sink.waitTone(t, mark, radioFreq, 15*time.Second)
}

// TestEncodedFormats plays each encoded format and checks its tags.
func TestEncodedFormats(t *testing.T) {
	requireFFmpeg(t)
	for _, ext := range []string{"mp3", "flac", "ogg", "opus", "m4a", "wv", "mka", "mkv"} {
		tn, ok := fx.encoded[ext]
		if !ok {
			continue
		}
		t.Run(ext, func(t *testing.T) {
			e := newEnv(t)
			e.startDaemon("--auto-play", tn.path)
			s := e.waitState("playing", state.plays)
			if ext == "wv" || ext == "mka" || ext == "mkv" {
				// cliamp reads no WavPack or Matroska tags. The title is the file name.
				if s.Track == nil || s.Track.Title != "tone" {
					t.Fatalf("track = %+v, want the title %q", s.Track, "tone")
				}
			} else if s.Track == nil || s.Track.Title != tn.title || s.Track.Artist != "E2E Artist" || s.Track.Album != "E2E Album" {
				t.Fatalf("tags = %+v, want %q by E2E Artist on E2E Album", s.Track, tn.title)
			}
			if !near(s.Player.Duration, tn.secs, 0.3) {
				t.Errorf("duration = %.2f, want %.0f", s.Player.Duration, tn.secs)
			}
			e.sink.waitTone(t, 0, tn.freq, 10*time.Second)
			e.waitState("the end of the track", func(s state) bool { return s.Player.State == "stopped" })
		})
	}
}

// TestOutputKeeps24BitAudio plays 24-bit files with a tone that is smaller
// than 1 step of a 16-bit sample. A 16-bit stage in the audio path turns the
// tone into silence.
func TestOutputKeeps24BitAudio(t *testing.T) {
	requireFFmpeg(t)
	const step16 = 1.0 / (1 << 15)
	for _, tc := range []struct {
		name, codec string
		args        []string
	}{
		{name: "tone.wav", codec: "pcm_s24le"},
		{name: "tone.m4a", codec: "alac", args: []string{"--bit-depth", "32"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			path := filepath.Join(e.root, tc.name)
			// The sine filter gives a tone with a peak of 1/8.
			out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi",
				"-i", "sine=frequency=500:sample_rate=44100:duration=4", "-ac", "2",
				"-af", "aformat=sample_fmts=dbl,volume=0.0001:precision=double", "-c:a", tc.codec, path).CombinedOutput()
			if err != nil {
				t.Skipf("no 24-bit fixture: %v: %s", err, out)
			}
			e.startDaemon(append(tc.args, "--auto-play", path)...)
			waitFor(t, 10*time.Second, "the quiet tone in the audio output", func() (bool, string) {
				var peak float64
				for _, w := range e.sink.since(0) {
					peak = max(peak, w.peak)
				}
				return peak > step16/4 && peak < step16, fmt.Sprintf("the highest peak is %g", peak)
			})
		})
	}
}
