package playlist

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// id3File returns a file with an ID3v2.3 tag that holds the text frames in id,
// value pairs.
func id3File(fields ...string) []byte {
	var frames []byte
	for i := 0; i+1 < len(fields); i += 2 {
		frames = append(frames, fields[i]...)
		frames = binary.BigEndian.AppendUint32(frames, uint32(len(fields[i+1])+1))
		frames = append(frames, 0, 0, 0) // 2 flag bytes and the Latin-1 encoding
		frames = append(frames, fields[i+1]...)
	}
	n := len(frames)
	header := []byte{'I', 'D', '3', 3, 0, 0, byte(n >> 21), byte(n>>14) & 0x7f, byte(n>>7) & 0x7f, byte(n) & 0x7f}
	return append(header, frames...)
}

// flacBlock returns a FLAC metadata block.
func flacBlock(kind byte, data []byte) []byte {
	return append([]byte{kind, byte(len(data) >> 16), byte(len(data) >> 8), byte(len(data))}, data...)
}

// flacFile returns a FLAC file with a STREAMINFO block, more metadata blocks
// and a block of Vorbis comments, such as TITLE=Song.
func flacFile(blocks [][]byte, comments ...string) []byte {
	list := binary.LittleEndian.AppendUint32(nil, 0) // empty vendor
	list = binary.LittleEndian.AppendUint32(list, uint32(len(comments)))
	for _, c := range comments {
		list = append(binary.LittleEndian.AppendUint32(list, uint32(len(c))), c...)
	}
	out := append([]byte("fLaC"), flacBlock(0, make([]byte, 34))...)
	for _, b := range blocks {
		out = append(out, b...)
	}
	return append(out, flacBlock(0x80|4, list)...)
}

// DiscNumber is set from the second disc on. A file with one disc and a file
// with no disc tag then sort and save in the same way.
func TestReadTagsDiscNumber(t *testing.T) {
	tests := []struct {
		name string
		file string
		data []byte
		want int
	}{
		{"ID3 disc 2 of 2", "a.mp3", id3File("TIT2", "Song", "TPOS", "2/2"), 2},
		{"ID3 disc 3", "a.mp3", id3File("TIT2", "Song", "TPOS", "3"), 3},
		{"ID3 disc 1 of 1", "a.mp3", id3File("TIT2", "Song", "TPOS", "1/1"), 0},
		{"ID3 without a disc", "a.mp3", id3File("TIT2", "Song"), 0},
		{"FLAC disc 2", "a.flac", flacFile(nil, "TITLE=Song", "DISCNUMBER=2"), 2},
		{"FLAC disc 1", "a.flac", flacFile(nil, "TITLE=Song", "DISCNUMBER=1"), 0},
		{"FLAC with a damaged cover", "a.flac", flacFile(nil, "TITLE=Song", "DISCNUMBER=2", "METADATA_BLOCK_PICTURE=?"), 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tt.file)
			if err := os.WriteFile(path, tt.data, 0o644); err != nil {
				t.Fatal(err)
			}
			got := readTags(path)
			if got.Title != "Song" || got.DiscNumber != tt.want {
				t.Fatalf("title = %q, disc = %d, want %q, %d", got.Title, got.DiscNumber, "Song", tt.want)
			}
		})
	}
}

// Without a title tag, the name of the file or the title of a list gives only the
// title. The other tags stay.
func TestReadTagsWithoutTitle(t *testing.T) {
	data := id3File("TPE1", "Artist", "TALB", "Album", "TCON", "Rock", "TYER", "1999", "TRCK", "5/12")
	tests := []struct {
		name  string
		file  string
		title string // the title of a list, or "" for the name of the file
		want  string
	}{
		{"name of the file", "Untitled.mp3", "", "Untitled"},
		{"name with the artist", "Artist - Untitled.mp3", "", "Untitled"},
		{"name with another text", "Live - Untitled.mp3", "", "Live - Untitled"},
		{"title of a list", "a.mp3", "Song", "Song"},
		{"title of a list with the artist", "a.mp3", "Artist - Song", "Song"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tt.file)
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatal(err)
			}
			got := readTags(path)
			if tt.title != "" {
				got = TrackFromTitledFile(path, tt.title)
			}
			want := Track{Path: path, Title: tt.want, Artist: "Artist", Album: "Album", Genre: "Rock", Year: 1999, TrackNumber: 5}
			if !equalTrack(got, want) {
				t.Errorf("track = %+v, want %+v", got, want)
			}
		})
	}
}

func TestTrackFromFilename(t *testing.T) {
	tests := []struct {
		file   string
		artist string
		title  string
		number int
	}{
		{"Song.mp3", "", "Song", 0},
		{"Artist - Song.mp3", "Artist", "Song", 0},
		{"Artist - Song - Live.mp3", "Artist", "Song - Live", 0},
		{"01 - Song.mp3", "", "Song", 1},
		{"7 - Song.mp3", "", "Song", 7},
		{"01 - Artist - Song.mp3", "Artist", "Song", 1},
		{"012 - Chapter.mp3", "", "Chapter", 12},
		{"311 - Down.mp3", "311", "Down", 0},
		{"1349 - Riders.mp3", "1349", "Riders", 0},
		{"01 Song.mp3", "", "01 Song", 0},
		{"01 - .mp3", "01", "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			path := filepath.Join("/music", tt.file)
			want := Track{Path: path, Artist: tt.artist, Title: tt.title, TrackNumber: tt.number}
			if got := TrackFromFilename(path); !equalTrack(got, want) {
				t.Errorf("TrackFromFilename = %+v, want %+v", got, want)
			}
		})
	}
}

func TestCompareTracksKeepsDiscsApart(t *testing.T) {
	want := []Track{
		{Path: "/z/1.mp3", Title: "Z", Artist: "A", Album: "Live", TrackNumber: 1},
		{Path: "/z/2.mp3", Title: "Y", Artist: "A", Album: "Live", TrackNumber: 2},
		{Path: "/a/1.mp3", Title: "B", Artist: "A", Album: "Live", TrackNumber: 1, DiscNumber: 2},
		{Path: "/a/2.mp3", Title: "A", Artist: "A", Album: "Live", TrackNumber: 2, DiscNumber: 2},
	}
	for _, key := range []string{"track", "album", "artist", "artist+album"} {
		t.Run(key, func(t *testing.T) {
			got := []Track{want[3], want[1], want[2], want[0]}
			slices.SortFunc(got, func(a, b Track) int { return CompareTracks(a, b, key) })
			if !equalTracks(got, want) {
				t.Fatalf("order = %+v, want %+v", got, want)
			}
		})
	}
}
