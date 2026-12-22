package spotify

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	os.Unsetenv("CLIAMP_CONFIG_DIR")
	os.Unsetenv("XDG_CONFIG_HOME")
	os.Exit(m.Run())
}

// New creates a provider without the Soloist backend.
func New(session *Session, clientID string, bitrate int) *SpotifyProvider {
	return NewWithOptions(Options{Session: session, ClientID: clientID, Bitrate: bitrate})
}
