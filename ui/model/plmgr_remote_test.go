package model

import (
	"slices"
	"testing"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
)

func plMgrNames(m *Model) []string {
	var names []string
	for _, info := range m.plManager.playlists {
		names = append(names, info.Name)
	}
	return names
}

// An open playlist manager follows the playlists that an IPC client creates,
// renames and deletes. The cursor stays on its playlist, so the next key acts
// on the playlist that the user sees.
func TestManagerFollowsRemotePlaylistEdits(t *testing.T) {
	for _, tc := range []struct {
		name, method string
		params       ipc.Params
		want         []string
		cursor       string // the playlist under the cursor after the edit
		confirm      bool   // the question about the playlist stays
	}{
		{name: "create before", method: "playlist.create", params: ipc.Params{Name: "Blues"}, want: []string{"Blues", "Mix", "Rock"}, cursor: "Mix", confirm: true},
		{name: "create after", method: "playlist.create", params: ipc.Params{Name: "Soul"}, want: []string{"Mix", "Rock", "Soul"}, cursor: "Mix", confirm: true},
		{name: "rename the selected one", method: "playlist.rename", params: ipc.Params{Playlist: "Mix", Name: "Zen"}, want: []string{"Rock", "Zen"}, cursor: "Zen", confirm: true},
		{name: "rename another one", method: "playlist.rename", params: ipc.Params{Playlist: "Rock", Name: "Blues"}, want: []string{"Blues", "Mix"}, cursor: "Mix", confirm: true},
		{name: "delete the selected one", method: "playlist.delete", params: ipc.Params{Playlist: "Mix"}, want: []string{"Rock"}, cursor: "Rock"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, prov := managerTracksModel(t, "Mix")
			if err := prov.SavePlaylist("Rock", []playlist.Track{{Path: "/rock.mp3", Title: "Rock"}}); err != nil {
				t.Fatal(err)
			}
			press(t, m, "esc")
			press(t, m, "x")
			if !m.plManager.confirmDel || m.plManager.playlists[m.plManager.cursor].Name != "Mix" {
				t.Fatalf("no question about Mix: cursor %d of %q", m.plManager.cursor, plMgrNames(m))
			}
			tc.params.Provider = "local"
			runIPC(t, m, tc.method, tc.params).mustOK(t)
			names := slices.DeleteFunc(plMgrNames(m), func(name string) bool { return plMgrVirtualPlaylistName(name) != "" })
			if !slices.Equal(names, tc.want) {
				t.Errorf("playlists = %q, want %q", names, tc.want)
			}
			if got := m.plManager.playlists[m.plManager.cursor].Name; got != tc.cursor {
				t.Errorf("the cursor is on %q, want %q", got, tc.cursor)
			}
			if m.plManager.confirmDel != tc.confirm {
				t.Errorf("question open = %v, want %v", m.plManager.confirmDel, tc.confirm)
			}
		})
	}
}

// The tracks screen follows a remote rename, so a later edit does not write to
// the old name.
func TestManagerTracksFollowARemoteRename(t *testing.T) {
	m, prov := managerTracksModel(t, "Mix")
	runIPC(t, m, "playlist.rename", ipc.Params{Provider: "local", Playlist: "Mix", Name: "New"}).mustOK(t)
	run(m, press(t, m, "x"))
	if m.status.kind == feedbackError {
		t.Fatalf("edit after the rename: %s", m.status.text)
	}
	tracks, err := prov.Provider.Tracks("New")
	if err != nil || len(tracks) != 2 {
		t.Fatalf("New holds %d tracks, %v, want 2", len(tracks), err)
	}
	if names := plMgrNames(m); slices.Contains(names, "Mix") {
		t.Fatalf("playlists = %q, want no Mix", names)
	}
}

// An IPC edit of the queue also saves the playlist that the queue mirrors. An
// open manager then shows the new rows, so Enter does not bring a removed track
// back.
func TestManagerFollowsRemoteQueueEdits(t *testing.T) {
	for _, tc := range []struct {
		method string
		params ipc.Params
		want   string
		sorted bool // the rows keep the order of the sort key
	}{
		{method: "queue.remove", params: ipc.Params{Index: new(1)}, want: "A C", sorted: true},
		{method: "queue.move", params: ipc.Params{From: new(0), To: new(2)}, want: "B C A"},
		{method: "queue.reverse", want: "C B A"},
	} {
		t.Run(tc.method, func(t *testing.T) {
			m, _ := managerTracksModel(t, "Mix")
			m.SetLoadedPlaylist("Mix")
			m.plManager.sortMode = 1
			run(m, sendMsg(m, ipcCall(t, tc.method, tc.params)))
			if got := plMgrTitles(m); got != tc.want {
				t.Errorf("rows = %q, want %q", got, tc.want)
			}
			if got := m.plManager.sortMode != 0; got != tc.sorted {
				t.Errorf("the header names a sort key = %v, want %v", got, tc.sorted)
			}
			count := len(m.playlist.Tracks())
			for _, info := range m.plManager.playlists {
				if info.Name == "Mix" && info.TrackCount != count {
					t.Errorf("the list counts %d tracks, want %d", info.TrackCount, count)
				}
			}
			press(t, m, "enter")
			if got := m.playlist.Len(); got != count {
				t.Errorf("Enter plays %d tracks, want %d", got, count)
			}
		})
	}
}
