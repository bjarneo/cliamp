// catalog.go provides a client for the Radio Browser API (radio-browser.info),
// a free community-maintained directory of internet radio stations.
package radio

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bjarneo/cliamp/internal/httpclient"
)

const radioBrowserBase = "https://de1.api.radio-browser.info/json"

// CatalogStation represents a station from the Radio Browser API.
type CatalogStation struct {
	// StationUUID is the directory's stable identity for the station. The URL
	// can change when a station moves; the UUID does not.
	StationUUID string `json:"stationuuid"`
	Name        string `json:"name"`
	URL         string `json:"url_resolved"`
	Country     string `json:"country"`
	CountryCode string `json:"countrycode"`
	State       string `json:"state"`
	Tags        string `json:"tags"`
	Codec       string `json:"codec"`
	Bitrate     int    `json:"bitrate"`
	Votes       int    `json:"votes"`
	Homepage    string `json:"homepage"`
	LastCheckOK int    `json:"lastcheckok"` // 1 when the directory last found the stream working
}

// Country is one entry of the directory's country index.
type Country struct {
	Name         string `json:"name"`
	APIName      string `json:"-"`
	Code         string `json:"iso_3166_1"`
	StationCount int    `json:"stationcount"`
}

// apiName returns the raw directory name for state queries.
func (c Country) apiName() string {
	if c.APIName != "" {
		return c.APIName
	}
	return c.Name
}

// State is a region within a country. Only about 44% of stations carry one, so
// a country's state list covers a fraction of its stations.
type State struct {
	Name         string `json:"name"`
	Country      string `json:"country"`
	StationCount int    `json:"stationcount"`
}

// Tag is one entry of the directory's community-maintained tag index. Tags
// include music genres as well as formats, eras, languages, and other useful
// station descriptors.
type Tag struct {
	Name         string `json:"name"`
	StationCount int    `json:"stationcount"`
}

var catalogClient = httpclient.NewAPI(10 * time.Second)

// StationQuery narrows a station listing. The zero value lists everything.
//
// Location is expressed as a country code and optional state rather than a
// radius: only about 12% of directory entries carry coordinates at all, and
// the API ignores every distance ordering, so a "stations near me" search
// would silently hide most of the catalog and return it unsorted. The country
// code, by contrast, is present on ~99% of entries.
type StationQuery struct {
	Name        string // free-text station name
	NameExact   bool   // match the whole Name, ignoring case
	Tag         string // exact directory tag
	CountryCode string // ISO 3166-1 alpha-2
	State       string // region within CountryCode
	Order       string // one of SortVotes, SortClicks, … ; defaults to SortVotes
	Offset      int
	Limit       int
	// IncludeBroken keeps entries the directory has marked broken. It is used
	// to attach a UUID to an old favorite whose saved URL no longer plays.
	IncludeBroken bool
}

// Station listing orders accepted by the directory's search endpoint.
const (
	SortVotes  = "votes"
	SortClicks = "clickcount"
	SortTrend  = "clicktrend"
	SortName   = "name"
	SortRandom = "random"
)

// values renders the query as request parameters. Name, countrycode, and state
// are matched exactly where the API allows it, so that filtering on "Georgia"
// cannot also pull in "South Georgia".
func (q StationQuery) values() url.Values {
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	order := q.Order
	if order == "" {
		order = SortVotes
	}
	v := url.Values{}
	v.Set("limit", strconv.Itoa(limit))
	v.Set("offset", strconv.Itoa(max(0, q.Offset)))
	v.Set("order", order)
	if q.IncludeBroken {
		v.Set("hidebroken", "false")
	} else {
		v.Set("hidebroken", "true")
	}
	// Ascending reads naturally for names and means nothing for random;
	// every other order wants the biggest numbers first.
	if order != SortName && order != SortRandom {
		v.Set("reverse", "true")
	}
	if name := strings.TrimSpace(q.Name); name != "" {
		if q.NameExact {
			// The directory does not ignore a space at the start of a name.
			name = q.Name
			v.Set("nameExact", "true")
		}
		v.Set("name", name)
	}
	if tag := strings.TrimSpace(q.Tag); tag != "" {
		v.Set("tag", tag)
		v.Set("tagExact", "true")
	}
	if code := normalizeCountryCode(q.CountryCode); code != "" {
		v.Set("countrycode", code)
	}
	if state := strings.TrimSpace(q.State); state != "" {
		v.Set("state", state)
		v.Set("stateExact", "true")
	}
	return v
}

// Stations runs a station query against the directory. The /stations/search
// endpoint subsumes the directory's /topvote and /byname shortcuts: with no
// name and no country it returns the same top-voted feed, in the same order.
func Stations(q StationQuery) ([]CatalogStation, error) {
	return stationsContext(context.Background(), q)
}

// stationsContext is Stations with caller-controlled cancellation.
func stationsContext(ctx context.Context, q StationQuery) ([]CatalogStation, error) {
	var stations []CatalogStation
	if err := fetchJSON(ctx, radioBrowserBase+"/stations/search?"+q.values().Encode(), &stations); err != nil {
		return nil, err
	}
	return stations, nil
}

// StationByUUID returns the directory entry for a station UUID. The directory
// keeps broken entries, so a favorite can still recover its stable identity
// even while its saved stream URL is dead.
func StationByUUID(ctx context.Context, uuid string) (CatalogStation, bool, error) {
	uuid = strings.TrimSpace(uuid)
	if uuid == "" {
		return CatalogStation{}, false, nil
	}
	var stations []CatalogStation
	if err := fetchJSON(ctx, radioBrowserBase+"/stations/byuuid/"+url.PathEscape(uuid), &stations); err != nil {
		return CatalogStation{}, false, err
	}
	if len(stations) == 0 {
		return CatalogStation{}, false, nil
	}
	return stations[0], true, nil
}

// FindStation returns the directory entry that matches want by exact name and
// homepage, or by exact name and country when want has no homepage. Broken
// entries are included so an old favorite saved before UUIDs were stored can
// attach its directory identity. It returns false unless the match is unique.
// Entries that share the homepage of want are one station, so one of them that
// works also counts as unique.
func FindStation(ctx context.Context, want CatalogStation) (CatalogStation, bool, error) {
	name := strings.TrimSpace(want.Name)
	if name == "" {
		return CatalogStation{}, false, nil
	}
	query := StationQuery{Name: want.Name, NameExact: true, Limit: 50, IncludeBroken: true}
	if want.Homepage == "" {
		query.CountryCode = want.CountryCode
	}
	stations, err := stationsContext(ctx, query)
	if err != nil {
		return CatalogStation{}, false, err
	}
	var matches []CatalogStation
	for _, s := range stations {
		if !strings.EqualFold(strings.TrimSpace(s.Name), name) {
			continue
		}
		if want.Homepage != "" {
			if !sameHomepage(s.Homepage, want.Homepage) {
				continue
			}
		} else if !sameCountry(s, want) {
			continue
		}
		matches = append(matches, s)
	}
	// A station that was re-submitted instead of edited leaves two entries
	// with the same name and homepage. Prefer the one the directory checked
	// working, so an old broken duplicate cannot win. Without a homepage, the
	// other entry can be another station with the same name.
	if want.Homepage != "" {
		for _, s := range matches {
			if s.LastCheckOK == 1 && s.URL != want.URL {
				return s, true, nil
			}
		}
	}
	if len(matches) == 1 {
		return matches[0], true, nil
	}
	return CatalogStation{}, false, nil
}

// sameCountry compares the countries of two stations by code. When a code is
// missing, it compares the names, because favorites from before version 3.0
// have only the name.
func sameCountry(a, b CatalogStation) bool {
	codeA, codeB := normalizeCountryCode(a.CountryCode), normalizeCountryCode(b.CountryCode)
	if codeA != "" && codeB != "" {
		return codeA == codeB
	}
	return strings.EqualFold(displayCountryName(a.Country), displayCountryName(b.Country))
}

// sameHomepage compares two station homepages without a trailing slash. The
// directory's values are submitter-entered, so case-only differences are
// common.
func sameHomepage(a, b string) bool {
	a, b = strings.TrimRight(strings.TrimSpace(a), "/"), strings.TrimRight(strings.TrimSpace(b), "/")
	return a != "" && strings.EqualFold(a, b)
}

// FetchCountries returns the directory's country index, most stations first.
// Entries without a usable ISO code are dropped, and the directory's handful
// of lowercase duplicates ("de" beside "DE") are folded into one another.
func FetchCountries() ([]Country, error) {
	var raw []Country
	if err := fetchJSON(context.Background(), radioBrowserBase+"/countries", &raw); err != nil {
		return nil, err
	}

	byCode := make(map[string]*Country, len(raw))
	merged := make([]Country, 0, len(raw))
	for _, c := range raw {
		code := normalizeCountryCode(c.Code)
		if code == "" {
			continue
		}
		rawName := strings.TrimSpace(c.Name)
		if existing, ok := byCode[code]; ok {
			existing.StationCount += c.StationCount
			if existing.APIName == "" && rawName != "" {
				existing.Name = displayCountryName(rawName)
				existing.APIName = rawName
			}
			continue
		}
		merged = append(merged, Country{
			Name:         displayCountryName(rawName),
			APIName:      rawName,
			Code:         code,
			StationCount: c.StationCount,
		})
		byCode[code] = &merged[len(merged)-1]
	}
	slices.SortFunc(merged, func(a, b Country) int {
		return cmp.Or(
			cmp.Compare(b.StationCount, a.StationCount),
			strings.Compare(a.Name, b.Name),
		)
	})
	return merged, nil
}

// FetchStates returns the regions the directory knows for a country, named by
// its full country name (not its code), most stations first. The directory's
// "- None -" bucket and its inconsistent casing are cleaned up here.
func FetchStates(country string) ([]State, error) {
	country = strings.TrimSpace(country)
	if country == "" {
		return nil, nil
	}
	var raw []State
	if err := fetchJSON(context.Background(), radioBrowserBase+"/states/"+url.PathEscape(country)+"/", &raw); err != nil {
		return nil, err
	}

	// State names are submitter-entered, so the same region turns up as both
	// "oslo" and "Oslo". The API matches them case-insensitively, so folding
	// the two into one row loses nothing and spares the listener a duplicate.
	states := make([]State, 0, len(raw))
	byName := make(map[string]int, len(raw))
	for _, s := range raw {
		name := strings.TrimSpace(s.Name)
		if name == "" || name == "- None -" || s.StationCount <= 0 {
			continue
		}
		key := strings.ToLower(name)
		if i, seen := byName[key]; seen {
			states[i].StationCount += s.StationCount
			continue
		}
		byName[key] = len(states)
		states = append(states, State{
			Name:         displayStateName(name),
			Country:      country,
			StationCount: s.StationCount,
		})
	}
	slices.SortFunc(states, func(a, b State) int {
		if a.StationCount != b.StationCount {
			return b.StationCount - a.StationCount
		}
		return strings.Compare(a.Name, b.Name)
	})
	return states, nil
}

// FetchTags returns the complete tag index, most stations first. Empty tags,
// tags without stations, and case-only duplicates are removed. Radio Browser
// matches tags case-insensitively, so combining duplicate counts loses no
// distinct filter.
func FetchTags() ([]Tag, error) {
	v := url.Values{}
	v.Set("order", "stationcount")
	v.Set("reverse", "true")
	v.Set("hidebroken", "true")
	v.Set("limit", "100000")

	var raw []Tag
	if err := fetchJSON(context.Background(), radioBrowserBase+"/tags?"+v.Encode(), &raw); err != nil {
		return nil, fmt.Errorf("fetch tags: %w", err)
	}

	type keyedTag struct {
		tag   Tag
		lower string
	}
	entries := make([]keyedTag, 0, len(raw))
	byName := make(map[string]int, len(raw))
	for _, tag := range raw {
		name := strings.TrimSpace(tag.Name)
		if name == "" || tag.StationCount <= 0 {
			continue
		}
		key := strings.ToLower(name)
		if i, seen := byName[key]; seen {
			entries[i].tag.StationCount += tag.StationCount
			continue
		}
		byName[key] = len(entries)
		entries = append(entries, keyedTag{
			tag:   Tag{Name: name, StationCount: tag.StationCount},
			lower: key,
		})
	}
	slices.SortFunc(entries, func(a, b keyedTag) int {
		return cmp.Or(
			cmp.Compare(b.tag.StationCount, a.tag.StationCount),
			strings.Compare(a.lower, b.lower),
		)
	})
	tags := make([]Tag, len(entries))
	for i, e := range entries {
		tags[i] = e.tag
	}
	return tags, nil
}

// fetchJSON reads a JSON document from the Radio Browser API under ctx.
func fetchJSON(ctx context.Context, u string, out any) error {
	if err := getJSON(ctx, catalogClient, u, maxCatalogBody, out); err != nil {
		return fmt.Errorf("radio-browser: %w", err)
	}
	return nil
}

// maxCatalogBody limits a Radio Browser response. The full tag index is the
// largest one.
const maxCatalogBody = 16 << 20

// getJSON performs one GET under ctx and decodes the response body. A body
// over limit bytes returns httpclient.ErrTooLarge. Callers wrap the error
// with the name of the service they were talking to.
func getJSON(ctx context.Context, client *http.Client, u string, limit int64, out any) error {
	resp, err := get(ctx, client, u)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return httpclient.ReadJSON(resp.Body, limit, out)
}

// get performs one GET as cliamp and fails on any status but 200. Callers
// close the body.
func get(ctx context.Context, client *http.Client, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", httpclient.UserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return resp, nil
}
