package bidi

import "strings"

// Mode is the value of the bidi key in config.toml. The zero value is ModeAuto.
type Mode string

const (
	ModeAuto Mode = "auto"
	ModeOn   Mode = "on"
	ModeOff  Mode = "off"
)

// Enabled reports whether cliamp must reorder and join right-to-left text
// itself. ModeAuto says no only for a terminal that does this work, because
// doing it twice reverses the text again. getenv reads the environment.
func Enabled(mode Mode, getenv func(string) string) bool {
	switch mode {
	case ModeOn:
		return true
	case ModeOff:
		return false
	}
	term := getenv("TERM")
	// These name themselves in TERM and do no reordering. They come first:
	// started from another terminal, they inherit the variables below from it.
	if strings.HasPrefix(term, "foot") || strings.HasPrefix(term, "alacritty") || term == "xterm-ghostty" {
		return true
	}
	if term == "xterm-kitty" || strings.HasPrefix(term, "mlterm") {
		return false
	}
	switch getenv("TERM_PROGRAM") {
	case "iTerm.app", "Apple_Terminal", "mlterm":
		return false
	}
	for _, name := range []string{"KITTY_WINDOW_ID", "KONSOLE_VERSION", "VTE_VERSION", "MLTERM"} {
		if getenv(name) != "" {
			return false
		}
	}
	return true
}
