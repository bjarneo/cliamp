package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// fakeTrackFavoriter is a provider.TrackFavoriter that owns tracks whose
// path starts with prefix.
type fakeTrackFavoriter struct {
	commandsTestProvider
	prefix string
	err    error

	mu    sync.Mutex
	calls []string
}

func (p *fakeTrackFavoriter) CanFavoriteTrack(track playlist.Track) bool {
	return strings.HasPrefix(track.Path, p.prefix)
}

func (p *fakeTrackFavoriter) SetTrackFavorite(_ context.Context, track playlist.Track, favorite bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	state := "remove"
	if favorite {
		state = "add"
	}
	p.calls = append(p.calls, state+" "+track.Path)
	return p.err
}

func (p *fakeTrackFavoriter) recorded() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.calls...)
}

// runCmd runs cmd and every command it batches, and returns the messages.
func runCmd(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range batch {
			out = append(out, runCmd(c)...)
		}
		return out
	}
	if msg == nil {
		return nil
	}
	return []tea.Msg{msg}
}

// favoriteKeyTestModel returns a model with a favorites store in a temp
// directory and one local track in the playlist, the playlist manager, the
// provider browser, and the search results.
func favoriteKeyTestModel(t *testing.T) (Model, *favorites.Store) {
	t.Helper()
	local := &dirSourceTestProvider{commandsTestProvider: commandsTestProvider{name: "Local"}}
	m := keybindingTestModel()
	m.localProvider, m.favStore = local, local.useFavorites(t)
	m.focus = focusPlaylist
	m.playlist.Add(playlist.Track{Path: "/playlist.mp3", Title: "Playlist"})
	return m, m.favStore
}

func TestFavoriteKeyDispatchByContext(t *testing.T) {
	for _, tc := range []struct {
		name     string
		setup    func(*Model)
		key      string
		wantPath string // the track that f favorites; empty when the key does nothing
		wantHelp string
	}{
		{
			name:     "playback playlist",
			setup:    func(*Model) {},
			key:      "f",
			wantPath: "/playlist.mp3",
			wantHelp: "Favorite track",
		},
		{
			name:  "n is unbound",
			setup: func(*Model) {},
			key:   "n",
		},
		{
			name: "playlist manager tracks",
			setup: func(m *Model) {
				m.plManager = plManagerState{visible: true, screen: plMgrScreenTracks, selPlaylist: "music"}
				m.plMgrLoadTracks([]playlist.Track{{Path: "/manager.mp3", Title: "Manager"}})
			},
			key:      "f",
			wantPath: "/manager.mp3",
			wantHelp: "Favorite track",
		},
		{
			name: "browser track list",
			setup: func(m *Model) {
				m.navBrowser = navBrowserState{
					prov: commandsTestProvider{name: "Navidrome"}, visible: true,
					mode: navBrowseModeByAlbum, screen: navBrowseScreenTracks,
					tracks: []playlist.Track{{Path: "/first.mp3", Title: "First"}, {Path: "/browser.mp3", Title: "Browser"}},
					cursor: 1,
				}
			},
			key:      "f",
			wantPath: "/browser.mp3",
			wantHelp: "Favorite track",
		},
		{
			name: "filtered browser track list",
			setup: func(m *Model) {
				m.navBrowser = navBrowserState{
					prov: commandsTestProvider{name: "Navidrome"}, visible: true,
					mode: navBrowseModeByAlbum, screen: navBrowseScreenTracks,
					tracks: []playlist.Track{{Path: "/first.mp3", Title: "First"}, {Path: "/match.mp3", Title: "Match"}},
					search: "match",
				}
				m.navUpdateSearch()
			},
			key:      "f",
			wantPath: "/match.mp3",
			wantHelp: "Favorite track",
		},
		{
			name: "search results track",
			setup: func(m *Model) {
				m.searchOverlay = searchOverlayState{
					prov: commandsTestProvider{name: "Spotify"}, visible: true, screen: searchOverlayResults,
					results: []playlist.Track{albumResult("Album"), {Path: "spotify:track:1", Title: "Song"}}, cursor: 1,
				}
			},
			key:      "f",
			wantPath: "spotify:track:1",
			wantHelp: "Favorite track",
		},
		{
			name: "network search results",
			setup: func(m *Model) {
				m.netSearch = netSearchState{
					active: true, screen: netSearchResults,
					results: []playlist.Track{{Path: "https://youtube.com/watch?v=1", Title: "Video"}},
				}
			},
			key:      "f",
			wantPath: "https://youtube.com/watch?v=1",
			wantHelp: "Favorite track",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, store := favoriteKeyTestModel(t)
			tc.setup(&m)
			if tc.wantHelp != "" {
				found := false
				for _, entry := range m.buildKeymapEntries() {
					found = found || (entry.key == "f" && entry.action == tc.wantHelp)
				}
				if !found {
					t.Fatalf("keymap has no f entry %q", tc.wantHelp)
				}
			}

			m.handleKey(tea.KeyPressMsg{Text: tc.key})
			if tc.wantPath == "" {
				if store.Count() != 0 {
					t.Fatalf("%s favorited a track", tc.key)
				}
				return
			}
			if store.Count() != 1 || !store.IsFavorited(tc.wantPath) {
				t.Fatalf("favorites count = %d, want only %s", store.Count(), tc.wantPath)
			}
			if _, ok := m.favSet[tc.wantPath]; !ok {
				t.Fatal("favSet was not refreshed")
			}
			if m.status.kind == feedbackError {
				t.Fatalf("unexpected error: %s", m.status.text)
			}

			m.handleKey(tea.KeyPressMsg{Text: tc.key})
			if store.Count() != 0 {
				t.Fatalf("second f did not remove %s", tc.wantPath)
			}
		})
	}
}

// On a show or an album, f keeps the provider favorite, such as a podcast
// subscription, and does not touch the ♥ favorites.
func TestFavoriteKeyKeepsProviderFavorites(t *testing.T) {
	for _, tc := range []struct {
		view   string
		wantID string
	}{
		{view: "pane", wantID: "s:target"},
		{view: "category", wantID: "target"},
		{view: "results", wantID: "target"},
	} {
		t.Run(tc.view, func(t *testing.T) {
			m, p := favoriteAlbumTestModel(tc.view)
			local := &dirSourceTestProvider{commandsTestProvider: commandsTestProvider{name: "Local"}}
			m.localProvider, m.favStore = local, local.useFavorites(t)
			m.handleKey(tea.KeyPressMsg{Text: "f"})
			if len(p.toggled) != 1 || p.toggled[0] != tc.wantID {
				t.Fatalf("provider favorites = %v, want %s", p.toggled, tc.wantID)
			}
			if m.favStore.Count() != 0 {
				t.Fatal("f changed track favorites")
			}
		})
	}
}

func TestTrackFavoriteSyncRouting(t *testing.T) {
	for _, tc := range []struct {
		name        string
		path        string
		active      bool // the favoriter is the active provider
		err         error
		wantCalls   []string
		wantWarning string
	}{
		{
			name:      "active provider owns the track",
			path:      "fake:track:1",
			active:    true,
			wantCalls: []string{"add fake:track:1", "remove fake:track:1"},
		},
		{
			name:      "inactive provider owns the track",
			path:      "fake:track:2",
			wantCalls: []string{"add fake:track:2", "remove fake:track:2"},
		},
		{
			name: "no provider owns the track",
			path: "/local.mp3",
		},
		{
			name:        "provider call fails",
			path:        "fake:track:3",
			err:         errors.New("offline"),
			wantCalls:   []string{"add fake:track:3", "remove fake:track:3"},
			wantWarning: "Fake did not save the favorite: offline",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, store := favoriteKeyTestModel(t)
			fake := &fakeTrackFavoriter{commandsTestProvider: commandsTestProvider{name: "Fake"}, prefix: "fake:", err: tc.err}
			m.providers = append(m.providers, provider.Entry{Key: "fake", Name: "Fake", Provider: fake})
			if tc.active {
				m.provider = fake
			}
			track := playlist.Track{Path: tc.path, Title: "Song"}
			logPath := filepath.Join(t.TempDir(), "cliamp.log")
			closeLog, err := applog.Init(logPath, applog.LevelWarn)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = closeLog() })

			for _, want := range []bool{true, false} {
				cmd, err := m.toggleTrackFavorite(track)
				if err != nil {
					t.Fatal(err)
				}
				// The local store changes before the provider call runs.
				if got := store.IsFavorited(tc.path); got != want {
					t.Fatalf("local favorite = %v, want %v", got, want)
				}
				for _, msg := range runCmd(cmd) {
					if synced, ok := msg.(trackFavoriteSyncedMsg); ok {
						updated, _ := m.Update(synced)
						m = updated.(Model)
					}
				}
				if got := store.IsFavorited(tc.path); got != want {
					t.Fatal("a provider failure changed the local favorite")
				}
			}
			if got := fake.recorded(); strings.Join(got, ",") != strings.Join(tc.wantCalls, ",") {
				t.Fatalf("provider calls = %v, want %v", got, tc.wantCalls)
			}
			log, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantWarning == "" {
				if m.status.kind == feedbackWarning || len(log) > 0 {
					t.Fatalf("unexpected warning: %s, log %q", m.status.text, log)
				}
				return
			}
			if m.status.kind != feedbackWarning || m.status.text != tc.wantWarning {
				t.Fatalf("status = %v %q, want warning %q", m.status.kind, m.status.text, tc.wantWarning)
			}
			// Headless mode has no status line.
			if !strings.Contains(string(log), "favorite failed for") || !strings.Contains(string(log), tc.err.Error()) {
				t.Fatalf("log = %q, want the failed favorite", log)
			}
		})
	}
}

// slowSaver saves a favorite or a rating after release closes, as a provider
// does that still loads a long list.
type slowSaver struct {
	commandsTestProvider
	started, release chan struct{}
	saved            bool
}

func newSlowSaver(name string) *slowSaver {
	return &slowSaver{commandsTestProvider: commandsTestProvider{name: name}, started: make(chan struct{}), release: make(chan struct{})}
}

func (p *slowSaver) CanFavoriteTrack(track playlist.Track) bool {
	return strings.HasPrefix(track.Path, p.name+":")
}

func (p *slowSaver) CanRateTrack(track playlist.Track) bool { return p.CanFavoriteTrack(track) }

func (p *slowSaver) SetTrackFavorite(ctx context.Context, _ playlist.Track, _ bool) error {
	close(p.started)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.release:
		p.saved = true
		return nil
	}
}

func (p *slowSaver) SetTrackRating(ctx context.Context, track playlist.Track, _ int) error {
	return p.SetTrackFavorite(ctx, track, true)
}

// slowPluginSaver is a slowSaver of a plugin.
type slowPluginSaver struct{ *slowSaver }

func (p slowPluginSaver) WithContext(context.Context) any { return p }

// A list of a plugin can hold up its next call for minutes. The plugin host
// limits each call of a plugin, so the Model limits only the other providers.
func TestSaveWaitsForTheListOfAPlugin(t *testing.T) {
	for name, save := range map[string]func(m *Model, track playlist.Track) tea.Cmd{
		"favorite": func(m *Model, track playlist.Track) tea.Cmd { return m.syncTrackFavoriteCmd(track, true) },
		"rating":   func(m *Model, track playlist.Track) tea.Cmd { return m.rateTrack(track, 4, nil) },
	} {
		models := func() (m Model, native, plugin *slowSaver) {
			native, plugin = newSlowSaver("native"), newSlowSaver("plugin")
			return Model{playlist: playlist.New(), providers: []provider.Entry{
				{Key: "native", Name: "Native", Provider: native},
				{Key: "plugin", Name: "Plugin", Provider: slowPluginSaver{plugin}},
			}}, native, plugin
		}
		t.Run(name+" after a long list", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, native, plugin := models()
				time.AfterFunc(5*time.Minute, func() { close(plugin.release) })
				runCmd(save(&m, playlist.Track{Path: "plugin:1"}))
				if !plugin.saved {
					t.Error("the plugin did not save the change")
				}
				time.AfterFunc(5*time.Minute, func() { close(native.release) })
				runCmd(save(&m, playlist.Track{Path: "native:1"}))
				if native.saved {
					t.Error("the call of a native provider has no limit")
				}
			})
		})
		t.Run(name+" of another provider", func(t *testing.T) {
			m, native, plugin := models()
			defer close(plugin.release)
			defer close(native.release)
			go runCmd(save(&m, playlist.Track{Path: "plugin:1"}))
			waitClosed(t, plugin.started, "the plugin got no call")
			go runCmd(save(&m, playlist.Track{Path: "native:1"}))
			waitClosed(t, native.started, "the change waits for the plugin")
		})
	}
}

// A second toggle made before the first provider call runs wins, so the
// provider ends with the local state.
func TestTrackFavoriteSyncKeepsLastState(t *testing.T) {
	m, store := favoriteKeyTestModel(t)
	fake := &fakeTrackFavoriter{commandsTestProvider: commandsTestProvider{name: "Fake"}, prefix: "fake:"}
	m.providers = append(m.providers, provider.Entry{Key: "fake", Name: "Fake", Provider: fake})
	track := playlist.Track{Path: "fake:track:1", Title: "Song"}

	first, err := m.toggleTrackFavorite(track)
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.toggleTrackFavorite(track)
	if err != nil {
		t.Fatal(err)
	}
	runCmd(second)
	runCmd(first)
	if store.IsFavorited(track.Path) {
		t.Fatal("track should not be a favorite after two toggles")
	}
	if got := fake.recorded(); len(got) != 1 || got[0] != "remove fake:track:1" {
		t.Fatalf("provider calls = %v, want only the last state", got)
	}
}

// Toggling a local favorite reports through the status line, on and off.
func TestTrackFavoriteToggleReports(t *testing.T) {
	m, _ := favoriteKeyTestModel(t)
	track := playlist.Track{Path: "/playlist.mp3", Title: "Song"}

	if _, err := m.toggleTrackFavorite(track); err != nil {
		t.Fatal(err)
	}
	if m.status.text != "Favorited: Song" {
		t.Errorf("status = %q, want the favorite named", m.status.text)
	}
	if _, err := m.toggleTrackFavorite(track); err != nil {
		t.Fatal(err)
	}
	if m.status.text != "Unfavorited: Song" {
		t.Errorf("status = %q, want the unfavorite named", m.status.text)
	}
}

// fixedTracksProvider returns the same tracks for every playlist.
type fixedTracksProvider struct {
	commandsTestProvider
	tracks []playlist.Track
}

func (p fixedTracksProvider) Tracks(string) ([]playlist.Track, error) { return p.tracks, nil }

// The favorite field of an IPC track reports the ♥ favorite state, so
// cliamp status --json matches the playlist rows.
func TestIPCTrackReportsFavorite(t *testing.T) {
	m, _ := favoriteKeyTestModel(t)
	legacy := playlist.Track{Path: "/legacy.mp3", Title: "Legacy", Bookmark: true}
	m.playlist.Add(legacy)
	m.favSet = map[string]struct{}{"/playlist.mp3": {}}
	m.playlist.SetIndex(0)

	if current := m.ipcState().Queue.Current; current == nil || !current.Favorite {
		t.Fatalf("current track = %+v, want favorite true", current)
	}
	queue := ipcResult[ipc.QueuePage](t, runIPC(t, &m, "queue.list", ipc.Params{})).Items
	if !queue[0].Favorite || queue[1].Favorite {
		t.Fatalf("queue favorites = %v, %v; want true, false", queue[0].Favorite, queue[1].Favorite)
	}
	if ipcTrackToPlaylist(ipc.Track{Path: "/x.mp3", Favorite: true}).Bookmark {
		t.Fatal("a favorite from IPC must not set the legacy bookmark flag")
	}

	// A command that runs later uses the favorites captured when it was made.
	prov := fixedTracksProvider{commandsTestProvider{name: "Fixed"}, []playlist.Track{{Path: "/playlist.mp3"}, legacy}}
	m.providers = append(m.providers, provider.Entry{Key: "fixed", Name: "Fixed", Provider: prov})
	msg := ipcCall(t, "provider.tracks", ipc.Params{Provider: "fixed", Playlist: "any"})
	updated, cmd := m.Update(msg)
	m = updated.(Model)
	m.favSet = nil
	for _, result := range runCmd(cmd) {
		updated, _ = m.Update(result)
		m = updated.(Model)
	}
	job, _ := msg.Call.Jobs.Get(msg.Call.JobID)
	tracks := ipcResult[ipc.Page[ipc.Track]](t, ipcOutcome{method: "provider.tracks", job: job}).Items
	if len(tracks) != 2 || !tracks[0].Favorite || tracks[1].Favorite {
		t.Fatalf("provider tracks = %+v", tracks)
	}
}

// track.favorite adds a track to the ♥ favorites or removes it. Without
// enabled it toggles.
func TestIPCTrackFavorite(t *testing.T) {
	song := &ipc.Track{Path: "/song.mp3", Title: "Song"}
	for _, tc := range []struct {
		name     string
		engine   playbackFakeEngine
		track    *ipc.Track
		enabled  []*bool
		want     []bool
		noStore  bool
		noTrack  bool
		wantCode string
	}{
		{name: "toggles", track: song, enabled: []*bool{nil, nil}, want: []bool{true, false}},
		{name: "enabled is idempotent", track: song, enabled: []*bool{ptr(true), ptr(true), ptr(false), ptr(false)}, want: []bool{true, true, false, false}},
		{name: "the track that plays by default", engine: playbackFakeEngine{playing: true}, enabled: []*bool{nil, nil}, want: []bool{true, false}},
		{name: "the paused track by default", engine: playbackFakeEngine{playing: true, paused: true}, enabled: []*bool{nil, nil}, want: []bool{true, false}},
		{name: "a stopped player", enabled: []*bool{nil}, wantCode: ipc.CodeConflict},
		{name: "no current track", engine: playbackFakeEngine{playing: true}, enabled: []*bool{nil}, noTrack: true, wantCode: ipc.CodeConflict},
		{name: "no favorites store", track: song, enabled: []*bool{nil}, noStore: true, wantCode: ipc.CodeFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, store := favoriteKeyTestModel(t)
			m.player = &tc.engine
			if tc.noStore {
				m.favStore = nil
			}
			if tc.noTrack {
				m.playlist.Replace(nil)
			}
			path := "/playlist.mp3"
			if tc.track != nil {
				path = tc.track.Path
			}
			for i, enabled := range tc.enabled {
				outcome := runIPC(t, &m, "track.favorite", ipc.Params{Track: tc.track, Enabled: enabled})
				if tc.wantCode != "" {
					if outcome.code() != tc.wantCode {
						t.Fatalf("code = %q (%s), want %s", outcome.code(), outcome.message(), tc.wantCode)
					}
					if store.Count() != 0 {
						t.Fatal("a failed call changed the favorites")
					}
					return
				}
				result := ipcResult[ipc.FavoriteResult](t, outcome)
				if result.Favorite != tc.want[i] || store.IsFavorited(path) != tc.want[i] {
					t.Fatalf("call %d: favorite = %v, store = %v, want %v", i, result.Favorite, store.IsFavorited(path), tc.want[i])
				}
				if _, ok := m.favSet[path]; ok != tc.want[i] {
					t.Fatal("favSet does not match the store")
				}
				if result.State == nil {
					t.Fatal("the result has no state")
				}
			}
		})
	}
}

// Another cliamp process can change favorites.toml while this one runs, so the ♥
// that this one shows can be old. f gives the track the opposite of that ♥, so
// it does not reverse the same change of the other process. enabled gives the
// track the state that it names.
func TestFavoriteKeepsTheChangeOfAnotherProcess(t *testing.T) {
	song := playlist.Track{Path: "/playlist.mp3", Title: "Song"}
	enabled := map[string]*bool{"on": ptr(true), "off": ptr(false)}
	for _, tc := range []struct {
		shown    bool // the ♥ of this process. The file has the opposite.
		action   string
		want     bool
		wantSync string // the call that the service of the track gets
	}{
		{shown: false, action: "f", want: true, wantSync: "add"},
		{shown: true, action: "f", want: false, wantSync: "remove"},
		{shown: false, action: "toggle", want: true, wantSync: "add"},
		{shown: true, action: "toggle", want: false, wantSync: "remove"},
		{shown: false, action: "on", want: true},
		{shown: true, action: "on", want: true, wantSync: "add"},
		{shown: false, action: "off", want: false, wantSync: "remove"},
		{shown: true, action: "off", want: false},
	} {
		t.Run(fmt.Sprintf("%s with the heart %v", tc.action, tc.shown), func(t *testing.T) {
			m, store := favoriteKeyTestModel(t)
			fake := &fakeTrackFavoriter{commandsTestProvider: commandsTestProvider{name: "Fake"}, prefix: song.Path}
			m.providers = append(m.providers, provider.Entry{Key: "fake", Name: "Fake", Provider: fake})
			if tc.shown {
				if _, err := store.Toggle(song); err != nil {
					t.Fatal(err)
				}
			}
			m.refreshFavSet()
			other := favorites.NewAt(store.Path())
			if on, err := other.Toggle(song); err != nil || on == tc.shown {
				t.Fatalf("Toggle of the other process = %v, %v", on, err)
			}

			if tc.action == "f" {
				runCmd(m.handleKey(tea.KeyPressMsg{Text: "f"}))
			} else {
				outcome := handleIPC(t, &m, "track.favorite", ipc.Params{Track: &ipc.Track{Path: song.Path, Title: song.Title}, Enabled: enabled[tc.action]})
				if got := ipcResult[ipc.FavoriteResult](t, outcome).Favorite; got != tc.want {
					t.Errorf("the call reports favorite %v, want %v", got, tc.want)
				}
			}
			if got := other.IsFavorited(song.Path); got != tc.want {
				t.Errorf("the file holds the favorite: %v, want %v (status %q)", got, tc.want, m.status.text)
			}
			if _, got := m.favSet[song.Path]; got != tc.want {
				t.Errorf("the row shows the heart: %v, want %v", got, tc.want)
			}
			if got := strings.TrimSuffix(strings.Join(fake.recorded(), ","), " "+song.Path); got != tc.wantSync {
				t.Errorf("the service got %q, want %q", got, tc.wantSync)
			}
		})
	}
}

// countingListsProvider counts the calls to Playlists, the rows of the
// provider pane.
type countingListsProvider struct {
	commandsTestProvider
	mu    sync.Mutex
	lists int
}

func (p *countingListsProvider) Playlists() ([]playlist.PlaylistInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lists++
	return nil, nil
}

func (p *countingListsProvider) listCalls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lists
}

// A history record or a favorite toggle writes a local store. Only the Local
// pane lists these stores, so only an active Local pane reloads its rows. A
// remote pane gets no provider call.
func TestLocalStoreWritesRefreshOnlyTheLocalPane(t *testing.T) {
	track := playlist.Track{Path: "/music/a.mp3", Title: "A"}
	for _, write := range []struct {
		name string
		run  func(m *Model) tea.Cmd
	}{
		{name: "history record", run: func(m *Model) tea.Cmd { return m.recordListenedTrack(track) }},
		{name: "favorite toggle", run: func(m *Model) tea.Cmd {
			cmd, err := m.toggleTrackFavorite(track)
			if err != nil {
				t.Fatal(err)
			}
			return cmd
		}},
	} {
		for _, active := range []string{providerKeyLocal, "navidrome"} {
			t.Run(write.name+"/"+active, func(t *testing.T) {
				t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
				localProv := &countingListsProvider{commandsTestProvider: commandsTestProvider{name: "Local"}}
				remote := &countingListsProvider{commandsTestProvider: commandsTestProvider{name: "Navidrome"}}
				m := Model{
					player:       &playbackFakeEngine{},
					playlist:     playlist.New(),
					favStore:     favorites.New(),
					historyStore: history.New(),
					providers: []provider.Entry{
						{Key: providerKeyLocal, Name: "Local", Provider: localProv},
						{Key: "navidrome", Name: "Navidrome", Provider: remote},
					},
				}
				m.provider, m.provPillIdx = localProv, 0
				if active != providerKeyLocal {
					m.provider, m.provPillIdx = remote, 1
				}

				runCmds(write.run(&m))
				if got, want := localProv.listCalls(), map[bool]int{true: 1, false: 0}[active == providerKeyLocal]; got != want {
					t.Fatalf("Local pane loads = %d, want %d", got, want)
				}
				if got := remote.listCalls(); got != 0 {
					t.Fatalf("remote Playlists calls = %d, want 0 after a local write", got)
				}
			})
		}
	}
}

// runCmds runs cmd and every command of a batch that it returns.
func runCmds(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	if batch, ok := cmd().(tea.BatchMsg); ok {
		for _, c := range batch {
			runCmds(c)
		}
	}
}
