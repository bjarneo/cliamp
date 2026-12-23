package model

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// stationListServer serves the M3U and PLS files of a station. Its URL ends
// in no slash.
func stationListServer(t *testing.T) string {
	t.Helper()
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := map[string]string{
			"/channels.m3u":  "#EXTM3U\n#EXTINF:-1,One\n" + server.URL + "/one\n#EXTINF:-1,Two\n" + server.URL + "/two\n#EXTINF:-1,Three\n" + server.URL + "/three\n",
			"/station.pls":   "[playlist]\nFile1=" + server.URL + "/one\nLength1=-1\nNumberOfEntries=1\n",
			"/relative.m3u8": "one\n",
			"/rooted.m3u":    "/one\n",
			"/files.m3u":     "C:\\Music\\one.mp3\n" + server.URL + "/one\n",
			"/hls.m3u8":      "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=64000\nchunks.m3u8\n",
			"/empty.m3u":     "#EXTM3U\n",
		}[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// A station often has the URL of an M3U or PLS file. The player opens the
// first stream of that file, and the queue keeps the station.
func TestStationListPlaysItsStream(t *testing.T) {
	server := stationListServer(t)
	for _, tc := range []struct {
		name, path, want string
	}{
		{"M3U", server + "/channels.m3u", server + "/one"},
		{"PLS", server + "/station.pls", server + "/one"},
		{"relative entry", server + "/relative.m3u8", server + "/one"},
		{"rooted entry", server + "/rooted.m3u", server + "/one"},
		{"local path in a remote list", server + "/files.m3u", server + "/one"},
		// ffmpeg opens an HLS playlist by its own URL.
		{"HLS", server + "/hls.m3u8", server + "/hls.m3u8"},
		// The player reports what is wrong with a list that names no stream.
		{"empty list", server + "/empty.m3u", server + "/empty.m3u"},
		{"no list", server + "/gone.m3u", server + "/gone.m3u"},
		{"stream", server + "/one", server + "/one"},
		{"local file", "/music/one.mp3", "/music/one.mp3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := &headlessEngine{}
			station := playlist.Track{Path: tc.path, Title: "Station", Stream: playlist.IsURL(tc.path)}
			m := newHeadlessModel(t, engine, nil, station)
			settleStarts(&m, m.playCurrentTrack())
			if !slices.Equal(engine.playCalls, []string{tc.want}) {
				t.Fatalf("the player opened %q, want %q", engine.playCalls, tc.want)
			}
			if got, _ := m.currentPlaybackTrack(); got.Path != tc.path || m.playlist.Len() != 1 {
				t.Fatalf("track = %q of %d, want the station", got.Path, m.playlist.Len())
			}

			_ = preloadStreamCmd(engine, tc.path, 0, nil, 1, engine.BeginPreload())()
			if !slices.Equal(engine.preloadCalls, []string{tc.want}) {
				t.Fatalf("the player preloaded %q, want %q", engine.preloadCalls, tc.want)
			}
		})
	}
}

// queue.load lists each channel of a station whose URL is a list. Such a queue
// is no copy of a saved playlist, also when the old queue was one. A list with
// more rows keeps them, and so does a saved station whose URL names 1 stream.
func TestIPCQueueLoadListsTheChannelsOfAStation(t *testing.T) {
	server := stationListServer(t)
	station := playlist.Track{Path: server + "/channels.m3u", Title: "Radio", Stream: true, Realtime: true}
	song := playlist.Track{Path: "/music/song.mp3", Title: "Song"}
	saved := func(file string) playlist.Track {
		return playlist.Track{Path: server + file, Title: "Radio", Artist: "Jazz", Stream: true, Realtime: true, ProviderMeta: map[string]string{"example.id": "7"}}
	}
	for _, tc := range []struct {
		name       string
		tracks     []playlist.Track
		index      *int
		want       []string
		wantPlay   string
		wantLoaded string
	}{
		{name: "station", tracks: []playlist.Track{station}, want: []string{server + "/one", server + "/two", server + "/three"}, wantPlay: server + "/one"},
		{name: "last channel", tracks: []playlist.Track{station}, index: new(2), want: []string{server + "/one", server + "/two", server + "/three"}, wantPlay: server + "/three"},
		{name: "saved playlist", tracks: []playlist.Track{station, song}, want: []string{station.Path, song.Path}, wantPlay: server + "/one", wantLoaded: "Mix"},
		{name: "saved song", tracks: []playlist.Track{song}, want: []string{song.Path}, wantPlay: song.Path, wantLoaded: "Mix"},
		{name: "saved PLS station", tracks: []playlist.Track{saved("/station.pls")}, want: []string{server + "/station.pls"}, wantPlay: server + "/one", wantLoaded: "Mix"},
		{name: "saved HLS station", tracks: []playlist.Track{saved("/hls.m3u8")}, want: []string{server + "/hls.m3u8"}, wantPlay: server + "/hls.m3u8", wantLoaded: "Mix"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := &headlessEngine{}
			local := remoteListProvider{commandsTestProvider{name: "Local"}, tc.tracks}
			m := newHeadlessModel(t, engine, []provider.Entry{{Key: "local", Name: "Local", Provider: local}})
			m.localProvider, m.loadedPlaylist = local, "Old"
			msg := ipcCall(t, "queue.load", ipc.Params{Playlist: "Mix", Index: tc.index})
			for _, result := range runCmd(m.handleIPCCall(msg)) {
				updated, cmd := m.Update(result)
				m = updated.(Model)
				settleStarts(&m, cmd)
			}

			job, _ := msg.Call.Jobs.Get(msg.Call.JobID)
			result := ipcResult[ipc.AddResult](t, ipcOutcome{method: "queue.load", job: job})
			if got := trackPaths(m.playlist.Tracks()); !slices.Equal(got, tc.want) || result.Added != len(tc.want) {
				t.Fatalf("queue = %q, added = %d, want %q", got, result.Added, tc.want)
			}
			if got := m.playlist.Tracks()[0]; tc.wantLoaded != "" && (got.Title != tc.tracks[0].Title || got.Artist != tc.tracks[0].Artist || !maps.Equal(got.ProviderMeta, tc.tracks[0].ProviderMeta)) {
				t.Fatalf("first row = %+v, want %+v", got, tc.tracks[0])
			}
			if !slices.Equal(engine.playCalls, []string{tc.wantPlay}) {
				t.Fatalf("the player opened %q, want %q", engine.playCalls, tc.wantPlay)
			}
			if m.loadedPlaylist != tc.wantLoaded {
				t.Fatalf("loadedPlaylist = %q, want %q", m.loadedPlaylist, tc.wantLoaded)
			}
		})
	}
}
