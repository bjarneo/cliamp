package playlist

import (
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/bjarneo/cliamp/internal/sshurl"
)

// trackServers holds the provider key of each media server whose tracks have
// a ServerTrackURI path. key + ".id" is the ProviderMeta key of the track ID.
var trackServers = []string{"navidrome", "jellyfin", "emby"}

// StreamOwner finds the configured media server that rawURL streams from. It
// returns the provider key of the server and the ID of the track.
type StreamOwner func(rawURL string) (server, id string, ok bool)

var streamOwner atomic.Value // StreamOwner

// SetStreamOwner sets the function that StableTrack asks about a stream URL.
// Set it before the favorites, the history and the playlists load.
func SetStreamOwner(owner StreamOwner) { streamOwner.Store(owner) }

// ServerTrackURI returns the path of a track on the media server with the
// provider key server, such as navidrome:track:4f1c. The path is the same in
// each session and holds no login. The provider turns it into the stream URL
// when playback starts.
func ServerTrackURI(server, id string) string {
	return server + ":track:" + url.PathEscape(id)
}

// ServerTrackID returns the track ID in a path that ServerTrackURI made for
// server.
func ServerTrackID(server, path string) (string, bool) {
	escaped, ok := strings.CutPrefix(path, server+":track:")
	if !ok {
		return "", false
	}
	id, err := url.PathUnescape(escaped)
	return id, err == nil && id != ""
}

// StableTrack returns a track in the form that the provider of its media
// server gives it. Older versions saved the stream URL as the path, and a user
// or a playlist file can still give one. The URL holds the login of that time,
// and it differs for the same song in each session. StableTrack replaces the
// URL of a configured server with the ServerTrackURI, so the song plays with
// the current login and compares equal.
// It also adds a missing track ID, and it drops a cover URL that holds the
// login. A Spotify track loses the stream flag, which the Spotify provider never
// sets. Any other track comes back unchanged. The URL of another server stays,
// because it is the only copy of the address and the login of that server.
func StableTrack(t Track) Track {
	if strings.HasPrefix(t.Path, "spotify:") {
		t.Stream = false
	}
	if owner, _ := streamOwner.Load().(StreamOwner); owner != nil && IsURL(t.Path) && t.Meta("plugin.id") == "" {
		if server, id, ok := owner(t.Path); ok {
			t.Path = ServerTrackURI(server, id)
		}
	}
	for _, server := range trackServers {
		id, ok := ServerTrackID(server, t.Path)
		if !ok {
			continue
		}
		t.Stream = true
		// A playlist file marks a URL with no known length as live.
		t.Realtime = false
		if key := server + ".id"; t.Meta(key) == "" {
			t.ProviderMeta = maps.Clone(t.ProviderMeta)
			if t.ProviderMeta == nil {
				t.ProviderMeta = make(map[string]string, 1)
			}
			t.ProviderMeta[key] = id
		}
		if WithoutLogin(t.AlbumArtURL) != t.AlbumArtURL {
			t.AlbumArtURL = ""
		}
		break
	}
	return t
}

// WithoutLogin returns rawURL without the password of its user and without the
// login parameters of a Subsonic, Jellyfin, Emby or Plex URL. Log lines, plugins
// and media controls get this form. The stream URL of a server that is not
// configured stays in the files of the user with its login. Any other path comes
// back unchanged.
func WithoutLogin(rawURL string) string {
	rawURL = sshurl.WithoutPassword(rawURL)
	base, _, ok := strings.Cut(rawURL, "?")
	if !ok || !IsURL(rawURL) {
		return rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return base
	}
	login := []string{"api_key", "apikey", "x-emby-token", "x-plex-token"}
	if isSubsonicStreamPath(u.Path) || isSubsonicCoverPath(u.Path) {
		login = append(login, "u", "p", "s", "t")
	}
	query := u.Query()
	params := len(query)
	maps.DeleteFunc(query, func(name string, _ []string) bool {
		return slices.Contains(login, strings.ToLower(name))
	})
	if len(query) == params {
		return rawURL
	}
	u.User, u.RawQuery = nil, query.Encode()
	return u.String()
}

// WithoutLogin returns t with the WithoutLogin form of its path. A cover URL
// that holds a login goes away, because the server refuses it without the
// login.
func (t Track) WithoutLogin() Track {
	t.Path = WithoutLogin(t.Path)
	if WithoutLogin(t.AlbumArtURL) != t.AlbumArtURL {
		t.AlbumArtURL = ""
	}
	return t
}
