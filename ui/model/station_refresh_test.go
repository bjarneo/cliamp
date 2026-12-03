package model

import (
	"errors"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

type stationRefreshTestProvider struct {
	commandsTestProvider
	next  playlist.Track
	calls int
}

func (p *stationRefreshTestProvider) CanRefreshStation(track playlist.Track) bool {
	return track.Meta("radio.name") != ""
}

func (p *stationRefreshTestProvider) RefreshStation(playlist.Track) (playlist.Track, bool) {
	p.calls++
	return p.next, true
}

// A failed radio favorite asks its provider for the current URL and retries
// once, updating the playlist row so next and previous use it too.
func TestFailedRadioFavoriteRetriesWithDirectoryURL(t *testing.T) {
	old := playlist.Track{
		Path: "https://old.example/live", Title: "Power FM", Stream: true, Realtime: true,
		ProviderMeta: map[string]string{"radio.name": "Power FM", "radio.url": "https://old.example/live"},
	}
	next := old
	next.Path = "https://new.example/live"
	next.ProviderMeta = map[string]string{"radio.name": "Power FM", "radio.url": "https://new.example/live"}

	eng := &playbackFakeEngine{playing: true}
	providerImpl := &stationRefreshTestProvider{
		commandsTestProvider: commandsTestProvider{name: "Radio"},
		next:                 next,
	}
	pl := playlist.New()
	pl.Replace([]playlist.Track{old})
	pl.SetIndex(0)
	m := Model{
		player:    eng,
		playlist:  pl,
		providers: []provider.Entry{{Key: "radio", Name: "Radio", Provider: providerImpl}},
		provider:  providerImpl,
	}
	m.setPlaybackTrack(old)
	m.requests.stream = 1

	cmd := m.handleStreamPlayed(streamPlayedMsg{path: old.Path, gen: 1, err: errors.New("Server returned 404")})
	if cmd == nil {
		t.Fatal("failed radio favorite did not request a directory lookup")
	}
	msg, ok := cmd().(stationRefreshedMsg)
	if !ok || !msg.ok || msg.track.Path != next.Path {
		t.Fatalf("lookup = %+v, %v; want %q", msg, ok, next.Path)
	}

	if retry := m.handleStationRefreshed(msg); retry == nil {
		t.Fatal("refreshed station was not retried")
	}
	if providerImpl.calls != 1 {
		t.Fatalf("provider calls = %d, want 1", providerImpl.calls)
	}
	if m.playingTrack.Path != next.Path {
		t.Fatalf("playing track = %q, want %q", m.playingTrack.Path, next.Path)
	}
	if got := pl.Tracks()[0].Path; got != next.Path {
		t.Fatalf("playlist row = %q, want %q", got, next.Path)
	}
	if m.err != nil {
		t.Fatalf("err = %v after the retry, want nil", m.err)
	}
}

// When the directory has no moved URL, the original failure stays visible and
// playback does not restart on the same dead URL.
func TestStationRefreshKeepsTheOriginalErrorWhenNoMove(t *testing.T) {
	old := playlist.Track{
		Path: "https://old.example/live", Title: "Power FM", Stream: true, Realtime: true,
		ProviderMeta: map[string]string{"radio.name": "Power FM", "radio.url": "https://old.example/live"},
	}
	eng := &playbackFakeEngine{playing: true}
	pl := playlist.New()
	pl.Replace([]playlist.Track{old})
	pl.SetIndex(0)
	m := Model{player: eng, playlist: pl}
	m.setPlaybackTrack(old)
	m.requests.stream = 1

	playErr := errors.New("Server returned 404")
	m.handleStationRefreshed(stationRefreshedMsg{path: old.Path, gen: 1, ok: false, err: playErr})

	if m.err != playErr {
		t.Fatalf("err = %v, want the original playback error", m.err)
	}
	if got := m.playingTrack.Path; got != old.Path {
		t.Fatalf("playing track = %q, want the original %q", got, old.Path)
	}
	if len(eng.playCalls) != 0 {
		t.Fatalf("play calls = %v, want no retry", eng.playCalls)
	}
}
