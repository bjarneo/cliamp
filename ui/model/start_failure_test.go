package model

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// progressPathProvider keeps the path of each progress report.
type progressPathProvider struct {
	countingReporter
	progress []string
}

func (p *progressPathProvider) ReportProgress(track playlist.Track, _ time.Duration) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.progress = append(p.progress, track.Path)
	return nil
}

// historyPaths returns the paths of Recently Played, the newest first.
func historyPaths(t *testing.T, m Model) []string {
	t.Helper()
	entries, err := m.historyStore.Recent(0)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, entry := range entries {
		paths = append(paths, entry.Track.Path)
	}
	return paths
}

// The engine plays the old track until the new one starts. When the new one
// cannot start, the old audio stops, so it does not play on under the name of
// the new track. The failed track gets no progress report and no history
// entry.
func TestFailedStartStopsTheOldAudio(t *testing.T) {
	first := playlist.Track{Path: "/music/first.flac", Title: "First", DurationSecs: 180}
	offline := errors.New("http status 503")
	tests := []struct {
		name  string
		track playlist.Track
		err   error
	}{
		{name: "missing file", track: playlist.Track{Path: "/music/deleted.flac", Title: "Deleted"}, err: errors.New("no such file")},
		{name: "episode", track: playlist.Track{Path: "https://pod.example/1.mp3", Title: "Episode", Stream: true, DurationSecs: 3600}, err: offline},
		{name: "URL without the stream flag", track: playlist.Track{Path: "https://files.example/1.mp3", Title: "Remote"}, err: offline},
		{name: "radio station", track: playlist.Track{Path: "https://radio.example/live", Title: "Station", Stream: true, Realtime: true}, err: offline},
		{name: "sign-in", track: playlist.Track{Path: "spotify:track:abc", Title: "Song"}, err: fmt.Errorf("spotify: %w", playlist.ErrNeedsAuth)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reporter := &progressPathProvider{}
			engine := &headlessEngine{playbackFakeEngine: playbackFakeEngine{position: 30 * time.Second}}
			m := newHeadlessModel(t, engine, []provider.Entry{
				{Key: "p", Name: "Plain", Provider: reporter},
				{Key: "spotify", Name: "Spotify", Provider: customStreamTestProvider{commandsTestProvider{name: "Spotify"}}},
			}, first, tt.track, playlist.Track{Path: "/music/next.flac", Title: "Next"})
			settlePlay(t, &m, m.playCurrentTrack())

			engine.playErr = tt.err
			updated, cmd := m.Update(playback.NextMsg{})
			m = updated.(Model)
			if !engine.playing {
				t.Fatal("the old audio stopped before the start of the new track ended")
			}
			settlePlay(t, &m, cmd)
			updated, _ = m.Update(tickMsg(time.Now()))
			m = updated.(Model)
			m.rt.reports.waitIdle(t)

			if state := m.ipcState().Player; engine.playing || state.State != "stopped" || state.Buffering {
				t.Fatalf("engine playing = %v, state = %q, buffering = %v, want a stopped player", engine.playing, state.State, state.Buffering)
			}
			if got, _ := m.currentPlaybackTrack(); got.Path != tt.track.Path || m.playlist.Index() != 1 {
				t.Fatalf("current track = %q at index %d, want the failed track", got.Path, m.playlist.Index())
			}
			if slices.Contains(reporter.progress, tt.track.Path) {
				t.Fatalf("progress reports = %v, want none for the failed track", reporter.progress)
			}
			if got := historyPaths(t, m); !slices.Equal(got, []string{first.Path}) {
				t.Fatalf("history = %v, want only the track that played", got)
			}
			if len(engine.preloadCalls) != 0 {
				t.Fatalf("preloads = %v after the failed start, want none", engine.preloadCalls)
			}
		})
	}
}

// The directory looks up the new URL of a dead station. Until it answers, the
// old audio is off and the state shows that the station still starts.
func TestStationLookupStopsTheOldAudio(t *testing.T) {
	station := playlist.Track{
		Path: "https://old.example/live", Title: "Power FM", Stream: true, Realtime: true,
		ProviderMeta: map[string]string{"radio.name": "Power FM", "radio.url": "https://old.example/live"},
	}
	moved := station
	moved.Path = "https://new.example/live"
	for _, tt := range []struct {
		name string
		next playlist.Track
		want string // the state after the lookup
	}{
		{name: "station moved", next: moved, want: "playing"},
		{name: "station did not move", next: station, want: "stopped"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &headlessEngine{}
			radio := &stationRefreshTestProvider{commandsTestProvider: commandsTestProvider{name: "Radio"}, next: tt.next}
			m := newHeadlessModel(t, engine, []provider.Entry{{Key: "radio", Name: "Radio", Provider: radio}},
				playlist.Track{Path: "/music/first.flac", Title: "First"}, station)
			settlePlay(t, &m, m.playCurrentTrack())

			failure := errors.New("http status 404")
			engine.playErr = failure
			updated, cmd := m.Update(playback.NextMsg{})
			m = updated.(Model)
			lookup := settlePlay(t, &m, cmd)
			if engine.playing || !m.ipcState().Player.Buffering {
				t.Fatalf("during the lookup: engine playing = %v, buffering = %v, want false and true", engine.playing, m.ipcState().Player.Buffering)
			}

			engine.playErr = nil
			for _, msg := range runCmd(lookup) {
				updated, cmd = m.Update(msg)
				m = updated.(Model)
				settlePlay(t, &m, cmd)
			}
			state := m.ipcState().Player
			if state.State != tt.want || state.Buffering {
				t.Fatalf("after the lookup: state = %q, buffering = %v, want %q", state.State, state.Buffering, tt.want)
			}
			if tt.want == "stopped" && !errors.Is(m.err, failure) {
				t.Fatalf("err = %v, want the start error", m.err)
			}
		})
	}
}
