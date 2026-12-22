package appdir

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/bjarneo/cliamp/internal/fileutil"
)

// deviceIDFile is the file in the data directory that holds the device ID.
const deviceIDFile = "device_id"

// DeviceID returns the random ID of this installation. A media server uses it
// to separate the sessions of 2 computers that sign in with the same account.
// The first call creates the ID. The ID lives in the data directory, because
// people copy the config directory to their other computers.
func DeviceID() (string, error) {
	dir, err := DataDir()
	if err != nil {
		return "", fmt.Errorf("device ID: %w", err)
	}
	path := filepath.Join(dir, deviceIDFile)
	if id, ok := readDeviceID(path); ok {
		return id, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("device ID: %w", err)
	}
	// The lock makes 2 processes that start at the same time agree on one ID.
	// On Windows, LockFile takes no lock, so 1 of the 2 can use another ID
	// until it quits.
	unlock, err := fileutil.LockFile(path + ".lock")
	if err != nil {
		return "", fmt.Errorf("device ID: %w", err)
	}
	defer func() { _ = unlock() }()
	if id, ok := readDeviceID(path); ok {
		return id, nil
	}
	id := rand.Text()
	if err := fileutil.WriteFileAtomicInExistingDir(path, []byte(id+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("device ID: %w", err)
	}
	return id, nil
}

// readDeviceID returns the ID in the file at path. It returns false when the
// file is missing or holds text that cannot be part of a request header.
func readDeviceID(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	id := strings.TrimSpace(string(data))
	unusable := strings.ContainsFunc(id, func(r rune) bool {
		return (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z')
	})
	return id, id != "" && len(id) <= 64 && !unusable
}
