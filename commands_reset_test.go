package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestSpotifyResetCommand(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	path := filepath.Join(dir, "spotify_credentials.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	args := []string{"cliamp", "spotify", "reset"}
	if err := buildApp().Run(t.Context(), args); err != nil {
		t.Fatalf("spotify reset: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s still exists after reset: stat error = %v", path, err)
	}
	if err := buildApp().Run(t.Context(), args); err != nil {
		t.Errorf("spotify reset without a file: %v", err)
	}
}

func TestPluginProvidersHaveNoNativeCommands(t *testing.T) {
	app := buildApp()
	for _, id := range []string{"bandcamp", "ibroadcast", "qobuz", "tidal", "ytmusic"} {
		if app.Command(id) != nil {
			t.Errorf("unexpected native command %q", id)
		}
	}
}
