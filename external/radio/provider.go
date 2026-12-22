// Package radio implements a playlist.Provider for internet radio stations.
// It includes a built-in cliamp radio stream, user-defined stations from
// ~/.config/cliamp/radios.toml, favorites from radio_favorites.toml, and
// lazy-loaded catalog stations from the Radio Browser API.
package radio

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/tomlutil"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// Compile-time interface checks.
var (
	_ provider.FavoriteToggler        = (*Provider)(nil)
	_ provider.FavoriteRestorer       = (*Provider)(nil)
	_ provider.CatalogLoader          = (*Provider)(nil)
	_ provider.CatalogSearcher        = (*Provider)(nil)
	_ provider.SectionedList          = (*Provider)(nil)
	_ provider.SectionTitler          = (*Provider)(nil)
	_ provider.GenreBrowser           = (*Provider)(nil)
	_ provider.GenreBrowseRouter      = (*Provider)(nil)
	_ provider.GenreFavoriteToggler   = (*Provider)(nil)
	_ provider.GenreLabeler           = (*Provider)(nil)
	_ provider.LocationConsenter      = (*Provider)(nil)
	_ provider.BrowseEntryProvider    = (*Provider)(nil)
	_ provider.StationRefresher       = (*Provider)(nil)
	_ provider.LocalPlaylistProjector = (*Provider)(nil)
	_ playlist.Refresher              = (*Provider)(nil)
)

const builtinName = "cliamp radio"

// BuiltinURL is the M3U listing the cliamp radio channels. It is the single
// source of truth for that station list: the provider serves it as the
// "cliamp radio" entry, and the default startup playlist resolves the same URL
// so both show the same channels, in the same order, under the same titles.
const BuiltinURL = "https://radio.cliamp.stream/streams.m3u"

// Section headings for each ID prefix, shown above the rows they cover in the
// radio pane. The browse shortcut shares the pinned-places heading so the two
// render as one block.
const (
	sectionCountries = "Countries"
	sectionGenres    = "Genres & Tags"
	sectionStations  = "Stations"
	sectionFavorites = "Favorites"
	sectionCatalog   = "Catalog"
	sectionSearch    = "Search Results"
)

// Options configures the provider at construction time.
type Options struct {
	// Favorites shares the local radio favorites store with the playback UI.
	// When nil, the provider loads its own store.
	Favorites *Favorites
	// Country records what the listener has already said about their location:
	// an ISO 3166-1 alpha-2 code to use, CountryDeclined to leave it alone, or
	// empty for "not asked yet". Nothing is detected until this is a code, so
	// a fresh install works out nobody's location on its own.
	Country string
	// SaveCountry persists the listener's answer so they are asked once rather
	// than every launch. A nil SaveCountry keeps the answer for this run only.
	SaveCountry func(code string) error
}

// CountryDeclined is the Country value recording that the listener said no to
// location detection.
const CountryDeclined = "none"

// Provider serves radio stations as single-track playlists.
// It combines local stations, pinned places, user favorites, and catalog
// stations from the Radio Browser API into a single unified list.
type Provider struct {
	mu               sync.Mutex
	stations         []station        // built-in + user-defined (radios.toml)
	favorites        *Favorites       // user favorites (radio_favorites.toml)
	pins             *Pins            // pinned countries and regions (radio_countries.toml)
	home             Place            // listener's own country; zero when unknown
	catalog          []CatalogStation // lazily loaded from Radio Browser API
	searchResults    []CatalogStation // non-nil when API search is active
	searchGeneration uint64           // invalidates pending searches when search state changes
	countries        []Country        // cached country index, nil until first browse
	states           []State          // cached regions of the country statesCode names
	statesCode       string           // country code that states belongs to
	tags             []Tag            // cached tag index, nil until first browse
	indexGeneration  uint64           // incremented when Refresh invalidates a country, region or tag fetch
	// locationSettled is false only until the listener answers the location
	// question. It gates whether to ask, not whether p.home may be used.
	locationSettled bool
	saveCountry     func(string) error

	// favoriteAliases maps a favorite's old URL to the station after a
	// directory refresh changed it. It keeps an already-rendered f:<old URL>
	// ID playable until the provider list is reloaded.
	favoriteAliases map[string]CatalogStation
	refreshMu       sync.Mutex // serializes directory refreshes of favorites
}

type station struct {
	name string
	url  string
}

// New creates a Provider with the built-in station plus any user-defined
// stations from ~/.config/cliamp/radios.toml, favorites, and pinned places.
func New(opts Options) *Provider {
	p := &Provider{
		stations: []station{
			{name: builtinName, url: BuiltinURL},
		},
		favoriteAliases: make(map[string]CatalogStation),
	}

	p.favorites = opts.Favorites
	if p.favorites == nil {
		p.favorites = LoadFavorites()
	}
	p.saveCountry = opts.SaveCountry

	answer := strings.TrimSpace(opts.Country)
	if code := normalizeCountryCode(answer); code != "" {
		p.home = namedPlace(code)
		p.locationSettled = true
	} else if strings.EqualFold(answer, CountryDeclined) {
		p.locationSettled = true
	}

	dir, err := appdir.Dir()
	if err != nil {
		p.pins = &Pins{}
		return p
	}
	extra, err := loadStations(filepath.Join(dir, "radios.toml"))
	if err != nil {
		applog.UserWarn("radio: your own stations do not load: %v", err)
	}
	p.stations = append(p.stations, extra...)
	p.pins = LoadPins()
	return p
}

// namedPlace pairs a country code with the best name available without a
// network call. The directory's own name replaces it once its index loads.
func namedPlace(code string) Place {
	name := CountryName(code)
	if name == "" {
		name = code
	}
	return Place{Code: code, Name: name}
}

func (p *Provider) Name() string { return "Radio" }

// Playlists returns a unified list: pinned places, local stations, favorites
// (★ prefixed), then catalog stations (with metadata). IDs are prefixed with
// "p:", "l:", "f:", or "c:". A search shows only its results, prefixed with "s:".
func (p *Provider) Playlists() ([]playlist.PlaylistInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	var out []playlist.PlaylistInfo

	// When search is active, show only search results.
	if p.searchResults != nil {
		for _, s := range p.searchResults {
			out = append(out, p.catalogEntry("s", s))
		}
		return out, nil
	}

	// The location offer sits at the top of the Countries section, directly
	// under the browse shortcut, and only until the listener has answered.
	if !p.locationSettled {
		out = append(out, playlist.PlaylistInfo{
			ID:   locationConsentID,
			Name: "Use my location",
		})
	}

	// Places: the listener's own country first, then whatever they pinned.
	// Place IDs use the place, not its position, so a pin change cannot change
	// another row's identity. Favorites follow the same rule with URLs.
	for i, place := range p.placesLocked() {
		name := place.Name
		if i == 0 && place.ID() == p.homeLocked().ID() {
			name += " (near you)"
		} else {
			name = "★ " + name
		}
		out = append(out, playlist.PlaylistInfo{
			ID:   "p:" + place.ID(),
			Name: name,
		})
	}

	// Local stations.
	for i, s := range p.stations {
		out = append(out, playlist.PlaylistInfo{
			ID:   fmt.Sprintf("l:%d", i),
			Name: s.name,
		})
	}

	// Favorite IDs use URLs so removing a row cannot change another station's
	// identity (including selections and in-flight track requests).
	for _, s := range p.favorites.Stations() {
		out = append(out, playlist.PlaylistInfo{
			ID:       "f:" + s.URL,
			Name:     "★ " + formatCatalogName(s),
			Favorite: true,
		})
	}

	// Catalog stations.
	for _, s := range p.catalog {
		out = append(out, p.catalogEntry("c", s))
	}

	return out, nil
}

// catalogEntry builds a PlaylistInfo for a CatalogStation, marking favorites with ★.
// The ID holds the URL, so a refresh or a new search cannot give the ID of one
// station to another one.
func (p *Provider) catalogEntry(prefix string, s CatalogStation) playlist.PlaylistInfo {
	name := formatCatalogName(s)
	if p.favorites.Contains(s.URL) {
		name = "★ " + name
	}
	return playlist.PlaylistInfo{
		ID:   prefix + ":" + s.URL,
		Name: name,
	}
}

// Tracks returns a playlist for the given ID: a single stream for a station,
// or a country's or region's stations for a place.
func (p *Provider) Tracks(id string) ([]playlist.Track, error) {
	// The location offer is a question, not a playlist. The UI intercepts it
	// before reaching here; refuse it by name so a caller that does not (an
	// IPC client, say) gets a useful error rather than "not found".
	if id == locationConsentID {
		return nil, fmt.Errorf("radio: the location row is a prompt, not a playlist: %w", errors.ErrUnsupported)
	}

	if IsCatalogOrFavID(id) {
		station, err := p.favoriteTarget(id)
		if err != nil {
			return nil, err
		}
		return []playlist.Track{stationTrack(station)}, nil
	}

	// A place is not a station: it expands to that country's or region's
	// stations, so next and previous scan through them. The directory call
	// runs off the provider lock, which the UI needs to render the pane.
	if placeID, ok := strings.CutPrefix(id, "p:"); ok {
		return p.GenreTracks(placeID, SortVotes)
	}

	prefix, idx, err := parseStationID(id)
	if err != nil {
		return nil, err
	}
	if prefix != "l" {
		return nil, fmt.Errorf("station %q %w", id, playlist.ErrNotFound)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if idx < 0 || idx >= len(p.stations) {
		return nil, fmt.Errorf("local station %q %w", id, playlist.ErrNotFound)
	}
	return []playlist.Track{{
		Path: p.stations[idx].url, Title: p.stations[idx].name, Stream: true, Realtime: true,
	}}, nil
}

// stationTrack retains metadata already supplied by the directory or favorites.
func stationTrack(s CatalogStation) playlist.Track {
	track := playlist.Track{
		Path: s.URL, Title: s.Name, Genre: s.Tags, Stream: true, Realtime: true,
	}
	meta := map[string]string{
		"radio.name": s.Name,
		"radio.url":  s.URL,
	}
	if s.StationUUID != "" {
		meta["radio.stationuuid"] = s.StationUUID
	}
	if s.Country != "" {
		meta["radio.country"] = s.Country
	}
	if s.CountryCode != "" {
		meta["radio.countrycode"] = s.CountryCode
	}
	if s.Codec != "" {
		meta["radio.codec"] = s.Codec
	}
	if s.Bitrate > 0 {
		meta["radio.bitrate"] = strconv.Itoa(s.Bitrate)
	}
	if s.State != "" {
		meta["radio.state"] = s.State
	}
	if s.Homepage != "" {
		meta["radio.homepage"] = s.Homepage
	}
	track.ProviderMeta = meta
	return track
}

// ProjectPlaylistsLocally signals that Playlists() reads in-memory state and
// should be projected synchronously on the UI loop.
func (*Provider) ProjectPlaylistsLocally() {}

// StationFromTrack recovers directory station identity, not its decorated title
// or the current ICY song. A wrapper station keeps its original URL even when
// playback resolves to a different stream. Both URLs must remain HTTP(S).
func StationFromTrack(track playlist.Track) (CatalogStation, bool) {
	if !provider.IsRadioStationTrack(track) {
		return CatalogStation{}, false
	}
	name, path := track.Meta("radio.name"), track.Meta("radio.url")
	bitrate, _ := strconv.Atoi(track.Meta("radio.bitrate"))
	return CatalogStation{
		StationUUID: track.Meta("radio.stationuuid"),
		Name:        name, URL: path, Tags: track.Genre,
		Country: track.Meta("radio.country"), CountryCode: track.Meta("radio.countrycode"), Codec: track.Meta("radio.codec"),
		Bitrate: bitrate, State: track.Meta("radio.state"), Homepage: track.Meta("radio.homepage"),
	}, true
}

// CanRefreshStation reports whether track has the directory metadata needed
// to look the station up again.
func (p *Provider) CanRefreshStation(track playlist.Track) bool {
	_, ok := StationFromTrack(track)
	return ok
}

// RefreshStation re-resolves a station's current stream URL from Radio Browser.
// It returns the new track and true only when the URL changed, so a caller can
// retry once without looping. A failed lookup leaves the saved favorite alone.
func (p *Provider) RefreshStation(track playlist.Track) (playlist.Track, bool) {
	station, ok := StationFromTrack(track)
	if !ok {
		return track, false
	}
	next, changed := p.refreshFavorite(station)
	if !changed {
		return track, false
	}
	return stationTrack(next), true
}

// refreshFavorite looks up station in the directory. It prefers the stable
// UUID and falls back to the match of FindStation for favorites saved before
// cliamp stored UUIDs.
func (p *Provider) refreshFavorite(station CatalogStation) (CatalogStation, bool) {
	p.refreshMu.Lock()
	defer p.refreshMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var found CatalogStation
	var ok bool
	if station.StationUUID != "" {
		s, exists, err := StationByUUID(ctx, station.StationUUID)
		if err != nil {
			// The directory is unreachable, so the name fallback cannot help.
			applog.Warn("radio: look up station %q: %v", station.Name, err)
			return station, false
		}
		if exists {
			found, ok = s, true
		}
	}
	if !ok {
		s, exists, err := FindStation(ctx, station)
		if err != nil {
			applog.Warn("radio: find station %q: %v", station.Name, err)
			return station, false
		}
		if exists {
			found, ok = s, true
		}
	}
	if !ok {
		return station, false
	}

	next := mergeStation(station, found)
	if next.URL == "" {
		return station, false
	}
	changed := next.URL != station.URL
	if p.favorites != nil {
		if _, err := p.favorites.Update(station.URL, next); err != nil {
			applog.Warn("radio: update favorite %q: %v", station.Name, err)
		}
	}
	if changed {
		p.mu.Lock()
		if p.favoriteAliases == nil {
			p.favoriteAliases = make(map[string]CatalogStation)
		}
		p.favoriteAliases[station.URL] = next
		p.mu.Unlock()
	}
	return next, changed
}

// mergeStation keeps the saved favorite's fields and fills them from the
// directory entry. An empty or non-HTTP directory URL never replaces a saved
// URL, so a malformed entry cannot make a favorite unplayable.
func mergeStation(saved, directory CatalogStation) CatalogStation {
	next := saved
	if v := strings.TrimSpace(directory.StationUUID); v != "" {
		next.StationUUID = v
	}
	if v := strings.TrimSpace(directory.Name); v != "" {
		next.Name = v
	}
	if v := strings.TrimSpace(directory.URL); streamableURL(v) {
		next.URL = v
	}
	if v := strings.TrimSpace(directory.Country); v != "" {
		next.Country = v
	}
	if v := strings.TrimSpace(directory.CountryCode); v != "" {
		next.CountryCode = v
	}
	if v := strings.TrimSpace(directory.State); v != "" {
		next.State = v
	}
	if v := strings.TrimSpace(directory.Tags); v != "" {
		next.Tags = v
	}
	if v := strings.TrimSpace(directory.Codec); v != "" {
		next.Codec = v
	}
	if directory.Bitrate > 0 {
		next.Bitrate = directory.Bitrate
	}
	if directory.Votes > 0 {
		next.Votes = directory.Votes
	}
	if v := strings.TrimSpace(directory.Homepage); v != "" {
		next.Homepage = v
	}
	return next
}

// streamableURL reports whether raw is an absolute HTTP(S) stream URL.
func streamableURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return u.Host != "" && (scheme == "http" || scheme == "https")
}

// AppendCatalog adds catalog stations fetched from the Radio Browser API.
func (p *Provider) AppendCatalog(stations []CatalogStation) {
	stations = streamableStations(stations)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.catalog = appendNewStations(p.catalog, stations)
}

// appendNewStations appends the stations whose URL is not in list yet. The URL
// is the ID of a row, so a list holds it only once.
func appendNewStations(list, stations []CatalogStation) []CatalogStation {
	seen := make(map[string]struct{}, len(list)+len(stations))
	for _, station := range list {
		seen[station.URL] = struct{}{}
	}
	for _, station := range stations {
		if _, exists := seen[station.URL]; exists {
			continue
		}
		seen[station.URL] = struct{}{}
		list = append(list, station)
	}
	return list
}

// ToggleFavorite toggles the favorite status of a catalog or favorite entry.
// Returns (true, name) if added, (false, name) if removed.
func (p *Provider) ToggleFavorite(id string) (added bool, name string, err error) {
	s, err := p.favoriteTarget(id)
	if err != nil {
		return false, "", err
	}
	// The store takes a file lock and fsyncs, so it runs off the provider
	// lock. Readers of the provider lock, such as IPC, Plugin and list fetches,
	// then wait only when they also read the favorites. The caller still
	// waits for the write.
	added, err = p.favorites.Toggle(s)
	return added, s.Name, err
}

// RestoreFavorite implements provider.FavoriteRestorer.
func (p *Provider) RestoreFavorite(id string) func() error {
	s, err := p.favoriteTarget(id)
	if err != nil {
		return nil
	}
	return p.favorites.restoreFunc(s.URL)
}

// favoriteTarget resolves the station behind a catalog, search or favorite ID.
func (p *Provider) favoriteTarget(id string) (CatalogStation, error) {
	switch prefix, key, _ := strings.Cut(id, ":"); prefix {
	case "f":
		return p.favoriteStation(id)
	case "c", "s":
		return p.listedStation(prefix, key)
	}
	if _, _, err := parseStationID(id); err != nil {
		return CatalogStation{}, err
	}
	return CatalogStation{}, fmt.Errorf("cannot favorite local stations: %w", errors.ErrUnsupported)
}

// listedStation finds a station of the catalog or the search results by its
// URL. It also takes the position in the list, which was the key in earlier
// versions.
func (p *Provider) listedStation(prefix, key string) (CatalogStation, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	stations := p.catalog
	if prefix == "s" {
		stations = p.searchResults
	}
	i, err := strconv.Atoi(key)
	if err != nil {
		i = slices.IndexFunc(stations, func(s CatalogStation) bool { return s.URL == key })
	}
	if i < 0 || i >= len(stations) {
		return CatalogStation{}, fmt.Errorf("the station was %w in the list", playlist.ErrNotFound)
	}
	return stations[i], nil
}

// favoriteStation resolves a stable favorite ID from a snapshot of the store.
func (p *Provider) favoriteStation(id string) (CatalogStation, error) {
	key := strings.TrimPrefix(id, "f:")
	stations := p.favorites.Stations()
	for _, station := range stations {
		if station.URL == key {
			return station, nil
		}
	}
	p.mu.Lock()
	alias, ok := p.favoriteAliases[key]
	p.mu.Unlock()
	if ok {
		return alias, nil
	}
	return CatalogStation{}, fmt.Errorf("favorite station %w", playlist.ErrNotFound)
}

// SetSearchResults activates search mode with the given results.
// Playlists() will return search results instead of catalog stations.
// Any pending search is invalidated.
func (p *Provider) SetSearchResults(stations []CatalogStation) {
	stations = appendNewStations([]CatalogStation{}, streamableStations(stations))
	p.mu.Lock()
	defer p.mu.Unlock()
	p.searchGeneration++
	p.searchResults = stations
}

// streamableStations drops directory entries whose URL is not http or https.
//
// Radio Browser is a public directory: anyone can submit a station with any
// url_resolved value, and that string becomes a playlist.Track.Path that
// playback dispatches on. An "ssh://" path reaches exec.Command("ssh", ...)
// against the submitter's host, and a bare filesystem path is opened as a
// local file. A station is by definition a network stream, so nothing
// legitimate is lost by requiring one here.
//
// Local stations from radios.toml are not filtered: that file is the user's
// own, and it carries the trust of anything else they type.
func streamableStations(stations []CatalogStation) []CatalogStation {
	filtered := make([]CatalogStation, 0, len(stations))
	for _, station := range stations {
		raw := strings.TrimSpace(station.URL)
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			continue
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "http" && scheme != "https" {
			continue
		}
		if colon := strings.IndexByte(raw, ':'); colon >= 0 {
			station.URL = scheme + raw[colon:]
		} else {
			station.URL = raw
		}
		filtered = append(filtered, station)
	}
	return filtered
}

// ClearSearch deactivates search mode, restoring the catalog view, and
// invalidates any pending search.
func (p *Provider) ClearSearch() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.searchGeneration++
	p.searchResults = nil
}

// IsSearching returns true if API search results are active.
func (p *Provider) IsSearching() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.searchResults != nil
}

// LoadCatalogPage fetches the next page of catalog entries from the Radio
// Browser API, the directory's own top-voted feed, and appends them to the
// provider's catalog.
// Implements provider.CatalogLoader.
func (p *Provider) LoadCatalogPage(offset, limit int) (int, error) {
	stations, err := Stations(StationQuery{Order: SortVotes, Offset: offset, Limit: limit})
	if err != nil {
		return 0, err
	}
	p.AppendCatalog(stations)
	return len(stations), nil
}

// SearchCatalog performs a server-side station search via the Radio Browser
// API. Only the latest search can commit results to subsequent Playlists() calls.
// Implements provider.CatalogSearcher.
func (p *Provider) SearchCatalog(query string) (int, error) {
	p.mu.Lock()
	p.searchGeneration++
	generation := p.searchGeneration
	p.mu.Unlock()

	stations, err := Stations(StationQuery{Name: query, Order: SortVotes, Limit: searchLimit})
	if err != nil {
		return 0, err
	}
	filtered := appendNewStations([]CatalogStation{}, streamableStations(stations))
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.searchGeneration != generation {
		return 0, nil
	}
	p.searchResults = filtered
	if len(stations) == searchLimit {
		applog.Status("Showing the %d most voted stations. Type more to find others.", searchLimit)
	}
	return len(filtered), nil
}

// searchLimit caps how many results one catalog search returns.
const searchLimit = 200

// SearchStations returns up to limit stations that match query, most votes
// first, as playable tracks. A limit of 0 or less returns up to searchLimit
// stations. It runs the same directory query as SearchCatalog but keeps no
// state, so the pane search stays as it is. ctx cancels the directory
// request.
func (p *Provider) SearchStations(ctx context.Context, query string, limit int) ([]playlist.Track, error) {
	stations, err := stationsContext(ctx, StationQuery{Name: query, Order: SortVotes, Limit: searchLimit})
	if err != nil {
		return nil, err
	}
	stations = streamableStations(stations)
	if limit > 0 && len(stations) > limit {
		stations = stations[:limit]
	}
	tracks := make([]playlist.Track, len(stations))
	for i, s := range stations {
		tracks[i] = stationTrack(s)
	}
	return tracks, nil
}

// SectionTitle names the pane section for an ID prefix. The provider owns this
// wording because only it knows what its prefixes mean.
// Implements provider.SectionTitler.
func (*Provider) SectionTitle(prefix string) string {
	switch prefix {
	case "p", "browse", "loc":
		return sectionCountries
	case "tags":
		return sectionGenres
	case "l":
		return sectionStations
	case "f":
		return sectionFavorites
	case "c":
		return sectionCatalog
	case "s":
		return sectionSearch
	default:
		return ""
	}
}

// IsFavoritableID reports whether the given ID can be favorited.
// Implements provider.SectionedList.
func (p *Provider) IsFavoritableID(id string) bool {
	return IsCatalogOrFavID(id)
}

// IsCatalogOrFavID returns true if the ID belongs to a catalog, search, or favorite entry.
func IsCatalogOrFavID(id string) bool {
	return strings.HasPrefix(id, "c:") || strings.HasPrefix(id, "f:") || strings.HasPrefix(id, "s:")
}

// IDPrefix returns the type prefix of a provider list ID ("p", "l", "f", "c",
// "s", "browse", or ""). The tag browser gets "tags", because it has another
// section than the country browser.
// Also implements provider.SectionedList when called as a method.
func (p *Provider) IDPrefix(id string) string {
	if id == browseTagsID {
		return "tags"
	}
	return idPrefix(id)
}

func idPrefix(id string) string {
	prefix, _, ok := strings.Cut(id, ":")
	if !ok {
		return ""
	}
	return prefix
}

// parseStationID splits the ID of a local station, such as "l:2", into its
// prefix and index. Legacy numeric IDs (no colon) are treated as "l:" local
// station indices.
func parseStationID(id string) (prefix string, idx int, err error) {
	raw := id
	prefix, idxStr, ok := strings.Cut(id, ":")
	if !ok {
		prefix = "l"
		idxStr = raw
	}
	idx, err = strconv.Atoi(idxStr)
	if err != nil {
		return "", 0, fmt.Errorf("station %q %w", id, playlist.ErrNotFound)
	}
	return prefix, idx, nil
}

// formatCatalogName builds a display name from a CatalogStation. The country
// is trimmed the same way the country browser trims it, so one station does
// not read as being in "The United States Of America" while the country it was
// picked from reads as "United States Of America".
func formatCatalogName(s CatalogStation) string {
	name := s.Name
	if s.Bitrate > 0 {
		name += fmt.Sprintf(" [%dk]", s.Bitrate)
	}
	if country := displayCountryName(s.Country); country != "" {
		name += " · " + country
	}
	return name
}

// loadStations parses a TOML file with [[station]] sections. Other section
// headers and stations without a name or a url are skipped with a warning, so
// a typo like [[stations]] or uri doesn't silently drop a station.
func loadStations(path string) ([]station, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	for _, h := range tomlutil.UnknownHeaders(data, "station") {
		applog.UserWarn("%s: ignoring unknown section %s, stations go under [[station]]", filepath.Base(path), h)
	}

	var stations []station
	n := 0
	tomlutil.ParseSections(data, "station", func(f map[string]string) {
		n++
		s := station{name: f["name"], url: f["url"]}
		if s.name == "" || s.url == "" {
			// The url stays out of the log, because it can hold a password.
			applog.UserWarn("%s: ignoring station %d %q, it needs a name and a url", filepath.Base(path), n, s.name)
			return
		}
		stations = append(stations, s)
	})
	return stations, nil
}
