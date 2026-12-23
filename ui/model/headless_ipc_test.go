package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/external/local"
	"github.com/bjarneo/cliamp/external/radio"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/internal/ytdlbin"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// The tests in this file drive a headless Model with no WindowSizeMsg. They
// replace the tests of the headless daemon that the Model took over.

// libraryTestProvider serves one playlist, a search, artists and albums.
type libraryTestProvider struct{ commandsTestProvider }

func (libraryTestProvider) Playlists() ([]playlist.PlaylistInfo, error) {
	return []playlist.PlaylistInfo{{ID: "mix", Name: "Mix", TrackCount: 2}}, nil
}
func (libraryTestProvider) Tracks(string) ([]playlist.Track, error) {
	return []playlist.Track{{Path: "/one.flac", Title: "One"}, {Path: "/two.flac", Title: "Two"}}, nil
}
func (libraryTestProvider) SearchTracks(context.Context, string, int) ([]playlist.Track, error) {
	return []playlist.Track{{Path: "/result.flac", Title: "Result"}}, nil
}
func (libraryTestProvider) Artists() ([]provider.ArtistInfo, error) {
	return []provider.ArtistInfo{{ID: "artist", Name: "Artist", AlbumCount: 1}}, nil
}
func (libraryTestProvider) ArtistAlbums(string) ([]provider.AlbumInfo, error) {
	return []provider.AlbumInfo{{ID: "album", Name: "Album", Artist: "Artist", TrackCount: 2}}, nil
}
func (libraryTestProvider) AlbumList(string, int, int) ([]provider.AlbumInfo, error) {
	return []provider.AlbumInfo{{ID: "album", Name: "Album"}}, nil
}
func (libraryTestProvider) AlbumSortTypes() []provider.SortType {
	return []provider.SortType{{ID: "name", Label: "By name"}}
}
func (libraryTestProvider) DefaultAlbumSort() string { return "name" }
func (libraryTestProvider) AlbumTracks(string) ([]playlist.Track, error) {
	return []playlist.Track{{Path: "/album.flac", Title: "Album track"}}, nil
}

// stationCatalogProvider is a station catalog with a search and favorites.
type stationCatalogProvider struct {
	commandsTestProvider
	searching bool
	favorite  string
}

func (p *stationCatalogProvider) Playlists() ([]playlist.PlaylistInfo, error) {
	return []playlist.PlaylistInfo{{ID: "c:station", Name: "Station"}}, nil
}
func (p *stationCatalogProvider) Tracks(string) ([]playlist.Track, error) {
	return []playlist.Track{{Path: "https://radio.example/stream", Title: "Station", Stream: true}}, nil
}
func (p *stationCatalogProvider) SearchCatalog(string) (int, error) {
	p.searching = true
	return 1, nil
}
func (*stationCatalogProvider) LoadCatalogPage(int, int) (int, error) { return 1, nil }
func (p *stationCatalogProvider) ClearSearch()                        { p.searching = false }
func (p *stationCatalogProvider) IsSearching() bool                   { return p.searching }
func (*stationCatalogProvider) IDPrefix(string) string                { return "c" }
func (*stationCatalogProvider) IsFavoritableID(id string) bool        { return id == "c:station" }
func (p *stationCatalogProvider) ToggleFavorite(id string) (bool, string, error) {
	p.favorite = id
	return true, "Station", nil
}

func TestHeadlessStateSnapshot(t *testing.T) {
	engine := &headlessEngine{}
	engine.playing, engine.seekable = true, true
	engine.position, engine.duration = 12*time.Second, 3*time.Minute
	m := newHeadlessModel(t, engine, nil,
		playlist.Track{Path: "https://example.com/one", Title: "One", Stream: true},
		playlist.Track{Path: "https://example.com/two", Title: "Two", Stream: true},
	)
	m.playlist.Queue(1)
	m.SetIPCBroker(ipc.NewBroker())
	m.publishIPCRuntimeState()

	state := ipcResult[ipc.State](t, runIPC(t, &m, "state.get", ipc.Params{}))
	if state.Revision != m.rt.ipc.revision || state.Revision == 0 || state.Queue.Revision != m.playlist.Revision() {
		t.Fatalf("revisions = %d/%d, want %d/%d", state.Revision, state.Queue.Revision, m.rt.ipc.revision, m.playlist.Revision())
	}
	if state.Player.State != "playing" || !state.Player.Seekable || state.Player.Position != 12 || state.Player.Duration != 180 || state.Queue.Length != 2 || state.Queue.PlayNext != 1 {
		t.Fatalf("state = %+v", state)
	}
	if state.Track == nil || state.Queue.Current == nil || state.Track.Path != "https://example.com/one" || state.Queue.Current.Path != "https://example.com/one" {
		t.Fatalf("tracks = %+v / %+v", state.Track, state.Queue.Current)
	}
}

// A call that changes the runtime returns the state that it committed.
func TestHeadlessVolumeCallReturnsTheState(t *testing.T) {
	engine := &headlessEngine{playbackFakeEngine: playbackFakeEngine{volume: -6}}
	m := newHeadlessModel(t, engine, nil, playlist.Track{Path: "/music/one.flac", Title: "One"})

	db := -18.0
	result := ipcResult[ipc.StateResult](t, runIPC(t, &m, "player.volume", ipc.Params{DB: &db}))
	if engine.volume != -18 || result.State.Settings.Volume != -18 {
		t.Fatalf("volume = %v, state volume = %v; want -18", engine.volume, result.State.Settings.Volume)
	}
}

func TestQueueLinksKeepTheFirstTrackWhileItLoads(t *testing.T) {
	engine := &headlessEngine{}
	m := newHeadlessModel(t, engine, nil)
	link := func(path string) IPCCallMsg {
		return ipcCall(t, "queue.add", ipc.Params{Paths: []string{path}, Next: true, PlayIfStopped: true})
	}
	first := m.handleIPCCall(link("https://example.com/first.mp3"))
	second := m.handleIPCCall(link("https://example.com/second.mp3"))
	// The second URL resolves first. Only the insert needs to wait.
	wait := second().(ipcDoneMsg).apply(&m)
	if wait == nil || m.playlist.Len() != 0 {
		t.Fatal("the second link overtook the first link")
	}
	first().(ipcDoneMsg).apply(&m)
	if !m.buffering || engine.playing {
		t.Fatal("the first link must still be loading")
	}
	generation := m.requests.stream
	wait().(ipcDoneMsg).apply(&m)
	if !m.buffering || m.requests.stream != generation || m.playlist.Index() != 0 || engine.stopCalls != 0 {
		t.Fatal("the second link interrupted the first track")
	}
	if next := m.playlist.QueueTracks(); len(next) != 1 || next[0].Path != "https://example.com/second.mp3" {
		t.Fatalf("play-next = %+v, want only the second link", next)
	}
}

func TestQueueLinkCancellationReleasesLaterLinks(t *testing.T) {
	m := newHeadlessModel(t, &headlessEngine{}, nil)
	link := func(name string) IPCCallMsg {
		return ipcCall(t, "queue.add", ipc.Params{Paths: []string{"https://example.com/" + name + ".mp3"}, Next: true, PlayIfStopped: true})
	}
	cancel := func(msg IPCCallMsg) {
		t.Helper()
		if err := msg.Call.Jobs.Cancel(msg.Call.JobID); err != nil {
			t.Fatal(err)
		}
	}
	first, middle, last := link("first"), link("middle"), link("last")
	firstResult := m.handleIPCCall(first)().(ipcDoneMsg)
	middleResult := m.handleIPCCall(middle)().(ipcDoneMsg)
	cancel(middle)
	wait := m.handleIPCCall(last)().(ipcDoneMsg).apply(&m)
	if wait == nil || m.playlist.Len() != 0 {
		t.Fatal("canceling the middle link let the last link pass the first")
	}
	ready := make(chan any, 1)
	go func() { ready <- wait() }()
	cancel(first)
	select {
	case done := <-ready:
		done.(ipcDoneMsg).apply(&m)
	case <-time.After(3 * time.Second):
		t.Fatal("the last link still waits for a canceled call")
	}
	firstResult.apply(&m)
	middleResult.apply(&m)
	if !slices.Equal(queuePaths(m), last.Call.Params.Paths) || !m.buffering {
		t.Fatalf("queue after cancellation = %v, want only the last link", queuePaths(m))
	}
}

func TestQueueAddChecksPlaybackAfterResolution(t *testing.T) {
	for _, tt := range []struct {
		name         string
		paused, play bool
	}{
		{name: "playing"},
		{name: "paused", paused: true},
		{name: "explicit play wins", play: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			engine := &headlessEngine{}
			m := newHeadlessModel(t, engine, nil, playlist.Track{Path: "/music/chosen.mp3"})
			msg := ipcCall(t, "queue.add", ipc.Params{Paths: []string{"https://example.com/slow.mp3"}, Next: true, PlayIfStopped: true, Play: tt.play})
			resolve := m.handleIPCCall(msg)
			// The user starts a track while the URL is still unresolved.
			engine.playing, engine.paused = true, tt.paused
			resolve().(ipcDoneMsg).apply(&m)
			job, _ := msg.Call.Jobs.Get(msg.Call.JobID)
			result := ipcResult[ipc.AddResult](t, ipcOutcome{method: "queue.add", job: job})
			if tt.play {
				if result.State.Queue.Index != 1 || m.playlist.QueueLen() != 0 || !m.buffering {
					t.Fatalf("explicit play did not start the new track: %+v", result)
				}
			} else if result.State.Queue.Index != 0 || m.playlist.QueuePosition(1) != 1 || engine.stopCalls != 0 || engine.paused != tt.paused {
				t.Fatalf("the link replaced the user's track: %+v", result)
			}
		})
	}
}

func TestHeadlessQueueAndPlayNextAreSeparate(t *testing.T) {
	m := newHeadlessModel(t, &headlessEngine{}, nil)

	runIPC(t, &m, "queue.add", ipc.Params{Tracks: []ipc.Track{{Path: "https://example.com/queued"}}}).mustOK(t)
	if m.playlist.Len() != 1 || m.playlist.QueueLen() != 0 {
		t.Fatalf("after queue.add: queue %d, play-next %d; want 1 and 0", m.playlist.Len(), m.playlist.QueueLen())
	}
	zero := 0
	runIPC(t, &m, "playnext.add", ipc.Params{Index: &zero}).mustOK(t)
	if m.playlist.Len() != 1 || m.playlist.QueueLen() != 1 {
		t.Fatalf("after playnext.add: queue %d, play-next %d; want 1 and 1", m.playlist.Len(), m.playlist.QueueLen())
	}
	playNext := ipcResult[ipc.Page[ipc.Track]](t, runIPC(t, &m, "playnext.list", ipc.Params{}))
	if len(playNext.Items) != 1 || playNext.Total == nil || *playNext.Total != 1 || playNext.Items[0].PlayNext != 1 {
		t.Fatalf("playnext.list = %+v", playNext)
	}
	live := ipcResult[ipc.QueuePage](t, runIPC(t, &m, "queue.list", ipc.Params{}))
	if len(live.Items) != 1 || live.Total == nil || *live.Total != 1 || live.Items[0].Path != playNext.Items[0].Path {
		t.Fatalf("queue.list = %+v", live)
	}
}

// The scripted playlist recipe of docs/headless.md: queue.add appends to an
// idle daemon and starts nothing. player.play then starts the first track.
func TestHeadlessScriptedQueueStartsWithPlay(t *testing.T) {
	engine := &headlessEngine{}
	m := newHeadlessModel(t, engine, nil)
	dir := t.TempDir()
	var paths []string
	for _, name := range []string{"one.flac", "two.flac"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
		runIPC(t, &m, "queue.add", ipc.Params{Paths: []string{path}}).mustOK(t)
	}
	if len(engine.playCalls) != 0 {
		t.Fatalf("queue.add started %v, want nothing before player.play", engine.playCalls)
	}
	runIPC(t, &m, "player.play", ipc.Params{}).mustOK(t)
	if !slices.Equal(engine.playCalls, paths[:1]) {
		t.Fatalf("player.play started %v, want %s", engine.playCalls, paths[0])
	}
}

func TestHeadlessQueueListIncludesMetadata(t *testing.T) {
	m := newHeadlessModel(t, &headlessEngine{}, nil,
		playlist.Track{Path: "/one.flac", Title: "One", Album: "Album", DurationSecs: 60},
		playlist.Track{Path: "/two.flac", Title: "Two"},
	)
	m.playlist.Queue(1)

	page := ipcResult[ipc.QueuePage](t, runIPC(t, &m, "queue.list", ipc.Params{}))
	if len(page.Items) != 2 || page.Items[0].Album != "Album" || page.Items[0].Duration != 60 || page.Items[1].PlayNext != 1 {
		t.Fatalf("queue.list = %+v", page.Items)
	}
}

// Media-control messages apply in the order that they arrive.
func TestHeadlessMediaControlsApplyInOrder(t *testing.T) {
	engine := &headlessEngine{playbackFakeEngine: playbackFakeEngine{volume: -6}}
	m := newHeadlessModel(t, engine, nil)
	for _, want := range []float64{-10, -20} {
		updated, _ := m.Update(playback.SetVolumeMsg{VolumeDB: want})
		m = updated.(Model)
		if engine.volume != want {
			t.Fatalf("volume = %v, want %v", engine.volume, want)
		}
	}
}

// player.play on a paused live station connects again to the station that
// plays. It does not resume the stale buffer, and it does not advance.
func TestHeadlessPlayRestartsLiveStation(t *testing.T) {
	engine := &headlessEngine{}
	engine.playing, engine.paused, engine.live = true, true, true
	m := newHeadlessModel(t, engine, nil,
		playlist.Track{Path: "https://radio.example.com/one", Title: "One", Stream: true},
		playlist.Track{Path: "https://radio.example.com/two", Title: "Two", Stream: true},
	)

	runIPC(t, &m, "player.play", ipc.Params{}).mustOK(t)
	if got := m.playlist.Index(); got != 0 {
		t.Fatalf("playlist index = %d, want the current station 0", got)
	}
	if engine.stopCalls != 1 || m.playingTrack.Path != "https://radio.example.com/one" || len(engine.playCalls) != 1 || engine.playCalls[0] != "https://radio.example.com/one" {
		t.Fatalf("stops = %d, plays %v, track %q; want a new connection to station one", engine.stopCalls, engine.playCalls, m.playingTrack.Path)
	}
}

// A drained live stream connects again in place. A yt-dlp recording with a
// stale live flag has a duration, so its drain advances.
func TestHeadlessDrainedLiveStream(t *testing.T) {
	ytdlLive := playlist.Track{Path: "https://music.youtube.com/watch?v=live1", Title: "Live", Stream: true, Realtime: true}
	ytdlNext := playlist.Track{Path: "https://music.youtube.com/watch?v=next1", Title: "Next", Stream: true, DurationSecs: 100}
	for _, tc := range []struct {
		name          string
		tracks        []playlist.Track
		runtimeLive   bool
		duration      time.Duration
		wantIndex     int
		wantReconnect bool
	}{
		{
			name: "radio station",
			tracks: []playlist.Track{
				{Path: "https://radio.example.com/one", Title: "One", Stream: true},
				{Path: "https://radio.example.com/two", Title: "Two", Stream: true},
			},
			runtimeLive:   true,
			wantReconnect: true,
		},
		{name: "yt-dlp stream that is still live", tracks: []playlist.Track{ytdlLive, ytdlNext}, wantReconnect: true},
		{name: "yt-dlp recording that ended", tracks: []playlist.Track{ytdlLive, ytdlNext}, duration: 90 * time.Minute, wantIndex: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := &headlessEngine{}
			engine.playing, engine.drained, engine.live, engine.duration = true, true, tc.runtimeLive, tc.duration
			m := newHeadlessModel(t, engine, nil, tc.tracks...)

			updated, _ := m.Update(tickMsg(time.Now()))
			m = updated.(Model)
			if got := m.playlist.Index(); got != tc.wantIndex {
				t.Fatalf("playlist index = %d, want %d", got, tc.wantIndex)
			}
			if got := !m.reconnect.at.IsZero(); got != tc.wantReconnect {
				t.Fatalf("reconnect scheduled = %v, want %v", got, tc.wantReconnect)
			}
		})
	}
}

// The state splits ICY metadata into artist and title and names the
// station, the same way the TUI shows it.
func TestHeadlessStreamTitleFields(t *testing.T) {
	tests := []struct {
		name        string
		streamTitle string
		track       playlist.Track
		wantTitle   string
		wantArtist  string
		wantStation string
		wantStream  string
	}{
		{
			name:        "artist and title split on separator",
			streamTitle: "Tycho - Awake",
			track:       playlist.Track{Path: "https://example.com/ncs", Title: "NCS Trap Stream", Stream: true},
			wantTitle:   "Awake",
			wantArtist:  "Tycho",
			wantStation: "NCS Trap Stream",
			wantStream:  "Tycho - Awake",
		},
		{
			name:        "empty title after the separator keeps the station",
			streamTitle: "Tycho - ",
			track:       playlist.Track{Path: "https://example.com/lofi", Title: "Lofi Stream", Stream: true},
			wantTitle:   "Lofi Stream",
			wantStream:  "Tycho - ",
		},
		{
			name:        "title-only metadata becomes the title",
			streamTitle: "Morning Session",
			track:       playlist.Track{Path: "https://example.com/lofi", Title: "Lofi Stream", Stream: true},
			wantTitle:   "Morning Session",
			wantStation: "Lofi Stream",
			wantStream:  "Morning Session",
		},
		{
			name:      "no metadata leaves the entry untouched",
			track:     playlist.Track{Path: "https://example.com/lofi", Title: "Lofi Stream", Stream: true},
			wantTitle: "Lofi Stream",
		},
		{
			name:        "non-stream track is never rewritten",
			streamTitle: "Tycho - Awake",
			track:       playlist.Track{Path: "/music/alien-boy.flac", Title: "Alien Boy", Artist: "Oliver Tree"},
			wantTitle:   "Alien Boy",
			wantArtist:  "Oliver Tree",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			engine := &headlessEngine{playbackFakeEngine: playbackFakeEngine{streamTitle: tc.streamTitle}}
			engine.playing = true
			m := newHeadlessModel(t, engine, nil, tc.track)

			// The tick reads the ICY title from the player.
			updated, _ := m.Update(tickMsg(time.Now()))
			m = updated.(Model)
			info := m.ipcState().Track
			if info == nil {
				t.Fatal("the state has no track")
			}
			for _, f := range []struct{ field, got, want string }{
				{"Title", info.Title, tc.wantTitle},
				{"Artist", info.Artist, tc.wantArtist},
				{"Station", info.Station, tc.wantStation},
				{"StreamTitle", info.StreamTitle, tc.wantStream},
			} {
				if f.got != f.want {
					t.Errorf("%s = %q, want %q", f.field, f.got, f.want)
				}
			}
		})
	}
}

func TestHeadlessLibraryRequests(t *testing.T) {
	providers := []provider.Entry{{Key: "test", Name: "Test", Provider: libraryTestProvider{commandsTestProvider{name: "Test"}}}}
	for _, tc := range []struct {
		method string
		params ipc.Params
		ok     func(*testing.T, ipcOutcome) bool
	}{
		{"provider.list", ipc.Params{}, func(t *testing.T, o ipcOutcome) bool {
			r := ipcResult[ipc.Page[ipc.Provider]](t, o)
			return len(r.Items) == 1 && r.Items[0].Search && r.Items[0].Artists && r.Items[0].Albums
		}},
		{"provider.playlists", ipc.Params{Provider: "test"}, func(t *testing.T, o ipcOutcome) bool {
			r := ipcResult[ipc.PlaylistPage](t, o)
			return len(r.Items) == 1 && r.Items[0].ID == "mix" && r.Items[0].Provider == "test"
		}},
		{"provider.search", ipc.Params{Provider: "test", Query: "result"}, func(t *testing.T, o ipcOutcome) bool {
			r := ipcResult[ipc.Page[ipc.Track]](t, o)
			return len(r.Items) == 1 && r.Items[0].Title == "Result"
		}},
		{"provider.artists", ipc.Params{Provider: "test"}, func(t *testing.T, o ipcOutcome) bool {
			r := ipcResult[ipc.Page[ipc.Artist]](t, o)
			return len(r.Items) == 1 && r.Items[0].Name == "Artist"
		}},
		{"provider.artist_albums", ipc.Params{Provider: "test", Artist: "artist"}, func(t *testing.T, o ipcOutcome) bool {
			r := ipcResult[ipc.Page[ipc.Album]](t, o)
			return len(r.Items) == 1 && r.Items[0].Artist == "Artist"
		}},
		{"provider.albums", ipc.Params{Provider: "test"}, func(t *testing.T, o ipcOutcome) bool {
			r := ipcResult[ipc.AlbumPage](t, o)
			return len(r.Items) == 1 && len(r.Sorts) == 1 && r.Items[0].Name == "Album"
		}},
		{"provider.album_tracks", ipc.Params{Provider: "test", Album: "album"}, func(t *testing.T, o ipcOutcome) bool {
			r := ipcResult[ipc.Page[ipc.Track]](t, o)
			return len(r.Items) == 1 && r.Items[0].Title == "Album track"
		}},
		{"provider.tracks", ipc.Params{Provider: "test", Playlist: "mix"}, func(t *testing.T, o ipcOutcome) bool {
			r := ipcResult[ipc.Page[ipc.Track]](t, o)
			return len(r.Items) == 2 && r.Total != nil && *r.Total == 2
		}},
	} {
		t.Run(tc.method, func(t *testing.T) {
			m := newHeadlessModel(t, &headlessEngine{}, providers)
			if outcome := runIPC(t, &m, tc.method, tc.params); !tc.ok(t, outcome) {
				t.Fatalf("%s = %s", tc.method, outcome.job.Result)
			}
		})
	}
}

// queue.load starts the track at index, with shuffle on or off. No earlier
// track starts first.
func TestHeadlessQueueLoadStartsAtIndex(t *testing.T) {
	tracks := []playlist.Track{
		{Path: "/music/one.flac", Title: "One"},
		{Path: "/music/two.flac", Title: "Two"},
		{Path: "/music/three.flac", Title: "Three"},
	}
	providers := []provider.Entry{{Key: "test", Name: "Test", Provider: fixedTracksProvider{commandsTestProvider{name: "Test"}, tracks}}}
	for _, tc := range []struct {
		name    string
		shuffle bool
		index   *int
	}{
		{name: "index", index: new(2)},
		{name: "shuffle index", shuffle: true, index: new(2)},
		{name: "shuffle no index", shuffle: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := &headlessEngine{}
			m := newHeadlessModel(t, engine, providers, playlist.Track{Path: "/music/old.flac", Title: "Old"})
			if tc.shuffle {
				m.playlist.ToggleShuffle()
			}

			// The load works off the event loop, and the play that its
			// result starts must settle, so run the call by hand.
			msg := ipcCall(t, "queue.load", ipc.Params{Provider: "test", Playlist: "mix", Index: tc.index})
			for _, result := range runCmd(m.handleIPCCall(msg)) {
				updated, cmd := m.Update(result)
				m = updated.(Model)
				settlePlay(t, &m, cmd)
			}
			job, _ := msg.Call.Jobs.Get(msg.Call.JobID)
			if result := ipcResult[ipc.AddResult](t, ipcOutcome{method: "queue.load", job: job}); result.Added != len(tracks) {
				t.Fatalf("queue.load = %+v", result)
			}
			index := 0
			if tc.index != nil {
				index = *tc.index
			}
			want := tracks[index].Path
			if !slices.Equal(engine.playCalls, []string{want}) || m.buffering || m.playingTrack.Path != want {
				t.Fatalf("play calls = %v, buffering %v, playing %q; want only %q started", engine.playCalls, m.buffering, m.playingTrack.Path, want)
			}
			if idx := m.playlist.Index(); idx != index || m.plCursor != index {
				t.Fatalf("index = %d, cursor %d; want %d", idx, m.plCursor, index)
			}
		})
	}
}

// queue.add resolves its paths under the context of the job, so job.cancel
// or a server shutdown stops the resolve.
func TestIPCQueueAddResolvesUnderTheJobContext(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	local := filepath.Join(t.TempDir(), "one.mp3")
	if err := os.WriteFile(local, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		ctx        context.Context
		path       string
		wantErr    error
		wantTracks int
	}{
		{name: "canceled job", ctx: canceled, path: "http://127.0.0.1:1/stream", wantErr: context.Canceled},
		{name: "live job", ctx: context.Background(), path: local, wantTracks: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracks, err := resolvePaths(tc.ctx, []string{tc.path})
			if !errors.Is(err, tc.wantErr) || len(tracks) != tc.wantTracks {
				t.Fatalf("resolvePaths = %d tracks, error %v; want %d tracks, error %v", len(tracks), err, tc.wantTracks, tc.wantErr)
			}
		})
	}
}

// fakeDownload is a yt-dlp script that saves a file in the folder of -o and
// prints its path, as --print after_move:%(filepath)j does.
const fakeDownload = `while [ "$1" != -o ]; do shift; done
file="${2%/*}/Artist - Song.m4a"
printf audio > "$file"
printf '"%s"\n' "$file"`

// track.save runs yt-dlp under the context of the job, so job.cancel stops
// the download. A job that runs saves the track.
func TestIPCSaveUsesTheJobContext(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("skipping Unix shell script test on Windows")
	}
	for _, tc := range []struct {
		name     string
		script   string // body of the fake yt-dlp
		cancel   bool
		wantFile string
	}{
		{name: "cancel during the download", script: "exec sleep 30", cancel: true},
		{name: "live job", script: fakeDownload, wantFile: "Artist - Song.m4a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte("#!/bin/sh\n"+tc.script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv(ytdlbin.EnvVar, filepath.Join(bin, "yt-dlp"))
			tracks := playlist.New()
			tracks.Add(playlist.Track{Path: "https://www.youtube.com/watch?v=abc", Title: "Song"})
			m := Model{player: &playbackFakeEngine{playing: true}, playlist: tracks}
			directory := t.TempDir()
			m.SetDownloadsDirectory(directory)

			start := time.Now()
			msg := ipcCall(t, "track.save", ipc.Params{})
			cmd := m.handleIPCCall(msg)
			if cmd == nil {
				t.Fatal("track.save returned no command")
			}
			if tc.cancel {
				time.AfterFunc(100*time.Millisecond, func() { _ = msg.Call.Jobs.Cancel(msg.Call.JobID) })
			}
			for _, result := range runCmd(cmd) {
				if done, ok := result.(ipcDoneMsg); ok {
					done.apply(&m)
				}
			}
			if elapsed := time.Since(start); elapsed > 5*time.Second {
				t.Fatalf("the save returned after %v, want it to stop at the cancel", elapsed)
			}
			job, _ := msg.Call.Jobs.Get(msg.Call.JobID)
			if tc.cancel {
				if job.State != ipc.JobCanceled {
					t.Fatalf("job = %s, want %s", job.State, ipc.JobCanceled)
				}
				return
			}
			if result := ipcResult[ipc.SaveResult](t, ipcOutcome{method: "track.save", job: job}); result.Path != filepath.Join(directory, tc.wantFile) {
				t.Fatalf("saved path = %q, want %q in %q", result.Path, tc.wantFile, directory)
			}
		})
	}
}

func TestIPCTrackConversion(t *testing.T) {
	track := playlist.Track{Path: "https://example.com/stream", Title: "Stream", Artist: "Artist", Realtime: true, Restricted: true}
	info := ipcTrack(track, 3, 2, false)
	converted := ipcTrackToPlaylist(info)
	if info.Index != 3 || info.PlayNext != 2 || !info.Restricted || !info.Live || converted.Path != track.Path || !converted.Stream || !converted.Realtime || !converted.Restricted {
		t.Fatalf("conversion lost metadata: info=%+v converted=%+v", info, converted)
	}
}

// A client gives a saved playlist a new order with the tracks that the provider
// list returned. The tracks keep their disc number, and also the fields that the
// protocol does not have. A list that does not exist yet has nothing to keep.
func TestIPCReplaceKeepsTheSavedFields(t *testing.T) {
	m := newHeadlessModel(t, &headlessEngine{}, nil)
	lp := local.New(nil, nil)
	m.providers = []provider.Entry{{Key: "local", Name: "Local", Provider: lp}}
	want := []playlist.Track{
		{Path: "/cd2/1.mp3", Title: "Third", Album: "Live", TrackNumber: 1, DiscNumber: 2, EmbeddedLyrics: "la la"},
		{Path: "navidrome:track:7", Title: "Second", Stream: true, UserRating: 4, Bookmark: true, ProviderMeta: map[string]string{"navidrome.id": "7"}},
		{Path: "/cd1/1.mp3", Title: "First", Album: "Live", TrackNumber: 1},
	}
	if err := lp.SavePlaylist("Live", []playlist.Track{want[2], want[1], want[0]}); err != nil {
		t.Fatal(err)
	}
	page := ipcResult[ipc.Page[ipc.Track]](t, runIPC(t, &m, "provider.tracks", ipc.Params{Provider: "local", Playlist: "Live"}))
	slices.Reverse(page.Items)
	for _, name := range []string{"Live", "New"} {
		runIPC(t, &m, "playlist.replace", ipc.Params{Provider: "local", Playlist: name, Tracks: page.Items}).mustOK(t)
	}
	if got, err := lp.Tracks("Live"); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("tracks = %+v, err %v, want %+v", got, err, want)
	}
	if got, err := lp.Tracks("New"); err != nil || !slices.Equal(trackPaths(got), trackPaths(want)) || got[1].UserRating != 0 {
		t.Fatalf("tracks of the new playlist = %+v, err %v, want the tracks of the call", got, err)
	}
}

// A client or a plugin can keep a track of an older version. Its path is a
// stream URL with the login of that time. The queue takes it as the song that
// the provider gives now, so the two compare equal.
func TestOldServerTrackGetsStablePath(t *testing.T) {
	saved := "https://music.example.com/rest/stream?c=cliamp&id=s1&s=ab&t=cd&u=alice"
	t.Cleanup(func() { playlist.SetStreamOwner(nil) })
	playlist.SetStreamOwner(func(rawURL string) (server, id string, ok bool) {
		return "navidrome", "s1", rawURL == saved
	})
	want := playlist.Track{Path: "navidrome:track:s1", Title: "Song", Stream: true, ProviderMeta: map[string]string{"navidrome.id": "s1"}}
	for name, add := range map[string]func(m *Model) *playlist.Playlist{
		"queue.add of a client": func(m *Model) *playlist.Playlist {
			runIPC(t, m, "queue.add", ipc.Params{Tracks: []ipc.Track{{Path: saved, Title: "Song"}}})
			return m.playlist
		},
		"queue.add of a plugin": func(m *Model) *playlist.Playlist {
			next, _ := m.Update(PluginQueueMsg{Op: "add_track", Track: playlist.Track{Path: saved, Title: "Song"}})
			*m = next.(Model)
			return m.playlist
		},
		"queue.append of a plugin": func(m *Model) *playlist.Playlist {
			next, _ := m.Update(PluginQueueMsg{Op: "append", Tracks: []playlist.Track{{Path: saved, Title: "Song", Stream: true}}})
			*m = next.(Model)
			return m.playlist
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := Model{player: &playbackFakeEngine{}, playlist: playlist.New()}
			if got := add(&m).Tracks(); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
				t.Fatalf("queue = %+v, want %+v", got, want)
			}
		})
	}

	// The heart of the song compares the path too.
	m, store := favoriteKeyTestModel(t)
	if _, err := store.Toggle(want); err != nil {
		t.Fatal(err)
	}
	m.refreshFavSet()
	outcome := runIPC(t, &m, "track.favorite", ipc.Params{Track: &ipc.Track{Path: saved, Title: "Song"}})
	if result := ipcResult[ipc.FavoriteResult](t, outcome); result.Favorite || store.Count() != 0 {
		t.Fatalf("favorite = %v with %d entries, want the saved favorite removed", result.Favorite, store.Count())
	}
}

// countingCatalogProvider is a station catalog that counts the catalog
// searches and clears that change the search of its pane.
type countingCatalogProvider struct {
	stationCatalogProvider
	catalogSearches int
	clears          int
	searches        []string
}

func (p *countingCatalogProvider) SearchCatalog(query string) (int, error) {
	p.catalogSearches++
	return p.stationCatalogProvider.SearchCatalog(query)
}
func (p *countingCatalogProvider) ClearSearch() {
	p.clears++
	p.stationCatalogProvider.ClearSearch()
}

// statelessStationProvider is a station catalog that can also search with no
// pane state, as the radio provider does with SearchStations.
type statelessStationProvider struct{ *countingCatalogProvider }

func (p statelessStationProvider) SearchStations(_ context.Context, query string, limit int) ([]playlist.Track, error) {
	p.searches = append(p.searches, fmt.Sprintf("stations %s/%d", query, limit))
	return []playlist.Track{{Path: "https://radio.example/jazz", Title: "Jazz", Stream: true}}, nil
}

// trackSearchCatalogProvider is a catalog that also searches tracks, as the
// podcast provider does with SearchTracks.
type trackSearchCatalogProvider struct{ *countingCatalogProvider }

func (p trackSearchCatalogProvider) SearchTracks(_ context.Context, query string, limit int) ([]playlist.Track, error) {
	p.searches = append(p.searches, fmt.Sprintf("tracks %s/%d", query, limit))
	return []playlist.Track{{Path: "https://pod.example/jazz.mp3", Title: "Jazz"}}, nil
}

// An IPC search uses SearchTracks or SearchStations and leaves the pane search
// as it is: the provider keeps its search rows and the pane keeps its query. A
// provider with only a catalog search gets an error and no catalog search.
func TestIPCProviderSearchKeepsThePaneSearch(t *testing.T) {
	for _, tc := range []struct {
		name     string
		wrap     func(*countingCatalogProvider) playlist.Provider
		searches []string
		wantCode string
	}{
		{name: "SearchTracks", wrap: func(c *countingCatalogProvider) playlist.Provider {
			return trackSearchCatalogProvider{c}
		}, searches: []string{"tracks jazz/6"}},
		{name: "SearchStations", wrap: func(c *countingCatalogProvider) playlist.Provider {
			return statelessStationProvider{c}
		}, searches: []string{"stations jazz/6"}},
		{name: "catalog search only", wrap: func(c *countingCatalogProvider) playlist.Provider {
			return c
		}, wantCode: ipc.CodeUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			counts := &countingCatalogProvider{stationCatalogProvider: stationCatalogProvider{commandsTestProvider: commandsTestProvider{name: "Radio"}}}
			m := newHeadlessModel(t, &headlessEngine{}, []provider.Entry{{Key: "radio", Name: "Radio", Provider: tc.wrap(counts)}})
			counts.searching = true
			m.provSearch.query = "rock"
			m.provPane.lists = []playlist.PlaylistInfo{{ID: "s:0", Name: "Rock FM"}}

			list := ipcResult[ipc.Page[ipc.Provider]](t, runIPC(t, &m, "provider.list", ipc.Params{}))
			if len(list.Items) != 1 || list.Items[0].Search != (tc.wantCode == "") {
				t.Fatalf("provider.list = %+v, want search %v", list.Items, tc.wantCode == "")
			}
			outcome := runIPC(t, &m, "provider.search", ipc.Params{Provider: "radio", Query: "jazz", Limit: 5})
			if outcome.code() != tc.wantCode {
				t.Fatalf("provider.search = %s: %s, want %q", outcome.code(), outcome.message(), tc.wantCode)
			}
			if tc.wantCode == "" {
				if page := ipcResult[ipc.Page[ipc.Track]](t, outcome); len(page.Items) != 1 || page.Items[0].Title != "Jazz" {
					t.Fatalf("provider.search = %+v", page)
				}
			}
			if !slices.Equal(counts.searches, tc.searches) {
				t.Fatalf("searches = %v, want %v", counts.searches, tc.searches)
			}
			if counts.catalogSearches != 0 || counts.clears != 0 || !counts.IsSearching() {
				t.Fatalf("pane search changed: %d catalog searches, %d clears, searching %v", counts.catalogSearches, counts.clears, counts.IsSearching())
			}
			if m.provSearch.query != "rock" || len(m.provPane.lists) != 1 || m.provPane.lists[0].ID != "s:0" {
				t.Fatalf("pane state = %q %+v, want the rock search rows", m.provSearch.query, m.provPane.lists)
			}
		})
	}
}

// The IPC search of the radio provider must take the SearchStations path. A
// changed method set would make every IPC radio search fail.
var _ stationSearcher = (*radio.Provider)(nil)

// An IPC search on the radio provider runs SearchStations under the context
// of the job and keeps the pane search rows. The context is canceled, so no
// request leaves the process. A request that ignores the context fails with a
// dial error through the proxy.
func TestIPCRadioSearchKeepsThePaneSearch(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy"} {
		t.Setenv(key, "http://127.0.0.1:1")
	}
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	prov := radio.New(radio.Options{Country: radio.CountryDeclined})
	prov.SetSearchResults([]radio.CatalogStation{{Name: "Rock FM", URL: "https://rock.example/stream"}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, failure := searchProvider(ctx, provider.Entry{Key: "radio", Name: "Radio", Provider: prov}, "jazz", 5)
	if failure == nil || !strings.Contains(failure.Message, context.Canceled.Error()) {
		t.Fatalf("searchProvider error = %v, want the canceled job context", failure)
	}
	lists, err := prov.Playlists()
	if err != nil {
		t.Fatal(err)
	}
	if !prov.IsSearching() || len(lists) != 1 || lists[0].Name != "Rock FM" {
		t.Fatalf("pane rows = %+v, searching %v; want the Rock FM search row", lists, prov.IsSearching())
	}
}

type cappedAlbums struct{ libraryTestProvider }

func (cappedAlbums) AlbumList(_ string, offset, size int) ([]provider.AlbumInfo, error) {
	return make([]provider.AlbumInfo, min(size, 500, max(0, 501-offset))), nil
}

func TestIPCAlbumsAtProviderLimit(t *testing.T) {
	m := newHeadlessModel(t, &headlessEngine{}, []provider.Entry{{Key: "test", Provider: cappedAlbums{}}})
	p := ipc.Params{Provider: "test", Limit: 500}
	first := ipcResult[ipc.AlbumPage](t, runIPC(t, &m, "provider.albums", p))
	if len(first.Items) != 500 || first.NextOffset == nil || *first.NextOffset != 500 {
		t.Fatal("the first page did not advertise the last album")
	}
	p.Offset = *first.NextOffset
	last := ipcResult[ipc.AlbumPage](t, runIPC(t, &m, "provider.albums", p))
	if len(last.Items) != 1 || last.NextOffset != nil {
		t.Fatalf("last page = %+v", last)
	}
}

type allAlbums struct{ libraryTestProvider }

func (allAlbums) AlbumList(string, int, int) ([]provider.AlbumInfo, error) {
	return make([]provider.AlbumInfo, 25), nil
}

// A provider without pages returns all its albums for each call.
func TestIPCAlbumsOfProviderWithoutPages(t *testing.T) {
	m := newHeadlessModel(t, &headlessEngine{}, []provider.Entry{{Key: "test", Provider: allAlbums{}}})
	var got []int
	for offset := 0; len(got) < 9; {
		page := ipcResult[ipc.AlbumPage](t, runIPC(t, &m, "provider.albums", ipc.Params{Provider: "test", Offset: offset, Limit: 10}))
		got = append(got, len(page.Items))
		if page.NextOffset == nil {
			break
		}
		offset = *page.NextOffset
	}
	if want := []int{10, 10, 5}; !slices.Equal(got, want) {
		t.Fatalf("albums on each page = %v, want %v", got, want)
	}
}

func TestHeadlessProviderFavoriteAndCatalog(t *testing.T) {
	prov := &stationCatalogProvider{commandsTestProvider: commandsTestProvider{name: "Catalog"}}
	m := newHeadlessModel(t, &headlessEngine{}, []provider.Entry{{Key: "radio", Name: "Radio", Provider: prov}})

	runIPC(t, &m, "provider.favorite", ipc.Params{Provider: "radio", Playlist: "c:station"}).mustOK(t)
	if prov.favorite != "c:station" {
		t.Fatalf("provider favorite = %q, want c:station", prov.favorite)
	}
	if page := ipcResult[ipc.PlaylistPage](t, runIPC(t, &m, "provider.playlists", ipc.Params{Provider: "radio"})); len(page.Items) != 1 || !page.Items[0].Favoritable {
		t.Fatalf("provider.playlists = %+v", page)
	}
	if result := ipcResult[ipc.CatalogResult](t, runIPC(t, &m, "provider.catalog", ipc.Params{Provider: "radio", Limit: 50})); result.Total != 1 {
		t.Fatalf("provider.catalog = %+v", result)
	}
}

// favoriteRowsProvider lists rows that the provider marks, as the radio and
// podcast providers mark favorite stations and subscribed shows.
type favoriteRowsProvider struct{ commandsTestProvider }

func (favoriteRowsProvider) Playlists() ([]playlist.PlaylistInfo, error) {
	return []playlist.PlaylistInfo{
		{ID: "f:https://radio.example/a", Name: "Marked", Favorite: true},
		{ID: "f:https://radio.example/b", Name: "Prefix only"},
		{ID: "mix", Name: "Marked without a prefix", Favorite: true},
	}, nil
}

// provider.playlists reports the favorite mark that the provider sets on the
// row. It does not read the f: prefix of the ID.
func TestIPCPlaylistsReportTheProviderFavoriteMark(t *testing.T) {
	prov := favoriteRowsProvider{commandsTestProvider{name: "Rows"}}
	m := newHeadlessModel(t, &headlessEngine{}, []provider.Entry{{Key: "rows", Name: "Rows", Provider: prov}})
	page := ipcResult[ipc.PlaylistPage](t, runIPC(t, &m, "provider.playlists", ipc.Params{Provider: "rows"}))
	if len(page.Items) != 3 {
		t.Fatalf("provider.playlists = %+v", page)
	}
	for i, want := range []bool{true, false, true} {
		if got := page.Items[i].Favorite; got != want {
			t.Errorf("row %q favorite = %v, want %v", page.Items[i].Name, got, want)
		}
	}
}

// partialRowsProvider lists the rows it could load with the error that cut
// the list short, as Bandcamp keeps its Library rows when the playlist
// endpoint fails.
type partialRowsProvider struct {
	commandsTestProvider
	rows []playlist.PlaylistInfo
}

func (p partialRowsProvider) Playlists() ([]playlist.PlaylistInfo, error) {
	return p.rows, errors.New("playlists unavailable")
}

// provider.playlists sends the rows of a partial list with the error as a
// warning. A failure with no rows fails the call.
func TestIPCPlaylistsKeepPartialRows(t *testing.T) {
	for _, tc := range []struct {
		name     string
		rows     []playlist.PlaylistInfo
		wantRows int
	}{
		{name: "partial list", rows: []playlist.PlaylistInfo{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}, wantRows: 2},
		{name: "no rows"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prov := partialRowsProvider{commandsTestProvider{name: "Rows"}, tc.rows}
			m := newHeadlessModel(t, &headlessEngine{}, []provider.Entry{{Key: "rows", Name: "Rows", Provider: prov}})
			outcome := runIPC(t, &m, "provider.playlists", ipc.Params{Provider: "rows"})
			if tc.wantRows == 0 {
				if outcome.code() != ipc.CodeFailed || !strings.Contains(outcome.message(), "playlists unavailable") {
					t.Fatalf("provider.playlists = %s: %s, want the error of the provider", outcome.code(), outcome.message())
				}
				return
			}
			page := ipcResult[ipc.PlaylistPage](t, outcome)
			if len(page.Items) != tc.wantRows || !strings.Contains(page.Warning, "playlists unavailable") {
				t.Fatalf("provider.playlists = %+v, want %d rows and the error of the provider", page, tc.wantRows)
			}
		})
	}
}

func TestHeadlessPlaylistMutations(t *testing.T) {
	prov := &writableTestProvider{commandsTestProvider: commandsTestProvider{name: "Writable"}, removed: -1}
	m := newHeadlessModel(t, &headlessEngine{}, []provider.Entry{{Key: "local", Name: "Local", Provider: prov}})
	three := 3
	for _, tc := range []struct {
		method string
		params ipc.Params
	}{
		{"playlist.create", ipc.Params{Provider: "local", Name: "Mix"}},
		{"playlist.rename", ipc.Params{Provider: "local", Playlist: "Mix", Name: "New"}},
		{"playlist.delete", ipc.Params{Provider: "local", Playlist: "Old"}},
		{"playlist.remove", ipc.Params{Provider: "local", Playlist: "Mix", Index: &three}},
		{"playlist.add", ipc.Params{Provider: "local", Playlist: "Mix", Tracks: []ipc.Track{{Path: "/song.flac"}}}},
	} {
		runIPC(t, &m, tc.method, tc.params).mustOK(t)
	}
	if prov.created != "Mix" || prov.renamed != "Mix:New" || prov.deleted != "Old" || prov.removed != 3 || !slices.Equal(prov.added, []string{"Mix:/song.flac"}) {
		t.Fatalf("writes were not forwarded: %+v", prov)
	}
}

// track.favorite toggles the ♥ favorite and copies the change to the
// provider that owns the track. That provider ends with the last state.
func TestHeadlessFavoriteSyncsOwningProvider(t *testing.T) {
	for _, tc := range []struct {
		name      string
		path      string
		wantCalls bool
	}{
		{name: "local file", path: "/song.flac"},
		{name: "provider track", path: "fake:track:1", wantCalls: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &dirSourceTestProvider{commandsTestProvider: commandsTestProvider{name: "Local"}}
			fake := &fakeTrackFavoriter{commandsTestProvider: commandsTestProvider{name: "Fake"}, prefix: "fake:"}
			m := newHeadlessModel(t, &headlessEngine{}, []provider.Entry{
				{Key: "local", Name: "Local", Provider: store},
				{Key: "fake", Name: "Fake", Provider: fake},
			})
			m.localProvider, m.favStore = store, store.useFavorites(t)
			track := ipc.Track{Path: tc.path, Title: "Song"}

			for _, want := range []bool{true, false} {
				// The call ends at once and returns the sync to the
				// provider as a command, so run its commands by hand.
				msg := ipcCall(t, "track.favorite", ipc.Params{Track: &track})
				for _, result := range runCmd(m.handleIPCCall(msg)) {
					updated, _ := m.Update(result)
					m = updated.(Model)
				}
				job, _ := msg.Call.Jobs.Get(msg.Call.JobID)
				if result := ipcResult[ipc.FavoriteResult](t, ipcOutcome{method: "track.favorite", job: job}); result.Favorite != want {
					t.Fatalf("track.favorite = %v, want %v", result.Favorite, want)
				}
				if got := store.favs.IsFavorited(tc.path); got != want {
					t.Fatalf("favorited = %v, want %v", got, want)
				}
			}
			if !tc.wantCalls {
				time.Sleep(50 * time.Millisecond)
				if calls := fake.recorded(); len(calls) != 0 {
					t.Fatalf("provider calls = %v, want none", calls)
				}
				return
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				calls := fake.recorded()
				if len(calls) > 0 && calls[len(calls)-1] == "remove "+tc.path {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("provider calls = %v, want the last call to remove %s", calls, tc.path)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

func TestHeadlessClearsHistory(t *testing.T) {
	m := newHeadlessModel(t, &headlessEngine{}, nil)
	store := history.New()
	if err := store.Record(playlist.Track{Path: "/song.flac"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if page := ipcResult[ipc.Page[ipc.HistoryEntry]](t, runIPC(t, &m, "history.list", ipc.Params{})); len(page.Items) != 1 || page.Items[0].Track.Path != "/song.flac" {
		t.Fatalf("history.list = %+v, want 1 entry", page)
	}
	runIPC(t, &m, "history.clear", ipc.Params{}).mustOK(t)
	if entries, err := store.Recent(0); err != nil || len(entries) != 0 {
		t.Fatalf("history after the clear = %+v, err %v", entries, err)
	}
}

// IPC history.clear refreshes the surfaces that list Recently Played, as a
// history write does: the playlist manager rows and its open track list.
func TestIPCHistoryClearRefreshesTheManager(t *testing.T) {
	m := newHeadlessModel(t, &headlessEngine{}, nil)
	store := history.New()
	for _, path := range []string{"/one.flac", "/two.flac"} {
		if err := store.Record(playlist.Track{Path: path}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	lp := local.New(nil, store)
	m.localProvider, m.historyStore = lp, store
	m.openPlaylistManager()
	m.plMgrEnterTrackList(history.PlaylistName)
	if len(m.plManager.tracks) != 2 {
		t.Fatalf("manager tracks = %d, want 2 before the clear", len(m.plManager.tracks))
	}

	runIPC(t, &m, "history.clear", ipc.Params{}).mustOK(t)
	deliver(&m, m.reloadLocalTracks())
	if len(m.plManager.tracks) != 0 {
		t.Fatalf("manager tracks = %d after the clear, want 0", len(m.plManager.tracks))
	}
	for _, pl := range m.plManager.playlists {
		if pl.Name == history.PlaylistName && pl.TrackCount != 0 {
			t.Fatalf("manager row %q counts %d tracks after the clear, want 0", pl.Name, pl.TrackCount)
		}
	}
}
