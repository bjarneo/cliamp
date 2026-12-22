package playlist

import (
	"maps"
	"net/url"
	"strings"
)

// trackServers holds the provider key of each media server whose tracks have
// a ServerTrackURI path. key + ".id" is the ProviderMeta key of the track ID.
var trackServers = []string{"navidrome"}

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

// StableTrack returns a saved track in the form that the provider of its
// media server gives it. Older versions saved the stream URL as the path. The
// URL holds the login of that time, and it differs for the same song in each
// session. StableTrack replaces it with the ServerTrackURI, so the song plays
// with the current login and compares equal. It also adds a missing track ID,
// and it drops a cover URL that holds the login. Any other track comes back
// unchanged.
func StableTrack(t Track) Track {
	if server, id, ok := savedStream(t); ok {
		t.Path = ServerTrackURI(server, id)
		// A playlist file marks a URL with no known length as live.
		t.Realtime = false
	}
	for _, server := range trackServers {
		id, ok := ServerTrackID(server, t.Path)
		if !ok {
			continue
		}
		t.Stream = true
		if key := server + ".id"; t.Meta(key) == "" {
			t.ProviderMeta = maps.Clone(t.ProviderMeta)
			if t.ProviderMeta == nil {
				t.ProviderMeta = make(map[string]string, 1)
			}
			t.ProviderMeta[key] = id
		}
		if isSubsonicCoverURL(t.AlbumArtURL) {
			t.AlbumArtURL = ""
		}
		break
	}
	return t
}

// savedStream returns the server and the track ID of a stream URL that an
// older version saved as the path of t.
func savedStream(t Track) (server, id string, ok bool) {
	if !IsURL(t.Path) || t.Meta("plugin.id") != "" {
		return "", "", false
	}
	u, err := url.Parse(t.Path)
	if err != nil {
		return "", "", false
	}
	// Each Subsonic URL of cliamp has c=cliamp. Bandcamp shared the client,
	// but its endpoint is /rest/stream.view.
	q := u.Query()
	if strings.HasSuffix(u.Path, "/rest/stream") && q.Get("c") == "cliamp" && q.Get("id") != "" {
		return "navidrome", q.Get("id"), true
	}
	return "", "", false
}
