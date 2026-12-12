package spotify

import (
	"strings"
	"testing"
)

func TestSoloistDecoderReportFollowsPlayback(t *testing.T) {
	tracker := newSoloistTrackTracker()
	d := &soloistDaemon{tracker: tracker}
	p := SpotifyProvider{soloist: &soloistController{daemon: d}}
	const target = "spotify:track:requested"
	const actual = "spotify:track:relinked"
	check := func(uri, want string, rate int) {
		t.Helper()
		if codec, hz := p.PlaybackFormat(uri); codec != want || hz != rate {
			t.Fatalf("%s: got %q %d, want %q %d", uri, codec, hz, want, rate)
		}
	}
	tracker.beginTrack(target, 0)
	d.scanDiagnostics(strings.NewReader("\ttrack_uri: " + actual + "\n\tcodec: flac\n\tsample rate: 44100 Hz\n"))
	check(target, "", 0)
	tracker.handleEvent(soloistEvent{Type: "playback_state", Status: "playing", Item: &soloistEntity{URI: actual}, Context: &soloistEntity{URI: target}})
	check(target, "flac", 44100)
	check("spotify:track:next", "", 0)
	d.scanDiagnostics(strings.NewReader("track_uri: spotify:track:next\ncodec: vorbis\nsample rate: 48000 Hz\n"))
	check(target, "flac", 44100)
	tracker.beginTrack(target, 0)
	tracker.handleEvent(soloistEvent{Type: "playback_state", Status: "playing", Item: &soloistEntity{URI: target}})
	d.scanDiagnostics(strings.NewReader("codec: flac\nsample rate: 44100 Hz\n"))
	check(target, "", 0)
	d.scanDiagnostics(strings.NewReader(strings.Repeat("x", 70000) + "\n12:30:00.123 I [f:123] track_uri: " + target + "\n\x1b[32mcodec: vorbis\x1b[0m\nsample rate: 44100 Hz\n"))
	check(target, "vorbis", 44100)
	tracker.clearTrack()
	check(target, "", 0)
}
