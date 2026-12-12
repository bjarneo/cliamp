package pluginservice

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func execTestAllowedBinaries() []string {
	if runtime.GOOS == "windows" {
		return []string{"cmd", "powershell"}
	}
	return []string{"echo", "false", "sleep", "sh"}
}

func execService(t *testing.T) (*Service, <-chan event) {
	t.Helper()
	events := make(chan event, 16)
	cfg := map[string]map[string]string{"": {"allowed_binaries": strings.Join(execTestAllowedBinaries(), ",")}}
	s := testService(t, "test", cfg, func(name string, data any) {
		select {
		case events <- event{name, data}:
		default:
			t.Error("unexpected extra process event")
		}
	})
	return s, events
}

func TestExecRunsAllowedBinary(t *testing.T) {
	s, events := execService(t)
	binary, argv, line := execOutputCommand()
	h := call(t, s, "exec.run", args{"binary": binary, "args": argv, "timeout": 1e12}).(args)
	wantEvent(t, events, "exec.stdout", args{"id": h["id"], "line": line})
	wantEvent(t, events, "exec.exit", args{"id": h["id"], "code": 0})
	if call(t, s, "exec.alive", h) != false || call(t, s, "exec.cancel", h) != false {
		t.Fatal("completed process is still active")
	}
}

func TestExecRejectsInvalidRequests(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	s := testService(t, "test", nil, nil)
	for _, tt := range []struct {
		name   string
		params args
		want   string
	}{
		{"unlisted binary", args{"binary": "not-allowed"}, "allowlist"},
		{"missing binary", args{"binary": "yt-dlp"}, "PATH"},
		{"cwd outside allowlist", args{"binary": "yt-dlp", "cwd": execDisallowedCWD()}, "cwd"},
		{"null argument", args{"binary": "yt-dlp", "args": []any{nil}}, "strings"},
		{"number argument", args{"binary": "yt-dlp", "args": []any{1}}, "string"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := callError(t, s, "exec.run", tt.params); !strings.Contains(got, tt.want) {
				t.Fatalf("error = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestExecPropagatesExitCode(t *testing.T) {
	s, events := execService(t)
	binary, argv := execFailureCommand()
	h := call(t, s, "exec.run", args{"binary": binary, "args": argv}).(args)
	wantEvent(t, events, "exec.exit", args{"id": h["id"], "code": 1})
}

func TestExecArgsIteratedSequentially(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	s, events := execService(t)
	t.Setenv("CLIAMP_TEST_SECRET", "hidden")
	h := call(t, s, "exec.run", args{"binary": "sh", "args": []string{"-c", `test -z "$CLIAMP_TEST_SECRET" && echo "$@" >&2`, "sh", "one", "two", "three"}}).(args)
	wantEvent(t, events, "exec.stderr", args{"id": h["id"], "line": "one two three"})
	wantEvent(t, events, "exec.exit", args{"id": h["id"], "code": 0})
}

func TestExecCancel(t *testing.T) {
	for _, mode := range []string{"cancel", "timeout", "close"} {
		t.Run(mode, func(t *testing.T) {
			s, events := execService(t)
			binary, argv := execSleepCommand(10)
			p := args{"binary": binary, "args": argv}
			if mode == "timeout" {
				p["timeout"] = 0.1
			}
			h := call(t, s, "exec.run", p).(args)
			switch mode {
			case "cancel":
				if call(t, s, "exec.alive", h) != true || call(t, s, "exec.cancel", h) != true {
					t.Fatal("cannot cancel live process")
				}
			case "close":
				s.Close()
			}
			wantEvent(t, events, "exec.exit", args{"id": h["id"], "code": -1})
		})
	}
}

func TestExecConcurrencyCap(t *testing.T) {
	s, _ := execService(t)
	binary, argv := execSleepCommand(10)
	p := args{"binary": binary, "args": argv}
	for i := range 6 {
		if i < execMaxPerPlugin {
			call(t, s, "exec.run", p)
		} else if err := callError(t, s, "exec.run", p); !strings.Contains(err, "concurrency cap") {
			t.Fatal(err)
		}
	}
}

func TestExecHandleOutlivesCall(t *testing.T) {
	s, events := execService(t)
	binary, argv := execSleepCommand(10)
	params, err := json.Marshal(args{"binary": binary, "args": argv})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	h, err := s.Call(ctx, "exec.run", params)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	other := testService(t, "other", nil, nil)
	if call(t, other, "exec.cancel", h.(args)) != false {
		t.Fatal("another plugin canceled the process")
	}
	if call(t, s, "exec.cancel", h.(args)) != true {
		t.Fatal("the handle expired with the call")
	}
	wantEvent(t, events, "exec.exit", args{"id": h.(args)["id"], "code": -1})
}

func TestExecSharedOutputLimit(t *testing.T) {
	var bytes atomic.Int64
	s := testService(t, "test", nil, func(name string, data any) {
		bytes.Add(int64(len(data.(args)["line"].(string)) + 1))
	})
	line := strings.Repeat("a", (64<<10)-1) + "\n"
	// Both streams fit separately, but their combined size exceeds the cap.
	stream := func() io.ReadCloser {
		return io.NopCloser(strings.NewReader(strings.Repeat(line, 48)))
	}
	s.drainOutput(t.Context(), 1, stream(), stream())
	if got := bytes.Load(); got != execMaxOutputBytes {
		t.Fatalf("emitted %d bytes, want %d", got, execMaxOutputBytes)
	}
}

func TestExecPipeStreamStopsCallbacksAfterCancel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	var lines atomic.Int64
	done := make(chan struct{})
	var s *Service
	s = testService(t, "test", map[string]map[string]string{"": {"allowed_binaries": "sh"}}, func(name string, data any) {
		switch name {
		case "exec.stdout":
			if lines.Add(1) == 1 {
				h, _ := json.Marshal(args{"id": data.(args)["id"]})
				if _, err := s.Call(t.Context(), "exec.cancel", h); err != nil {
					t.Error(err)
				}
			}
		case "exec.exit":
			close(done)
		}
	})
	call(t, s, "exec.run", args{"binary": "sh", "args": []string{"-c", `i=0; while [ $i -lt 5000 ]; do echo line-$i; i=$((i+1)); done`}})
	select {
	case <-done:
		if n := lines.Load(); n != 1 {
			t.Fatalf("stdout count = %d, want 1", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no exit after cancel")
	}
}

func execOutputCommand() (binary string, args []string, wantLine string) {
	if runtime.GOOS == "windows" {
		// cmd exits immediately after echo and closes stdout cleanly; PowerShell's
		// slower startup and stdout-close timing left on_exit pending on CI.
		return "cmd", []string{"/c", "echo", "hello", "world"}, "hello world"
	}
	return "echo", []string{"hello", "world"}, "hello world"
}

func execFailureCommand() (binary string, args []string) {
	if runtime.GOOS == "windows" {
		return "powershell", []string{"-NoProfile", "-Command", "exit 1"}
	}
	return "false", nil
}

func execSleepCommand(seconds int) (binary string, args []string) {
	if runtime.GOOS == "windows" {
		return "powershell", []string{"-NoProfile", "-Command", fmt.Sprintf("Start-Sleep -Seconds %d", seconds)}
	}
	return "sleep", []string{strconv.Itoa(seconds)}
}

func execDisallowedCWD() string {
	if runtime.GOOS == "windows" {
		if root := os.Getenv("WINDIR"); root != "" {
			return root
		}
		return `C:\Windows`
	}
	return "/etc"
}

// A line longer than the scanner buffer stops the scan. The pipe must still
// drain, or the process blocks on a full pipe until its timeout.
func TestExecDrainsOverlongLine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	tests := []struct {
		name   string
		script string
	}{
		{"stdout", `printf "%2097152s" x`},
		{"stderr", `printf "%2097152s" x >&2`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, events := execService(t)
			h := call(t, s, "exec.run", args{"binary": "sh", "args": []string{"-c", tt.script}, "timeout": 10})
			wantEvent(t, events, "exec.exit", args{"id": h.(args)["id"], "code": 0})
		})
	}
}

// A background child inherits the output pipes. Close must not wait for it.
func TestExecStopAllWithBackgroundChild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	tests := []struct {
		name   string
		script string // starts a child that writes its PID to $1 and runs for 5 s
		need   string // a binary that the script needs
		killed bool   // the group kill stops the child
	}{
		{"child in the process group", `sh -c 'echo $$ > "$1"; exec sleep 5' sh "$1" &`, "", true},
		{"child in its own session", `setsid sh -c 'echo $$ > "$1"; exec sleep 5' sh "$1" &`, "setsid", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.need != "" {
				if _, err := exec.LookPath(tt.need); err != nil {
					t.Skipf("%s is not available", tt.need)
				}
			}
			pidFile := filepath.Join(t.TempDir(), "pid")
			s, events := execService(t)
			h := call(t, s, "exec.run", args{"binary": "sh", "args": []string{"-c", tt.script + " echo started", "sh", pidFile}})
			wantEvent(t, events, "exec.stdout", args{"id": h.(args)["id"], "line": "started"})
			var pid int
			for deadline := time.Now().Add(5 * time.Second); pid == 0; {
				data, _ := os.ReadFile(pidFile)
				pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
				if pid == 0 && time.Now().After(deadline) {
					t.Fatal("the child did not write its PID")
				}
				time.Sleep(5 * time.Millisecond)
			}
			child, err := os.FindProcess(pid)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { child.Kill() })

			start := time.Now()
			s.Close()
			if elapsed := time.Since(start); elapsed > time.Second {
				t.Errorf("Close took %v, want less than 1s", elapsed)
			}
			if !tt.killed {
				return
			}
			for deadline := time.Now().Add(2 * time.Second); child.Signal(syscall.Signal(0)) == nil; {
				if time.Now().After(deadline) {
					t.Fatal("the child still runs after Close")
				}
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
}

func TestResolveAllowedBinaries(t *testing.T) {
	tests := []struct {
		name string
		cfg  map[string]map[string]string
		want []string
	}{
		{"nil cfg", nil, defaultAllowedBinaries},
		{"no top-level", map[string]map[string]string{"x": {"k": "v"}}, defaultAllowedBinaries},
		{"empty allowed_binaries", map[string]map[string]string{"": {"allowed_binaries": "  "}}, defaultAllowedBinaries},
		{"extends default", map[string]map[string]string{"": {"allowed_binaries": "ffprobe, yt-dlp ,curl"}},
			[]string{"yt-dlp", "ffmpeg", "ffprobe", "curl"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveAllowedBinaries(tt.cfg)
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("got %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestExecBlocksDangerousYTDLPFlags(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	s := testService(t, "test", nil, nil)
	tests := []struct {
		name    string
		binary  string
		args    []string
		blocked string
	}{
		{"--exec", "yt-dlp", []string{"--exec", "id", "https://example.com"}, "--exec"},
		{"--exec=", "yt-dlp", []string{"--exec=id", "https://example.com"}, "--exec"},
		{"--exec-before-download", "yt-dlp", []string{"--exec-before-download", "id"}, "--exec-before-download"},
		{"--exec-before-download=", "yt-dlp", []string{"--exec-before-download=id"}, "--exec-before-download"},
		{"--config-locations", "yt-dlp", []string{"--config-locations", "/tmp/cfg"}, "--config-locations"},
		{"--config-locations=", "yt-dlp", []string{"--config-locations=/tmp/cfg"}, "--config-locations"},
		{"--config-location", "yt-dlp", []string{"--config-location", "/tmp/cfg"}, "--config-location"},
		{"--config-location=", "yt-dlp", []string{"--config-location=/tmp/cfg"}, "--config-location"},
		{"--plugin-dirs", "yt-dlp", []string{"--plugin-dirs", "/tmp/plugs"}, "--plugin-dirs"},
		{"--plugin-dirs=", "yt-dlp", []string{"--plugin-dirs=/tmp/plugs"}, "--plugin-dirs"},
		{"flag after url", "yt-dlp", []string{"https://example.com", "--exec=id"}, "--exec"},
		{"allowed flag passes flag check", "yt-dlp", []string{"--version"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotErr := callError(t, s, "exec.run", args{"binary": tt.binary, "args": tt.args})
			if tt.blocked != "" {
				if !strings.Contains(gotErr, "flag not allowed") || !strings.Contains(gotErr, tt.blocked) {
					t.Errorf("err = %q, want flag not allowed for %q", gotErr, tt.blocked)
				}
			} else if strings.Contains(gotErr, "flag not allowed") {
				t.Errorf("allowed flag was blocked: %q", gotErr)
			}
		})
	}
}

func TestExecFFmpegOutputPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgDir := filepath.Join(home, ".config", "cliamp")
	if err := os.MkdirAll(filepath.Join(cfgDir, "plugins"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLIAMP_CONFIG_DIR", cfgDir)
	t.Setenv("PATH", t.TempDir())
	s := testService(t, "test", nil, nil)

	tmpOut := filepath.Join(os.TempDir(), "out.mp3")
	if runtime.GOOS != "windows" {
		tmpOut = "/tmp/out.mp3"
	}
	disallowed := execDisallowedCWD()
	disallowedFile := filepath.Join(disallowed, "evil")
	if runtime.GOOS != "windows" {
		disallowedFile = "/etc/evil"
	}

	tests := []struct {
		name      string
		args      []string
		cwd       string
		wantAllow bool
		wantSub   string
	}{
		{
			name:      "stdout dash output",
			args:      []string{"-i", "in.mp3", "-f", "s16le", "-"},
			wantAllow: true,
		},
		{
			name:      "stdout pipe output",
			args:      []string{"-i", "in.mp3", "-f", "s16le", "pipe:1"},
			wantAllow: true,
		},
		{
			name:      "dev null output",
			args:      []string{"-i", "in.mp3", "-f", "null", "/dev/null"},
			wantAllow: true,
		},
		{
			name:      "NUL output",
			args:      []string{"-i", "in.mp3", "-f", "null", "NUL"},
			wantAllow: true,
		},
		{
			name:      "temp file output",
			args:      []string{"-i", "in.mp3", tmpOut},
			wantAllow: true,
		},
		{
			name:      "file protocol temp output",
			args:      []string{"-i", "in.mp3", "file:" + tmpOut},
			wantAllow: true,
		},
		{
			name:      "transcode flags and temp output",
			args:      []string{"-y", "-hide_banner", "-loglevel", "error", "-i", disallowedFile, "-vn", "-ar", "44100", "-ac", "2", "-c:a", "libmp3lame", "-b:a", "192k", tmpOut},
			wantAllow: true,
		},
		{
			name:      "allowed progress and log flags",
			args:      []string{"-i", "in.mp3", "-progress", "-", "-passlogfile", filepath.Join(os.TempDir(), "pass"), "-vstats_file", filepath.Join(os.TempDir(), "vstats.log"), "-sdp_file", filepath.Join(os.TempDir(), "out.sdp"), "-af", "equalizer=f=1000:width_type=o:width=2:g=3", tmpOut},
			wantAllow: true,
		},
		{
			name:      "relative output inside allowed cwd",
			args:      []string{"-i", "in.mp3", "out.mp3"},
			cwd:       os.TempDir(),
			wantAllow: true,
		},
		{
			name:      "version query without output",
			args:      []string{"-version"},
			wantAllow: true,
		},
		{
			name:    "blocks system path output",
			args:    []string{"-i", "in.mp3", disallowedFile},
			wantSub: "output path not allowed for ffmpeg",
		},
		{
			name:    "blocks output after boolean flag",
			args:    []string{"-i", "in.mp3", "-y", disallowedFile},
			wantSub: "output path not allowed for ffmpeg",
		},
		{
			name:    "blocks output after unknown flag",
			args:    []string{"-i", "in.mp3", "-unknown_flag", disallowedFile},
			wantSub: "output path not allowed for ffmpeg",
		},
		{
			name:    "blocks second disallowed output",
			args:    []string{"-i", "in.mp3", tmpOut, disallowedFile},
			wantSub: "output path not allowed for ffmpeg",
		},
		{
			name:    "blocks config.toml output",
			args:    []string{"-i", "in.mp3", filepath.Join(cfgDir, "config.toml")},
			wantSub: "output path not allowed for ffmpeg",
		},
		{
			name:    "blocks trust manifest output",
			args:    []string{"-i", "in.mp3", filepath.Join(cfgDir, "plugins", ".trust.json")},
			wantSub: "output path not allowed for ffmpeg",
		},
		{
			name:    "blocks tilde config.toml output",
			args:    []string{"-i", "in.mp3", "~/.config/cliamp/config.toml"},
			wantSub: "output path not allowed for ffmpeg",
		},
		{
			name:    "blocks file protocol output",
			args:    []string{"-i", "in.mp3", "file:" + disallowedFile},
			wantSub: "output path not allowed for ffmpeg",
		},
		{
			name:    "blocks file triple slash protocol output",
			args:    []string{"-i", "in.mp3", "file://" + disallowedFile},
			wantSub: "output path not allowed for ffmpeg",
		},
		{
			name:    "blocks uppercase FILE protocol output",
			args:    []string{"-i", "in.mp3", "FILE:" + disallowedFile},
			wantSub: "output path not allowed for ffmpeg",
		},
		{
			name:    "blocks nested protocol wrapper",
			args:    []string{"-i", "in.mp3", "async:file:" + disallowedFile},
			wantSub: "output path not allowed for ffmpeg",
		},
		{
			name:    "blocks subfile protocol options",
			args:    []string{"-i", "in.mp3", "subfile,,start,0,,:file:" + disallowedFile},
			wantSub: "output path not allowed for ffmpeg",
		},
		{
			name:    "blocks unix socket protocol",
			args:    []string{"-i", "in.mp3", "unix:/tmp/cliamp.sock"},
			wantSub: "output path not allowed for ffmpeg",
		},
		{
			name:    "blocks arbitrary pipe descriptor",
			args:    []string{"-i", "in.mp3", "pipe:3"},
			wantSub: "output path not allowed for ffmpeg",
		},
		{
			name:    "blocks tee muxer",
			args:    []string{"-i", "in.mp3", "-f", "tee", tmpOut},
			wantSub: "output format not allowed for ffmpeg: tee",
		},
		{
			name:    "blocks -progress outside allowlist",
			args:    []string{"-progress", disallowedFile, "-i", "in.mp3", "-f", "null", "-"},
			wantSub: "output path not allowed for ffmpeg flag -progress",
		},
		{
			name:    "blocks -progress= outside allowlist",
			args:    []string{"-progress=" + disallowedFile, "-i", "in.mp3", "-f", "null", "-"},
			wantSub: "output path not allowed for ffmpeg flag -progress",
		},
		{
			name:    "blocks -vstats_file outside allowlist",
			args:    []string{"-i", "in.mp3", "-vstats_file", disallowedFile, "-f", "null", "-"},
			wantSub: "output path not allowed for ffmpeg flag -vstats_file",
		},
		{
			name:    "blocks -sdp_file outside allowlist",
			args:    []string{"-i", "in.mp3", "-sdp_file", disallowedFile, "-f", "null", "-"},
			wantSub: "output path not allowed for ffmpeg flag -sdp_file",
		},
		{
			name:    "blocks -passlogfile outside allowlist",
			args:    []string{"-i", "in.mp3", "-passlogfile", disallowedFile, "-f", "null", "-"},
			wantSub: "output path not allowed for ffmpeg flag -passlogfile",
		},
		{
			name:    "blocks -passlogfile:v outside allowlist",
			args:    []string{"-i", "in.mp3", "-passlogfile:v", disallowedFile, "-f", "null", "-"},
			wantSub: "output path not allowed for ffmpeg flag -passlogfile:v",
		},
		{
			name:    "blocks -filter_complex_script outside allowlist",
			args:    []string{"-i", "in.mp3", "-filter_complex_script", disallowedFile, "-f", "null", "-"},
			wantSub: "flag not allowed for ffmpeg: -filter_complex_script",
		},
		{
			name:    "blocks -filter_complex_script even inside allowlist",
			args:    []string{"-i", "in.mp3", "-filter_complex_script", filepath.Join(os.TempDir(), "graph.txt"), "-f", "null", "-"},
			wantSub: "flag not allowed for ffmpeg: -filter_complex_script",
		},
		{
			name:    "blocks -filter_script even inside allowlist",
			args:    []string{"-i", "in.mp3", "-filter_script", filepath.Join(os.TempDir(), "graph.txt"), "-f", "null", "-"},
			wantSub: "flag not allowed for ffmpeg: -filter_script",
		},
		{
			name:    "blocks -/option file loader outside allowlist",
			args:    []string{"-i", "in.mp3", "-/filter_complex", disallowedFile, "-f", "null", "-"},
			wantSub: "flag not allowed for ffmpeg: -/filter_complex",
		},
		{
			name:    "blocks -/progress file loader even inside allowlist",
			args:    []string{"-i", "in.mp3", "-/progress", filepath.Join(os.TempDir(), "arg.txt"), "-f", "null", "-"},
			wantSub: "flag not allowed for ffmpeg: -/progress",
		},
		{
			name:    "blocks ametadata file option in -af",
			args:    []string{"-i", "in.mp3", "-af", "ametadata=mode=print:file=" + disallowedFile, "-f", "null", "-"},
			wantSub: "file option not allowed in ffmpeg filter flag: -af",
		},
		{
			name:    "blocks ametadata positional file in -af",
			args:    []string{"-i", "in.mp3", "-af", "ametadata=print:::::" + disallowedFile, "-f", "null", "-"},
			wantSub: "file option not allowed in ffmpeg filter flag: -af",
		},
		{
			name:    "blocks ssim stats_file in -vf",
			args:    []string{"-i", "in.mp3", "-vf", "ssim=stats_file=" + disallowedFile, "-f", "null", "-"},
			wantSub: "file option not allowed in ffmpeg filter flag: -vf",
		},
		{
			name:    "blocks relative config.toml when cwd is config dir",
			args:    []string{"-i", "in.mp3", "config.toml"},
			cwd:     cfgDir,
			wantSub: "output path not allowed for ffmpeg",
		},
		{
			name:    "blocks relative trust file when cwd is config dir",
			args:    []string{"-i", "in.mp3", filepath.Join("plugins", ".trust.json")},
			cwd:     cfgDir,
			wantSub: "output path not allowed for ffmpeg",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotErr := callError(t, s, "exec.run", args{"binary": "ffmpeg", "args": tt.args, "cwd": tt.cwd})
			if tt.wantAllow {
				if !strings.Contains(gotErr, "PATH") {
					t.Fatalf("allowed ffmpeg args were blocked: %q", gotErr)
				}
				return
			}
			if !strings.Contains(gotErr, tt.wantSub) {
				t.Fatalf("err = %q, want substring %q", gotErr, tt.wantSub)
			}
		})
	}
}

func TestValidateFFmpegArgsTildeAndCWD(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cfg := filepath.Join(home, ".config", "cliamp")
	music := filepath.Join(home, "Music", "cliamp")
	t.Setenv("CLIAMP_CONFIG_DIR", cfg)

	rules := loadWriteRules()
	// Remove temp roots so fakeHome behaves like a real home directory outside /tmp.
	var tempRoots []string
	for _, tmp := range []string{"/tmp", os.TempDir()} {
		if canon, ok := canonicalExistingPath(tmp); ok {
			tempRoots = append(tempRoots, canon)
		}
	}
	filtered := make([]string, 0, len(rules.allow))
	for _, dir := range rules.allow {
		isTemp := false
		for _, tr := range tempRoots {
			if dir == tr {
				isTemp = true
				break
			}
		}
		if !isTemp {
			filtered = append(filtered, dir)
		}
	}
	rules.allow = filtered

	tests := []struct {
		name      string
		args      []string
		cwd       string
		wantAllow bool
	}{
		{"tilde bashrc blocked", []string{"-i", "in.mp3", "~/.bashrc"}, "", false},
		{"tilde config.toml blocked", []string{"-i", "in.mp3", "~/.config/cliamp/config.toml"}, "", false},
		{"tilde trust.json blocked", []string{"-i", "in.mp3", "~/.config/cliamp/plugins/.trust.json"}, "", false},
		{"file protocol tilde bashrc blocked", []string{"-i", "in.mp3", "file:~/.bashrc"}, "", false},
		{"other user tilde blocked", []string{"-i", "in.mp3", "~root/.bashrc"}, "", false},
		{"tilde music dir allowed", []string{"-i", "in.mp3", "~/Music/cliamp/out.mp3"}, "", true},
		{"report blocked outside writable cwd", []string{"-report", "-i", "in.mp3", "-f", "null", "-"}, home, false},
		{"vstats blocked outside writable cwd", []string{"-vstats", "-i", "in.mp3", "-f", "null", "-"}, home, false},
		{"report allowed inside writable cwd", []string{"-report", "-i", "in.mp3", "-f", "null", "-"}, music, true},
		{"vstats allowed inside writable cwd", []string{"-vstats", "-i", "in.mp3", "-f", "null", "-"}, music, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reason := validateFFmpegArgsWith(tt.args, tt.cwd, rules.allows)
			if tt.wantAllow && reason != "" {
				t.Fatalf("validateFFmpegArgsWith(%v) rejected: %s", tt.args, reason)
			}
			if !tt.wantAllow && reason == "" {
				t.Fatalf("validateFFmpegArgsWith(%v) allowed, want rejection", tt.args)
			}
		})
	}
}
