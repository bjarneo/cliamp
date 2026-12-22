package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/spotify"
)

func TestBuildProvidersWiresSpotifySoloist(t *testing.T) {
	isolateProviderEnv(t)
	captureOff := false
	cfg := config.Config{
		Spotify: config.SpotifyConfig{
			Enabled:        true,
			Backend:        "soloist",
			SoloistAPIKey:  "test-key",
			SoloistDevice:  "Deck",
			SoloistQuality: "lossless",
			SoloistCapture: &captureOff,
		},
	}
	set := buildProviders(cfg)
	t.Cleanup(set.Close)

	var sp *spotify.SpotifyProvider
	for _, e := range set.entries {
		if e.Key == "spotify" {
			sp, _ = e.Provider.(*spotify.SpotifyProvider)
			break
		}
	}
	if sp == nil {
		t.Fatal("spotify provider was not registered")
	}
	if !sp.UsesSoloist() {
		t.Fatal("UsesSoloist() = false, want true")
	}
	if sp.UsesPCMCapture() {
		t.Fatal("UsesPCMCapture() = true when soloist_capture = false")
	}
	if sp.ExternalPlayer() == nil {
		t.Fatal("ExternalPlayer() = nil in direct Soloist mode")
	}
}

func TestSpotifySoloistStatusCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	if err := buildApp().Run(t.Context(), []string{"cliamp", "spotify", "soloist", "status"}); err != nil {
		t.Fatalf("cliamp spotify soloist status error = %v", err)
	}
}

// The update command writes only the managed binary, so it must not download a
// build that cliamp does not run.
func TestSpotifySoloistUpdateWithOwnPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake Soloist is a shell script")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLIAMP_CONFIG_DIR", home)
	own := filepath.Join(home, "own-soloist")
	for path, text := range map[string]string{
		own:                                "#!/bin/sh\necho 'soloist 2.1.0 build 2025-01-01'\n",
		filepath.Join(home, "config.toml"): fmt.Sprintf("[spotify]\nbackend = \"soloist\"\nsoloist_path = %q\n", own),
	} {
		if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	const advice = "Put a newer build at the path in soloist_path"
	var err error
	out, _ := captureOutput(t, func() {
		err = buildApp().Run(t.Context(), []string{"cliamp", "spotify", "soloist", "status"})
	})
	if err != nil || !strings.Contains(out, "Lifetime: EXPIRED. "+advice) {
		t.Errorf("status = %v, output misses the advice for soloist_path:\n%s", err, out)
	}
	err = buildApp().Run(t.Context(), []string{"cliamp", "spotify", "soloist", "update"})
	if err == nil || !strings.Contains(err.Error(), own) || !strings.Contains(err.Error(), advice) {
		t.Errorf("update error = %v, want the path and the advice", err)
	}
}

// A binary that does not start must not look like an installed Soloist.
func TestSpotifySoloistStatusBrokenBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake Soloist is a shell script")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLIAMP_CONFIG_DIR", home)
	own := filepath.Join(home, "own-soloist")
	for path, text := range map[string]string{
		own:                                "#!/bin/sh\necho 'cannot open libexample.so' >&2\nexit 127\n",
		filepath.Join(home, "config.toml"): fmt.Sprintf("[spotify]\nbackend = \"soloist\"\nsoloist_path = %q\n", own),
	} {
		if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	out, _ := captureOutput(t, func() {
		err = buildApp().Run(t.Context(), []string{"cliamp", "spotify", "soloist", "status"})
	})
	want := "Version:  unknown (spotify: run soloist --version: exit status 127. cannot open libexample.so)"
	if err != nil || !strings.Contains(out, want) {
		t.Errorf("status = %v, output misses %q:\n%s", err, want, out)
	}
}

// A user who declines the install has no Soloist to pair.
func TestSpotifySoloistDeclinedInstall(t *testing.T) {
	if !spotify.SoloistSupportedPlatform() {
		t.Skip("no official Soloist build for this platform")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLIAMP_CONFIG_DIR", home)
	t.Setenv("PATH", home)
	t.Setenv("SOLOIST_API_KEY", "key")
	origStdin, origTerminal := os.Stdin, stdinIsTerminal
	t.Cleanup(func() { os.Stdin, stdinIsTerminal = origStdin, origTerminal })
	stdinIsTerminal = func() bool { return true }
	answer := filepath.Join(home, "answer")
	if err := os.WriteFile(answer, []byte("n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"install", "update", "pair"} {
		t.Run(name, func(t *testing.T) {
			in, err := os.Open(answer)
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			os.Stdin = in
			_, out := captureOutput(t, func() {
				err = buildApp().Run(t.Context(), []string{"cliamp", "spotify", "soloist", name})
			})
			if err == nil || err.Error() != "install cancelled" {
				t.Errorf("error = %v, want install cancelled", err)
			}
			if strings.Contains(out, "pairing") {
				t.Errorf("the command goes on after the answer:\n%s", out)
			}
		})
	}
}

// A cron job or a service has the null device on stdin. The command must name
// the option for this case, because nobody declined the install.
func TestSpotifySoloistInstallWithoutTerminal(t *testing.T) {
	if !spotify.SoloistSupportedPlatform() {
		t.Skip("no official Soloist build for this platform")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLIAMP_CONFIG_DIR", home)
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	origStdin := os.Stdin
	t.Cleanup(func() { os.Stdin = origStdin })
	os.Stdin = null
	_, out := captureOutput(t, func() {
		err = buildApp().Run(t.Context(), []string{"cliamp", "spotify", "soloist", "install"})
	})
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("error = %v, want one that names --yes", err)
	}
	if out != "" {
		t.Errorf("the command asks a question that nobody can answer:\n%s", out)
	}
}
