package model

import (
	"fmt"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
)

// headerPrefTracks returns albums of perAlbum tracks each.
func headerPrefTracks(albums, perAlbum int) []playlist.Track {
	var tracks []playlist.Track
	for a := range albums {
		for i := range perAlbum {
			tracks = append(tracks, playlist.Track{
				Path:  fmt.Sprintf("/music/%d-%d.mp3", a, i),
				Album: fmt.Sprintf("Album %d", a),
			})
		}
	}
	return tracks
}

func TestAlbumHeadersPref(t *testing.T) {
	whole := headerPrefTracks(3, 3)
	mixtape := headerPrefTracks(6, 1)
	tests := []struct {
		name   string
		pref   string
		tracks []playlist.Track
		want   bool
	}{
		{"unset follows cohesion on albums", "", whole, true},
		{"unset follows cohesion on a mixtape", "", mixtape, false},
		{"unknown value follows cohesion on albums", "sometimes", whole, true},
		{"unknown value follows cohesion on a mixtape", "sometimes", mixtape, false},
		{"never hides whole albums", "never", whole, false},
		{"always shows a mixtape", "always", mixtape, true},
		{"always shows whole albums", "always", whole, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &Model{playlist: playlist.New()}
			m.SetAlbumHeaders(tt.pref)

			// Main playlist, 292-1 to 292-3.
			m.setHeaderStateFromTracks(tt.tracks)
			if m.showAlbumHeaders != tt.want {
				t.Errorf("playlist load: showAlbumHeaders = %v, want %v", m.showAlbumHeaders, tt.want)
			}

			// A later add keeps the rule, 292-2.
			m.setHeaderStateFromTracks(nil)
			m.addToHeaderState(tt.tracks)
			if m.showAlbumHeaders != tt.want {
				t.Errorf("playlist add: showAlbumHeaders = %v, want %v", m.showAlbumHeaders, tt.want)
			}

			// Provider browser and playlist manager, 292-5.
			if got := m.headersFor(tt.tracks); got != tt.want {
				t.Errorf("headersFor = %v, want %v", got, tt.want)
			}
			m.requests.nav = 1
			m.navBrowser.visible = true
			m.handleNavTracksLoaded(navTracksLoadedMsg{gen: 1, tracks: tt.tracks})
			if m.navBrowser.showAlbumHeaders != tt.want {
				t.Errorf("nav browser: showAlbumHeaders = %v, want %v", m.navBrowser.showAlbumHeaders, tt.want)
			}
			m.plMgrShowTracks("list", tt.tracks, nil)
			if m.plManager.showAlbumHeaders != tt.want {
				t.Errorf("playlist manager: showAlbumHeaders = %v, want %v", m.plManager.showAlbumHeaders, tt.want)
			}
		})
	}
}

func TestAlbumHeadersPrefNeverSurvivesLaterLoad(t *testing.T) {
	m := &Model{playlist: playlist.New()}
	m.SetAlbumHeaders("never")
	m.setHeaderStateFromTracks(headerPrefTracks(2, 4))
	m.setHeaderStateFromTracks(headerPrefTracks(3, 5))
	if m.showAlbumHeaders {
		t.Fatal("a later load showed headers with album_headers = never")
	}
}

func TestAlbumHeadersCtrlHTogglesOnTopOfPref(t *testing.T) {
	for _, pref := range []string{"never", "always"} {
		t.Run(pref, func(t *testing.T) {
			m := &Model{playlist: playlist.New()}
			m.SetAlbumHeaders(pref)
			m.setHeaderStateFromTracks(headerPrefTracks(2, 4))
			before := m.showAlbumHeaders
			m.toggleAlbumHeadersManual()
			if m.showAlbumHeaders == before {
				t.Fatal("Ctrl+H did not toggle the headers")
			}
			// A queue edit keeps the toggle.
			m.recountHeaderState(headerPrefTracks(2, 4))
			if m.showAlbumHeaders == before {
				t.Fatal("a recount undid the Ctrl+H toggle")
			}
			// A fresh load returns to the configured rule.
			m.setHeaderStateFromTracks(headerPrefTracks(2, 4))
			if m.showAlbumHeaders != before {
				t.Fatal("a fresh load did not return to the configured rule")
			}
		})
	}
}

func TestAlbumHeadersAlwaysStillHiddenByShuffle(t *testing.T) {
	m := &Model{playlist: playlist.New()}
	m.SetAlbumHeaders("always")
	m.setHeaderStateFromTracks(headerPrefTracks(2, 2))
	m.playlist.ToggleShuffle()
	if m.plShowsAlbumHeaders() {
		t.Fatal("shuffle did not hide the headers")
	}
}
