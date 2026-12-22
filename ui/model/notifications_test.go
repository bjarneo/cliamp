package model

import (
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/provider"
)

// positionCountingEngine counts the reads of the engine position.
type positionCountingEngine struct {
	playbackFakeEngine
	positionReads int
}

func (e *positionCountingEngine) Position() time.Duration {
	e.positionReads++
	return e.playbackFakeEngine.Position()
}

func (e *positionCountingEngine) PositionAndDuration() (time.Duration, time.Duration) {
	e.positionReads++
	return e.playbackFakeEngine.PositionAndDuration()
}

// notifyPlaybackChange builds the playback state, which reads the engine
// position, only when the media controls or a playback.state hook get it.
// A hook for another event does not count.
func TestNotifyPlaybackChangeBuildsOnlyWhenNeeded(t *testing.T) {
	tests := []struct {
		name      string
		event     string // the plugin hook, if any
		notifier  bool
		wantReads bool
	}{
		{name: "a playback.state hook", event: plugin.EventPlaybackState, wantReads: true},
		{name: "a track.change hook", event: plugin.EventTrackChange},
		{name: "media controls", notifier: true, wantReads: true},
		{name: "nothing listens"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := &positionCountingEngine{}
			m := Model{player: engine, playlist: playlist.New()}
			if tt.event != "" {
				m.pluginMgr, _, _ = newEventTestPlugin(t, tt.event)
			}
			if tt.notifier {
				m.notifier = &fakeNotifier{}
			}
			m.notifyPlaybackChange()
			if got := engine.positionReads > 0; got != tt.wantReads {
				t.Fatalf("position read = %v, want %v", got, tt.wantReads)
			}
		})
	}
}

// The track events give the decoded duration of a track that has no
// duration of its own, such as a scanned local file. A duration from the
// metadata stays.
func TestPluginEventDuration(t *testing.T) {
	local := playlist.Track{Title: "A", Path: "a.mp3"}
	tagged := playlist.Track{Title: "A", Path: "a.mp3", DurationSecs: 180}
	tests := []struct {
		name   string
		event  string
		track  playlist.Track
		engine time.Duration
		emit   func(m *Model, track playlist.Track)
		want   string
	}{
		{name: "track.change of a local file", event: plugin.EventTrackChange, track: local, engine: 20 * time.Second,
			emit: func(m *Model, track playlist.Track) { m.nowPlaying(track) }, want: "20"},
		{name: "track.change keeps the metadata", event: plugin.EventTrackChange, track: tagged, engine: 181 * time.Second,
			emit: func(m *Model, track playlist.Track) { m.nowPlaying(track) }, want: "180"},
		{name: "track.change with no known duration", event: plugin.EventTrackChange, track: local,
			emit: func(m *Model, track playlist.Track) { m.nowPlaying(track) }, want: "0"},
		{name: "playback.state of a local file", event: plugin.EventPlaybackState, track: local, engine: 20 * time.Second,
			emit: func(m *Model, _ playlist.Track) { m.notifyPlaybackChange() }, want: "20"},
		{name: "track.scrobble of a local file", event: plugin.EventTrackScrobble, track: local, engine: 20 * time.Second,
			emit: func(m *Model, track playlist.Track) { m.maybeScrobble(track, 15*time.Second, 20*time.Second) }, want: "20"},
		{name: "queue.end of a local file", event: plugin.EventQueueEnd, track: local, engine: 20 * time.Second,
			emit: func(m *Model, _ playlist.Track) { m.playingTrackStarted = true; m.endQueue() }, want: "20"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mgr, reports, _ := newReportTestPlugin(t, tt.event, "duration")
			engine := &playbackFakeEngine{playing: true, duration: tt.engine}
			m := newPluginStateModel(engine, tt.track)
			m.pluginMgr = mgr
			m.setPlaybackTrack(tt.track)

			tt.emit(&m, tt.track)
			select {
			case got := <-reports:
				if got != tt.want {
					t.Fatalf("%s duration = %s, want %s", tt.event, got, tt.want)
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("the %s hook did not run", tt.event)
			}
		})
	}
}

// MPRIS asks for a URI. A local file gets an absolute and escaped file:// URI,
// so a client in another directory can open it. A URL has no login of a media
// server, because each program on the session bus reads it.
func TestMediaControlsGetTrackURI(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	files := "file://"
	if drive := filepath.VolumeName(dir); drive != "" {
		files = "file:///" + drive
	}
	here := (&url.URL{Path: filepath.ToSlash(strings.TrimPrefix(dir, filepath.VolumeName(dir)))}).EscapedPath()
	const login = "&s=salt&t=token&u=user"

	tests := []struct {
		name  string
		track playlist.Track
		want  string
	}{
		{"absolute path", playlist.Track{Path: "/music/Album One/100% #1?.flac"}, files + "/music/Album%20One/100%25%20%231%3F.flac"},
		{"relative path", playlist.Track{Path: "Album One/01.flac"}, files + here + "/Album%20One/01.flac"},
		{"name with a colon", playlist.Track{Path: "/music/Suite: I.mp3"}, files + "/music/Suite:%20I.mp3"},
		{"radio", playlist.Track{Path: "https://radio.example/live?t=30", Stream: true}, "https://radio.example/live?t=30"},
		{"URL with a login", playlist.Track{Path: "https://old.example/rest/stream?id=s1" + login, Stream: true}, "https://old.example/rest/stream?id=s1"},
		{"URL without the stream flag", playlist.Track{Path: "https://old.example/rest/stream?id=s1" + login}, "https://old.example/rest/stream?id=s1"},
		{"server track", playlist.Track{Path: "navidrome:track:s1", Stream: true}, "navidrome:track:s1"},
		{"plugin track", playlist.Track{Path: "plugin://example/42"}, "plugin://example/42"},
		{"Spotify track", playlist.Track{Path: "spotify:track:4uLU6hMCjMI75M1A2tKUQC"}, "spotify:track:4uLU6hMCjMI75M1A2tKUQC"},
		{"remote file", playlist.Track{Path: "ssh://nas/music/a.flac"}, "ssh://nas/music/a.flac"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newPluginStateModel(&playbackFakeEngine{playing: true}, tt.track)
			m.providers = []provider.Entry{{Key: "spotify", Name: "Spotify", Provider: customStreamTestProvider{}}}
			m.setPlaybackTrack(tt.track)
			notifier := &fakeNotifier{}
			m.notifier = notifier
			m.notifyPlaybackChange()
			m.notifyPlaybackChange()
			if len(notifier.updates) != 1 || notifier.updates[0].Track.URL != tt.want {
				t.Fatalf("updates = %+v, want 1 with the URL %q", notifier.updates, tt.want)
			}
		})
	}
	m := newPluginStateModel(&playbackFakeEngine{})
	if _, state := m.playbackState(); state.Track.URL != "" {
		t.Errorf("URL without a track = %q, want none", state.Track.URL)
	}
}
