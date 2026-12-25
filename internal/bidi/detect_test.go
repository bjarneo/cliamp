package bidi

import "testing"

func TestEnabled(t *testing.T) {
	tests := []struct {
		name string
		mode Mode
		env  map[string]string
		want bool
	}{
		{"xterm-256color", ModeAuto, map[string]string{"TERM": "xterm-256color"}, true},
		{"zero mode is auto", "", map[string]string{"TERM": "xterm-256color"}, true},
		{"no environment", ModeAuto, nil, true},
		{"foot", ModeAuto, map[string]string{"TERM": "foot"}, true},
		{"foot from Konsole", ModeAuto, map[string]string{"TERM": "foot-extra", "KONSOLE_VERSION": "250800"}, true},
		{"alacritty from GNOME Terminal", ModeAuto, map[string]string{"TERM": "alacritty", "VTE_VERSION": "7800"}, true},
		{"ghostty", ModeAuto, map[string]string{"TERM": "xterm-ghostty", "TERM_PROGRAM": "ghostty"}, true},
		{"ghostty from Konsole", ModeAuto, map[string]string{"TERM": "xterm-ghostty", "TERM_PROGRAM": "ghostty", "KONSOLE_VERSION": "250800"}, true},
		{"Konsole from ghostty", ModeAuto, map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "ghostty", "KONSOLE_VERSION": "250800"}, false},
		{"Konsole", ModeAuto, map[string]string{"TERM": "xterm-256color", "KONSOLE_VERSION": "250800"}, false},
		{"kitty", ModeAuto, map[string]string{"TERM": "xterm-kitty"}, false},
		{"tmux in kitty", ModeAuto, map[string]string{"TERM": "tmux-256color", "TERM_PROGRAM": "tmux", "KITTY_WINDOW_ID": "1"}, false},
		{"tmux in foot", ModeAuto, map[string]string{"TERM": "tmux-256color", "TERM_PROGRAM": "tmux"}, true},
		{"foot from kitty", ModeAuto, map[string]string{"TERM": "foot", "KITTY_WINDOW_ID": "1"}, true},
		{"VTE", ModeAuto, map[string]string{"TERM": "xterm-256color", "VTE_VERSION": "7800"}, false},
		{"iTerm2", ModeAuto, map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "iTerm.app"}, false},
		{"Apple Terminal", ModeAuto, map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "Apple_Terminal"}, false},
		{"mlterm", ModeAuto, map[string]string{"TERM": "mlterm-256color"}, false},
		{"mlterm as xterm", ModeAuto, map[string]string{"TERM": "xterm", "MLTERM": "3.9.3"}, false},
		{"on in kitty", ModeOn, map[string]string{"TERM": "xterm-kitty"}, true},
		{"off in foot", ModeOff, map[string]string{"TERM": "foot"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Enabled(tt.mode, func(name string) string { return tt.env[name] }); got != tt.want {
				t.Errorf("Enabled = %t, want %t", got, tt.want)
			}
		})
	}
}
