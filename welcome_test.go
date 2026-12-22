package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
)

func TestWelcomeDue(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cliamp")
	for want := 0; want < welcomeTries; want++ {
		tried, due := welcomeDue(dir)
		if tried != want || !due {
			t.Fatalf("welcomeDue = %d, %v, want %d, true", tried, due, want)
		}
		if err := markWelcomeTried(dir, tried+1); err != nil {
			t.Fatalf("markWelcomeTried: %v", err)
		}
	}
	if tried, due := welcomeDue(dir); tried != welcomeTries || due {
		t.Fatalf("welcomeDue after %d tries = %d, %v, want not due", welcomeTries, tried, due)
	}

	if err := os.Remove(filepath.Join(dir, welcomeMarkerFile)); err != nil {
		t.Fatal(err)
	}
	if err := markWelcomePlayed(dir); err != nil {
		t.Fatalf("markWelcomePlayed: %v", err)
	}
	if _, due := welcomeDue(dir); due {
		t.Fatal("welcome is still due after it played")
	}
}

func TestWatchWelcomeWaitsForTheWelcomeTrack(t *testing.T) {
	dir := t.TempDir()
	welcome := playlist.Track{Path: "https://example.com/welcome.mp3"}
	watch := watchWelcome(dir, []playlist.Track{welcome})

	if watch(playlist.Track{Path: "/music/other.flac"}) {
		t.Fatal("another track counted as the welcome track")
	}
	if _, due := welcomeDue(dir); !due {
		t.Fatal("another track marked the welcome track played")
	}
	if !watch(welcome) {
		t.Fatal("the welcome track starting did not count")
	}
	if _, due := welcomeDue(dir); due {
		t.Fatal("the welcome track starting did not mark it played")
	}
}

func TestWelcomeArg(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLIAMP_WELCOME_CDN", "https://example.com")
	configDir := filepath.Join(home, ".config", "cliamp")
	abs := filepath.Join(home, "srv", "welcome.mp3")
	tests := []struct{ in, want string }{
		{"https://example.com/welcome.mp3", "https://example.com/welcome.mp3"},
		{"${CLIAMP_WELCOME_CDN}/welcome.mp3", "https://example.com/welcome.mp3"},
		{"~/Music/welcome.mp3", filepath.Join(home, "Music", "welcome.mp3")},
		{abs, abs},
		{filepath.Join(home, "srv") + "//./welcome.mp3", abs},
		{"welcome.mp3", filepath.Join(configDir, "welcome.mp3")},
	}
	for _, tt := range tests {
		if got := welcomeArg(tt.in, configDir); got != tt.want {
			t.Errorf("welcomeArg(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}

	// CLIAMP_CONFIG_DIR can be relative. The start compares this path with the
	// absolute path of the resolved track.
	t.Chdir(home)
	if got, want := welcomeArg("welcome.mp3", "conf"), filepath.Join(home, "conf", "welcome.mp3"); got != want {
		t.Errorf("welcomeArg with a relative config directory = %q, want %q", got, want)
	}
}

// A welcome track is one audio file or a direct URL, also of a configured media
// server. A directory, a playlist and a feed do not play.
func TestWelcomeResolved(t *testing.T) {
	const streamURL = "https://music.example.com/rest/stream?c=cliamp&id=s1&s=ab&t=cd&u=alice"
	t.Cleanup(func() { playlist.SetStreamOwner(nil) })
	playlist.SetStreamOwner(func(rawURL string) (server, id string, ok bool) {
		return "navidrome", "s1", rawURL == streamURL
	})
	for _, tt := range []struct {
		arg   string
		paths []string
		want  bool
	}{
		{"/music/welcome.mp3", []string{"/music/welcome.mp3"}, true},
		{"https://example.com/welcome.mp3", []string{"https://example.com/welcome.mp3"}, true},
		{streamURL, []string{"navidrome:track:s1"}, true},
		{"/music/album", []string{"/music/album/01.mp3"}, false},
		{"/music/list.m3u", []string{"/music/01.mp3", "/music/02.mp3"}, false},
		{"https://example.com/feed.xml", nil, false},
	} {
		tracks := make([]playlist.Track, len(tt.paths))
		for i, path := range tt.paths {
			tracks[i].Path = path
		}
		if got := welcomeResolved(tracks, tt.arg); got != tt.want {
			t.Errorf("welcomeResolved(%q, %q) = %v, want %v", tt.paths, tt.arg, got, tt.want)
		}
	}
}
