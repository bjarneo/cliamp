package ytdlcookies

import (
	"slices"
	"testing"
)

func TestArgs(t *testing.T) {
	browsers := map[string]string{
		"mixcloud.com":   "firefox",
		"music.163.com":  "chrome",
		"soundcloud.com": "brave",
		"youtube.com":    "edge",
		"example.com":    "firefox",
	}
	for host, browser := range browsers {
		SetForHost(host, browser)
	}
	t.Cleanup(func() {
		for host := range browsers {
			SetForHost(host, "")
		}
	})
	SetForHost("example.com", "") // removes the browser

	tests := []struct {
		url  string
		want string // the browser, empty for no arguments
	}{
		{"https://www.mixcloud.com/creator/show/", "firefox"},
		{"https://music.163.com/#/song?id=1", "chrome"},
		{"https://on.soundcloud.com/QSWjV6ABJR5SICzGB3", "brave"},
		{"scsearch10:ambient", "brave"},
		{"ytsearch10:ambient", "edge"},
		{"https://example.com/track", ""},
		{"https://example.org/track", ""},
		{"", ""},
	}
	for _, tt := range tests {
		var want []string
		if tt.want != "" {
			want = []string{"--cookies-from-browser", tt.want}
		}
		if got := Args(tt.url); !slices.Equal(got, want) {
			t.Errorf("Args(%q) = %q, want %q", tt.url, got, want)
		}
	}
}
