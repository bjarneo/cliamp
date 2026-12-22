//go:build linux

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestConfigProblems starts cliamp with lines in config.toml that it does not
// use. The log names each of them. The TUI, headless mode and a command name
// the first one and the count.
func TestConfigProblems(t *testing.T) {
	const config = `volume = "loud"
shufle = true
repeat = "Al"
provider = "navidrom"

[playback]
speed = 2

[navidrom]
password = "hunter2"
`
	const notice = "config.toml has 5 problems. Line 1: volume needs a number without quotes"

	t.Run("headless", func(t *testing.T) {
		e := newEnv(t)
		e.writeConfig(config)
		p := e.startDaemon()
		if want := "cliamp: " + notice + "\n"; !strings.Contains(p.out.String(), want) {
			t.Errorf("output = %q, want %q", p.out.String(), want)
		}
		log := e.readFile("cliamp.log")
		for _, want := range []string{
			"config.toml line 1: volume needs a number without quotes",
			"config.toml line 2: unknown key shufle",
			`config.toml line 3: repeat needs \"off\", \"all\" or \"one\"`,
			"config.toml line 6: unknown section [playback]",
			"config.toml line 9: unknown section [navidrom]",
		} {
			if !strings.Contains(log, want) {
				t.Errorf("cliamp.log lacks %q", want)
			}
		}
		if strings.Contains(log+p.out.String(), "hunter2") {
			t.Error("the messages show the password")
		}
	})
	t.Run("TUI", func(t *testing.T) {
		e := newEnv(t)
		e.writeConfig(config)
		e.startTUI().waitText(0, notice)
	})
	t.Run("TUI with an argument that gives no track", func(t *testing.T) {
		e := newEnv(t)
		e.writeConfig("shufle = true\n")
		e.startTUI(e.music).waitText(0, "no playable audio in "+e.music)
	})
	t.Run("command", func(t *testing.T) {
		e := newEnv(t)
		e.writeConfig(config)
		r := e.run("history", "--json")
		if want := "warning: " + notice + "\n"; r.stderr != want || strings.TrimSpace(r.stdout) != "[]" || r.code != 0 {
			t.Errorf("want %q on stderr and no change of the output:\n%s", want, r)
		}
		if r := e.run("history", "--generate-shell-completion"); r.stderr != "" || !strings.Contains(r.stdout, "clear") {
			t.Errorf("want the completions and nothing on stderr:\n%s", r)
		}
	})
	t.Run("setup", func(t *testing.T) {
		e := newEnv(t)
		e.writeConfig(config)
		e.startTUI("setup").waitText(0, notice)
	})
	t.Run("no problem", func(t *testing.T) {
		e := newEnv(t)
		e.writeConfig("provider = \"local\"\ncompact = true\n[soundcloud]\nuser = \"alice\"\n")
		p := e.startDaemon()
		if r := e.run("history"); r.stderr != "" || strings.Contains(p.out.String()+e.readFile("cliamp.log"), "config.toml") {
			t.Errorf("a message for a config without a problem:\n%s\n%s", r, p.out.String())
		}
	})
}

// TestSetupWithoutConfig starts the wizard with a config.toml that does not
// load. The wizard ends with the error, as the player does.
func TestSetupWithoutConfig(t *testing.T) {
	e := newEnv(t)
	path := filepath.Join(e.config, "config.toml")
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	tu := e.startTUI("setup")
	if code := tu.wait(15 * time.Second); code != 1 || !strings.Contains(tu.text(), path) {
		t.Errorf("exit status %d, want 1 and an error that names %s:\n%s", code, path, tu.text())
	}
}
