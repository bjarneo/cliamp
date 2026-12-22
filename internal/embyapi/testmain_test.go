package embyapi

import (
	"log"
	"os"
	"testing"
)

// The first request of a client creates the device ID in the data directory,
// so the tests get their own home directory.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "cliamp-embyapi-*")
	if err != nil {
		log.Fatal(err)
	}
	os.Setenv("HOME", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
