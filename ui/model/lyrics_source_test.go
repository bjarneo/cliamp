package model

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/lyrics"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// fakeLyricsSource answers for the tracks whose path starts with prefix, as
// the Spotify provider does for spotify:track: paths.
type fakeLyricsSource struct {
	playlist.Provider
	prefix string
	lines  []lyrics.Line
	asked  []string
}

func (f *fakeLyricsSource) TrackLyrics(_ context.Context, track playlist.Track) ([]lyrics.Line, error) {
	f.asked = append(f.asked, track.Path)
	if !strings.HasPrefix(track.Path, f.prefix) {
		return nil, lyrics.ErrNotFound
	}
	return f.lines, nil
}

func TestFetchTrackLyricsCmdSources(t *testing.T) {
	spotifyLines := []lyrics.Line{{Start: time.Second, Text: "spotify line"}}
	otherLines := []lyrics.Line{{Start: time.Second, Text: "other line"}}
	tests := []struct {
		name     string
		track    playlist.Track
		wantText string
	}{
		{name: "the owning source answers", track: playlist.Track{Path: "spotify:track:abc"}, wantText: "spotify line"},
		{name: "a second source answers", track: playlist.Track{Path: "other:track:1"}, wantText: "other line"},
		{name: "embedded lyrics come first", track: playlist.Track{Path: "spotify:track:abc", EmbeddedLyrics: "[00:01.00]embedded"}, wantText: "embedded"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sources := []trackLyricsSource{
				&fakeLyricsSource{prefix: "spotify:track:", lines: spotifyLines},
				&fakeLyricsSource{prefix: "other:track:", lines: otherLines},
			}
			msg := fetchTrackLyricsCmd(context.Background(), tt.track, lyrics.Query{Artist: "Artist", Title: "Title"}, "Artist\nTitle", 1, sources)().(lyricsLoadedMsg)
			if msg.err != nil {
				t.Fatalf("err = %v, want nil", msg.err)
			}
			if len(msg.lines) != 1 || msg.lines[0].Text != tt.wantText {
				t.Fatalf("lines = %+v, want %q", msg.lines, tt.wantText)
			}
		})
	}
}

// The Model asks every registered provider that has the capability. It
// does not pick a provider by its key.
func TestTrackLyricsSourcesFromProviders(t *testing.T) {
	spotify := &fakeLyricsSource{prefix: "spotify:track:"}
	renamed := &fakeLyricsSource{prefix: "other:track:"}
	m := Model{
		providers: []provider.Entry{
			{Key: "radio", Name: "Radio", Provider: commandsTestProvider{name: "Radio"}},
			{Key: "spotify", Name: "Spotify", Provider: spotify},
			{Key: "spotify-2", Name: "Other", Provider: renamed},
			{Key: "jellyfin", Name: "Jellyfin"}, // not configured: nil Provider
		},
	}
	got := m.trackLyricsSources()
	if len(got) != 2 || got[0] != spotify || got[1] != renamed {
		t.Fatalf("trackLyricsSources() = %v, want the two capable providers", got)
	}
	if got := (Model{}).trackLyricsSources(); len(got) != 0 {
		t.Fatalf("trackLyricsSources() without providers = %v, want none", got)
	}
}

// The lyrics overlay and the IPC lyrics operation use one lookup order, so
// they return the same lyrics for the track that plays.
func TestLyricsOverlayAndIPCAgree(t *testing.T) {
	tests := []struct {
		name     string
		track    playlist.Track
		wantText string
	}{
		{name: "a provider track gets the provider lyrics", track: playlist.Track{Title: "Song", Artist: "Artist", Path: "spotify:track:abc"}, wantText: "spotify line"},
		{name: "a second provider answers", track: playlist.Track{Title: "Song", Artist: "Artist", Path: "other:track:1"}, wantText: "other line"},
		{name: "embedded lyrics come first", track: playlist.Track{Title: "Song", Artist: "Artist", Path: "spotify:track:abc", EmbeddedLyrics: "[00:01.00]embedded"}, wantText: "embedded"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pl := playlist.New()
			pl.Add(tt.track)
			pl.SetIndex(0)
			m := Model{
				player:   &playbackFakeEngine{playing: true},
				playlist: pl,
				providers: []provider.Entry{
					{Key: "spotify", Name: "Spotify", Provider: &fakeLyricsSource{prefix: "spotify:track:", lines: []lyrics.Line{{Start: time.Second, Text: "spotify line"}}}},
					{Key: "other", Name: "Other", Provider: &fakeLyricsSource{prefix: "other:track:", lines: []lyrics.Line{{Start: time.Second, Text: "other line"}}}},
				},
			}
			m.lyrics.visible = true
			overlay := m.retryLyrics()().(lyricsLoadedMsg)
			if overlay.err != nil || len(overlay.lines) != 1 || overlay.lines[0].Text != tt.wantText {
				t.Fatalf("overlay = %+v, %v, want %q", overlay.lines, overlay.err, tt.wantText)
			}

			got := ipcResult[ipc.Lyrics](t, handleIPC(t, &m, "lyrics.get", ipc.Params{}))
			if len(got.Lines) != 1 || got.Lines[0].Text != tt.wantText {
				t.Fatalf("IPC lyrics = %+v, want %q", got, tt.wantText)
			}
		})
	}
}

// A local audio file gets the lyrics of the .lrc file next to it, after its
// embedded lyrics and before any other lookup, even without artist and title.
func TestLRCFileNextToLocalTrack(t *testing.T) {
	dir := t.TempDir()
	song := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(filepath.Join(dir, "song.lrc"), []byte("[00:01.00]from the file"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := &fakeLyricsSource{prefix: song, lines: []lyrics.Line{{Start: time.Second, Text: "provider line"}}}
	tests := []struct {
		name     string
		track    playlist.Track
		wantText string
	}{
		{name: "the .lrc file", track: playlist.Track{Path: song, Title: "song"}, wantText: "from the file"},
		{name: "embedded lyrics come first", track: playlist.Track{Path: song, Title: "song", EmbeddedLyrics: "[00:01.00]embedded"}, wantText: "embedded"},
		// Without an artist, a search for the title alone could find
		// another song, so there is none.
		{name: "no file and no artist", track: playlist.Track{Path: filepath.Join(dir, "untagged.mp3"), Title: "untagged"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			query := lyricsLookupKey(tt.track, tt.track.Artist, tt.track.Title)
			if query == "" {
				t.Fatal("lyricsLookupKey() is empty, so the lyrics are never looked up")
			}
			msg := fetchTrackLyricsCmd(context.Background(), tt.track, lyrics.Query{Artist: tt.track.Artist, Title: tt.track.Title}, query, 1, []trackLyricsSource{other})().(lyricsLoadedMsg)
			if tt.wantText == "" {
				if !errors.Is(msg.err, lyrics.ErrNotFound) {
					t.Fatalf("lines = %+v, %v, want ErrNotFound", msg.lines, msg.err)
				}
				return
			}
			if msg.err != nil || len(msg.lines) != 1 || msg.lines[0].Text != tt.wantText {
				t.Fatalf("lines = %+v, %v, want %q", msg.lines, msg.err, tt.wantText)
			}
		})
	}
}

// Only a local audio file has an .lrc file to read.
func TestLRCFileOnlyForLocalAudioFiles(t *testing.T) {
	for _, tt := range []struct {
		path string
		want bool
	}{
		{"/music/song.mp3", true},
		{"music/Song.FLAC", true},
		{"/music/cover.jpg", false},
		{"https://example.com/song.mp3", false},
		{"spotify:track:abc", false},
		{"navidrome:track:abc.mp3", false},
		{"ssh://host/music/song.mp3", false},
		{"", false},
	} {
		if got := localAudioFile(tt.path); got != tt.want {
			t.Errorf("localAudioFile(%q) = %v, want %v", tt.path, got, tt.want)
		}
		if got, want := len(lyricsLookups(playlist.Track{Path: tt.path}, nil)), map[bool]int{true: 1}[tt.want]; got != want {
			t.Errorf("lyricsLookups(%q) has %d lookups, want %d", tt.path, got, want)
		}
	}
	if got := lyricsLookupKey(playlist.Track{Path: "https://example.com/stream", Title: "Stream"}, "", "Stream"); got != "" {
		t.Errorf("lyricsLookupKey() for a stream without an artist = %q, want empty", got)
	}
}

// The lyrics remote operation reads the .lrc file too, and, like the
// overlay, it does not search for a title without an artist.
func TestIPCLyricsOfUntaggedLocalFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "song.lrc"), []byte("[00:01.00]from the file"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name     string
		path     string
		wantText string
	}{
		{"the .lrc file", filepath.Join(dir, "song.mp3"), "from the file"},
		{"no file and no artist", filepath.Join(dir, "untagged.mp3"), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pl := playlist.New()
			pl.Add(playlist.Track{Path: tt.path, Title: strings.TrimSuffix(filepath.Base(tt.path), ".mp3")})
			pl.SetIndex(0)
			m := Model{player: &playbackFakeEngine{playing: true}, playlist: pl}

			outcome := handleIPC(t, &m, "lyrics.get", ipc.Params{})
			if tt.wantText == "" {
				if outcome.code() != ipc.CodeNotFound || outcome.message() != lyrics.ErrNotFound.Error() {
					t.Fatalf("IPC lyrics = %s: %s, want not_found: %s", outcome.code(), outcome.message(), lyrics.ErrNotFound)
				}
				return
			}
			got := ipcResult[ipc.Lyrics](t, outcome)
			if len(got.Lines) != 1 || got.Lines[0].Text != tt.wantText {
				t.Fatalf("IPC lyrics = %+v, want %q", got, tt.wantText)
			}
		})
	}
}

// A remote song without an artist, such as an M3U entry, names the artist in
// its title. Live streams and local files keep their title as it is.
func TestLyricsArtistTitleSplitsARemoteSongTitle(t *testing.T) {
	for _, tt := range []struct {
		name                  string
		track                 playlist.Track
		wantArtist, wantTitle string
	}{
		{"remote song", playlist.Track{Path: "https://example.com/awake.mp3", Title: "Tycho - Awake", Stream: true}, "Tycho", "Awake"},
		{"remote song with an artist", playlist.Track{Path: "https://example.com/awake.mp3", Title: "Tycho - Awake", Artist: "Uploader", Stream: true}, "Uploader", "Tycho - Awake"},
		{"live stream", playlist.Track{Path: "https://radio.example/stream", Title: "Radio X - Main Mix", Stream: true, Realtime: true}, "", "Radio X - Main Mix"},
		{"local file", playlist.Track{Path: "/music/01 - Intro.mp3", Title: "01 - Intro"}, "", "01 - Intro"},
		{"remote title without the separator", playlist.Track{Path: "https://example.com/awake.mp3", Title: "Awake", Stream: true}, "", "Awake"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pl := playlist.New()
			pl.Add(tt.track)
			pl.SetIndex(0)
			m := Model{player: &playbackFakeEngine{playing: true}, playlist: pl}

			artist, title := m.lyricsArtistTitle()
			if artist != tt.wantArtist || title != tt.wantTitle {
				t.Fatalf("lyricsArtistTitle() = (%q, %q), want (%q, %q)", artist, title, tt.wantArtist, tt.wantTitle)
			}
		})
	}
}

// The search gets the length of the song, but not the length of a stream that
// plays many songs. Only a yt-dlp page can have its uploader as the artist.
func TestLyricsQuery(t *testing.T) {
	const page = "https://www.youtube.com/watch?v=fJ9rUzIMcZQ"
	tests := []struct {
		name        string
		track       playlist.Track
		streamTitle string
		starting    bool // the engine still has the clock of the previous track
		live        bool
		want        lyrics.Query
	}{
		{
			name:  "the length in the tags",
			track: playlist.Track{Path: "spotify:track:abc", Artist: "Queen", Title: "Bohemian Rhapsody", DurationSecs: 354},
			want:  lyrics.Query{Artist: "Queen", Title: "Bohemian Rhapsody", Length: 354 * time.Second},
		},
		{
			name:  "the length that the engine reads from a local file",
			track: playlist.Track{Path: "/music/song.flac", Artist: "Queen", Title: "Bohemian Rhapsody"},
			want:  lyrics.Query{Artist: "Queen", Title: "Bohemian Rhapsody", Length: 200 * time.Second},
		},
		{
			name:     "a local file that did not start yet",
			track:    playlist.Track{Path: "/music/song.flac", Artist: "Queen", Title: "Bohemian Rhapsody"},
			starting: true,
			want:     lyrics.Query{Artist: "Queen", Title: "Bohemian Rhapsody"},
		},
		{
			name:  "a yt-dlp page",
			track: playlist.Track{Path: page, Artist: "Queen Official", Title: "Queen – Bohemian Rhapsody (Official Video)", Stream: true, DurationSecs: 360},
			want:  lyrics.Query{Artist: "Queen Official", Title: "Queen – Bohemian Rhapsody (Official Video)", Length: 360 * time.Second, Uploader: true},
		},
		{
			name:  "an M3U entry that names the artist in its title",
			track: playlist.Track{Path: "https://example.com/1.mp3", Title: "Queen - Bohemian Rhapsody", Stream: true, DurationSecs: 354},
			want:  lyrics.Query{Artist: "Queen", Title: "Bohemian Rhapsody", Length: 354 * time.Second},
		},
		{
			name:        "a song in a long stream",
			track:       playlist.Track{Path: "https://example.com/mix.mp3", Artist: "DJ", Title: "Mix", Stream: true, DurationSecs: 3600},
			streamTitle: "Queen - Bohemian Rhapsody",
			want:        lyrics.Query{Artist: "Queen", Title: "Bohemian Rhapsody"},
		},
		{
			name:  "a live stream",
			track: playlist.Track{Path: "https://example.com/live", Artist: "Station", Title: "Show", Stream: true, Realtime: true},
			live:  true,
			want:  lyrics.Query{Artist: "Station", Title: "Show"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := Model{
				player:              &playbackFakeEngine{playing: true, live: tt.live, duration: 200 * time.Second},
				playlist:            playlist.New(),
				playingTrack:        tt.track,
				playingTrackActive:  true,
				playingTrackStarted: !tt.starting,
				streamTitle:         tt.streamTitle,
			}
			artist, title := m.lyricsArtistTitle()
			if got := m.lyricsQuery(tt.track, artist, title); got != tt.want {
				t.Fatalf("lyricsQuery() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// A scanned file has no length until the engine plays it. A lookup that runs at
// that time starts again, because its result can be another version.
func TestLyricsLookupRestartsWithTheLength(t *testing.T) {
	scanned := playlist.Track{Path: "/music/song.flac", Artist: "Queen", Title: "Bohemian Rhapsody"}
	known := scanned
	known.DurationSecs = 354
	tests := []struct {
		name  string
		track playlist.Track
		open  bool // the lyrics panel
		done  bool // the lookup ends before the engine starts the track
		want  bool
	}{
		{name: "a scanned file", track: scanned, open: true, want: true},
		{name: "a file with a known length", track: known, open: true},
		{name: "the lookup is done", track: scanned, open: true, done: true},
		{name: "the panel is closed", track: scanned},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pl := playlist.New()
			pl.Add(tt.track)
			pl.SetIndex(0)
			m := Model{player: &playbackFakeEngine{playing: true, duration: 354 * time.Second}, playlist: pl}
			m.lyrics.visible = tt.open
			m.beginPlaybackTrack(tt.track)
			if m.lyrics.loading != tt.open {
				t.Fatalf("loading = %t at the start, want %t", m.lyrics.loading, tt.open)
			}
			m.lyrics.loading = m.lyrics.loading && !tt.done
			lookup := m.requests.lyrics
			m.handleStreamPlayed(streamPlayedMsg{path: tt.track.Path, gen: m.requests.stream})
			if got := m.requests.lyrics != lookup; got != tt.want {
				t.Fatalf("the lookup restarts = %t, want %t", got, tt.want)
			}
		})
	}
}
