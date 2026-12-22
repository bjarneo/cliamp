package radio

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/internal/tomlutil"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

var _ provider.StationFavoriteStore = (*Favorites)(nil)

const favoritesFile = "radio_favorites.toml"

// Favorites manages a persistent set of favorite radio stations.
type Favorites struct {
	mu       sync.RWMutex
	revision uint64
	stations []CatalogStation
	byURL    map[string]struct{}
	path     string
}

// LoadFavorites reads favorites from ~/.config/cliamp/radio_favorites.toml.
func LoadFavorites() *Favorites {
	f := &Favorites{byURL: make(map[string]struct{})}
	dir, err := appdir.Dir()
	if err != nil {
		return f
	}
	f.path = filepath.Join(dir, favoritesFile)
	data, err := os.ReadFile(f.path)
	if err != nil {
		return f
	}
	f.stations = parseStations(data)
	for _, s := range f.stations {
		f.byURL[s.URL] = struct{}{}
	}
	return f
}

// Stations returns all favorite stations.
func (f *Favorites) Stations() []CatalogStation {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return slices.Clone(f.stations)
}

// Contains returns true if the station URL is in favorites.
func (f *Favorites) Contains(url string) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	_, ok := f.byURL[url]
	return ok
}

// IsStationTrack reports whether track carries directory station identity.
func (*Favorites) IsStationTrack(track playlist.Track) bool {
	_, ok := StationFromTrack(track)
	return ok
}

// ContainsTrack reports whether track's station is currently favorited.
func (f *Favorites) ContainsTrack(track playlist.Track) bool {
	station, ok := StationFromTrack(track)
	if !ok {
		return false
	}
	return f.Contains(station.URL)
}

// ToggleTrack toggles the favorite status of track's station.
func (f *Favorites) ToggleTrack(track playlist.Track) (added bool, name string, err error) {
	station, ok := StationFromTrack(track)
	if !ok {
		return false, "", errors.New("not a directory radio station")
	}
	added, err = f.Toggle(station)
	return added, station.Name, err
}

// Count returns the number of saved stations.
func (f *Favorites) Count() int {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return len(f.stations)
}

// Revision changes when a successful toggle publishes a new local snapshot.
func (f *Favorites) Revision() uint64 {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.revision
}

// Toggle applies the opposite of this instance's displayed membership to the
// latest file contents. An intent already applied by another instance is a
// successful no-op on disk, not a second toggle. The result is the new favorite
// state. Failed persistence leaves the local snapshot unchanged.
func (f *Favorites) Toggle(s CatalogStation) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, wasFavorite := f.byURL[s.URL]
	if err := f.setFavoriteLocked(s, !wasFavorite, math.MaxInt); err != nil {
		return false, err
	}
	return !wasFavorite, nil
}

// restoreFunc returns a function that undoes the removal of the favorite with
// url. Call it before the removal. The function puts the station back in its
// place. It is nil when no favorite has url.
func (f *Favorites) restoreFunc(url string) func() error {
	f.mu.RLock()
	defer f.mu.RUnlock()
	at := slices.IndexFunc(f.stations, func(s CatalogStation) bool { return s.URL == url })
	if at < 0 {
		return nil
	}
	s := f.stations[at]
	return func() error {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.setFavoriteLocked(s, true, at)
	}
}

// setFavoriteLocked adds s to the latest file contents or removes it, and
// publishes the result. A new station goes to index at, or to the end of a
// shorter list. The caller holds f.mu.
func (f *Favorites) setFavoriteLocked(s CatalogStation, favorite bool, at int) error {
	if f.path == "" {
		dir, err := appdir.Dir()
		if err != nil {
			return fmt.Errorf("resolve radio favorites directory: %w", err)
		}
		f.path = filepath.Join(dir, favoritesFile)
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return fmt.Errorf("create radio favorites directory: %w", err)
	}
	unlock, err := fileutil.LockFile(f.path + ".lock")
	if err != nil {
		return fmt.Errorf("lock radio favorites: %w", err)
	}
	defer func() { _ = unlock() }()

	data, err := readForEdit(f.path, "station", "url")
	if err != nil {
		return fmt.Errorf("load radio favorites: %w", err)
	}
	stations := parseStations(data)
	same := func(station CatalogStation) bool { return station.URL == s.URL }
	if slices.ContainsFunc(stations, same) != favorite {
		if favorite {
			stations = slices.Insert(stations, min(at, len(stations)), s)
		} else {
			stations = slices.DeleteFunc(stations, same)
		}
		if err := f.save(stations); err != nil {
			return fmt.Errorf("save radio favorites: %w", err)
		}
	}
	f.setStations(stations)
	return nil
}

// Update replaces the stored station with s. It matches the old entry by its
// previous URL or by the directory UUID, so a station whose URL changed keeps
// its place in the list. It reports false when the station is not a favorite.
func (f *Favorites) Update(oldURL string, s CatalogStation) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.path == "" || s.URL == "" {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return false, fmt.Errorf("create radio favorites directory: %w", err)
	}
	unlock, err := fileutil.LockFile(f.path + ".lock")
	if err != nil {
		return false, fmt.Errorf("lock radio favorites: %w", err)
	}
	defer func() { _ = unlock() }()

	data, err := readForEdit(f.path, "station", "url")
	if err != nil {
		return false, fmt.Errorf("load radio favorites: %w", err)
	}
	stations := parseStations(data)
	idx := -1
	for i, station := range stations {
		if station.URL == oldURL || (s.StationUUID != "" && station.StationUUID == s.StationUUID) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false, nil
	}
	if stations[idx] == s {
		return false, nil
	}
	stations[idx] = s
	if err := f.save(stations); err != nil {
		return false, fmt.Errorf("save radio favorites: %w", err)
	}
	f.setStations(stations)
	return true, nil
}

// setStations publishes a new snapshot and rebuilds the URL index.
func (f *Favorites) setStations(stations []CatalogStation) {
	f.stations = stations
	f.byURL = make(map[string]struct{}, len(stations))
	for _, station := range stations {
		f.byURL[station.URL] = struct{}{}
	}
	f.revision++
}

func (f *Favorites) save(stations []CatalogStation) error {
	// Build the full content in memory (writes to a Builder can't fail), then
	// hand it to WriteFileAtomic so a partial or failed write can never
	// truncate or corrupt the existing favorites file.
	var b strings.Builder
	for i, s := range stations {
		if i > 0 {
			fmt.Fprintln(&b)
		}
		fmt.Fprintln(&b, "[[station]]")
		fmt.Fprintf(&b, "name = %q\n", s.Name)
		fmt.Fprintf(&b, "url = %q\n", s.URL)
		if s.StationUUID != "" {
			fmt.Fprintf(&b, "stationuuid = %q\n", s.StationUUID)
		}
		if s.Country != "" {
			fmt.Fprintf(&b, "country = %q\n", s.Country)
		}
		if s.CountryCode != "" {
			fmt.Fprintf(&b, "countrycode = %q\n", s.CountryCode)
		}
		if s.State != "" {
			fmt.Fprintf(&b, "state = %q\n", s.State)
		}
		if s.Bitrate > 0 {
			fmt.Fprintf(&b, "bitrate = %d\n", s.Bitrate)
		}
		if s.Codec != "" {
			fmt.Fprintf(&b, "codec = %q\n", s.Codec)
		}
		if s.Tags != "" {
			fmt.Fprintf(&b, "tags = %q\n", s.Tags)
		}
		if s.Homepage != "" {
			fmt.Fprintf(&b, "homepage = %q\n", s.Homepage)
		}
	}

	return fileutil.WriteFileAtomic(f.path, []byte(b.String()), 0o644)
}

// readForEdit reads a file for a caller that writes its sections back. It fails
// when the file holds a line that the write would lose. Each section needs the
// key required. It returns nil when the file does not exist.
func readForEdit(path, section, required string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := tomlutil.CheckEntries(data, section, required); err != nil {
		return nil, fmt.Errorf("cannot edit %s: %w", filepath.Base(path), err)
	}
	return data, nil
}

// parseStations returns the stations of the favorites file. A station without a
// name shows its URL.
func parseStations(data []byte) []CatalogStation {
	var stations []CatalogStation
	tomlutil.ParseSections(data, "station", func(f map[string]string) {
		s := CatalogStation{
			StationUUID: f["stationuuid"],
			Name:        f["name"],
			URL:         f["url"],
			Country:     f["country"],
			CountryCode: f["countrycode"],
			State:       f["state"],
			Codec:       f["codec"],
			Tags:        f["tags"],
			Homepage:    f["homepage"],
		}
		if n, err := strconv.Atoi(f["bitrate"]); err == nil {
			s.Bitrate = n
		}
		s.Name = cmp.Or(s.Name, s.URL)
		if s.URL != "" {
			stations = append(stations, s)
		}
	})
	return stations
}
