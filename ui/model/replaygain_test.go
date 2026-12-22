package model

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/playlist"
)

// rgFakeEngine reports ReplayGain the way the player does.
type rgFakeEngine struct {
	playbackFakeEngine
	mode    string
	applied float64
	used    string
}

func (f *rgFakeEngine) ReplayGainMode() string               { return f.mode }
func (f *rgFakeEngine) ReplayGainApplied() (float64, string) { return f.applied, f.used }

func TestReplayGainMetadataRow(t *testing.T) {
	local := playlist.Track{Path: "/music/a.mp3", Title: "A"}
	stream := playlist.Track{Path: "http://nas/stream?id=1", Title: "B", Stream: true}
	tests := []struct {
		name    string
		engine  *rgFakeEngine
		track   playlist.Track
		playing bool
		want    string
	}{
		{"off shows nothing", &rgFakeEngine{mode: "off"}, local, true, ""},
		{"playing track: the applied gain", &rgFakeEngine{mode: "track", applied: -10.72, used: "track"}, local, true, "-10.72 dB track"},
		{"playing track without values", &rgFakeEngine{mode: "album"}, local, true, "none"},
		{"playing stream: the applied gain", &rgFakeEngine{mode: "album", applied: -9.92, used: "track"}, stream, true, "-9.92 dB track"},
		{"local track not playing: unknown yet", &rgFakeEngine{mode: "track"}, local, false, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.engine.playing = tc.playing
			pl := playlist.New()
			pl.Add(tc.track)
			m := Model{player: tc.engine, playlist: pl}
			if tc.playing {
				m.setPlaybackTrack(tc.track)
			}
			var got string
			for _, f := range m.metadataFields() {
				if f.label == "ReplayGain" {
					got = f.value
				}
			}
			if got != tc.want {
				t.Errorf("ReplayGain row = %q, want %q", got, tc.want)
			}
		})
	}
}

// The player reports the gain of a track after the first frame of the new
// track. The pane must then show the new value, and the value must fit.
func TestMetadataPaneShowsTheGainOfTheNewTrack(t *testing.T) {
	m := newLayoutTestModel(100, 30)
	m.ensureCaches()
	engine := &rgFakeEngine{mode: "album", applied: -13.25, used: "album"}
	engine.playing = true
	m.player = engine
	m.SetShowMetadata(true)
	track, _ := m.playlist.Track(0)
	m.setPlaybackTrack(track)
	pane := func() string { return ansi.Strip(m.renderSettingsPane(m.effectivePlaylistVisible())) }
	if got := pane(); !strings.Contains(got, "ReplayGain -13.25 dB album") {
		t.Fatalf("the pane does not show the gain:\n%s", got)
	}
	engine.applied, engine.used = -9, "track"
	if got := pane(); !strings.Contains(got, "ReplayGain -9.00 dB track") {
		t.Fatalf("the pane keeps the gain of the previous track:\n%s", got)
	}
}
