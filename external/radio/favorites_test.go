package radio

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// savedStations returns the stations in the favorites file at path.
func savedStations(t *testing.T, path string) []CatalogStation {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return parseStations(data)
}

func TestFavoritesToggle(t *testing.T) {
	f := &Favorites{path: filepath.Join(t.TempDir(), favoritesFile)}
	station := CatalogStation{Name: "Test FM", URL: "https://test.example/stream"}
	for i, wantAdded := range []bool{true, false, true, false} {
		added, err := f.Toggle(station)
		if err != nil || added != wantAdded {
			t.Fatalf("toggle %d = %v, %v; want %v", i, added, err, wantAdded)
		}
		if f.Contains(station.URL) != wantAdded || f.Revision() != uint64(i+1) {
			t.Fatal("toggle did not update membership and revision")
		}
		if loaded := savedStations(t, f.path); !slices.Equal(loaded, f.Stations()) {
			t.Fatalf("disk and snapshot differ: %+v", loaded)
		}
	}
}

// Toggle reports which lookup failed when no config directory can be resolved,
// since the UI surfaces the raw error text.
func TestFavoritesToggleConfigDirError(t *testing.T) {
	for _, key := range []string{"CLIAMP_CONFIG_DIR", "XDG_CONFIG_HOME", "HOME", "USERPROFILE", "APPDATA"} {
		t.Setenv(key, "")
	}
	f := &Favorites{}
	_, err := f.Toggle(CatalogStation{Name: "Test FM", URL: "https://test.example/stream"})
	if err == nil || !strings.HasPrefix(err.Error(), "resolve radio favorites directory: ") {
		t.Fatalf("Toggle error = %v; want radio favorites directory context", err)
	}
	if f.path != "" || f.Revision() != 0 {
		t.Fatal("failed directory resolution changed the store")
	}
}

func TestFavoritesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "radio_favorites.toml")

	f := &Favorites{byURL: make(map[string]struct{}), path: path}

	stations := []CatalogStation{
		{StationUUID: "uuid-jazz", Name: "Jazz FM", URL: "https://jazz.example.com/stream", Country: "UK", CountryCode: "GB", State: "Région \"North\"", Bitrate: 320, Codec: "mp3", Homepage: "https://jazz.example.com"},
		{Name: "Rock Radio", URL: "https://rock.example.com/stream", Country: "US", Bitrate: 192, Tags: "rock,metal"},
	}
	for _, s := range stations {
		if added, err := f.Toggle(s); err != nil || !added {
			t.Fatalf("Toggle %s = %v, %v", s.Name, added, err)
		}
	}

	// Reload
	loaded := savedStations(t, path)
	if len(loaded) != 2 {
		t.Fatalf("expected 2 stations, got %d", len(loaded))
	}
	if !slices.Equal(loaded, stations) {
		t.Fatalf("unexpected loaded data: %+v", loaded)
	}
}

func TestFavoritesToggleSharedWithProvider(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	favorites := LoadFavorites()
	p := New(Options{Favorites: favorites, Country: CountryDeclined})
	station := CatalogStation{Name: "Jazz FM", URL: "https://jazz.example/stream"}
	p.AppendCatalog([]CatalogStation{station})

	// The Catalog adapter and playback share one store, keyed by URL.
	if added, _, err := p.ToggleFavorite("c:0"); err != nil || !added {
		t.Fatalf("catalog toggle = %v, %v", added, err)
	}
	station.Name = "Different directory label"
	if added, err := favorites.Toggle(station); err != nil || added {
		t.Fatalf("track toggle = %v, %v; want removal by URL", added, err)
	}
	if favorites.Count() != 0 || LoadFavorites().Count() != 0 {
		t.Fatal("removal did not reach the shared store and disk")
	}
	if added, err := favorites.Toggle(station); err != nil || !added {
		t.Fatalf("track toggle = %v, %v", added, err)
	}
	lists, err := p.Playlists()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, list := range lists {
		if list.ID == "f:"+station.URL {
			found = strings.Contains(list.Name, station.Name) && list.Favorite
		} else if list.Favorite {
			t.Fatalf("row %q is marked favorite", list.ID)
		}
	}
	if !found || !LoadFavorites().Contains(station.URL) {
		t.Fatal("playback favorite missing from provider list or reloaded store")
	}

	// Callers cannot mutate the live store through a returned slice.
	snapshot := favorites.Stations()
	snapshot[0].Name = "Corrupted"
	if favorites.Stations()[0].Name != station.Name {
		t.Fatal("Stations returned mutable store state")
	}
}

func TestFavoritesPersistenceFailurePreservesState(t *testing.T) {
	for _, remove := range []bool{false, true} {
		t.Run(fmt.Sprintf("remove=%v", remove), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), favoritesFile)
			f := &Favorites{path: path}
			station := CatalogStation{Name: "Jazz", URL: "https://jazz.example/stream"}
			if remove {
				if added, err := f.Toggle(station); err != nil || !added {
					t.Fatalf("toggle = %v, %v", added, err)
				}
			}
			// A directory cannot be read as a favorites file, even as root.
			f.path = t.TempDir()
			revision := f.Revision()
			if _, err := f.Toggle(station); err == nil {
				t.Fatal("expected persistence failure")
			}
			if f.Revision() != revision {
				t.Fatal("failed persistence advanced revision")
			}
			if f.Contains(station.URL) != remove || (f.Count() == 1) != remove {
				t.Fatal("failed persistence changed memory")
			}
		})
	}
}

func TestFavoritesConcurrentAccess(t *testing.T) {
	f := &Favorites{path: filepath.Join(t.TempDir(), favoritesFile)}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			station := CatalogStation{Name: fmt.Sprintf("Station %d", i), URL: fmt.Sprintf("https://radio.example/%d", i)}
			for range 4 {
				if _, err := f.Toggle(station); err != nil {
					t.Error(err)
				}
				f.Contains(station.URL)
				f.Stations()
				f.Count()
			}
		})
	}
	wg.Wait()
	if f.Count() != 0 {
		t.Fatalf("unbalanced toggles: %v", f.Stations())
	}
}

// Both stores start with the same empty snapshot. Each mutation must use the
// latest disk contents while preserving the intent of the local snapshot.
func TestFavoritesReloadBeforeToggle(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	a, b := LoadFavorites(), LoadFavorites()
	first := CatalogStation{Name: "First", URL: "https://radio.example/first"}
	second := CatalogStation{Name: "Second", URL: "https://radio.example/second"}
	if added, err := a.Toggle(first); err != nil || !added {
		t.Fatalf("first toggle = %v, %v", added, err)
	}
	if added, err := b.Toggle(second); err != nil || !added {
		t.Fatalf("second toggle = %v, %v", added, err)
	}
	if !slices.Equal(b.Stations(), []CatalogStation{first, second}) {
		t.Fatalf("second writer lost an earlier favorite: %+v", b.Stations())
	}
	// a has never seen second. Its add intent must not undo b's addition.
	if added, err := a.Toggle(second); err != nil || !added {
		t.Fatalf("stale store toggle = %v, %v; want favorite", added, err)
	}
	if !slices.Equal(a.Stations(), []CatalogStation{first, second}) || !a.Contains(second.URL) {
		t.Fatalf("snapshot was not rebuilt from disk: %+v", a.Stations())
	}
	if !slices.Equal(LoadFavorites().Stations(), a.Stations()) || a.Revision() != 2 {
		t.Fatal("successful mutation did not publish the latest snapshot")
	}
}

func TestFavoritesTogglePreservesSnapshotIntent(t *testing.T) {
	for _, remove := range []bool{false, true} {
		t.Run(fmt.Sprintf("remove=%v", remove), func(t *testing.T) {
			t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
			local := LoadFavorites()
			station := CatalogStation{Name: "Station", URL: "https://radio.example/station"}
			if remove {
				if added, err := local.Toggle(station); err != nil || !added {
					t.Fatalf("initial toggle = %v, %v", added, err)
				}
			}
			remote := LoadFavorites()
			remoteStation := station
			remoteStation.Name = "Updated station name"
			if added, err := remote.Toggle(remoteStation); err != nil || added == remove {
				t.Fatalf("remote toggle = %v, %v", added, err)
			}
			unrelated := CatalogStation{Name: "Unrelated", URL: "https://radio.example/unrelated"}
			if added, err := remote.Toggle(unrelated); err != nil || !added {
				t.Fatalf("unrelated toggle = %v, %v", added, err)
			}
			before, err := os.ReadFile(local.path)
			if err != nil {
				t.Fatal(err)
			}
			rev := local.Revision()
			added, err := local.Toggle(station)
			if err != nil || added == remove || local.Contains(station.URL) == remove {
				t.Fatalf("local toggle reversed the visible intent: %v, %v", added, err)
			}
			after, err := os.ReadFile(local.path)
			if err != nil || string(before) != string(after) {
				t.Fatalf("already-applied intent changed disk contents: %v", err)
			}
			if !local.Contains(unrelated.URL) || local.Revision() != rev+1 {
				t.Fatal("successful no-op did not refresh the local snapshot")
			}
			if !slices.Equal(local.Stations(), LoadFavorites().Stations()) {
				t.Fatal("local snapshot disagrees with persisted state")
			}
		})
	}
}

func TestFavoritesLockFailurePreservesState(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	f := LoadFavorites()
	station := CatalogStation{Name: "Station", URL: "https://radio.example/stream"}
	if _, err := f.Toggle(station); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f.path + ".lock"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.path+".lock", 0o700); err != nil {
		t.Fatal(err)
	}
	revision := f.Revision()
	if _, err := f.Toggle(station); err == nil {
		t.Fatal("expected lock failure")
	}
	after, err := os.ReadFile(f.path)
	if err != nil || string(before) != string(after) {
		t.Fatalf("failed toggle changed disk: %v", err)
	}
	if !f.Contains(station.URL) || f.Revision() != revision {
		t.Fatal("failed toggle changed the snapshot")
	}
}

// Separate processes have independent mutexes and snapshots. Exercise the
// advisory file lock with concurrent writers, not just goroutines sharing f.
func TestFavoritesConcurrentProcesses(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fileutil.LockFile assumes a single writer on Windows")
	}
	if child := os.Getenv("CLIAMP_TEST_RADIO_FAVORITES_CHILD"); child != "" {
		// TestMain clears normal config overrides. Pass the isolated path
		// explicitly rather than falling back to the real user directory.
		path := os.Getenv("CLIAMP_TEST_RADIO_FAVORITES_PATH")
		if path == "" {
			t.Fatal("missing isolated favorites path")
		}
		f := &Favorites{path: path}
		for i := range 4 {
			station := CatalogStation{
				Name: fmt.Sprintf("Station %s/%d", child, i),
				URL:  fmt.Sprintf("https://radio.example/%s/%d", child, i),
			}
			if added, err := f.Toggle(station); err != nil || !added {
				t.Fatalf("child toggle = %v, %v", added, err)
			}
		}
		return
	}
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFavoritesConcurrentProcesses$")
			cmd.Env = append(os.Environ(),
				fmt.Sprintf("CLIAMP_TEST_RADIO_FAVORITES_CHILD=%d", i),
				"CLIAMP_TEST_RADIO_FAVORITES_PATH="+filepath.Join(os.Getenv("CLIAMP_CONFIG_DIR"), favoritesFile),
			)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("child %d: %v\n%s", i, err, out)
			}
		})
	}
	wg.Wait()
	f := LoadFavorites()
	for i := range 4 {
		for j := range 4 {
			if !f.Contains(fmt.Sprintf("https://radio.example/%d/%d", i, j)) {
				t.Errorf("lost favorite from child %d, station %d", i, j)
			}
		}
	}
}

// ToggleFavorite must not hold the provider lock while the favorites store
// writes. The store takes a file lock and fsyncs, and IPC, Wasm and list
// fetches read the provider through that lock.
func TestToggleFavoriteReleasesProviderLockDuringWrite(t *testing.T) {
	station := CatalogStation{Name: "Jazz FM", URL: "https://jazz.example/stream"}
	for _, tc := range []struct {
		name      string
		id        string
		wantAdded bool
	}{
		{name: "catalog row", id: "c:0", wantAdded: true},
		{name: "search row", id: "s:0", wantAdded: true},
		{name: "favorite row", id: "f:" + station.URL, wantAdded: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
			favorites := LoadFavorites()
			p := New(Options{Favorites: favorites, Country: CountryDeclined})
			p.AppendCatalog([]CatalogStation{station})
			p.SetSearchResults([]CatalogStation{station})
			if !tc.wantAdded {
				if _, err := favorites.Toggle(station); err != nil {
					t.Fatalf("seed favorite: %v", err)
				}
			}

			// Hold the store lock, as a slow locked write does.
			favorites.mu.Lock()
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(favorites.mu.Unlock) }
			t.Cleanup(release)

			done := make(chan error, 1)
			go func() {
				added, name, err := p.ToggleFavorite(tc.id)
				if err == nil && (added != tc.wantAdded || name != station.Name) {
					err = fmt.Errorf("ToggleFavorite = (%v, %q), want (%v, %q)", added, name, tc.wantAdded, station.Name)
				}
				done <- err
			}()
			// Give the toggle time to reach the store lock.
			time.Sleep(50 * time.Millisecond)

			read := make(chan struct{})
			go func() {
				p.IsSearching()
				close(read)
			}()
			select {
			case <-read:
			case <-time.After(2 * time.Second):
				release()
				<-done
				t.Fatal("the provider lock was held while the favorites store wrote")
			}

			release()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if got := favorites.Contains(station.URL); got != tc.wantAdded {
				t.Errorf("Contains = %v, want %v", got, tc.wantAdded)
			}
		})
	}
}

func TestFavoritesUpdateMovesAStationToItsNewURL(t *testing.T) {
	path := filepath.Join(t.TempDir(), favoritesFile)
	f := &Favorites{byURL: make(map[string]struct{}), path: path}
	old := CatalogStation{Name: "Power FM", URL: "https://old.example/live", Homepage: "https://power.example/"}
	if added, err := f.Toggle(old); err != nil || !added {
		t.Fatalf("Toggle = %v, %v", added, err)
	}

	next := old
	next.StationUUID = "uuid-1"
	next.URL = "https://new.example/live"
	next.Codec = "AAC"

	updated, err := f.Update(old.URL, next)
	if err != nil || !updated {
		t.Fatalf("Update = %v, %v", updated, err)
	}
	if f.Contains(old.URL) || !f.Contains(next.URL) {
		t.Fatal("Update did not replace the saved URL")
	}
	if got := f.Stations(); len(got) != 1 || got[0] != next {
		t.Fatalf("Stations = %+v, want %+v", got, next)
	}
	if loaded := savedStations(t, path); len(loaded) != 1 || loaded[0] != next {
		t.Fatalf("disk = %+v", loaded)
	}

	if updated, err := f.Update(next.URL, next); err != nil || updated {
		t.Fatalf("second Update = %v, %v; want false, nil", updated, err)
	}
	if updated, err := f.Update("https://missing.example/live", next); err != nil || updated {
		t.Fatalf("missing Update = %v, %v; want false, nil", updated, err)
	}
}

// The undo of removals brings the stations back in their places with all their
// details.
func TestRestoreFavorite(t *testing.T) {
	p := newTestProvider(t)
	stations := []CatalogStation{
		{Name: "One", URL: "https://radio.example/1", StationUUID: "uuid-1", Country: "Norway", Bitrate: 128},
		{Name: "Two", URL: "https://radio.example/2", StationUUID: "uuid-2", Tags: "jazz"},
		{Name: "Three", URL: "https://radio.example/3"},
	}
	for _, s := range stations {
		if _, err := p.favorites.Toggle(s); err != nil {
			t.Fatal(err)
		}
	}
	// The catalog knows the same station with other details.
	p.AppendCatalog([]CatalogStation{{Name: "Two again", URL: stations[1].URL}})
	var undo []func() error
	for _, id := range []string{"c:" + stations[1].URL, "f:" + stations[0].URL} {
		undo = append(undo, p.RestoreFavorite(id))
		if added, _, err := p.ToggleFavorite(id); err != nil || added {
			t.Fatalf("ToggleFavorite(%q) = %v, %v, want a removal", id, added, err)
		}
	}
	for _, id := range []string{"f:" + stations[0].URL, "c:" + stations[1].URL, "c:unknown", "l:0"} {
		if p.RestoreFavorite(id) != nil {
			t.Errorf("%q is no favorite but has a restore function", id)
		}
	}
	for range 2 { // The second round finds the favorites and changes nothing.
		for _, restore := range slices.Backward(undo) {
			if err := restore(); err != nil {
				t.Fatal(err)
			}
		}
		if got := p.favorites.Stations(); !slices.Equal(got, stations) {
			t.Fatalf("favorites after the undo = %+v, want %+v", got, stations)
		}
		if got := LoadFavorites().Stations(); !slices.Equal(got, stations) {
			t.Fatalf("file after the undo = %+v, want %+v", got, stations)
		}
	}
}

// A write must not drop the lines that the parser cannot read. The other
// stations and places still show.
func TestWriteRefusesDamagedFile(t *testing.T) {
	const (
		stations = "[[station]]\nname = \"Jazz\"\nurl = \"https://jazz.example/live\"\n\n[station]\nname = \"Rock\"\nurl = \"https://rock.example/live\"\n"
		places   = "[[country]]\ncode = \"NO\"\nname = \"\"\"Norway\"\n\n[[country]]\ncode = \"DE\"\n"
	)
	news := CatalogStation{Name: "News", URL: "https://news.example/live"}
	tests := []struct {
		name, file, content, want string
		write                     func(f *Favorites, p *Pins) error
		shown                     func(f *Favorites, p *Pins) int
	}{
		{"favorite", favoritesFile, stations, "cannot edit radio_favorites.toml: line 5",
			func(f *Favorites, _ *Pins) error { _, err := f.Toggle(news); return err },
			func(f *Favorites, _ *Pins) int { return f.Count() }},
		{"new address of a favorite", favoritesFile, stations, "cannot edit radio_favorites.toml: line 5",
			func(f *Favorites, _ *Pins) error {
				_, err := f.Update("https://jazz.example/live", CatalogStation{Name: "Jazz", URL: "https://jazz.example/new"})
				return err
			},
			func(f *Favorites, _ *Pins) int { return f.Count() }},
		{"pin", pinsFile, places, "cannot edit radio_countries.toml: line 3",
			func(_ *Favorites, p *Pins) error { _, err := p.Toggle(Place{Code: "SE", Name: "Sweden"}); return err },
			func(_ *Favorites, p *Pins) int { return len(p.Places()) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("CLIAMP_CONFIG_DIR", dir)
			path := filepath.Join(dir, tt.file)
			writeFile(t, path, tt.content)
			f, p := LoadFavorites(), LoadPins()
			if err := tt.write(f, p); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != tt.content {
				t.Errorf("file = %q, %v, want no change", data, err)
			}
			if n := tt.shown(f, p); n != 1 {
				t.Errorf("%d entries show, want 1", n)
			}
		})
	}
}

// A station that a user added by hand can have no name. The next write must
// keep it.
func TestFavoriteWithoutAName(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	path := filepath.Join(dir, favoritesFile)
	const url = "https://jazz.example/live"
	writeFile(t, path, "[[station]]\nurl = \""+url+"\"\n")
	f := LoadFavorites()
	if _, err := f.Toggle(CatalogStation{Name: "News", URL: "https://news.example/live"}); err != nil {
		t.Fatal(err)
	}
	if got := savedStations(t, path); len(got) != 2 || got[0].URL != url || got[0].Name != url {
		t.Errorf("stations = %+v, want the station without a name first, with its URL as the name", got)
	}
}
