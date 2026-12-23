package model

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/resolve"
)

// feedServer answers HTTP 500 until it is up, and counts the requests.
type feedServer struct {
	up   atomic.Bool
	gets atomic.Int32
}

func (s *feedServer) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	s.gets.Add(1)
	if !s.up.Load() {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	io.WriteString(w, ipcPodcastRSS)
}

// channelTestProvider loads a list from its ID, a feed URL. As in cliamp
// radio, the playlist opens before the tracks arrive.
type channelTestProvider struct{ commandsTestProvider }

func (channelTestProvider) OpenListImmediately() bool { return true }

func (channelTestProvider) Tracks(id string) ([]playlist.Track, error) {
	return resolve.Remote([]string{id})
}

// messageLine returns the message below the playlist.
func messageLine(m *Model) string { return strings.TrimSpace(stripAnsi(m.renderTransient())) }

const retryHint = "ERR: Ctrl+R to retry: "

// Each press of Ctrl+R in the playlist sends the request of a failed load
// again, until the load succeeds.
func TestCtrlRStartsAFailedLoadAgain(t *testing.T) {
	useHome(t, t.TempDir())
	for _, tt := range []struct {
		name string
		load func(t *testing.T, m *Model, feed string) tea.Cmd
	}{
		{"typed URL", func(t *testing.T, m *Model, feed string) tea.Cmd {
			press(t, m, "u")
			m.handlePaste(feed)
			return press(t, m, "enter")
		}},
		{"start argument", func(_ *testing.T, m *Model, feed string) tea.Cmd {
			m.SetPendingURLs([]string{feed})
			return resolveRemoteCmd([]string{feed}, true)
		}},
		{"feed row", func(t *testing.T, m *Model, feed string) tea.Cmd {
			m.playlist.Add(playlist.Track{Title: "Show", Path: feed, Feed: true})
			return press(t, m, "enter")
		}},
		{"provider list", func(t *testing.T, m *Model, feed string) tea.Cmd {
			lists := []playlist.PlaylistInfo{{ID: feed, Name: "Show"}}
			m.provider = channelTestProvider{commandsTestProvider{name: "Channels", lists: lists}}
			m.provPane.lists, m.focus = lists, focusProvider
			return press(t, m, "enter")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			feed := &feedServer{}
			srv := httptest.NewServer(feed)
			defer srv.Close()
			m := keybindingTestModel()
			m.width, m.height = 100, 30
			m.recomputeLayout()

			cmd := tt.load(t, &m, srv.URL+"/feed.xml")
			for tries := int32(1); tries <= 3; tries++ {
				run(&m, cmd)
				if got := feed.gets.Load(); got != tries {
					t.Fatalf("the server got %d requests, want %d", got, tries)
				}
				if line := messageLine(&m); !strings.HasPrefix(line, retryHint) || !strings.Contains(m.err.Error(), "500") {
					t.Fatalf("message = %q for the error %v, want the error of the server with the retry key", line, m.err)
				}
				if tries == 3 {
					feed.up.Store(true)
				}
				if cmd = press(t, &m, "ctrl+r"); cmd == nil || m.err != nil {
					t.Fatalf("Ctrl+R after try %d started no load, err = %v", tries, m.err)
				}
			}
			run(&m, cmd)

			if got := queuePaths(m); m.err != nil || !slices.Equal(got, []string{"https://example.com/z.mp3", "https://example.com/a.mp3"}) {
				t.Fatalf("queue = %q with the error %v, want the episodes", got, m.err)
			}
		})
	}
}

// The mark in the source pane belongs to the list of the queue. A list whose
// load failed has the mark only while it loads.
func TestFailedListLosesTheMark(t *testing.T) {
	feed := &feedServer{}
	srv := httptest.NewServer(feed)
	defer srv.Close()
	lists := []playlist.PlaylistInfo{{ID: "old", Name: "Old"}, {ID: srv.URL + "/feed.xml", Name: "Show"}}
	m := keybindingTestModel()
	m.provider = channelTestProvider{commandsTestProvider{name: "Channels", lists: lists}}
	m.provPane.lists, m.provPane.cursor, m.focus = lists, 1, focusProvider
	m.activeProviderPlaylistID = "old"
	marked := func(when, want string) {
		t.Helper()
		for _, list := range lists {
			if m.isProviderRowActive(list) != (list.Name == want) {
				t.Errorf("%s: the mark of %s = %v, want the mark on %s", when, list.Name, m.isProviderRowActive(list), want)
			}
		}
	}

	cmd := press(t, &m, "enter")
	for range 2 {
		marked("during the load", "Show")
		run(&m, cmd)
		marked("after the error", "Old")
		cmd = press(t, &m, "ctrl+r")
	}
	feed.up.Store(true)
	run(&m, cmd)
	marked("after the load", "Show")
}

// The error of a list that did not open goes away when the user opens another
// source. The error of a track stays, because it does not belong to the source.
func TestProviderSwitchDropsTheErrorOfAList(t *testing.T) {
	refused := errors.New("connection refused")
	for _, tt := range []struct {
		name string
		err  error
		want error
	}{
		{"a list of the old source", &loadError{error: refused, provider: "A"}, nil},
		{"a feed", &loadError{error: refused}, refused},
		{"a track", refused, refused},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := keybindingTestModel()
			m.providers = []provider.Entry{
				{Key: "a", Name: "A", Provider: commandsTestProvider{name: "A"}},
				{Key: "b", Name: "B", Provider: commandsTestProvider{name: "B"}},
			}
			m.provider = m.providers[0].Provider
			m.err = tt.err
			run(&m, m.switchProvider(1))
			if !errors.Is(m.err, tt.want) {
				t.Errorf("error after the switch = %v, want %v", m.err, tt.want)
			}
		})
	}
}

// The files that the file browser picked go to the same place after a retry.
func TestCtrlRLoadsThePickedFilesAgain(t *testing.T) {
	for _, tt := range []struct {
		name   string
		keys   []string
		target string
		check  func(*Model, *writableTestProvider, string) bool
	}{
		{"append", []string{"enter"}, "", func(m *Model, _ *writableTestProvider, song string) bool {
			return slices.Equal(queuePaths(*m), []string{"old.mp3", song})
		}},
		{"replace the queue", []string{"R", "enter"}, "", func(m *Model, _ *writableTestProvider, song string) bool {
			return slices.Equal(queuePaths(*m), []string{song})
		}},
		{"save to a playlist", []string{"w"}, "", func(m *Model, _ *writableTestProvider, song string) bool {
			return m.plPicker.visible && len(m.plPicker.tracks) == 1 && m.plPicker.tracks[0].Path == song
		}},
		{"add to a playlist", []string{"enter"}, "Mix", func(_ *Model, p *writableTestProvider, song string) bool {
			return slices.Equal(p.added, []string{"Mix:" + song})
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			song := filepath.Join(t.TempDir(), "song.mp3")
			prov := &writableTestProvider{commandsTestProvider: commandsTestProvider{name: "Local"}}
			m := keybindingTestModel()
			m.localProvider, m.provider = prov, prov
			m.player = &playbackFakeEngine{playing: true}
			m.playlist.Add(playlist.Track{Title: "Old", Path: "old.mp3"})
			m.width, m.height = 100, 40
			m.recomputeLayout()
			m.fileBrowser = fileBrowserState{
				visible: true, targetPlaylist: tt.target, dir: filepath.Dir(song),
				entries:  []fbEntry{{name: "song.mp3", path: song, isAudio: true}},
				selected: map[string]bool{song: true},
			}

			run(&m, press(t, &m, tt.keys...))
			if line := messageLine(&m); !strings.HasPrefix(line, retryHint) {
				t.Fatalf("message = %q, want the error with the retry key", line)
			}
			if err := os.WriteFile(song, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			run(&m, press(t, &m, "ctrl+r"))

			if m.err != nil || !tt.check(&m, prov, song) {
				t.Fatalf("queue = %q, added = %v, picker = %v, err = %v", queuePaths(m), prov.added, m.plPicker.tracks, m.err)
			}
		})
	}
}

// The message and the hint bar name Ctrl+R only where the key helps. In the
// provider pane the key reloads the provider.
func TestLoadErrorNamesCtrlROnlyWhereItHelps(t *testing.T) {
	failURL := func(m *Model) {
		sendMsg(m, feedsLoadedMsg{gen: m.feedRequest, err: errors.New("server is down")})
	}
	failList := func(m *Model) {
		sendMsg(m, tracksLoadedMsg{gen: m.requests.tracks, providerName: m.provider.Name(), playlistID: "a", err: errors.New("server is down")})
	}
	for _, tt := range []struct {
		name  string
		fail  func(*Model)
		setup func(*Model)
		want  bool
	}{
		{"URL in the playlist", failURL, func(m *Model) { m.focus = focusPlaylist }, true},
		{"URL with the focus on Volume", failURL, func(m *Model) { m.focus = focusVolume }, false},
		{"URL in the provider pane", failURL, func(m *Model) { m.focus = focusProvider }, false},
		{"URL over the queue", failURL, func(m *Model) { m.focus = focusPlaylist; m.queue.visible = true }, false},
		{"list in the playlist", failList, func(m *Model) { m.focus = focusPlaylist }, true},
		{"list in the provider pane", failList, func(m *Model) { m.focus = focusProvider }, true},
		{"list of another provider", failList, func(m *Model) { m.provider = m.providers[1].Provider }, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newLayoutTestModel(120, 40)
			m.providers = keybindingTestModel().providers
			m.provider = m.providers[0].Provider
			m.provPane.lists = []playlist.PlaylistInfo{{ID: "a", Name: "A"}}
			tt.fail(&m)
			tt.setup(&m)
			m.recomputeLayout()

			want := "ERR: server is down"
			if tt.want {
				want = retryHint + "server is down"
			}
			if got := messageLine(&m); got != want {
				t.Errorf("message = %q, want %q", got, want)
			}
			mode, _ := m.commandContext()
			if got := strings.Contains(stripAnsi(m.commandHelp(mode)), "Ctrl+R Retry"); mode == commandModeMain && got != tt.want {
				t.Errorf("Ctrl+R Retry in the hint bar = %v, want %v", got, tt.want)
			}
		})
	}
}

// A provider refresh answers the error of a list, but not that of a URL.
func TestProviderRefreshDropsOnlyTheListError(t *testing.T) {
	for _, list := range []bool{true, false} {
		m := newLayoutTestModel(100, 30)
		m.provider = commandsTestProvider{name: "Local", lists: []playlist.PlaylistInfo{{ID: "a", Name: "A"}}}
		m.provPane.lists, m.focus = []playlist.PlaylistInfo{{ID: "a", Name: "A"}}, focusProvider
		m.recomputeLayout()
		var failed tea.Msg = feedsLoadedMsg{gen: m.feedRequest, err: errors.New("server is down")}
		if list {
			failed = tracksLoadedMsg{gen: m.requests.tracks, providerName: "Local", playlistID: "a", err: errors.New("server is down")}
		}
		sendMsg(&m, failed)

		run(&m, press(t, &m, "ctrl+r"))
		if m.err == nil != list {
			t.Errorf("list %v: err = %v after the refresh", list, m.err)
		}
	}
}

// A new load takes the place of the failed one, so Ctrl+R cannot start the
// old load while the new one runs.
func TestNewLoadDropsTheErrorOfTheOldOne(t *testing.T) {
	m := newLayoutTestModel(100, 30)
	sendMsg(&m, feedsLoadedMsg{gen: m.feedRequest, err: errors.New("server is down")})
	press(t, &m, "u")
	m.handlePaste("http://127.0.0.1:1/other.xml")
	if press(t, &m, "enter") == nil || m.err != nil {
		t.Fatalf("err = %v while another URL loads", m.err)
	}
	if press(t, &m, "ctrl+r") != nil {
		t.Fatal("Ctrl+R started a load while another URL loads")
	}
}
