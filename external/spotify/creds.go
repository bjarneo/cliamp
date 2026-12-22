package spotify

import (
	"errors"
	"io/fs"
	"sync"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/credstore"
	"github.com/bjarneo/cliamp/internal/fileutil"
)

// DefaultClientID is the librespot keymaster client_id, shared by spotify-player
// and other librespot-based players. Used when the user hasn't configured their
// own client_id — Spotify's loopback exception lets it work with any 127.0.0.1
// port, and it predates the Nov 27, 2024 dev-mode quota restriction so /v1/search
// and other catalog endpoints stay accessible.
const DefaultClientID = "65b708073fc0480ea92a077233ca87bd"

// credsFile holds the stored Spotify credentials.
var credsFile = credstore.File[storedCreds]{Name: "spotify_credentials.json"}

// CredsPath returns the absolute path to the stored Spotify credentials file.
func CredsPath() (string, error) { return credsFile.Path() }

// DeleteCreds removes the stored Spotify credentials file.
// Returns true if a file was removed, false if it did not exist.
func DeleteCreds() (bool, error) { return credsFile.Delete() }

// credsMu is the lock of lockCreds in this process. fileutil.LockFile does not
// lock on Windows.
var credsMu sync.Mutex

// lockCreds locks the stored sign-in in this process and in the other cliamp
// processes that use it.
func lockCreds() (unlock func()) {
	credsMu.Lock()
	path, err := credsFile.Path()
	var release func() error
	if err == nil {
		release, err = fileutil.LockFile(path + ".lock")
	}
	if err != nil {
		applog.Warn("spotify: lock credentials: %v", err)
		return credsMu.Unlock
	}
	return func() {
		_ = release()
		credsMu.Unlock()
	}
}

// updateCreds changes the stored sign-in that has refreshToken. It changes
// nothing when the file is gone or has a different refresh token, because the
// user cleared the sign-in or signed in again, or another cliamp process
// refreshed the token.
func updateCreds(refreshToken string, change func(*storedCreds)) error {
	defer lockCreds()()
	return updateCredsLocked(refreshToken, change)
}

// updateCredsLocked is updateCreds for a caller that holds the lock. It removes
// a sign-in that change left without a playback login and a refresh token.
func updateCredsLocked(refreshToken string, change func(*storedCreds)) error {
	creds, err := credsFile.Load()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if creds.RefreshToken != refreshToken {
		return nil
	}
	change(creds)
	if len(creds.Data) == 0 && creds.RefreshToken == "" {
		_, err := credsFile.Delete()
		return err
	}
	return credsFile.Save(creds)
}
