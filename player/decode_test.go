package player

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"

	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/playlist"
)

func TestIsHLS(t *testing.T) {
	if !isHLS(".m3u8") {
		t.Error(".m3u8 should be HLS")
	}
	for _, ext := range []string{".mp3", ".m3u", ".aac", ""} {
		if isHLS(ext) {
			t.Errorf("%q should not be HLS", ext)
		}
	}
}

func TestNeedsFFmpeg(t *testing.T) {
	tests := []struct {
		ext  string
		want bool
	}{
		{ext: ".aac", want: true},
		{ext: ".aacp", want: true},
		{ext: ".mp4", want: true},
		{ext: ".webm", want: true},
		{ext: ".wv", want: true},
		{ext: ".mka", want: true},
		{ext: ".mkv", want: true},
		{ext: ".opus", want: true},
		{ext: ".mp3", want: false},
		{ext: ".ogg", want: false},
	}

	for _, tt := range tests {
		if got := needsFFmpeg(tt.ext); got != tt.want {
			t.Errorf("needsFFmpeg(%q) = %v, want %v", tt.ext, got, tt.want)
		}
	}
}

// TestAudioExtensionsHaveADecoder checks that each extension that the
// playlist package accepts has a decoder route: a native decoder in
// decodeWithExt or the ffmpeg route in needsFFmpeg.
func TestAudioExtensionsHaveADecoder(t *testing.T) {
	native := []string{".mp3", ".wav", ".flac", ".ogg"}
	for _, ext := range playlist.AudioExtensions() {
		if !needsFFmpeg(ext) && !slices.Contains(native, ext) {
			t.Errorf("%s has no decoder route: add it to needsFFmpeg or decodeWithExt", ext)
		}
	}
}

// The guide names each format that plays over SSH, and no other one.
func TestSSHGuideNamesTheFormats(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "docs", "ssh-streaming.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, _ := strings.Cut(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n## Supported Formats\n")
	section, _, _ = strings.Cut(section, "\n## ")
	for _, ext := range playlist.AudioExtensions() {
		if got, want := strings.Contains(section, "\n- `"+ext+"`"), PlaysOverSSH("/music/song"+ext); got != want {
			t.Errorf("the list of docs/ssh-streaming.md names %s: %v, want %v", ext, got, want)
		}
	}
}

func TestOpenSourceClassifiesHTTPResponse(t *testing.T) {
	tests := []struct {
		name    string
		chunked bool
		icy     bool
		live    bool
	}{
		{name: "chunked radio", chunked: true, icy: true, live: true},
		{name: "finite chunked file", chunked: true},
		{name: "content length"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.UserAgent(); got != httpclient.UserAgent {
					t.Errorf("User-Agent = %q, want %q", got, httpclient.UserAgent)
				}
				w.Header().Set("Content-Type", "audio/mpeg")
				if tt.icy {
					w.Header().Set("Icy-Name", "Test Radio")
				}
				if tt.chunked {
					w.WriteHeader(http.StatusOK)
					w.(http.Flusher).Flush()
					<-r.Context().Done()
					return
				}
				_, _ = w.Write([]byte("finite audio"))
			}))
			defer server.Close()

			src, err := openSource(t.Context(), server.URL, nil)
			if err != nil {
				t.Fatalf("openSource: %v", err)
			}
			defer src.body.Close()
			if src.live != tt.live {
				t.Fatalf("live = %v, want %v (Content-Length %d)", src.live, tt.live, src.contentLength)
			}
		})
	}
}

func TestOpenSSHSourceInterruptAndDoubleClose(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell fixture")
	}
	dir := t.TempDir()
	writeExecutable(t, filepath.Join(dir, "ssh"), "#!/bin/sh\nexec sleep 30\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	src, err := openSSHSource("ssh://host/music/song.wav")
	if err != nil {
		t.Fatalf("openSSHSource() error = %v", err)
	}
	rc, ok := src.body.(*sshReadCloser)
	if !ok {
		_ = src.body.Close()
		t.Fatalf("body type = %T, want *sshReadCloser", src.body)
	}

	readDone := make(chan error, 1)
	go func() {
		_, err := rc.Read(make([]byte, 8))
		readDone <- err
	}()
	rc.interrupt()
	select {
	case <-readDone:
	case <-time.After(2 * time.Second):
		t.Fatal("interrupt() did not unblock Read")
	}

	if err := rc.Close(); err != nil {
		t.Fatalf("first Close() error = %v", err)
	}
	if err := rc.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
}

// The decoder reported "mp3: EOF" for each failure of ssh, so a host that is
// down and a missing file looked like a damaged song.
func TestSSHFailureNamesTheReason(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell fixture")
	}
	tests := []struct {
		name, script, want string
	}{
		{
			"host is down",
			`echo 'ssh: connect to host nas port 22: Connection refused' >&2; exit 255`,
			"play at 0s: open source: ssh nas: connect to host nas port 22: Connection refused",
		},
		{
			"changed host key",
			`printf 'WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!\r\n\033[31mHost key verification failed.\033[0m\r\n' >&2; exit 255`,
			"play at 0s: open source: ssh nas: Host key verification failed.",
		},
		{
			"missing file",
			`echo 'cat: /music/song: No such file or directory' >&2; exit 1`,
			"play at 0s: open source: ssh nas: cat: /music/song: No such file or directory",
		},
		{"no message", "exit 255", "play at 0s: open source: ssh nas: exit status 255"},
		{"empty file", "exit 0", "play at 0s: open source: ssh nas: the remote file is empty"},
	}
	for _, tt := range tests {
		for _, ext := range []string{".mp3", ".flac", ".ogg", ".wav"} {
			t.Run(tt.name+ext, func(t *testing.T) {
				dir := t.TempDir()
				writeExecutable(t, filepath.Join(dir, "ssh"), "#!/bin/sh\n"+tt.script+"\n")
				t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

				p := &Player{sr: beep.SampleRate(44100), bitDepth: 16, resampleQuality: 1}
				tp, err := p.buildSource("ssh://nas/music/song"+ext, 0, 0, false, nil)
				if err == nil {
					tp.close()
					t.Fatal("buildSource() error = nil, want the reason")
				}
				if err.Error() != tt.want {
					t.Errorf("buildSource() error = %q, want %q", err, tt.want)
				}
			})
		}
	}
}

// The pipe of ssh ends in the same way after a dropped connection and after the
// last byte of the file. Only the exit code of ssh tells the difference.
func TestSSHDropNamesTheReason(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell fixture")
	}
	song, wav := testMP3(t), testWAV(t)
	const drop, reason = `echo 'client_loop: send disconnect: Broken pipe' >&2; exit 255`, "ssh nas: client_loop: send disconnect: Broken pipe"
	for _, tt := range []struct {
		name, ext string
		data      []byte
		end, want string
	}{
		{"dropped MP3", ".mp3", song[:len(song)/2], drop, reason},
		{"dropped WAV", ".wav", wav[:len(wav)/2], drop, reason},
		{"complete MP3", ".mp3", song, `echo 'a warning' >&2`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			payload := filepath.Join(dir, "payload")
			if err := os.WriteFile(payload, tt.data, 0o600); err != nil {
				t.Fatal(err)
			}
			writeExecutable(t, filepath.Join(dir, "ssh"), "#!/bin/sh\ncat \"$TEST_SSH_PAYLOAD\"\n"+tt.end+"\n")
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("TEST_SSH_PAYLOAD", payload)
			checkTrackEnd(t, "ssh://nas/music/song"+tt.ext, tt.want)
		})
	}
}

// A shared connection of ssh, as ControlPersist opens it, can keep stderr open
// after the ssh of the track ended. Neither a failure nor a stop waits for it.
func TestSSHDoesNotWaitForSharedConnection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell fixture")
	}
	wavData := testWAV(t)
	tests := []struct {
		name, script, wantErr string
	}{
		{"failure", `echo 'Connection closed' >&2; exit 255`, "ssh nas: Connection closed"},
		{"stop", `cat "$TEST_SSH_PAYLOAD"`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			payload, pidFile := filepath.Join(dir, "song.wav"), filepath.Join(dir, "pid")
			if err := os.WriteFile(payload, wavData, 0o600); err != nil {
				t.Fatal(err)
			}
			writeExecutable(t, filepath.Join(dir, "ssh"), "#!/bin/sh\nsleep 30 >/dev/null &\necho $! > \"$TEST_SSH_PID\"\n"+tt.script+"\n")
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("TEST_SSH_PAYLOAD", payload)
			t.Setenv("TEST_SSH_PID", pidFile)
			t.Cleanup(func() {
				data, err := os.ReadFile(pidFile)
				if err != nil {
					t.Fatal(err)
				}
				pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
				if err != nil {
					t.Fatal(err)
				}
				if sleep, err := os.FindProcess(pid); err == nil {
					_ = sleep.Kill()
				}
			})

			done := make(chan error, 1)
			go func() {
				p := &Player{sr: beep.SampleRate(44100), bitDepth: 16, resampleQuality: 1}
				tp, err := p.buildSource("ssh://nas/music/song.wav", 0, 0, false, nil)
				if err == nil {
					tp.close()
				}
				done <- err
			}()
			select {
			case err := <-done:
				if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
					t.Errorf("buildSource() error = %v, want %q", err, tt.wantErr)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("cliamp waits for the shared connection")
			}
		})
	}
}

func TestFormatExt(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "local mp3", path: "/music/song.mp3", want: ".mp3"},
		{name: "local flac upper", path: "/music/SONG.FLAC", want: ".flac"},
		{name: "url flac", path: "https://example.com/track.flac", want: ".flac"},
		{name: "url hls", path: "https://example.com/live/stream.m3u8", want: ".m3u8"},
		{name: "url subsonic view with format", path: "https://example.com/rest/stream.view?format=flac", want: ".flac"},
		{name: "url php falls back to mp3", path: "https://radio.example.com/stream.php?id=1", want: ".mp3"},
		{name: "url cgi with format query", path: "https://radio.example.com/listen.cgi?format=aac", want: ".aac"},
		{name: "url numeric bitrate suffix falls back to mp3", path: "https://radio.example.com/stream.128", want: ".mp3"},
		{name: "url ashx falls back to mp3", path: "https://radio.example.com/live.ashx", want: ".mp3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatExt(tt.path); got != tt.want {
				t.Errorf("formatExt(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}
