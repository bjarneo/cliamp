// Package ytdlp holds yt-dlp helpers that need no audio code, so provider
// packages can use them without a link to the player.
package ytdlp

import (
	"os/exec"
	"runtime"
)

// linuxInstalls holds the install command of each package manager. The first
// tool in PATH selects the command.
var linuxInstalls = []struct{ tool, command string }{
	{"apt-get", "sudo apt install yt-dlp"},
	{"pacman", "sudo pacman -S yt-dlp"},
	{"dnf", "sudo dnf install yt-dlp"},
	{"zypper", "sudo zypper install yt-dlp"},
	{"apk", "doas apk add yt-dlp"},
	{"xbps-install", "sudo xbps-install -S yt-dlp"},
}

// InstallHint returns a platform-specific install command suggestion.
func InstallHint() string {
	switch runtime.GOOS {
	case "darwin":
		return "brew install yt-dlp"
	case "windows":
		return "winget install yt-dlp"
	case "linux":
		for _, install := range linuxInstalls {
			if _, err := exec.LookPath(install.tool); err == nil {
				return install.command
			}
		}
	}
	// Many systems refuse pip outside a virtual environment, and pipx makes
	// one. The default group holds the YouTube solver scripts.
	return `pipx install "yt-dlp[default]"`
}
