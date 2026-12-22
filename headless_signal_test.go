//go:build unix

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"testing/iotest"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/internal/playback"
)

// quitRecorder quits on playback.QuitMsg, as the Model does after it keeps
// the resume position.
type quitRecorder struct {
	started chan struct{}
	quit    bool
}

func (r quitRecorder) Init() tea.Cmd {
	close(r.started)
	return nil
}

func (r quitRecorder) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(playback.QuitMsg); ok {
		r.quit = true
		return r, tea.Quit
	}
	return r, nil
}

func (quitRecorder) View() tea.View { return tea.NewView("") }

// A real SIGINT, SIGTERM or SIGHUP reaches the Model as a quit message in
// headless mode and in the TUI, so the Model keeps the resume position. The
// program then ends with no error. The signal handler of Bubbletea would end
// the program with no Update, and on SIGINT with an error. A closed terminal
// sends SIGHUP.
func TestSignalQuitsThroughTheModel(t *testing.T) {
	catchSignals(t)
	// The time limit after SIGHUP ends the process, here the test run.
	limit := hangupLimit
	t.Cleanup(func() { hangupLimit = limit })
	hangupLimit = time.Hour
	// The TUI program runs with no terminal here, as headless mode does.
	noTerminal := []tea.ProgramOption{tea.WithInput(nil), tea.WithoutRenderer(), tea.WithOutput(io.Discard)}
	type signalCase struct {
		name     string
		headless bool
		options  []tea.ProgramOption
		sig      syscall.Signal
	}
	var cases []signalCase
	for _, mode := range []signalCase{
		{name: "headless", headless: true, options: programOptions(true, false)},
		{name: "TUI", options: append(programOptions(false, false), noTerminal...)},
		{name: "low-power TUI", options: append(programOptions(false, true), noTerminal...)},
	} {
		for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
			cases = append(cases, signalCase{name: mode.name + " " + sig.String(), headless: mode.headless, options: mode.options, sig: sig})
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			started := make(chan struct{})
			prog := tea.NewProgram(quitRecorder{started: started}, tc.options...)
			stop := quitOnSignals(prog.Send, tc.headless)
			defer stop()

			type result struct {
				model tea.Model
				err   error
			}
			done := make(chan result, 1)
			go func() {
				model, err := prog.Run()
				done <- result{model, err}
			}()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				prog.Kill()
				t.Fatal("the program did not start")
			}

			if err := syscall.Kill(os.Getpid(), tc.sig); err != nil {
				prog.Kill()
				t.Fatal(err)
			}
			select {
			case res := <-done:
				if res.err != nil {
					t.Fatalf("Run error = %v, want a clean exit", res.err)
				}
				if !res.model.(quitRecorder).quit {
					t.Fatal("the model got no quit message")
				}
			case <-time.After(5 * time.Second):
				// The signal handler of Bubbletea can block the shutdown, so
				// Kill could block as well.
				t.Fatal("the program did not quit")
			}
		})
	}
}

// catchSignals turns on the signals that quit cliamp when the test run ignores
// them, as nohup and a background job of a shell script do. A child process
// then starts with their default action.
func catchSignals(t *testing.T) {
	t.Helper()
	caught := make(chan os.Signal, 1)
	signal.Notify(caught, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	t.Cleanup(func() { signal.Stop(caught) })
}

// A closed terminal sends SIGHUP more than once, and a logout adds SIGTERM.
// None of them ends cliamp while it quits, but a step that hangs has a time
// limit. A second SIGINT or SIGTERM ends a program that does not quit. nohup
// starts a program with SIGHUP ignored. Headless mode keeps it ignored, and
// the TUI still quits with its terminal. A shell script starts a background
// program with SIGINT ignored, and SIGINT still quits. The signals go to a
// child process, because they can end it and because Go cannot undo
// signal.Ignore.
func TestSignalsWhileQuitting(t *testing.T) {
	const childEnv = "CLIAMP_TEST_SIGNALS"
	var ignored syscall.Signal
	var headless, hangs bool
	if n, _ := fmt.Sscan(os.Getenv(childEnv), &ignored, &headless, &hangs); n == 3 {
		if ignored != 0 {
			signal.Ignore(ignored)
		}
		if hangs {
			hangupLimit = 500 * time.Millisecond
		}
		quitOnSignals(func(tea.Msg) { fmt.Println("quit") }, headless)
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	catchSignals(t)
	const hup, term, intr = syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT
	for _, tt := range []struct {
		name     string
		headless bool
		ignored  syscall.Signal
		sigs     []syscall.Signal
		quits    bool // the first signal asks the Model to quit
		killed   bool // the last signal ends the program
		hangs    bool // the time limit ends the program
	}{
		{name: "closed terminal", sigs: []syscall.Signal{hup, hup, hup}, quits: true},
		{name: "closed terminal and a step that hangs", sigs: []syscall.Signal{hup}, quits: true, hangs: true},
		{name: "logout", sigs: []syscall.Signal{hup, term}, quits: true},
		{name: "stopped service", headless: true, sigs: []syscall.Signal{term, hup}, quits: true},
		{name: "second SIGINT", sigs: []syscall.Signal{intr, intr}, quits: true, killed: true},
		{name: "second SIGTERM", sigs: []syscall.Signal{term, term}, quits: true, killed: true},
		{name: "second SIGTERM after SIGHUP", sigs: []syscall.Signal{hup, term, term}, quits: true, killed: true},
		{name: "closed terminal with nohup", headless: true, ignored: hup, sigs: []syscall.Signal{hup, hup}},
		{name: "SIGTERM with nohup", headless: true, ignored: hup, sigs: []syscall.Signal{term}, quits: true},
		{name: "closed terminal of a TUI with SIGHUP ignored", ignored: hup, sigs: []syscall.Signal{hup, hup}, quits: true},
		{name: "SIGINT to a background job", headless: true, ignored: intr, sigs: []syscall.Signal{intr}, quits: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSignalsWhileQuitting$")
			cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%d %t %t", childEnv, tt.ignored, tt.headless, tt.hangs))
			stdin, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			lines := bufio.NewScanner(stdout)
			if !lines.Scan() || lines.Text() != "ready" {
				t.Fatalf("the child printed %q, want ready", lines.Text())
			}
			for i, sig := range tt.sigs {
				if err := cmd.Process.Signal(sig); err != nil {
					t.Fatalf("signal %d: %v", i+1, err)
				}
				if i == 0 && tt.quits && (!lines.Scan() || lines.Text() != "quit") {
					t.Fatalf("the child printed %q after %v, want quit", lines.Text(), sig)
				}
				time.Sleep(50 * time.Millisecond)
			}
			want := "exit status 0"
			switch {
			case tt.killed:
				last := tt.sigs[len(tt.sigs)-1]
				want = "signal: " + last.String()
				// On a busy system the last signal can arrive before the
				// default action is back, so it repeats until the child ends.
				go func() {
					for ctx.Err() == nil && cmd.Process.Signal(last) == nil {
						time.Sleep(50 * time.Millisecond)
					}
				}()
			case tt.hangs:
				want = "exit status 1"
			default:
				stdin.Close()
			}
			for lines.Scan() {
				t.Errorf("the child printed %q, want no quit message", lines.Text())
			}
			_ = cmd.Wait()
			if got := cmd.ProcessState.String(); got != want {
				t.Fatalf("the child ended with %q, want %q", got, want)
			}
		})
	}
}

// A closed terminal can end the program with a read error before SIGHUP
// arrives. The Model then still gets the quit message, and run reports the
// error.
func TestLostTerminalQuitsThroughTheModel(t *testing.T) {
	prog := tea.NewProgram(quitRecorder{started: make(chan struct{})},
		tea.WithInput(iotest.ErrReader(syscall.EIO)), tea.WithoutRenderer(), tea.WithOutput(io.Discard), tea.WithoutSignalHandler())
	final, err := runProgram(prog, nil)
	if !errors.Is(err, syscall.EIO) {
		t.Fatalf("error = %v, want the read error", err)
	}
	if !final.(quitRecorder).quit {
		t.Fatal("the model got no quit message")
	}
}

type panicModel struct{ quitRecorder }

func (panicModel) Update(tea.Msg) (tea.Model, tea.Cmd) { panic("broken update") }

// After a panic the model gets no message, and run reports the panic.
func TestPanicEndsTheProgramWithoutQuitMessage(t *testing.T) {
	var err error
	captureStderr(t, func() {
		_, err = runProgram(tea.NewProgram(panicModel{quitRecorder{started: make(chan struct{})}}, headlessProgramOptions()...), nil)
	})
	if !errors.Is(err, tea.ErrProgramPanic) {
		t.Fatalf("error = %v, want the panic of the program", err)
	}
}
