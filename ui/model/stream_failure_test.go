package model

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
)

// processError is an error of the player for a process that failed.
type processError struct{ text string }

func (e processError) Error() string { return e.text }
func (e processError) Unwrap() error { return &exec.ExitError{ProcessState: &os.ProcessState{}} }

// The status line must name the cause, so the user knows what to change. An
// administrator of the server can give a missing permission, for example.
func TestFailedStreamNamesTheCause(t *testing.T) {
	track := playlist.Track{Path: "https://media.example.com/Items/1/Download", Title: "Song", Stream: true}
	for _, tt := range []struct {
		name string
		err  error
		want string
	}{
		{"no download permission", fmt.Errorf("buffer source: jellyfin: %w", playlist.ErrDownloadDenied),
			"Couldn't play Song — no permission to download media."},
		{"answer of the server", fmt.Errorf("play at 0s: open source: %w", errors.New("http status 404 Not Found")),
			"Couldn't play Song — http status 404 Not Found."},
		{"refused connection", fmt.Errorf("play at 0s: open source: http get: %w", &url.Error{Op: "Get", URL: track.Path, Err: &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}}),
			"Couldn't play Song — connection refused."},
		{"no answer", fmt.Errorf("play at 0s: open source: %w", &url.Error{Op: "Get", URL: track.Path, Err: context.DeadlineExceeded}),
			"Couldn't play Song — the server did not answer in time."},
		{"answer of yt-dlp", fmt.Errorf("play at 0s: %w", processError{"yt-dlp: [youtube] dQw4w9WgXcQ: Sign in to confirm you're not a bot."}),
			"Couldn't play Song — Sign in to confirm you're not a bot."},
		{"yt-dlp without an answer", processError{"yt-dlp: exit status 1 (see cliamp.log)"},
			"Couldn't play Song — yt-dlp: exit status 1 (see cliamp.log)."},
		{"answer of ffmpeg", fmt.Errorf("decode: %w", processError{"ffmpeg: exit status 8: Decoder not found"}),
			"Couldn't play Song — ffmpeg: exit status 8: Decoder not found."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := keybindingTestModel()
			m.playlist.Add(track)
			m.handleStreamPlayed(streamPlayedMsg{gen: m.requests.stream, path: track.Path, err: tt.err})
			if m.status.kind != feedbackError || m.status.text != tt.want {
				t.Errorf("status = %v %q, want the error %q", m.status.kind, m.status.text, tt.want)
			}
			if !errors.Is(m.err, tt.err) {
				t.Errorf("err = %v, want %v", m.err, tt.err)
			}
		})
	}
}

// The status line has 1 row. A long name makes room for the reason.
func TestLongNameLeavesRoomForTheReason(t *testing.T) {
	long := playlist.Track{Title: strings.Repeat("Name ", 30)}
	short := playlist.Track{Title: "Song"}
	for _, tt := range []struct {
		name   string
		track  playlist.Track
		reason string
		width  int
		want   string
	}{
		{"short name", short, "connection refused", 74, "Skipped Song: connection refused"},
		{"long name", long, "connection refused", 60, "Skipped Name Name Name Name Name …: connection refused"},
		{"long name and reason", long, strings.Repeat("reason ", 10), 60, "Skipped Name Name Name Name…: " + strings.Repeat("reason ", 10)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := keybindingTestModel()
			m.layout.panelWidth = tt.width
			if got := m.failureText("Skipped %s: %s", tt.track, tt.reason); got != tt.want {
				t.Errorf("text = %q, want %q", got, tt.want)
			}
		})
	}
}

// The error stays on the screen after the status message. In a narrow window
// it must keep its cause.
func TestErrorLineKeepsTheCause(t *testing.T) {
	cause := errors.New("connection refused")
	long := fmt.Errorf("play at 0s: open source: http get: Get \"https://media.example.com/a/long/path/song.mp3\": %w", cause)
	for _, tt := range []struct {
		name  string
		err   error
		width int
		want  string
	}{
		{"error that fits", fmt.Errorf("open: %w", cause), 74, "ERR: open: connection refused"},
		{"long error", long, 60, "ERR: play at 0s: open source: http get:…: connection refused"},
		{"error without steps", errors.New(strings.Repeat("long ", 10)), 20, "ERR: long long long…"},
		{"cause that needs the line", fmt.Errorf("open: %w", errors.New(strings.Repeat("cause ", 5))), 30, "ERR: open: cause cause cause …"},
		{"control characters", fmt.Errorf("open\n: %w", errors.New("\x1b[31mred")), 74, "ERR: open : red"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := errorLine("ERR: ", tt.err, tt.width)
			if got != tt.want || ansi.StringWidth(got) > tt.width {
				t.Errorf("errorLine = %q with %d cells, want %q in %d cells", got, ansi.StringWidth(got), tt.want, tt.width)
			}
		})
	}
}

// A track of a plugin that is not installed shows the install command. At 80
// columns the longest command fits in the error row.
func TestTrackOfMissingPluginShowsTheCommand(t *testing.T) {
	const command = "Run `cliamp plugins install cliamp/provider-audiobookshelf`."
	err := fmt.Errorf("play at 0s: resolve source: %w", (*plugin.Manager)(nil).TrackError("audiobookshelf"))
	track := playlist.Track{Path: "plugin://audiobookshelf/42", Title: strings.Repeat("Name ", 30), Stream: true}
	row := func(m Model) string { return strings.TrimSpace(ansi.Strip(m.renderTransient())) }

	m := keybindingTestModel()
	m.layout.panelWidth = 74
	m.playlist.Add(track)
	m.playTrack(track)
	m.handleStreamPlayed(streamPlayedMsg{gen: m.requests.stream, path: track.Path, err: err})
	if got, want := row(m), "ERR: Couldn't play Name Name Name Name… — Audiobookshelf is not installed."; got != want {
		t.Errorf("status row = %q, want %q", got, want)
	}
	m.status.Clear()
	if got, want := row(m), "ERR: "+command; got != want {
		t.Errorf("error row = %q, want %q", got, want)
	}
	m.layout.panelWidth = 140
	if got, want := row(m), "ERR: play at 0s: resolve source: Audiobookshelf is not installed. "+command; got != want {
		t.Errorf("wide error row = %q, want %q", got, want)
	}

	// The queue moves past the track by itself.
	m = keybindingTestModel()
	m.layout.panelWidth = 74
	m.playlist.Add(track, playlist.Track{Path: "/music/next.mp3", Title: "Next"})
	m.playFollowing(track)
	m.handleStreamPlayed(streamPlayedMsg{gen: m.requests.stream, path: track.Path, err: err})
	if got, want := row(m), "WARN: Skipped Name Name Name Name Name N…: Audiobookshelf is not installed"; got != want {
		t.Errorf("status row = %q, want %q", got, want)
	}
	if next, _ := m.currentPlaybackTrack(); next.Title != "Next" {
		t.Errorf("the queue is at %q, want the next track", next.Title)
	}
}

// "Loading URL..." must not hide the error of the load.
func TestFailedLoadReplacesItsActivity(t *testing.T) {
	m := keybindingTestModel()
	m.feedRequest = 1
	m.status.Activity("Loading URL...", statusTTLLong)
	m.handleFeedsLoaded(feedsLoadedMsg{gen: 1, err: errors.New("no such host")})
	if m.status.text != "" || m.err == nil {
		t.Fatalf("status %q, error %v, want only the error", m.status.text, m.err)
	}

	m.status.Success("Saved", statusTTLLong)
	m.handleFeedsLoaded(feedsLoadedMsg{gen: 1, err: errors.New("no such host")})
	if m.status.text != "Saved" {
		t.Fatalf("status = %q, want the message of another action", m.status.text)
	}
}
