package model

import (
	"errors"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/ui"
)

type commandsTestProvider struct {
	name  string
	lists []playlist.PlaylistInfo
}

func (p commandsTestProvider) Name() string { return p.name }

func (p commandsTestProvider) Playlists() ([]playlist.PlaylistInfo, error) {
	return append([]playlist.PlaylistInfo(nil), p.lists...), nil
}

func (p commandsTestProvider) Tracks(string) ([]playlist.Track, error) { return nil, nil }

// playlistManagerTestProvider keeps one saved playlist in saved.
type playlistManagerTestProvider struct {
	commandsTestProvider
	saveName string
	saved    []playlist.Track
}

func (p *playlistManagerTestProvider) SavePlaylist(name string, tracks []playlist.Track) error {
	p.saveName = name
	p.saved = append([]playlist.Track(nil), tracks...)
	return nil
}

func (p *playlistManagerTestProvider) UpdatePlaylist(name string, fn func([]playlist.Track) ([]playlist.Track, error)) error {
	tracks, err := fn(append([]playlist.Track(nil), p.saved...))
	if errors.Is(err, playlist.ErrPlaylistUnchanged) {
		return nil
	}
	if err != nil {
		return err
	}
	return p.SavePlaylist(name, tracks)
}

// Both add-to-playlist pickers offer only the lists that the provider accepts
// through provider.PlaylistTargetFilter. The local provider rejects its
// virtual Favorites and Recently Played lists that way. No list is hidden by
// its name, so a provider without a filter keeps a list named Recently Played.
func TestPlaylistPickersOfferOnlyAddTargets(t *testing.T) {
	lists := []playlist.PlaylistInfo{
		{ID: favorites.PlaylistName, Name: favorites.PlaylistName},
		{ID: history.PlaylistName, Name: history.PlaylistName},
		{ID: "mix", Name: "Mix"},
	}
	local := targetFilterTestProvider{
		commandsTestProvider: commandsTestProvider{name: "Local", lists: lists},
		writable:             map[string]bool{"mix": true},
	}
	ids := func(lists []playlist.PlaylistInfo) []string {
		var out []string
		for _, pl := range lists {
			out = append(out, pl.ID)
		}
		return out
	}

	t.Run("search picker", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			prov playlist.Provider
			want []string
		}{
			{name: "local", prov: local, want: []string{"mix"}},
			{name: "no filter", prov: commandsTestProvider{name: "Local", lists: lists}, want: ids(lists)},
		} {
			msg := fetchSearchOverlayPlaylistsCmd(t.Context(), tc.prov, 1)().(searchOverlayPlaylistsMsg)
			if got := ids(msg.playlists); !slices.Equal(got, tc.want) {
				t.Errorf("%s: targets = %v, want %v", tc.name, got, tc.want)
			}
		}
	})

	t.Run("track picker", func(t *testing.T) {
		m := Model{localProvider: local, playlist: playlist.New()}
		m.openPlaylistPicker([]playlist.Track{{Path: "/a.mp3"}}, "Track: A")
		if got := ids(m.plPicker.playlists); !slices.Equal(got, []string{"mix"}) {
			t.Fatalf("targets = %v, want [mix]", got)
		}
	})
}

func TestTracksLoadedMsgMarksOnlyExactLocalPlaylist(t *testing.T) {
	player := &playbackFakeEngine{}
	m := Model{
		player:        player,
		playlist:      playlist.New(),
		localProvider: commandsTestProvider{name: "Local"},
		provider:      commandsTestProvider{name: "Local"},
		vis:           ui.NewVisualizer(float64(player.SampleRate())),
	}
	m.requests.tracks = 1

	updated, _ := m.Update(tracksLoadedMsg{
		tracks:        []playlist.Track{{Path: "/a.mp3", Title: "A"}},
		playlistID:    "mix",
		providerName:  "Local",
		playlistExact: true,
		gen:           1,
	})
	m = updated.(Model)
	if m.loadedPlaylist != "mix" {
		t.Fatalf("loadedPlaylist = %q, want mix", m.loadedPlaylist)
	}

	updated, _ = m.Update(tracksLoadedMsg{
		tracks:        []playlist.Track{{Path: "https://example.com/stream", Title: "Stream", Stream: true}},
		playlistID:    "mix",
		providerName:  "Local",
		playlistExact: false,
		gen:           1,
	})
	m = updated.(Model)
	if m.loadedPlaylist != "" {
		t.Fatalf("loadedPlaylist = %q, want empty after expanded playlist load", m.loadedPlaylist)
	}
}

func TestPlaylistManagerTrackSortUsesLowercaseKey(t *testing.T) {
	player := &playbackFakeEngine{}
	tracks := []playlist.Track{
		{Path: "/b.mp3", Title: "B"},
		{Path: "/a.mp3", Title: "A"},
	}
	local := &playlistManagerTestProvider{commandsTestProvider: commandsTestProvider{name: "Local"}, saved: tracks}
	m := Model{
		player:        player,
		playlist:      playlist.New(),
		localProvider: local,
		provider:      local,
		providers: []provider.Entry{
			{Key: "spotify", Name: "Spotify", Provider: commandsTestProvider{name: "Spotify"}},
		},
		vis: ui.NewVisualizer(float64(player.SampleRate())),
		plManager: plManagerState{
			visible:     true,
			screen:      plMgrScreenTracks,
			selPlaylist: "mix",
			tracks:      slices.Clone(tracks),
		},
	}

	cmd := m.handlePlaylistManagerKey(tea.KeyPressMsg{Text: "s"})
	if cmd != nil {
		t.Fatal("s returned command; want playlist sort only")
	}
	if !m.plManager.visible {
		t.Fatal("playlist manager was closed; want it to stay open")
	}
	if local.saveName != "mix" {
		t.Fatalf("SavePlaylist name = %q, want mix", local.saveName)
	}
	if len(local.saved) != 2 || local.saved[0].Title != "A" || local.saved[1].Title != "B" {
		t.Fatalf("saved tracks = %+v, want sorted by title", local.saved)
	}
}

// TestURLOverlayLoadsRawStream pins the u overlay end to end: a stream address
// entered there must load as a track, the way the same address does as a
// command-line argument. The overlay used to hand its input to resolve.Remote,
// whose default arm assumes the URL was already classified as a feed, so a raw
// stream was parsed as XML and failed.
func TestURLOverlayLoadsRawStream(t *testing.T) {
	const raw = "https://example.com/live.mp3"

	m := Model{urlInput: urlInputState{active: true, input: raw}}

	cmd := m.handleURLInputKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("Enter on a non-empty URL returned no command")
	}

	loaded, ok := cmd().(feedsLoadedMsg)
	if !ok {
		msg := cmd()
		t.Fatalf("url overlay produced %T (%v), want feedsLoadedMsg", msg, msg)
	}
	if len(loaded.tracks) != 1 {
		t.Fatalf("loaded %d tracks, want 1", len(loaded.tracks))
	}
	if loaded.tracks[0].Path != raw {
		t.Fatalf("track path = %q, want %q", loaded.tracks[0].Path, raw)
	}
	if len(loaded.urls) != 1 || loaded.urls[0] != raw {
		t.Fatalf("urls = %#v, want [%q] so incremental loading still sees the source", loaded.urls, raw)
	}
	if !loaded.autoPlay {
		t.Fatal("autoPlay = false, want true")
	}
}

// targetFilterTestProvider accepts only the IDs in writable, like Spotify
// accepts only playlists the user owns or collaborates on.
type targetFilterTestProvider struct {
	commandsTestProvider
	writable map[string]bool
	err      error
}

func (p targetFilterTestProvider) Playlists() ([]playlist.PlaylistInfo, error) {
	return append([]playlist.PlaylistInfo(nil), p.lists...), p.err
}

func (p targetFilterTestProvider) CanAddToPlaylist(pl playlist.PlaylistInfo) bool {
	return p.writable[pl.ID]
}

func TestFetchSearchOverlayPlaylistsOffersOnlyWritableTargets(t *testing.T) {
	lists := []playlist.PlaylistInfo{
		{ID: "YOUR MUSIC", Name: "Your Music"},
		{ID: "mine", Name: "Mine"},
		{ID: "followed", Name: "Followed"},
		{ID: "spotify:album:1", Name: "Artist - Album"},
	}
	tests := []struct {
		name    string
		err     error
		lists   []playlist.PlaylistInfo
		want    []string
		wantErr bool
	}{
		{name: "complete list", lists: lists, want: []string{"mine"}},
		{name: "partial list", lists: lists, err: errors.New("saved albums"), want: []string{"mine"}},
		{name: "failed list", err: errors.New("offline"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prov := targetFilterTestProvider{
				commandsTestProvider: commandsTestProvider{name: "Spotify", lists: tt.lists},
				writable:             map[string]bool{"mine": true},
				err:                  tt.err,
			}
			msg := fetchSearchOverlayPlaylistsCmd(t.Context(), prov, 1)().(searchOverlayPlaylistsMsg)
			if (msg.err != nil) != tt.wantErr {
				t.Fatalf("err = %v, want error %v", msg.err, tt.wantErr)
			}
			var got []string
			for _, pl := range msg.playlists {
				got = append(got, pl.ID)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("targets = %v, want %v", got, tt.want)
			}
		})
	}
}
