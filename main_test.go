package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/emby"
	"github.com/bjarneo/cliamp/internal/embyapi"
	"github.com/bjarneo/cliamp/internal/resume"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
	"github.com/bjarneo/cliamp/ui/model"
)

// cliamp search and cliamp search-sc play the first match of the query. Any
// other arguments pass through as they are.
func TestSearchArgs(t *testing.T) {
	for _, tt := range []struct {
		name    string
		args    []string
		want    []string
		wantErr string
	}{
		{name: "no arguments"},
		{name: "files", args: []string{"a.mp3", "search"}, want: []string{"a.mp3", "search"}},
		{name: "youtube", args: []string{"search", "never", "gonna"}, want: []string{"ytsearch1:never gonna"}},
		{name: "soundcloud", args: []string{"search-sc", "lofi beats"}, want: []string{"scsearch1:lofi beats"}},
		{name: "no query", args: []string{"search"}, wantErr: "search requires a query string"},
		{name: "blank query", args: []string{"search-sc", "   "}, wantErr: `cliamp search-sc "night drive"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := searchArgs(tt.args)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("searchArgs(%q) = %q, want %q", tt.args, got, tt.want)
			}
		})
	}
}

func TestCheckTerminal(t *testing.T) {
	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		readEnd.Close()
		writeEnd.Close()
	})

	if err := checkTerminal(false, writeEnd); err == nil || !strings.Contains(err.Error(), "stdout is not a terminal") {
		t.Fatalf("TUI with pipe output error = %v, want stdout is not a terminal", err)
	}
	if err := checkTerminal(true, writeEnd); err != nil {
		t.Fatalf("headless with pipe output error = %v, want nil", err)
	}
	// The other full-screen programs make the same check.
	for _, args := range [][]string{{"setup"}, {"radio", "--globe"}} {
		if _, _, err := runCLI(t, args...); err == nil || err.Error() != "cliamp: stdout is not a terminal" {
			t.Errorf("cliamp %s with pipe output error = %v, want stdout is not a terminal", strings.Join(args, " "), err)
		}
	}
}

// The start names a source that takes longer than 1 second to load.
func TestNoticeWhenSlow(t *testing.T) {
	for _, tt := range []struct {
		name string
		load time.Duration
		want string
	}{
		{"fast", time.Second - time.Millisecond, ""},
		{"slow", time.Second + time.Millisecond, "cliamp: loading /mnt/nas/music\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := captureStderr(t, func() {
				synctest.Test(t, func(t *testing.T) {
					stop := noticeWhenSlow("/mnt/nas/music\x1b[2J")
					time.Sleep(tt.load)
					stop()
				})
			})
			if got != tt.want {
				t.Errorf("stderr = %q, want %q", got, tt.want)
			}
		})
	}
}

// The listener sees 1 short line about the arguments that gave no track.
func TestReportSkipped(t *testing.T) {
	const ape, empty = "no playable audio in /music/song.ape\x1b[2J", "no playable audio in /music/empty"
	for _, tt := range []struct {
		name    string
		skipped []string
		want    string
	}{
		{"none", nil, ""},
		{"one", []string{ape}, "no playable audio in /music/song.ape"},
		{"more", []string{ape, empty, empty}, "no playable audio in /music/song.ape. cliamp.log names 2 more"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			applog.Drain()
			printed := captureStderr(t, func() { reportSkipped(tt.skipped, true) })
			if want := strings.TrimPrefix("cliamp: "+tt.want+"\n", "cliamp: \n"); printed != want {
				t.Errorf("headless mode prints %q, want %q", printed, want)
			}
			if printed := captureStderr(t, func() { reportSkipped(tt.skipped, false) }); printed != "" {
				t.Errorf("the TUI prints %q, want nothing", printed)
			}
			status := ""
			for _, entry := range applog.Drain() {
				status += entry.Text
			}
			if status != tt.want {
				t.Errorf("status = %q, want %q", status, tt.want)
			}
		})
	}
}

// At exit, a Jellyfin or Emby stream saves the list it played from when such
// a server is the default provider. Any other track saves only its position,
// and a track with no position or the welcome track saves nothing.
func TestSaveExitResume(t *testing.T) {
	server := emby.NewFromConfig(config.EmbyConfig{
		URL: "https://emby.example.com", Token: "token", UserID: "user-1",
	})
	stream, typed := "emby:track:two", "https://emby.example.com/Items/two/Download?api_key=token"
	tracks := []playlist.Track{
		{Path: "emby:track:one", Title: "One", Stream: true, ProviderMeta: map[string]string{"emby.id": "one"}},
		{Path: stream, Title: "Two", Stream: true, ProviderMeta: map[string]string{"emby.id": "two"}},
	}
	for _, tt := range []struct {
		name       string
		path       string
		secs       int
		server     *embyapi.Provider
		welcome    string
		want       resume.State
		useContext bool
	}{
		{
			name: "server stream", path: stream, secs: 95, server: server.Provider, useContext: true,
			want: resume.State{Path: stream, PositionSec: 95, Context: tracks, ContextIndex: 1},
		},
		{
			name: "stream URL that the user gave", path: typed, secs: 95, server: server.Provider, useContext: true,
			want: resume.State{Path: typed, PositionSec: 95, Context: tracks, ContextIndex: 1},
		},
		{
			name: "stream of another server", path: "jellyfin:track:two", secs: 95, server: server.Provider,
			want: resume.State{Path: "jellyfin:track:two", PositionSec: 95},
		},
		{
			name: "stream without server", path: stream, secs: 95,
			want: resume.State{Path: stream, PositionSec: 95},
		},
		{
			name: "local file with server", path: "/music/two.mp3", secs: 95, server: server.Provider,
			want: resume.State{Path: "/music/two.mp3", PositionSec: 95},
		},
		{name: "no position", path: stream, secs: 0, server: server.Provider},
		{
			name: "welcome track", path: "/music/welcome.mp3", secs: 95, server: server.Provider, welcome: "/music/welcome.mp3",
			want: resume.State{Path: "/music/saved.mp3", PositionSec: 30},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
			if tt.welcome != "" {
				resume.Save("/music/saved.mp3", 30)
			}
			usedContext := false
			resumeContext := func() ([]playlist.Track, int) {
				usedContext = true
				return tracks, 1
			}
			saveExitResume(tt.path, tt.secs, resumeContext, tt.server, tt.welcome)
			if got := resume.Load(); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("saved state = %+v, want %+v", got, tt.want)
			}
			if usedContext != tt.useContext {
				t.Fatalf("context read = %v, want %v", usedContext, tt.useContext)
			}
		})
	}
}

// The theme picker and theme.set save each choice at once, so the exit does not
// write the theme. The theme of the session can come from --start-theme, and a
// name in the file can match no theme.
func TestExitKeepsTheThemeLine(t *testing.T) {
	for _, tt := range []struct {
		name  string
		saved string
		theme string // the theme that the session starts with
		warns bool
	}{
		{name: "saved theme with a comment", saved: "theme = \"dracula\" # my favourite\n", theme: "dracula"},
		{name: "theme of a flag", saved: "theme = \"dracula\"\n", theme: "nord"},
		{name: "theme of a flag and no saved theme", saved: "volume = -3\n", theme: "nord"},
		{name: "theme of a variable", saved: "theme = \"$MY_THEME\"\n", theme: "ember"},
		{name: "unknown theme", saved: "theme = \"no-such-theme\"\n", theme: "no-such-theme", warns: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("CLIAMP_CONFIG_DIR", dir)
			path := filepath.Join(dir, "config.toml")
			if err := os.WriteFile(path, []byte(tt.saved), 0o600); err != nil {
				t.Fatal(err)
			}
			m := model.New(&player.Player{}, playlist.New(), nil, "cliamp", nil, nil, nil, theme.LoadAll(), nil, config.SaveFunc{})
			defer m.SetTheme(theme.DefaultName)
			applog.Drain()
			configureModel(&m, config.Config{Theme: tt.theme}, false)
			saveOnExit(m, nil, "")

			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.saved {
				t.Fatalf("config.toml = %q, want %q", got, tt.saved)
			}
			warned := slices.ContainsFunc(applog.Drain(), func(e applog.Entry) bool {
				return strings.Contains(e.Text, tt.theme)
			})
			if warned != tt.warns {
				t.Fatalf("warning about the theme = %v, want %v", warned, tt.warns)
			}
		})
	}
}

// A stream URL on the command line resumes at the saved position in the next
// run with the same URL, and so does a playlist file with an old URL.
func TestQueuedPathOfSavedResume(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	streamURL := "https://music.example.com/rest/stream?c=cliamp&id=s1&s=ab&t=cd&u=alice"
	t.Cleanup(func() { playlist.SetStreamOwner(nil) })
	playlist.SetStreamOwner(func(rawURL string) (server, id string, ok bool) {
		return "navidrome", "s1", rawURL == streamURL
	})
	for _, tt := range []struct{ name, saved, queued string }{
		{"stream URL", streamURL, streamURL},
		{"track path", "navidrome:track:s1", "navidrome:track:s1"},
		{"stream URL of an older version", streamURL, "navidrome:track:s1"},
		{"local file", "/music/a.mp3", "/music/a.mp3"},
	} {
		resume.Save(tt.saved, 95)
		tracks := []playlist.Track{{Path: "/music/b.mp3"}, {Path: tt.queued}}
		if got := queuedPath(tracks, resume.Load().Path); got != tt.queued {
			t.Errorf("%s: resume path = %q, want %q", tt.name, got, tt.queued)
		}
	}
	if got := queuedPath(nil, "/music/a.mp3"); got != "/music/a.mp3" {
		t.Errorf("resume path without tracks = %q, want the saved path", got)
	}
}

// The raw-sample modes tick twice for each renderer frame, so that each frame
// on the screen gets a new waveform.
func TestRawSampleTickFitsRendererFrame(t *testing.T) {
	if frame := time.Second / defaultUIFPS; 2*ui.TickRawSample > frame {
		t.Fatalf("2*TickRawSample = %v, want at most the renderer frame %v", 2*ui.TickRawSample, frame)
	}
}

// The renderer writes a queued query before its next frame, and that frame
// resets the terminal colors of the last theme. The second read of the
// terminal colors must come after that frame at the slowest frame rate.
func TestTerminalColorsResetDelayOutlastsRendererFrame(t *testing.T) {
	if frame := time.Second / lowPowerUIFPS; ui.TerminalColorsResetDelay < 2*frame {
		t.Fatalf("TerminalColorsResetDelay = %v, want at least 2 renderer frames of %v", ui.TerminalColorsResetDelay, frame)
	}
}
