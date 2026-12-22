//go:build linux

package player

import (
	"os"
	"strings"
)

// audioOutputHint returns the advice that follows err, the error of a failed
// audio device open. cliamp outputs through ALSA. A PipeWire or PulseAudio
// machine without the ALSA bridge package has no usable "default" device. That
// is the most common cause, and a new WSL2 has this problem. With the bridge,
// the open fails when no server answers.
func audioOutputHint(err error) string {
	// The ALSA plugins of PipeWire and PulseAudio return these 2 errors.
	if text := err.Error(); !strings.Contains(text, "Host is down") && !strings.Contains(text, "Connection refused") {
		return ". cliamp outputs through ALSA. On a PipeWire or PulseAudio system, install the" +
			" ALSA bridge package: pipewire-alsa, pulseaudio-alsa, or libasound2-plugins on" +
			" Debian, Ubuntu and WSL2. See docs/configuration.md"
	}
	if os.Getenv("XDG_RUNTIME_DIR") == "" {
		return ". XDG_RUNTIME_DIR is not set, so cliamp does not find the PipeWire or PulseAudio" +
			" server. Set it to the directory of the user that runs the server, such as /run/user/1000"
	}
	return ". The PipeWire or PulseAudio server does not answer. Check that it runs for the user" +
		" of XDG_RUNTIME_DIR"
}
