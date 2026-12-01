package ibroadcast

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	pollUnit = time.Millisecond
	openBrowser = func(string) error { return nil }
	os.Exit(m.Run())
}

func TestDecodeLibrary(t *testing.T) {
	lib, err := decodeLibrary(json.RawMessage(docLibrary))
	if err != nil {
		t.Fatalf("decodeLibrary: %v", err)
	}
	if got := len(lib.tracks); got != 4 {
		t.Fatalf("tracks = %d, want 4", got)
	}

	want := libTrack{
		ID: 211504300, Number: 1, Year: 2013, Title: "Pop Up", Genre: "Pop", Length: 105,
		AlbumID: 78903103, ArtistID: 22917502, ArtworkID: 160155,
		File: "/128/74c/fdd/10026629", Uploaded: "2021-02-17 18:42:39",
	}
	if got := *lib.tracks[211504300]; got != want {
		t.Errorf("track = %+v\nwant    %+v", got, want)
	}
	// Numbers sent as strings decode, and a 0 trashed flag is false.
	feat := lib.tracks[211504302]
	if feat.Number != 1 || feat.Year != 2020 || feat.Length != 150 || feat.AlbumID != 78903104 || feat.ArtistID != 22917503 || feat.Trashed {
		t.Errorf("string-typed track = %+v", *feat)
	}
	if !lib.tracks[211504399].Trashed {
		t.Error("trashed track is not marked trashed")
	}

	album := lib.albums[78903104]
	if album.Name != "Collab" || album.Disc != 2 || album.Year != 2020 || album.ArtistID != 22917503 {
		t.Errorf("album = %+v", *album)
	}
	if got := lib.artists[22917502].Name; got != "Zoe.LeelA" {
		t.Errorf("artist name = %q", got)
	}
	pl := lib.playlists[329378]
	if pl.Name != "Starter Songs" || !slices.Equal(pl.Tracks, []int64{211504301, 211504300, 999}) {
		t.Errorf("playlist = %+v", *pl)
	}
	if tag := lib.tags[455977]; tag == nil || !tag.Archived || tag.Name != "Old Tag" {
		t.Errorf("archived tag = %+v", tag)
	}
	if tag := lib.tags[455976]; tag == nil || tag.Archived || !slices.Equal(tag.Tracks, []int64{211504301}) {
		t.Errorf("tag = %+v", tag)
	}
}

func TestDecodeLibraryEdgeCases(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr bool
		tracks  int
	}{
		{name: "not an object", raw: `[]`, wantErr: true},
		{name: "empty library", raw: `{}`},
		{name: "null collections", raw: `{"tracks":null,"tags":null}`},
		{name: "bad map", raw: `{"tracks":{"map":[1,2]}}`, wantErr: true},
		{
			name:   "non-numeric keys and non-array rows are skipped",
			raw:    `{"tracks":{"x":[1],"5":"text","6":["T"],"map":{"title":0}}}`,
			tracks: 1,
		},
		{
			name:   "nested maps in the field map are skipped",
			raw:    `{"tracks":{"7":["T"],"map":{"title":0,"artists_additional_map":{"artist_id":0,"phrase":1,"type":2}}}}`,
			tracks: 1,
		},
		{
			name:   "a map index past the row is ignored",
			raw:    `{"tracks":{"7":["T"],"map":{"title":0,"file":9}}}`,
			tracks: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lib, err := decodeLibrary(json.RawMessage(tt.raw))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && len(lib.tracks) != tt.tracks {
				t.Errorf("tracks = %d, want %d", len(lib.tracks), tt.tracks)
			}
		})
	}
}

func TestRawValues(t *testing.T) {
	tests := []struct {
		raw  string
		str  string
		num  int64
		bool bool
	}{
		{raw: `"abc"`, str: "abc"},
		{raw: `"42"`, str: "42", num: 42, bool: true},
		{raw: `42`, str: "42", num: 42, bool: true},
		{raw: `4.9`, str: "4.9", num: 4, bool: true},
		{raw: `0`, str: "0"},
		{raw: `true`, bool: true},
		{raw: `false`},
		{raw: `"false"`, str: "false"},
		{raw: `null`},
		{raw: ``},
		{raw: `[1]`},
	}
	for _, tt := range tests {
		raw := json.RawMessage(tt.raw)
		if got := rawString(raw); got != tt.str {
			t.Errorf("rawString(%s) = %q, want %q", tt.raw, got, tt.str)
		}
		if got := rawInt(raw); got != tt.num {
			t.Errorf("rawInt(%s) = %d, want %d", tt.raw, got, tt.num)
		}
		if got := rawBool(raw); got != tt.bool {
			t.Errorf("rawBool(%s) = %v, want %v", tt.raw, got, tt.bool)
		}
	}
	if got := rawIDs(json.RawMessage(`[1, "2", "x", null, 3]`)); !slices.Equal(got, []int64{1, 2, 3}) {
		t.Errorf("rawIDs = %v", got)
	}
}
