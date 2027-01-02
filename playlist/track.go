package playlist

import (
	"cmp"
	"math"
	"net/url"
	pathpkg "path"
	"regexp"
	"slices"
	"strings"
	"time"
)

// MaxDurationSecs is the largest DurationSecs that a duration parser accepts.
// It fits an int on every platform, and time.Duration(secs)*time.Second stays
// in range. The parsers of TOML, PLS, yt-dlp, ISO 8601 and itunes:duration
// values set 0, which means unknown, for a larger or a negative value.
const MaxDurationSecs = math.MaxInt32

// KnownSecs returns secs when it is from 0 to MaxDurationSecs. It returns 0,
// which means unknown, for any other value.
func KnownSecs(secs int) int {
	if secs < 0 || int64(secs) > MaxDurationSecs {
		return 0
	}
	return secs
}

// KnownDuration returns d when it is from 0 to MaxDurationSecs seconds. It
// returns 0, which means unknown, for any other value. Use it on a length that
// the player reports before the Model shows, sends or writes the length.
func KnownDuration(d time.Duration) time.Duration {
	if d < 0 || d > MaxDurationSecs*time.Second {
		return 0
	}
	return d
}

// KnownDurationSecs returns DurationSecs, or 0 when the value is negative or
// larger than MaxDurationSecs. Use it in place of DurationSecs where the value
// is shown, summed, compared, exported or sent.
func (t Track) KnownDurationSecs() int {
	return KnownSecs(t.DurationSecs)
}

// Duration returns DurationSecs as a time.Duration. It returns 0, which means
// unknown, when DurationSecs is negative or larger than MaxDurationSecs. Use it
// in place of time.Duration(t.DurationSecs) * time.Second, which wraps for a
// large value.
func (t Track) Duration() time.Duration {
	return time.Duration(t.KnownDurationSecs()) * time.Second
}

// Track represents a single audio file or HTTP stream.
type Track struct {
	// Path is a file path, a URL or a provider URI such as
	// navidrome:track:4f1c. It identifies the track in the queue, the
	// favorites, the history and the playlists. Files, plugins, IPC clients
	// and the media controls get it, so a provider must not put a login in it.
	Path         string
	Title        string
	Artist       string
	Album        string
	Genre        string
	Year         int
	TrackNumber  int
	DiscNumber   int  // set from the second disc of an album on, else 0
	Stream       bool // true for HTTP/HTTPS URLs and for the URIs of a media server
	Realtime     bool // true for real-time/live streams (e.g. radio)
	Feed         bool // true for RSS/podcast feed URLs (resolved before playback)
	DurationSecs int  // known duration in seconds (0 = unknown)
	// UserRating is the provider-owned numeric rating. Zero means unrated;
	// server ratings use the inclusive range 1 through 5.
	UserRating int
	Bookmark   bool // user-bookmarked track
	// Restricted marks a track that its provider may refuse to play, such as
	// an exclusive Mixcloud show. The UI marks it, and playback still tries.
	Restricted bool

	Unplayable bool // true when the track is known not playable in the current playback context

	DirSourced bool  // true when expanded from a [[dir]] playlist section; re-derived on load, never persisted
	loadedPos  int32 // 1-based row before the first SortBy, 0 if never sorted

	EmbeddedLyrics string // embedded lyrics from local file tags, when present
	AlbumArtURL    string // file:// URL for cached embedded album art, when present

	// ProviderMeta holds provider-specific key-value pairs.
	// Keys are namespaced by provider, e.g. "navidrome.id", "jellyfin.id".
	ProviderMeta map[string]string

	// Runtime-only provenance shared by tracks selected from the same source.
	playbackContext      []Track
	playbackContextIndex int
}

// Meta returns the value for a provider-specific metadata key, or "" if unset.
func (t Track) Meta(key string) string {
	if t.ProviderMeta == nil {
		return ""
	}
	return t.ProviderMeta[key]
}

// TotalDurationSecs returns the total length of tracks, or 0 when the length
// of a track is unknown. The sum stops at MaxDurationSecs.
func TotalDurationSecs(tracks []Track) int {
	var total int64
	for _, t := range tracks {
		secs := t.KnownDurationSecs()
		if secs == 0 {
			return 0
		}
		total = min(total+int64(secs), MaxDurationSecs)
	}
	return int(total)
}

// CompareTracks defines the saved playlist sort order for the CLI and the manager.
func CompareTracks(a, b Track, key string) int {
	compare := func(x, y string) int { return strings.Compare(strings.ToLower(x), strings.ToLower(y)) }
	number := cmp.Or(cmp.Compare(a.DiscNumber, b.DiscNumber), cmp.Compare(a.TrackNumber, b.TrackNumber))
	switch key {
	case "track":
		return cmp.Or(number, compare(a.Title, b.Title), compare(a.Path, b.Path))
	case "artist", "artist+album":
		return cmp.Or(compare(a.Artist, b.Artist), compare(a.Album, b.Album), number, compare(a.Title, b.Title), compare(a.Path, b.Path))
	case "album":
		return cmp.Or(compare(a.Album, b.Album), number, compare(a.Title, b.Title), compare(a.Path, b.Path))
	case "path":
		return compare(a.Path, b.Path)
	default:
		return cmp.Or(compare(a.Title, b.Title), compare(a.Artist, b.Artist), compare(a.Path, b.Path))
	}
}

// TrackFromPath creates a Track by parsing the filename or URL.
// For local files, embedded tags (ID3v2, Vorbis, MP4) are tried first,
// falling back to "Artist - Title" filename parsing. The stream URL of a
// configured media server gets its StableTrack form.
func TrackFromPath(path string) Track {
	if IsURL(path) || IsProviderURI(path) {
		return StableTrack(trackFromURL(path))
	}
	return readTags(path)
}

// savedURI matches the path of a Spotify track, and of a track that cliamp
// saved before its provider became a plugin. A Telegram path ends in the chat
// and the number of the message.
var savedURI = regexp.MustCompile(`^(?:spotify:(?:track|episode):.|yandex:track:.|(?:ibroadcast|lyrion|qobuz|tidal)://track/.|telegram:.+:\d+$)`)

// IsProviderURI identifies stable, namespaced provider URIs, such as
// plugin://example/42, plex:track:server:42, navidrome:track:42 or
// spotify:track:42. The player resolves them at play time instead of sending
// them through HTTP feed detection.
func IsProviderURI(path string) bool {
	if strings.HasPrefix(path, "plugin://") || strings.HasPrefix(path, "plugin+") && strings.Contains(path, "://") || savedURI.MatchString(path) {
		return true
	}
	server, id, ok := strings.Cut(path, ":track:")
	return ok && id != "" && (server == "plex" || slices.Contains(trackServers, server))
}

// trackFromURL creates a Track from an HTTP/HTTPS URL or a provider URI,
// extracting a clean display title from the URL path (ignoring query
// parameters).
func trackFromURL(rawURL string) Track {
	t := Track{Path: rawURL, Stream: true}

	u, err := url.Parse(rawURL)
	if err != nil {
		t.Title = rawURL
		return t
	}

	// Extract filename from URL path using slash semantics, not OS-specific
	// filepath rules. URL paths always use '/'.
	base := pathpkg.Base(u.Path)
	if base != "" && base != "." && base != "/" {
		name := strings.TrimSuffix(base, pathpkg.Ext(base))
		if name != "" && name != "stream" && name != "rest" {
			t.Title = name
			return t
		}
	}

	// Fallback: use the hostname. A URI such as plex:track:42 has none.
	t.Title = cmp.Or(u.Hostname(), rawURL)
	return t
}

// IsLive reports whether the track is a live stream (e.g. Icecast radio)
func (t Track) IsLive() bool {
	return t.Realtime
}

// DisplayName returns a formatted display string for the track.
func (t Track) DisplayName() string {
	if t.Artist != "" {
		return t.Artist + " - " + t.Title
	}
	return t.Title
}

// ProviderMeta keys shared across providers. Unlike the provider-namespaced
// keys (e.g. "navidrome.id"), these describe what a Track stands for, so the
// UI can handle it without knowing which provider produced it.
const (
	// MetaKind marks a Track that is not a plain playable track.
	MetaKind = "kind"
	// MetaKindAlbum is the MetaKind value for an album placeholder: a search
	// result standing for a whole album, expanded to its tracks when chosen.
	MetaKindAlbum = "album"
	// MetaKindPodcastShow marks a search result that opens a page of episodes.
	MetaKindPodcastShow = "podcastShow"
	// MetaAlbumID carries the provider-side album id of an album placeholder.
	MetaAlbumID = "albumID"
	// MetaQueueContinue holds the place where the provider of the track
	// continues the queue after it, as a provider.QueueContinuer does for a
	// radio station. The place is valid only while cliamp runs, so
	// WriteTrackTOML leaves the key out. A favorite, a history entry or a
	// saved playlist then holds the track and continues nothing.
	MetaQueueContinue = "queue.continue"
)

// IsAlbum reports whether the track is an album placeholder rather than
// something playable on its own. Callers must expand it with the provider's
// AlbumTracks before handing it to the player.
func (t Track) IsAlbum() bool {
	return t.ProviderMeta[MetaKind] == MetaKindAlbum
}

// IsPodcastShow reports whether selecting this result browses episodes.
func (t Track) IsPodcastShow() bool {
	return t.ProviderMeta[MetaKind] == MetaKindPodcastShow
}

// AlbumID returns the provider-side album id of an album placeholder, or ""
// when the track is not one.
func (t Track) AlbumID() string {
	if !t.IsAlbum() {
		return ""
	}
	return t.ProviderMeta[MetaAlbumID]
}
