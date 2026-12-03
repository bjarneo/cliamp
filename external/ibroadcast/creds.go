package ibroadcast

import (
	"time"

	"github.com/bjarneo/cliamp/internal/credstore"
)

// storedCreds holds the iBroadcast OAuth tokens, so the user signs in once.
// ClientID records the app that minted the tokens: a refresh must use the
// same app, and a changed client_id in config.toml needs a new sign-in.
type storedCreds struct {
	ClientID     string    `json:"client_id"`
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"expires_at"`
	UserID       string    `json:"user_id"`
}

// credsFile holds the stored iBroadcast credentials. A token refresh returns
// a new refresh token, so cliamp rewrites this file during normal use.
var credsFile = credstore.File[storedCreds]{Name: "ibroadcast_credentials.json"}

// CredsPath returns the absolute path of the stored iBroadcast credentials.
func CredsPath() (string, error) { return credsFile.Path() }

// DeleteCreds removes the stored iBroadcast credentials. It reports whether
// a file was removed.
func DeleteCreds() (bool, error) { return credsFile.Delete() }
