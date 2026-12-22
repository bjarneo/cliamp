//go:build linux

package spotify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeAudioTools makes PATH hold only fake programs, so no test touches the
// audio server of the user.
type fakeAudioTools struct {
	dir   string
	sleep string
}

func newFakeAudioTools(t *testing.T) *fakeAudioTools {
	t.Helper()
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}
	f := &fakeAudioTools{dir: t.TempDir(), sleep: sleep}
	t.Setenv("PATH", f.dir)
	f.write(t, "modules", "")
	f.write(t, "seq", "100")
	f.script(t, "pactl", `echo "$*" >> DIR/pactl.log
case "$1" in
load-module) read -r n < DIR/seq; echo $((n + 1)) > DIR/seq; echo "$n"
  printf '%s\t%s\t%s\t\n' "$n" "$2" "$3 $4" >> DIR/modules ;;
list) while IFS= read -r line; do printf '%s\n' "$line"; done < DIR/modules ;;
esac`)
	f.script(t, "parec", "exec SLEEP 60")
	return f
}

func (f *fakeAudioTools) write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *fakeAudioTools) script(t *testing.T, name, body string) string {
	t.Helper()
	body = strings.NewReplacer("DIR", f.dir, "SLEEP", f.sleep).Replace(body)
	path := filepath.Join(f.dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// pactl returns the module commands so far, without the audio parameters.
func (f *fakeAudioTools) pactl(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, "pactl.log"))
	if err != nil {
		t.Fatal(err)
	}
	var cmds []string
	for line := range strings.Lines(string(data)) {
		if cmd, _, _ := strings.Cut(strings.TrimSpace(line), " rate="); strings.Contains(cmd, "load-module") {
			cmds = append(cmds, cmd)
		}
	}
	return cmds
}

// options returns the options for a fake Soloist that srv answers.
func (f *fakeAudioTools) options(t *testing.T, srv *fakeSoloistWSServer) SoloistOptions {
	t.Helper()
	u, err := url.Parse(srv.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	bin := f.script(t, "soloist", fmt.Sprintf(`if [ "$1" = --version ]; then echo "soloist 2.1.0 build %s"; exit 0; fi
while [ $# -gt 0 ]; do [ "$1" = --data-dir ] && data=$2; shift; done
printf %s > "$data/ws.addr"
printf %s > "$data/ws.port"
exec SLEEP 60`, time.Now().Format(time.DateOnly), u.Hostname(), u.Port()))
	return SoloistOptions{APIKey: "key", BinaryPath: bin, DataDir: t.TempDir(), CacheDir: t.TempDir()}
}

// Without capture, the EQ has no effect on Soloist, so the hint must name what
// the user has to install or to start.
func TestSoloistCaptureProbeNamesTheGap(t *testing.T) {
	for _, tt := range []struct {
		name             string
		pactl            string // body of the pactl script, empty when pactl is missing
		recorder         string
		wantMode, wantIn string
	}{
		{name: "no pactl", recorder: "parec", wantIn: "needs pactl on PATH"},
		{name: "no recorder", pactl: "exit 0", wantIn: "needs parec or pw-record on PATH"},
		{name: "no server", pactl: "echo 'Connection failure: Connection refused' >&2; exit 1", recorder: "parec", wantIn: "Connection refused"},
		{name: "parec", pactl: "exit 0", recorder: "parec", wantMode: "pipewire-capture"},
		{name: "pw-record", pactl: "exit 0", recorder: "pw-record", wantMode: "pipewire-capture"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tools := &fakeAudioTools{dir: t.TempDir()}
			t.Setenv("PATH", tools.dir)
			if tt.pactl != "" {
				tools.script(t, "pactl", tt.pactl)
			}
			if tt.recorder != "" {
				tools.script(t, tt.recorder, "exit 0")
			}
			mode, hint := soloistCaptureProbe(false)
			if mode != tt.wantMode || (hint == "") != (tt.wantIn == "") || !strings.Contains(hint, tt.wantIn) {
				t.Errorf("soloistCaptureProbe() = (%q, %q), want mode %q and a hint with %q", mode, hint, tt.wantMode, tt.wantIn)
			}
		})
	}
}

// A restart of the audio server ends the capture process and removes the sink
// that Soloist plays to. The next track needs a new sink, capture and Soloist.
func TestSoloistRestartsEndedCapture(t *testing.T) {
	tools := newFakeAudioTools(t)
	c := newSoloistController(tools.options(t, newFakeSoloistWSServer(t)))
	defer c.Close()
	if !c.UsesPCMCapture() {
		t.Fatal("UsesPCMCapture() = false, want true")
	}
	oldDaemon, oldCapture, err := c.ensureDaemon(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	if d, capObj, err := c.ensureDaemon(t.Context(), true); err != nil || d != oldDaemon || capObj != oldCapture {
		t.Fatalf("second ensureDaemon() = (%p, %p, %v), want the same daemon and capture", d, capObj, err)
	}

	_ = oldCapture.cmd.Process.Kill()
	<-oldCapture.readDone
	d, capObj, err := c.ensureDaemon(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := capObj.Ring().Err(); err != nil {
		t.Errorf("capture of the next track = %v, want no error", err)
	}
	if d == oldDaemon || oldDaemon.alive() {
		t.Error("the old Soloist runs on without its sink")
	}
	want := []string{
		"load-module module-null-sink sink_name=" + oldCapture.sinkName,
		"unload-module 100",
		"load-module module-null-sink sink_name=" + capObj.sinkName,
	}
	if got := tools.pactl(t); !slices.Equal(got, want) {
		t.Errorf("pactl commands = %q, want %q", got, want)
	}
}

// A restarted audio server counts its modules from the start again, so the id
// of the lost sink can belong to a module of another program.
func TestSoloistCaptureKeepsForeignModule(t *testing.T) {
	tools := newFakeAudioTools(t)
	c, err := newSoloistCapture()
	if err != nil {
		t.Fatal(err)
	}
	tools.write(t, "modules", c.moduleID+"\tmodule-null-sink\tsink_name=other rate=48000\t\n")
	c.Close()
	if got := tools.pactl(t); len(got) != 1 {
		t.Errorf("pactl commands = %q, want only the load-module command", got)
	}
}

// A cliamp that crashed leaves its sink in the audio settings of the user.
func TestSoloistCaptureUnloadsLostSinks(t *testing.T) {
	tools := newFakeAudioTools(t)
	ended := exec.Command(tools.sleep, "0")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	tools.write(t, "modules", fmt.Sprintf(
		"1\tmodule-null-sink\tsink_name=cliamp_soloist_%d_1 rate=44100\t\n"+
			"2\tmodule-null-sink\tsink_name=cliamp_soloist_%d_1 rate=44100\t\n"+
			"3\tmodule-null-sink\tsink_name=other rate=44100\t\n",
		ended.Process.Pid, os.Getppid()))
	c, err := newSoloistCapture()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	want := []string{"unload-module 1", "load-module module-null-sink sink_name=" + c.sinkName}
	if got := tools.pactl(t); !slices.Equal(got, want) {
		t.Errorf("pactl commands = %q, want %q", got, want)
	}
}

// A killed cliamp cannot stop Soloist, so the kernel has to do it. The test
// runs itself as the cliamp to kill.
func TestSoloistEndsWithKilledCliamp(t *testing.T) {
	if dir := os.Getenv("CLIAMP_TEST_SOLOIST_DIR"); dir != "" {
		opts := SoloistOptions{APIKey: "key", BinaryPath: filepath.Join(dir, "soloist"), DataDir: dir, CacheDir: dir}
		_, err := startSoloistDaemon(t.Context(), opts, "")
		t.Fatal(err)
	}
	tools := newFakeAudioTools(t)
	tools.script(t, "soloist", `[ "$1" = --version ] && exit 0
echo $$ > DIR/pid
exec SLEEP 60`)
	cliamp := exec.Command(os.Args[0], "-test.run=^TestSoloistEndsWithKilledCliamp$")
	cliamp.Env = append(os.Environ(), "CLIAMP_TEST_SOLOIST_DIR="+tools.dir)
	if err := cliamp.Start(); err != nil {
		t.Fatal(err)
	}
	var pid int
	for range 1000 {
		data, _ := os.ReadFile(filepath.Join(tools.dir, "pid"))
		if n, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && strings.HasSuffix(string(data), "\n") {
			pid = n
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = cliamp.Process.Kill()
	_ = cliamp.Wait()
	if pid == 0 {
		t.Fatal("the fake Soloist did not start")
	}
	for range 500 {
		// The process is gone, or it waits for init to collect it.
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil || strings.Contains(string(stat), ") Z ") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatal("Soloist runs on after cliamp was killed")
}

// An expired build ends each start and the pairing. The error must fit the
// build that cliamp runs.
func TestSoloistExpiredNamesTheUsedBuild(t *testing.T) {
	tools := newFakeAudioTools(t)
	t.Setenv("HOME", t.TempDir())
	opts := SoloistOptions{APIKey: "key", DataDir: t.TempDir(), CacheDir: t.TempDir()}
	opts.BinaryPath = filepath.Join(tools.dir, "soloist")
	for name, version := range map[string]string{"at the version check": "exit 10", "after the start": "exit 0"} {
		tools.script(t, "soloist", `[ "$1" = --version ] && `+version+"\nexit 10")
		_, err := startSoloistDaemon(t.Context(), opts, "")
		if !errors.Is(err, ErrSoloistExpired) || !strings.Contains(err.Error(), "path in soloist_path") {
			t.Errorf("%s: error = %v, want ErrSoloistExpired that names soloist_path", name, err)
		}
	}
	if err := PairSoloist(t.Context(), opts); !errors.Is(err, ErrSoloistExpired) || !strings.Contains(err.Error(), "path in soloist_path") {
		t.Errorf("pair: error = %v, want ErrSoloistExpired that names soloist_path", err)
	}
}

// Soloist can end right after it wrote why it does not start.
func TestSoloistFailedStartKeepsReason(t *testing.T) {
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Skip(err)
	}
	tools := newFakeAudioTools(t)
	opts := SoloistOptions{APIKey: "key", BinaryPath: filepath.Join(tools.dir, "soloist"), DataDir: t.TempDir(), CacheDir: t.TempDir()}
	for _, tt := range []struct {
		name, reason, child string
		starts              int
		want                error
	}{
		{name: "not paired", reason: "waiting for login", starts: 20, want: ErrSoloistNotPaired},
		{name: "data directory in use", reason: "another session is running", starts: 20, want: ErrSoloistBusy},
		{name: "a child keeps the output open", reason: "waiting for login", child: "SLEEP 10 &", starts: 1, want: ErrSoloistNotPaired},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tools.write(t, "output", strings.Repeat("a line that cliamp ignores\n", 2000)+tt.reason+"\n")
			tools.script(t, "soloist", "[ \"$1\" = --version ] && exit 0\n"+cat+" DIR/output >&2\n"+tt.child+"\nexit 1")
			for range tt.starts {
				start := time.Now()
				if _, err := startSoloistDaemon(t.Context(), opts, ""); !errors.Is(err, tt.want) {
					t.Fatalf("start error = %v, want %v", err, tt.want)
				}
				if took := time.Since(start); took > 5*time.Second {
					t.Fatalf("the failed start took %v", took)
				}
			}
		})
	}
}

// Quit closes the controller. It must not wait for a Soloist that starts
// slowly.
func TestSoloistCloseEndsSlowStart(t *testing.T) {
	tools := newFakeAudioTools(t)
	bin := tools.script(t, "soloist", "[ \"$1\" = --version ] && exit 0\n: > DIR/started\nexec SLEEP 60")
	c := newSoloistController(SoloistOptions{APIKey: "key", BinaryPath: bin, DataDir: t.TempDir(), CacheDir: t.TempDir()})
	started := make(chan error, 1)
	go func() {
		_, _, _, err := c.NewCaptureStreamer("spotify:track:a")
		started <- err
	}()
	for range 500 {
		if _, err := os.Stat(filepath.Join(tools.dir, "started")); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	begin := time.Now()
	c.Close()
	if took := time.Since(begin); took > 5*time.Second {
		t.Errorf("Close took %v during a slow start", took)
	}
	if err := <-started; !errors.Is(err, context.Canceled) {
		t.Errorf("start error = %v, want %v", err, context.Canceled)
	}
	if got := tools.pactl(t); len(got) != 2 || got[1] != "unload-module 100" {
		t.Errorf("pactl commands = %q, want the sink to be removed", got)
	}
}

// Soloist and the capture use CPU time also while nothing plays, so they stop
// some time after the last track. The next track starts them again.
func TestSoloistCaptureStopsWhenIdle(t *testing.T) {
	tools := newFakeAudioTools(t)
	srv := newFakeSoloistWSServer(t)
	c := newSoloistController(tools.options(t, srv))
	defer c.Close()
	defer func(d time.Duration) { soloistIdleTimeout = d }(soloistIdleTimeout)
	soloistIdleTimeout = 100 * time.Millisecond

	play := func(uri string) (io.Closer, *soloistDaemon) {
		t.Helper()
		type result struct {
			s   io.Closer
			err error
		}
		started := make(chan result, 1)
		go func() {
			s, _, _, err := c.NewCaptureStreamer(uri)
			started <- result{s, err}
		}()
		srv.waitCommand(t, "play")
		srv.playing(t, uri)
		r := <-started
		if r.err != nil {
			t.Fatal(r.err)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		return r.s, c.daemon
	}
	stops := func(d *soloistDaemon) {
		t.Helper()
		select {
		case <-d.done:
		case <-time.After(5 * time.Second):
			t.Fatal("Soloist runs on without a track")
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.daemon != nil || c.capture != nil {
			t.Errorf("daemon = %p, capture = %p, want none", c.daemon, c.capture)
		}
	}

	a, daemon := play("spotify:track:a")
	b, same := play("spotify:track:b")
	if same != daemon {
		t.Error("the second track started a new Soloist")
	}
	_ = a.Close()
	time.Sleep(3 * soloistIdleTimeout)
	if !daemon.alive() {
		t.Fatal("Soloist stopped during a track")
	}
	_ = b.Close()
	stops(daemon)

	// A failed start also leaves a Soloist that nothing uses.
	failed := make(chan error, 1)
	go func() {
		_, _, _, err := c.NewCaptureStreamer("spotify:track:c")
		failed <- err
	}()
	srv.waitCommand(t, "play")
	c.mu.Lock()
	daemon = c.daemon
	c.mu.Unlock()
	if err := srv.sendJSON(map[string]any{"type": "error", "message": "no such track"}); err != nil {
		t.Fatal(err)
	}
	if err := <-failed; err == nil {
		t.Fatal("NewCaptureStreamer() gave no error for a failed track")
	}
	stops(daemon)
}

// Each start has its own goroutine, so the start of a skipped track can come
// after the start of the newest one. Soloist must get only the newest track, and
// the end of the skipped start must not pause it.
func TestSoloistQuickSkipPlaysOnlyTheNewestTrack(t *testing.T) {
	tools := newFakeAudioTools(t)
	srv := newFakeSoloistWSServer(t)
	c := newSoloistController(tools.options(t, srv))
	defer c.Close()
	if _, _, err := c.ensureDaemon(t.Context(), true); err != nil {
		t.Fatal(err)
	}

	type result struct {
		s   io.Closer
		err error
	}
	start := func(uri string) chan result {
		number := c.starts.Load() + 1
		done := make(chan result, 1)
		go func() {
			s, _, _, err := c.NewCaptureStreamer(uri)
			done <- result{s, err}
		}()
		for c.starts.Load() != number {
			time.Sleep(time.Millisecond)
		}
		return done
	}
	const newest = "spotify:track:newest"
	c.mu.Lock() // no start goes on before both have their number
	skippedDone, newestDone := start("spotify:track:skipped"), start(newest)
	c.mu.Unlock()

	if cmd := srv.waitCommand(t, "play"); cmd["uri"] != newest {
		t.Fatalf("play command = %v, want only %s", cmd, newest)
	}
	srv.playing(t, newest)
	if r := <-skippedDone; r.err == nil {
		t.Errorf("start of the skipped track = nil error, want an error")
		_ = r.s.Close()
	}
	r := <-newestDone
	if r.err != nil {
		t.Fatalf("start of the newest track = %v, want nil", r.err)
	}
	srv.noCommand(t)
	_ = r.s.Close()
}
