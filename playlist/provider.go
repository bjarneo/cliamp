package playlist

import (
	"errors"
	"fmt"
)

// ErrNeedsAuth is returned by providers that require interactive sign-in
// before they can be used.
var ErrNeedsAuth = errors.New("sign-in required")

// StepError reports a track that plays only after the user does a step. Reason
// fits in a status line, and Step is what the user does. Err is the cause, or
// nil. The text leaves it out.
type StepError struct {
	Reason, Step string
	Err          error
}

func (e *StepError) Error() string { return e.Reason + ". " + e.Step }

func (e *StepError) Unwrap() error { return e.Err }

// ErrDownloadDenied is returned when a server accepts the sign-in but refuses
// the download route, which a provider needs to play a track.
var ErrDownloadDenied = errors.New("no permission to download media")

// ErrListChanged is returned when a list changed underneath a load that was
// reading it in pages, so the pages already read can no longer be combined
// into one coherent result. Reopening the list starts a clean load.
var ErrListChanged = errors.New("list changed while loading")

// ErrPlaylistUnchanged is returned by the fn of an UpdatePlaylist call when fn
// made no change. UpdatePlaylist then saves nothing and returns nil.
var ErrPlaylistUnchanged = errors.New("playlist unchanged")

// A provider wraps one of these errors when it refuses what a call names. A
// caller can then tell a wrong name from an external failure, such as a
// network error.
var (
	// ErrNotFound: the playlist, album, artist or station does not exist.
	ErrNotFound = errors.New("not found")
	// ErrExists: the new name belongs to another playlist.
	ErrExists = errors.New("already exists")
	// ErrInvalidName: no playlist can have the name.
	ErrInvalidName = errors.New("invalid playlist name")
	// ErrReadOnly: the playlist accepts no edit.
	ErrReadOnly = errors.New("cannot be modified")
	// ErrDirTrack: the track comes from a directory source of the playlist.
	ErrDirTrack = errors.New("is supplied by a directory source")
)

// IndexError reports a track index, from 0, that is out of range.
type IndexError struct {
	Index, Length int
}

func (e *IndexError) Error() string {
	return fmt.Sprintf("track index %d out of range", e.Index)
}

// PlaylistInfo describes a playlist with its name and track count.
//
// DurationSecs is optional: providers that can compute it cheaply should
// populate it so the UI can render a total runtime. A zero value means
// "unknown" and the UI will hide the duration column.
//
// Section is optional: providers may set it to group their playlists in the UI.
// Adjacent rows that share a Section are rendered under one header; a change of
// Section emits a "── header ──" divider. The radio provider uses
// SectionedList.IDPrefix instead and leaves Section empty.
//
// DirSourceCount is optional: providers that back playlists with [[dir]]
// directory sources set it so the UI can flag them in the list. A zero value
// means "none/unknown" and the UI hides the indicator.
//
// Favorite is optional: a provider sets it on a row of its favorites
// section, such as a favorite radio station or a subscribed podcast show.
// Other rows of the same station or show do not set it. The IPC playlist
// list reports it.
type PlaylistInfo struct {
	ID             string
	Name           string
	TrackCount     int
	DurationSecs   int
	Section        string
	DirSourceCount int
	Favorite       bool
}

// Provider is the interface for playlist sources (radio, Navidrome, Spotify, etc.).
type Provider interface {
	// Name returns the display name of this provider.
	Name() string

	// Playlists returns the available playlists from this provider.
	Playlists() ([]PlaylistInfo, error)

	// Tracks returns the tracks in the given playlist.
	Tracks(playlistID string) ([]Track, error)
}

// Authenticator is optionally implemented by providers that require sign-in.
type Authenticator interface {
	Authenticate() error
}

// Refresher is optionally implemented by providers that cache playlist or
// track data and support invalidating that cache so the next Playlists() /
// Tracks() call re-fetches from the source.
type Refresher interface {
	Refresh()
}

// RefreshablePlaylist is optionally implemented by Refresher providers whose
// specific playlist IDs remain valid across Refresh() and can be reloaded in
// place (ctrl+r). Providers with positional IDs, or with IDs that a refreshed
// list can lack (e.g. radio catalog stations), must not implement it:
// refreshing then falls back to reloading the playlist list.
type RefreshablePlaylist interface {
	Refresher
	CanRefreshPlaylist(id string) bool
}
