package ibroadcast

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// library is the decoded iBroadcast library. The library server sends the
// whole library in one response. Each collection maps an ID to an array of
// values, and its "map" member names the index of each field. Tags are the
// exception: each tag is a plain object.
type library struct {
	tracks    map[int64]*libTrack
	albums    map[int64]*libAlbum
	artists   map[int64]*libArtist
	playlists map[int64]*libPlaylist
	tags      map[int64]*libTag
}

type libTrack struct {
	ID        int64
	Number    int
	Year      int
	Title     string
	Genre     string
	Length    int // seconds
	AlbumID   int64
	ArtistID  int64
	ArtworkID int64
	Trashed   bool
	File      string // streaming path, such as "/128/74c/fdd/10026629"
	Uploaded  string // "YYYY-MM-DD HH:MM:SS", for the newest-first sort
}

type libAlbum struct {
	ID       int64
	Name     string
	Tracks   []int64
	ArtistID int64
	Trashed  bool
	Disc     int
	Year     int
}

type libArtist struct {
	ID      int64
	Name    string
	Trashed bool
}

type libPlaylist struct {
	ID     int64
	Name   string
	Tracks []int64
}

type libTag struct {
	ID       int64
	Name     string
	Archived bool
	Tracks   []int64
}

// decodeLibrary decodes the "library" member of a library server response.
func decodeLibrary(raw json.RawMessage) (*library, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("decode library: %w", err)
	}
	lib := &library{
		tracks:    map[int64]*libTrack{},
		albums:    map[int64]*libAlbum{},
		artists:   map[int64]*libArtist{},
		playlists: map[int64]*libPlaylist{},
		tags:      map[int64]*libTag{},
	}

	if err := eachRow(root["tracks"], func(id int64, r row) {
		lib.tracks[id] = &libTrack{
			ID:        id,
			Number:    int(r.int("track")),
			Year:      int(r.int("year")),
			Title:     r.str("title"),
			Genre:     r.str("genre"),
			Length:    int(r.int("length")),
			AlbumID:   r.int("album_id"),
			ArtistID:  r.int("artist_id"),
			ArtworkID: r.int("artwork_id"),
			Trashed:   r.bool("trashed"),
			File:      r.str("file"),
			Uploaded:  strings.TrimSpace(r.str("uploaded_on") + " " + r.str("uploaded_time")),
		}
	}); err != nil {
		return nil, fmt.Errorf("decode tracks: %w", err)
	}
	if err := eachRow(root["albums"], func(id int64, r row) {
		lib.albums[id] = &libAlbum{
			ID:       id,
			Name:     r.str("name"),
			Tracks:   r.ids("tracks"),
			ArtistID: r.int("artist_id"),
			Trashed:  r.bool("trashed"),
			Disc:     int(r.int("disc")),
			Year:     int(r.int("year")),
		}
	}); err != nil {
		return nil, fmt.Errorf("decode albums: %w", err)
	}
	if err := eachRow(root["artists"], func(id int64, r row) {
		lib.artists[id] = &libArtist{
			ID:      id,
			Name:    r.str("name"),
			Trashed: r.bool("trashed"),
		}
	}); err != nil {
		return nil, fmt.Errorf("decode artists: %w", err)
	}
	if err := eachRow(root["playlists"], func(id int64, r row) {
		lib.playlists[id] = &libPlaylist{
			ID:     id,
			Name:   r.str("name"),
			Tracks: r.ids("tracks"),
		}
	}); err != nil {
		return nil, fmt.Errorf("decode playlists: %w", err)
	}
	if err := decodeTags(root["tags"], lib.tags); err != nil {
		return nil, fmt.Errorf("decode tags: %w", err)
	}
	return lib, nil
}

// row is one item of a mapped collection: its values and the index of each
// field name.
type row struct {
	values []json.RawMessage
	index  map[string]int
}

func (r row) field(name string) json.RawMessage {
	i, ok := r.index[name]
	if !ok || i < 0 || i >= len(r.values) {
		return nil
	}
	return r.values[i]
}

func (r row) str(name string) string  { return rawString(r.field(name)) }
func (r row) int(name string) int64   { return rawInt(r.field(name)) }
func (r row) bool(name string) bool   { return rawBool(r.field(name)) }
func (r row) ids(name string) []int64 { return rawIDs(r.field(name)) }

// eachRow calls fn for each item of a mapped collection. It skips the "map"
// member and members whose key is not a numeric ID or whose value is not an
// array. An absent collection has no rows.
func eachRow(raw json.RawMessage, fn func(id int64, r row)) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return err
	}
	// The map also holds nested maps, such as artists_additional_map, that
	// describe the items of a field. Keep only the column indexes.
	var index map[string]int
	if m, ok := members["map"]; ok {
		var entries map[string]json.RawMessage
		if err := json.Unmarshal(m, &entries); err != nil {
			return fmt.Errorf("field map: %w", err)
		}
		index = make(map[string]int, len(entries))
		for name, v := range entries {
			var i int
			if json.Unmarshal(v, &i) == nil {
				index[name] = i
			}
		}
	}
	for key, val := range members {
		if key == "map" {
			continue
		}
		id, err := strconv.ParseInt(key, 10, 64)
		if err != nil {
			continue
		}
		var values []json.RawMessage
		if json.Unmarshal(val, &values) != nil {
			continue
		}
		fn(id, row{values: values, index: index})
	}
	return nil
}

// decodeTags decodes the tags collection, whose items are plain objects.
func decodeTags(raw json.RawMessage, out map[int64]*libTag) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return err
	}
	for key, val := range members {
		id, err := strconv.ParseInt(key, 10, 64)
		if err != nil {
			continue
		}
		var t struct {
			Name     json.RawMessage `json:"name"`
			Archived json.RawMessage `json:"archived"`
			Tracks   json.RawMessage `json:"tracks"`
		}
		if json.Unmarshal(val, &t) != nil {
			continue
		}
		out[id] = &libTag{
			ID:       id,
			Name:     rawString(t.Name),
			Archived: rawBool(t.Archived),
			Tracks:   rawIDs(t.Tracks),
		}
	}
	return nil
}

// rawString returns a JSON string, or the text of a JSON number. It returns
// "" for null and other types.
func rawString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}

// rawInt returns a JSON number or a numeric JSON string as an integer. A
// fractional number is truncated. Other values give 0.
func rawInt(raw json.RawMessage) int64 {
	s := rawString(raw)
	if s == "" {
		return 0
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return int64(f)
	}
	return 0
}

// rawBool accepts a JSON boolean, a number or numeric string (non-zero is
// true) and the string "true". Other values are false.
func rawBool(raw json.RawMessage) bool {
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return b
	}
	s := strings.ToLower(rawString(raw))
	if s == "true" {
		return true
	}
	f, err := strconv.ParseFloat(s, 64)
	return err == nil && f != 0
}

// rawIDs returns a JSON array of numeric IDs. Items that are not IDs are
// skipped.
func rawIDs(raw json.RawMessage) []int64 {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	ids := make([]int64, 0, len(items))
	for _, item := range items {
		if id := rawInt(item); id != 0 {
			ids = append(ids, id)
		}
	}
	return ids
}
