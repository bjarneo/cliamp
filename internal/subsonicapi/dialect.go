package subsonicapi

import (
	"fmt"

	"github.com/bjarneo/cliamp/provider"
)

// dialect captures the handful of behaviors that differ between the Subsonic
// servers cliamp talks to (Navidrome, Bandcamp). Everything else in Client is
// shared. Mirrors the internal/embyapi dialect pattern.
type dialect interface {
	name() string    // provider display name shown in the UI
	metaKey() string // playlist.Track ProviderMeta key
	// apiVersion is the v= protocol parameter. Navidrome is frozen at the
	// historical "1.0.0" for bit-identical wire behavior; stricter servers
	// get the version matching the features actually used.
	apiVersion() string
	// endpointSuffix is appended to every endpoint name. Bandcamp's beta
	// router registers some endpoints (createPlaylist, updatePlaylist) only
	// under their ".view" form, while accepting ".view" everywhere — so its
	// dialect uses ".view" uniformly (verified live 2026-08-25). Navidrome
	// keeps its historical bare names.
	endpointSuffix() string
	// scrobbleSupported gates PlaybackReporter: when false the provider
	// never claims tracks for now-playing/scrobble reporting.
	scrobbleSupported() bool
	// starSupported gates TrackFavoriter: when false the provider never
	// claims tracks for the server-side star/unstar copy of a favorite.
	starSupported() bool
	coverArtSupported() bool
	// ratingSupported gates TrackRater: when false the provider never claims
	// tracks for server-side numeric ratings.
	ratingSupported() bool
	// singleSongPlaylistAdd works around servers that honor only the last
	// songIdToAdd in a multi-value updatePlaylist call (Bandcamp's beta,
	// verified live 2026-08-25): batch adds become one call per song.
	singleSongPlaylistAdd() bool
	defaultSort() string
	albumSortTypes() []provider.SortType
	// sortListExhaustive reports whether albumSortTypes covers every sort the
	// server accepts. When true a configured browse_sort outside that list is
	// replaced by defaultSort, because the server would answer an unknown
	// type with an empty album list and no error. Navidrome says false: it
	// takes the full Subsonic set (random, highest, ...) even though the
	// picker offers a subset, and a hand-edited config must keep working.
	sortListExhaustive() bool
	// httpError maps a non-200 API response to the error shown to the user.
	httpError(endpoint string, status int, statusText string) error
	// missingEnvelope maps a valid-JSON response that lacks the
	// subsonic-response envelope. nil means proceed (the historical
	// Navidrome behavior); a non-nil error marks the endpoint unsupported
	// and is memoized until Refresh. Memoizing by endpoint name is safe on
	// the beta: bad parameters (e.g. an unknown getAlbumList2 sort type)
	// answer with a proper ok envelope, not the fall-through (verified
	// live 2026-08-25), and the dialect condemns only Bandcamp's own
	// fall-through signature, so a transient proxy/LB JSON body cannot
	// poison the memo.
	missingEnvelope(endpoint string, body []byte) error
}

// navidromeDialect preserves the exact wire behavior the Navidrome provider
// has always had.
type navidromeDialect struct{}

func (navidromeDialect) name() string                { return "Navidrome" }
func (navidromeDialect) metaKey() string             { return provider.MetaNavidromeID }
func (navidromeDialect) apiVersion() string          { return "1.0.0" }
func (navidromeDialect) endpointSuffix() string      { return "" }
func (navidromeDialect) scrobbleSupported() bool     { return true }
func (navidromeDialect) starSupported() bool         { return true }
func (navidromeDialect) coverArtSupported() bool     { return true }
func (navidromeDialect) ratingSupported() bool       { return true }
func (navidromeDialect) singleSongPlaylistAdd() bool { return false }
func (navidromeDialect) defaultSort() string         { return SortAlphabeticalByName }
func (navidromeDialect) sortListExhaustive() bool    { return false }

func (navidromeDialect) albumSortTypes() []provider.SortType {
	return []provider.SortType{
		{ID: SortAlphabeticalByName, Label: "Alphabetical by Name"},
		{ID: SortAlphabeticalByArtist, Label: "Alphabetical by Artist"},
		{ID: SortNewest, Label: "Newest"},
		{ID: SortRecent, Label: "Recently Played"},
		{ID: SortFrequent, Label: "Most Played"},
		{ID: SortStarred, Label: "Starred"},
		{ID: SortByYear, Label: "By Year"},
		{ID: SortByGenre, Label: "By Genre"},
		{ID: SortRandom, Label: "Random"},
	}
}

func (navidromeDialect) httpError(endpoint string, _ int, statusText string) error {
	return fmt.Errorf("navidrome: %s: http status %s", endpoint, statusText)
}

func (navidromeDialect) missingEnvelope(string, []byte) error { return nil }

// NewNavidromeClient returns a Client speaking the Navidrome dialect.
func NewNavidromeClient(cfg Config) *Client {
	return newClient(navidromeDialect{}, cfg)
}
