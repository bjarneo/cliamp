//go:build linux

// Package e2e runs the cliamp binary end to end. Each test starts the real
// binary with its own HOME, XDG directories, TMPDIR and socket. ALSA writes
// the audio output to a FIFO that the test reads at the real-time rate, so
// playback runs at normal speed, makes no sound, and the test can check the
// samples that cliamp plays.
//
// Run the tests with `make e2e`, or set CLIAMP_E2E=1 for `go test`:
//
//	CLIAMP_E2E=1 go test -count=1 -v ./e2e/
//
// Set CLIAMP_E2E_BIN to test a binary that is already built. Set
// CLIAMP_E2E_RACE=1 to build the binary with the race detector. Set
// CLIAMP_E2E_KEEP=1 to keep the directory of a failed test.
package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// e2eVersion is the version that the test build of cliamp reports.
const e2eVersion = "v0.0.0-e2e"

var (
	// cliampBin is the binary under test.
	cliampBin string
	// wantVersion is the version that the binary under test reports.
	wantVersion string
	// waitScale stretches the wait limits. A race build is much slower.
	waitScale time.Duration = 1
	// moduleRoot is the directory of the cliamp go.mod.
	moduleRoot string
	// fx holds the generated audio fixtures. Tests must not change them.
	fx *fixtureSet
	// haveFFmpeg reports whether ffmpeg can make the encoded fixtures.
	haveFFmpeg bool
)

func TestMain(m *testing.M) {
	if os.Getenv("CLIAMP_E2E") != "1" {
		fmt.Println("e2e: skipped. Run `make e2e`, or set CLIAMP_E2E=1.")
		os.Exit(0)
	}
	// nohup starts the tests with SIGHUP ignored. Catch it, so cliamp does not
	// start with it ignored.
	if signal.Ignored(syscall.SIGHUP) {
		signal.Notify(make(chan os.Signal, 1), syscall.SIGHUP)
	}
	os.Exit(runMain(m))
}

func runMain(m *testing.M) int {
	root, err := os.MkdirTemp("", "cliamp-e2e-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	defer os.RemoveAll(root)

	if moduleRoot, err = findModuleRoot(); err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	if os.Getenv("CLIAMP_E2E_RACE") == "1" {
		waitScale = 3
	}
	if cliampBin = os.Getenv("CLIAMP_E2E_BIN"); cliampBin == "" {
		cliampBin, wantVersion = filepath.Join(root, "bin", "cliamp"), e2eVersion
		if err := buildCliamp(cliampBin); err != nil {
			fmt.Fprintln(os.Stderr, "e2e: build cliamp:", err)
			return 1
		}
	} else {
		if cliampBin, err = filepath.Abs(cliampBin); err == nil {
			wantVersion, err = binaryVersion(cliampBin, root)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "e2e: CLIAMP_E2E_BIN:", err)
			return 1
		}
	}
	_, err = exec.LookPath("ffmpeg")
	haveFFmpeg = err == nil
	if fx, err = makeFixtures(filepath.Join(root, "fixtures")); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: fixtures:", err)
		return 1
	}
	return m.Run()
}

func findModuleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("cannot find go.mod")
		}
		dir = parent
	}
}

func buildCliamp(out string) error {
	args := []string{"build", "-trimpath", "-ldflags", "-X main.version=" + e2eVersion, "-o", out}
	if os.Getenv("CLIAMP_E2E_RACE") == "1" {
		args = append(args, "-race")
	}
	cmd := exec.Command("go", append(args, ".")...)
	cmd.Dir = moduleRoot
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, b)
	}
	return nil
}

// binaryVersion returns the version that bin prints. home is its home
// directory.
func binaryVersion(bin, home string) (string, error) {
	cmd := exec.Command(bin, "--version")
	cmd.Env = []string{"HOME=" + home}
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	_, version, ok := strings.Cut(strings.TrimSpace(string(out)), " version ")
	if !ok {
		return "", fmt.Errorf("--version printed %q", out)
	}
	return version, nil
}

// env is one isolated home for the cliamp processes of a test.
type env struct {
	t      *testing.T
	root   string // the working directory of each cliamp process
	home   string
	config string // the cliamp config directory
	tmp    string // TMPDIR of the cliamp processes
	music  string // a writable music directory of this test
	vars   []string
	sink   *sink
}

// newEnv makes an isolated home. extra adds or replaces variables, such as
// DBUS_SESSION_BUS_ADDRESS.
func newEnv(t *testing.T, extra ...string) *env {
	t.Helper()
	// A short path keeps the socket path under the 107-byte limit.
	root, err := os.MkdirTemp("", "ce2e-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() && os.Getenv("CLIAMP_E2E_KEEP") == "1" {
			t.Logf("kept %s", root)
			return
		}
		os.RemoveAll(root)
	})
	e := &env{
		t:      t,
		root:   root,
		home:   filepath.Join(root, "h"),
		config: filepath.Join(root, "h", ".config", "cliamp"),
		tmp:    filepath.Join(root, "tmp"),
		music:  filepath.Join(root, "music"),
	}
	runtime := filepath.Join(root, "run")
	for _, dir := range []string{e.home, e.tmp, e.music, runtime} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	fifo := filepath.Join(root, "audio.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	// ALSA reads ~/.asoundrc. The file plugin copies every sample to the
	// FIFO, and the null plugin discards them.
	asoundrc := fmt.Sprintf("pcm.!default {\n  type file\n  slave.pcm \"null\"\n  file %q\n  format \"raw\"\n}\n", fifo)
	if err := os.WriteFile(filepath.Join(e.home, ".asoundrc"), []byte(asoundrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if e.sink, err = openSink(fifo, sampleRate); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.sink.close)

	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if isolatedVar(name) {
			continue
		}
		e.vars = append(e.vars, kv)
	}
	e.vars = append(e.vars,
		"HOME="+e.home,
		"XDG_CONFIG_HOME="+filepath.Join(e.home, ".config"),
		"XDG_DATA_HOME="+filepath.Join(e.home, ".local", "share"),
		"XDG_CACHE_HOME="+filepath.Join(e.home, ".cache"),
		"XDG_STATE_HOME="+filepath.Join(e.home, ".local", "state"),
		"XDG_RUNTIME_DIR="+runtime,
		"TMPDIR="+e.tmp,
		"TERM=xterm-256color",
		// A race build writes each report to a file, so a TUI screen
		// cannot hide it.
		"GORACE=log_path="+filepath.Join(root, "race"),
		// godbus ignores XDG_RUNTIME_DIR and finds /run/user/<uid>/bus.
		// An address with no socket keeps cliamp off the real session
		// bus. TestMPRIS passes its own bus.
		"DBUS_SESSION_BUS_ADDRESS=unix:path="+filepath.Join(root, "no-bus"),
	)
	for _, kv := range extra {
		e.setVar(kv)
	}
	t.Cleanup(func() {
		// The processes of the test end before this cleanup runs.
		reports, _ := filepath.Glob(filepath.Join(root, "race.*"))
		for _, report := range reports {
			b, _ := os.ReadFile(report)
			t.Errorf("cliamp reported a data race:\n%s", b)
		}
		if t.Failed() {
			e.logTail("cliamp.log", filepath.Join(e.config, "cliamp.log"))
			e.logTail("plugins.log", filepath.Join(e.config, "plugins.log"))
		}
	})
	return e
}

// isolatedVar reports whether a variable of the test process must not reach
// cliamp. These variables point at the real home, the real sound server, the
// real session bus or a real cliamp setting.
func isolatedVar(name string) bool {
	switch name {
	case "HOME", "TMPDIR", "TERM", "DBUS_SESSION_BUS_ADDRESS", "DISPLAY", "WAYLAND_DISPLAY":
		return true
	}
	for _, prefix := range []string{"XDG_", "CLIAMP_", "PULSE_", "PIPEWIRE_", "ALSA_", "GO"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func (e *env) setVar(kv string) {
	name, _, _ := strings.Cut(kv, "=")
	for i, old := range e.vars {
		if strings.HasPrefix(old, name+"=") {
			e.vars[i] = kv
			return
		}
	}
	e.vars = append(e.vars, kv)
}

func (e *env) logTail(name, path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var lines []string
	for _, line := range strings.Split(string(b), "\n") {
		if !strings.Contains(line, "provider registered") && !strings.Contains(line, "provider skipped") {
			lines = append(lines, line)
		}
	}
	e.t.Logf("%s:\n%s", name, tail(strings.Join(lines, "\n"), 4000))
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}

func head(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// writeConfig writes config.toml in the config directory.
func (e *env) writeConfig(body string) {
	e.t.Helper()
	if err := os.MkdirAll(e.config, 0o700); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.config, "config.toml"), []byte(body), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) readFile(rel string) string {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.config, rel))
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

// result is the outcome of one finished cliamp command.
type result struct {
	args   []string
	stdout string
	stderr string
	code   int
}

func (r result) String() string {
	return fmt.Sprintf("cliamp %s: exit %d\nstdout: %s\nstderr: %s", strings.Join(r.args, " "), r.code, tail(r.stdout, 2000), tail(r.stderr, 2000))
}

// run runs cliamp to the end with a time limit and returns the result.
func (e *env) run(args ...string) result {
	e.t.Helper()
	return e.runInput("", args...)
}

func (e *env) runInput(stdin string, args ...string) result {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cliampBin, args...)
	cmd.Dir = e.root
	cmd.Env = e.vars
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	r := result{args: args, stdout: stdout.String(), stderr: stderr.String()}
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		r.code = exit.ExitCode()
	default:
		e.t.Fatalf("cliamp %s: %v", strings.Join(args, " "), err)
	}
	if ctx.Err() != nil {
		e.t.Fatalf("cliamp %s did not finish in time\n%s", strings.Join(args, " "), r)
	}
	return r
}

// ok runs cliamp and fails the test unless it exits with status 0.
func (e *env) ok(args ...string) string {
	e.t.Helper()
	r := e.run(args...)
	if r.code != 0 {
		e.t.Fatalf("want exit 0\n%s", r)
	}
	return r.stdout
}

// fails runs cliamp and fails the test when it exits with status 0.
func (e *env) fails(args ...string) result {
	e.t.Helper()
	r := e.run(args...)
	if r.code == 0 {
		e.t.Fatalf("want a nonzero exit\n%s", r)
	}
	return r
}

// syncBuffer is a bytes.Buffer that is safe for concurrent use.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// proc is a cliamp process that runs in the background.
type proc struct {
	t    *testing.T
	cmd  *exec.Cmd
	out  *syncBuffer
	done chan struct{}
}

// start starts cliamp in the background. Cleanup kills it if it still runs.
func (e *env) start(args ...string) *proc {
	e.t.Helper()
	return e.startCommand(cliampBin, args...)
}

// startCommand is start for a program such as nohup that runs cliamp in its
// own process.
func (e *env) startCommand(name string, args ...string) *proc {
	e.t.Helper()
	p := &proc{t: e.t, out: &syncBuffer{}, done: make(chan struct{})}
	p.cmd = exec.Command(name, args...)
	p.cmd.Dir = e.root
	p.cmd.Env = e.vars
	p.cmd.Stdout, p.cmd.Stderr = p.out, p.out
	if err := p.cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	go func() {
		p.cmd.Wait()
		close(p.done)
	}()
	e.t.Cleanup(func() {
		if !p.exited() {
			p.cmd.Process.Kill()
			<-p.done
		}
		if e.t.Failed() {
			e.t.Logf("output of cliamp %s:\n%s", strings.Join(args, " "), tail(p.out.String(), 4000))
		}
	})
	return p
}

func (p *proc) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// wait waits for the process to end and returns its exit status. A process
// that a signal killed returns -1.
func (p *proc) wait(timeout time.Duration) int {
	p.t.Helper()
	timeout *= waitScale
	select {
	case <-p.done:
		return p.cmd.ProcessState.ExitCode()
	case <-time.After(timeout):
		p.cmd.Process.Kill()
		<-p.done
		p.t.Fatalf("cliamp did not exit within %s\n%s", timeout, tail(p.out.String(), 4000))
		return -1
	}
}

// stop sends sig and returns the exit status.
func (p *proc) stop(sig syscall.Signal) int {
	p.t.Helper()
	if err := p.cmd.Process.Signal(sig); err != nil && !p.exited() {
		p.t.Fatal(err)
	}
	return p.wait(15 * time.Second)
}

// dumpGoroutines ends p with SIGQUIT, so that the Go runtime prints the stack
// of each goroutine. It saves the full dump in goroutines.txt in the test
// directory and returns its start, which holds the main goroutine.
func (e *env) dumpGoroutines(p *proc) string {
	e.t.Helper()
	p.cmd.Process.Signal(syscall.SIGQUIT)
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		return "cliamp did not end after SIGQUIT"
	}
	out := p.out.String()
	i := strings.Index(out, "goroutine ")
	if i < 0 {
		return "no goroutine dump in the output of cliamp"
	}
	file := filepath.Join(e.root, "goroutines.txt")
	if err := os.WriteFile(file, []byte(out[i:]), 0o644); err != nil {
		e.t.Log(err)
	}
	return fmt.Sprintf("goroutine dump, saved in %s:\n%s", file, head(out[i:], 6000))
}

// startDaemon starts headless cliamp and waits until its socket answers.
func (e *env) startDaemon(args ...string) *proc {
	e.t.Helper()
	p := e.start(append([]string{"--daemon"}, args...)...)
	e.waitSocket(p)
	return p
}

// waitSocket waits until the socket of p answers. cliamp compiles each
// installed plugin before it opens the socket. A race build compiles a
// plugin of 3 MB in about 10 seconds, so the wait is long.
func (e *env) waitSocket(p *proc) {
	e.t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		if p.exited() {
			e.t.Fatalf("cliamp exited with status %d before its socket answered\n%s", p.cmd.ProcessState.ExitCode(), p.out.String())
		}
		r := e.run("remote", "state")
		if r.code == 0 {
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("the socket did not answer\n%s\n%s", r, e.dumpGoroutines(p))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// waitFor polls cond until it reports true. On timeout it fails the test with
// desc and the last detail that cond returned.
func waitFor(t *testing.T, timeout time.Duration, desc string, cond func() (bool, string)) {
	t.Helper()
	timeout *= waitScale
	deadline := time.Now().Add(timeout)
	for {
		ok, detail := cond()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s: %s", timeout, desc, detail)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Protocol 3 types. They hold the fields that the tests read, with the
// names of the wire format.

// protoError is the error object of a response or of a job.
type protoError struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// jobInfo is a job of an async call.
type jobInfo struct {
	ID     string          `json:"id"`
	Method string          `json:"method"`
	State  string          `json:"state"`
	Result json.RawMessage `json:"result"`
	Error  *protoError     `json:"error"`
}

type trackInfo struct {
	Path        string `json:"path"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Album       string `json:"album"`
	Duration    int    `json:"duration"`
	Index       int    `json:"index"`
	PlayNext    int    `json:"play_next"`
	Stream      bool   `json:"stream"`
	Live        bool   `json:"live"`
	Favorite    bool   `json:"favorite"`
	StreamTitle string `json:"stream_title"`
	Station     string `json:"station"`
}

type playerState struct {
	State     string  `json:"state"`
	Position  float64 `json:"position"`
	Duration  float64 `json:"duration"`
	Seekable  bool    `json:"seekable"`
	Buffering bool    `json:"buffering"`
	Detached  bool    `json:"detached"`
}

type queueState struct {
	Revision uint64 `json:"revision"`
	Index    int    `json:"index"`
	Length   int    `json:"length"`
	PlayNext int    `json:"play_next"`
	Shuffle  bool   `json:"shuffle"`
	Repeat   string `json:"repeat"`
	Source   string `json:"source"`
}

type settingsState struct {
	Volume float64 `json:"volume"`
	Muted  bool    `json:"muted"`
	Speed  float64 `json:"speed"`
	Mono   bool    `json:"mono"`
	EQ     struct {
		Preset string    `json:"preset"`
		Bands  []float64 `json:"bands"`
	} `json:"eq"`
	Visualizer string `json:"visualizer"`
	Theme      *struct {
		Name string `json:"name"`
	} `json:"theme"`
}

// state is the runtime state. state.get returns it, each runtime event
// carries it, and each method that changes the runtime returns it.
type state struct {
	Revision uint64        `json:"revision"`
	Player   playerState   `json:"player"`
	Track    *trackInfo    `json:"track"`
	Queue    queueState    `json:"queue"`
	Settings settingsState `json:"settings"`
}

func (s state) title() string {
	if s.Track == nil {
		return ""
	}
	return s.Track.Title
}

// plays reports whether the track started. The player can play before the
// start ends, and the state then has no length and no seek yet.
func (s state) plays() bool {
	return s.Player.State == "playing" && !s.Player.Buffering
}

func (s state) String() string {
	return fmt.Sprintf("{state:%s title:%q index:%d/%d pos:%.2f/%.2f vol:%.1f speed:%.2f shuffle:%v repeat:%s mono:%v eq:%s next:%d}",
		s.Player.State, s.title(), s.Queue.Index, s.Queue.Length, s.Player.Position, s.Player.Duration, s.Settings.Volume,
		s.Settings.Speed, s.Queue.Shuffle, s.Queue.Repeat, s.Settings.Mono, s.Settings.EQ.Preset, s.Queue.PlayNext)
}

// page is one page of a list method. NextOffset is nil on the last page.
type page[T any] struct {
	Items      []T  `json:"items"`
	Offset     int  `json:"offset"`
	Total      *int `json:"total"`
	NextOffset *int `json:"next_offset"`
}

// total returns the length of the list, or -1 when the page has none.
func (p page[T]) total() int {
	if p.Total == nil {
		return -1
	}
	return *p.Total
}

// state reads the runtime state with `cliamp remote state`.
func (e *env) state() state {
	e.t.Helper()
	out := e.ok("remote", "state")
	var s state
	if err := json.Unmarshal([]byte(out), &s); err != nil || s.Player.State == "" {
		e.t.Fatalf("remote state: %v: %s", err, out)
	}
	return s
}

// waitState polls the state until cond reports true.
func (e *env) waitState(desc string, cond func(state) bool) state {
	e.t.Helper()
	var last state
	waitFor(e.t, 15*time.Second, desc, func() (bool, string) {
		last = e.state()
		return cond(last), last.String()
	})
	return last
}

// call runs `cliamp remote call` with params as a JSON object. It returns
// the result that the command prints on stdout, or the error object that
// it prints on stderr when the call fails.
func (e *env) call(method string, params any) (json.RawMessage, *protoError) {
	e.t.Helper()
	args := []string{"remote", "call", method}
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			e.t.Fatal(err)
		}
		args = append(args, "--params", string(b))
	}
	r := e.run(args...)
	if r.code == 0 {
		if !json.Valid([]byte(r.stdout)) {
			e.t.Fatalf("the result of %s is not JSON\n%s", method, r)
		}
		return json.RawMessage(r.stdout), nil
	}
	var failure protoError
	if err := json.Unmarshal([]byte(r.stderr), &failure); err != nil || failure.Code == "" {
		e.t.Fatalf("%s failed with no error object: %v\n%s", method, err, r)
	}
	return nil, &failure
}

// do calls a method and fails the test unless the call succeeds. It returns
// the result.
func (e *env) do(method string, params any) json.RawMessage {
	e.t.Helper()
	result, failure := e.call(method, params)
	if failure != nil {
		e.t.Fatalf("%s %s: want success, got %s: %s", method, toJSON(params), failure.Code, failure.Message)
	}
	return result
}

// doInto runs do and decodes the result into out. It zeroes out first, so
// a field that the result does not hold does not keep an older value.
func (e *env) doInto(method string, params, out any) {
	e.t.Helper()
	result := e.do(method, params)
	if v := reflect.ValueOf(out); v.Kind() == reflect.Pointer && !v.IsNil() {
		v.Elem().SetZero()
	}
	if err := json.Unmarshal(result, out); err != nil {
		e.t.Fatalf("%s result: %v: %s", method, err, result)
	}
}

// reject calls a method, fails the test if the call succeeds, and returns
// the error.
func (e *env) reject(method string, params any) protoError {
	e.t.Helper()
	result, failure := e.call(method, params)
	if failure == nil {
		e.t.Fatalf("%s %s: want an error, got %s", method, toJSON(params), tail(string(result), 1500))
	}
	return *failure
}

// conn is a raw connection to the socket.
type conn struct {
	t *testing.T
	c net.Conn
	r *bufio.Reader
}

func (e *env) dial() *conn {
	e.t.Helper()
	c, err := net.Dial("unix", filepath.Join(e.config, "cliamp.sock"))
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { c.Close() })
	return &conn{t: e.t, c: c, r: bufio.NewReaderSize(c, 1<<20)}
}

func (c *conn) send(v any) {
	c.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		c.t.Fatal(err)
	}
	if _, err := c.c.Write(append(b, '\n')); err != nil {
		c.t.Fatal(err)
	}
}

// recv reads one line. It returns nil when no line arrives within timeout.
func (c *conn) recv(timeout time.Duration) map[string]any {
	c.t.Helper()
	c.c.SetReadDeadline(time.Now().Add(timeout))
	line, err := c.r.ReadBytes('\n')
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return nil
		}
		c.t.Fatalf("read from the socket: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(line, &m); err != nil {
		c.t.Fatalf("parse %q: %v", line, err)
	}
	return m
}

// call sends one request and returns the response. The connection must
// have no subscription, so the next line is the response.
func (c *conn) call(req map[string]any) map[string]any {
	c.t.Helper()
	c.send(req)
	m := c.recv(10 * waitScale * time.Second)
	if m == nil {
		c.t.Fatalf("no response to %v", req)
	}
	return m
}

// state reads the runtime state over the connection. It takes
// milliseconds, while `cliamp remote state` starts a process.
func (c *conn) state() state {
	c.t.Helper()
	response := c.call(map[string]any{"version": 3, "id": "state", "method": "state.get"})
	var out struct {
		OK     bool   `json:"ok"`
		Result *state `json:"result"`
	}
	if err := json.Unmarshal([]byte(toJSON(response)), &out); err != nil || !out.OK || out.Result == nil {
		c.t.Fatalf("state.get response = %v", response)
	}
	return *out.Result
}

// do calls a method with no params and fails the test unless the call
// succeeds.
func (c *conn) do(method string) {
	c.t.Helper()
	if response := c.call(map[string]any{"version": 3, "id": method, "method": method}); response["ok"] != true {
		c.t.Fatalf("%s: %v", method, response)
	}
}

// field returns the value at a dotted path of a decoded JSON object.
func field(m map[string]any, path string) any {
	var v any = m
	for _, key := range strings.Split(path, ".") {
		obj, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = obj[key]
	}
	return v
}

// copyFile copies a fixture into a test directory.
func copyFile(t *testing.T, src, dst string) string {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return dst
}

func near(got, want, tolerance float64) bool {
	return got >= want-tolerance && got <= want+tolerance
}
