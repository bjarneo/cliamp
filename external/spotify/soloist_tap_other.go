//go:build !darwin

package spotify

import "errors"

// SetSoloistTapCommand does nothing, because only macOS starts a tap helper.
func SetSoloistTapCommand(args ...string) {}

// RunSoloistTap is the body of the hidden `cliamp spotify soloist tap`
// command. Only macOS builds with cgo have the Core Audio tap.
func RunSoloistTap(args []string) error {
	return errors.New("spotify: the Soloist audio tap needs macOS 14.2 or later")
}
