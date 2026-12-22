package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bjarneo/cliamp/external/local"
	"github.com/bjarneo/cliamp/external/radio"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// refusingProvider has every library capability, and each call fails with err.
type refusingProvider struct {
	commandsTestProvider
	err error
}

func (p refusingProvider) Playlists() ([]playlist.PlaylistInfo, error) { return nil, p.err }
func (p refusingProvider) Tracks(string) ([]playlist.Track, error)     { return nil, p.err }
func (p refusingProvider) SearchTracks(context.Context, string, int) ([]playlist.Track, error) {
	return nil, p.err
}
func (refusingProvider) CanRelate(playlist.Track) bool { return true }
func (p refusingProvider) RelatedTracks(context.Context, playlist.Track, int) ([]playlist.Track, error) {
	return nil, p.err
}
func (p refusingProvider) Artists() ([]provider.ArtistInfo, error)           { return nil, p.err }
func (p refusingProvider) ArtistAlbums(string) ([]provider.AlbumInfo, error) { return nil, p.err }
func (p refusingProvider) AlbumList(string, int, int) ([]provider.AlbumInfo, error) {
	return nil, p.err
}
func (refusingProvider) AlbumSortTypes() []provider.SortType                      { return nil }
func (refusingProvider) DefaultAlbumSort() string                                 { return "" }
func (p refusingProvider) AlbumTracks(string) ([]playlist.Track, error)           { return nil, p.err }
func (p refusingProvider) LoadCatalogPage(int, int) (int, error)                  { return 0, p.err }
func (p refusingProvider) ToggleFavorite(string) (bool, string, error)            { return false, "", p.err }
func (p refusingProvider) CreatePlaylist(context.Context, string) (string, error) { return "", p.err }
func (p refusingProvider) RenamePlaylist(string, string) error                    { return p.err }
func (p refusingProvider) DeletePlaylist(string) error                            { return p.err }
func (p refusingProvider) RemoveTrack(string, int) error                          { return p.err }
func (p refusingProvider) SavePlaylist(string, []playlist.Track) error            { return p.err }
func (p refusingProvider) AddTracksToPlaylist(context.Context, string, []playlist.Track) (int, int, error) {
	return 0, 0, p.err
}

// Clients branch on the error code, so each kind of wrong call has the code
// that docs/remote-control.md gives it, and only an external failure is
// failed. A refused call changes nothing.
func TestIPCErrorCodes(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	lp := local.New(nil, history.New())
	one := playlist.Track{Path: "/music/one.mp3", Title: "One"}
	for _, name := range []string{"Mix", "Rock"} {
		if err := lp.AddTrack(name, one); err != nil {
			t.Fatal(err)
		}
	}
	music, empty := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(music, "two.mp3"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := lp.CreateDirPlaylist("Folder", []string{music}); err != nil {
		t.Fatal(err)
	}
	stations := radio.New(radio.Options{Country: radio.CountryDeclined})
	pl := playlist.New()
	pl.Add(one, playlist.Track{Path: "/music/two.mp3", Title: "Two"})
	pl.Queue(1)
	m := New(&playbackFakeEngine{}, pl, []provider.Entry{
		{Key: "local", Name: "Local", Provider: lp},
		{Key: "radio", Name: "Radio", Provider: stations},
		// plain can only list its playlists.
		{Key: "plain", Name: "Plain", Provider: commandsTestProvider{name: "Plain"}},
		{Key: "offline", Name: "Offline", Provider: refusingProvider{commandsTestProvider{name: "Offline"}, errors.New("connection refused")}},
		// server knows none of the IDs that a call names.
		{Key: "server", Name: "Server", Provider: refusingProvider{commandsTestProvider{name: "Server"}, fmt.Errorf("ID 9 %w", playlist.ErrNotFound)}},
	}, "", lp, nil, history.New(), nil, nil, nil)
	m.SetDownloadsDirectory(empty)

	const (
		notFound, badParams = ipc.CodeNotFound, ipc.CodeInvalidParams
		unsupported         = ipc.CodeUnsupported
		conflict, failed    = ipc.CodeConflict, ipc.CodeFailed
	)
	tracks := []ipc.Track{{Path: "/music/new.mp3"}}
	seed := &ipc.Track{Path: "server:1"}
	stale := pl.Revision() + 1
	tests := []struct {
		method string
		params ipc.Params
		want   string
		data   string
	}{
		{"queue.play", ipc.Params{Index: ptr(2)}, badParams, `{"index":2,"length":2}`},
		{"queue.remove", ipc.Params{Index: ptr(2)}, badParams, `{"index":2,"length":2}`},
		{"queue.remove", ipc.Params{Index: ptr(0), IfRevision: &stale}, conflict, fmt.Sprintf(`{"revision":%d}`, pl.Revision())},
		{"queue.move", ipc.Params{From: ptr(0), To: ptr(2)}, badParams, `{"index":2,"length":2}`},
		{"queue.add", ipc.Params{Paths: []string{"one.mp3"}}, badParams, ""},
		{"queue.add", ipc.Params{Paths: []string{empty}}, failed, `{"added":0}`},
		{"queue.load", ipc.Params{Playlist: "Nope"}, notFound, ""},
		{"queue.load", ipc.Params{Playlist: "Mix/One"}, notFound, ""},
		{"queue.load", ipc.Params{Playlist: "Mix", Index: ptr(1)}, badParams, `{"index":1,"length":1}`},
		{"queue.load", ipc.Params{Provider: "radio", Playlist: "l:9"}, notFound, ""},
		{"queue.load", ipc.Params{Provider: "plain", Album: "9"}, unsupported, ""},
		{"queue.load", ipc.Params{Provider: "server", Album: "9"}, notFound, ""},
		{"queue.load", ipc.Params{Provider: "offline", Playlist: "9"}, failed, ""},
		{"playnext.add", ipc.Params{Index: ptr(2)}, badParams, `{"index":2,"length":2}`},
		{"playnext.remove", ipc.Params{Index: ptr(1)}, badParams, `{"index":1,"length":1}`},
		{"playnext.move", ipc.Params{From: ptr(0), To: ptr(1)}, badParams, `{"index":1,"length":1}`},

		{"player.seek", ipc.Params{Delta: ptr(5.0)}, conflict, ""},
		{"track.rate", ipc.Params{Rating: ptr(3), Track: seed}, unsupported, ""},
		// The queue has a current track, but the player is stopped.
		{"track.favorite", ipc.Params{}, conflict, ""},
		{"track.rate", ipc.Params{Rating: ptr(3)}, conflict, ""},
		{"track.save", ipc.Params{}, conflict, ""},
		{"lyrics.get", ipc.Params{}, conflict, ""},
		{"eq.set", ipc.Params{Preset: "Nope"}, notFound, ""},
		{"theme.set", ipc.Params{Name: "Nope"}, notFound, ""},
		{"visualizer.set", ipc.Params{Name: "Nope"}, notFound, ""},

		{"provider.playlists", ipc.Params{Provider: "offline"}, failed, ""},
		{"provider.tracks", ipc.Params{Provider: "local", Playlist: "Nope"}, notFound, ""},
		{"provider.tracks", ipc.Params{Provider: "radio", Playlist: "l:9"}, notFound, ""},
		{"provider.tracks", ipc.Params{Provider: "radio", Playlist: "f:https://radio.example/gone"}, notFound, ""},
		{"provider.tracks", ipc.Params{Provider: "radio", Playlist: "nope"}, notFound, ""},
		{"provider.tracks", ipc.Params{Provider: "radio", Playlist: "p:nope"}, notFound, ""},
		{"provider.tracks", ipc.Params{Provider: "radio", Playlist: radio.New(radio.Options{}).LocationConsentID()}, unsupported, ""},
		{"provider.tracks", ipc.Params{Provider: "server", Playlist: "9"}, notFound, ""},
		{"provider.tracks", ipc.Params{Provider: "offline", Playlist: "9"}, failed, ""},
		{"provider.search", ipc.Params{Provider: "plain", Query: "one"}, unsupported, ""},
		{"provider.search", ipc.Params{Provider: "offline", Query: "one"}, failed, ""},
		{"provider.related", ipc.Params{Provider: "plain", Track: seed}, unsupported, ""},
		{"provider.related", ipc.Params{Provider: "offline", Track: seed}, failed, ""},
		{"provider.artists", ipc.Params{Provider: "plain"}, unsupported, ""},
		{"provider.artists", ipc.Params{Provider: "offline"}, failed, ""},
		{"provider.artist_albums", ipc.Params{Provider: "plain", Artist: "9"}, unsupported, ""},
		{"provider.artist_albums", ipc.Params{Provider: "server", Artist: "9"}, notFound, ""},
		{"provider.artist_albums", ipc.Params{Provider: "offline", Artist: "9"}, failed, ""},
		{"provider.albums", ipc.Params{Provider: "plain"}, unsupported, ""},
		{"provider.albums", ipc.Params{Provider: "offline"}, failed, ""},
		{"provider.album_tracks", ipc.Params{Provider: "plain", Album: "9"}, unsupported, ""},
		{"provider.album_tracks", ipc.Params{Provider: "server", Album: "9"}, notFound, ""},
		{"provider.album_tracks", ipc.Params{Provider: "offline", Album: "9"}, failed, ""},
		{"provider.catalog", ipc.Params{Provider: "plain"}, unsupported, ""},
		{"provider.catalog", ipc.Params{Provider: "offline"}, failed, ""},
		{"provider.favorite", ipc.Params{Provider: "plain", Playlist: "9"}, unsupported, ""},
		{"provider.favorite", ipc.Params{Provider: "radio", Playlist: "l:0"}, unsupported, ""},
		{"provider.favorite", ipc.Params{Provider: "radio", Playlist: "f:https://radio.example/gone"}, notFound, ""},
		{"provider.favorite", ipc.Params{Provider: "server", Playlist: "9"}, notFound, ""},
		{"provider.favorite", ipc.Params{Provider: "offline", Playlist: "9"}, failed, ""},

		{"playlist.create", ipc.Params{Name: "Mix"}, conflict, ""},
		{"playlist.create", ipc.Params{Name: "Mix/One"}, badParams, ""},
		{"playlist.create", ipc.Params{Name: ".."}, badParams, ""},
		{"playlist.create", ipc.Params{Name: "Favorites"}, unsupported, ""},
		{"playlist.create", ipc.Params{Provider: "plain", Name: "New"}, unsupported, ""},
		{"playlist.create", ipc.Params{Provider: "offline", Name: "New"}, failed, ""},
		{"playlist.rename", ipc.Params{Playlist: "Nope", Name: "New"}, notFound, ""},
		{"playlist.rename", ipc.Params{Playlist: "Mix/One", Name: "New"}, notFound, ""},
		{"playlist.rename", ipc.Params{Playlist: "Mix", Name: "Rock"}, conflict, ""},
		{"playlist.rename", ipc.Params{Playlist: "Mix", Name: "Mix/One"}, badParams, ""},
		{"playlist.rename", ipc.Params{Playlist: "Recently Played", Name: "New"}, unsupported, ""},
		{"playlist.rename", ipc.Params{Provider: "plain", Playlist: "9", Name: "New"}, unsupported, ""},
		{"playlist.rename", ipc.Params{Provider: "offline", Playlist: "9", Name: "New"}, failed, ""},
		{"playlist.delete", ipc.Params{Playlist: "Nope"}, notFound, ""},
		{"playlist.delete", ipc.Params{Playlist: "Favorites"}, unsupported, ""},
		{"playlist.delete", ipc.Params{Provider: "plain", Playlist: "9"}, unsupported, ""},
		{"playlist.delete", ipc.Params{Provider: "offline", Playlist: "9"}, failed, ""},
		{"playlist.add", ipc.Params{Playlist: "Mix/One", Tracks: tracks}, badParams, ""},
		{"playlist.add", ipc.Params{Playlist: "Favorites", Tracks: tracks}, unsupported, ""},
		{"playlist.add", ipc.Params{Provider: "plain", Playlist: "9", Tracks: tracks}, unsupported, ""},
		{"playlist.add", ipc.Params{Provider: "server", Playlist: "9", Tracks: tracks}, notFound, ""},
		{"playlist.add", ipc.Params{Provider: "offline", Playlist: "9", Tracks: tracks}, failed, ""},
		{"playlist.remove", ipc.Params{Playlist: "Nope", Index: ptr(0)}, notFound, ""},
		{"playlist.remove", ipc.Params{Playlist: "Mix", Index: ptr(5)}, badParams, `{"index":5,"length":1}`},
		{"playlist.remove", ipc.Params{Playlist: "Folder", Index: ptr(0)}, conflict, ""},
		{"playlist.remove", ipc.Params{Playlist: "Favorites", Index: ptr(0)}, unsupported, ""},
		{"playlist.remove", ipc.Params{Provider: "plain", Playlist: "9", Index: ptr(0)}, unsupported, ""},
		{"playlist.remove", ipc.Params{Provider: "offline", Playlist: "9", Index: ptr(0)}, failed, ""},
		{"playlist.replace", ipc.Params{Playlist: "Mix/One", Tracks: tracks}, badParams, ""},
		{"playlist.replace", ipc.Params{Playlist: "Favorites", Tracks: tracks}, unsupported, ""},
		{"playlist.replace", ipc.Params{Provider: "plain", Playlist: "9", Tracks: tracks}, unsupported, ""},
		{"playlist.replace", ipc.Params{Provider: "offline", Playlist: "9", Tracks: tracks}, failed, ""},
	}
	before := pl.Tracks()
	for _, tt := range tests {
		name := fmt.Sprintf("%s %s %s%s%s to %s", tt.method, tt.params.Provider, tt.params.Playlist, tt.params.Album, tt.params.Name, tt.want)
		t.Run(name, func(t *testing.T) {
			outcome := runIPC(t, &m, tt.method, tt.params)
			if outcome.code() != tt.want {
				t.Fatalf("code = %q: %q, want %q", outcome.code(), outcome.message(), tt.want)
			}
			if got := string(outcome.job.Error.Data); got != tt.data {
				t.Errorf("data = %s, want %s", got, tt.data)
			}
		})
	}
	// A provider that does not exist is not_found for each method that
	// takes one.
	for _, method := range ipc.DefaultRegistry().Methods() {
		if !slices.ContainsFunc(method.Params, func(p ipc.Param) bool { return p.Name == "provider" }) {
			continue
		}
		t.Run(method.Name+" of an unknown provider", func(t *testing.T) {
			raw, err := json.Marshal(sampleParams(method))
			if err != nil {
				t.Fatal(err)
			}
			var params ipc.Params
			if err := json.Unmarshal(raw, &params); err != nil {
				t.Fatal(err)
			}
			params.Provider = "nope"
			if outcome := runIPC(t, &m, method.Name, params); outcome.code() != notFound {
				t.Fatalf("code = %q: %q, want %q", outcome.code(), outcome.message(), notFound)
			}
		})
	}
	// The sound server names the device, so the Model gets both errors here.
	for _, tt := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("device %q %w", "nope", player.ErrDeviceNotFound), notFound},
		{errors.New("no sound server"), failed},
	} {
		t.Run("device.set to "+tt.want, func(t *testing.T) {
			msg := ipcCall(t, "device.set", ipc.Params{Name: "nope"})
			m.handleIPCCall(msg)
			m.finishDeviceSwitch(deviceSwitchedMsg{name: "nope", err: tt.err})
			job, _ := msg.Call.Jobs.Get(msg.Call.JobID)
			if job.Error == nil || job.Error.Code != tt.want {
				t.Fatalf("error = %+v, want %s", job.Error, tt.want)
			}
		})
	}

	if after := pl.Tracks(); !slices.EqualFunc(before, after, func(a, b playlist.Track) bool { return a.Path == b.Path }) {
		t.Errorf("the queue changed to %v", after)
	}
	lists, err := lp.Playlists()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, list := range lists {
		names = append(names, fmt.Sprintf("%s %d", list.ID, list.TrackCount))
	}
	if want := []string{"Folder 1", "Mix 1", "Rock 1"}; !slices.Equal(names, want) {
		t.Errorf("saved playlists = %v, want %v", names, want)
	}
}
