package main

import (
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
	set := buildProviders(cfg, false)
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
	if sp.UsesPipeWireCapture() {
		t.Fatal("UsesPipeWireCapture() = true when soloist_capture = false")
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
