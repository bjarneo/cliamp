package local

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
)

// The undo of a row edit puts the old rows back. It keeps what other writes
// changed since, such as a duration that playback found or a new track, as
// long as the file still holds the edited rows.
func TestUndoKeepsLaterWrites(t *testing.T) {
	remove := []int{0, 2}
	sorted := []int{2, 0, 1}
	setLengths := func(t *testing.T, p *Provider) {
		t.Helper()
		if err := p.UpdatePlaylist("Mix", func(tracks []playlist.Track) ([]playlist.Track, error) {
			for i := range tracks {
				tracks[i].DurationSecs = 100 + i
			}
			return tracks, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	addTrack := func(t *testing.T, p *Provider) {
		t.Helper()
		if err := p.AddTrack("Mix", playlist.Track{Path: "/new.mp3", Title: "new"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name string
		rows []int // the rows that the edit keeps, in the new order
		// between writes to the file after the edit.
		between func(t *testing.T, p *Provider)
		want    string // the rows after the undo with their lengths, "" when it is refused
	}{
		{name: "removal", rows: remove, want: "a:0 b:0 c:0"},
		{name: "removal, then lengths", rows: remove, between: setLengths, want: "a:100 b:0 c:101"},
		{name: "sort, then lengths", rows: sorted, between: setLengths, want: "a:101 b:102 c:100"},
		{name: "removal, then a new track", rows: remove, between: addTrack, want: "a:0 b:0 c:0 new:0"},
		{name: "removal, then lengths and a new track", rows: remove, between: func(t *testing.T, p *Provider) {
			setLengths(t, p)
			addTrack(t, p)
		}, want: "a:100 b:0 c:101 new:0"},
		{name: "removal, then a directory source", rows: remove, between: func(t *testing.T, p *Provider) {
			setLengths(t, p)
			if _, err := p.AddDirSource("Mix", t.TempDir()); err != nil {
				t.Fatal(err)
			}
		}, want: "a:100 b:0 c:101"},
		{name: "removal, then other rows", rows: remove, between: func(t *testing.T, p *Provider) {
			if err := p.SavePlaylist("Mix", []playlist.Track{{Path: "/a.mp3"}, {Path: "/new.mp3"}}); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "removal, then a new order", rows: remove, between: func(t *testing.T, p *Provider) {
			if err := p.SavePlaylist("Mix", []playlist.Track{{Path: "/c.mp3"}, {Path: "/a.mp3"}}); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "removal of all rows, then a new track", rows: []int{}, between: addTrack},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newTestProvider(t)
			if err := p.SavePlaylist("Mix", []playlist.Track{
				{Path: "/a.mp3", Title: "a"}, {Path: "/b.mp3", Title: "b"}, {Path: "/c.mp3", Title: "c"},
			}); err != nil {
				t.Fatal(err)
			}
			undo, err := p.EditPlaylistRows("Mix", func([]playlist.Track) ([]int, error) { return tc.rows, nil })
			if err != nil {
				t.Fatal(err)
			}
			if tc.between != nil {
				tc.between(t, p)
			}
			edited, err := p.PlaylistDocument("Mix")
			if err != nil {
				t.Fatal(err)
			}
			err = undo("Mix")
			if tc.want == "" {
				after, readErr := p.PlaylistDocument("Mix")
				if err == nil || readErr != nil || !slices.Equal(after, edited) {
					t.Fatalf("undo error = %v, file error = %v, file = %s, want a refusal that keeps\n%s", err, readErr, after, edited)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			tracks, err := p.Tracks("Mix")
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, track := range tracks {
				got = append(got, fmt.Sprintf("%s:%d", track.Title, track.DurationSecs))
			}
			if strings.Join(got, " ") != tc.want {
				t.Fatalf("rows after the undo = %v, want %s", got, tc.want)
			}
		})
	}
}
