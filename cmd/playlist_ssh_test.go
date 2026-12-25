package cmd

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/sshurl"
	"github.com/bjarneo/cliamp/resolve"
)

// installSSH writes a shell script with the given body as ssh. It returns the
// folder of the script, for PATH.
func installSSH(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake ssh binary is a shell script")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatalf("write fake ssh: %v", err)
	}
	return dir
}

// fakeSSH puts an ssh script first on PATH. The script writes its arguments,
// one per line, to the returned file and prints out.
func fakeSSH(t *testing.T, out string) string {
	t.Helper()
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("PATH", installSSH(t, "printf '%s\\n' \"$@\" > "+shellQuote(argsFile)+"\nprintf '%s\\n' "+shellQuote(out)))
	return argsFile
}

// sshArgs returns the arguments that the fake ssh received. The last one is
// the remote command.
func sshArgs(t *testing.T, argsFile string) []string {
	t.Helper()
	data, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("ssh was not called: %v", err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// remoteHost puts an ssh script first on PATH that runs the remote command on
// this computer. The command starts in the folder login, as after a login.
func remoteHost(t *testing.T, login string) {
	t.Helper()
	dir := installSSH(t, "for arg; do remote=$arg; done\ncd "+shellQuote(login)+" && exec sh -c \"$remote\"")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestSSHCommandsKeepPort(t *testing.T) {
	options := []string{"-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=5"}
	tests := []struct {
		name string
		host string   // the --ssh value and the host part of an ssh:// path
		want []string // ssh arguments before the remote command
	}{
		{"no port", "nas", slices.Concat(options, []string{"--", "nas"})},
		{"user", "me@nas", slices.Concat(options, []string{"--", "me@nas"})},
		{"port", "nas:2222", slices.Concat(options, []string{"-p", "2222", "--", "nas"})},
		{"user and port", "me@nas:2222", slices.Concat(options, []string{"-p", "2222", "--", "me@nas"})},
	}
	for _, tt := range tests {
		t.Run(tt.name+"/enrich", func(t *testing.T) {
			argsFile := fakeSSH(t, "123.4")
			if got := probeDuration("ssh://" + tt.host + "/music/a b.mp3"); got != 123 {
				t.Errorf("probeDuration() = %d, want 123", got)
			}
			args := sshArgs(t, argsFile)
			if got := args[:len(args)-1]; !slices.Equal(got, tt.want) {
				t.Errorf("ssh args = %q, want %q", got, tt.want)
			}
			if remote := args[len(args)-1]; !strings.Contains(remote, shellQuote("/music/a b.mp3")) {
				t.Errorf("remote command %q does not probe the track path", remote)
			}
		})
		t.Run(tt.name+"/create", func(t *testing.T) {
			argsFile := fakeSSH(t, "/music/a.mp3")
			got, err := sshFindAudio(tt.host, []string{"/music"})
			if err != nil {
				t.Fatalf("sshFindAudio() error = %v", err)
			}
			if !slices.Equal(got, []string{"/music/a.mp3"}) {
				t.Errorf("sshFindAudio() = %q, want [/music/a.mp3]", got)
			}
			args := sshArgs(t, argsFile)
			if got := args[:len(args)-1]; !slices.Equal(got, tt.want) {
				t.Errorf("ssh args = %q, want %q", got, tt.want)
			}
		})
	}
}

// find prints relative paths for a relative folder. An ssh:// path starts at
// the root of the remote host, so such a playlist did not play.
func TestSSHFindAudioGivesAbsolutePaths(t *testing.T) {
	login, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	live, dash := filepath.Join(login, "Music", "it's live", "one.mp3"), filepath.Join(login, "-print", "two.mp3")
	for _, song := range []string{live, dash} {
		if err := os.MkdirAll(filepath.Dir(song), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(song, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	remoteHost(t, login)

	tests := []struct{ path, want string }{
		{"Music/it's live", live},
		{"Music/it's live/one.mp3", live},
		{"~/Music", live},
		{"~/-print", dash}, // not an option of find
		{filepath.Join(login, "Music"), live},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got, err := sshFindAudio("nas", []string{tt.path})
			if err != nil {
				t.Fatalf("sshFindAudio(%q) error = %v", tt.path, err)
			}
			if !slices.Equal(got, []string{tt.want}) {
				t.Errorf("sshFindAudio(%q) = %q, want [%s]", tt.path, got, tt.want)
			}
		})
	}
}

// A remote folder gives the same files, in the same order, as a local one.
func TestSSHFindAudioMatchesLocalScan(t *testing.T) {
	login, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(login, ".music")
	for _, name := range []string{"10.mp3", "2.MP3", "Three.Flac", "sub/four.FLAC", "sub/._four.FLAC", "._2.mp3", ".trash/old.mp3", "cover.jpg"} {
		writeAudioFile(t, filepath.Join(root, name))
	}
	remoteHost(t, login)
	link := filepath.Join(login, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}

	// Some versions of find print 2 slashes after a trailing one.
	for _, tt := range []struct{ path, local string }{{root, root}, {root + "/", root}, {".music", root}, {link, link}, {"link", link}} {
		want, err := resolve.AudioFiles(tt.local, true)
		if err != nil || len(want) != 4 {
			t.Fatalf("AudioFiles(%q) = %q, %v, want 4 files", tt.local, want, err)
		}
		got, err := sshFindAudio("nas", []string{tt.path})
		if err != nil {
			t.Fatalf("sshFindAudio(%q) error = %v", tt.path, err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("sshFindAudio(%q) = %q, want %q", tt.path, got, want)
		}
	}
}

func TestSSHFindAudioFailures(t *testing.T) {
	const missing = "find: '/music': No such file or directory"
	tests := []struct {
		name    string
		ssh     string // script of the fake ssh
		want    []string
		wantErr string
	}{
		{"missing folder", `echo "` + missing + `" >&2; exit 1`, nil, "scan nas:/music: " + missing},
		{"refused login", "echo 'nas: Permission denied (publickey).' >&2; exit 255", nil, "scan nas:/music: nas: Permission denied (publickey)."},
		{"no message", "exit 255", nil, "scan nas:/music: exit status 255"},
		{"lost connection", "echo /music/a.mp3; echo 'Connection to nas closed.' >&2; exit 255", nil, "scan nas:/music: Connection to nas closed."},
		{"unreadable subfolder", `echo /music/a.mp3; echo "find: '/music/b': Permission denied" >&2; exit 1`, []string{"/music/a.mp3"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("PATH", installSSH(t, tt.ssh))
			got, err := sshFindAudio("nas", []string{"/music"})
			message := ""
			if err != nil {
				message = err.Error()
			}
			if message != tt.wantErr || !slices.Equal(got, tt.want) {
				t.Errorf("sshFindAudio() = %q, %q, want %q, %q", got, message, tt.want, tt.wantErr)
			}
		})
	}
}

// SSH playback has no ffmpeg, so a playlist holds no file that needs it.
func TestPlaylistCreateSSHSkipsFFmpegFormats(t *testing.T) {
	tests := []struct {
		name        string
		found       string
		want        []string
		wantWarning string
	}{
		{"no other format", "/music/a.mp3\n/music/b.FLAC\n/music/c.ogg\n/music/d.wav",
			[]string{"ssh://nas/music/a.mp3", "ssh://nas/music/b.FLAC", "ssh://nas/music/c.ogg", "ssh://nas/music/d.wav"}, ""},
		{"other formats", "/music/a.mp3\n/music/b.opus\n/music/c.M4A\n/music/d.m4a", []string{"ssh://nas/music/a.mp3"},
			"warning: skipped 3 files, because SSH playback does not support .m4a, .opus\n"},
		{"only other formats", "/music/b.wv", nil, "warning: skipped 1 file, because SSH playback does not support .wv\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupTestEnv(t)
			fakeSSH(t, tt.found)
			stderr, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
			if err != nil {
				t.Fatal(err)
			}
			defer stderr.Close()
			old := os.Stderr
			os.Stderr = stderr
			_, err = captureStdout(t, func() error { return PlaylistCreate("Live", []string{"/music"}, "nas", nil) })
			os.Stderr = old
			if (err == nil) != (tt.want != nil) {
				t.Fatalf("PlaylistCreate() error = %v, want tracks %q", err, tt.want)
			}

			prov, err := newProvider()
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			if prov.Exists("Live") {
				tracks, err := prov.Tracks("Live")
				if err != nil {
					t.Fatal(err)
				}
				for _, track := range tracks {
					got = append(got, track.Path)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("playlist holds %q, want %q", got, tt.want)
			}
			warning, err := os.ReadFile(stderr.Name())
			if err != nil || string(warning) != tt.wantWarning {
				t.Errorf("stderr = %q, %v, want %q", warning, err, tt.wantWarning)
			}
		})
	}
}

func TestSSHFindAudioRejectsBadHost(t *testing.T) {
	tests := []struct {
		name string
		host string
	}{
		{"ssh option", "-oProxyCommand=touch /tmp/x"},
		{"equals sign", "nas=1"},
		{"path in host", "nas/music"},
		{"empty", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			argsFile := fakeSSH(t, "/music/a.mp3")
			if _, err := sshFindAudio(tt.host, []string{"/music"}); err == nil {
				t.Fatalf("sshFindAudio(%q) error = nil, want an error", tt.host)
			}
			if _, err := os.Stat(argsFile); err == nil {
				t.Errorf("sshFindAudio(%q) ran ssh", tt.host)
			}
		})
	}
}

func TestSSHFindAudioRejectsLeadingDashPaths(t *testing.T) {
	tests := []struct {
		name  string
		paths []string
	}{
		{name: "leading dash primary", paths: []string{"-exec"}},
		{name: "leading dash delete", paths: []string{"/music", "-delete"}},
		{name: "empty path", paths: []string{""}},
		{name: "find negation operator", paths: []string{"!"}},
		{name: "find group operator", paths: []string{"("}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			argsFile := fakeSSH(t, "/music/a.mp3")
			if _, err := sshFindAudio("nas", tt.paths); err == nil {
				t.Fatalf("sshFindAudio(%q) error = nil, want an error", tt.paths)
			}
			if _, err := os.Stat(argsFile); err == nil {
				t.Errorf("sshFindAudio(%q) ran ssh", tt.paths)
			}
		})
	}
}

func TestBuildSSHURLRoundTrip(t *testing.T) {
	tests := []struct {
		name       string
		host       string
		remotePath string
		wantHost   string
		wantPort   string
	}{
		{name: "plain path", host: "nas", remotePath: "/music/song.mp3", wantHost: "nas"},
		{name: "special characters", host: "me@nas:2222", remotePath: "/music/Track #1 (100%)?.flac", wantHost: "me@nas", wantPort: "2222"},
		{name: "spaces and percent", host: "nas", remotePath: "/music/a b%20c.mp3", wantHost: "nas"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := buildSSHURL(tt.host, tt.remotePath)
			if err != nil {
				t.Fatalf("buildSSHURL() error = %v", err)
			}
			parsed, err := sshurl.Parse(raw)
			if err != nil {
				t.Fatalf("sshurl.Parse(%q) error = %v", raw, err)
			}
			if parsed.Host != tt.wantHost || parsed.Port != tt.wantPort || parsed.Path != tt.remotePath {
				t.Fatalf("parsed = %+v, want host=%q port=%q path=%q", parsed, tt.wantHost, tt.wantPort, tt.remotePath)
			}
		})
	}
}

func TestProbeDurationUsesInputFlagAndTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake ffprobe uses a shell script")
	}

	t.Run("passes -i before path", func(t *testing.T) {
		dir := t.TempDir()
		argsFile := filepath.Join(dir, "args")
		script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + shellQuote(argsFile) + "\nprintf '42.9\\n'\n"
		if err := os.WriteFile(filepath.Join(dir, "ffprobe"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir)

		got := probeDuration("-leading-dash.mp3")
		if got != 42 {
			t.Fatalf("probeDuration() = %d, want 42", got)
		}
		data, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatal(err)
		}
		args := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		if len(args) < 2 || args[len(args)-2] != "-i" || args[len(args)-1] != "file:-leading-dash.mp3" {
			t.Fatalf("ffprobe args = %q, want trailing -i file:-leading-dash.mp3", args)
		}
	})

	t.Run("cancels hung ffprobe on timeout", func(t *testing.T) {
		dir := t.TempDir()
		script := "#!/bin/sh\nexec sleep 10\n"
		if err := os.WriteFile(filepath.Join(dir, "ffprobe"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir)

		oldTimeout := probeTimeout
		probeTimeout = 100 * time.Millisecond
		defer func() { probeTimeout = oldTimeout }()

		start := time.Now()
		if got := probeDuration("/music/slow.mp3"); got != 0 {
			t.Fatalf("probeDuration() = %d, want 0 on timeout", got)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("probeDuration() took %v, want timeout near 100ms", elapsed)
		}
	})
}
