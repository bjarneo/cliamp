package model

import (
	"slices"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/external/radio"
	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// f removes the row of a favorite station, so another f removes the next row.
// Ctrl+Z brings the stations back in their places.
func TestUndoRemovedStation(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	favs := radio.LoadFavorites()
	for _, name := range []string{"one", "two", "three"} {
		if _, err := favs.Toggle(radio.CatalogStation{Name: name, URL: "https://radio.example/" + name}); err != nil {
			t.Fatal(err)
		}
	}
	prov := radio.New(radio.Options{Favorites: favs, Country: radio.CountryDeclined})
	m, _, _ := queueOpModel(t, false, "", 1)
	m.provider, m.focus = prov, focusProvider
	m.providers = []provider.Entry{{Key: "radio", Name: "Radio", Provider: prov}}
	m.refreshProviderListsAfterMutation()
	stations := func() []string {
		var names []string
		for _, s := range favs.Stations() {
			names = append(names, s.Name)
		}
		return names
	}
	check := func(step, status, row string, want ...string) {
		t.Helper()
		if got := stations(); !slices.Equal(got, want) {
			t.Fatalf("%s: favorites = %q, want %q", step, got, want)
		}
		if m.status.text != status {
			t.Errorf("%s: status = %q, want %q", step, m.status.text, status)
		}
		if id := m.provPane.lists[m.provPane.cursor].ID; row != "" && id != "f:https://radio.example/"+row {
			t.Errorf("%s: the cursor is on %q, want %q", step, id, row)
		}
	}
	m.provPane.cursor = slices.IndexFunc(m.provPane.lists, func(l playlist.PlaylistInfo) bool { return strings.HasSuffix(l.ID, "/two") })

	press(t, &m, "f")
	check("first f", "Ctrl+Z to undo. Removed: two", "three", "one", "three")
	press(t, &m, "f")
	check("second f", "Ctrl+Z to undo. Removed: three", "", "one")
	press(t, &m, "ctrl+z")
	check("first undo", "Restored: three", "three", "one", "three")

	// Ctrl+Z undoes a newer edit of the queue first.
	tracks := m.playlist.Len()
	m.focus, m.plCursor = focusPlaylist, tracks-1
	press(t, &m, "x")
	if m.playlist.Len() != tracks-1 {
		t.Fatalf("the queue holds %d tracks after x, want %d", m.playlist.Len(), tracks-1)
	}
	press(t, &m, "ctrl+z")
	check("undo of the queue edit", "Restored previous playlist state", "three", "one", "three")
	if m.playlist.Len() != tracks {
		t.Fatalf("the queue holds %d tracks after the undo, want %d", m.playlist.Len(), tracks)
	}
	press(t, &m, "ctrl+z")
	check("last undo", "Restored: two", "two", "one", "two", "three")
	press(t, &m, "ctrl+z")
	check("nothing left", "Nothing to undo", "two", "one", "two", "three")
}

// In the Favorites list of the manager, f removes the row too.
func TestManagerUndoesRemovedFavorites(t *testing.T) {
	m, _ := managerTracksModel(t, favorites.PlaylistName)
	want := plMgrTitles(m)
	names := strings.Fields(want)
	run(m, press(t, m, "f"))
	run(m, press(t, m, "f"))
	if got := plMgrTitles(m); got != names[2] {
		t.Fatalf("rows = %q, want %q", got, names[2])
	}
	for i, key := range []string{"ctrl+z", "u"} {
		if status := m.status.text; i == 0 && !strings.HasPrefix(status, undoKeyHint+" Unfavorited: ") {
			t.Errorf("status = %q, want the undo key", status)
		}
		run(m, press(t, m, key))
		if got, rows := plMgrTitles(m), strings.Join(names[1-i:], " "); got != rows {
			t.Fatalf("rows after %s = %q, want %q", key, got, rows)
		}
		if status := m.status.text; !strings.HasPrefix(status, "Restored: ") {
			t.Errorf("status after %s = %q, want the track", key, status)
		}
	}
	for _, track := range m.plManager.tracks {
		if !m.playlistTrackFavorited(track) {
			t.Errorf("%s has no marker after the undo", track.Path)
		}
	}
	press(t, m, "u")
	if m.status.text != "Nothing to undo" {
		t.Errorf("status = %q, want nothing to undo", m.status.text)
	}
}

// The removal of a favorite keeps the undo of the edit before it, also when
// that playlist gets another name.
func TestManagerKeepsTheUndoBeforeAFavorite(t *testing.T) {
	m, _ := managerTracksModel(t, "Mix")
	want := plMgrTitles(m)
	run(m, press(t, m, "x"))
	m.plMgrEnterTrackList(favorites.PlaylistName)
	run(m, m.reloadLocalTracks())
	run(m, press(t, m, "f"))
	m.plManager.renameOldName, m.plManager.renameName = "Mix", "Roll"
	if !m.plMgrCommitRename() {
		t.Fatalf("rename: %s", m.plManager.inputErr)
	}
	run(m, press(t, m, "ctrl+z"))
	if m.favStore.Count() != 3 {
		t.Fatalf("%d favorites after the first undo, want 3", m.favStore.Count())
	}
	run(m, press(t, m, "ctrl+z"))
	m.plMgrEnterTrackList("Roll")
	run(m, m.reloadLocalTracks())
	if got := plMgrTitles(m); got != want {
		t.Fatalf("rows after the second undo = %q, want %q (%s)", got, want, m.status.text)
	}
}
