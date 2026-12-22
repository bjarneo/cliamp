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
