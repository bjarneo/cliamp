//go:build linux

package e2e

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// tui is cliamp in a pseudo-terminal.
type tui struct {
	*proc
	master *os.File
	screen *syncBuffer
}

// openPTY returns the master and the slave of a new pseudo-terminal with the
// given size.
func openPTY(rows, cols uint16) (*os.File, *os.File, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	// SyscallConn keeps the master in the poller. Then Close ends a pending
	// read and closes the terminal at once, which Fd would prevent.
	conn, err := master.SyscallConn()
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	var n uint32
	if ctlErr := conn.Control(func(fd uintptr) {
		if err = unix.IoctlSetPointerInt(int(fd), unix.TIOCSPTLCK, 0); err == nil {
			n, err = unix.IoctlGetUint32(int(fd), unix.TIOCGPTN)
		}
	}); ctlErr != nil {
		err = ctlErr
	}
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: rows, Col: cols}); err != nil {
		master.Close()
		slave.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

// startTUI starts cliamp in a 120x36 pseudo-terminal.
func (e *env) startTUI(args ...string) *tui {
	e.t.Helper()
	master, slave, err := openPTY(36, 120)
	if err != nil {
		e.t.Fatal(err)
	}
	tu := &tui{proc: &proc{t: e.t, out: &syncBuffer{}, done: make(chan struct{})}, master: master, screen: &syncBuffer{}}
	tu.cmd = exec.Command(cliampBin, args...)
	tu.cmd.Dir, tu.cmd.Env = e.root, e.vars
	tu.cmd.Stdin, tu.cmd.Stdout, tu.cmd.Stderr = slave, slave, slave
	tu.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := tu.cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	slave.Close()
	// The read ends with EIO when the process closes the terminal.
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := master.Read(buf)
			tu.screen.Write(buf[:n])
			if err != nil {
				return
			}
		}
	}()
	go func() {
		tu.cmd.Wait()
		close(tu.done)
	}()
	e.t.Cleanup(func() {
		if !tu.exited() {
			tu.cmd.Process.Kill()
			<-tu.done
		}
		master.Close()
		if e.t.Failed() {
			e.t.Logf("screen of cliamp %s:\n%s", strings.Join(args, " "), tail(tu.text(), 3000))
		}
	})
	return tu
}

var ansiSequence = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[PX^_][^\x1b]*\x1b\\|[()][0-9A-Za-z]|.)`)

// text returns the terminal output without escape sequences.
func (tu *tui) text() string {
	return ansiSequence.ReplaceAllString(tu.screen.String(), "")
}

// press writes keys to the terminal.
func (tu *tui) press(keys string) {
	tu.t.Helper()
	if _, err := tu.master.Write([]byte(keys)); err != nil {
		tu.t.Fatal(err)
	}
}

// waitText waits until the output after mark contains s. It returns the new
// mark.
func (tu *tui) waitText(mark int, s string) int {
	tu.t.Helper()
	waitFor(tu.t, 15*time.Second, fmt.Sprintf("%q on the screen", s), func() (bool, string) {
		text := tu.text()
		if mark > len(text) {
			mark = len(text)
		}
		return strings.Contains(text[mark:], s), tail(text, 600)
	})
	return len(tu.text())
}

func (tu *tui) mark() int { return len(tu.text()) }

// TestTUI drives the terminal UI with keys and with IPC.
func TestTUI(t *testing.T) {
	e := newEnv(t)
	lib := fx.library
	tu := e.startTUI("--auto-play", lib[0].path, lib[1].path)
	tu.waitText(0, lib[0].title)
	e.waitSocket(tu.proc)
	e.waitState("auto-play in the TUI", func(s state) bool { return s.Player.State == "playing" && s.title() == lib[0].title })
	e.sink.waitTone(t, 0, lib[0].freq, 10*time.Second)

	t.Log("the TUI serves the appearance methods")
	caps := capabilities(t, e)
	if caps.Mode != "tui" {
		t.Errorf("capabilities mode = %q, want tui", caps.Mode)
	}
	for _, want := range []string{"theme.list", "theme.set", "visualizer.list", "visualizer.set", "visualizer.next"} {
		if !slices.Contains(caps.names(), want) {
			t.Fatalf("TUI capabilities lack %s", want)
		}
	}
	e.ok("vis", "Wave")
	if s := e.state(); s.Settings.Visualizer != "Wave" {
		t.Fatalf("visualizer = %q after vis Wave", s.Settings.Visualizer)
	}
	if out := e.ok("vis", "list"); !strings.Contains(out, "* Wave") {
		t.Fatalf("vis list does not mark Wave:\n%s", out)
	}
	e.ok("theme", "nord")
	if s := e.state(); s.Settings.Theme == nil || s.Settings.Theme.Name != "nord" {
		t.Fatalf("theme = %+v after theme nord", s.Settings.Theme)
	}
	if r := e.fails("theme", "no-such-theme"); !strings.Contains(r.stderr, "cliamp theme list") {
		t.Errorf("an unknown theme does not point at the list:\n%s", r)
	}
	if f := e.reject("theme.set", map[string]any{"name": "no-such-theme"}); f.Code != "not_found" {
		t.Errorf("theme.set of an unknown theme error = %s, want not_found", f.Code)
	}

	t.Log("keys control playback")
	tu.press(" ")
	e.waitState("Space pauses", func(s state) bool { return s.Player.State == "paused" })
	tu.press(" ")
	e.waitState("Space plays", func(s state) bool { return s.Player.State == "playing" })
	mark := tu.mark()
	sink := e.sink.mark()
	tu.press(">")
	e.waitState("> plays the next track", func(s state) bool { return s.Queue.Index == 1 })
	tu.waitText(mark, lib[1].title)
	e.sink.waitTone(t, sink, lib[1].freq, 5*time.Second)
	tu.press("-")
	e.waitState("- lowers the volume", func(s state) bool { return s.Settings.Volume < 0 })
	tu.press("m")
	e.waitState("m sets mono", func(s state) bool { return s.Settings.Mono })
	tu.press("s")
	e.waitState("s stops", func(s state) bool { return s.Player.State == "stopped" })

	t.Log("the keymap opens and closes")
	mark = tu.mark()
	tu.press("?")
	tu.waitText(mark, "Play / Pause")
	tu.press("\x1b")
	time.Sleep(300 * time.Millisecond)

	t.Log("a resize redraws the screen")
	mark = tu.mark()
	if err := unix.IoctlSetWinsize(int(tu.master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 20, Col: 70}); err != nil {
		t.Fatal(err)
	}
	tu.waitText(mark, lib[1].title)

	t.Log("q quits with status 0")
	tu.press("q")
	if code := tu.wait(15 * time.Second); code != 0 {
		t.Fatalf("exit status after q = %d", code)
	}
}

// TestTUIKeyWithText sends the sequence that Alacritty on macOS sends for the
// Down key, with the private-use text U+F701. The selection must move, so
// Enter plays the second track. Each track lasts 60 seconds, so the second
// track cannot start by itself within the time of the check.
func TestTUIKeyWithText(t *testing.T) {
	e := newEnv(t)
	lib := fx.library
	tu := e.startTUI(lib[0].path, lib[1].path, lib[2].path)
	tu.waitText(0, lib[2].title)
	e.waitSocket(tu.proc)
	time.Sleep(300 * time.Millisecond)
	tu.press("\x1b[1;1;63233B")
	time.Sleep(300 * time.Millisecond)
	tu.press("\r")
	time.Sleep(2 * time.Second)
	if s := e.state(); s.Player.State != "playing" || s.title() != lib[1].title {
		t.Fatalf("after Down and Enter the state is %s, want %q playing", s, lib[1].title)
	}
	tu.press("q")
	if code := tu.wait(15 * time.Second); code != 0 {
		t.Fatalf("exit status after q = %d", code)
	}
}

// TestNeedsTerminal starts the full-screen programs without a terminal for the
// screen, and then without a terminal for the keys. A cron job and a service
// start them like this.
func TestNeedsTerminal(t *testing.T) {
	master, terminal, err := openPTY(36, 120)
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer terminal.Close()
	e := newEnv(t)
	for _, args := range [][]string{nil, {"setup"}, {"radio", "--globe"}} {
		for _, tc := range []struct {
			stdout io.Writer // nil is the null device
			want   string
		}{
			{nil, "cliamp: stdout is not a terminal\n"},
			{terminal, "cliamp: stdin is not a terminal\n"},
		} {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			var stderr strings.Builder
			cmd := exec.CommandContext(ctx, cliampBin, args...)
			cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = e.root, e.vars, tc.stdout, &stderr
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // a new session has no terminal
			cmd.Run()
			cancel()
			if stderr.String() != tc.want || cmd.ProcessState.ExitCode() != 1 {
				t.Errorf("cliamp %s: %v, stderr = %q, want exit status 1 and %q", strings.Join(args, " "), cmd.ProcessState, stderr.String(), tc.want)
			}
		}
	}
}

// TestTUIStartModes starts the TUI with the view flags, and the setup
// wizard, and quits each one.
func TestTUIStartModes(t *testing.T) {
	track := fx.library[0]
	for _, tc := range []struct {
		name string
		args []string
		want string
		quit string
	}{
		{"simplified", []string{"--simplified", track.path}, track.title, "q"},
		{"low power", []string{"--low-power", track.path}, track.title, "q"},
		{"expanded", []string{"--expanded", "--visualizer", "None", track.path}, track.title, "q"},
		{"no help bar", []string{"--no-help-bar", "--start-theme", "dracula", track.path}, track.title, "q"},
		{"setup", []string{"setup"}, "Startup", "q"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			tu := e.startTUI(tc.args...)
			tu.waitText(0, tc.want)
			time.Sleep(300 * time.Millisecond)
			tu.press(tc.quit)
			if code := tu.wait(15 * time.Second); code != 0 {
				t.Fatalf("exit status = %d", code)
			}
		})
	}
	t.Run("SIGHUP", func(t *testing.T) {
		e := newEnv(t)
		tu := e.startTUI("--auto-play", track.path)
		tu.waitText(0, track.title)
		e.waitSocket(tu.proc)
		e.waitState("playing", func(s state) bool { return s.Player.State == "playing" && s.Player.Position >= 1 })
		if code := tu.stop(syscall.SIGHUP); code != 0 {
			t.Fatalf("exit status after SIGHUP = %d", code)
		}
		if !strings.Contains(e.readFile("resume.json"), track.path) {
			t.Fatal("SIGHUP did not save the resume position")
		}
	})
}

// TestTUIClosedTerminal ends the TUI as a closed terminal window, tmux, sshd
// and a logout do it. Each one must save the resume position.
func TestTUIClosedTerminal(t *testing.T) {
	track := fx.library[0]
	signalEach := func(tu *tui, pause time.Duration, sigs ...syscall.Signal) {
		for _, sig := range sigs {
			tu.cmd.Process.Signal(sig)
			time.Sleep(pause)
		}
	}
	for _, tc := range []struct {
		name string
		end  func(tu *tui)
	}{
		{"closed terminal", func(tu *tui) { tu.master.Close() }},
		{"SIGHUP from the terminal and the shell", func(tu *tui) {
			signalEach(tu, time.Millisecond, syscall.SIGHUP, syscall.SIGHUP, syscall.SIGHUP)
		}},
		{"SIGHUP until cliamp ends", func(tu *tui) {
			for end := time.Now().Add(15 * time.Second); !tu.exited() && time.Now().Before(end); {
				signalEach(tu, 10*time.Millisecond, syscall.SIGHUP)
			}
		}},
		{"SIGHUP and SIGTERM at a logout", func(tu *tui) {
			signalEach(tu, time.Millisecond, syscall.SIGHUP, syscall.SIGTERM)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			tu := e.startTUI("--auto-play", track.path)
			e.waitSocket(tu.proc)
			e.waitState("playing", func(s state) bool { return s.Player.State == "playing" })
			e.do("player.seek", map[string]any{"position": 5})
			e.waitState("playing after 5 s", func(s state) bool { return s.Player.State == "playing" && s.Player.Position > 5 })
			tc.end(tu)
			tu.wait(15 * time.Second)
			if path, secs := e.savedResume(); path != track.path || secs < 5 {
				t.Fatalf("resume.json has %q at %d s, want %q after 5 s", path, secs, track.path)
			}
		})
	}
}

// TestTUIQuitStopsASave quits while Ctrl+S downloads a track. yt-dlp must end,
// and no partial file stays.
func TestTUIQuitStopsASave(t *testing.T) {
	e := newEnv(t)
	pidFile, ytdl := filepath.Join(e.root, "pid"), filepath.Join(e.root, "yt-dlp")
	script := "#!/bin/sh\necho $$ > " + pidFile + "\nexec sleep 60\n"
	if err := os.WriteFile(ytdl, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	e.setVar("CLIAMP_YTDLP=" + ytdl)
	playlists := filepath.Join(e.config, "playlists")
	if err := os.MkdirAll(playlists, 0o755); err != nil {
		t.Fatal(err)
	}
	web := "[[track]]\npath = \"https://soundcloud.com/artist/song\"\ntitle = \"Web song\"\n"
	if err := os.WriteFile(filepath.Join(playlists, "Web.toml"), []byte(web), 0o600); err != nil {
		t.Fatal(err)
	}
	tu := e.startTUI("--playlist", "Web")
	tu.waitText(0, "Web song")
	tu.press("\x13")
	var pid int
	waitFor(t, 10*time.Second, "the download", func() (bool, string) {
		data, _ := os.ReadFile(pidFile)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		return pid > 0, string(data)
	})
	tu.press("q")
	if code := tu.wait(15 * time.Second); code != 0 {
		t.Fatalf("exit status = %d, want 0", code)
	}
	waitFor(t, 5*time.Second, "the end of the download", func() (bool, string) {
		return syscall.Kill(pid, 0) != nil, "it still runs"
	})
	if left, err := os.ReadDir(filepath.Join(e.home, "Music", "cliamp")); err != nil || len(left) != 0 {
		t.Fatalf("download directory = %v, %v, want an empty directory", left, err)
	}
}

// TestTUIHidesLibraryMessages plays a FLAC file at 176.4 kHz. The FLAC library
// writes a message for each frame of such a file. It must not reach the screen.
func TestTUIHidesLibraryMessages(t *testing.T) {
	if !haveFFmpeg {
		t.Skip("ffmpeg is not installed")
	}
	e := newEnv(t)
	song := filepath.Join(e.root, "song.flac")
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=r=176400:d=20", song).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	tu := e.startTUI(song)
	e.waitSocket(tu.proc)
	e.ok("play")
	e.waitState("2 seconds of the song", func(s state) bool { return s.Player.Position > 2 })
	if strings.Contains(tu.text(), "sample rate 176400") {
		t.Error("the message of the FLAC library is on the screen")
	}
	if log := e.readFile("cliamp.log"); strings.Count(log, "sample rate 176400") != 1 {
		t.Errorf("cliamp.log = %s, want the message 1 time", log)
	}
}

// TestTUIQuitKeepsTheTheme quits the TUI with a theme on the screen that the
// user did not pick for the next start. config.toml must stay as it is.
func TestTUIQuitKeepsTheTheme(t *testing.T) {
	track := fx.library[0]
	for _, tc := range []struct {
		name    string
		config  string
		args    []string
		want    string // a text on the screen
		preview bool
	}{
		{name: "saved theme", config: "theme = \"dracula\" # my favourite\n", want: track.title},
		{name: "theme flag", config: "theme = \"dracula\"\n", args: []string{"--start-theme", "nord"}, want: track.title},
		{name: "unknown theme", config: "theme = \"no-such-theme\"\n", want: `no theme named "no-such-theme"`},
		{name: "preview in the picker", config: "theme = \"dracula\"\n", want: track.title, preview: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.writeConfig(tc.config)
			tu := e.startTUI(append(tc.args, track.path)...)
			tu.waitText(0, tc.want)
			if tc.preview {
				e.waitSocket(tu.proc)
				tu.press("t")
				tu.waitText(0, "alucard")
				tu.press("\x1b[B")
				e.waitState("the preview of the next theme", func(s state) bool {
					return s.Settings.Theme != nil && s.Settings.Theme.Name != "dracula"
				})
				e.ok("quit")
			} else {
				time.Sleep(300 * time.Millisecond)
				tu.press("q")
			}
			if code := tu.wait(15 * time.Second); code != 0 {
				t.Fatalf("exit status = %d", code)
			}
			if got := e.readFile("config.toml"); got != tc.config {
				t.Fatalf("config.toml after the quit = %q, want %q", got, tc.config)
			}
		})
	}
}

// TestFailedLinkHoldsItsWindow opens a bad link in a terminal of its own, as a
// desktop does. The reason stays on the screen until the user presses Enter.
func TestFailedLinkHoldsItsWindow(t *testing.T) {
	e := newEnv(t)
	tu := e.startTUI("open", "cliamp://stop")
	tu.waitText(0, "Press Enter to close this window.")
	if tu.exited() || !strings.Contains(tu.text(), "unknown cliamp action") {
		t.Fatalf("the screen does not hold the reason:\n%s", tu.text())
	}
	tu.press("\r")
	if code := tu.wait(15 * time.Second); code != 2 {
		t.Fatalf("exit status = %d, want 2", code)
	}
}
