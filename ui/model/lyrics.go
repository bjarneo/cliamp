package model

import (
	"context"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/lyrics"
	"github.com/bjarneo/cliamp/playlist"
)

// trackLyricsSource is a provider that has synced lyrics for its own tracks,
// as the Spotify provider has. It returns lyrics.ErrNotFound at once for a
// track that is not its own.
type trackLyricsSource interface {
	TrackLyrics(ctx context.Context, track playlist.Track) ([]lyrics.Line, error)
}

// trackLyricsSources returns the registered providers that have synced
// lyrics, in provider order.
func (m Model) trackLyricsSources() []trackLyricsSource {
	var sources []trackLyricsSource
	for _, entry := range m.providers {
		if s, ok := entry.Provider.(trackLyricsSource); ok {
			sources = append(sources, s)
		}
	}
	if m.pluginMgr != nil && m.pluginMgr.PluginCount() > 0 {
		sources = append(sources, m.pluginMgr)
	}
	return sources
}

// lyricsLookups returns the lyrics lookups for track: the .lrc file next to
// a local audio file first, then sources in their order.
func lyricsLookups(track playlist.Track, sources []trackLyricsSource) []lyrics.Source {
	lookups := make([]lyrics.Source, 0, len(sources)+1)
	if localAudioFile(track.Path) {
		lookups = append(lookups, lyrics.LRCFile(track.Path))
	}
	for _, source := range sources {
		lookups = append(lookups, func(ctx context.Context) ([]lyrics.Line, error) {
			return source.TrackLyrics(ctx, track)
		})
	}
	return lookups
}

// lyricsArtistTitle resolves the best artist and title for a lyrics lookup.
// For streams with ICY metadata ("Artist - Song"), it parses the stream title.
// Other tracks go through trackLyricsArtistTitle.
func (m *Model) lyricsArtistTitle() (artist, title string) {
	track, idx := m.currentPlaybackTrack()
	if idx < 0 {
		return "", ""
	}
	// For streams, prefer the live ICY stream title which updates per-song.
	if streamTitle := m.effectiveStreamTitle(); streamTitle != "" && track.Stream {
		if a, t, ok := splitStreamTitle(streamTitle); ok {
			return a, t
		}
	}
	return trackLyricsArtistTitle(track)
}

// trackLyricsArtistTitle returns the artist and title of track for a lyrics
// lookup. A remote song with no artist, such as an M3U entry titled
// "Artist - Song", names the artist in its title. Live streams are left
// out: their title is usually the station's name. Other tracks use their
// metadata fields.
func trackLyricsArtistTitle(track playlist.Track) (artist, title string) {
	if track.Stream && !track.Realtime && track.Artist == "" {
		if a, t, ok := splitStreamTitle(track.Title); ok {
			return a, t
		}
	}
	return track.Artist, track.Title
}

// lyricsQuery returns the LRCLIB and NetEase query for track, with the artist
// and title from lyricsArtistTitle.
func (m *Model) lyricsQuery(track playlist.Track, artist, title string) lyrics.Query {
	// yt-dlp gives the uploader of a page as the artist.
	q := lyrics.Query{Artist: artist, Title: title, Uploader: playlist.IsYTDL(track.Path)}
	// A stream title names a song that is not as long as the stream.
	if a, t := trackLyricsArtistTitle(track); a == artist && t == title {
		q.Length = m.lyricsLength(track)
	}
	return q
}

// lyricsLength returns the length of track for a lyrics lookup, or 0 when it
// is unknown. A scanned local file has no length until the engine plays it.
func (m *Model) lyricsLength(track playlist.Track) time.Duration {
	length := track.Duration()
	if length == 0 && m.playingTrackStarted && !m.currentPlaybackIsLive(track) {
		_, length = m.playbackClock()
	}
	return playlist.KnownDuration(length)
}

// lyricsForLength restarts a running lookup when the engine knows the length
// of track and the tags do not. Without the length, the lookup can find another
// version of the song.
func (m *Model) lyricsForLength(track playlist.Track) tea.Cmd {
	if !m.lyrics.visible || !m.lyrics.loading || track.Duration() > 0 || m.lyricsLength(track) == 0 {
		return nil
	}
	artist, title := m.lyricsArtistTitle()
	return m.fetchLyricsForTrack(track, artist, title)
}

// localAudioFile reports whether path names a local audio file, which may
// have an .lrc file next to it.
func localAudioFile(path string) bool {
	return plainLocalPath(path) && playlist.IsAudioFile(path)
}

func lyricsLookupKey(track playlist.Track, artist, title string) string {
	if artist != "" && title != "" {
		return artist + "\n" + title
	}
	// Lyrics in the tags of a local file or in an .lrc file next to it need
	// no artist and title.
	if track.EmbeddedLyrics == "" && !localAudioFile(track.Path) {
		return ""
	}
	if track.Path != "" {
		return "embedded\n" + track.Path
	}
	if track.Title != "" {
		return "embedded\n" + track.Title
	}
	return "embedded"
}

func (m *Model) retryLyrics() tea.Cmd {
	if m.lyrics.loading {
		return nil
	}
	track, _ := m.currentPlaybackTrack()
	artist, title := m.lyricsArtistTitle()
	q := lyricsLookupKey(track, artist, title)
	if q == "" {
		// Nothing to look up, so drop the lyrics of the previous title.
		m.lyrics.query = ""
		m.lyrics.lines = nil
		m.lyrics.err = nil
		return nil
	}
	m.lyrics.query = q
	m.lyrics.loading = true
	m.lyrics.lines = nil
	m.lyrics.err = nil
	return m.fetchLyricsForTrack(track, artist, title)
}

// lyricsSyncable reports whether synced lyrics can track the current playback
// position. This is true for local files, Navidrome streams (which have
// accurate position tracking), and yt-dlp tracks (whose ytdlPipeStreamer
// reports position from decoded PCM frames). It is false for live radio (ICY —
// position is from stream start, not song start) and for live streams with no
// finite duration, where the position doesn't map to song time.
func (m *Model) lyricsSyncable() bool {
	track, idx := m.currentPlaybackTrack()
	if idx < 0 {
		return false
	}
	// Live-stream position is not song-relative, regardless of provider metadata.
	if m.currentPlaybackIsLive(track) {
		return false
	}
	// yt-dlp pipe streams track position from decoded frames, so synced lyrics
	// can follow them. Exclude streams without a known duration (e.g. YouTube
	// Live), where the position is not relative to the song.
	if playlist.IsYTDL(track.Path) {
		return track.KnownDurationSecs() > 0
	}
	// For unclassified streams, retain the conservative fallback: bare HTTP
	// streams may be radio, while on-demand providers supply track metadata.
	if track.Stream && len(track.ProviderMeta) == 0 {
		return false
	}
	return true
}

// lyricsHaveTimestamps reports whether the loaded lyrics have meaningful
// timestamps (i.e., not all lines at 0).
func (m *Model) lyricsHaveTimestamps() bool {
	for _, l := range m.lyrics.lines {
		if l.Start > 0 {
			return true
		}
	}
	return false
}

// maxLyricsOffset bounds the user-adjustable synced-lyrics drift correction.
const maxLyricsOffset = 10 * time.Second

// lyricsPlaybackPosition returns the playback position adjusted by the
// user's synced-lyrics offset. A positive offset advances the position, so
// a later lyric line becomes active sooner.
func (m Model) lyricsPlaybackPosition() time.Duration {
	if m.clockFresh {
		return m.cachedPos + m.lyrics.offset
	}
	return m.player.Position() + m.lyrics.offset
}

// SetLyricsOffset loads a persisted lyric timestamp offset (ms) at startup.
func (m *Model) SetLyricsOffset(ms int) {
	d := time.Duration(ms) * time.Millisecond
	if d > maxLyricsOffset {
		d = maxLyricsOffset
	}
	if d < -maxLyricsOffset {
		d = -maxLyricsOffset
	}
	m.lyrics.offset = d
}

// nudgeLyricsOffset shifts the synced-lyrics position by delta and persists
// the result. A positive offset advances the active lyric line, correcting
// timestamps that run late; a negative offset delays it. Spotify and
// Musixmatch timestamps are often offset from the master by a constant
// amount per track.
func (m *Model) nudgeLyricsOffset(delta time.Duration) tea.Cmd {
	offset := m.lyrics.offset + delta
	if offset > maxLyricsOffset {
		offset = maxLyricsOffset
	}
	if offset < -maxLyricsOffset {
		offset = -maxLyricsOffset
	}
	m.lyrics.offset = offset
	m.status.Warningf(statusTTLDefault, "Lyrics offset: %s", formatLyricsOffset(offset))
	_ = m.saveConfigFloat("lyrics_offset_ms", float64(offset.Milliseconds()), 0)
	return nil
}

// formatLyricsOffset renders a lyric offset with an explicit sign, e.g. "+0.5s".
func formatLyricsOffset(d time.Duration) string {
	ms := d.Milliseconds()
	sign := "+"
	if ms < 0 {
		sign = "-"
		ms = -ms
	}
	return fmt.Sprintf("%s%.1fs", sign, float64(ms)/1000)
}
