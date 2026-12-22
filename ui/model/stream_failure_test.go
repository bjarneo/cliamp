package model

import (
	"errors"
	"fmt"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
)

// The administrator of the server can give a missing permission, so the status
// line must name it.
func TestFailedStreamNamesTheMissingPermission(t *testing.T) {
	track := playlist.Track{Path: "https://media.example.com/Items/1/Download", Title: "Song", Stream: true}
	for _, tt := range []struct {
		name string
		err  error
		want string
	}{
		{"no download permission", fmt.Errorf("buffer source: jellyfin: %w", playlist.ErrDownloadDenied),
			"Couldn't play Song — no permission to download media."},
		{"another error", errors.New("http status 404 Not Found"),
			"Couldn't play Song — track is gated, restricted, or unavailable."},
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
