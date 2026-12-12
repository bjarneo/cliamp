// The reference provider uses only the guest SDK and the standard library.
package main

import (
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	cliamp "github.com/bjarneo/cliamp/sdk/go"
)

func main() {}
func init() { cliamp.Handle = handle }

type song struct {
	ID, Title, Artist, Album, Genre   string
	Year, Track, Duration, UserRating int
	Starred                           string
}
type list struct {
	ID, Name, Artist, ArtistID, Value string
	AlbumCount, SongCount, Year       int
	Album                             []list
	Entry, Song                       []song
}
type result struct {
	Status                                                                                    string
	Error                                                                                     struct{ Message string }
	Playlists                                                                                 struct{ Playlist []list }
	Playlist, Starred2, SearchResult3, AlbumList2, Album, Artist, SimilarSongs2, SongsByGenre list
	Artists                                                                                   struct{ Index []struct{ Artist []list } }
	Genres                                                                                    struct{ Genre []list }
	Lyrics                                                                                    struct{ Value string }
}
type connection struct{ server, user, password string }

func connect() (connection, error) {
	var cfg map[string]string
	if err := cliamp.Call("config", nil, &cfg); err != nil {
		return connection{}, err
	}
	c := connection{strings.TrimRight(cfg["url"], "/"), cfg["username"], cfg["password"]}
	if c.password == "" {
		if err := cliamp.Call("credentials.get", map[string]string{"key": "password"}, &c.password); err != nil {
			return c, err
		}
	}
	if c.server == "" || c.user == "" || c.password == "" {
		return c, errors.New("configure url, username and password for subsonic")
	}
	return c, nil
}
func (c connection) endpoint(op string, q url.Values) string {
	salt := rand.Text()
	hash := md5.Sum([]byte(c.password + salt))
	for k, v := range map[string]string{"u": c.user, "s": salt, "t": hex.EncodeToString(hash[:]), "v": "1.16.1", "c": "cliamp", "f": "json"} {
		q.Set(k, v)
	}
	return c.server + "/rest/" + op + ".view?" + q.Encode()
}
func (c connection) get(op string, q url.Values) (result, error) {
	var r struct {
		Response result `json:"subsonic-response"`
	}
	var reply struct {
		Body   string
		Status int
	}
	if err := cliamp.Call("http.get", map[string]string{"url": c.endpoint(op, q)}, &reply); err != nil {
		return result{}, fmt.Errorf("request %s failed", op)
	}
	if reply.Status != 200 {
		return result{}, fmt.Errorf("%s returned HTTP %d", op, reply.Status)
	}
	if err := json.Unmarshal([]byte(reply.Body), &r); err != nil {
		return result{}, err
	}
	if r.Response.Status != "ok" {
		return result{}, fmt.Errorf("%s failed: %s", op, r.Response.Error.Message)
	}
	return r.Response, nil
}

type row = map[string]any

func tracks(songs []song) []row {
	rows := make([]row, 0, len(songs))
	for _, s := range songs {
		rows = append(rows, row{"id": s.ID, "title": s.Title, "artist": s.Artist, "album": s.Album, "genre": s.Genre, "year": s.Year, "track_number": s.Track, "duration": s.Duration, "rating": s.UserRating, "favorite": s.Starred != ""})
	}
	return rows
}
func lists(items []list) []row {
	rows := make([]row, 0, len(items))
	for _, v := range items {
		rows = append(rows, row{"id": v.ID, "name": v.Name, "artist": v.Artist, "artistID": v.ArtistID, "albumCount": v.AlbumCount, "trackCount": v.SongCount, "year": v.Year})
	}
	return rows
}

type track struct {
	Artist, Title string
	ProviderMeta  map[string]string
}

func (t track) id() string {
	if t.ProviderMeta["plugin.id"] != "subsonic" {
		return ""
	}
	return t.ProviderMeta["plugin.track"]
}

func handle(method string, params json.RawMessage) (any, error) {
	var a struct {
		ID, Name, Query, Sort        string
		Limit, Offset, Rating, Index int
		Favorite                     bool
		Track                        track
		Tracks                       []track
	}
	if err := json.Unmarshal(params, &a); err != nil {
		return nil, err
	}
	c, err := connect()
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	if a.ID != "" {
		q.Set("id", a.ID)
	}
	if a.Limit <= 0 {
		a.Limit = 100
	}
	count := strconv.Itoa(a.Limit)
	switch method {
	case "provider.authenticate":
		_, err = c.get("ping", q)
		return true, err
	case "provider.playlists":
		r, err := c.get("getPlaylists", q)
		return append([]row{{"id": "@starred", "name": "Starred"}}, lists(r.Playlists.Playlist)...), err
	case "provider.tracks":
		if a.ID == "@starred" {
			r, err := c.get("getStarred2", url.Values{})
			return tracks(r.Starred2.Song), err
		}
		r, err := c.get("getPlaylist", q)
		return tracks(r.Playlist.Entry), err
	case "provider.resolve":
		return row{"url": c.endpoint("stream", q), "buffered": true}, nil
	case "provider.search":
		r, err := c.get("search3", url.Values{"query": {a.Query}, "songCount": {count}, "artistCount": {"0"}, "albumCount": {"0"}})
		return tracks(r.SearchResult3.Song), err
	case "provider.artists":
		r, err := c.get("getArtists", q)
		var out []row
		for _, i := range r.Artists.Index {
			out = append(out, lists(i.Artist)...)
		}
		return out, err
	case "provider.artist_albums":
		r, err := c.get("getArtist", q)
		return lists(r.Artist.Album), err
	case "provider.albums":
		sort := "alphabeticalByName"
		if a.Sort == "newest" {
			sort = "newest"
		}
		r, err := c.get("getAlbumList2", url.Values{"type": {sort}, "size": {count}, "offset": {strconv.Itoa(a.Offset)}})
		return lists(r.AlbumList2.Album), err
	case "provider.album_tracks":
		r, err := c.get("getAlbum", q)
		return tracks(r.Album.Song), err
	case "provider.genres":
		r, err := c.get("getGenres", q)
		var out []row
		for _, g := range r.Genres.Genre {
			out = append(out, row{"id": g.Value, "name": g.Value})
		}
		return out, err
	case "provider.genre_tracks":
		r, err := c.get("getSongsByGenre", url.Values{"genre": {a.ID}, "count": {count}})
		return tracks(r.SongsByGenre.Song), err
	case "provider.lyrics":
		r, err := c.get("getLyrics", url.Values{"artist": {a.Track.Artist}, "title": {a.Track.Title}})
		return r.Lyrics.Value, err
	case "provider.create":
		r, err := c.get("createPlaylist", url.Values{"name": {a.Name}})
		return r.Playlist.ID, err
	case "provider.delete":
		_, err = c.get("deletePlaylist", q)
		return true, err
	case "provider.save":
		if len(a.Tracks) == 0 {
			return nil, errors.New("cannot replace with an empty playlist")
		}
		q = url.Values{"playlistId": {a.ID}}
		for _, t := range a.Tracks {
			if t.id() == "" {
				return nil, errors.New("foreign track")
			}
			q.Add("songId", t.id())
		}
		_, err = c.get("createPlaylist", q)
		return true, err
	case "provider.add", "provider.rename", "provider.remove":
		q = url.Values{"playlistId": {a.ID}}
		switch method {
		case "provider.add":
			if a.Track.id() == "" {
				return nil, errors.New("foreign track")
			}
			q.Add("songIdToAdd", a.Track.id())
		case "provider.rename":
			q.Set("name", a.Name)
		case "provider.remove":
			q.Add("songIndexToRemove", strconv.Itoa(a.Index))
		}
		_, err = c.get("updatePlaylist", q)
		return true, err
	}
	if a.Track.id() == "" {
		return nil, errors.New("missing Subsonic track ID")
	}
	q.Set("id", a.Track.id())
	switch method {
	case "provider.related":
		q.Set("count", count)
		r, err := c.get("getSimilarSongs2", q)
		return tracks(r.SimilarSongs2.Song), err
	case "provider.favorite":
		op := "unstar"
		if a.Favorite {
			op = "star"
		}
		_, err = c.get(op, q)
	case "provider.rating":
		q.Set("rating", strconv.Itoa(a.Rating))
		_, err = c.get("setRating", q)
	case "provider.now_playing", "provider.scrobble":
		q.Set("submission", strconv.FormatBool(method == "provider.scrobble"))
		_, err = c.get("scrobble", q)
	default:
		return nil, errors.New("unknown provider operation")
	}
	return true, err
}
